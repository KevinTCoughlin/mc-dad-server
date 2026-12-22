package container

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Source RCON protocol packet types.
const (
	packetTypeAuth int32 = 3

	// packetTypeAuthResponse and packetTypeCommand both use value 2 per the
	// Source RCON protocol spec. Callers distinguish them by context (auth
	// phase vs command phase) and request ID.
	packetTypeAuthResponse int32 = 2
	packetTypeCommand      int32 = 2

	packetTypeResponse int32 = 0

	// maxRCONBodySize is the largest packet body accepted, in bytes. The
	// server cuts a reply every 4096 UTF-16 characters
	// (RconClient.sendCmdResponse), and one character is at most 3 bytes of
	// UTF-8, so a full packet of accented text is past 4096 bytes.
	maxRCONBodySize = 3 * 4096

	// maxRCONResponseSize caps a whole reply, all packets joined. A real
	// one (`minecraft:help`, a long `whitelist list`) is a few tens of KiB.
	// A peer that keeps sending must not grow the buffer without end when
	// the caller set no deadline.
	maxRCONResponseSize = 1 << 20

	// maxRCONCommandSize is the longest command body sent, in bytes. The
	// server reads a request into a 1460-byte buffer and drops the
	// connection unless that one read holds the whole packet: 14 bytes of
	// framing and the body.
	maxRCONCommandSize = 1460 - 14

	// maxRequestID is the largest request id. Ids stay positive: the server
	// answers a wrong password with -1. After this the counter wraps to 1.
	maxRequestID int32 = math.MaxInt32

	// staleProbeWait is how long Command reads from the connection before
	// it writes, to see whether the server has closed it. The server sends
	// nothing between replies, so a live connection only times out.
	staleProbeWait = time.Millisecond
)

// ErrNotSent reports that Command failed before any byte of the command
// went out: the client was not connected, the connection was found closed
// before the write, or the write itself was refused. The server cannot have
// run the command, so sending it again on a new connection is safe. Any
// other error from Command after it started writing may follow a command
// the server ran, and the command must not be sent again.
var ErrNotSent = errors.New("rcon command not sent")

// ErrInvalidCommand reports a command the server could not run as given,
// so it is not sent: one with a NUL or a line break, or longer than
// maxRCONCommandSize.
var ErrInvalidCommand = errors.New("rcon command refused")

// ErrDesynchronized reports that a response arrived for a different request
// than the one just sent, leaving the connection unusable.
var ErrDesynchronized = errors.New("rcon stream desynchronized")

// RCONClient implements the Source RCON protocol for communicating with a
// Minecraft server. It supports concurrent Command calls after Connect
// returns, but Connect and Close must be externally synchronized.
type RCONClient struct {
	addr     string
	password string
	conn     net.Conn
	mu       sync.Mutex
	reqID    atomic.Int32
}

// NewRCONClient creates a new RCON client for the given address and password.
func NewRCONClient(addr, password string) *RCONClient {
	return &RCONClient{
		addr:     addr,
		password: password,
	}
}

// Connect dials the RCON server and authenticates.
func (r *RCONClient) Connect(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", r.addr)
	if err != nil {
		return fmt.Errorf("rcon dial: %w", err)
	}
	r.conn = conn

	// Apply a deadline for the auth handshake so we don't block forever
	// if the server accepts the connection but never responds.
	authDeadline := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(authDeadline) {
		authDeadline = d
	}
	_ = conn.SetDeadline(authDeadline)
	defer func() { _ = conn.SetDeadline(time.Time{}) }()

	// Authenticate.
	id := r.nextID()
	if _, err := r.writePacket(id, packetTypeAuth, r.password); err != nil {
		_ = conn.Close()
		r.conn = nil
		return fmt.Errorf("rcon auth write: %w", err)
	}

	respID, respType, _, err := r.readPacket()
	if err != nil {
		_ = conn.Close()
		r.conn = nil
		return fmt.Errorf("rcon auth read: %w", err)
	}

	// Minecraft sends an auth response with the request ID on success,
	// or -1 on failure.
	if respType == packetTypeAuthResponse {
		if respID == -1 {
			_ = conn.Close()
			r.conn = nil
			return fmt.Errorf("rcon authentication failed")
		}
		if respID != id {
			_ = conn.Close()
			r.conn = nil
			return fmt.Errorf("rcon authentication failed: response ID mismatch")
		}
		return nil
	}

	// Some servers send an empty command-response packet before the real
	// auth response. Only read the second packet when the first was NOT
	// an auth response (and therefore not a failure).
	respID, respType, _, err = r.readPacket()
	if err != nil {
		_ = conn.Close()
		r.conn = nil
		return fmt.Errorf("rcon auth read (2nd): %w", err)
	}
	if respType != packetTypeAuthResponse {
		_ = conn.Close()
		r.conn = nil
		return fmt.Errorf("rcon authentication failed: unexpected packet type %d", respType)
	}
	if respID == -1 {
		_ = conn.Close()
		r.conn = nil
		return fmt.Errorf("rcon authentication failed")
	}
	if respID != id {
		_ = conn.Close()
		r.conn = nil
		return fmt.Errorf("rcon authentication failed: response ID mismatch")
	}

	return nil
}

