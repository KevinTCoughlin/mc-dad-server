package container

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/KevinTCoughlin/mc-dad-server/internal/management"
	"github.com/KevinTCoughlin/mc-dad-server/internal/platform"
)

// Compile-time checks that Manager satisfies both interfaces.
var (
	_ management.ServerManager = (*Manager)(nil)
	_ management.HealthChecker = (*Manager)(nil)
)

func TestManager_IsRunning(t *testing.T) {
	tests := []struct {
		name       string
		runtime    string
		output     string
		err        bool
		wantResult bool
	}{
		{
			name:       "podman container running",
			runtime:    "podman",
			output:     "true\n",
			err:        false,
			wantResult: true,
		},
		{
			name:       "docker container running",
			runtime:    "docker",
			output:     "true\n",
			err:        false,
			wantResult: true,
		},
		{
			name:       "container stopped",
			runtime:    "podman",
			output:     "false\n",
			err:        false,
			wantResult: false,
		},
		{
			name:       "container not found",
			runtime:    "docker",
			output:     "",
			err:        true,
			wantResult: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := platform.NewMockRunner()
			key := tc.runtime + " [inspect --format {{.State.Running}} minecraft]"
			m.OutputMap[key] = []byte(tc.output)
			if tc.err {
				m.ErrorMap[key] = errors.New("mock error")
			}

			mgr := NewManager(m, tc.runtime, "minecraft", "localhost:25575", "testpass")
			got := mgr.IsRunning(context.Background())
			if got != tc.wantResult {
				t.Errorf("IsRunning() = %v, want %v", got, tc.wantResult)
			}
		})
	}
}

func TestManager_Launch(t *testing.T) {
	tests := []struct {
		name    string
		runtime string
	}{
		{
			name:    "launch with podman",
			runtime: "podman",
		},
		{
			name:    "launch with docker",
			runtime: "docker",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := platform.NewMockRunner()
			mgr := NewManager(m, tc.runtime, "minecraft", "localhost:25575", "testpass")

			err := mgr.Launch(context.Background())
			if err != nil {
				t.Errorf("Launch() error = %v", err)
			}

			// Verify the correct runtime and command were used
			if len(m.Commands) != 1 {
				t.Fatalf("expected 1 command, got %d", len(m.Commands))
			}
			if m.Commands[0].Name != tc.runtime {
				t.Errorf("expected runtime %q, got %q", tc.runtime, m.Commands[0].Name)
			}
		})
	}
}

func TestManager_Stop(t *testing.T) {
	tests := []struct {
		name    string
		runtime string
	}{
		{
			name:    "stop with podman",
			runtime: "podman",
		},
		{
			name:    "stop with docker",
			runtime: "docker",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := platform.NewMockRunner()
			mgr := NewManager(m, tc.runtime, "minecraft", "localhost:25575", "testpass")

			err := mgr.Stop(context.Background())
			if err != nil {
				t.Errorf("Stop() error = %v", err)
			}
		})
	}
}

func TestExists(t *testing.T) {
	tests := []struct {
		name    string
		runtime string
		exists  bool
	}{
		{
			name:    "podman container exists",
			runtime: "podman",
			exists:  true,
		},
		{
			name:    "docker container exists",
			runtime: "docker",
			exists:  true,
		},
		{
			name:    "podman container not found",
			runtime: "podman",
			exists:  false,
		},
		{
			name:    "docker container not found",
			runtime: "docker",
			exists:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := platform.NewMockRunner()
			if !tc.exists {
				key := tc.runtime + " [inspect --type container minecraft]"
				m.ErrorMap[key] = errors.New("mock error")
			}

			got := Exists(context.Background(), m, tc.runtime, "minecraft")
			if got != tc.exists {
				t.Errorf("Exists() = %v, want %v", got, tc.exists)
			}
		})
	}
}

func TestManager_Session(t *testing.T) {
	mgr := NewManager(platform.NewMockRunner(), "podman", "my-container", "localhost:25575", "testpass")
	if got := mgr.Session(); got != "my-container" {
		t.Errorf("Session() = %q, want %q", got, "my-container")
	}
}

