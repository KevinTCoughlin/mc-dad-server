package tunnel

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/KevinTCoughlin/mc-dad-server/internal/platform"
	"github.com/KevinTCoughlin/mc-dad-server/internal/ui"
)

type inspectingRunner struct {
	*platform.MockRunner
	onRun func(name string, args []string, sudo bool) error
}

func (r *inspectingRunner) Run(ctx context.Context, name string, args ...string) error {
	if err := r.MockRunner.Run(ctx, name, args...); err != nil {
		return err
	}
	if r.onRun != nil {
		return r.onRun(name, args, false)
	}
	return nil
}

func (r *inspectingRunner) RunSudo(ctx context.Context, name string, args ...string) error {
	if err := r.MockRunner.RunSudo(ctx, name, args...); err != nil {
		return err
	}
	if r.onRun != nil {
		return r.onRun(name, args, true)
	}
	return nil
}

func TestInstallPlayitUsesPrivateTempDirAndCleansUp(t *testing.T) {
	if _, err := playitArch(); err != nil {
		t.Skipf("unsupported arch: %v", err)
	}

	for _, tc := range []struct {
		name        string
		failInstall bool
	}{
		{name: "success", failInstall: false},
		{name: "install_failure_still_cleans_up", failInstall: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var curlOutPath, installSrcPath string
			var dirMode os.FileMode
			var sawPrivateDir bool

			runner := &inspectingRunner{
				MockRunner: platform.NewMockRunner(),
			}
			runner.onRun = func(name string, args []string, sudo bool) error {
				switch {
				case !sudo && name == "curl":
					if idx := slices.Index(args, "-o"); idx >= 0 && idx+1 < len(args) {
						curlOutPath = args[idx+1]
						if info, err := os.Stat(filepath.Dir(curlOutPath)); err == nil {
							dirMode = info.Mode().Perm()
							sawPrivateDir = true
						}
						// Simulate curl writing the downloaded binary (never touch shared /tmp/playit).
						if curlOutPath != "/tmp/playit" {
							_ = os.WriteFile(curlOutPath, []byte("playit-bin"), 0o644)
						}
					}
				case sudo && name == "install":
					if len(args) >= 4 {
						installSrcPath = args[2]
					}
					if tc.failInstall {
						return errors.New("install failed")
					}
				}
				return nil
			}

			var buf bytes.Buffer
			output := ui.NewWriter(&buf, false)
			plat := &platform.Platform{OS: "linux"}

			if err := InstallPlayit(context.Background(), runner, plat, output); err != nil {
				t.Fatalf("InstallPlayit() error = %v", err)
			}

			if curlOutPath == "" {
				t.Fatal("expected curl -o to be invoked")
			}
			if curlOutPath == "/tmp/playit" {
				t.Fatalf("curl downloaded to predictable shared path %q", curlOutPath)
			}
			if installSrcPath != curlOutPath {
				t.Fatalf("sudo install source = %q, want %q", installSrcPath, curlOutPath)
			}
			if !sawPrivateDir {
				t.Fatalf("staging directory for %q did not exist during curl", curlOutPath)
			}
			if runtime.GOOS != "windows" && dirMode != 0o700 {
				t.Fatalf("staging directory mode = %04o, want 0700", dirMode)
			}
			if _, err := os.Stat(filepath.Dir(curlOutPath)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("staging directory %q was not cleaned up (stat err = %v)", filepath.Dir(curlOutPath), err)
			}
		})
	}
}
