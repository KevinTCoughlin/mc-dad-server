//go:build !windows

package configs

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/KevinTCoughlin/mc-dad-server/internal/config"
)

// The Bun start script runs the sidecar beside Java. When Java exits, the
// script has to stop the sidecar and exit with Java's status: systemd
// restarts the server on a non-zero exit, so a clean stop must stay 0.
func TestBunStartScriptStopsSidecarAndKeepsJavaExitStatus(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found")
	}

	for _, javaExit := range []int{0, 3} {
		t.Run(fmt.Sprintf("java exits %d", javaExit), func(t *testing.T) {
			dir := t.TempDir()
			cfg := config.DefaultConfig()
			cfg.Dir = dir
			cfg.Memory = "1G"
			cfg.EnableBun = true
			if err := setupTestFS(t).DeployStartScript(cfg); err != nil {
				t.Fatalf("DeployStartScript() error: %v", err)
			}

			pidFile := filepath.Join(dir, "sidecar.pid")
			envFile := filepath.Join(dir, "sidecar.env")

			// A stand-in sidecar that records its PID and then stays up.
			bunDir := filepath.Join(dir, "bun-scripts")
			writeScript(t, filepath.Join(bunDir, "mc-dad-admin"),
				`echo "port=${MC_ADMIN_PORT-unset} dir=$MC_SERVER_DIR" > `+shellQuote(envFile)+"\n"+
					"echo $$ > "+shellQuote(pidFile)+".tmp\n"+
					"mv "+shellQuote(pidFile)+".tmp "+shellQuote(pidFile)+"\n"+
					"exec sleep 300\n")

			// A stand-in java that waits for the sidecar, then exits.
			javaHome := filepath.Join(dir, "jdk")
			writeScript(t, filepath.Join(javaHome, "bin", "java"),
				"until [[ -s "+shellQuote(pidFile)+" ]]; do sleep 0.05; done\n"+
					"exit "+strconv.Itoa(javaExit)+"\n")

			// Output goes to a file, not a pipe: a sidecar that outlives the
			// script would hold a pipe open and hang the test instead of
			// failing it.
			logPath := filepath.Join(dir, "start.log")
			logFile, err := os.Create(logPath)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), bash, filepath.Join(dir, "start.sh"))
			cmd.Env = append(withoutAdminVars(os.Environ()), "JAVA_HOME="+javaHome)
			cmd.Stdout = logFile
			cmd.Stderr = logFile
			runErr := cmd.Run()
			_ = logFile.Close()
			out, _ := os.ReadFile(logPath)

			got := 0
			var exitErr *exec.ExitError
			if errors.As(runErr, &exitErr) {
				got = exitErr.ExitCode()
			} else if runErr != nil {
				t.Fatalf("running start.sh: %v\n%s", runErr, out)
			}
			if got != javaExit {
				t.Errorf("start.sh exited %d, want java's status %d\n%s", got, javaExit, out)
			}

			// The script must not pass its own default for the dashboard
			// port: a variable in the environment beats bun-scripts/.env.
			sidecarEnv, _ := os.ReadFile(envFile)
			if got := strings.TrimSpace(string(sidecarEnv)); !strings.HasPrefix(got, "port=unset dir=/") {
				t.Errorf("sidecar environment = %q, want MC_ADMIN_PORT unset and MC_SERVER_DIR set", got)
			}

			raw, err := os.ReadFile(pidFile)
			if err != nil {
				t.Fatalf("sidecar never started: %v\n%s", err, out)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
			if err != nil {
				t.Fatalf("sidecar pid %q: %v", raw, err)
			}
			if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
				t.Errorf("sidecar (pid %d) is still running after start.sh exited", pid)
			}
		})
	}
}

