package cli

import (
	"strings"

	"github.com/KevinTCoughlin/mc-dad-server/internal/config"
	"github.com/KevinTCoughlin/mc-dad-server/internal/server"
	"github.com/KevinTCoughlin/mc-dad-server/internal/ui"
)

// paperOptInDocsURL is the section that describes the opt-in Paper version.
const paperOptInDocsURL = "https://github.com/KevinTCoughlin/mc-dad-server/blob/main/docs/paper-compatibility.md#trying-paper-264-alpha"

// isPaperOptIn reports whether cfg asks for server.OptInPaperVersion. That
// version is never a default: it is only reached with an explicit --mc-version.
func isPaperOptIn(cfg *config.ServerConfig) bool {
	return strings.EqualFold(cfg.ServerType, "paper") && server.IsOptInPaperVersion(cfg.Version)
}

// warnPaperOptIn says what choosing the opt-in Paper version means. Commands
// print it before they download or write anything.
func warnPaperOptIn(output *ui.UI) {
	v := server.OptInPaperVersion
	output.Warn("Paper %s is an opt-in version. Paper marks every %s build ALPHA.", v, v)
	output.Warn("The first %s start upgrades an existing world, and the upgrade cannot be undone. Back up your worlds first (mc-dad-server backup).", v)
	output.Warn("Every player needs a Minecraft %s client.", v)
	output.Warn("Geyser and Floodgate do not run on %s yet, so there is no Bedrock cross-play.", v)
	output.Warn("Details: %s", paperOptInDocsURL)
}

// optInBuildArg is the image build argument that selects the opt-in Paper
// version. The Containerfile builds server.DefaultPaperVersion without it.
func optInBuildArg(cfg *config.ServerConfig) string {
	if !isPaperOptIn(cfg) {
		return ""
	}
	return " --build-arg MC_VERSION=" + server.OptInPaperVersion
}