func TestManager_Health(t *testing.T) {
	tests := []struct {
		name          string
		runtime       string
		inspectOutput string
		inspectErr    bool
		runningOutput string
		wantHealth    string
	}{
		{
			name:          "podman healthy",
			runtime:       "podman",
			inspectOutput: "healthy\n",
			wantHealth:    "healthy",
		},
		{
			name:          "docker healthy",
			runtime:       "docker",
			inspectOutput: "healthy\n",
			wantHealth:    "healthy",
		},
		{
			name:          "podman unhealthy",
			runtime:       "podman",
			inspectOutput: "unhealthy\n",
			wantHealth:    "unhealthy",
		},
		{
			name:          "docker starting",
			runtime:       "docker",
			inspectOutput: "starting\n",
			wantHealth:    "starting",
		},
		{
			name:          "podman no healthcheck running",
			runtime:       "podman",
			inspectOutput: "<no value>\n",
			runningOutput: "true\n",
			wantHealth:    "running",
		},
		{
			name:          "docker no healthcheck stopped",
			runtime:       "docker",
			inspectOutput: "<no value>\n",
			runningOutput: "false\n",
			wantHealth:    "stopped",
		},
		{
			name:          "podman inspect error",
			runtime:       "podman",
			inspectOutput: "",
			inspectErr:    true,
			wantHealth:    "unknown",
		},
		{
			name:          "docker inspect error",
			runtime:       "docker",
			inspectOutput: "",
			inspectErr:    true,
			wantHealth:    "unknown",
		},
		{
			name:          "podman empty status running error",
			runtime:       "podman",
			inspectOutput: "\n",
			wantHealth:    "stopped",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := platform.NewMockRunner()

			// Setup inspect mock based on runtime
			var inspectFormat string
			if tc.runtime == "docker" {
				inspectFormat = "{{.State.Health.Status}}"
			} else {
				inspectFormat = "{{.State.Healthcheck.Status}}"
			}
			inspectKey := tc.runtime + " [inspect --format " + inspectFormat + " minecraft]"
			m.OutputMap[inspectKey] = []byte(tc.inspectOutput)
			if tc.inspectErr {
				m.ErrorMap[inspectKey] = errors.New("mock error")
			}

			// Setup IsRunning mock for fallback cases
			if tc.inspectOutput == "<no value>\n" {
				runningKey := tc.runtime + " [inspect --format {{.State.Running}} minecraft]"
				m.OutputMap[runningKey] = []byte(tc.runningOutput)
			}

			mgr := NewManager(m, tc.runtime, "minecraft", "localhost:25575", "testpass")
			got := mgr.Health(context.Background())
			if got != tc.wantHealth {
				t.Errorf("Health() = %q, want %q", got, tc.wantHealth)
			}
		})
	}
}

func TestManager_Stats(t *testing.T) {
	tests := []struct {
		name      string
		runtime   string
		output    string
		err       bool
		wantStats string
		wantErr   bool
	}{
		{
			name:      "podman stats success",
			runtime:   "podman",
			output:    "CPU: 5.23%  MEM: 512MiB / 16GiB\n",
			wantStats: "CPU: 5.23%  MEM: 512MiB / 16GiB",
			wantErr:   false,
		},
		{
			name:      "docker stats success",
			runtime:   "docker",
			output:    "CPU: 10.50%  MEM: 1GiB / 32GiB\n",
			wantStats: "CPU: 10.50%  MEM: 1GiB / 32GiB",
			wantErr:   false,
		},
		{
			name:      "podman stats error",
			runtime:   "podman",
			output:    "",
			err:       true,
			wantStats: "",
			wantErr:   true,
		},
		{
			name:      "docker stats error",
			runtime:   "docker",
			output:    "",
			err:       true,
			wantStats: "",
			wantErr:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := platform.NewMockRunner()
			key := tc.runtime + " [stats --no-stream --format CPU: {{.CPUPerc}}  MEM: {{.MemUsage}} minecraft]"
			m.OutputMap[key] = []byte(tc.output)
			if tc.err {
				m.ErrorMap[key] = errors.New("mock error")
			}

			mgr := NewManager(m, tc.runtime, "minecraft", "localhost:25575", "testpass")
			got, err := mgr.Stats(context.Background())
			if (err != nil) != tc.wantErr {
				t.Errorf("Stats() error = %v, wantErr %v", err, tc.wantErr)
				return
			}
			if got != tc.wantStats {
				t.Errorf("Stats() = %q, want %q", got, tc.wantStats)
			}
		})
	}
}

