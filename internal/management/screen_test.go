package management

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/KevinTCoughlin/mc-dad-server/internal/platform"
)

func TestScreenManager_IsRunning(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name    string
		output  string
		wantErr bool
		want    bool
	}{
		{
			name:   "session exists",
			output: "There is a screen on:\n\t12345.minecraft\t(Detached)\n1 Socket in /run/screen.",
			want:   true,
		},
		{
			name:   "no session",
			output: "No Sockets found in /run/screen.",
			want:   false,
		},
		{
			name:   "different session name",
			output: "There is a screen on:\n\t12345.other\t(Detached)\n1 Socket in /run/screen.",
			want:   false,
		},
		{
			name:   "prefix session does not match",
			output: "There is a screen on:\n\t12345.minecraft2\t(Detached)\n1 Socket in /run/screen.",
			want:   false,
		},
		{
			name:   "non-numeric prefix does not match",
			output: "There is a screen on:\n\tabc.minecraft\t(Detached)\n1 Socket in /run/screen.",
			want:   false,
		},
		{
			name:   "leading dot without pid does not match",
			output: "There is a screen on:\n\t.minecraft\t(Detached)\n1 Socket in /run/screen.",
			want:   false,
		},
		{
			name:   "mixed alphanumeric prefix does not match",
			output: "There is a screen on:\n\t123a.minecraft\t(Detached)\n1 Socket in /run/screen.",
			want:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := platform.NewMockRunner()
			mock.OutputMap["screen [-list]"] = []byte(tt.output)
			sm := NewScreenManager(mock, "minecraft", "")

			if got := sm.IsRunning(ctx); got != tt.want {
				t.Errorf("IsRunning() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestScreenManager_IsRunning_Error(t *testing.T) {
	mock := platform.NewMockRunner()
	mock.ErrorMap["screen [-list]"] = context.DeadlineExceeded
	sm := NewScreenManager(mock, "minecraft", "")

	if sm.IsRunning(context.Background()) {
		t.Error("IsRunning() should return false on error")
	}
}

func TestScreenManager_SendCommand(t *testing.T) {
	mock := platform.NewMockRunner()
	sm := NewScreenManager(mock, "minecraft", "")

	if err := sm.SendCommand(context.Background(), "say hello"); err != nil {
		t.Fatalf("SendCommand() error = %v", err)
	}

	if len(mock.Commands) != 1 {
		t.Fatalf("expected 1 command, got %d", len(mock.Commands))
	}
	cmd := mock.Commands[0]
	if cmd.Name != "screen" {
		t.Errorf("command name = %q, want %q", cmd.Name, "screen")
	}
	// Last arg should contain the command with \r
	lastArg := cmd.Args[len(cmd.Args)-1]
	if lastArg != "say hello\r" {
		t.Errorf("last arg = %q, want %q", lastArg, "say hello\r")
	}
}

func TestScreenManager_Start(t *testing.T) {
	mock := platform.NewMockRunner()
	sm := NewScreenManager(mock, "minecraft", "/srv/start.sh")

	if err := sm.Launch(context.Background()); err != nil {
		t.Fatalf("Launch() error = %v", err)
	}

	if len(mock.Commands) != 1 {
		t.Fatalf("expected 1 command, got %d", len(mock.Commands))
	}
	cmd := mock.Commands[0]
	if cmd.Name != "screen" {
		t.Errorf("command name = %q, want %q", cmd.Name, "screen")
	}
	// Verify the screen args include the script path
	wantArgs := []string{"-dmS", "minecraft", "bash", "/srv/start.sh"}
	if len(cmd.Args) != len(wantArgs) {
		t.Fatalf("args = %v, want %v", cmd.Args, wantArgs)
	}
	for i, a := range wantArgs {
		if cmd.Args[i] != a {
			t.Errorf("arg[%d] = %q, want %q", i, cmd.Args[i], a)
		}
	}
}

func TestScreenManager_Launch_EmptyScriptPath(t *testing.T) {
	mock := platform.NewMockRunner()
	sm := NewScreenManager(mock, "minecraft", "")

	err := sm.Launch(context.Background())
	if err == nil {
		t.Fatal("Launch() with empty scriptPath should return error")
	}
	if len(mock.Commands) != 0 {
		t.Errorf("expected 0 commands, got %d", len(mock.Commands))
	}
}

func TestScreenManager_Stop(t *testing.T) {
	mock := platform.NewMockRunner()
	sm := NewScreenManager(mock, "minecraft", "")

	if err := sm.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}

	if len(mock.Commands) != 1 {
		t.Fatalf("expected 1 command, got %d", len(mock.Commands))
	}
	cmd := mock.Commands[0]
	if cmd.Name != "screen" {
		t.Errorf("command name = %q, want %q", cmd.Name, "screen")
	}
	// Last arg should be "stop\r"
	lastArg := cmd.Args[len(cmd.Args)-1]
	if lastArg != "stop\r" {
		t.Errorf("last arg = %q, want %q", lastArg, "stop\r")
	}
}

func TestScreenManager_Session(t *testing.T) {
	mock := platform.NewMockRunner()
	sm := NewScreenManager(mock, "myserver", "")
	if got := sm.Session(); got != "myserver" {
		t.Errorf("Session() = %q, want %q", got, "myserver")
	}
}

func TestSleep_Completes(t *testing.T) {
	ctx := context.Background()
	start := time.Now()
	if err := Sleep(ctx, 0); err != nil {
		t.Fatalf("Sleep() error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("Sleep(0) took %v, expected near-instant", elapsed)
	}
}

func TestSleep_CancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Sleep(ctx, 60); !errors.Is(err, context.Canceled) {
		t.Errorf("Sleep() error = %v, want context.Canceled", err)
	}
}
