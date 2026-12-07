package console

import (
	"context"
	"os"
	"path/filepath"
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
