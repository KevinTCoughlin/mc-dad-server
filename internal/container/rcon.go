package container

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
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

	// maxRequestID is the largest request id. Ids stay positive: the server
	// answers a wrong password with -1. After this the counter wraps to 1.
	maxRequestID int32 = math.MaxInt32
)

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
	if err := r.writePacket(id, packetTypeAuth, r.password); err != nil {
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
	if respType == packetTypeAuthResponse && respID == -1 {
		_ = conn.Close()
		r.conn = nil
		return fmt.Errorf("rcon authentication failed")
	}

	// Some servers send an empty command-response packet before the real
	// auth response. Only read the second packet when the first was NOT
	// an auth response (and therefore not a failure).
	if respType != packetTypeAuthResponse {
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
	}

	return nil
}

// Command sends a command and returns the response body.
func (r *RCONClient) Command(ctx context.Context, cmd string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.conn == nil {
		return "", fmt.Errorf("rcon not connected")
	}

	if deadline, ok := ctx.Deadline(); ok {
		// conn, not r.conn: a failed command sets r.conn to nil before this
		// deferred reset runs.
		conn := r.conn
		_ = conn.SetDeadline(deadline)
		defer func() { _ = conn.SetDeadline(time.Time{}) }()
	}

	id := r.nextID()
	if err := r.writePacket(id, packetTypeCommand, cmd); err != nil {
		r.closeLocked()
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
				if err := r.writePacket(marker, packetTypeResponse, ""); err != nil {
					r.closeLocked()
					return "", fmt.Errorf("rcon command write: %w", err)
				}
			}
		default:
			// The stream is out of step with the request sequence: a
			// response for another request is still queued. Every later read
			// on this connection would inherit the skew, so drop it: the
			// caller's reconnect path recognises ErrDesynchronized and
			// starts fresh.
			r.closeLocked()
			return "", fmt.Errorf("%w: got response ID %d, want %d", ErrDesynchronized, respID, id)
		}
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

func (r *RCONClient) writePacket(id, pktType int32, body string) error {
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

	_, err := r.conn.Write(buf)
	return err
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
