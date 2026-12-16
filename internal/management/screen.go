package management

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/KevinTCoughlin/mc-dad-server/internal/platform"
)

// ScreenManager wraps GNU screen session operations.
type ScreenManager struct {
	runner     platform.CommandRunner
	session    string
	scriptPath string
}

// NewScreenManager creates a ScreenManager for the named session.
// scriptPath is the path to the start script (e.g. "/srv/minecraft/start.sh").
func NewScreenManager(runner platform.CommandRunner, session, scriptPath string) *ScreenManager {
	return &ScreenManager{runner: runner, session: session, scriptPath: scriptPath}
}

// IsRunning checks if the named screen session exists.
func (s *ScreenManager) IsRunning(ctx context.Context) bool {
	out, err := s.runner.RunWithOutput(ctx, "screen", "-list")
	if err != nil {
		return false
	}
	return hasScreenSession(string(out), s.session)
}

// ErrInvalidCommand reports a command that cannot be typed into the
// server's console as given, so it is not sent: one with a control
// character. A line break would type a second command, and the terminal
// turns ^C (0x03) into SIGINT, which stops the server.
var ErrInvalidCommand = errors.New("console command refused")

// SendCommand types a command into the screen session's console and presses
// Enter.
//
// screen does not type the `stuff` argument as given: it reads ^X as a
// control character, \ooo as an octal byte and $NAME or ${NAME} as one of
// its own environment variables. So "say hi ^C" sent SIGINT to the server
// and "say ^Mop Steve" ran a second command. screenStuffEscape makes every
// byte of cmd reach the console as itself.
func (s *ScreenManager) SendCommand(ctx context.Context, cmd string) error {
	if i := strings.IndexFunc(cmd, isConsoleControl); i >= 0 {
		return fmt.Errorf("%w: control character %q at byte %d", ErrInvalidCommand, cmd[i], i)
	}
	return s.runner.Run(ctx, "screen", "-S", s.session, "-p", "0", "-X", "stuff", screenStuffEscape(cmd)+"\r")
}

// isConsoleControl reports a C0 control character or DEL: keystrokes that
// the terminal or the console's line editor acts on.
func isConsoleControl(r rune) bool {
	return r < 0x20 || r == 0x7f
}

// screenStuffEscape escapes the characters screen interprets in a command
// argument: backslash, caret and dollar. A backslash before each makes
// screen take it literally.
func screenStuffEscape(cmd string) string {
	if !strings.ContainsAny(cmd, `\^$`) {
		return cmd
	}
	var b strings.Builder
	b.Grow(len(cmd) + 8)
	for i := 0; i < len(cmd); i++ {
		switch c := cmd[i]; c {
		case '\\', '^', '$':
			b.WriteByte('\\')
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// Launch starts the server in a new detached screen session using the
// configured start script.
func (s *ScreenManager) Launch(ctx context.Context) error {
	if s.scriptPath == "" {
		return fmt.Errorf("screen manager: start script path not configured")
	}
	return s.runner.Run(ctx, "screen", "-dmS", s.session, "bash", s.scriptPath)
}

// Stop sends the "stop" command to the running server via screen.
func (s *ScreenManager) Stop(ctx context.Context) error {
	return s.SendCommand(ctx, "stop")
}

// Sleep pauses for the given number of seconds, respecting context cancellation.
func Sleep(ctx context.Context, seconds int) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Duration(seconds) * time.Second):
		return nil
	}
}

// Session returns the session name.
func (s *ScreenManager) Session() string {
	return s.session
}

func hasScreenSession(screenListOutput, session string) bool {
	for raw := range strings.SplitSeq(screenListOutput, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		firstField := strings.Fields(line)
		if len(firstField) == 0 {
			continue
		}
		nameField := firstField[0]
		if dot := strings.IndexByte(nameField, '.'); dot >= 0 && dot+1 < len(nameField) {
			if nameField[dot+1:] == session {
				return true
			}
		}
	}
	return false
}