func TestManager_Launch_Error(t *testing.T) {
	m := platform.NewMockRunner()
	key := "podman [start minecraft]"
	m.ErrorMap[key] = errors.New("container not found")
	mgr := NewManager(m, "podman", "minecraft", "", "")

	err := mgr.Launch(context.Background())
	if err == nil {
		t.Fatal("Launch() expected error, got nil")
	}
}

func TestManager_Stop_Error(t *testing.T) {
	m := platform.NewMockRunner()
	key := "podman [stop -t 60 minecraft]"
	m.ErrorMap[key] = errors.New("podman error")
	mgr := NewManager(m, "podman", "minecraft", "", "")

	err := mgr.Stop(context.Background())
	if err == nil {
		t.Fatal("Stop() expected error, got nil")
	}
}

func TestManager_Stats_Error(t *testing.T) {
	m := platform.NewMockRunner()
	key := "podman [stats --no-stream --format CPU: {{.CPUPerc}}  MEM: {{.MemUsage}} minecraft]"
	m.ErrorMap[key] = errors.New("container not running")
	mgr := NewManager(m, "podman", "minecraft", "", "")

	_, err := mgr.Stats(context.Background())
	if err == nil {
		t.Fatal("Stats() expected error, got nil")
	}
}

func TestManager_SendCommand(t *testing.T) {
	// Start a test RCON server.
	srv := newRCONTestServer(t, "rconpass", func(cmd string) string {
		return "done:" + cmd
	})
	defer srv.Close()
	go srv.Serve(t)

	m := platform.NewMockRunner()
	mgr := NewManager(m, "podman", "minecraft", srv.Addr(), "rconpass")
	defer func() { _ = mgr.Close() }()

	if err := mgr.SendCommand(context.Background(), "say hello"); err != nil {
		t.Fatalf("SendCommand() error = %v", err)
	}
}

func TestManager_SendCommand_PersistentConnection(t *testing.T) {
	srv := newRCONTestServer(t, "pass", func(cmd string) string {
		return "ok"
	})
	defer srv.Close()
	go srv.Serve(t)

	m := platform.NewMockRunner()
	mgr := NewManager(m, "podman", "minecraft", srv.Addr(), "pass")
	defer func() { _ = mgr.Close() }()

	ctx := context.Background()

	// Send multiple commands — should reuse the same connection.
	for i := range 5 {
		if err := mgr.SendCommand(ctx, "list"); err != nil {
			t.Fatalf("SendCommand() #%d error = %v", i, err)
		}
	}
}

func TestManager_SendCommand_LazyConnect(t *testing.T) {
	srv := newRCONTestServer(t, "pass", func(cmd string) string {
		return "ok"
	})
	defer srv.Close()
	go srv.Serve(t)

	m := platform.NewMockRunner()
	mgr := NewManager(m, "podman", "minecraft", srv.Addr(), "pass")
	defer func() { _ = mgr.Close() }()

	// Close before any SendCommand should be a no-op (nothing connected yet).
	if err := mgr.Close(); err != nil {
		t.Fatalf("Close() before connect error = %v", err)
	}

	// First SendCommand lazily establishes the connection.
	if err := mgr.SendCommand(context.Background(), "say hello"); err != nil {
		t.Fatalf("SendCommand() error = %v", err)
	}
}

func TestManager_SendCommand_ReconnectsOnBrokenConnection(t *testing.T) {
	srv := newRCONTestServer(t, "pass", func(cmd string) string {
		return "ok"
	})
	go srv.Serve(t)

	m := platform.NewMockRunner()
	mgr := NewManager(m, "podman", "minecraft", srv.Addr(), "pass")
	defer func() { _ = mgr.Close() }()

	ctx := context.Background()

	// Establish the connection.
	if err := mgr.SendCommand(ctx, "say first"); err != nil {
		t.Fatalf("first SendCommand() error = %v", err)
	}

	// Shut down the server to break all existing connections, then
	// start a new one on the same address so the reconnect succeeds.
	addr := srv.Addr()
	srv.Close()
	time.Sleep(50 * time.Millisecond) // let OS release the port

	srv2 := newRCONTestServerAt(t, addr, "pass", func(cmd string) string {
		return "ok"
	})
	defer srv2.Close()
	go srv2.Serve(t)

	// The next command should detect the broken connection and reconnect.
	if err := mgr.SendCommand(ctx, "say second"); err != nil {
		t.Fatalf("SendCommand() after broken connection error = %v", err)
	}
}

