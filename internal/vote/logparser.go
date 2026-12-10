package vote

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
)

// chatRegex matches Minecraft server log chat lines:
//
//	[HH:MM:SS] [Server thread/INFO]: <PlayerName> message           (vanilla)
//	[HH:MM:SS] [Async Chat Thread - #0/INFO]: <PlayerName> message  (Paper)
//	[HH:MM:SS] [Server thread/INFO]: [Not Secure] <PlayerName> ...  (unsigned chat)
//
// Only "Server thread" used to match, so on Paper, the default server type, no
// vote was ever counted. Names may start with "." (Floodgate's Bedrock
// prefix). Anchored, so text a player types can never be read as the prefix.
var chatRegex = regexp.MustCompile(`^\[[\d:]+\] \[[^\]]+/INFO\]: (?:\[Not Secure\] )?<([.\w]+)> (.+)$`)

// ParseChatMessage extracts player name and message from a server log line.
func ParseChatMessage(line string) (player, message string, ok bool) {
	m := chatRegex.FindStringSubmatch(line)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// TailLog opens a log file, seeks to the end, and sends new lines to the
// returned channel. It polls for new data and stops when ctx is cancelled.
func TailLog(ctx context.Context, path string) (<-chan string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	// Seek to end so we only read new lines.
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		_ = f.Close()
		return nil, err
	}

	ch := make(chan string, 64)
	go func() {
		defer func() { _ = f.Close() }()
		defer close(ch)

		// Not a bufio.Scanner: once a Scanner reaches EOF it never reads
		// again, and this starts at EOF. A bufio.Reader reads on from the
		// file each time it is asked, so lines written later are seen.
		r := bufio.NewReader(f)
		var pending []byte
		for {
			chunk, err := r.ReadBytes('\n')
			pending = append(pending, chunk...)
			if err == nil {
				line := strings.TrimRight(string(pending), "\r\n")
				pending = pending[:0]
				select {
				case ch <- line:
				case <-ctx.Done():
					return
				}
				continue
			}
			if !errors.Is(err, io.EOF) {
				return
			}
			// At the end of what has been written so far. A line without
			// its newline yet stays in pending until the rest arrives.
			select {
			case <-ctx.Done():
				return
			case <-time.After(250 * time.Millisecond):
			}
		}
	}()

	return ch, nil
}
