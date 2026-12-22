package container

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/KevinTCoughlin/mc-dad-server/internal/platform"
)

// rconTestServer is a minimal TCP server that speaks the Source RCON protocol
// for unit-testing the RCONClient. Like Paper's RconClient it handles one
// request at a time, cuts a reply into packets of 4096 UTF-16 characters,
// and answers any other packet type with "Unknown request <hex>" under the
// packet's id.
type rconTestServer struct {
	ln       net.Listener
	mu       sync.Mutex
	conns    []net.Conn
	password string
	// handler is called for each command packet; return the response body.
	handler func(cmd string) string
	// hangUp, when set and it returns true for a command, makes the server
	// run the command, send the first packets packets of its reply, and
	// close the connection.
	hangUp func(cmd string) (packets int, ok bool)
	// requests holds the id and type of every packet read, in order.
	requests []testRequest
	// commands holds the body of every command run, in order.
	commands []string
}

type testRequest struct{ id, pktType int32 }

func (s *rconTestServer) seen() (requests []testRequest, commands []string, conns int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]testRequest(nil), s.requests...), append([]string(nil), s.commands...), len(s.conns)
}

// paperChunks cuts reply the way RconClient.sendCmdResponse does: every 4096
// UTF-16 characters, and one empty packet for an empty reply.
func paperChunks(reply string) []string {
	units := utf16.Encode([]rune(reply))
	var chunks []string
	for {
		n := min(len(units), 4096)
		chunks = append(chunks, string(utf16.Decode(units[:n])))
		units = units[n:]
		if len(units) == 0 {
			return chunks
		}
	}
}

func newRCONTestServer(t *testing.T, password string, handler func(string) string) *rconTestServer {
	t.Helper()
	lc := &net.ListenConfig{}
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &rconTestServer{ln: ln, password: password, handler: handler}
	return s
}

// newRCONTestServerAt creates a test RCON server on a specific address.
// Useful for reconnect tests that need a new server on the same port.
func newRCONTestServerAt(t *testing.T, addr, password string, handler func(string) string) *rconTestServer {
	t.Helper()
	lc := &net.ListenConfig{}
	ln, err := lc.Listen(context.Background(), "tcp", addr)
	if err != nil {
		t.Fatalf("listen on %s: %v", addr, err)
	}
	s := &rconTestServer{ln: ln, password: password, handler: handler}
	return s
}

func (s *rconTestServer) Addr() string { return s.ln.Addr().String() }

func (s *rconTestServer) Close() {
	_ = s.ln.Close()
	s.mu.Lock()
	for _, c := range s.conns {
		_ = c.Close()
	}
	s.conns = nil
	s.mu.Unlock()
}

// dropConns closes every connection accepted so far and keeps listening,
// like a server that timed out or restarted between two commands.
func (s *rconTestServer) dropConns() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		_ = c.Close()
	}
}

// Serve accepts connections and handles them. It keeps accepting new
// connections so that reconnect tests work.
func (s *rconTestServer) Serve(t *testing.T) {
	t.Helper()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return // listener closed
		}
		s.mu.Lock()
		s.conns = append(s.conns, conn)
		s.mu.Unlock()
		go s.handleConn(t, conn)
	}
}

func (s *rconTestServer) handleConn(t *testing.T, conn net.Conn) {
	t.Helper()
	defer func() { _ = conn.Close() }()

	for {
		id, pktType, body, err := readTestPacket(conn)
		if err != nil {
			return // connection closed or error
		}
		s.mu.Lock()
		s.requests = append(s.requests, testRequest{id, pktType})
		if pktType == packetTypeCommand {
			s.commands = append(s.commands, body)
		}
		s.mu.Unlock()

		switch pktType {
		case packetTypeAuth:
			if body == s.password {
				writeTestPacket(t, conn, id, packetTypeAuthResponse, "")
			} else {
				writeTestPacket(t, conn, -1, packetTypeAuthResponse, "")
			}
		case packetTypeCommand:
			resp := ""
			if s.handler != nil {
				resp = s.handler(body)
			}
			chunks := paperChunks(resp)
			if s.hangUp != nil {
				if n, ok := s.hangUp(body); ok {
					for _, chunk := range chunks[:min(n, len(chunks))] {
						writeTestPacket(t, conn, id, packetTypeResponse, chunk)
					}
					return
				}
			}
			for _, chunk := range chunks {
				writeTestPacket(t, conn, id, packetTypeResponse, chunk)
			}
		default:
			writeTestPacket(t, conn, id, packetTypeResponse, fmt.Sprintf("Unknown request %x", uint32(pktType)))
		}
	}
}

