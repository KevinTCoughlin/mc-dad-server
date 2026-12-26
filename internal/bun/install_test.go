package bun

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	mcdadserver "github.com/KevinTCoughlin/mc-dad-server"

	"github.com/KevinTCoughlin/mc-dad-server/internal/config"
	"github.com/KevinTCoughlin/mc-dad-server/internal/platform"
	"github.com/KevinTCoughlin/mc-dad-server/internal/ui"
)

// mockKey mirrors MockRunner.key() which is unexported.
func mockKey(name string, args ...string) string {
	return fmt.Sprintf("%s %v", name, args)
}

func TestBunVersion(t *testing.T) {
	runner := platform.NewMockRunner()
	runner.OutputMap[mockKey("bun", "--version")] = []byte("1.5.0\n")

	ver, err := bunVersion(context.Background(), runner)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ver != "1.5.0" {
		t.Fatalf("expected 1.5.0, got %s", ver)
	}
}

func TestBunVersion_NotInstalled(t *testing.T) {
	runner := platform.NewMockRunner()
	runner.ErrorMap[mockKey("bun", "--version")] = fmt.Errorf("bun not found")

	_, err := bunVersion(context.Background(), runner)
	if err == nil {
		t.Fatal("expected error for missing bun")
	}
}

func TestInstallBun_AlreadyInstalled(t *testing.T) {
	runner := platform.NewMockRunner()
	runner.ExistsMap["bun"] = true
	runner.OutputMap[mockKey("bun", "--version")] = []byte("1.5.0\n")

	err := InstallBun(context.Background(), runner, nil, ui.New(false))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Should not have run the installer
	for _, cmd := range runner.Commands {
		if cmd.Name == "bash" {
			t.Fatal("expected installer to be skipped when bun already exists")
		}
	}
}

func TestInstallBun_NotInstalled(t *testing.T) {
	runner := platform.NewMockRunner()
	runner.ExistsMap["bun"] = false
	// After install, bun --version should succeed
	runner.OutputMap[mockKey("bun", "--version")] = []byte("1.5.0\n")

	err := InstallBun(context.Background(), runner, nil, ui.New(false))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Should have run the bash installer
	found := false
	for _, cmd := range runner.Commands {
		if cmd.Name == "bash" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected installer to run when bun is not installed")
	}
}

// setupTestEmbedFS returns a Deployer over the tree the binary embeds, so these tests
// exercise the files that ship.
func setupTestEmbedFS(t *testing.T) *Deployer {
	t.Helper()
	return NewDeployer(mcdadserver.Embedded)
}

func TestDeployScripts(t *testing.T) {
	d := setupTestEmbedFS(t)

	tmpDir := t.TempDir()
	cfg := &config.ServerConfig{
		Dir:          tmpDir,
		RCONPassword: "testpass123",
	}

	err := d.DeployScripts(cfg)
	if err != nil {
		t.Fatalf("DeployScripts failed: %v", err)
	}

	// Verify runtime files exist
	runtimeFiles := []string{
		"runtime/types.ts", "runtime/events.ts", "runtime/rcon.ts",
		"runtime/log-parser.ts", "runtime/players.ts", "runtime/stats.ts",
		"runtime/scheduler.ts", "runtime/webhooks.ts", "runtime/server.ts",
		"runtime/admin.ts", "runtime/command-filter.ts", "runtime/rate-limiter.ts",
		"runtime/integrity.ts", "runtime/index.ts",
	}
	for _, f := range runtimeFiles {
		path := filepath.Join(tmpDir, "bun-scripts", f)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Errorf("expected file %s to exist", f)
		}
	}

	// Verify example script deployed
	examplePath := filepath.Join(tmpDir, "bun-scripts", "scripts", "example.ts")
	if _, err := os.Stat(examplePath); os.IsNotExist(err) {
		t.Error("expected example.ts to exist")
	}

	// Verify .env does NOT contain RCON password (passed at runtime instead)
	envData, err := os.ReadFile(filepath.Join(tmpDir, "bun-scripts", ".env"))
	if err != nil {
		t.Fatalf("reading .env: %v", err)
	}
	envStr := string(envData)
	if strings.Contains(envStr, "testpass123") {
		t.Errorf("expected .env to NOT contain RCON password, got: %s", envStr)
	}
	if !strings.Contains(envStr, "RCON_PORT=") {
		t.Errorf("expected .env to contain RCON_PORT, got: %s", envStr)
	}

	// Verify package.json exists
	packageJSONPath := filepath.Join(tmpDir, "bun-scripts", "package.json")
	if _, err := os.Stat(packageJSONPath); os.IsNotExist(err) {
		t.Error("expected package.json to exist")
	}
	packageJSON, err := os.ReadFile(packageJSONPath)
	if err != nil {
		t.Fatalf("reading package.json: %v", err)
	}
	if !strings.Contains(string(packageJSON), "\"build:admin\"") {
		t.Errorf("expected package.json to include build:admin script, got: %s", string(packageJSON))
	}

	// Verify tsconfig.json exists
	if _, err := os.Stat(filepath.Join(tmpDir, "bun-scripts", "tsconfig.json")); os.IsNotExist(err) {
		t.Error("expected tsconfig.json to exist")
	}
}

