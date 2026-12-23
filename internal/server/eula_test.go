package server

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEnsureEULAWritesAcceptance(t *testing.T) {
	dir := t.TempDir()
	if err := EnsureEULA(dir, true); err != nil {
		t.Fatalf("EnsureEULA() error = %v", err)
	}
	body, err := os.ReadFile(filepath.Join(dir, "eula.txt"))
	if err != nil {
		t.Fatalf("reading eula: %v", err)
	}
	if !strings.Contains(string(body), "eula=true") || !strings.Contains(string(body), EULAURL) {
		t.Fatalf("eula.txt = %q", body)
	}
	if err := EnsureEULA(dir, false); err != nil {
		t.Fatalf("existing acceptance should satisfy --accept-eula=false: %v", err)
	}
}

func TestEnsureEULARefusesWithoutAgreement(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "eula.txt"), []byte("eula=false\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	err := EnsureEULA(dir, false)
	if err == nil {
		t.Fatal("expected an error when the EULA is declined")
	}
	if !strings.Contains(err.Error(), EULAURL) || !strings.Contains(err.Error(), "--accept-eula") {
		t.Fatalf("error = %q", err)
	}

	body, err := os.ReadFile(filepath.Join(dir, "eula.txt"))
	if err != nil {
		t.Fatalf("reading eula: %v", err)
	}
	if string(body) != "eula=false\n" {
		t.Fatalf("declined eula was rewritten: %q", body)
	}
}

func TestEnsureEULAReportsUnreadableFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "eula.txt")
	// Longer than bufio.Scanner's default token, and no newline, so Scan stops
	// with an error instead of a declined EULA.
	body := bytes.Repeat([]byte("eula=true "), 8000)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	err := EnsureEULA(dir, true)
	if err == nil || !strings.Contains(err.Error(), "could not read") {
		t.Fatalf("error = %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading eula: %v", err)
	}
	if !bytes.Equal(got, body) {
		t.Fatal("unreadable eula.txt was rewritten")
	}
}

func TestEnsureEULAOverwritesFalseWhenAccepted(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "eula.txt")
	if err := os.WriteFile(path, []byte("eula=false\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := EnsureEULA(dir, true); err != nil {
		t.Fatalf("EnsureEULA() error = %v", err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading eula: %v", err)
	}
	if !strings.Contains(string(body), "eula=true") {
		t.Fatalf("eula.txt = %q", body)
	}
}

func TestEnsureEULAReportsOpenError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not enforce POSIX chmod 000 read permissions")
	}
	if os.Geteuid() == 0 {
		t.Skip("root can read chmod 000 files")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "eula.txt")
	if err := os.WriteFile(path, []byte("eula=true\n"), 0o000); err != nil {
		t.Fatalf("seed: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })

	for _, accept := range []bool{false, true} {
		err := EnsureEULA(dir, accept)
		if err == nil || !strings.Contains(err.Error(), "could not read") {
			t.Fatalf("EnsureEULA(accept=%v) error = %v, want read error", accept, err)
		}
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading eula: %v", err)
	}
	if string(body) != "eula=true\n" {
		t.Fatalf("unreadable eula.txt was rewritten: %q", body)
	}
}

func TestEnsureEULALastEntryWins(t *testing.T) {
	t.Run("later false overrides earlier true", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "eula.txt")
		content := "eula=true\neula=false\n"
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("seed: %v", err)
		}
		if err := EnsureEULA(dir, false); err == nil {
			t.Fatal("EnsureEULA(accept=false) succeeded when final eula entry is false")
		}
		if err := EnsureEULA(dir, true); err != nil {
			t.Fatalf("EnsureEULA(accept=true) error = %v", err)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading eula: %v", err)
		}
		if string(body) == content {
			t.Fatalf("EnsureEULA(accept=true) did not rewrite eula.txt whose final entry was false: %q", body)
		}
		if err := EnsureEULA(dir, false); err != nil {
			t.Fatalf("rewritten eula.txt should satisfy EnsureEULA(accept=false): %v", err)
		}
	})

	t.Run("later true overrides earlier false", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "eula.txt")
		if err := os.WriteFile(path, []byte("eula=false\neula=true\n"), 0o644); err != nil {
			t.Fatalf("seed: %v", err)
		}
		if err := EnsureEULA(dir, false); err != nil {
			t.Fatalf("EnsureEULA(accept=false) error = %v, want nil when final entry is true", err)
		}
	})

	t.Run("scan error after earlier true is reported", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "eula.txt")
		body := append([]byte("eula=true\n"), bytes.Repeat([]byte("x"), 70*1024)...)
		if err := os.WriteFile(path, body, 0o644); err != nil {
			t.Fatalf("seed: %v", err)
		}
		err := EnsureEULA(dir, false)
		if err == nil || !strings.Contains(err.Error(), "could not read") {
			t.Fatalf("EnsureEULA(accept=false) error = %v, want read error", err)
		}
	})
}