func writeTestPacket(t *testing.T, w io.Writer, id, pktType int32, body string) {
	t.Helper()
	bodyBytes := []byte(body)
	size := int32(4 + 4 + len(bodyBytes) + 2)
	buf := make([]byte, 4+size)
	binary.LittleEndian.PutUint32(buf[0:4], uint32(size))
	binary.LittleEndian.PutUint32(buf[4:8], uint32(id))
	binary.LittleEndian.PutUint32(buf[8:12], uint32(pktType))
	copy(buf[12:], bodyBytes)
	buf[12+len(bodyBytes)] = 0
	buf[13+len(bodyBytes)] = 0
	if _, err := w.Write(buf); err != nil {
		t.Logf("writeTestPacket: %v", err)
	}
}

func readTestPacket(r io.Reader) (id, pktType int32, body string, err error) {
	var sizeBuf [4]byte
	if _, err := io.ReadFull(r, sizeBuf[:]); err != nil {
		return 0, 0, "", err
	}
	size := int32(binary.LittleEndian.Uint32(sizeBuf[:]))
	payload := make([]byte, size)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, 0, "", err
	}
	id = int32(binary.LittleEndian.Uint32(payload[0:4]))
	pktType = int32(binary.LittleEndian.Uint32(payload[4:8]))
	bodyLen := size - 10
	if bodyLen > 0 {
		body = string(payload[8 : 8+bodyLen])
	}
	return id, pktType, body, nil
}

func TestRCONClient_ConnectAndCommand(t *testing.T) {
	srv := newRCONTestServer(t, "secret", func(cmd string) string {
		return "executed: " + cmd
	})
	defer srv.Close()
	go srv.Serve(t)

	client := NewRCONClient(srv.Addr(), "secret")
	ctx := context.Background()

	if err := client.Connect(ctx); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer func() { _ = client.Close() }()

	resp, err := client.Command(ctx, "say hello")
	if err != nil {
		t.Fatalf("Command() error = %v", err)
	}
	if resp != "executed: say hello" {
		t.Errorf("Command() = %q, want %q", resp, "executed: say hello")
	}
}

func TestRCONClient_AuthFailure(t *testing.T) {
	srv := newRCONTestServer(t, "correct", nil)
	defer srv.Close()
	go srv.Serve(t)

	client := NewRCONClient(srv.Addr(), "wrong")
	ctx := context.Background()

	err := client.Connect(ctx)
	if err == nil {
		_ = client.Close()
		t.Fatal("Connect() expected auth failure, got nil")
	}
	if got := err.Error(); got != "rcon authentication failed" {
		t.Errorf("Connect() error = %q, want 'rcon authentication failed'", got)
	}
}

func TestRCONClient_ConnectionRefused(t *testing.T) {
	// Allocate an ephemeral port, then close it so that dialing will fail.
	lc := &net.ListenConfig{}
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatalf("listener Close() error = %v", err)
	}

	client := NewRCONClient(addr, "pass")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	err = client.Connect(ctx)
	if err == nil {
		_ = client.Close()
		t.Fatal("Connect() expected dial error, got nil")
	}
}

func TestRCONClient_CommandNotConnected(t *testing.T) {
	client := NewRCONClient("127.0.0.1:1", "pass")
	_, err := client.Command(context.Background(), "list")
	if err == nil {
		t.Fatal("Command() expected error when not connected, got nil")
	}
}

func TestRCONClient_CloseIdempotent(t *testing.T) {
	// Close on a never-connected client should not error.
	client := NewRCONClient("127.0.0.1:1", "pass")
	if err := client.Close(); err != nil {
		t.Fatalf("Close() on unconnected client error = %v", err)
	}
}

func TestRCONClient_MultipleCommands(t *testing.T) {
	srv := newRCONTestServer(t, "pass", func(cmd string) string {
		return "ok:" + cmd
	})
	defer srv.Close()
	go srv.Serve(t)

	client := NewRCONClient(srv.Addr(), "pass")
	ctx := context.Background()

	if err := client.Connect(ctx); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer func() { _ = client.Close() }()

	for i, cmd := range []string{"list", "say hi", "stop"} {
		resp, err := client.Command(ctx, cmd)
		if err != nil {
			t.Fatalf("Command(%d) error = %v", i, err)
		}
		want := "ok:" + cmd
		if resp != want {
			t.Errorf("Command(%d) = %q, want %q", i, resp, want)
		}
	}
}