// The sidecar gets the RCON password from server.properties. The value must
// arrive exactly as the server reads it, or the server refuses it.
func TestBunStartScriptPassesTheRCONPassword(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found")
	}

	tests := []struct {
		name       string
		properties string
		want       string
	}{
		{"unix line endings", "enable-rcon=true\nrcon.password=s3cret\nrcon.port=25575\n", "s3cret"},
		{"windows line endings", "enable-rcon=true\r\nrcon.password=s3cret\r\nrcon.port=25575\r\n", "s3cret"},
		{"shell metacharacters", "rcon.password=a b$HOME`id`\"'*;&|\n", "a b$HOME`id`\"'*;&|"},
		{"last line without a newline", "rcon.password=s3cret", "s3cret"},
		{"no password line", "enable-rcon=false\n", ""},
		{"no server.properties", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := config.DefaultConfig()
			cfg.Dir = dir
			cfg.Memory = "1G"
			cfg.EnableBun = true
			if err := setupTestFS(t).DeployStartScript(cfg); err != nil {
				t.Fatalf("DeployStartScript() error: %v", err)
			}
			if tt.name != "no server.properties" {
				if err := os.WriteFile(filepath.Join(dir, "server.properties"), []byte(tt.properties), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			// A stand-in sidecar that records the password it was given.
			passFile := filepath.Join(dir, "sidecar.pass")
			writeScript(t, filepath.Join(dir, "bun-scripts", "mc-dad-admin"),
				`printf '%s' "$RCON_PASSWORD" > `+shellQuote(passFile)+".tmp\n"+
					"mv "+shellQuote(passFile)+".tmp "+shellQuote(passFile)+"\n"+
					"exec sleep 300\n")

			// A stand-in java that waits for the sidecar, then exits.
			javaHome := filepath.Join(dir, "jdk")
			writeScript(t, filepath.Join(javaHome, "bin", "java"),
				"until [[ -e "+shellQuote(passFile)+" ]]; do sleep 0.05; done\n")

			logPath := filepath.Join(dir, "start.log")
			logFile, err := os.Create(logPath)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), bash, filepath.Join(dir, "start.sh"))
			cmd.Env = append(withoutAdminVars(os.Environ()), "JAVA_HOME="+javaHome)
			cmd.Stdout = logFile
			cmd.Stderr = logFile
			runErr := cmd.Run()
			_ = logFile.Close()
			out, _ := os.ReadFile(logPath)
			if runErr != nil {
				t.Fatalf("running start.sh: %v\n%s", runErr, out)
			}

			got, err := os.ReadFile(passFile)
			if err != nil {
				t.Fatalf("sidecar never started: %v\n%s", err, out)
			}
			if string(got) != tt.want {
				t.Errorf("sidecar got RCON_PASSWORD %q, want %q", got, tt.want)
			}
		})
	}
}

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/usr/bin/env bash\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// macOS runs start.sh with its own bash 3.2 (the launchd plist names
// /bin/bash), so the script must not use bash 4 syntax. CI runs this on
// macOS, where "bash" is that old shell.
func TestStartScriptRunsOnTheSystemBash(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found")
	}

	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Dir = dir
	cfg.Memory = "1G"
	cfg.GCType = "ZGC"
	if err := setupTestFS(t).DeployStartScript(cfg); err != nil {
		t.Fatalf("DeployStartScript() error: %v", err)
	}

	// A stand-in java that prints its arguments.
	javaHome := filepath.Join(dir, "jdk")
	writeScript(t, filepath.Join(javaHome, "bin", "java"), `echo "java $*"`+"\n")

	cmd := exec.CommandContext(t.Context(), bash, filepath.Join(dir, "start.sh"))
	cmd.Env = append(os.Environ(), "JAVA_HOME="+javaHome)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("start.sh failed: %v\n%s", err, out)
	}
	for _, want := range []string{"(ZGC GC)", "java -Xms1G -Xmx1G -XX:+UseZGC", "-jar server.jar nogui"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("output is missing %q:\n%s", want, out)
		}
	}
}

// withoutAdminVars drops the dashboard variables, so a value in the
// developer's own environment cannot change what the sidecar sees.
func withoutAdminVars(env []string) []string {
	kept := make([]string, 0, len(env))
	for _, kv := range env {
		if !strings.HasPrefix(kv, "MC_ADMIN_") {
			kept = append(kept, kv)
		}
	}
	return kept
}
