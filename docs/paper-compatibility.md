# Paper compatibility

New installs use Paper **26.4** on **Java 25** (Eclipse Temurin), and they refuse a 26.4 build older than **62**. `latest` means the newest Paper release that is not newer than 26.4. Snapshots, previews, release candidates, and releases newer than 26.4 are refused by the CLI and by the Containerfile. An explicit `--mc-version 26.3` still works and still refuses a 26.3 build older than **273**.

## Paper 26.4 build 62 (ALPHA)

Checked against `https://fill.papermc.io/v3/projects/paper/versions/26.4/builds` on 11 December 2026. `builds/latest` is build **62** (`paper-26.4-62.jar`, published 2026-12-11T16:29:44Z, commit `ea3937e`, SHA-256 `3d8c1dca473016be9adbb909be6554d2d5261bd0e00464e8270dddf84dc6fcd1`). The downloaded jar matches. Its `version.json` reports Minecraft 26.4, world version 5136, protocol 778, Java 25.

- **Paper marks every 26.4 build ALPHA.** None is STABLE yet. The installer and Containerfile take `builds/latest` for the line, so a new install gets the newest alpha build at or above 62.
- **The first 26.4 boot upgrades the world irreversibly.** Back up the worlds before upgrading an existing server. Paper 26.3 does not refuse a 26.4 world: it logs `Loading a newer configuration than is supported` and opens it anyway. Restore from the backup instead of going back to the 26.3 jar.
- **Every Java player needs a 26.4 client.** ViaVersion and ViaBackwards are not installed.
- **No Bedrock cross-play yet.** Geyser and Floodgate fail to enable on 26.4 (below).

### Container boot test

On 11 December 2026 the image from this Containerfile was built locally and started with a fresh scratch worlds directory. It was a throwaway container: random loopback port, RCON not published, removed afterwards. Paper 26.4 build 62 reached `Done` in about 7 seconds, and SIGTERM shut it down cleanly.

| Plugin | Result on Paper 26.4 build 62 |
|--------|-------------------------------|
| Geyser-Spigot 2.12.2 build 1333 | **Fails to enable.** `ClassNotFoundException: net.minecraft.commands.synchronization.ArgumentTypeInfos` from the shaded cloud Brigadier mapper. Geyser disables itself, and UDP 19132 does not listen. |
| Floodgate 2.2.5 build 141 | **Fails to enable.** `NullPointerException: startClientVerification cannot be null` in `ClassNames.<clinit>` (the Spigot injector). |
| WorldEdit 7.4.6 | Enables, and warns "This version of WorldEdit has not been tested with the current Minecraft version." |
| Multiverse-Core 5.8.2 | Enables, and warns `Unable to locate file from server directory: bukkit.yml` / "Any default world generators will not be loaded!" (26.4 removes `bukkit.yml`, below). |
| Parkour 7.2.8 | Enables. |

The server also logs `Missing data pack bundle`: `initial-enabled-packs=vanilla,bundle` in `server.properties` names a pack 26.4 no longer has. It only matters when a world is created.

### Config files the first 26.4 boot rewrites

- `bukkit.yml` and `spigot.yml` are **removed** and merged into `config/paper-global.yml` (`_version` 31 → 32) and `config/paper-world-defaults.yml` (31 → 33). The originals move to `config/legacy-backup/*.old`, and `bukkit.yml-README.txt` / `spigot.yml-README.txt` are left in their place. `bukkit.yml` `aliases` is dropped. `spigot.yml` `settings.bungeecord` becomes `proxies.bungee-cord.enabled`.
- Each world's `paper-world.yml` goes from `_version` 31 to 33.
- `server.properties` gains `allowed-connection-ids`, `enable-legacy-status`, `key-rotation-period-seconds`, and `status-contact-details`.

The image's AppCDS training run boots Paper at build time, so the image already ships the merged `config/` and no `bukkit.yml` or `spigot.yml`. A bare-metal install deploys the embedded `bukkit.yml` and `spigot.yml`, and the server's first start merges them. If they are deployed again later, 26.4 converts them again. Values set in those files then overwrite the same settings in `config/`.

## Java 25

