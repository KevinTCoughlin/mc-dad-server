package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/KevinTCoughlin/mc-dad-server/internal/config"
	"github.com/KevinTCoughlin/mc-dad-server/internal/configs"
	"github.com/KevinTCoughlin/mc-dad-server/internal/platform"
	"github.com/KevinTCoughlin/mc-dad-server/internal/server"
	"github.com/KevinTCoughlin/mc-dad-server/internal/ui"
)

// GenerateComposeCmd generates a compose.yml for Docker / Podman Compose.
type GenerateComposeCmd struct {
	Port       int    `help:"Server port" default:"25565"`
	Memory     string `help:"Container memory. 'auto' sizes the limit from host RAM and sets the JVM heap to 75% of that limit. An explicit size (4G, 2048M) is a fixed heap, with a container limit 1 GiB higher." default:"auto"`
	Type       string `help:"Server type" default:"paper" enum:"paper,fabric,vanilla" name:"type"`
	MOTD       string `help:"Message of the day" default:"Dads Minecraft Server" name:"motd"`
	Players    int    `help:"Max players" default:"20" name:"players"`
	Difficulty string `help:"Difficulty" default:"normal" enum:"peaceful,easy,normal,hard"`
	Gamemode   string `help:"Game mode" default:"survival" enum:"survival,creative,adventure" name:"gamemode"`
	GC         string `help:"Garbage collector" default:"g1gc" enum:"g1gc,zgc,G1GC,ZGC" name:"gc"`
	Whitelist  bool   `help:"Enable whitelist" default:"true" negatable:""`
	MCVersion  string `help:"Minecraft version. 'latest' is the newest stable Paper release at or below 26.3. Paper 26.4 (alpha) is installed only when named here; newer releases are refused." default:"26.3" name:"mc-version"`
	Output     string `help:"Output directory for compose.yml" default:"." name:"output"`
}

func (cmd *GenerateComposeCmd) toConfig() *config.ServerConfig {
	return &config.ServerConfig{
		Edition:    "java",
		Dir:        cmd.Output,
		Port:       cmd.Port,
		Memory:     cmd.Memory,
		ServerType: cmd.Type,
		MOTD:       cmd.MOTD,
		MaxPlayers: cmd.Players,
		Difficulty: cmd.Difficulty,
		GameMode:   cmd.Gamemode,
		GCType:     strings.ToLower(cmd.GC),
		Whitelist:  cmd.Whitelist,
		Version:    cmd.MCVersion,
		MaxBackups: 5,
		// The generated unit and compose file both name the container
		// "minecraft"; Validate requires the field to be set.
		SessionName: "minecraft",
	}
}

// Run generates a compose.yml file.
func (cmd *GenerateComposeCmd) Run(_ *Globals, runner platform.CommandRunner, output *ui.UI, deployer *configs.Deployer) error {
	ctx := context.Background()
	plan, err := resolveContainerMemory(cmd.Memory, output)
	if err != nil {
		return err
	}
	cfg := cmd.toConfig()
	applyContainerPlan(cfg, plan)
	if err := cfg.Validate(); err != nil {
		return err
	}
	if strings.EqualFold(cfg.ServerType, "paper") {
		// itzg/minecraft-server downloads Paper itself. Resolve the same
		// version ceiling and build floor as the installer before writing
		// VERSION and PAPER_BUILD into the compose file.
		paperOptIn := isPaperOptIn(cfg)
		if paperOptIn {
			warnPaperOptIn(output)
		}
		rel, err := server.ResolvePaperRelease(ctx, cfg.Version)
		if err != nil {
			return fmt.Errorf("resolving Paper version: %w", err)
		}
		cfg.Version = rel.Version
		cfg.PaperBuild = rel.Build
		// The image only downloads alpha builds from its experimental channel.
		cfg.PaperExperimental = paperOptIn
		output.Info("Paper %s build %d", rel.Version, rel.Build)
	}

	if err := deployer.DeployCompose(cfg, cmd.Output); err != nil {
		return fmt.Errorf("generating compose.yml: %w", err)
	}

	runtime := platform.DetectContainerRuntime(runner)
	if runtime == platform.RuntimeApple {
		// Apple's `container` has no compose; point at the native path.
		output.Success("compose.yml written to %s", cmd.Output)
		output.Info("")
		output.Info("Apple's container runtime has no compose support.")
		output.Info("Use 'mc-dad-server setup-container' for a launchd-managed container,")
		output.Info("or run this file with:  podman compose up -d  /  docker compose up -d")
		output.Info("")
		return nil
	}
	if runtime == platform.RuntimeUnknown {
		runtime = platform.RuntimeDocker
	}

	output.Success("compose.yml written to %s", cmd.Output)
	output.Info("")
	output.Info("Start with:  %s compose up -d", runtime)
	if runtime == "podman" {
		output.Info("       or:   docker compose up -d")
	} else {
		output.Info("       or:   podman compose up -d")
	}
	output.Info("Stop with:   %s compose down", runtime)
	output.Info("")
	return nil
}
