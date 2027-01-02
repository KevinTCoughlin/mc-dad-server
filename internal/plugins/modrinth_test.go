package plugins

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func modrinthServer(t *testing.T, versions []map[string]any) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/project/worldedit/version" || r.URL.Query().Get("loaders") != `["paper"]` ||
			r.Header.Get("User-Agent") != userAgent {
			http.Error(w, "unexpected request: "+r.URL.RequestURI(), http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(versions)
	}))
	t.Cleanup(srv.Close)

	origBase := modrinthAPIBase
	modrinthAPIBase = srv.URL + "/v2"
	t.Cleanup(func() { modrinthAPIBase = origBase })
}

func modrinthTestVersion(versionType, fileURL, sha512 string) map[string]any {
	return map[string]any{
		"version_type": versionType,
		"files": []map[string]any{
			{"url": "https://example.invalid/sources.jar", "primary": false},
			{"url": fileURL, "primary": true, "hashes": map[string]any{"sha512": sha512}},
		},
	}
}

// Hangar removed the WorldEdit project, so the default set must resolve it
// from Modrinth.
func TestDefaultWorldEditResolvesFromModrinth(t *testing.T) {
	modrinthServer(t, []map[string]any{
		modrinthTestVersion("beta", "https://example.invalid/beta.jar", "beta"),
		modrinthTestVersion("release", "https://example.invalid/release.jar", "abc123"),
		modrinthTestVersion("release", "https://example.invalid/old.jar", "old"),
	})

	for _, r := range defaultResolvers() {
		if r.name != "WorldEdit" {
			continue
		}
		src, err := r.resolve(t.Context())
		if err != nil {
			t.Fatalf("resolve() unexpected error: %v", err)
		}
		if src.url != "https://example.invalid/release.jar" || src.expected.SHA512 != "abc123" {
			t.Fatalf("got url %q sha512 %q, want the newest release's primary file", src.url, src.expected.SHA512)
		}
		return
	}
	t.Fatal("WorldEdit missing from default resolvers")
}

func TestModrinthSourceWithoutReleaseFails(t *testing.T) {
	modrinthServer(t, []map[string]any{
		modrinthTestVersion("beta", "https://example.invalid/beta.jar", "beta"),
	})

	if _, err := modrinthSource(t.Context(), "worldedit"); err == nil {
		t.Fatal("expected an error when only pre-releases exist")
	}
}