The installer reads `java --version`. Java missing or older than 25 produces a message that names Temurin 25, links to the Adoptium 25 builds, and points Java 21 / Minecraft 1.21 users at the previous release, [v0.2.0](https://github.com/KevinTCoughlin/mc-dad-server/releases/tag/v0.2.0). That release installs Temurin 21. The server image is `eclipse-temurin:25-jre-alpine`. There is no Java 21 image.

There is no Gradle, Maven, or Kotlin source in this repo, so there is no build file whose toolchain can be set. The devcontainer Java feature installs Temurin 25 (`jdkDistro: tem`) for any plugin work. CI installs Temurin 25 and runs `go test -race ./...` with `REQUIRE_JAVA25=1`, which checks the real `java --version`.

## Paper 26.3 (previous line)

Checked against the PaperMC Fill v3 builds API (`https://fill.papermc.io/v3/projects/paper/versions/26.3/builds`). On 3 December 2026 `builds/latest` resolved to stable build **273** (`paper-26.3-273.jar`, SHA-256 `2279e4e07120679c8847eee24565b37494b8189b7fd9f33767a3757f2f041364`, published 1 December 2026). That build is the floor for `--mc-version 26.3`. It includes the three fixes below. Builds 259–273 are later bugfixes and API additions on the same line. They do not change the fire-damage, splash-potion, or respawn behavior described below.

| Build | Commit | What Paper changed |
|-------|--------|--------------------|
| 228 | `2e549d651` | Call `EntityDamageByBlockEvent` for fire damage ([#12235](https://github.com/PaperMC/Paper/pull/12235)) |
| 229 | `ff31a2c99` | A cancelled `PotionSplashEvent` no longer extinguishes fire ([#12194](https://github.com/PaperMC/Paper/pull/12194)) |
| 233 | `f728a121f` | Respawn-radius selection covers the whole square ([#14390](https://github.com/PaperMC/Paper/pull/14390), MC-302446) |

The downloads page groups several of those commits under build 235. The builds API lists one commit per build and matches the table above.

## Dragon breath

Build 228 does **not** deprecate a dragon-breath damage cause. Commit `2e549d651` only edits `BaseFireBlock` (fire damage now carries the fire block via `eventBlockDamager`) and `CraftEventFactory` (it stops forcing `DamageTypes.IN_FIRE` onto `DamageCause.FIRE`).

`EntityDamageEvent.DamageCause.DRAGON_BREATH` is already `@Deprecated(since = "1.21.5")` in the Paper 26.3 API, including builds before 228, with the note that vanilla uses `ENTITY_ATTACK` instead. `Effect.DRAGON_BREATH` is `@Deprecated(since = "26.2")`. Neither deprecation is in the 228–233 commits. This repository does not reference either constant.

## Plugin code in this repository

There is no Kotlin or Java plugin source here, and no `paper-api` dependency to bump. Parkour, WorldEdit, Multiverse-Core, Geyser, and Floodgate are downloaded JARs. ChatSentry is a deployed config; the installer does not download that JAR.

The pinned Parkour release (`Parkour-7.2.8-RELEASE.136`) was read from its tag. Its `PlayerListener` is the only damage and respawn code those JARs ship:

- `onEntityDamage` listens to `EntityDamageEvent`. `EntityDamageByBlockEvent` is a subclass, so one fire hit is delivered to that handler once. Parkour does not also listen for `EntityDamageByBlockEvent`, so the course-death call is not doubled.
- A fatal hit on a course sets damage to 0, cancels the event, and calls `playerDie` once. The player does not actually die from that hit, so `PlayerRespawnEvent` does not call `playerDie` again for the same fire tick.
- `onEntityDamageByEntity` does not see block fire.
- There is no `DamageCause.DRAGON_BREATH` use and no `PotionSplashEvent` listener. Nothing in this repo cancels splash potions, so build 229 does not require a config change.
- `onPlayerRespawn` calls `playerDie` when the player is on a course. It does not choose a bed, a respawn anchor, or a vanilla respawn-radius square. Checkpoints are Parkour's own teleport. Build 233 changes Paper's `PlayerSpawnFinder` for the vanilla no-bed, no-anchor search. Nothing here implements that search.
- Course immunity is the shipped Parkour config (`DisablePlayerDamage`, `DisableFallDamage`) for players on a course. There is no separate admin-immunity listener. Creative and spectator immunity stay vanilla, and this repo does not un-cancel those events.

No listener was added or edited. Forking Parkour to reimplement behavior it already has would not change the install.

## Bundled plugins

Container image pins, and what each one is. The CLI still resolves Geyser, Floodgate, Parkour, Multiverse-Core, and WorldEdit from each project's latest release. Those latest releases matched the pins below when last checked: Geyser on 11 December 2026, and Floodgate, Parkour, Multiverse-Core, and WorldEdit on 3 December 2026. When Geyser and Floodgate publish 26.4 builds, the CLI picks them up from latest; bump the container pins in the same change.

| Plugin | Container pin | Role | 26.3 | 26.4 |
|--------|---------------|------|------|------|
| Geyser-Spigot | 2.12.2 build 1333 | Bedrock-to-Java proxy. This is the component that speaks Minecraft Java login encryption and compression. Spigot SHA-256 `619df9192645e3a79f4f5444495f3feb8800224085c101e1f423e7ee7ce30dc7`, verified from the Geyser 2.12.2 build 1333 API on 11 December 2026. | GeyserMC documents Java 26.3. 2.11.3 fails to enable on Paper 26.3 (`CraftItemStack` reflection). | **Fails to enable on 26.4 build 62** (see above). No 26.4 build as of 11 December 2026. 26.4 work is on Geyser's `feature/26.4` branch and community PR [GeyserMC/Geyser#6982](https://github.com/GeyserMC/Geyser/pull/6982). |
| Floodgate | 2.2.5 build 141 | Auth companion for Geyser. Not a Java packet rewriter. | Same pin is the current Floodgate release and is the one Geyser 26.3 setups use. | **Fails to enable on 26.4 build 62.** [GeyserMC/Floodgate#694](https://github.com/GeyserMC/Floodgate/pull/694) "Update to 26.4" is open. Update it in the same change as Geyser. |
| WorldEdit | 7.4.6 | Bukkit/Paper world editor. Not a proxy. | 7.4.6 supports Paper 1.21.4–26.3. 7.4.5 stops at 26.2 and fails plugin startup on 26.3. | 7.4.6 does not claim 26.4 (Hangar lists up to 26.3). It enables on 26.4 build 62 with an untested-version warning. |
| Multiverse-Core | 5.8.2 | World management. Not a packet library. | 5.8.2 declares Paper through 26.3. 5.8.1 stops at 26.2. | No 26.4 release. 5.8.2 enables on 26.4 build 62, but cannot read world generators from the removed `bukkit.yml`. |
| Parkour | 7.2.8 `RELEASE.136` | Course plugin, Spigot API, `api-version: "1.13"`. No Paper API pin. | Newest GitHub release. Damage behavior is covered above. | Not a protocol plugin. Enables on 26.4 build 62. |
| ChatSentry | config only | Chat filter config. | No JAR is installed by this repo. | No protocol code. |

Not installed: ProtocolLib, PacketEvents, ViaVersion, ViaBackwards, Velocity, BungeeCord. ViaVersion 5.13.0 and ViaBackwards 5.13.0 (11 December 2026) add 26.4 client and server support respectively. Velocity's 26.4 work ([PaperMC/Velocity#1913](https://github.com/PaperMC/Velocity/pull/1913)) is merged but only in 4.3.2-SNAPSHOT.

RCON in this repo is the Source RCON protocol (`internal/container/rcon.go` and the Bun sidecar). It is not the Minecraft login protocol, so the 26.4 acknowledgement packets do not apply to it.

## Manual checklist

Automated tests cover version selection, the build floor, and the container pins. The items below need a live server.

### Paper 26.4

1. Install with the default version and confirm the server log is Paper 26.4 build 62 or newer.
2. Confirm `--mc-version latest` resolves to 26.4, that `--mc-version 26.3` installs build 273 or newer, and that `--mc-version 26.5` and `--mc-version 26.4-rc-2` fail before a JAR is written.
3. Join with a Java 26.4 client, disconnect, and join again. Chat and movement work.
4. On a parkour course, with `DisablePlayerDamage: true`, stand in fire. Damage is cancelled once. A course death, if the course is set to die in fire, is recorded once.
5. Off a course, in survival, stand in fire. Health drops on each fire tick and the player dies once, not twice.
6. In creative, stand in fire. Vanilla immunity still applies.
7. Die with no bed and no respawn anchor, with the respawn radius left at its world default. The respawn position can land on the far side of that square (the build 233 fix). Parkour checkpoints are a separate teleport and are not this search.
8. Throw a water bottle onto fire. Nothing in this repo cancels `PotionSplashEvent`, so the fire goes out. A cancelling plugin would have to be added before the inverse (fire stays lit) can be tested here.
9. Bedrock client through Geyser on UDP 19132: join, disconnect, join again.
10. WorldEdit `//set`, Multiverse `/mv tp`, and Parkour `/pa join` still load.

### 26.4 login and Bedrock

The Bedrock steps wait for Geyser and Floodgate 26.4 builds. Then run:

1. Java client, `online-mode=true`, default `network-compression-threshold`. Login must finish the acknowledgement (`login_acknowledged` or `options_applied`). A miss looks like a timeout or a malformed packet immediately after login success.
2. Reconnect that same Java client three times.
3. Bedrock client through the updated Geyser: fresh login and a reconnect. Geyser has to speak the new packets; this repo does not implement them.
4. Repeat with `network-compression-threshold=-1` and with it set to `256`.
5. RCON `list` still works. That protocol did not change.
