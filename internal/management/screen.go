package management

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/KevinTCoughlin/mc-dad-server/internal/platform"
)

// ScreenManager wraps GNU screen session operations.
type ScreenManager struct {
	runner     platform.CommandRunner
	session    string
	scriptPath string

	stuffOnce sync.Once
	stuff     stuffHandling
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
// character, or one screen would change and this screen can't be told to
// type literally. A line break would type a second command, and the
// terminal turns ^C (0x03) into SIGINT, which stops the server.
var ErrInvalidCommand = errors.New("console command refused")

// SendCommand types a command into the screen session's console and presses
// Enter.
//
// screen 4.9 and 5 do not type the `stuff` argument as given: they read ^X
// as a control character, \ooo as an octal byte and $NAME or ${NAME} as one
// of screen's environment variables. So "say hi ^C" sent SIGINT to the
// server and "say ^Mop Steve" ran a second command. There a backslash
// before \, ^ and $ makes screen type them. screen 4.00 (macOS) types the
// argument as given. For any other version, whose handling is unknown, a
// command with \, ^ or $ is refused.
func (s *ScreenManager) SendCommand(ctx context.Context, cmd string) error {
	if i := strings.IndexFunc(cmd, isConsoleControl); i >= 0 {
		return fmt.Errorf("%w: control character %q at byte %d", ErrInvalidCommand, cmd[i], i)
	}
	if strings.ContainsAny(cmd, screenSpecial) {
		switch s.stuffMode(ctx) {
		case stuffEscaped:
			cmd = screenStuffEscape(cmd)
		case stuffLiteral:
		default:
			return fmt.Errorf("%w: this version of screen may not type %q as written; use container mode (RCON) for such commands", ErrInvalidCommand, screenSpecial)
		}
	}
	return s.runner.Run(ctx, "screen", "-S", s.session, "-p", "0", "-X", "stuff", cmd+"\r")
}

// screenSpecial holds the characters some screen versions decode in a
// `stuff` argument.
const screenSpecial = `\^$`

type stuffHandling int

const (
	stuffUnknown stuffHandling = iota
	stuffLiteral               // screen 4.00 types the argument as given
	stuffEscaped               // screen 4.9 and later decode escapes
)

var screenVersionPattern = regexp.MustCompile(`Screen version (\d+)\.(\d+)`)

// stuffMode reports how the installed screen reads a `stuff` argument,
// from `screen -v`, asked once per manager. screen 4.00 prints its version
// as an error and exits 1, so the error text is read too.
func (s *ScreenManager) stuffMode(ctx context.Context) stuffHandling {
	s.stuffOnce.Do(func() {
		out, err := s.runner.RunWithOutput(ctx, "screen", "-v")
		text := string(out)
		if err != nil {
			text += err.Error()
		}
		m := screenVersionPattern.FindStringSubmatch(text)
		if m == nil {
			return
		}
		major, _ := strconv.Atoi(m[1])
		minor, _ := strconv.Atoi(m[2])
		switch {
		case major > 4 || (major == 4 && minor >= 9):
			s.stuff = stuffEscaped
		case major == 4 && minor == 0:
			s.stuff = stuffLiteral
		}
	})
	return s.stuff
}

// isConsoleControl reports a C0 control character or DEL: keystrokes that
// the terminal or the console's line editor acts on.
func isConsoleControl(r rune) bool {
	return r < 0x20 || r == 0x7f
}

// screenStuffEscape escapes the characters screen 4.9 and later interpret
// in a `stuff` argument: backslash, caret and dollar. A backslash before
// each makes screen type it as itself.
func screenStuffEscape(cmd string) string {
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
		if dot := strings.IndexByte(nameField, '.'); dot > 0 && dot+1 < len(nameField) {
			if isAllDigits(nameField[:dot]) && nameField[dot+1:] == session {
				return true
			}
		}
	}
	return false
}

func isAllDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}
