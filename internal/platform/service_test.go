package platform

import (
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/KevinTCoughlin/mc-dad-server/internal/config"
)

func TestSystemdUnitHardening(t *testing.T) {
	t.Parallel()

	cfg := config.DefaultConfig()
	cfg.Dir = "/var/lib/minecraft"
	cfg.SessionName = "minecraft"

	unit := systemdUnit(serviceUser, cfg)
	for _, want := range []string{
		"User=minecraft",
		"Group=minecraft",
		"NoNewPrivileges=true",
		"PrivateTmp=true",
		"ProtectSystem=strict",
		"Restart=on-failure",
		`ReadWritePaths="/var/lib/minecraft"`,
		`WorkingDirectory="/var/lib/minecraft"`,
		`ExecStart=/usr/bin/bash "/var/lib/minecraft/start.sh"`,
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit missing %s\n%s", want, unit)
		}
	}
}

func TestSystemdUnitQuotesSpaces(t *testing.T) {
	t.Parallel()

	cfg := config.DefaultConfig()
	cfg.Dir = "/srv/dad's server"
	cfg.SessionName = "minecraft"
	unit := systemdUnit("minecraft", cfg)
	if !strings.Contains(unit, `WorkingDirectory="/srv/dad's server"`) {
		t.Fatalf("unit did not quote the directory:\n%s", unit)
	}
}

func TestEnsureServicePathTraversable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not enforce Unix directory modes; the systemd unit is Linux-only")
	}
	root := traversableTempDir(t)

	blocked := filepath.Join(root, "private")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	dir := filepath.Join(blocked, "server")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("mkdir server: %v", err)
	}

	err := ensureServicePathTraversable(dir)
	if err == nil {
		t.Fatal("expected a traversal error")
	}
	if !strings.Contains(err.Error(), "minecraft") || !strings.Contains(err.Error(), "--dir") {
		t.Fatalf("error = %q", err)
	}

	open := filepath.Join(root, "open")
	if err := os.Mkdir(open, 0o755); err != nil {
		t.Fatalf("mkdir open: %v", err)
	}
	// Mkdir's mode is cut down by the umask: under 0077 this directory would
	// be 0700 and the check would be right to refuse it.
	if err := os.Chmod(open, 0o755); err != nil {
		t.Fatalf("chmod open: %v", err)
	}
	if err := ensureServicePathTraversable(filepath.Join(open, "server")); err != nil {
		t.Fatalf("traversable path rejected: %v", err)
	}
}

func TestEnsureServicePathTraversableRelativePath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not enforce Unix directory modes; the systemd unit is Linux-only")
	}
	root := traversableTempDir(t)

	blocked := filepath.Join(root, "private")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatalf("mkdir blocked: %v", err)
	}
	if err := os.Chmod(blocked, 0o700); err != nil {
		t.Fatalf("chmod blocked: %v", err)
	}
	child := filepath.Join(blocked, "workspace")
	if err := os.Mkdir(child, 0o755); err != nil {
		t.Fatalf("mkdir child: %v", err)
	}
	if err := os.Chmod(child, 0o755); err != nil {
		t.Fatalf("chmod child: %v", err)
	}

	t.Chdir(child)
	err := ensureServicePathTraversable("./server")
	if err == nil {
		t.Fatal("expected traversal error for relative path inside a 0700 ancestor")
	}
	if !strings.Contains(err.Error(), "minecraft") || !strings.Contains(err.Error(), "--dir") {
		t.Fatalf("error = %q", err)
	}
}

func TestSystemdInstallResolvesRelativeDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not enforce Unix directory modes; the systemd unit is Linux-only")
	}
	root := traversableTempDir(t)
	t.Chdir(root)

	runner := NewMockRunner()
	cfg := config.DefaultConfig()
	cfg.Dir = "./server"
	cfg.SessionName = "minecraft"

	mgr := &systemdManager{runner: runner, cfg: cfg}
	if err := mgr.Install(cfg); err != nil {
		t.Fatalf("Install() error = %v", err)
	}

	wantDir, err := filepath.Abs("./server")
	if err != nil {
		t.Fatalf("Abs: %v", err)
	}
	var chownDir string
	for _, cmd := range runner.Commands {
		if cmd.Sudo && cmd.Name == "chown" && len(cmd.Args) >= 3 {
			chownDir = cmd.Args[2]
		}
	}
	if chownDir != wantDir {
		t.Fatalf("chown target = %q, want absolute path %q", chownDir, wantDir)
	}
}

// traversableTempDir creates a temporary directory whose every ancestor up to
// the filesystem root has other-execute, without modifying permissions on any
// pre-existing directory. On macOS (or Linux with a private TMPDIR), os.TempDir
// is 0700 and cannot be chmodded (nor should tests widen it); fall back to /tmp.
func traversableTempDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return t.TempDir()
	}

	candidates := []string{os.TempDir()}
	if filepath.Clean(os.TempDir()) != "/tmp" {
		candidates = append(candidates, "/tmp")
	}
	for _, base := range candidates {
		if ensureServicePathTraversable(filepath.Join(base, "probe")) != nil {
			continue
		}
		dir, err := os.MkdirTemp(base, "mc-dad-service-test-*")
		if err != nil {
			continue
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatalf("chmod %s: %v", dir, err)
		}
		return dir
	}
	t.Skip("no world-traversable temp directory available for service path test")
	return ""
}

