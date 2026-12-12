package cli

import (
	"strings"
	"testing"

	"github.com/KevinTCoughlin/mc-dad-server/internal/config"
	"github.com/KevinTCoughlin/mc-dad-server/internal/platform"
	"github.com/KevinTCoughlin/mc-dad-server/internal/ui"
)

func TestIsPaperOptIn(t *testing.T) {
	t.Parallel()

	tests := []struct {
		serverType string
		version    string
		want       bool
	}{
		{"paper", "26.4", true},
		{"paper", "26.4.0", true},
		{"paper", "26.3", false},
		{"paper", "latest", false},
		{"paper", "26.5", false},
		{"paper", "26.4-rc-1", false},
		{"vanilla", "26.4", false},
		{"fabric", "26.4", false},
	}
	for _, tt := range tests {
		cfg := &config.ServerConfig{ServerType: tt.serverType, Version: tt.version}
		if got := isPaperOptIn(cfg); got != tt.want {
			t.Errorf("isPaperOptIn(%s %s) = %v, want %v", tt.serverType, tt.version, got, tt.want)
		}
	}
}

func TestWarnPaperOptInNamesEveryRisk(t *testing.T) {
	t.Parallel()

	var buf strings.Builder
	warnPaperOptIn(ui.NewWriter(&buf, false))
	out := buf.String()
	for _, want := range []string{
		"Paper 26.4 is an opt-in version",
		"ALPHA",
		"cannot be undone",
		"Back up your worlds first",
		"Minecraft 26.4 client",
		"Geyser and Floodgate do not run on 26.4",
		paperOptInDocsURL,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("warning missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "[INFO]") || strings.Contains(out, "[OK]") {
		t.Errorf("every line should be a warning:\n%s", out)
	}
}

func TestSetupContainerWarnsOnlyForOptInPaper(t *testing.T) {
	setTestHome(t)

	run := func(version string) string {
		t.Helper()
		cmd := SetupContainerCmd{
			Port:       25565,
			Memory:     "4G",
			Type:       "paper",
			MOTD:       "test",
			Players:    20,
			Difficulty: "normal",
			Gamemode:   "survival",
			GC:         "g1gc",
			Whitelist:  true,
			MCVersion:  version,
		}
		var buf strings.Builder
		if err := cmd.Run(&Globals{Runtime: "podman"}, platform.NewMockRunner(), ui.NewWriter(&buf, false), repoDeployer(t)); err != nil {
			t.Fatalf("Run(%s) error = %v", version, err)
		}
		return buf.String()
	}

	def := run("26.3")
	if strings.Contains(def, "ALPHA") || strings.Contains(def, "--build-arg") {
		t.Errorf("the default version must not warn or change the build command:\n%s", def)
	}
	if !strings.Contains(def, "podman build -t mc-dad-server:latest .") {
		t.Errorf("default build command changed:\n%s", def)
	}

	optIn := run("26.4")
	if !strings.Contains(optIn, "Paper 26.4 is an opt-in version") {
		t.Errorf("26.4 did not warn:\n%s", optIn)
	}
	if !strings.Contains(optIn, "podman build --build-arg MC_VERSION=26.4 -t mc-dad-server:latest .") {
		t.Errorf("26.4 build command does not pass the build argument:\n%s", optIn)
	}
}
