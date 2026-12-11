package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KevinTCoughlin/mc-dad-server/internal/config"
	"github.com/KevinTCoughlin/mc-dad-server/internal/ui"
)

func TestDefaultConfigUsesSupportedPaper(t *testing.T) {
	t.Parallel()

	if got := config.DefaultConfig().Version; got != SupportedPaperVersion {
		t.Fatalf("default version = %q, want %s", got, SupportedPaperVersion)
	}
}

func TestPaperDownloadURL_Latest(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()

	mux.HandleFunc("/v3/projects/paper/versions", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"versions": []map[string]any{
				{"version": map[string]any{"id": "1.21.4"}},
				{"version": map[string]any{"id": "1.20.4"}},
			},
		})
	})

	mux.HandleFunc("/v3/projects/paper/versions/1.21.4/builds/latest", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"downloads": map[string]any{
				"server:default": map[string]any{
					"name": "paper-1.21.4-42.jar",
					"url":  "https://fill-data.papermc.io/v1/objects/abc123/paper-1.21.4-42.jar",
					"checksums": map[string]any{
						"sha256": "abcdef1234567890",
					},
				},
			},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	art, err := paperArtifact(context.Background(), "latest", srv.URL+"/v3")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expected := "https://fill-data.papermc.io/v1/objects/abc123/paper-1.21.4-42.jar"
	if art.URL != expected {
		t.Fatalf("got %q, want %q", art.URL, expected)
	}
}

func TestPaperDownloadURL_LatestSkipsRCVersions(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()

	mux.HandleFunc("/v3/projects/paper/versions", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"versions": []map[string]any{
				{"version": map[string]any{"id": "1.21.9-rc-1"}},
				{"version": map[string]any{"id": "1.21.8"}},
				{"version": map[string]any{"id": "1.21.7"}},
			},
		})
	})

	mux.HandleFunc("/v3/projects/paper/versions/1.21.8/builds/latest", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"downloads": map[string]any{
				"server:default": map[string]any{
					"name": "paper-1.21.8-1.jar",
					"url":  "https://fill-data.papermc.io/v1/objects/stable123/paper-1.21.8-1.jar",
					"checksums": map[string]any{
						"sha256": "stable123",
					},
				},
			},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	art, err := paperArtifact(context.Background(), "latest", srv.URL+"/v3")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expected := "https://fill-data.papermc.io/v1/objects/stable123/paper-1.21.8-1.jar"
	if art.URL != expected {
		t.Fatalf("got %q, want %q", art.URL, expected)
	}
}

