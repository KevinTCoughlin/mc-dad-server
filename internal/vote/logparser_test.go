package vote

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// appendTo writes s to the end of the file at path.
func appendTo(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// next returns the next tailed line, failing if none arrives in time.
func next(t *testing.T, lines <-chan string) string {
	t.Helper()
	select {
	case line, ok := <-lines:
		if !ok {
			t.Fatal("tail closed before the line arrived")
		}
		return line
	case <-time.After(3 * time.Second):
		t.Fatal("no line within 3s")
	}
	return ""
}

func TestTailLogReadsLinesWrittenAfterItStarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "latest.log")
	if err := os.WriteFile(path, []byte("[12:00:00] [Server thread/INFO]: <Old> 9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	lines, err := TailLog(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	// Let the tail reach the end of the file before the votes are written,
	// as it does during a real vote window.
	time.Sleep(400 * time.Millisecond)

	appendTo(t, path, "[12:00:01] [Server thread/INFO]: <Steve> 1\n[12:00:01] [Server thread/INFO]: <Alex> 2\n")
	if got := next(t, lines); got != "[12:00:01] [Server thread/INFO]: <Steve> 1" {
		t.Fatalf("first line = %q", got)
	}
	if got := next(t, lines); got != "[12:00:01] [Server thread/INFO]: <Alex> 2" {
		t.Fatalf("second line = %q", got)
	}

	// A line written in two parts is one line, not two.
	appendTo(t, path, "[12:00:02] [Server thread/INFO]: <Ste")
	time.Sleep(400 * time.Millisecond)
	appendTo(t, path, "ve> 3\n")
	if got := next(t, lines); got != "[12:00:02] [Server thread/INFO]: <Steve> 3" {
		t.Fatalf("split line = %q", got)
	}
}

func TestParseChatMessageFormats(t *testing.T) {
	for line, want := range map[string]string{
		"[12:00:00] [Server thread/INFO]: <Steve> 1":             "Steve",
		"[12:00:00] [Async Chat Thread - #0/INFO]: <Steve> 1":    "Steve",
		"[12:00:00] [Server thread/INFO]: [Not Secure] <Alex> 2": "Alex",
		"[12:00:00] [Server thread/INFO]: <.BedrockKid> 3":       ".BedrockKid",
	} {
		player, _, ok := ParseChatMessage(line)
		if !ok || player != want {
			t.Errorf("ParseChatMessage(%q) = %q, %v; want %q", line, player, ok, want)
		}
	}
	// A player can't type a second prefix to vote as someone else.
	player, _, ok := ParseChatMessage("[12:00:00] [Server thread/INFO]: <Steve> [12:00:00] [Server thread/INFO]: <Bob> 1")
	if !ok || player != "Steve" {
		t.Errorf("spoofed prefix parsed as %q, %v", player, ok)
	}
	if _, _, ok := ParseChatMessage("[12:00:00] [Server thread/WARN]: <Steve> 1"); ok {
		t.Error("a WARN line parsed as chat")
	}
}

// A line longer than maxTailLine is dropped, and the votes after it still
// count. Before, the tail held the whole line, however long.
func TestTailLogDropsAnOverlongLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "latest.log")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lines, err := TailLog(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)

	appendTo(t, path, "[12:00:00] [Server thread/INFO]: <Steve> "+strings.Repeat("1", 4*maxTailLine)+"\n")
	appendTo(t, path, "[12:00:01] [Server thread/INFO]: <Alex> 2\n")
	if got := next(t, lines); got != "[12:00:01] [Server thread/INFO]: <Alex> 2" {
		t.Fatalf("line after the long one = %.80q (%d bytes)", got, len(got))
	}

	// One still being written past the limit is dropped too, once its
	// newline comes.
	appendTo(t, path, "[12:00:02] [Server thread/INFO]: <Steve> "+strings.Repeat("1", 2*maxTailLine))
	time.Sleep(400 * time.Millisecond)
	appendTo(t, path, strings.Repeat("1", maxTailLine)+"\n[12:00:03] [Server thread/INFO]: <Alex> 3\n")
	if got := next(t, lines); got != "[12:00:03] [Server thread/INFO]: <Alex> 3" {
		t.Fatalf("line after the unfinished long one = %.80q (%d bytes)", got, len(got))
	}
	// And a line of exactly the limit is kept.
	exact := "[12:00:04] [Server thread/INFO]: <Alex> "
	exact += strings.Repeat("4", maxTailLine-len(exact)-1)
	appendTo(t, path, exact+"\n")
	if got := next(t, lines); got != exact {
		t.Fatalf("a line of the limit: %d bytes, want %d", len(got), len(exact))
	}
}

// Whatever a log line holds, a chat message parsed from it names a player
// as Minecraft or Floodgate would, and the message is the rest of that one
// line.
func FuzzParseChatMessage(f *testing.F) {
	for _, s := range []string{
		"[12:00:00] [Server thread/INFO]: <Steve> 1",
		"[12:00:00] [Async Chat Thread - #0/INFO]: [Not Secure] <.Bedrock_1> 2",
		"[12:00:00] [Server thread/INFO]: <Steve> [12:00:01] [Server thread/INFO]: <Alex> 3",
		"[12:00:00] [Server thread/INFO]: <St eve> 1",
	} {
		f.Add(s)
	}
	name := regexp.MustCompile(`^[.\w]+$`)
	f.Fuzz(func(t *testing.T, line string) {
		player, msg, ok := ParseChatMessage(line)
		if !ok {
			return
		}
		if !name.MatchString(player) || msg == "" || strings.ContainsAny(msg, "\n") || !strings.HasSuffix(line, "<"+player+"> "+msg) {
			t.Fatalf("ParseChatMessage(%q) = %q, %q", line, player, msg)
		}
	})
}