func TestRCONClient_ConcurrentCommands(t *testing.T) {
	srv := newRCONTestServer(t, "pass", func(cmd string) string {
		return "resp:" + cmd
	})
	defer srv.Close()
	go srv.Serve(t)

	client := NewRCONClient(srv.Addr(), "pass")
	ctx := context.Background()

	if err := client.Connect(ctx); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer func() { _ = client.Close() }()

	const n = 10
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = client.Command(ctx, "cmd")
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("goroutine %d: Command() error = %v", i, err)
		}
	}
}

func TestRCONClient_EmptyBody(t *testing.T) {
	srv := newRCONTestServer(t, "pass", func(_ string) string {
		return ""
	})
	defer srv.Close()
	go srv.Serve(t)

	client := NewRCONClient(srv.Addr(), "pass")
	ctx := context.Background()

	if err := client.Connect(ctx); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer func() { _ = client.Close() }()

	resp, err := client.Command(ctx, "list")
	if err != nil {
		t.Fatalf("Command() error = %v", err)
	}
	if resp != "" {
		t.Errorf("Command() = %q, want empty", resp)
	}
}

func TestRCONClient_ServerClosesConnection(t *testing.T) {
	// Server accepts, authenticates, then immediately closes the connection.
	lc := &net.ListenConfig{}
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		// Read auth packet and reply with success, then close.
		id, _, _, err := readTestPacket(conn)
		if err != nil {
			_ = conn.Close()
			return
		}
		writeTestPacket(t, conn, id, packetTypeAuthResponse, "")
		// Close immediately so the next Command fails.
		_ = conn.Close()
	}()

	client := NewRCONClient(ln.Addr().String(), "pass")
	ctx := context.Background()

	if err := client.Connect(ctx); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}

	_, err = client.Command(ctx, "list")
	if err == nil {
		t.Fatal("Command() expected error after server closed connection, got nil")
	}
	_ = client.Close()
}

func TestRCONClient_DialCancelledContext(t *testing.T) {
	// Allocate an ephemeral port, then close it.
	lc := &net.ListenConfig{}
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatalf("listener Close() error = %v", err)
	}

	// A cancelled context should prevent dialing.
	client := NewRCONClient(addr, "pass")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err = client.Connect(ctx)
	if err == nil {
		_ = client.Close()
		t.Fatal("Connect() expected error with cancelled context, got nil")
	}
}

func connectedClient(t *testing.T, handler func(string) string) (*rconTestServer, *RCONClient) {
	t.Helper()
	srv := newRCONTestServer(t, "pass", handler)
	t.Cleanup(srv.Close)
	go srv.Serve(t)
	client := NewRCONClient(srv.Addr(), "pass")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Connect(ctx); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return srv, client
}

func command(t *testing.T, c *RCONClient, cmd string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := c.Command(ctx, cmd)
	if err != nil {
		t.Fatalf("Command(%q) error = %v", cmd, err)
	}
	return resp
}

// Paper cuts a reply every 4096 characters (`list` with many players,
// `help`, a long `whitelist list`). The client read only the first packet,
// and the next command found the rest of the reply in its place.
func TestRCONClient_MultiPacketReply(t *testing.T) {
	names := make([]string, 1000)
	for i := range names {
		names[i] = fmt.Sprintf("player%03d", i)
	}
	big := strings.Join(names, ", ")[:10240]
	if n := len(paperChunks(big)); n != 3 {
		t.Fatalf("test reply is %d packets, want 3", n)
	}
	srv, client := connectedClient(t, func(cmd string) string {
		if cmd == "list" {
			return big
		}
		return "echo:" + cmd
	})

	if got := command(t, client, "list"); got != big {
		t.Errorf("Command(list) = %d bytes %q..., want %d bytes", len(got), got[:min(len(got), 40)], len(big))
	}
	if got := command(t, client, "say hi"); got != "echo:say hi" {
		t.Errorf("Command(say hi) = %q, want %q", got, "echo:say hi")
	}
	requests, _, conns := srv.seen()
	if conns != 1 {
		t.Errorf("connections = %d, want 1", conns)
	}
	// auth, then for each command the command and one marker.
	wantTypes := []int32{packetTypeAuth, packetTypeCommand, packetTypeResponse, packetTypeCommand, packetTypeResponse}
	if len(requests) != len(wantTypes) {
		t.Fatalf("requests = %v, want types %v", requests, wantTypes)
	}
	for i, r := range requests {
		if r.pktType != wantTypes[i] {
			t.Errorf("request %d type = %d, want %d", i, r.pktType, wantTypes[i])
		}
	}
}

