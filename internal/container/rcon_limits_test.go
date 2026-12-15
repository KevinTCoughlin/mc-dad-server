package container

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// A command the server can't run as given is refused before it is sent, and
// the connection stays usable. Before, a command past 1446 bytes made the
// server drop the connection, and Manager.SendCommand sent it again.
func TestRCONClient_RefusesWhatTheServerCannotRun(t *testing.T) {
	srv := newRCONTestServer(t, "pass", func(cmd string) string { return "ok" })
	defer srv.Close()
	go srv.Serve(t)

	client := NewRCONClient(srv.Addr(), "pass")
	ctx := context.Background()
	if err := client.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()

	for _, cmd := range []string{
		"say hi\nop mallory", "say hi\rop mallory", "say hi\x00op mallory",
		"say " + strings.Repeat("x", maxRCONCommandSize-3),
		"say " + strings.Repeat("é", 800),
	} {
		if _, err := client.Command(ctx, cmd); !errors.Is(err, ErrInvalidCommand) {
			t.Errorf("Command(%.20q... %d bytes) error = %v, want ErrInvalidCommand", cmd, len(cmd), err)
		}
	}
	longest := "say " + strings.Repeat("x", maxRCONCommandSize-4)
	for _, cmd := range []string{longest, "say §6gold §r and ü"} {
		if got, err := client.Command(ctx, cmd); err != nil || got != "ok" {
			t.Errorf("Command(%d bytes) = %q, %v", len(cmd), got, err)
		}
	}
	_, commands, conns := srv.seen()
	if len(commands) != 2 || conns != 1 {
		t.Errorf("server ran %d commands on %d connections, want 2 on 1", len(commands), conns)
	}
}

// Through the manager, a refused command is not sent again on a new
// connection: it is not a connection error.
func TestManager_SendCommand_RefusedCommandIsNotRetried(t *testing.T) {
	srv := newRCONTestServer(t, "pass", nil)
	defer srv.Close()
	go srv.Serve(t)

	mgr := NewManager(nil, "podman", "minecraft", srv.Addr(), "pass")
	defer func() { _ = mgr.Close() }()
	if err := mgr.SendCommand(context.Background(), "say "+strings.Repeat("x", 2000)); !errors.Is(err, ErrInvalidCommand) {
		t.Fatalf("SendCommand() error = %v, want ErrInvalidCommand", err)
	}
	if _, commands, conns := srv.seen(); len(commands) != 0 || conns > 1 {
		t.Errorf("server saw %d commands on %d connections", len(commands), conns)
	}
}

// A command whose ctx is cancelled returns, though ctx has no deadline and
// the server never answers; and Close, which waits for it, returns too.
// Before, Command waited for the reply for ever.
func TestRCONClient_CommandReturnsWhenCancelled(t *testing.T) {
	hold := make(chan struct{})
	defer close(hold)
	srv := newRCONTestServer(t, "pass", func(string) string {
		<-hold
		return ""
	})
	defer srv.Close()
	go srv.Serve(t)

	client := NewRCONClient(srv.Addr(), "pass")
	if err := client.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := client.Command(ctx, "list")
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Command() error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Command() did not return once its ctx was cancelled")
	}
	closed := make(chan struct{})
	go func() { _ = client.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close() hung")
	}
}

// Through the manager, a command cancelled in flight is not sent again on a
// new connection.
func TestManager_SendCommand_CancelledIsNotRetried(t *testing.T) {
	hold := make(chan struct{})
	defer close(hold)
	srv := newRCONTestServer(t, "pass", func(string) string {
		<-hold
		return ""
	})
	defer srv.Close()
	go srv.Serve(t)

	mgr := NewManager(nil, "podman", "minecraft", srv.Addr(), "pass")
	defer func() { _ = mgr.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	done := make(chan error, 1)
	go func() { done <- mgr.SendCommand(ctx, "give @a diamond") }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("SendCommand() error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SendCommand() did not return once its ctx was cancelled")
	}
	if _, commands, _ := srv.seen(); len(commands) != 1 {
		t.Errorf("server got the command %d times, want once", len(commands))
	}
}

// Concurrent commands on one connection each get their own reply, and a
// Close in the middle of them leaves each with a reply or an error, never
// another command's reply.
func TestRCONClient_ConcurrentCommandsAndClose(t *testing.T) {
	srv := newRCONTestServer(t, "pass", func(cmd string) string { return "re: " + cmd })
	defer srv.Close()
	go srv.Serve(t)

	client := NewRCONClient(srv.Addr(), "pass")
	if err := client.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	errs := make(chan error, 64)
	for i := range 64 {
		go func() {
			cmd := "say " + strings.Repeat("x", i)
			got, err := client.Command(ctx, cmd)
			if err == nil && got != "re: "+cmd {
				err = errors.New("got " + got + " for " + cmd)
				errs <- err
				return
			}
			errs <- nil
			if i == 32 {
				_ = client.Close()
			}
		}()
	}
	for range 64 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
}

// Whatever the command, Command either refuses it, sending nothing, or sends
// one packet of at most 1460 bytes whose body is the command, byte for byte,
// so the server runs exactly what the caller looked at.
func FuzzCommandBody(f *testing.F) {
	for _, s := range []string{"list", "say hi\nop x", "say \x00", "tellraw @a {\"text\":\"§6hi\"}", strings.Repeat("é", 723), strings.Repeat("x", maxRCONCommandSize)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, cmd string) {
		a, b := net.Pipe()
		defer func() { _ = a.Close() }()
		defer func() { _ = b.Close() }()
		got := make(chan []string, 1)
		go func() {
			var bodies []string
			defer func() { got <- bodies }()
			for {
				var size [4]byte
				if _, err := io.ReadFull(b, size[:]); err != nil {
					return
				}
				n := binary.LittleEndian.Uint32(size[:])
				if n+4 > 1460 {
					bodies = append(bodies, "TOO LONG")
					return
				}
				payload := make([]byte, n)
				if _, err := io.ReadFull(b, payload); err != nil {
					return
				}
				id := int32(binary.LittleEndian.Uint32(payload))
				typ := int32(binary.LittleEndian.Uint32(payload[4:]))
				if typ == packetTypeCommand {
					bodies = append(bodies, string(payload[8:n-2]))
					writeTestPacket(t, b, id, packetTypeResponse, "ok")
				} else {
					writeTestPacket(t, b, id, packetTypeResponse, "Unknown request 0")
				}
			}
		}()
		c := &RCONClient{conn: a}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		reply, err := c.Command(ctx, cmd)
		_ = a.Close()
		bodies := <-got
		if errors.Is(err, ErrInvalidCommand) {
			if len(bodies) != 0 {
				t.Fatalf("refused %q, but sent %q", cmd, bodies)
			}
			if len(cmd) <= maxRCONCommandSize && !strings.ContainsAny(cmd, "\x00\r\n") {
				t.Fatalf("refused %q: %v", cmd, err)
			}
			return
		}
		if err != nil || reply != "ok" || len(bodies) != 1 || bodies[0] != cmd {
			t.Fatalf("Command(%q) = %q, %v; server got %q", cmd, reply, err, bodies)
		}
	})
}
