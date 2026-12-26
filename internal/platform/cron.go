package platform

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/KevinTCoughlin/mc-dad-server/internal/ui"
)

// cronShellQuote single-quotes s as one POSIX shell word and escapes % for
// Vixie/BSD crontab, which translates unescaped % into newlines before passing
// the command to /bin/sh.
func cronShellQuote(s string) string {
	quoted := "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	return strings.ReplaceAll(quoted, "%", `\%`)
}

// SetupCronBackup adds a daily 4 AM backup cron job.
func SetupCronBackup(ctx context.Context, runner CommandRunner, serverDir string) error {
	if strings.ContainsFunc(serverDir, unicode.IsControl) {
		return fmt.Errorf("server directory %q must not contain control characters", serverDir)
	}

	absDir, err := filepath.Abs(serverDir)
	if err != nil {
		return fmt.Errorf("resolving server directory %s: %w", serverDir, err)
	}
	if strings.ContainsFunc(absDir, unicode.IsControl) {
		return fmt.Errorf("server directory %q must not contain control characters", absDir)
	}

	output := ui.Default()
	output.Step("Setting Up Automated Backups")

	// Ensure logs directory exists
	logsDir := filepath.Join(absDir, "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		return fmt.Errorf("creating logs dir: %w", err)
	}

	logFile := filepath.Join(logsDir, "backup.log")
	cronLine := fmt.Sprintf("0 4 * * * /usr/local/bin/mc-dad-server backup --dir %s >> %s 2>&1",
		cronShellQuote(absDir), cronShellQuote(logFile))

	// Check if already exists
	existing, err := runner.RunWithOutput(ctx, "crontab", "-l")
	if err == nil && strings.Contains(string(existing), "mc-dad-server backup") {
		output.Warn("Backup cron job already exists")
		return nil
	}

	// Add cron job
	var crontab string
	if err == nil {
		crontab = string(existing)
	}
	crontab += "\n# mc-dad-server daily backup\n" + cronLine + "\n"

	// Staged in a private temp file: a predictable name under os.TempDir()
	// could be pre-planted as a symlink by another local user, redirecting
	// the write or letting them swap in their own crontab.
	tmpFile, err := writePrivateTemp("mc-dad-server-crontab-*", []byte(crontab), 0o600)
	if err != nil {
		return fmt.Errorf("writing temp crontab: %w", err)
	}
	defer func() { _ = os.Remove(tmpFile) }()

	if err := runner.Run(ctx, "crontab", tmpFile); err != nil {
		return fmt.Errorf("installing crontab: %w", err)
	}

	output.Success("Daily backup scheduled at 4:00 AM")
	return nil
}
