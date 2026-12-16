package license

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testClient(t *testing.T, status int, body string) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c := NewClient()
	c.baseURL = srv.URL
	return c
}

// A key the API rejects is an answer, not a failure to reach the API: the
// cached "valid" response must not stand in for it. Before, a 404 for a
// deleted or refunded key was returned as an error, and Manager.Validate
// then fell back to the cached valid response, so the key stayed licensed.
func TestManager_Validate_RejectedKeyOverridesTheCache(t *testing.T) {
	for _, tt := range []struct {
		status int
		body   string
	}{
		{http.StatusNotFound, `{"valid":false,"error":"license_key not found.","license_key":null,"instance":null,"meta":null}`},
		{http.StatusBadRequest, `{"valid":false,"error":"This license key is disabled."}`},
		{http.StatusUnprocessableEntity, `{"error":"The license key field is required."}`},
	} {
		m := NewManager(t.TempDir())
		cached := &ValidationResponse{Valid: true, LicenseKey: Key{Status: StatusActive}}
		if err := m.Save(&StoredLicense{
			LicenseKey:     "KEY",
			LastValidated:  time.Now().Add(-48 * time.Hour),
			CachedResponse: cached,
			CacheHMAC:      signCacheHex(cached),
		}); err != nil {
			t.Fatal(err)
		}
		m.client = testClient(t, tt.status, tt.body)

		resp, err := m.Validate(context.Background(), "KEY")
		if err != nil {
			t.Fatalf("%d: Validate: %v", tt.status, err)
		}
		if resp.IsValid() {
			t.Fatalf("%d: a key the API rejected validated from the cache", tt.status)
		}
		if resp.Error == "" {
			t.Errorf("%d: the API's error was lost", tt.status)
		}
		// The rejection replaces the cache, so it can't come back offline.
		stored, err := m.Load()
		if err != nil || stored.CachedResponse == nil || stored.CachedResponse.IsValid() {
			t.Errorf("%d: cache after a rejection: %+v, %v", tt.status, stored, err)
		}
	}
}

// When the API can't answer, the cached response still covers for it.
func TestManager_Validate_OfflineUsesTheCache(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway, http.StatusNotFound} {
		m := NewManager(t.TempDir())
		cached := &ValidationResponse{Valid: true, LicenseKey: Key{Status: StatusActive}}
		if err := m.Save(&StoredLicense{
			LicenseKey:     "KEY",
			LastValidated:  time.Now().Add(-48 * time.Hour),
			CachedResponse: cached,
			CacheHMAC:      signCacheHex(cached),
		}); err != nil {
			t.Fatal(err)
		}
		// A 404 page that is not the API's JSON is a proxy or an outage.
		m.client = testClient(t, status, "<html>Bad gateway</html>")
		resp, err := m.Validate(context.Background(), "KEY")
		if err != nil || !resp.IsValid() {
			t.Errorf("%d: Validate = %+v, %v; want the cached valid response", status, resp, err)
		}
	}
}

func TestClient_ActivationLimitIsAnAnswer(t *testing.T) {
	c := testClient(t, http.StatusBadRequest, `{"activated":false,"error":"This license key has reached the activation limit.","license_key":{},"instance":null,"meta":{}}`)
	m := &Manager{client: c, licenseFile: t.TempDir() + "/.license"}
	_, err := m.Activate(context.Background(), "KEY", "host")
	if err == nil || !strings.Contains(err.Error(), "activation failed: This license key has reached the activation limit.") {
		t.Fatalf("Activate error = %v; want the API's message", err)
	}
}

// An error body goes to the terminal: it is cut short and its control
// characters can't move the cursor or retitle the window.
func TestClient_ErrorBodyIsBoundedAndPrintable(t *testing.T) {
	body := "\x1b]0;pwned\x07\x1b[2J" + strings.Repeat("A", 5000)
	_, err := testClient(t, http.StatusBadGateway, body).Validate(context.Background(), "KEY", "")
	if err == nil {
		t.Fatal("want an error")
	}
	msg := err.Error()
	if strings.ContainsAny(msg, "\x1b\x07") || len(msg) > 300 {
		t.Fatalf("error = %q", msg)
	}
}

func TestClient_OversizedResponse(t *testing.T) {
	_, err := testClient(t, http.StatusOK, `{"valid":true,"error":"`+strings.Repeat("x", maxResponseSize)+`"}`).Validate(context.Background(), "KEY", "")
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("Validate = %v; want a size error", err)
	}
}

func FuzzClientResponse(f *testing.F) {
	f.Add(200, `{"valid":true,"license_key":{"status":"active"}}`)
	f.Add(404, `{"valid":false,"error":"license_key not found."}`)
	f.Add(400, `{"error":""}`)
	f.Add(502, "\x1b[31mbad\x00")
	f.Fuzz(func(t *testing.T, status int, body string) {
		if status < 200 || status > 599 || status == http.StatusNoContent || status == http.StatusNotModified || (status >= 300 && status < 400) {
			return
		}
		resp, err := testClient(t, status, body).Validate(context.Background(), "KEY", "")
		if err != nil {
			if strings.IndexFunc(err.Error(), func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
				t.Fatalf("error carries a control character: %q", err.Error())
			}
			return
		}
		if strings.IndexFunc(resp.Error, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
			t.Fatalf("Error carries a control character: %q", resp.Error)
		}
		if status != http.StatusOK && resp.IsValid() {
			t.Fatalf("status %d validated the key: %q", status, body)
		}
		if status != http.StatusOK && resp.Error == "" {
			t.Fatalf("status %d accepted without the API's error: %q", status, body)
		}
	})
}
