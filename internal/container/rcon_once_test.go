package container

import (
	"context"
	"errors"
	"net"
	"syscall"
	"testing"
	"time"
)

// count reports how many times the server ran cmd.
func count(commands []string, cmd string) int {
	n := 0
	for _, c := range commands {
		if c == cmd {
			n++
		}
	}
	return n
}

// The server runs a command and then drops the connection before it
// answers, or partway through the answer. SendCommand used to take that for
// a stale connection and send the command again on a new one, so a `give`
// ran twice. Now the error goes to the caller and the command runs once,
// on a fresh connection and on a reused one alike.
func TestManager_SendCommand_NotRepeatedAfterTheServerRanIt(t *testing.T) {
	const give = "give @a diamond 64"
	tests := []struct {
		name    string
		reused  bool
		packets int
	}{
		{name: "fresh connection, no reply", packets: 0},
		{name: "reused connection, no reply", reused: true, packets: 0},
		{name: "reused connection, part of the reply", reused: true, packets: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newRCONTestServer(t, "pass", func(string) string { return "Gave 64 [Diamond] to Steve" })
			srv.hangUp = func(cmd string) (int, bool) { return tt.packets, cmd == give }
			defer srv.Close()
			go srv.Serve(t)

			mgr := NewManager(nil, "podman", "minecraft", srv.Addr(), "pass")
			defer func() { _ = mgr.Close() }()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			if tt.reused {
				if err := mgr.SendCommand(ctx, "list"); err != nil {
					t.Fatalf("SendCommand(list) error = %v", err)
				}
			}
			err := mgr.SendCommand(ctx, give)
			if err == nil {
				t.Fatal("SendCommand() = nil, want the dropped connection's error")
			}
			if errors.Is(err, ErrNotSent) {
				t.Errorf("SendCommand() error = %v, which claims the command was not sent", err)
			}
			if _, commands, _ := srv.seen(); count(commands, give) != 1 {
				t.Fatalf("server ran %q %d times, want once (all: %q)", give, count(commands, give), commands)
			}

			// The next command dials a new connection, and the earlier one
			// is still not repeated.
			if err := mgr.SendCommand(ctx, "list"); err != nil {
				t.Fatalf("SendCommand(list) after the drop error = %v", err)
			}
			if _, commands, _ := srv.seen(); count(commands, give) != 1 {
				t.Errorf("server ran %q %d times, want once", give, count(commands, give))
			}
		})
	}
}

// A reused connection that the server closed since the last command (an
// idle timeout, a restart) is found before the command is written, so the
// command is sent on a new connection and runs exactly once.
func TestManager_SendCommand_ResendsOnAStaleConnection(t *testing.T) {
	const give = "give @a diamond 64"
	srv := newRCONTestServer(t, "pass", func(string) string { return "ok" })
	defer srv.Close()
	go srv.Serve(t)

	mgr := NewManager(nil, "podman", "minecraft", srv.Addr(), "pass")
	defer func() { _ = mgr.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := mgr.SendCommand(ctx, "list"); err != nil {
		t.Fatalf("SendCommand(list) error = %v", err)
	}
	srv.dropConns()
	time.Sleep(50 * time.Millisecond) // let the close reach the client

	if err := mgr.SendCommand(ctx, give); err != nil {
		t.Fatalf("SendCommand() on a stale connection error = %v", err)
	}
	_, commands, conns := srv.seen()
	if count(commands, give) != 1 || conns != 2 {
		t.Errorf("server ran %q %d times on %d connections, want once on 2", give, count(commands, give), conns)
	}
}

// Command reports ErrNotSent for a connection the server already closed,
// and writes nothing to it.
func TestRCONClient_StaleConnectionIsNotSent(t *testing.T) {
	srv, client := connectedClient(t, func(string) string { return "ok" })
	command(t, client, "list")
	srv.dropConns()
	time.Sleep(50 * time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.Command(ctx, "give @a diamond"); !errors.Is(err, ErrNotSent) {
		t.Fatalf("Command() error = %v, want ErrNotSent", err)
	}
	if _, commands, _ := srv.seen(); len(commands) != 1 {
		t.Errorf("server ran %q, want only the first list", commands)
	}
	if _, err := client.Command(ctx, "list"); !errors.Is(err, ErrNotSent) {
		t.Errorf("Command() after the close error = %v, want ErrNotSent (not connected)", err)
	}
}

// Bytes waiting on the connection before a command, which no request asked
// for, put the stream out of step. The command is not written, and the
// error says so.
func TestRCONClient_UnexpectedBytesBeforeTheCommand(t *testing.T) {
	a, b := net.Pipe()
	defer func() { _ = b.Close() }()
	// The write fails once the client closes its end; wait for it, so it
	// doesn't log through t after the test has ended.
	wrote := make(chan struct{})
	defer func() { <-wrote }()
	go func() {
		defer close(wrote)
		writeTestPacket(t, b, 99, packetTypeResponse, "stray")
	}()
	c := &RCONClient{conn: a}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := c.Command(ctx, "give @a diamond")
	if !errors.Is(err, ErrNotSent) || !errors.Is(err, ErrDesynchronized) {
		t.Fatalf("Command() error = %v, want ErrNotSent and ErrDesynchronized", err)
	}
	if c.conn != nil {
		t.Error("Command() left the out-of-step connection open")
	}
}

// writeConn is a live connection whose Write fails after taking n bytes.
type writeConn struct {
	net.Conn
	n int
}

func (w writeConn) Write([]byte) (int, error) { return w.n, syscall.EPIPE }

// A write the connection refused outright sent nothing, so it is ErrNotSent.
// One that took some bytes first may have reached the server, so it is not.
func TestRCONClient_WriteFailure(t *testing.T) {
	tests := []struct {
		taken   int
		notSent bool
	}{
		{taken: 0, notSent: true},
		{taken: 1, notSent: false},
		{taken: 13, notSent: false},
	}
	for _, tt := range tests {
		a, b := net.Pipe()
		c := &RCONClient{conn: writeConn{Conn: a, n: tt.taken}}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err := c.Command(ctx, "give @a diamond")
		cancel()
		_ = b.Close()
		_ = a.Close()
		if err == nil || errors.Is(err, ErrNotSent) != tt.notSent {
			t.Errorf("write taking %d bytes: Command() error = %v, want ErrNotSent %v", tt.taken, err, tt.notSent)
		}
		if c.conn != nil {
			t.Errorf("write taking %d bytes: Command() left the connection open", tt.taken)
		}
	}
}
