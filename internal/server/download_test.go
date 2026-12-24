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
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KevinTCoughlin/mc-dad-server/internal/config"
	"github.com/KevinTCoughlin/mc-dad-server/internal/ui"
)

func TestDefaultConfigUsesDefaultPaper(t *testing.T) {
	t.Parallel()

	if DefaultPaperVersion != "26.3" {
		t.Fatalf("DefaultPaperVersion = %q, want 26.3", DefaultPaperVersion)
	}
	if got := config.DefaultConfig().Version; got != DefaultPaperVersion {
		t.Fatalf("default version = %q, want %s", got, DefaultPaperVersion)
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

func TestPaperDownloadURL_LatestCapsAtDefaultRelease(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/v3/projects/paper/versions", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"versions": []map[string]any{
				{"version": map[string]any{"id": "26.5"}},
				{"version": map[string]any{"id": "26.4"}},
				{"version": map[string]any{"id": "26.4-snapshot-5"}},
				{"version": map[string]any{"id": "26.3"}},
				{"version": map[string]any{"id": "26.2"}},
			},
		})
	})
	mux.HandleFunc("/v3/projects/paper/versions/26.3/builds/latest", func(w http.ResponseWriter, _ *http.Request) {
		writePaperBuild(w, MinPaperBuild, fmt.Sprintf("https://fill-data.papermc.io/v1/objects/paper263/paper-26.3-%d.jar", MinPaperBuild))
	})
	// 26.4 is listed with a plain numeric id and has an acceptable build, but
	// it is opt-in: "latest" must not ask for it.
	mux.HandleFunc("/v3/projects/paper/versions/26.4/builds/latest", func(w http.ResponseWriter, _ *http.Request) {
		t.Error("latest requested a Paper 26.4 build")
		writePaperBuild(w, MinOptInPaperBuild, fmt.Sprintf("https://fill-data.papermc.io/v1/objects/paper264/paper-26.4-%d.jar", MinOptInPaperBuild))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	for _, version := range []string{"latest", ""} {
		rel, err := resolvePaperRelease(context.Background(), version, srv.URL+"/v3")
		if err != nil {
			t.Fatalf("%q: unexpected error: %v", version, err)
		}
		expected := fmt.Sprintf("https://fill-data.papermc.io/v1/objects/paper263/paper-26.3-%d.jar", MinPaperBuild)
		if rel.Artifact.URL != expected {
			t.Fatalf("%q: got %q, want %q", version, rel.Artifact.URL, expected)
		}
		if rel.Version != "26.3" {
			t.Fatalf("%q resolved to Paper %s, want 26.3", version, rel.Version)
		}
	}
}

func TestPaperDownloadURL_RejectsNewerRelease(t *testing.T) {
	t.Parallel()

	for _, version := range []string{"26.5", "26.4.1", "26.10", "27.1"} {
		_, err := paperArtifact(context.Background(), version, "http://paper.invalid")
		if err == nil {
			t.Fatalf("expected %s to be refused", version)
		}
		if !strings.Contains(err.Error(), "newest supported release is 26.3") {
			t.Fatalf("%s: unexpected error: %v", version, err)
		}
	}
}

func TestPaperDownloadURL_RejectsSnapshot(t *testing.T) {
	t.Parallel()

	for _, version := range []string{"26.4-snapshot-5", "26.4-rc-1", "26.4-pre-2", "26.5-snapshot-1"} {
		_, err := paperArtifact(context.Background(), version, "http://paper.invalid")
		if err == nil {
			t.Fatalf("expected %s to be refused", version)
		}
		if !strings.Contains(err.Error(), "snapshots") {
			t.Fatalf("%s: unexpected error: %v", version, err)
		}
	}
}

func TestPaperDownloadURL_AcceptsExplicitOptIn(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/v3/projects/paper/versions/26.4/builds/latest", func(w http.ResponseWriter, _ *http.Request) {
		writePaperBuild(w, MinOptInPaperBuild, fmt.Sprintf("https://fill-data.papermc.io/v1/objects/optin/paper-26.4-%d.jar", MinOptInPaperBuild))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	rel, err := resolvePaperRelease(context.Background(), OptInPaperVersion, srv.URL+"/v3")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expected := fmt.Sprintf("https://fill-data.papermc.io/v1/objects/optin/paper-26.4-%d.jar", MinOptInPaperBuild)
	if rel.Artifact.URL != expected {
		t.Fatalf("got %q, want %q", rel.Artifact.URL, expected)
	}
	if rel.Version != "26.4" || rel.Build != 62 {
		t.Fatalf("release = %s build %d, want 26.4 build 62", rel.Version, rel.Build)
	}
}

func TestPaperDownloadURL_RejectsBuildBelowOptInFloor(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/v3/projects/paper/versions/26.4/builds/latest", func(w http.ResponseWriter, _ *http.Request) {
		writePaperBuild(w, 61, "https://fill-data.papermc.io/v1/objects/old/paper-26.4-61.jar")
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	_, err := paperArtifact(context.Background(), "26.4", srv.URL+"/v3")
	if err == nil {
		t.Fatal("expected 26.4 build 61 to be refused")
	}
	if !strings.Contains(err.Error(), "need build 62") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestIsOptInPaperVersion(t *testing.T) {
	t.Parallel()

	tests := []struct {
		version string
		want    bool
	}{
		{"26.4", true},
		{"26.4.0", true},
		{"26.3", false},
		{"26.4.1", false},
		{"26.5", false},
		{"26.4-rc-1", false},
		{"26.4-snapshot-5", false},
		{"latest", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := IsOptInPaperVersion(tt.version); got != tt.want {
			t.Errorf("IsOptInPaperVersion(%q) = %v, want %v", tt.version, got, tt.want)
		}
	}
}

func TestMinPaperBuildFor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		version string
		floor   int
		ok      bool
	}{
		{"26.3", 278, true},
		{"26.3.0", 278, true},
		{"26.4", 62, true},
		{"26.4.0", 62, true},
		{"26.3.1", 0, false},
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

func TestPaperDownloadURL_RejectsBuildBeforeFixes(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/v3/projects/paper/versions/26.3/builds/latest", func(w http.ResponseWriter, _ *http.Request) {
		writePaperBuild(w, 277, "https://fill-data.papermc.io/v1/objects/old/paper-26.3-277.jar")
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	_, err := paperArtifact(context.Background(), "26.3", srv.URL+"/v3")
	if err == nil {
		t.Fatal("expected 26.3 build 277 to be refused")
	}
	if !strings.Contains(err.Error(), "need build 278") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPaperDownloadURL_AcceptsMinimumFixedBuild(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/v3/projects/paper/versions/26.3/builds/latest", func(w http.ResponseWriter, _ *http.Request) {
		writePaperBuild(w, MinPaperBuild, fmt.Sprintf("https://fill-data.papermc.io/v1/objects/min/paper-26.3-%d.jar", MinPaperBuild))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	rel, err := resolvePaperRelease(context.Background(), DefaultPaperVersion, srv.URL+"/v3")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expected := fmt.Sprintf("https://fill-data.papermc.io/v1/objects/min/paper-26.3-%d.jar", MinPaperBuild)
	if rel.Artifact.URL != expected {
		t.Fatalf("got %q, want %q", rel.Artifact.URL, expected)
	}
	if rel.Version != DefaultPaperVersion || rel.Build != MinPaperBuild {
		t.Fatalf("release = %+v", rel)
	}
}

func TestPaperDownloadURL_NoSupportedVersion(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/v3/projects/paper/versions", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"versions": []map[string]any{
				{"version": map[string]any{"id": "26.4"}},
				{"version": map[string]any{"id": "26.4-snapshot-5"}},
			},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	_, err := paperArtifact(context.Background(), "latest", srv.URL+"/v3")
	if err == nil {
		t.Fatal("expected error when every version is newer than 26.3")
	}
	if !strings.Contains(err.Error(), "no Paper version at or below 26.3") {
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

func TestContainerPinsMatchDefaultPaper(t *testing.T) {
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
		"ARG MC_VERSION=" + DefaultPaperVersion,
		fmt.Sprintf("ARG PAPER_MIN_BUILD=%d", MinPaperBuild),
		fmt.Sprintf("ARG PAPER_OPT_IN_MIN_BUILD=%d", MinOptInPaperBuild),
		fmt.Sprintf("SUPPORTED=%q", DefaultPaperVersion),
		fmt.Sprintf("OPT_IN=%q", OptInPaperVersion),
		"ARG GEYSER_VERSION=2.12.2",
		"ARG GEYSER_BUILD=1352",
		"ARG MULTIVERSE_VERSION=5.8.2",
		"ARG WORLDEDIT_VERSION=7.4.6",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("Containerfile missing %q", want)
		}
	}
	if !regexp.MustCompile(`(?m)^FROM docker\.io/library/eclipse-temurin:25-jre-alpine@sha256:[a-f0-9]{64} AS runtime\r?$`).Match(container) {
		t.Error("expected the fully qualified Java 25 runtime pinned by SHA-256 digest")
	}
	if !strings.Contains(string(compose), "MC_VERSION: \"${MC_VERSION:-"+DefaultPaperVersion+"}\"") {
		t.Errorf("compose.yml default MC_VERSION is not %s", DefaultPaperVersion)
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
