package management

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KevinTCoughlin/mc-dad-server/internal/platform"
)

// screenStuffCases are commands whose bytes screen would change if they were
// passed to `stuff` unescaped: ^X is a control character, \ooo an octal
// byte, \\ one backslash, and $NAME an environment variable.
var screenStuffCases = []string{
	"say hi ^C",
	"say ^Mop Steve",
	`say a\015op Steve`,
	`say C:\Users\dad`,
	"say costs $5 or $HOME or ${HOME}",
	`say ^_^ \^ \$ \\`,
	"say end with a caret^",
	"say end with a dollar$",
	"say end with a backslash\\",
	`say "quoted" 'single' ; # §aGreen é`,
	`tellraw @a ["",{"text":"x\ny"}]`,
}

func TestScreenManager_SendCommand_Escapes(t *testing.T) {
	for _, cmd := range screenStuffCases {
		mock := platform.NewMockRunner()
		sm := NewScreenManager(mock, "minecraft", "")
		if err := sm.SendCommand(context.Background(), cmd); err != nil {
			t.Fatalf("SendCommand(%q): %v", cmd, err)
		}
		arg := mock.Commands[0].Args[len(mock.Commands[0].Args)-1]
		got, err := screenStuffModel(arg)
		if err != nil {
			t.Fatalf("SendCommand(%q) sent %q: %v", cmd, arg, err)
		}
		if got != cmd+"\r" {
			t.Errorf("SendCommand(%q): screen would type %q", cmd, got)
		}
	}
}

func TestScreenManager_SendCommand_RefusesControlCharacters(t *testing.T) {
	for _, cmd := range []string{
		"say a\nop Steve", "say a\rop Steve", "say \x00", "say \x03",
		"say \x15erase", "say \x1b[2J", "say \x7f", "say\ttab",
	} {
		mock := platform.NewMockRunner()
		sm := NewScreenManager(mock, "minecraft", "")
		err := sm.SendCommand(context.Background(), cmd)
		if !errors.Is(err, ErrInvalidCommand) {
			t.Errorf("SendCommand(%q) = %v, want ErrInvalidCommand", cmd, err)
		}
		if len(mock.Commands) != 0 {
			t.Errorf("SendCommand(%q) ran %v", cmd, mock.Commands)
		}
	}
}

// screenStuffModel decodes an argument the way screen reads `stuff`, for
// the escapes screenStuffEscape writes. It fails on an unescaped caret or
// dollar, which screen would turn into something else.
func screenStuffModel(arg string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(arg); i++ {
		switch c := arg[i]; c {
		case '\\':
			if i+1 < len(arg) && strings.IndexByte(`\^$`, arg[i+1]) >= 0 {
				b.WriteByte(arg[i+1])
				i++
				continue
			}
			return "", errors.New("lone backslash: screen may read it as an escape")
		case '^', '$':
			return "", errors.New("unescaped " + string(c))
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), nil
}

func FuzzScreenStuffEscape(f *testing.F) {
	for _, c := range screenStuffCases {
		f.Add(c)
	}
	f.Fuzz(func(t *testing.T, cmd string) {
		mock := platform.NewMockRunner()
		sm := NewScreenManager(mock, "minecraft", "")
		err := sm.SendCommand(context.Background(), cmd)
		if strings.IndexFunc(cmd, isConsoleControl) >= 0 {
			if !errors.Is(err, ErrInvalidCommand) || len(mock.Commands) != 0 {
				t.Fatalf("SendCommand(%q) = %v and ran %d commands; want refused", cmd, err, len(mock.Commands))
			}
			return
		}
		if err != nil {
			t.Fatalf("SendCommand(%q): %v", cmd, err)
		}
		args := mock.Commands[0].Args
		arg := args[len(args)-1]
		got, err := screenStuffModel(arg)
		if err != nil {
			t.Fatalf("SendCommand(%q) sent %q: %v", cmd, arg, err)
		}
		if got != cmd+"\r" {
			t.Fatalf("SendCommand(%q): screen would type %q", cmd, got)
		}
		if n := strings.Count(arg, "\r"); n != 1 {
			t.Fatalf("SendCommand(%q) sent %d carriage returns", cmd, n)
		}
	})
}

// TestScreenManager_SendCommand_RealScreen types screenStuffCases into a
// real screen session whose program records what it receives. It runs when
// screen is installed (or MC_DAD_TEST_SCREEN names a screen binary).
func TestScreenManager_SendCommand_RealScreen(t *testing.T) {
	bin := os.Getenv("MC_DAD_TEST_SCREEN")
	if bin == "" {
		var err error
		if bin, err = exec.LookPath("screen"); err != nil {
			t.Skip("screen is not installed")
		}
	}
	if testing.Short() {
		t.Skip("starts a screen session")
	}
	dir := t.TempDir()
	// A socket path is limited to 108 bytes, and t.TempDir's is long.
	sockDir, err := os.MkdirTemp("", "scr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	out := filepath.Join(dir, "typed")
	t.Setenv("SCREENDIR", sockDir)
	session := "mcdad-stuff-test"

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// raw: the terminal passes every byte on, so a ^C that got through would
	// arrive as 0x03 instead of killing the recorder.
	start := exec.CommandContext(ctx, bin, "-dmS", session, "sh", "-c", `stty raw -echo; exec cat > "$0"`, out)
	if b, err := start.CombinedOutput(); err != nil {
		t.Fatalf("starting screen: %v: %s", err, b)
	}
	t.Cleanup(func() { _ = exec.CommandContext(context.Background(), bin, "-S", session, "-X", "quit").Run() })

	runner := screenOnlyRunner{bin: bin}
	sm := NewScreenManager(runner, session, "")
	var want strings.Builder
	// Wait until the recorder is listening: stty raw must run first.
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(out); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the screen session did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	for _, cmd := range screenStuffCases {
		if strings.IndexFunc(cmd, isConsoleControl) >= 0 {
			continue
		}
		if err := sm.SendCommand(ctx, cmd); err != nil {
			t.Fatalf("SendCommand(%q): %v", cmd, err)
		}
		want.WriteString(cmd + "\r")
	}
	for {
		got, _ := os.ReadFile(out)
		if bytes.Equal(got, []byte(want.String())) {
			return
		}
		if time.Now().After(deadline.Add(10*time.Second)) || len(got) > want.Len() {
			t.Fatalf("screen typed\n%q\nwant\n%q", got, want.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// screenOnlyRunner runs screen for real; the session needs nothing else.
type screenOnlyRunner struct {
	platform.CommandRunner
	bin string
}

func (r screenOnlyRunner) Run(ctx context.Context, name string, args ...string) error {
	if name != "screen" {
		return errors.New("unexpected command " + name)
	}
	b, err := exec.CommandContext(ctx, r.bin, args...).CombinedOutput()
	if err != nil {
		return errors.New(err.Error() + ": " + string(b))
	}
	return nil
}
