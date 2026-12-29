# MC Dad Server

[![CI](https://github.com/KevinTCoughlin/mc-dad-server/actions/workflows/ci.yml/badge.svg)](https://github.com/KevinTCoughlin/mc-dad-server/actions/workflows/ci.yml)
[![Release](https://github.com/KevinTCoughlin/mc-dad-server/actions/workflows/release.yml/badge.svg)](https://github.com/KevinTCoughlin/mc-dad-server/actions/workflows/release.yml)
[![Nightly](https://github.com/KevinTCoughlin/mc-dad-server/actions/workflows/nightly.yml/badge.svg)](https://github.com/KevinTCoughlin/mc-dad-server/actions/workflows/nightly.yml)
[![Container](https://github.com/KevinTCoughlin/mc-dad-server/actions/workflows/container.yml/badge.svg)](https://github.com/KevinTCoughlin/mc-dad-server/actions/workflows/container.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/KevinTCoughlin/mc-dad-server)](https://goreportcard.com/report/github.com/KevinTCoughlin/mc-dad-server)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](https://opensource.org/licenses/MIT)

**Minecraft server in about two minutes — for busy dads who just want their kids to play.**

One binary, zero fuss. Run `mc-dad-server install` for a bare-metal server, or use the included Containerfile for Docker/Podman — with Bedrock cross-play, Parkour courses, and tuned configs out of the box.

🌐 **[View Landing Page](https://kevintcoughlin.com/mc-dad-server/)**

## Requirements

This release runs **Paper 26.3** on **Java 25** (Eclipse Temurin). The installer reads `java --version`. When Java is missing or older than 25, it says so and installs Temurin 25.

Paper 26.4 is an opt-in alpha (`--mc-version 26.4`). It upgrades the world irreversibly, needs 26.4 clients, and has no Bedrock cross-play yet. Read [Trying Paper 26.4 (alpha)](docs/paper-compatibility.md#trying-paper-264-alpha) first.

Java 21 and Minecraft 1.21 stay on the previous release, [v0.2.0](https://github.com/KevinTCoughlin/mc-dad-server/releases/tag/v0.2.0). That release installs Temurin 21. It does not run Paper 26.3.

The container image is `eclipse-temurin:25-jre-alpine`. There is no Java 21 server image.

## Quick Start

You need `curl` and an account that can use `sudo`. The installer runs
`sudo` to install Java 25, `jq` and `screen`, the systemd service, firewall
rules and playit.gg, so it may ask for your password.

```bash
# 1. Download the binary for your platform
curl -fsSL https://github.com/KevinTCoughlin/mc-dad-server/releases/latest/download/mc-dad-server-$(uname -s | tr A-Z a-z)-$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/') -o mc-dad-server
chmod +x mc-dad-server

# 2. Install Java, Paper, plugins and configs (about 1 minute)
./mc-dad-server install

# 3. Start the server (first boot takes 40-60 seconds)
./mc-dad-server start
```

`install` does not start the server; `start` does. The server is ready when
the console (`screen -r minecraft`, detach with Ctrl+A then D) shows
`Done (...)! For help, type "help"`. Then connect to `localhost:25565`.

Optional: before step 2, check that the binary was built by this
repository's release workflow. This needs the [GitHub CLI](https://cli.github.com/)
and works for releases after v0.5.6:

```bash
gh attestation verify mc-dad-server --repo KevinTCoughlin/mc-dad-server
```

See [SECURITY.md](SECURITY.md#verifying-a-download) for the container image
and offline checks.

The examples below call `mc-dad-server` without `./`. To do the same, move
it onto your PATH: `sudo install -m 755 mc-dad-server /usr/local/bin/`.

![Quick start on a fresh Ubuntu 24.04 machine, recorded in real time](docs/quickstart.gif)

The recording is real time, not sped up: a fresh Ubuntu 24.04 machine with
no Java, on a fast connection. From the first command to the server
accepting connections took 118 seconds; an earlier run took 98. Most of it is
the Java download and Paper's first world generation, so a slower connection
or machine takes longer.

Or via `go install` (then run steps 2 and 3 without `./`):

```bash
go install github.com/KevinTCoughlin/mc-dad-server/cmd/mc-dad-server@latest
mc-dad-server install
mc-dad-server start
```

## Batteries Included

Every Paper server install comes loaded with:

| Plugin | What It Does |
|--------|-------------|
| **Geyser + Floodgate** | Kids on iPad, Switch, and phones connect to your Java server. No second account needed. |
| **Parkour** | Build obstacle courses. Checkpoints, leaderboards, death counters. Kids go nuts for this. |
| **WorldEdit** | Fast course building. `//set`, `//stack`, `//copy` — build a parkour map in minutes. |
| **Multiverse-Core** | Separate worlds for parkour, creative, survival. Keep things organized. |
| **ChatSentry** | Configurable chat filter with blocked words list. Kid-safe by default. |

Plus battle-tested PaperMC configs (bukkit.yml, spigot.yml, paper-global.yml) tuned from a real production server.

## What It Does

- Installs Adoptium Temurin Java 25+ (required by Paper 26.3)
- Downloads Paper 26.3, build 278 or newer (optimized, fast, plugin-ready)
- Deploys tuned server configs from a battle-tested PaperMC server
- Downloads and installs plugins (Geyser, Parkour, WorldEdit, Multiverse, ChatSentry)
- Sets up start script with GC selection (G1GC or ZGC)
- Sets up auto-start on boot (systemd or launchd)
- Daily automatic backups with rotation
- Opens firewall ports for Java (25565) and Bedrock (19132)
- Optional playit.gg tunnel — **no port forwarding needed**
- Optional [TypeScript/JS scripting sidecar](docs/scripting.md) for custom automation (`--experimental-bun`)

## Works On

| Platform | Status |
|----------|--------|
| Ubuntu/Debian | Fully supported |
| Fedora/RHEL | Fully supported |
| Arch Linux | Fully supported |
| macOS | Fully supported |
| Windows (x64/ARM64) | Fully supported |
| WSL2 (Windows) | Fully supported |
| Docker / Podman | Fully supported (`--mode container`) |
| Apple `container` (macOS, Apple silicon) | Fully supported (`--mode container`, launchd-managed) |
| Raspberry Pi | Works (use `--memory 1G`) |

## Options

```bash
mc-dad-server install \
  --type paper \
  --memory 4G \
  --port 25565 \
  --difficulty normal \
  --gamemode survival \
  --players 20 \
  --gc g1gc \
  --motd "Our Family Server"
```

| Flag | Default | Description |
|------|---------|-------------|
| `--edition` | `java` | `java` or `bedrock` |
| `--type` | `paper` | `paper`, `fabric`, or `vanilla` |
| `--dir` | `~/minecraft-server` | Install location |
| `--port` | `25565` | Server port |
| `--memory` | `auto` | JVM heap for `install`. `auto` sizes it from system RAM (25% headroom, clamped to 512M–12G). `setup-container` and `generate-compose` use the same default for the container memory limit, and the JVM heap inside the container is 75% of that limit. Override with `4G` or `2048M`. |
| `--difficulty` | `normal` | `peaceful`, `easy`, `normal`, `hard` |
| `--gamemode` | `survival` | `survival`, `creative`, `adventure` |
| `--players` | `20` | Max player count |
| `--gc` | `g1gc` | `g1gc` (G1 tuned for Java 25) or `zgc` (low latency) |
| `--accept-eula` | `true` | Accept the [Minecraft EULA](https://aka.ms/MinecraftEULA). `--no-accept-eula` refuses unless `eula.txt` already says `eula=true`. |
| `--motd` | `Dads Minecraft Server` | Message of the day |
| `--playit` | `true` | Set up playit.gg tunnel (`--no-playit` to skip) |
| `--chat-filter` | `true` | Install chat filter plugin (`--no-chat-filter` to skip) |
| `--mc-version` | `26.3` | Minecraft version. `latest` stays on the newest stable release at or below 26.3. `26.4` is an [alpha opt-in](docs/paper-compatibility.md#trying-paper-264-alpha). Newer releases and snapshots are refused. |
| `--experimental-bun` | `false` | Enable [TypeScript/JS scripting sidecar](docs/scripting.md) |

### Global Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--dir` | `~/minecraft-server` | Server directory |
| `--session` | `minecraft` | Screen session / container name |
| `--mode` | `auto` | `auto`, `screen`, or `container` — how to manage the server process |

## Daily Commands

```bash
# Start the server (runs in background)
mc-dad-server start

# Check if it's running
mc-dad-server status

# View the server console (screen mode)
screen -r minecraft
# (Press Ctrl+A then D to detach)

# Stop the server (graceful 30s countdown)
mc-dad-server stop

# Manual backup
mc-dad-server backup
```

`backup` writes `world_<timestamp>.tar.gz` to `<dir>/backups` and keeps the newest five. In screen mode it archives the world named by `level-name` (with any legacy `_nether` and `_the_end` directories) and every other directory holding a `level.dat`, such as a Multiverse world. In container mode it archives the whole worlds volume (`/minecraft/worlds`). A running container makes the archive itself. For a stopped Podman or Docker container, a throwaway container of the same image reads the volume. Apple's `container` has to be running. If there is nothing to back up, the command fails.

To restore a container backup, stop the server and unpack the archive into the volume:

```bash
mc-dad-server stop
podman run --rm -i --network none --volumes-from minecraft --entrypoint tar \
  localhost/mc-dad-server:latest -xzf - -C /minecraft/worlds \
  < ~/minecraft-server/backups/world_20261207_040000.tar.gz
mc-dad-server start
```

This overwrites the files in the archive but keeps files created since the backup. To return a world exactly to the backup, delete its directory in the volume first.

## Container Deployment

Run the server in Docker or Podman instead of a bare-metal screen session. The Containerfile uses Eclipse Temurin 25 JRE on Alpine Linux (`25-jre-alpine`, Java 25.0.5.1+2) and includes Geyser 2.12.2 build 1352, Floodgate 2.2.5, Parkour 7.2.8, Multiverse-Core 5.8.2, and WorldEdit 7.4.6. Container builds pin those plugin releases and Paper 26.3 (build 278 or newer). `MC_VERSION=latest` does not follow a newer Paper line. Override `MC_VERSION` at build time only after checking [plugin compatibility](docs/paper-compatibility.md).

```bash
# Build and start with Podman Compose
podman compose up -d

# Or with Docker Compose
docker compose up -d

# CLI auto-detects container mode
mc-dad-server status              # auto-detects running container
mc-dad-server --mode container status   # force container mode

# Manage the container
mc-dad-server stop                # graceful shutdown with player countdown
podman logs -f minecraft          # follow server logs
```

### Environment Variables

| Variable | Default | Description |
|----------|---------|-------------|
| `MEMORY` | `2G` | JVM heap. A size such as `4G` is a fixed `-Xmx`. A percentage such as `75%` is `-XX:MaxRAMPercentage`, tracking the container memory limit. `setup-container` writes `75%` when `--memory` is `auto`. |
| `GC_TYPE` | `g1gc` | `g1gc` (Aikar's flags) or `zgc` |
| `PORT` | `25565` | Minecraft server port |
| `RCON_PORT` | `25575` | RCON port (localhost only) |
| `RCON_PASSWORD` | required | RCON password (generate one with `openssl rand -base64 24`) |
| `MC_VERSION` | `26.3` | Minecraft version to download. `26.4` is an [alpha opt-in](docs/paper-compatibility.md#trying-paper-264-alpha). Newer releases and snapshots are refused. |

### Systemd Integration (Quadlet)

For always-on servers, install the Quadlet unit for rootless Podman with systemd:

```bash
mkdir -p ~/.config/containers/systemd
cp quadlet/minecraft.container ~/.config/containers/systemd/
systemctl --user daemon-reload
systemctl --user start minecraft
```

See `compose.yml` for volume mounts, port mappings, and security hardening (cap_drop, no-new-privileges, memory limits). `mc-dad-server setup-container` and `mc-dad-server generate-compose` default `--memory` to `auto`: the container limit is sized from host RAM with the same headroom and clamps as `install`, and `MEMORY` is `75%` so the JVM heap tracks that limit. `--memory 4G` keeps a fixed heap and sets the container limit to `5G`. The checked-in `compose.yml` still defaults to a `2G` heap and a `3g` limit.

For a local candidate check on Linux, run `just podman-candidate` as a
rootless Podman user from a clean checkout. It builds without AppCDS training
and checks the packaged Paper JAR, entrypoint and Java runtime without starting
Minecraft. Dependency downloads use a private build network; the smoke has no
network, published ports, or mounts. It uses an untagged image in a separate
local store at `${XDG_CACHE_HOME:-$HOME/.cache}/mc-dad-server-podman-candidate`.
The store retains build layers for later runs. No Quadlet or Compose units are
used. This does not check server startup or gameplay.

Use an absolute, user-owned cache directory without symlinks. Runs sharing
a store wait for each other with `flock`. To test the wrapper without
Podman or downloads, run `bash tests/podman_candidate_test.sh`.
`bash tests/appcds_test.sh` checks the training gate with stub commands.
Only `true` and `false` are valid for `SKIP_APPCDS`. Normal builds default
to `false` and train AppCDS.

To check heap sizing with a local image, run `bash tests/container_memory_test.sh IMAGE` with Podman, or set `CONTAINER_RUNTIME=docker`. On hosts with at least 16 GiB of RAM, add `--full` to include the 6 GiB and 12 GiB limits. The test reads the JVM's initial and maximum heap sizes without starting Minecraft. On machines under 2 GiB, the container limit floors at `768M` so the 75% JVM heap stays at `576 MiB` (above the `512 MiB` Paper 26.3 minimum; a `512M` container's `384 MiB` heap OOMs with bundled plugins).

### macOS: Apple `container`

On Apple silicon Macs, [Apple's `container` CLI](https://github.com/apple/container) is a first-class runtime. Each container runs in its own lightweight VM, so you don't need Podman Machine or Docker Desktop. The image builds natively for `linux/arm64`.

```bash
brew install container && container system start

# Always-on server supervised by launchd (the macOS counterpart to Quadlet)
container build -t mc-dad-server:latest .
mc-dad-server setup-container          # writes ~/.config/mc-dad-server/run-container.sh
                                       # and ~/Library/LaunchAgents/com.mc-dad-server.minecraft-container.plist
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.mc-dad-server.minecraft-container.plist

mc-dad-server status                   # auto-detects the running container
mc-dad-server stop                     # graceful countdown; launchd won't restart a clean stop
mc-dad-server start                    # restarts it through launchd
```

The `just container-*` recipes use `container` by default on macOS; set `CONTAINER_ENGINE=podman` (or `docker`) to override. `just container-up` runs the `compose.yml` setup with `container run`, because `container` has no compose.

How the Apple runtime differs:

- **Supervision**: there are no restart policies, so the launchd agent restarts the server after a crash (non-zero exit) but not after `mc-dad-server stop`.
- **Health**: `HEALTHCHECK` is ignored, so `status` reports running/stopped instead of healthy/unhealthy.
- **Volumes**: new named volumes start empty and root-owned. The run script seeds each one from the image the first time it's created, which matches Podman and Docker, so bundled plugins are present.
- **Config**: settings reach the server as env vars (`MOTD`, `DIFFICULTY`, …) rather than bind-mounted config files, because Paper rewrites those files at startup.
- **Runtime choice**: if Podman is also installed, auto mode manages whichever runtime is running the `minecraft` container. Force one with `--runtime container|podman|docker`.

For release and smoke-test readiness, see the [operational quality checklist](docs/operational-quality.md).

## Bedrock Cross-Play (iPad, Switch, Phone)

Your kids on Bedrock Edition connect to the same server as Java players. No extra accounts, no extra servers.

- **Java players:** connect to `your-ip:25565` as usual
- **Bedrock players:** connect to `your-ip` on port `19132`

Geyser handles the translation. Floodgate means they don't need a Java Minecraft account. Kids on Switch, iPad, phone, Windows 10 — they all just connect.

## Parkour

After your first server boot, set up the parkour world:

```bash
mc-dad-server setup-parkour
```

Then in-game:

```
/mv tp parkour          # teleport to parkour world
/pa setlobby            # set lobby at your position
/pa create MyCourse     # start building a course
/pa checkpoint          # add checkpoint where you stand
/pa finish              # set the finish line
/pa ready MyCourse      # open it up for players
```

### Pre-built Maps

Install 5 curated parkour maps from [Hielke Maps](https://hielkemaps.com) — no building required. Maps: Parkour Spiral, Spiral 3, Volcano, Pyramid, Paradise.

### Auto Map Rotation

Keep things fresh — rotate the featured parkour map:

```bash
# Manual rotation
mc-dad-server rotate-parkour

# Automate with cron (every 4 hours)
0 */4 * * * mc-dad-server rotate-parkour >> ~/minecraft-server/logs/rotation.log 2>&1
```

When a map rotates, all players get a broadcast and are teleported to the new featured map. See [docs/parkour.md](docs/parkour.md) for full details.

## Support

MC Dad Server is **free and fully functional** — no features are locked behind a paywall.

If you find it useful, you can support development:

[![Sponsor on GitHub](https://img.shields.io/badge/Sponsor-GitHub-ea4aaa?logo=github)](https://github.com/sponsors/KevinTCoughlin)
[![Support on Ko-fi](https://img.shields.io/badge/Support-Ko--fi-FF5E5B?logo=ko-fi)](https://ko-fi.com/kevintcoughlin)

You can also purchase a license — licensed users get clean output without nag messages and a "Licensed to [name]" badge.

```bash
mc-dad-server activate-license --key YOUR-LICENSE-KEY
```

See [docs/license.md](docs/license.md) for license management documentation.


## Multiplayer Without Port Forwarding

The installer optionally sets up [playit.gg](https://playit.gg), which creates a tunnel so your kids' friends can connect without you touching your router.

1. Run `playit` after install
2. Claim your agent at the link shown
3. Create a Minecraft Java tunnel -> `localhost:25565`
4. Share the address with friends' parents

No port forwarding. No exposing your home IP. Easy.

## Building from Source

**Quickest path:** Open in [GitHub Codespaces](https://github.com/codespaces) — the dev container includes Eclipse Temurin 25, Kotlin, and all dev tools pre-configured. The repo requires Go 1.28rc1 (`toolchain go1.28rc1`).

**Local prerequisites:** Go `1.28rc1`, [just](https://github.com/casey/just#installation), and optionally Eclipse Temurin 25 and Kotlin for plugin work. This repo has no Gradle or Maven module; the devcontainer Java feature is Temurin 25, which is the toolchain any plugin code would compile with. Run `just tools` to install the Go dev tools (golangci-lint, gofumpt, goreleaser).

```bash
git clone https://github.com/KevinTCoughlin/mc-dad-server.git
cd mc-dad-server
just tools       # install dev tools
just build       # build binary
just test        # run tests
just check       # fmt + vet + lint + test
just build-all   # cross-compile all targets (go build matrix)

# Container
just container-build   # build container image
just container-up      # start with Podman Compose
```

Paper 26 stores all dimensions under the persistent `world` directory. Do not
mount `world_nether` or `world_the_end` separately. Before updating an older
deployment, stop the server and back up every world volume
(`podman volume export`). Do not run `compose down -v`.

Two steps are needed when an existing volume moves to this image:

1. **Ownership.** The image now runs as UID/GID 1000 (earlier images used
   100:101). Re-own the volumes once, for example
   `podman unshare chown -R 1000:1000 <volume path>` for the worlds, plugins,
   logs and backups volumes. Otherwise Paper fails with
   `AccessDeniedException: ./world/session.lock`.
2. **World location.** The worlds volume is now mounted at `/minecraft/worlds`
   and passed to Paper as `--world-container`, so the world lives at
   `worlds/<level-name>` inside the volume. Paper renames the whole world
   directory during format upgrades; when the volume itself was the world
   (mounted at `/minecraft/world`) that rename failed with
   `AtomicMoveNotSupportedException ... Cross-device link`. On the first start
   with the new mount, the entrypoint moves a world found at the volume root
   into `worlds/<level-name>`, inside the same volume. Update any compose
   file or quadlet you maintain yourself to the new mount path.

The image only seeds the plugins volume when it is empty. After an upgrade,
copy the new jars from `/minecraft/plugins` in the image over the ones in the
volume; configs can stay.

The entrypoint exits if Java fails, and the container health check tests the
Java listener rather than matching its own process arguments. AppCDS training
settings are replaced with the configuration template before the image is used.

See [CONTRIBUTING.md](CONTRIBUTING.md) for the full development guide.

## FAQ

**Q: How much RAM do I need?**
2GB is fine for 2-5 players. 4GB for 5-10. 8GB if the kids go crazy with mods. `install`, `setup-container`, and `generate-compose` default `--memory` to `auto`, which sizes the heap (or, in a container, the memory limit) from the machine's RAM and leaves room for the OS. Inside a container the JVM heap is 75% of that limit. Pass `--memory 4G` to override.

**Q: G1GC or ZGC?**
G1GC (default) uses Aikar's flags, which Java 25 still accepts, plus `-XX:+ExitOnOutOfMemoryError`. ZGC is lower latency on this Java 25 runtime when the machine has 8GB or more. Try `--gc zgc` if you want to experiment.

**Q: Can my kids on iPad/Switch join?**
Yes! Geyser + Floodgate is installed by default. Bedrock players connect on port 19132. No Java account needed.

**Q: Can my kids' friends connect from their house?**
Yes! Use playit.gg (included) or forward port 25565 on your router. For Bedrock friends, also forward 19132/udp.

**Q: What's Paper MC?**
It's Minecraft but faster. Same game, better performance, supports plugins.

**Q: Can I add mods?**
Use `--type fabric` for mods (plugins won't install). Paper supports plugins (different ecosystem). The Fabric installer jar is checked against the strongest checksum Maven publishes beside it (SHA-512, then SHA-256, then SHA-1). The meta API does not include a hash. If none of those sidecar files is published, the installer warns and continues.

**Q: Is this safe?**
Whitelist is on by default — only players you approve can join. Online mode verifies real Minecraft accounts.

**Q: Can I run this in Docker/Podman?**
Yes! Use `podman compose up -d` (or `docker compose up -d`). The CLI auto-detects container mode, or force it with `--mode container`. See [Container Deployment](#container-deployment).

**Q: What if my server crashes?**
Systemd will auto-restart it. Backups run daily at 4 AM. In container mode, Podman/Docker restarts the container automatically.

**Q: What Java does it install?**
Eclipse Temurin 25. Paper 26.3 requires it, on bare metal and in the `eclipse-temurin:25-jre-alpine` image. If `java --version` is missing or older than 25, the installer explains that and installs Temurin 25. To stay on Java 21 and Minecraft 1.21, use [v0.2.0](https://github.com/KevinTCoughlin/mc-dad-server/releases/tag/v0.2.0).

## Uninstall

```bash
# Stop the server
mc-dad-server stop

# Remove systemd service (Linux)
sudo systemctl disable minecraft
sudo rm /etc/systemd/system/minecraft.service
sudo systemctl daemon-reload

# Remove files
rm -rf ~/minecraft-server

# Remove cron backup
crontab -e  # delete the mc-dad-server line
```

## Related Projects

- **[DeathBan Pro](https://github.com/KevinTCoughlin/deathban-pro)** ([landing page](https://kevintcoughlin.com/deathban-pro/)) — Configurable hardcore-style temporary death bans, shared team life pools, PlaceholderAPI support, and Discord webhooks for Paper 26.3 servers.
- **[minecraft-server](https://github.com/KevinTCoughlin/minecraft-server)** — Config-driven PaperMC 26.3 server setup with custom Kotlin plugins (Blackjack, PaintballAutoJoin, ArenaAnnouncer, Fart), Podman Quadlet units, and Debian VPS hardening.

## License

MIT — do whatever you want with it.

## Contributing

PRs welcome! This is for dads, by dads. Keep it simple.
