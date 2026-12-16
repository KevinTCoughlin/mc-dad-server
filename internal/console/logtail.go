package console

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// logReadMsg carries a log line and the file offset for the next read.
type logReadMsg struct {
	line   string
	offset int64
}

// scanBufInitial is the size of the read buffer for log lines.
const scanBufInitial = 64 * 1024

// scanBufMax is the longest unfinished line held back waiting for its newline.
// A longer one is passed on as it stands.
const scanBufMax = 1024 * 1024

// tailLog returns a tea.Cmd that waits for the log file to appear, then reads
// the first new line from the end. Subsequent lines are read via nextLogLine.
func tailLog(ctx context.Context, path string) tea.Cmd {
	return func() tea.Msg {
		// Wait for the file to appear.
		var startOffset int64
		for {
			info, err := os.Stat(path)
			if err == nil {
				startOffset = info.Size()
				break
			}
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(500 * time.Millisecond):
			}
		}

		// Now poll from end using the offset-based reader.
		return readFromOffset(ctx, path, startOffset)
	}
}

// nextLogLine returns a tea.Cmd that waits for the next log line at the given
// offset. It handles log rotation by resetting the offset when the file
// shrinks.
func nextLogLine(ctx context.Context, path string, offset int64) tea.Cmd {
	return func() tea.Msg {
		return readFromOffset(ctx, path, offset)
	}
}

// readFromOffset polls the file at the given offset until a complete line is
// available. Returns a logReadMsg with the line and updated offset.
func readFromOffset(ctx context.Context, path string, offset int64) tea.Msg {
	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}

		f, err := os.Open(path)
		if err != nil {
			time.Sleep(500 * time.Millisecond)
			continue
		}

		// Check if file was rotated (smaller than our offset).
		info, err := f.Stat()
		if err != nil {
			_ = f.Close()
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if info.Size() < offset {
			offset = 0
		}

		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			_ = f.Close()
			time.Sleep(100 * time.Millisecond)
			continue
		}

		// Read one line and count its bytes. The file position after a
		// bufio read is wherever its buffer stopped, often several lines
		// on, so it cannot be the next offset. A line with no newline yet
		// is still being written: leave it for a later poll. At most
		// scanBufMax bytes are read: ReadBytes alone holds a whole line,
		// however long, and the rest of the file when it has no newline.
		chunk, err := bufio.NewReaderSize(io.LimitReader(f, scanBufMax), scanBufInitial).ReadBytes('\n')
		if err == nil {
			_ = f.Close()
			return logReadMsg{
				line:   strings.TrimRight(string(chunk), "\r\n"),
				offset: offset + int64(len(chunk)),
			}
		}
		if !errors.Is(err, io.EOF) {
			_ = f.Close()
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if len(chunk) >= scanBufMax {
			// Over-long line: pass it on in pieces rather than wait forever.
			_ = f.Close()
			return logReadMsg{line: string(chunk), offset: offset + int64(len(chunk))}
		}

		_ = f.Close()
		time.Sleep(100 * time.Millisecond)
	}
}