func TestSystemdInstallCreatesDedicatedUser(t *testing.T) {
	runner := NewMockRunner()
	runner.ErrorMap["id [minecraft]"] = errors.New("no such user")

	cfg := config.DefaultConfig()
	cfg.Dir = traversableTempDir(t)
	cfg.SessionName = "minecraft"

	mgr := &systemdManager{runner: runner, cfg: cfg}
	if err := mgr.Install(cfg); err != nil {
		t.Fatalf("Install() error = %v", err)
	}

	var sawUseradd, sawChown, sawReload bool
	for _, cmd := range runner.Commands {
		if !cmd.Sudo {
			continue
		}
		switch cmd.Name {
		case "useradd":
			sawUseradd = true
			joined := strings.Join(cmd.Args, " ")
			if !strings.Contains(joined, "--system") || !strings.Contains(joined, "minecraft") {
				t.Fatalf("useradd args = %v", cmd.Args)
			}
		case "chown":
			sawChown = true
			if len(cmd.Args) < 2 || cmd.Args[1] != "minecraft:minecraft" {
				t.Fatalf("chown args = %v", cmd.Args)
			}
		case "systemctl":
			if len(cmd.Args) > 0 && cmd.Args[0] == "daemon-reload" {
				sawReload = true
			}
		}
	}
	if !sawUseradd || !sawChown || !sawReload {
		t.Fatalf("useradd=%v chown=%v reload=%v commands=%v", sawUseradd, sawChown, sawReload, runner.Commands)
	}
}

func TestSystemdTemplatesKeepHardening(t *testing.T) {
	t.Parallel()

	for _, path := range []string{
		"../../embedded/templates/systemd.service.tmpl",
	} {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		text := string(body)
		for _, want := range []string{
			"User={{.User}}",
			"Group={{.Group}}",
			"NoNewPrivileges=true",
			"PrivateTmp=true",
			"ProtectSystem=strict",
			"Restart=on-failure",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("%s missing %s", path, want)
			}
		}
		if strings.Contains(text, "ExecStop=") && strings.Contains(text, "screen") {
			t.Errorf("%s has ExecStop invoking screen even though ExecStart runs start.sh directly without screen:\n%s", path, text)
		}
	}
}

func TestSystemdUnitOmitsScreenExecStop(t *testing.T) {
	t.Parallel()

	cfg := config.DefaultConfig()
	cfg.Dir = "/var/lib/minecraft"
	cfg.SessionName = "minecraft"

	unit := systemdUnit(serviceUser, cfg)
	if strings.Contains(unit, "ExecStop=") && strings.Contains(unit, "screen") {
		t.Fatalf("unit has ExecStop invoking screen even though ExecStart runs start.sh directly without screen:\n%s", unit)
	}
}

func TestLaunchdInstallEscapesXMLSpecialChars(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	plistPath := filepath.Join(dir, "LaunchAgents", "com.mc-dad-server.minecraft.plist")
	cfg := config.DefaultConfig()
	cfg.Dir = filepath.Join(dir, "Mom & Dad <server>")

	mgr := &launchdManager{
		runner:    NewMockRunner(),
		cfg:       cfg,
		plistPath: plistPath,
	}
	if err := mgr.Install(cfg); err != nil {
		t.Fatalf("Install() error = %v", err)
	}

	data, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatalf("reading plist: %v", err)
	}
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	var stringsFound []string
	var inString bool
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("generated launchd plist is not valid XML: %v\n%s", err, data)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			inString = tok.Name.Local == "string"
		case xml.EndElement:
			inString = false
		case xml.CharData:
			if inString {
				stringsFound = append(stringsFound, string(tok))
			}
		}
	}
	wantStart := cfg.Dir + "/start.sh"
	foundStart := false
	for _, s := range stringsFound {
		if s == wantStart {
			foundStart = true
		}
	}
	if !foundStart {
		t.Errorf("decoded XML strings = %q, want %q", stringsFound, wantStart)
	}
}

func TestLaunchdInstallResolvesRelativeDir(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	plistPath := filepath.Join(root, "LaunchAgents", "com.mc-dad-server.minecraft.plist")
	cfg := config.DefaultConfig()
	cfg.Dir = "./server"

	mgr := &launchdManager{
		runner:    NewMockRunner(),
		cfg:       cfg,
		plistPath: plistPath,
	}
	if err := mgr.Install(cfg); err != nil {
		t.Fatalf("Install() error = %v", err)
	}

	wantDir, err := filepath.Abs("./server")
	if err != nil {
		t.Fatalf("Abs: %v", err)
	}

	data, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatalf("reading plist: %v", err)
	}
	plist := string(data)
	for _, want := range []string{
		"<string>" + wantDir + "/start.sh</string>",
		"<string>" + wantDir + "</string>",
		"<string>" + wantDir + "/logs/launchd-stdout.log</string>",
		"<string>" + wantDir + "/logs/launchd-stderr.log</string>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("plist missing %q\n%s", want, plist)
		}
	}
}
