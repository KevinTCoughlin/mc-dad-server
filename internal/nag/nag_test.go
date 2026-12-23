package nag

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSignInstallRecord_Deterministic(t *testing.T) {
	ts := time.Date(2025, 1, 15, 12, 0, 0, 0, time.UTC)
	a := signInstallRecord(ts)
	b := signInstallRecord(ts)
	if !bytesEqual(a, b) {
		t.Error("signInstallRecord produced different results for same input")
	}
}

func TestSignInstallRecord_DifferentTimes(t *testing.T) {
	a := signInstallRecord(time.Date(2025, 1, 15, 12, 0, 0, 0, time.UTC))
	b := signInstallRecord(time.Date(2025, 1, 16, 12, 0, 0, 0, time.UTC))
	if bytesEqual(a, b) {
		t.Error("signInstallRecord produced same result for different timestamps")
	}
}

func TestSignInstallRecord_Length(t *testing.T) {
	sig := signInstallRecord(time.Now())
	// SHA-256 produces 32 bytes
	if len(sig) != 32 {
		t.Errorf("signInstallRecord returned %d bytes, want 32", len(sig))
	}
}

func TestVerifyInstallRecord(t *testing.T) {
	now := time.Date(2025, 6, 1, 10, 30, 0, 0, time.UTC)

	tests := []struct {
		name string
		rec  *installRecord
		want bool
	}{
		{
			name: "valid record",
			rec: &installRecord{
				InstalledAt: now,
				HMAC:        hex.EncodeToString(signInstallRecord(now)),
			},
			want: true,
		},
		{
			name: "empty HMAC",
			rec: &installRecord{
				InstalledAt: now,
				HMAC:        "",
			},
			want: false,
		},
		{
			name: "invalid hex",
			rec: &installRecord{
				InstalledAt: now,
				HMAC:        "not-valid-hex!",
			},
			want: false,
		},
		{
			name: "wrong HMAC",
			rec: &installRecord{
				InstalledAt: now,
				HMAC:        "deadbeefdeadbeefdeadbeefdeadbeef",
			},
			want: false,
		},
		{
			name: "tampered timestamp",
			rec: &installRecord{
				InstalledAt: now.Add(-48 * time.Hour), // moved back 2 days
				HMAC:        hex.EncodeToString(signInstallRecord(now)),
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := verifyInstallRecord(tt.rec); got != tt.want {
				t.Errorf("verifyInstallRecord() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestStatusLabel(t *testing.T) {
	tests := []struct {
		name string
		info Info
		want string
	}{
		{
			name: "licensed",
			info: Info{Status: StatusLicensed, CustomerName: "Alice"},
			want: "Licensed to Alice",
		},
		{
			name: "grace period",
			info: Info{Status: StatusGracePeriod, DaysLeft: 3},
			want: "Grace Period (3 days remaining)",
		},
		{
			name: "unlicensed",
			info: Info{Status: StatusUnlicensed},
			want: "Unlicensed (free)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := StatusLabel(tt.info); got != tt.want {
				t.Errorf("StatusLabel() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestResolveGracePeriodDays(t *testing.T) {
	tests := []struct {
		name       string
		installed  time.Time
		wantStatus Status
		wantDays   int
	}{
		{
			name:       "just installed has full 7 days",
			installed:  time.Now().Add(-time.Minute),
			wantStatus: StatusGracePeriod,
			wantDays:   graceDays,
		},
		{
			name:       "seventh day still in grace period",
			installed:  time.Now().Add(-(6*24*time.Hour + time.Hour)),
			wantStatus: StatusGracePeriod,
			wantDays:   1,
		},
		{
			name:       "past 7 days is unlicensed",
			installed:  time.Now().Add(-(7*24*time.Hour + time.Minute)),
			wantStatus: StatusUnlicensed,
			wantDays:   0,
		},
		{
			name:       "future clock skew clamps to graceDays",
			installed:  time.Now().Add(48 * time.Hour),
			wantStatus: StatusGracePeriod,
			wantDays:   graceDays,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			rec := installRecord{
				InstalledAt: tt.installed,
				HMAC:        hex.EncodeToString(signInstallRecord(tt.installed)),
			}
			data, err := json.Marshal(rec)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".mc-dad-installed"), data, 0o644); err != nil {
				t.Fatal(err)
			}

			got := Resolve(t.Context(), dir)
			if got.Status != tt.wantStatus || got.DaysLeft != tt.wantDays {
				t.Fatalf("Resolve() = %+v, want status=%v daysLeft=%d", got, tt.wantStatus, tt.wantDays)
			}
		})
	}
}

func bytesEqual(a, b []byte) bool {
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