// A reply that fills its last packet has no short packet to end on, and an
// empty one is a single empty packet.
func TestRCONClient_ReplyFillsLastPacket(t *testing.T) {
	exact := strings.Repeat("x", 2*4096)
	_, client := connectedClient(t, func(cmd string) string {
		if cmd == "exact" {
			return exact
		}
		return ""
	})
	if got := command(t, client, "exact"); got != exact {
		t.Errorf("Command(exact) = %d bytes, want %d", len(got), len(exact))
	}
	if got := command(t, client, "empty"); got != "" {
		t.Errorf("Command(empty) = %q, want empty", got)
	}
}

// Paper counts 4096 UTF-16 characters per packet, not bytes: a packet of
// accented text is 8 KiB and one of CJK 12 KiB. The client refused any body
// past 4096 bytes.
func TestRCONClient_MultiBytePackets(t *testing.T) {
	reply := strings.Repeat("é", 5000) + strings.Repeat("世", 5000)
	_, client := connectedClient(t, func(string) string { return reply })
	if got := command(t, client, "list"); got != reply {
		t.Errorf("Command() = %d bytes, want %d", len(got), len(reply))
	}
}

// Through Manager.SendCommand: the leftover packets of a long reply made the
// next command look desynchronized, and the reconnect path sent it again.
func TestManager_SendCommand_LongReplyDoesNotRepeatNextCommand(t *testing.T) {
	big := strings.Repeat("a", 9000)
	srv := newRCONTestServer(t, "pass", func(cmd string) string {
		if cmd == "help" {
			return big
		}
		return "ok"
	})
	defer srv.Close()
	go srv.Serve(t)

	mgr := NewManager(platform.NewMockRunner(), "podman", "minecraft", srv.Addr(), "pass")
	defer func() { _ = mgr.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, cmd := range []string{"help", "say once"} {
		if err := mgr.SendCommand(ctx, cmd); err != nil {
			t.Fatalf("SendCommand(%q) error = %v", cmd, err)
		}
	}
	_, commands, conns := srv.seen()
	if want := []string{"help", "say once"}; strings.Join(commands, "|") != strings.Join(want, "|") {
		t.Errorf("server ran %q, want %q", commands, want)
	}
	if conns != 1 {
		t.Errorf("connections = %d, want 1", conns)
	}
}

// The id field is a signed 32-bit integer. Past 2^31 - 1 the counter went
// negative, through -1 (the server's "wrong password") and 0.
func TestRCONClient_RequestIDWraps(t *testing.T) {
	srv, client := connectedClient(t, func(cmd string) string { return "echo:" + cmd })
	client.reqID.Store(math.MaxInt32 - 2)

	for _, cmd := range []string{"a", "b", "c"} {
		if got := command(t, client, cmd); got != "echo:"+cmd {
			t.Errorf("Command(%q) = %q", cmd, got)
		}
	}
	requests, _, _ := srv.seen()
	var ids []int32
	for _, r := range requests[1:] {
		ids = append(ids, r.id)
	}
	// a, marker, b, marker, c, marker
	want := []int32{math.MaxInt32 - 1, math.MaxInt32, 1, 2, 3, 4}
	if fmt.Sprint(ids) != fmt.Sprint(want) {
		t.Errorf("request ids = %v, want %v", ids, want)
	}
}

func TestRCONClient_NextIDStaysPositive(t *testing.T) {
	c := &RCONClient{}
	for _, start := range []int32{math.MaxInt32, math.MinInt32, -2, -1, 0} {
		c.reqID.Store(start)
		if got := c.nextID(); got != 1 {
			t.Errorf("nextID() after %d = %d, want 1", start, got)
		}
	}
}

// A peer that keeps sending packets for the command, with no deadline set,
// must not grow the reply without end.
func TestRCONClient_ReplyTooLarge(t *testing.T) {
	_, client := connectedClient(t, func(string) string { return strings.Repeat("z", maxRCONResponseSize+1) })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := client.Command(ctx, "list"); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("Command() error = %v, want reply too large", err)
	}
}

// An auth response packet whose request ID matches neither the sent auth ID
// nor -1 must be rejected as an auth failure, not accepted as authenticated.
func TestRCONClient_AuthResponseIDMismatch(t *testing.T) {
	lc := &net.ListenConfig{}
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		id, _, _, err := readTestPacket(conn)
		if err != nil {
			return
		}
		// Reply with an auth response packet carrying a mismatched positive ID.
		writeTestPacket(t, conn, id+1, packetTypeAuthResponse, "")
	}()

	client := NewRCONClient(ln.Addr().String(), "secret")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	err = client.Connect(ctx)
	if err == nil {
		_ = client.Close()
		t.Fatal("Connect() accepted an auth response with mismatched ID, want error")
	}
	if !strings.Contains(err.Error(), "response ID mismatch") {
		t.Errorf("Connect() error = %q, want response ID mismatch", err.Error())
	}
}