// Command sends a command and returns the response body. It returns when
// ctx is done, whether or not ctx has a deadline.
func (r *RCONClient) Command(ctx context.Context, cmd string) (string, error) {
	// The server reads a command up to its first NUL, so what runs would not
	// be what the caller looked at; a line break writes a second line to
	// the server log; and a longer command makes the server drop the
	// connection, which the caller would take for a broken one and send it
	// again. The Bun sidecar's client refuses the same.
	if strings.ContainsAny(cmd, "\x00\r\n") {
		return "", fmt.Errorf("%w: it contains a NUL or a line break", ErrInvalidCommand)
	}
	if len(cmd) > maxRCONCommandSize {
		return "", fmt.Errorf("%w: %d bytes, the server accepts %d", ErrInvalidCommand, len(cmd), maxRCONCommandSize)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.conn == nil {
		return "", fmt.Errorf("%w: rcon not connected", ErrNotSent)
	}
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	// A connection the server closed since the last command (a restart, an
	// idle timeout) is found here, before the command goes out, so the
	// caller can send it on a new connection. Once the command is written,
	// a failure is no proof the server did not run it.
	if err := r.probeLocked(); err != nil {
		r.closeLocked()
		return "", fmt.Errorf("%w: connection unusable: %w", ErrNotSent, err)
	}

	// conn, not r.conn: a failed command sets r.conn to nil before these
	// deferred calls run. The deadline is set every time, none if ctx has
	// none, so a deadline a cancelled command left behind can't fail this
	// one. A ctx cancelled without a deadline ends a read or write that
	// would otherwise wait for ever, and Close with it, which waits for mu.
	conn := r.conn
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	defer func() { _ = conn.SetDeadline(time.Time{}) }()
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()

	id := r.nextID()
	if n, err := r.writePacket(id, packetTypeCommand, cmd); err != nil {
		r.closeLocked()
		if n == 0 {
			// The kernel took none of it, so none of it reached the server.
			return "", fmt.Errorf("%w: rcon command write: %w", ErrNotSent, err)
		}
		return "", fmt.Errorf("rcon command write: %w", err)
	}

	// A reply longer than 4096 characters comes in several packets, and
	// nothing marks the last one: it can be exactly 4096 characters too. The
	// server handles one request at a time and writes every packet of a
	// reply before it reads the next request. So once the first packet is
	// here, a marker follows: a SERVERDATA_RESPONSE_VALUE packet, which the
	// server answers with "Unknown request 0" under the marker's id. The
	// packets before that answer are the reply. The marker waits for the
	// first packet because, written right behind the command, it could reach
	// the server in the same read, and the server closes the connection for
	// that.
	var reply strings.Builder
	marker := int32(0)
	for {
		respID, respType, body, err := r.readPacket()
		if err != nil {
			// Part of a reply may still be on its way: the stream position
			// is lost.
			r.closeLocked()
			if ctxErr := ctx.Err(); ctxErr != nil {
				return "", fmt.Errorf("rcon command read: %w (%w)", ctxErr, err)
			}
			return "", fmt.Errorf("rcon command read: %w", err)
		}
		switch {
		case marker != 0 && respID == marker:
			return reply.String(), nil
		case respID == id && respType == packetTypeResponse:
			if reply.Len()+len(body) > maxRCONResponseSize {
				r.closeLocked()
				return "", fmt.Errorf("rcon response larger than %d bytes", maxRCONResponseSize)
			}
			reply.WriteString(body)
			if marker == 0 {
				marker = r.nextID()
				if _, err := r.writePacket(marker, packetTypeResponse, ""); err != nil {
					r.closeLocked()
					return "", fmt.Errorf("rcon command write: %w", err)
				}
			}
		default:
			// The stream is out of step with the request sequence: a
			// response for another request is still queued. Every later read
			// on this connection would inherit the skew, so drop it. The
			// command went out, so it is not sent again.
			r.closeLocked()
			return "", fmt.Errorf("%w: got response ID %d, want %d", ErrDesynchronized, respID, id)
		}
	}
}

// probeLocked reports an error when the connection can no longer carry a
// command: the server closed or reset it, or sent bytes nobody asked for,
// which leave the stream out of step. A live, idle connection has nothing
// to read, and the read only times out. Must be called with r.mu held.
func (r *RCONClient) probeLocked() error {
	_ = r.conn.SetReadDeadline(time.Now().Add(staleProbeWait))
	var b [1]byte
	n, err := r.conn.Read(b[:])
	_ = r.conn.SetReadDeadline(time.Time{})
	switch {
	case n > 0:
		return fmt.Errorf("%w: unexpected bytes before the command", ErrDesynchronized)
	case err == nil, errors.Is(err, os.ErrDeadlineExceeded):
		return nil
	default:
		return err
	}
}

// closeLocked closes the connection. Must be called with r.mu held.
func (r *RCONClient) closeLocked() {
	if r.conn == nil {
		return
	}
	_ = r.conn.Close()
	r.conn = nil
}

// Close closes the underlying connection.
func (r *RCONClient) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.conn == nil {
		return nil
	}

	err := r.conn.Close()
	r.conn = nil
	return err
}