func TestDeployScripts_PreservesExistingScripts(t *testing.T) {
	d := setupTestEmbedFS(t)

	tmpDir := t.TempDir()
	cfg := &config.ServerConfig{
		Dir:          tmpDir,
		RCONPassword: "testpass",
	}

	// Create an existing user script
	scriptsDir := filepath.Join(tmpDir, "bun-scripts", "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	userScript := filepath.Join(scriptsDir, "my-script.ts")
	if err := os.WriteFile(userScript, []byte("// my custom script"), 0o644); err != nil {
		t.Fatal(err)
	}

	err := d.DeployScripts(cfg)
	if err != nil {
		t.Fatalf("DeployScripts failed: %v", err)
	}

	// User script should still exist
	if _, err := os.Stat(userScript); os.IsNotExist(err) {
		t.Error("expected user script to be preserved")
	}

	// Example script should NOT be deployed (scripts/ not empty)
	examplePath := filepath.Join(scriptsDir, "example.ts")
	if _, err := os.Stat(examplePath); !os.IsNotExist(err) {
		t.Error("expected example.ts to NOT be deployed when scripts/ has existing files")
	}
}

func TestIsBunVersionSupported(t *testing.T) {
	tests := []struct {
		version  string
		expected bool
	}{
		{"1.5.0", true},
		{"1.5.10", true},
		{"1.4.5", false},
		{"2.0.0", true},
		{"1.2.9", false},
		{"1.1.0", false},
		{"1.0.0", false},
		{"0.9.0", false},
		{"invalid", false},
		{"1", false},
		{"", false},
		{"1.5", true},
		{"1.5.10.5", true},
	}

	for _, tc := range tests {
		t.Run(tc.version, func(t *testing.T) {
			got := isBunVersionSupported(tc.version)
			if got != tc.expected {
				t.Errorf("isBunVersionSupported(%q) = %v, want %v", tc.version, got, tc.expected)
			}
		})
	}
}

func TestInstallBun_UpgradeOldVersion(t *testing.T) {
	runner := platform.NewMockRunner()
	runner.ExistsMap["bun"] = true
	// Initially old version
	runner.OutputMap[mockKey("bun", "--version")] = []byte("1.4.5\n")

	err := InstallBun(context.Background(), runner, nil, ui.New(false))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should have run the bash installer to upgrade
	found := false
	for _, cmd := range runner.Commands {
		if cmd.Name == "bash" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected installer to run when upgrading old bun version")
	}
}

func TestCompileAdminBinary(t *testing.T) {
	runner := platform.NewMockRunner()
	tmpDir := t.TempDir()

	if err := CompileAdminBinary(context.Background(), runner, tmpDir); err != nil {
		t.Fatalf("CompileAdminBinary failed: %v", err)
	}

	found := false
	for _, cmd := range runner.Commands {
		if cmd.Name == "bash" && len(cmd.Args) >= 2 && strings.Contains(cmd.Args[1], "bun run build:admin") {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected bun build command to run")
	}
}

func TestDeployScriptsResolvesRelativeServerDir(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	d := setupTestEmbedFS(t)
	cfg := &config.ServerConfig{
		Dir:          "./server",
		RCONPassword: "testpass123",
	}

	if err := d.DeployScripts(cfg); err != nil {
		t.Fatalf("DeployScripts failed: %v", err)
	}

	wantDir, err := filepath.Abs("./server")
	if err != nil {
		t.Fatalf("Abs: %v", err)
	}

	envData, err := os.ReadFile(filepath.Join(wantDir, "bun-scripts", ".env"))
	if err != nil {
		t.Fatalf("reading .env: %v", err)
	}
	wantLine := "MC_SERVER_DIR=" + wantDir
	if !strings.Contains(string(envData), wantLine) {
		t.Fatalf(".env missing %q:\n%s", wantLine, envData)
	}
}
