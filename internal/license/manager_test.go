package license

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSignCache_NilResponse(t *testing.T) {
	if got := signCache(nil); got != nil {
		t.Errorf("signCache(nil) = %v, want nil", got)
	}
}

func TestSignCache_Deterministic(t *testing.T) {
	resp := &ValidationResponse{
		Valid:      true,
		LicenseKey: Key{Status: StatusActive},
	}
	a := signCache(resp)
	b := signCache(resp)
	if !equal(a, b) {
		t.Errorf("signCache produced different results for same input")
	}
}

func TestSignCache_DifferentInputsDifferentOutput(t *testing.T) {
	a := signCache(&ValidationResponse{Valid: true, LicenseKey: Key{Status: StatusActive}})
	b := signCache(&ValidationResponse{Valid: false, LicenseKey: Key{Status: StatusInactive}})
	if equal(a, b) {
		t.Error("signCache produced same result for different inputs")
	}
}

func TestSignCacheHex_NilResponse(t *testing.T) {
	if got := signCacheHex(nil); got != "" {
		t.Errorf("signCacheHex(nil) = %q, want empty", got)
	}
}

func TestSignCacheHex_ValidHex(t *testing.T) {
	resp := &ValidationResponse{Valid: true, LicenseKey: Key{Status: StatusActive}}
	h := signCacheHex(resp)
	if h == "" {
		t.Fatal("signCacheHex returned empty string")
	}
	if _, err := hex.DecodeString(h); err != nil {
		t.Errorf("signCacheHex returned invalid hex: %v", err)
	}
}

func TestVerifyCacheHMAC(t *testing.T) {
	resp := &ValidationResponse{
		Valid:      true,
		LicenseKey: Key{Status: StatusActive, ActivationLimit: 5, ActivationUsage: 1},
	}

	tests := []struct {
		name   string
		stored *StoredLicense
		want   bool
	}{
		{
			name:   "nil stored",
			stored: nil,
			want:   false,
		},
		{
			name:   "nil cached response",
			stored: &StoredLicense{CacheHMAC: "abc"},
			want:   false,
		},
		{
			name:   "empty HMAC",
			stored: &StoredLicense{CachedResponse: resp, CacheHMAC: ""},
			want:   false,
		},
		{
			name:   "invalid hex in HMAC",
			stored: &StoredLicense{CachedResponse: resp, CacheHMAC: "not-valid-hex!"},
			want:   false,
		},
		{
			name:   "wrong HMAC",
			stored: &StoredLicense{CachedResponse: resp, CacheHMAC: "deadbeef"},
			want:   false,
		},
		{
			name:   "valid HMAC",
			stored: &StoredLicense{CachedResponse: resp, CacheHMAC: signCacheHex(resp)},
			want:   true,
		},
		{
			name: "tampered response",
			stored: &StoredLicense{
				CachedResponse: &ValidationResponse{
					Valid:      true,
					LicenseKey: Key{Status: StatusActive, ActivationLimit: 5, ActivationUsage: 2},
				},
				CacheHMAC: signCacheHex(resp), // HMAC from original, response changed
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := verifyCacheHMAC(tt.stored); got != tt.want {
				t.Errorf("verifyCacheHMAC() = %v, want %v", got, tt.want)
			}
		})
	}
}

func equal(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestManagerValidateDifferentKeyClearsStaleInstance(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(ValidationResponse{
			Valid:      true,
			LicenseKey: Key{Status: StatusActive, Key: "KEY-NEW"},
		})
	}))
	defer srv.Close()

	mgr := NewManager(t.TempDir())
	mgr.client.baseURL = srv.URL
	mgr.client.httpClient = srv.Client()

	oldResp := &ValidationResponse{
		Valid:      true,
		LicenseKey: Key{Status: StatusActive, Key: "KEY-OLD"},
		Instance:   Instance{ID: "inst-old", Name: "old-box"},
	}
	if err := mgr.Save(&StoredLicense{
		LicenseKey:     "KEY-OLD",
		InstanceID:     "inst-old",
		InstanceName:   "old-box",
		LastValidated:  time.Now(),
		CachedResponse: oldResp,
		CacheHMAC:      signCacheHex(oldResp),
	}); err != nil {
		t.Fatal(err)
	}

	resp, err := mgr.Validate(context.Background(), "KEY-NEW")
	if err != nil {
		t.Fatalf("Validate(KEY-NEW) error: %v", err)
	}
	if !resp.IsValid() {
		t.Fatalf("Validate(KEY-NEW) returned invalid response: %+v", resp)
	}

	stored, err := mgr.Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if stored.LicenseKey != "KEY-NEW" {
		t.Fatalf("stored LicenseKey = %q, want KEY-NEW", stored.LicenseKey)
	}
	if stored.InstanceID != "" || stored.InstanceName != "" {
		t.Fatalf("stale instance leaked across keys: ID=%q Name=%q, want empty", stored.InstanceID, stored.InstanceName)
	}
}

func TestManagerValidateInvalidDifferentKeyPreservesStoredLicense(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(ValidationResponse{
			Valid: false,
			Error: "license_key not found.",
		})
	}))
	defer srv.Close()

	mgr := NewManager(t.TempDir())
	mgr.client.baseURL = srv.URL
	mgr.client.httpClient = srv.Client()

	oldResp := &ValidationResponse{
		Valid:      true,
		LicenseKey: Key{Status: StatusActive, Key: "KEY-OLD"},
		Instance:   Instance{ID: "inst-old", Name: "old-box"},
	}
	if err := mgr.Save(&StoredLicense{
		LicenseKey:     "KEY-OLD",
		InstanceID:     "inst-old",
		InstanceName:   "old-box",
		LastValidated:  time.Now(),
		CachedResponse: oldResp,
		CacheHMAC:      signCacheHex(oldResp),
	}); err != nil {
		t.Fatal(err)
	}

	resp, err := mgr.Validate(context.Background(), "TYPO-KEY")
	if err != nil {
		t.Fatalf("Validate(TYPO-KEY) unexpected error: %v", err)
	}
	if resp.IsValid() {
		t.Fatalf("Validate(TYPO-KEY) unexpectedly valid")
	}

	stored, err := mgr.Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if stored == nil || stored.LicenseKey != "KEY-OLD" || stored.InstanceID != "inst-old" {
		t.Fatalf("existing stored license was overwritten: %+v", stored)
	}
}

func TestManagerValidateOfflineIgnoresInvalidCachedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	mgr := NewManager(t.TempDir())
	mgr.client.baseURL = srv.URL
	mgr.client.httpClient = srv.Client()

	expiredResp := &ValidationResponse{
		Valid:      false,
		LicenseKey: Key{Status: StatusExpired, Key: "KEY-EXP"},
	}
	if err := mgr.Save(&StoredLicense{
		LicenseKey:     "KEY-EXP",
		LastValidated:  time.Now().Add(-48 * time.Hour),
		CachedResponse: expiredResp,
		CacheHMAC:      signCacheHex(expiredResp),
	}); err != nil {
		t.Fatal(err)
	}

	if resp, err := mgr.Validate(context.Background(), "KEY-EXP"); err == nil {
		t.Fatalf("Validate(KEY-EXP) offline returned invalid cached response with nil error: %+v", resp)
	}
}