func TestPaperDownloadURL_SpecificVersion(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()

	mux.HandleFunc("/v3/projects/paper/versions/1.20.4/builds/latest", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"downloads": map[string]any{
				"server:default": map[string]any{
					"name": "paper-1.20.4-10.jar",
					"url":  "https://fill-data.papermc.io/v1/objects/def456/paper-1.20.4-10.jar",
					"checksums": map[string]any{
						"sha256": "def4567890abcdef",
					},
				},
			},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	art, err := paperArtifact(context.Background(), "1.20.4", srv.URL+"/v3")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expected := "https://fill-data.papermc.io/v1/objects/def456/paper-1.20.4-10.jar"
	if art.URL != expected {
		t.Fatalf("got %q, want %q", art.URL, expected)
	}
}

func TestPaperDownloadURL_NoVersions(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()

	mux.HandleFunc("/v3/projects/paper/versions", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"versions": []any{},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	_, err := paperArtifact(context.Background(), "latest", srv.URL+"/v3")
	if err == nil {
		t.Fatal("expected error for empty versions")
	}
	if !strings.Contains(err.Error(), "no Paper versions found") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPaperDownloadURL_NoStableVersions(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()

	mux.HandleFunc("/v3/projects/paper/versions", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"versions": []map[string]any{
				{"version": map[string]any{"id": "1.21.9-rc-1"}},
				{"version": map[string]any{"id": "1.21.9-beta-1"}},
			},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	_, err := paperArtifact(context.Background(), "latest", srv.URL+"/v3")
	if err == nil {
		t.Fatal("expected error for missing stable versions")
	}
	if !strings.Contains(err.Error(), "no stable Paper versions found") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPaperDownloadURL_MissingSHA256(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/v3/projects/paper/versions/1.21.4/builds/latest", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": 12,
			"downloads": map[string]any{
				"server:default": map[string]any{
					"name": "paper.jar",
					"url":  "https://example.invalid/paper.jar",
					"checksums": map[string]any{
						"sha256": "",
					},
				},
			},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	_, err := paperArtifact(context.Background(), "1.21.4", srv.URL+"/v3")
	if err == nil {
		t.Fatal("expected error for missing SHA-256")
	}
	if !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("error = %v, want a SHA-256 refusal", err)
	}
}

func TestPaperDownloadURL_NoDownload(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()

	mux.HandleFunc("/v3/projects/paper/versions/1.21.4/builds/latest", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"downloads": map[string]any{},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	_, err := paperArtifact(context.Background(), "1.21.4", srv.URL+"/v3")
	if err == nil {
		t.Fatal("expected error for missing download")
	}
	if !strings.Contains(err.Error(), "no download found") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPaperDownloadURL_LatestCapsAtSupportedRelease(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/v3/projects/paper/versions", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"versions": []map[string]any{
				{"version": map[string]any{"id": "26.5"}},
				{"version": map[string]any{"id": "26.5-snapshot-1"}},
				{"version": map[string]any{"id": "26.4"}},
				{"version": map[string]any{"id": "26.4-rc-2"}},
				{"version": map[string]any{"id": "26.3"}},
			},
		})
	})
	mux.HandleFunc("/v3/projects/paper/versions/26.4/builds/latest", func(w http.ResponseWriter, _ *http.Request) {
		writePaperBuild(w, MinPaperBuild, fmt.Sprintf("https://fill-data.papermc.io/v1/objects/paper264/paper-26.4-%d.jar", MinPaperBuild))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	art, err := paperArtifact(context.Background(), "latest", srv.URL+"/v3")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expected := fmt.Sprintf("https://fill-data.papermc.io/v1/objects/paper264/paper-26.4-%d.jar", MinPaperBuild)
	if art.URL != expected {
		t.Fatalf("got %q, want %q", art.URL, expected)
	}
}

func TestPaperDownloadURL_RejectsNewerRelease(t *testing.T) {
	t.Parallel()

	_, err := paperArtifact(context.Background(), "26.5", "http://paper.invalid")
	if err == nil {
		t.Fatal("expected 26.5 to be refused")
	}
	if !strings.Contains(err.Error(), "newest supported release is 26.4") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPaperDownloadURL_RejectsSnapshot(t *testing.T) {
	t.Parallel()

	_, err := paperArtifact(context.Background(), "26.4-rc-2", "http://paper.invalid")
	if err == nil {
		t.Fatal("expected snapshot to be refused")
	}
	if !strings.Contains(err.Error(), "snapshots") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPaperDownloadURL_RejectsBuildBeforeFixes(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/v3/projects/paper/versions/26.3/builds/latest", func(w http.ResponseWriter, _ *http.Request) {
		writePaperBuild(w, 232, "https://fill-data.papermc.io/v1/objects/old/paper-26.3-232.jar")
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	_, err := paperArtifact(context.Background(), "26.3", srv.URL+"/v3")
	if err == nil {
		t.Fatal("expected build 232 to be refused")
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("need build %d", minPaperBuild26_3)) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPaperDownloadURL_RejectsBuildBelow26_4Floor(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/v3/projects/paper/versions/26.4/builds/latest", func(w http.ResponseWriter, _ *http.Request) {
		writePaperBuild(w, MinPaperBuild-1, fmt.Sprintf("https://fill-data.papermc.io/v1/objects/old/paper-26.4-%d.jar", MinPaperBuild-1))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	_, err := paperArtifact(context.Background(), "26.4", srv.URL+"/v3")
	if err == nil {
		t.Fatalf("expected build %d to be refused", MinPaperBuild-1)
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("need build %d", MinPaperBuild)) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestMinPaperBuildFor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		version string
		floor   int
		ok      bool
	}{
		{"26.4", MinPaperBuild, true},
		{"26.4.0", MinPaperBuild, true},
		{"26.3", minPaperBuild26_3, true},
		{"26.4.1", 0, false},
		{"26.2", 0, false},
		{"1.21.11", 0, false},
	}
	for _, tt := range tests {
		floor, ok := minPaperBuildFor(tt.version)
		if floor != tt.floor || ok != tt.ok {
			t.Errorf("minPaperBuildFor(%q) = %d, %v; want %d, %v", tt.version, floor, ok, tt.floor, tt.ok)
		}
	}
}

func TestPaperDownloadURL_AcceptsMinimumFixedBuild(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/v3/projects/paper/versions/26.4/builds/latest", func(w http.ResponseWriter, _ *http.Request) {
		writePaperBuild(w, MinPaperBuild, fmt.Sprintf("https://fill-data.papermc.io/v1/objects/min/paper-26.4-%d.jar", MinPaperBuild))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	rel, err := resolvePaperRelease(context.Background(), SupportedPaperVersion, srv.URL+"/v3")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expected := fmt.Sprintf("https://fill-data.papermc.io/v1/objects/min/paper-26.4-%d.jar", MinPaperBuild)
	if rel.Artifact.URL != expected {
		t.Fatalf("got %q, want %q", rel.Artifact.URL, expected)
	}
	if rel.Version != SupportedPaperVersion || rel.Build != MinPaperBuild {
		t.Fatalf("release = %+v", rel)
	}
}

func TestPaperDownloadURL_NoSupportedVersion(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/v3/projects/paper/versions", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"versions": []map[string]any{
				{"version": map[string]any{"id": "26.5"}},
				{"version": map[string]any{"id": "26.5-snapshot-1"}},
			},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	_, err := paperArtifact(context.Background(), "latest", srv.URL+"/v3")
	if err == nil {
		t.Fatal("expected error when every version is newer than 26.4")
	}
	if !strings.Contains(err.Error(), "no Paper version at or below 26.4") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestComparePaperVersions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		a, b string
		want int
	}{
		{"26.3", "26.3", 0},
		{"26.3", "26.3.0", 0},
		{"26.2", "26.3", -1},
		{"26.4", "26.3", 1},
		{"26.10", "26.3", 1},
		{"1.21.11", "26.3", -1},
		{"26.3.1", "26.3", 1},
	}
	for _, tt := range tests {
		got, ok := comparePaperVersions(tt.a, tt.b)
		if !ok {
			t.Fatalf("comparePaperVersions(%q, %q) did not parse", tt.a, tt.b)
		}
		if got != tt.want {
			t.Fatalf("comparePaperVersions(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
	if _, ok := comparePaperVersions("26.4-snapshot-5", "26.3"); ok {
		t.Fatal("snapshot version should not compare as stable")
	}
}

func TestContainerPinsMatchSupportedPaper(t *testing.T) {
	t.Parallel()

	root := filepath.Join("..", "..")
	container, err := os.ReadFile(filepath.Join(root, "Containerfile"))
	if err != nil {
		t.Fatalf("reading Containerfile: %v", err)
	}
	compose, err := os.ReadFile(filepath.Join(root, "compose.yml"))
	if err != nil {
		t.Fatalf("reading compose.yml: %v", err)
	}
	text := string(container)
	for _, want := range []string{
		"ARG MC_VERSION=" + SupportedPaperVersion,
		fmt.Sprintf("ARG PAPER_MIN_BUILD=%d", MinPaperBuild),
		"ARG GEYSER_VERSION=2.12.2",
		"ARG GEYSER_BUILD=1333",
		"ARG MULTIVERSE_VERSION=5.8.2",
		"ARG WORLDEDIT_VERSION=7.4.6",
		"FROM eclipse-temurin:25-jre-alpine@",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("Containerfile missing %q", want)
		}
	}
	if !strings.Contains(string(compose), "MC_VERSION: \"${MC_VERSION:-"+SupportedPaperVersion+"}\"") {
		t.Errorf("compose.yml default MC_VERSION is not %s", SupportedPaperVersion)
	}
}

func writePaperBuild(w http.ResponseWriter, id int, url string) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id": id,
		"downloads": map[string]any{
			"server:default": map[string]any{
				"name": "paper.jar",
				"url":  url,
				"checksums": map[string]any{
					"sha256": "abc",
				},
			},
		},
	})
}

func TestPaperDownloadURL_UserAgent(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()

	mux.HandleFunc("/v3/projects/paper/versions/1.21.4/builds/latest", func(w http.ResponseWriter, r *http.Request) {
		ua := r.Header.Get("User-Agent")
		if ua != paperUserAgent {
			t.Errorf("User-Agent = %q, want %q", ua, paperUserAgent)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"downloads": map[string]any{
				"server:default": map[string]any{
					"name": "paper-1.21.4-1.jar",
					"url":  "https://fill-data.papermc.io/v1/objects/xyz/paper-1.21.4-1.jar",
					"checksums": map[string]any{
						"sha256": "xyz",
					},
				},
			},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	_, err := paperArtifact(context.Background(), "1.21.4", srv.URL+"/v3")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestFetchAndVerifyRetriesTransientHTTPFailure(t *testing.T) {
	setDownloadRetryDelay(t, 0)

	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if attempts.Add(1) < downloadAttempts {
			http.Error(w, "temporary outage", http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte("hello\n"))
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "server.jar")
	art := Artifact{URL: srv.URL, SHA256: helloSHA256}
	if err := fetchAndVerify(context.Background(), art, dest, ui.NewWriter(&bytes.Buffer{}, false)); err != nil {
		t.Fatalf("fetchAndVerify() error = %v", err)
	}
	if attempts.Load() != downloadAttempts {
		t.Fatalf("attempts = %d, want %d", attempts.Load(), downloadAttempts)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("reading dest: %v", err)
	}
	if string(got) != "hello\n" {
		t.Fatalf("dest = %q, want hello fixture", got)
	}
}

func TestFetchAndVerifyKeepsExistingJarOnChecksumFailure(t *testing.T) {
	setDownloadRetryDelay(t, 0)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("corrupt\n"))
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "server.jar")
	if err := os.WriteFile(dest, []byte("existing\n"), 0o644); err != nil {
		t.Fatalf("writing existing jar: %v", err)
	}

	art := Artifact{URL: srv.URL, SHA256: helloSHA256}
	err := fetchAndVerify(context.Background(), art, dest, ui.NewWriter(&bytes.Buffer{}, false))
	if err == nil {
		t.Fatal("expected checksum failure")
	}
	if !strings.Contains(err.Error(), "verifying server JAR") {
		t.Fatalf("error = %v, want verifying server JAR", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("reading dest: %v", err)
	}
	if string(got) != "existing\n" {
		t.Fatalf("dest = %q, want existing jar to remain", got)
	}
}

func setDownloadRetryDelay(t *testing.T, delay time.Duration) {
	t.Helper()

	old := downloadRetryDelay
	downloadRetryDelay = delay
	t.Cleanup(func() {
		downloadRetryDelay = old
	})
}