// nextID returns the next request id, from 1 to maxRequestID and round
// again. An id comes back only after 2^31 - 1 others, so a marker's id is
// never one a command in flight uses.
func (r *RCONClient) nextID() int32 {
	for {
		cur := r.reqID.Load()
		next := cur + 1
		if cur >= maxRequestID || cur < 0 {
			next = 1
		}
		if r.reqID.CompareAndSwap(cur, next) {
			return next
		}
	}
}

// writePacket writes one packet and returns how many of its bytes the
// connection took.
func (r *RCONClient) writePacket(id, pktType int32, body string) (int, error) {
	bodyBytes := []byte(body)
	// Packet layout: 4 (size) + 4 (id) + 4 (type) + body + 2 (null terminators)
	size := int32(4 + 4 + len(bodyBytes) + 2)
	buf := make([]byte, 4+size)
	binary.LittleEndian.PutUint32(buf[0:4], uint32(size))
	binary.LittleEndian.PutUint32(buf[4:8], uint32(id))
	binary.LittleEndian.PutUint32(buf[8:12], uint32(pktType))
	copy(buf[12:], bodyBytes)
	buf[12+len(bodyBytes)] = 0
	buf[13+len(bodyBytes)] = 0

	return r.conn.Write(buf)
}

func (r *RCONClient) readPacket() (id, pktType int32, body string, err error) {
	// Read the 4-byte size prefix.
	var sizeBuf [4]byte
	if _, err := io.ReadFull(r.conn, sizeBuf[:]); err != nil {
		return 0, 0, "", err
	}
	size := int32(binary.LittleEndian.Uint32(sizeBuf[:]))
	if size < 10 || size > maxRCONBodySize+10 {
		return 0, 0, "", fmt.Errorf("rcon packet size out of range: %d", size)
	}

	payload := make([]byte, size)
	if _, err := io.ReadFull(r.conn, payload); err != nil {
		return 0, 0, "", err
	}

	id = int32(binary.LittleEndian.Uint32(payload[0:4]))
	pktType = int32(binary.LittleEndian.Uint32(payload[4:8]))
	// Body is everything between the type field and the two null terminators.
	bodyLen := size - 10
	if bodyLen > 0 {
		body = string(payload[8 : 8+bodyLen])
	}

	return id, pktType, body, nil
}
