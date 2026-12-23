package parkour

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/KevinTCoughlin/mc-dad-server/internal/ui"
)

func TestDefaultMaps(t *testing.T) {
	maps := DefaultMaps()
	if len(maps) != 5 {
		t.Fatalf("expected 5 maps, got %d", len(maps))
	}

	expected := []string{
		"parkour-spiral",
		"parkour-spiral-3",
		"parkour-volcano",
		"parkour-pyramid",
		"parkour-paradise",
	}

	for i, m := range maps {
		if m.Name != expected[i] {
			t.Errorf("map %d: expected name %q, got %q", i, expected[i], m.Name)
		}
		if m.URL == "" {
			t.Errorf("map %d (%s): URL is empty", i, m.Name)
		}
	}
}

func TestParkourWorldYML(t *testing.T) {
	if ParkourWorldYML == "" {
		t.Fatal("ParkourWorldYML should not be empty")
	}
}

func TestDownloadAndExtractMapStagesInsideServerDir(t *testing.T) {
	zipPath := writeZip(t, map[string]string{
		"./":              "",
		"world/level.dat": "leveldata",
	})
	zipBytes, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(zipBytes)
	}))
	defer srv.Close()

	serverDir := t.TempDir()
	// Point TMPDIR at a nonexistent path so staging in the system temp dir
	// fails deterministically: staging must happen inside serverDir so
	// os.Rename stays on the same filesystem as dest (avoiding EXDEV when
	// /tmp is tmpfs).
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing-tmp"))

	entry := MapEntry{Name: "parkour-test", URL: srv.URL + "/map.zip"}
	if err := downloadAndExtractMap(context.Background(), entry, serverDir, nil, ui.Default()); err != nil {
		t.Fatalf("downloadAndExtractMap() error = %v", err)
	}

	got, err := os.ReadFile(filepath.Join(serverDir, "parkour-test", "level.dat"))
	if err != nil {
		t.Fatalf("reading installed level.dat: %v", err)
	}
	if string(got) != "leveldata" {
		t.Fatalf("level.dat = %q, want leveldata", got)
	}
	if _, err := os.Stat(filepath.Join(serverDir, "parkour-test", "paper-world.yml")); err != nil {
		t.Fatalf("paper-world.yml missing: %v", err)
	}
	entries, err := os.ReadDir(serverDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "parkour-test" {
		t.Fatalf("unexpected leftover entries in serverDir: %v", entries)
	}
}
