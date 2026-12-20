# CLAUDE.md

## What is this?

MC Dad Server — a single-binary CLI that installs and manages a Minecraft server (Java/Bedrock cross-play via Geyser, PaperMC tuned configs, parkour, chat filter, playit.gg tunnel). Supports bare-metal (GNU screen) and container (Podman/Docker, or Apple `container` on macOS) modes. Targets Linux (primary), macOS, and Windows. Written in Go.

## Build & Test

```bash
go build ./cmd/mc-dad-server/          # build
go test -race ./...                    # test (all packages)
go vet ./...                           # vet
golangci-lint run                      # lint (install: just tools — pins the commit in the justfile and builds it with this repo's toolchain)
gofumpt -w .                           # format (install: go install mvdan.cc/gofumpt@latest)
bun install --frozen-lockfile          # Bun sidecar type declarations
bun check                              # Bun sidecar typecheck (runtime, scripts, tests)
bun lint embedded/bun tests/bun        # Bun sidecar lint
bun test tests/bun                     # Bun sidecar tests (fake servers on 127.0.0.1)
```

Or via justfile: `just build`, `just test`, `just lint`, `just check` (all).

## Project Layout

```
cmd/mc-dad-server/          Entry point
embedded.go                 go:embed directive for embedded/ (root package mcdadserver)
internal/
  cli/                      Kong CLI structs and command handlers
    cli.go                  Globals + CLI struct (top-level command tree)
    commands.go             Simple commands (start, stop, status, backup, parkour, vote) + mode resolution
    console.go              Console command (bridges to console package)
    install.go              Install command (flags, validation, orchestration)
    license.go              License commands (validate, activate, deactivate)
  console/                  Interactive TUI console (Bubbletea)
    console.go              Bubbletea model, Run() entry point
    commands.go             Command dispatcher (parses input, calls management logic)
    logtail.go              Polls logs/latest.log, sends lines as TUI messages
  config/                   ServerConfig struct, defaults, validation
  configs/                  Deploy embedded config files + start script
  container/                RCON client (rcon.go) and container manager for Podman/Docker/Apple `container` (container.go)
  license/                  LemonSqueezy license client + manager
  management/               ServerManager interface, screen/container backends, backup, process stats, parkour rotation
  nag/                      Shareware nag/grace-period logic
  parkour/                  Parkour map definitions and setup
  platform/                 OS detection, package install, Java, firewall, cron, services
  plugins/                  Plugin installation (Geyser, chat filter, Hangar, GitHub) + checksum verification
  server/                   Server JAR download (Paper, Fabric, Vanilla) + checksum verification
  serverctl/                Shared mode resolution (screen vs container) and manager construction
  verify/                   Checksum/size verification of downloaded artifacts
  tunnel/                   playit.gg tunnel setup
  ui/                       Colored terminal output
  vote/                     In-game map vote system
  bun/                      Bun scripting sidecar (install, deploy, embed)
embedded/bun/               Bun runtime framework (TypeScript) and templates
  runtime/                  Framework files (server, events, rcon, webhooks, security)
  scripts/                  Example user scripts
```

## Architecture

- **CLI framework**: Kong (struct tags + dependency injection, no globals)
- **Dependency injection**: `main.go` creates `runner` (CommandRunner) and `output` (UI), passes them to each command's `Run()` method via Kong bindings
- **Config**: `config.ServerConfig` is framework-agnostic — built from Kong flags in `InstallCmd.toConfig()`, validated via `cfg.Validate()`
- **Embedded assets**: `//go:embed all:embedded` in `embedded.go` at the module root (package `mcdadserver`) — configs, templates, blocked-words list, Bun sidecar. `embedded/` is the only copy; tests use the same `mcdadserver.Embedded` FS the binary ships. The FS is wrapped in `configs.NewDeployer` / `bun.NewDeployer` and injected via Kong, not stored in package state
- **Version**: Set via ldflags (`-X main.version=... -X main.commit=...`) by goreleaser
- **Server modes**: `--mode auto|screen|container` — `ServerManager` interface (`management/manager.go`) with `ScreenManager` and `container.Manager` backends. Auto-detection checks for running container first, falls back to screen.
- **Container runtimes**: `platform.AvailableContainerRuntimes` lists installed runtimes in preference order (Podman > Docker; on macOS Apple `container` first). `--runtime auto` picks whichever one has the container running. Apple `container` returns JSON from `inspect`/`stats` (no Go templates), has no compose, restart policy or HEALTHCHECK, and creates named volumes empty and root-owned. On macOS, `setup-container` writes a launchd agent and run script (`apple-container*.tmpl`), not a Quadlet unit.
- **Container**: Eclipse Temurin 25 JRE on Alpine Linux (builder stays on Debian Trixie slim). FIFO-based stdin (`entrypoint.sh`), RCON for remote commands (`container/rcon.go`), graceful 30s shutdown countdown.
- **Lean image**: Alpine base with minimal additional dependencies (bash for entrypoint compatibility). Setuid/setgid bit removal for security hardening.

## Key Conventions

- No package-level mutable state — all dependencies passed explicitly (embedded FS included: see the `Deployer` types)
- `platform.CommandRunner` interface for all shell-outs (testable via `MockRunner`)
- `ui.UI` for all user-facing output (color auto-detected); `ui.NewWriter(w, color)` to capture output into a buffer
- Helpers in install.go take explicit `cfg`, `runner`, `output` params
- Enum validation via Kong tags; range validation in `config.Validate()`
- `context.Background()` in each command's `Run()` method

## CI

GitHub Actions workflows:
- **ci.yml**: checks (lint + tidy + vet), test (ubuntu, including Bun sidecar typecheck, lint, and tests; macOS/Windows on push only), build (goreleaser snapshot), hadolint (Containerfile), shellcheck (entrypoint.sh)
- **container.yml**: build container image, Trivy security scan, push to ghcr.io, image provenance attestation, SBOM generation
- **dependency-check.yml**: weekly go.sum tidy check, outdated deps, Go toolchain version
- **release.yml**: goreleaser on tags, build provenance attestation (`workflow_dispatch` is a snapshot dry run that attests but publishes nothing)
- **nightly.yml**: nightly pre-release builds, with provenance attestation
