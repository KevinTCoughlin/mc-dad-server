package platform

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type crontabCaptureRunner struct {
	*MockRunner
	installedCrontab string
}

func (r *crontabCaptureRunner) Run(ctx context.Context, name string, args ...string) error {
	if name == "crontab" && len(args) == 1 {
		data, err := os.ReadFile(args[0])
		if err != nil {
			return err
		}
		r.installedCrontab = string(data)
	}
	return r.MockRunner.Run(ctx, name, args...)
}

func TestSetupCronBackupQuotesPathsAndEscapesPercent(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	// Include spaces, apostrophe, percent sign (cron newline separator), and shell command substitution.
	serverDir := filepath.Join(root, "dad's 100% $(touch pwn) server")
	if err := os.MkdirAll(serverDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	runner := &crontabCaptureRunner{MockRunner: NewMockRunner()}
	if err := SetupCronBackup(t.Context(), runner, serverDir); err != nil {
		t.Fatalf("SetupCronBackup() error = %v", err)
	}

	var cronLine string
	for line := range strings.SplitSeq(runner.installedCrontab, "\n") {
		if strings.HasPrefix(line, "0 4 * * * ") {
			cronLine = line
			break
		}
	}
	if cronLine == "" {
		t.Fatalf("missing backup cron line in:\n%s", runner.installedCrontab)
	}

	cmdStr := strings.TrimPrefix(cronLine, "0 4 * * * ")

	// Every % in a crontab command must be escaped as \% so cron does not turn it into a newline.
	for i := 0; i < len(cmdStr); i++ {
		if cmdStr[i] == '%' && (i == 0 || cmdStr[i-1] != '\\') {
			t.Fatalf("unescaped %% in crontab command: %s", cmdStr)
		}
	}

	if runtime.GOOS == "windows" {
		return
	}

	// Simulate cron unescaping \% -> % before passing the command to /bin/sh.
	shellCmd := strings.ReplaceAll(cmdStr, `\%`, "%")
	const binPrefix = "/usr/local/bin/mc-dad-server backup "
	if !strings.HasPrefix(shellCmd, binPrefix) {
		t.Fatalf("unexpected cron command prefix: %s", shellCmd)
	}

	// Replace only the binary invocation with a shell function that prints $2 (the --dir value),
	// preserving the exact quoted arguments and >> <logFile> 2>&1 redirection.
	script := `f() { printf '%s' "$2"; }; f ` + strings.TrimPrefix(shellCmd, binPrefix)
	sh := exec.CommandContext(t.Context(), "/bin/sh", "-c", script)
	sh.Dir = root
	out, err := sh.CombinedOutput()
	if err != nil {
		t.Fatalf("sh -c %q failed: %v\noutput: %s", script, err, out)
	}
	if _, err := os.Stat(filepath.Join(root, "pwn")); !os.IsNotExist(err) {
		t.Fatal("command substitution executed inside cron line")
	}

	logPath := filepath.Join(serverDir, "logs", "backup.log")
	got, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("expected backup.log at %s: %v", logPath, err)
	}
	if string(got) != serverDir {
		t.Fatalf("cron --dir argument = %q, want %q", string(got), serverDir)
	}
}

func TestSetupCronBackupRejectsControlChars(t *testing.T) {
	t.Parallel()

	runner := &crontabCaptureRunner{MockRunner: NewMockRunner()}
	badDir := filepath.Join(t.TempDir(), "mc") + "\n* * * * * /bin/true"
	err := SetupCronBackup(t.Context(), runner, badDir)
	if err == nil {
		t.Fatal("expected error for serverDir containing newline")
	}
	if runner.installedCrontab != "" {
		t.Fatalf("crontab should not be installed on invalid serverDir, got:\n%s", runner.installedCrontab)
	}
}

func TestSetupCronBackupResolvesRelativeDir(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	runner := &crontabCaptureRunner{MockRunner: NewMockRunner()}
	if err := SetupCronBackup(t.Context(), runner, "./server"); err != nil {
		t.Fatalf("SetupCronBackup() error = %v", err)
	}

	wantDir, err := filepath.Abs("./server")
	if err != nil {
		t.Fatalf("Abs: %v", err)
	}
	wantLog := filepath.Join(wantDir, "logs", "backup.log")
	wantLine := "0 4 * * * /usr/local/bin/mc-dad-server backup --dir " +
		cronShellQuote(wantDir) + " >> " + cronShellQuote(wantLog) + " 2>&1"

	if !strings.Contains(runner.installedCrontab, wantLine) {
		t.Fatalf("installed crontab missing absolute paths %q:\n%s", wantLine, runner.installedCrontab)
	}
}