func TestManager_SendCommand_ConnectFailure(t *testing.T) {
	m := platform.NewMockRunner()
	// Allocate an ephemeral port, then close it so that dialing will fail.
	lc := &net.ListenConfig{}
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatalf("listener Close() error = %v", err)
	}

	mgr := NewManager(m, "podman", "minecraft", addr, "pass")

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	err = mgr.SendCommand(ctx, "list")
	if err == nil {
		t.Fatal("SendCommand() expected error, got nil")
	}
}

func TestManager_Close_Idempotent(t *testing.T) {
	srv := newRCONTestServer(t, "pass", func(cmd string) string {
		return "ok"
	})
	defer srv.Close()
	go srv.Serve(t)

	m := platform.NewMockRunner()
	mgr := NewManager(m, "podman", "minecraft", srv.Addr(), "pass")

	if err := mgr.SendCommand(context.Background(), "list"); err != nil {
		t.Fatalf("SendCommand() error = %v", err)
	}

	if err := mgr.Close(); err != nil {
		t.Fatalf("first Close() error = %v", err)
	}
	if err := mgr.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}
}

func TestManager_Close_WithoutConnect(t *testing.T) {
	m := platform.NewMockRunner()
	mgr := NewManager(m, "podman", "minecraft", "127.0.0.1:0", "pass")

	if err := mgr.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
}

func TestIsConnectionError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "EOF", err: io.EOF, want: true},
		{name: "UnexpectedEOF", err: io.ErrUnexpectedEOF, want: true},
		{name: "net.OpError", err: &net.OpError{Op: "write", Err: errors.New("broken pipe")}, want: true},
		{name: "broken pipe text", err: errors.New("write: broken pipe"), want: true},
		{name: "connection reset text", err: errors.New("read: connection reset by peer"), want: true},
		{name: "closed conn", err: errors.New("use of closed network connection"), want: true},
		{name: "not connected", err: errors.New("rcon not connected"), want: true},
		{name: "other error", err: errors.New("some other error"), want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isConnectionError(tt.err); got != tt.want {
				t.Errorf("isConnectionError(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

var _ management.WorldExporter = (*Manager)(nil)

func TestExportWorldsFromARunningContainer(t *testing.T) {
	runner := platform.NewMockRunner()
	runner.OutputMap["podman [inspect --format {{.State.Running}} minecraft]"] = []byte("true\n")
	runner.OutputMap["podman [exec minecraft tar -cf - -C /minecraft/worlds .]"] = []byte("TAR")
	m := NewManager(runner, "podman", "minecraft", "", "")

	var out bytes.Buffer
	if err := m.ExportWorlds(context.Background(), &out); err != nil {
		t.Fatalf("ExportWorlds: %v", err)
	}
	if out.String() != "TAR" {
		t.Fatalf("got %q, want the exec'd tar stream", out.String())
	}
}

func TestExportWorldsFromAStoppedContainerReadsItsVolumes(t *testing.T) {
	runner := platform.NewMockRunner()
	runner.OutputMap["docker [inspect --format {{.State.Running}} minecraft]"] = []byte("false\n")
	runner.OutputMap["docker [inspect --format {{.Image}} minecraft]"] = []byte("sha256:abc\n")
	runner.OutputMap["docker [run --rm --network none --volumes-from minecraft --entrypoint tar sha256:abc -cf - -C /minecraft/worlds .]"] = []byte("TAR")
	m := NewManager(runner, "docker", "minecraft", "", "")

	var out bytes.Buffer
	if err := m.ExportWorlds(context.Background(), &out); err != nil {
		t.Fatalf("ExportWorlds: %v", err)
	}
	if out.String() != "TAR" {
		t.Fatalf("got %q, want the tar stream from the throwaway container", out.String())
	}
}

func TestExportWorldsNeedsAStoppedAppleContainerStarted(t *testing.T) {
	runner := platform.NewMockRunner()
	m := NewManager(runner, platform.RuntimeApple, "minecraft", "", "")

	err := m.ExportWorlds(context.Background(), io.Discard)

	if err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("expected a not-running error, got %v", err)
	}
	for _, c := range runner.Commands {
		if len(c.Args) > 0 && (c.Args[0] == "run" || c.Args[0] == "exec") {
			t.Fatalf("unexpected %v", c)
		}
	}
}
