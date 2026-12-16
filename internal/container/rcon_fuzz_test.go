package container

// Fuzz targets for the RCON client's framing. `go test` runs the seeds; to
// fuzz one target:
//
//	go test ./internal/container -run '^$' -fuzz '^FuzzCommandReply$' -fuzztime 3m

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// fuzzPacket encodes a packet with whatever size field the caller wants.
func fuzzPacket(size, id, typ int32, body string) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, size)
	_ = binary.Write(&buf, binary.LittleEndian, id)
	_ = binary.Write(&buf, binary.LittleEndian, typ)
	buf.WriteString(body)
	buf.Write([]byte{0, 0})
	return buf.Bytes()
}

// fuzzReply is a well-formed packet: the size field matches the body.
func fuzzReply(id int32, body string) []byte {
	return fuzzPacket(int32(10+len(body)), id, packetTypeResponse, body)
}

// Whatever the server sends, readPacket returns an error or a packet whose
// body fits the limit. It never panics or allocates past the limit.
func FuzzReadPacket(f *testing.F) {
	f.Add(fuzzPacket(14, 1, 0, "ping"))
	f.Add(fuzzPacket(-1, 1, 0, ""))
	f.Add(fuzzPacket(9, 1, 0, ""))
	f.Add(fuzzPacket(10, 1, 0, ""))
	f.Add(fuzzPacket(maxRCONBodySize+10, 1, 0, strings.Repeat("世", maxRCONBodySize/3)))
	f.Add(fuzzPacket(maxRCONBodySize+11, 1, 0, ""))
	f.Add(fuzzPacket(30, 1, 0, "claims more than it has"))
	f.Add([]byte{0xff, 0xff, 0xff, 0x7f})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		a, b := net.Pipe()
		defer func() { _ = a.Close() }()
		go func() { _, _ = b.Write(data); _ = b.Close() }()
		_ = a.SetDeadline(time.Now().Add(2 * time.Second))
		c := &RCONClient{conn: a}
		_, _, body, err := c.readPacket()
		if err == nil && len(body) > maxRCONBodySize {
			t.Fatalf("body of %d bytes", len(body))
		}
	})
}

// A command written by writePacket reads back unchanged, whatever its bytes.
func FuzzPacketRoundTrip(f *testing.F) {
	f.Add(int32(1), "say hello")
	f.Add(int32(-1), "")
	f.Add(int32(2147483647), "list")
	f.Add(int32(7), "tellraw @a [\"\",{\"text\":\"a\\\"b\"}]")
	f.Add(int32(3), "say é世😀")
	f.Fuzz(func(t *testing.T, id int32, cmd string) {
		if len(cmd) > maxRCONBodySize {
			return
		}
		a, b := net.Pipe()
		defer func() { _ = a.Close() }()
		defer func() { _ = b.Close() }()
		w := &RCONClient{conn: a}
		r := &RCONClient{conn: b}
		go func() { _, _ = w.writePacket(id, packetTypeCommand, cmd) }()
		_ = b.SetDeadline(time.Now().Add(2 * time.Second))
		gotID, gotType, gotBody, err := r.readPacket()
		if err != nil || gotID != id || gotType != packetTypeCommand || gotBody != cmd {
			t.Fatalf("round trip: id %d type %d body %q err %v; want %d %d %q", gotID, gotType, gotBody, err, id, packetTypeCommand, cmd)
		}
	})
}

// Ids a fresh client gives its first command and that command's marker.
const (
	fuzzCommandID int32 = 1
	fuzzMarkerID  int32 = 2
)

// referenceReply is what Command must return for a server that sends
// stream in answer to the first command: the bodies of the command's
// response packets, joined, up to the answer to the marker. ok is false
// when Command must fail instead.
func referenceReply(stream []byte) (reply string, ok bool) {
	var out []byte
	started := false
	for {
		if len(stream) < 4 {
			return "", false
		}
		size := int32(binary.LittleEndian.Uint32(stream))
		if size < 10 || size > maxRCONBodySize+10 || len(stream) < 4+int(size) {
			return "", false
		}
		id := int32(binary.LittleEndian.Uint32(stream[4:]))
		typ := int32(binary.LittleEndian.Uint32(stream[8:]))
		body := stream[12 : 12+size-10]
		stream = stream[4+size:]
		switch {
		case started && id == fuzzMarkerID:
			return string(out), true
		case id == fuzzCommandID && typ == packetTypeResponse:
			if len(out)+len(body) > maxRCONResponseSize {
				return "", false
			}
			out = append(out, body...)
			started = true
		default:
			return "", false
		}
	}
}

// Whatever the server sends back for a command, Command returns exactly the
// reply referenceReply reads from it, or an error after which the
// connection is closed, so no later command reads what was left.
func FuzzCommandReply(f *testing.F) {
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	marker := fuzzReply(fuzzMarkerID, "Unknown request 0")
	long := strings.Repeat("player, ", 1280)
	f.Add(join(fuzzReply(fuzzCommandID, "There are 0 of a max of 20 players online: "), marker))
	f.Add(join(fuzzReply(fuzzCommandID, ""), marker))
	// 10 KiB in three packets, cut where Paper cuts.
	f.Add(join(fuzzReply(fuzzCommandID, long[:4096]), fuzzReply(fuzzCommandID, long[4096:8192]), fuzzReply(fuzzCommandID, long[8192:]), marker))
	// A reply that fills its last packet.
	f.Add(join(fuzzReply(fuzzCommandID, long[:4096]), marker))
	// One character cut between two packets.
	f.Add(join(fuzzReply(fuzzCommandID, "a\xe4\xb8"), fuzzReply(fuzzCommandID, "\x96b"), marker))
	// The marker's answer before any reply, another request's packet, an
	// auth-type packet, and a stream that stops partway.
	f.Add(join(marker, fuzzReply(fuzzCommandID, "late")))
	f.Add(join(fuzzReply(fuzzCommandID, "a"), fuzzReply(7, "other"), marker))
	f.Add(join(fuzzPacket(10, fuzzCommandID, packetTypeAuthResponse, ""), marker))
	f.Add(fuzzReply(fuzzCommandID, "no marker answer"))
	f.Add(fuzzReply(fuzzCommandID, "cut")[:10])
	f.Fuzz(func(t *testing.T, stream []byte) {
		a, b := net.Pipe()
		defer func() { _ = a.Close() }()
		defer func() { _ = b.Close() }()
		// The server side: read the command, then send stream while reading
		// the marker. Command checks the connection is still open before it
		// writes, so the stream must not arrive before the command.
		go func() {
			if _, _, _, err := readTestPacket(b); err != nil {
				return
			}
			go func() { _, _ = io.Copy(io.Discard, b) }()
			_, _ = b.Write(stream)
			_ = b.Close()
		}()

		c := &RCONClient{conn: a}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		got, err := c.Command(ctx, "list")

		want, ok := referenceReply(stream)
		switch {
		case ok && err != nil:
			t.Fatalf("Command() error = %v, want %d bytes", err, len(want))
		case ok && got != want:
			t.Fatalf("Command() = %d bytes, want %d", len(got), len(want))
		case !ok && err == nil:
			t.Fatalf("Command() = %d bytes, want an error", len(got))
		case !ok && c.conn != nil:
			t.Fatalf("Command() failed with %v and left the connection open", err)
		}
	})
}
