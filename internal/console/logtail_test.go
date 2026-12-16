package console

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadFromOffsetReturnsEveryLineOfABurst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "latest.log")
	if err := os.WriteFile(path, []byte("old\none\ntwo\nthree\npart"), 0o644); err != nil {
		t.Fatal(err)
	}

	offset := int64(len("old\n"))
	var got []string
	for range 3 {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		msg := readFromOffset(ctx, path, offset)
		cancel()
		read, ok := msg.(logReadMsg)
		if !ok {
			t.Fatalf("after %q: no line (got %T)", got, msg)
		}
		got = append(got, read.line)
		offset = read.offset
	}
	if want := []string{"one", "two", "three"}; !equal(got, want) {
		t.Fatalf("lines = %q, want %q", got, want)
	}

	// "part" has no newline yet: it is not a line until one is written.
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if msg := readFromOffset(ctx, path, offset); msg != nil {
		t.Fatalf("unfinished line returned early: %#v", msg)
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// A line longer than scanBufMax, finished or not, comes in pieces of at most
// scanBufMax bytes. Before, a finished one was read whole however long, and
// an unfinished one with the rest of the file.
func TestReadFromOffsetReadsALongLineInPieces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "latest.log")
	long := strings.Repeat("x", 3*scanBufMax+5)
	if err := os.WriteFile(path, []byte(long+"\nnext\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var offset int64
	var got strings.Builder
	for got.Len() < len(long) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		msg := readFromOffset(ctx, path, offset)
		cancel()
		read, ok := msg.(logReadMsg)
		if !ok {
			t.Fatalf("after %d bytes: no line (got %T)", got.Len(), msg)
		}
		if len(read.line) > scanBufMax {
			t.Fatalf("a piece of %d bytes, more than %d", len(read.line), scanBufMax)
		}
		got.WriteString(read.line)
		offset = read.offset
	}
	if got.String() != long {
		t.Fatalf("pieces joined are %d bytes, want the %d-byte line", got.Len(), len(long))
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if read, ok := readFromOffset(ctx, path, offset).(logReadMsg); !ok || read.line != "next" {
		t.Fatalf("the line after the long one: %#v", read)
	}
}
