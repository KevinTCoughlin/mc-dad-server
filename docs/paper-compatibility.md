# Paper compatibility

New installs use Paper **26.3** on **Java 25** (Eclipse Temurin), and they refuse a 26.3 build older than **278**. `latest` means the newest stable Paper release that is not newer than 26.3. Snapshots, previews, release candidates, and releases newer than 26.4 are refused by the CLI and by the Containerfile. Paper 26.4 is ALPHA and is installed only when it is named explicitly; see [Trying Paper 26.4 (alpha)](#trying-paper-264-alpha).

The installer reads `java --version`. Java missing or older than 25 produces a message that names Temurin 25, links to the Adoptium 25 builds, and points Java 21 / Minecraft 1.21 users at the previous release, [v0.2.0](https://github.com/KevinTCoughlin/mc-dad-server/releases/tag/v0.2.0). That release installs Temurin 21. The server image is `eclipse-temurin:25-jre-alpine`. There is no Java 21 image.

There is no Gradle, Maven, or Kotlin source in this repo, so there is no build file whose toolchain can be set. The devcontainer Java feature installs Temurin 25 (`jdkDistro: tem`) for any plugin work. CI installs Temurin 25 and runs `go test -race ./...` with `REQUIRE_JAVA25=1`, which checks the real `java --version`.

Checked against the PaperMC Fill v3 builds API (`https://fill.papermc.io/v3/projects/paper/versions/26.3/builds`). On 24 December 2026 `builds/latest` resolved to stable build **278** (`paper-26.3-278.jar`, SHA-256 `4f241ca112ac83c862ef6ccb06fa9b6f89a2e65a3ca20d0d3e0ab90815683a80`, published 23 December 2026). That build is the install floor, so new images and installs cannot regress below it. It includes the three fixes below. Builds 259–278 are later bugfixes and API additions on the same line. They do not change the fire-damage, splash-potion, or respawn behavior described below. The installer keeps taking the newest build on the 26.3 line.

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

Container image pins, and what each one is. The CLI still resolves Geyser, Floodgate, Parkour, Multiverse-Core, and WorldEdit from each project's latest release. Geyser's latest release matched the pin below when last checked on 24 December 2026. Floodgate's latest is 2.2.5 build 143 (rechecked 19 December 2026), the 26.4 update, so the pin stays at build 141. Parkour, Multiverse-Core, and WorldEdit were last checked on 3 December 2026. When Geyser's latest build starts emulating Java 26.4, pin the CLI resolver too; a 26.4 Geyser client will not join a 26.3 server without ViaVersion, and ViaVersion is not installed.

| Plugin | Container pin | Role | 26.3 | 26.4 |
|--------|---------------|------|------|------|
| Geyser-Spigot | 2.12.2 build 1352 | Bedrock-to-Java proxy. This is the component that speaks Minecraft Java login encryption and compression. Spigot SHA-256 `8f680aa87cd4fb4e8f8369584e32709610b0351cda5d094d71ec9f05a0c77829`, verified from the Geyser 2.12.2 build 1352 API on 24 December 2026. The downloaded Spigot jar matches that checksum. | GeyserMC documents Java 26.3 and Bedrock through 26.71. 2.11.3 fails to enable on Paper 26.3 (`CraftItemStack` reflection). | Do not move the server until a Geyser build documents snapshot 5's acknowledgement packets (`login_finished` / `login_acknowledged` and `apply_options` / `options_applied`). |
| Floodgate | 2.2.5 build 141 | Auth companion for Geyser. Not a Java packet rewriter. | Build 141 is the 26.3 release Geyser 26.3 setups use. Latest is build 143 (17 December 2026), the 26.4 update, so the pin stays on 141. | Update it in the same change as Geyser. |
| WorldEdit | 7.4.6 | Bukkit/Paper world editor. Not a proxy. | 7.4.6 supports Paper 1.21.4–26.3. 7.4.5 stops at 26.2 and fails plugin startup on 26.3. | 7.4.6 does not claim 26.4. |
| Multiverse-Core | 5.8.2 | World management. Not a packet library. | 5.8.2 declares Paper through 26.3. 5.8.1 stops at 26.2. | No 26.4 release. |
| Parkour | 7.2.8 `RELEASE.136` | Course plugin, Spigot API, `api-version: "1.13"`. No Paper API pin. | Newest GitHub release. Damage behavior is covered above. | Not a protocol plugin. |
| ChatSentry | config only | Chat filter config. | No JAR is installed by this repo. | No protocol code. |

Not installed: ProtocolLib, PacketEvents, ViaVersion, ViaBackwards, Velocity, BungeeCord.

RCON in this repo is the Source RCON protocol (`internal/container/rcon.go` and the Bun sidecar). It is not the Minecraft login protocol, so the 26.4 acknowledgement packets do not apply to it.

## Trying Paper 26.4 (alpha)

Paper 26.4 is opt-in. The default version and `latest` stay on 26.3, and nothing selects 26.4 unless it is named:

- CLI: `mc-dad-server install --mc-version 26.4`. `generate-compose` and `setup-container` take the same flag.
- Image: `podman build --build-arg MC_VERSION=26.4 -t mc-dad-server:26.4 .`, or `MC_VERSION=26.4 podman compose build`.

Both refuse a 26.4 build older than **62** (`paper-26.4-62.jar`, published 2026-12-11T16:29:44Z, commit `ea3937e`, SHA-256 `3d8c1dca473016be9adbb909be6554d2d5261bd0e00464e8270dddf84dc6fcd1`), and both print a warning before they download anything. Read it first:

- **Paper marks every 26.4 build ALPHA.** None is STABLE. On 12 December 2026 the newest was build 64, and `builds/latest` is what an opt-in install takes.
- **The first 26.4 boot upgrades the world, and the upgrade cannot be undone.** Back up the worlds first (`mc-dad-server backup`). Paper 26.3 does not refuse a 26.4 world: it logs `Loading a newer configuration than is supported` and opens it anyway. To go back, restore the backup instead of swapping the jar.
- **Every Java player needs a 26.4 client.** ViaVersion and ViaBackwards are not installed.
- **No Bedrock cross-play.** Geyser and Floodgate fail to enable on 26.4 (below). `install --mc-version 26.4` skips both, and a `MC_VERSION=26.4` image leaves both JARs out. JARs that are already in `plugins/`, or in an existing `minecraft-plugins` volume, are not removed. Remove them by hand.

`generate-compose --mc-version 26.4` also writes `PAPER_CHANNEL: "experimental"`, which the itzg/minecraft-server image needs before it downloads an alpha build. That compose file has not been boot-tested.

### Boot test

On 11 December 2026 an image was built from this Containerfile with Paper 26.4 build 62 and all five plugin JARs, and started with a fresh scratch worlds directory. It was a throwaway container: random loopback port, RCON not published, removed afterwards. Paper reached `Done` in about 7 seconds, and SIGTERM shut it down cleanly. The JAR matched the SHA-256 above, and its `version.json` reports Minecraft 26.4, world version 5136, protocol 778, Java 25.

| Plugin | Result on Paper 26.4 build 62 |
|--------|-------------------------------|
| Geyser-Spigot 2.12.2 build 1333 | **Fails to enable.** `ClassNotFoundException: net.minecraft.commands.synchronization.ArgumentTypeInfos` from the shaded cloud Brigadier mapper. Geyser disables itself, and UDP 19132 does not listen. |
| Floodgate 2.2.5 build 141 | **Fails to enable.** `NullPointerException: startClientVerification cannot be null` in `ClassNames.<clinit>` (the Spigot injector). |
| WorldEdit 7.4.6 | Enables, and warns "This version of WorldEdit has not been tested with the current Minecraft version." |
| Multiverse-Core 5.8.2 | Enables, and warns `Unable to locate file from server directory: bukkit.yml` / "Any default world generators will not be loaded!" (26.4 removes `bukkit.yml`, below). |
| Parkour 7.2.8 | Enables. |

The server also logs `Missing data pack bundle`: `initial-enabled-packs=vanilla,bundle` in `server.properties` names a pack 26.4 no longer has. It only matters when a world is created.

On 12 December 2026 an image built with `--build-arg MC_VERSION=26.4` printed the warning, took Paper 26.4 build 64, and shipped without the Geyser and Floodgate JARs. In the same kind of throwaway container it reached `Done` in about 8 seconds with WorldEdit, Multiverse-Core, and Parkour enabled and no plugin errors, accepted a TCP connection on the Java port, and shut down cleanly. No client joined it.

### Config files the first 26.4 boot rewrites

- `bukkit.yml` and `spigot.yml` are **removed** and merged into `config/paper-global.yml` (`_version` 31 → 32) and `config/paper-world-defaults.yml` (31 → 33). The originals move to `config/legacy-backup/*.old`, and `bukkit.yml-README.txt` / `spigot.yml-README.txt` are left in their place. `bukkit.yml` `aliases` is dropped. `spigot.yml` `settings.bungeecord` becomes `proxies.bungee-cord.enabled`.
- Each world's `paper-world.yml` goes from `_version` 31 to 33.
- `server.properties` gains `allowed-connection-ids`, `enable-legacy-status`, `key-rotation-period-seconds`, and `status-contact-details`.

The image's AppCDS training run boots Paper at build time, so a 26.4 image already ships the merged `config/` and no `bukkit.yml` or `spigot.yml`. A bare-metal install deploys the embedded `bukkit.yml` and `spigot.yml`, and the server's first start merges them. If they are deployed again later, 26.4 converts them again. Values set in those files then overwrite the same settings in `config/`.

### Upstream status (12 December 2026)

- Geyser: no 26.4 build. The latest is 2.12.2 build 1352 (checked 24 December 2026, published 2026-12-23T20:10:24.802Z). That build supports the new skin conversion endpoints of the new Global API (#7037) and does not add the 26.4 acknowledgement packets. Build 1351 ends bold and italic where Java does in text displays (#7045), build 1350 always sends the text color of text displays (#7031), keeps horizontal text displays turned by the entity's yaw (#7032), turns the translation of text displays with the entity (#7033), and hides or shows text displays with zero or flipped scales like Java (#7034), build 1349 only overrides custom elytra with the vanilla one for the session player (#7047), build 1348 fixes recipe re-sending (#6949), build 1347 aims item uses on blocks at the clicked point (#7046), build 1346 ignores the entity pitch when placing billboarded text displays (#7030), build 1345 fixes uiProfile and inputMode being swapped in BedrockData#of (#7041), build 1344 fixes smithing and stonecutter recipes occasionally missing and a duplicate netId for server-side recipes (#7008), build 1343 removes a leaky tag descriptor cache (#7019), build 1342 skips custom block mappings with a duplicate name instead of failing startup (#7016), build 1341 resets effects (#7015), and build 1340 indicates Bedrock Edition 26.71 support (#7013). Geyser's README still lists Java 26.3 and Bedrock 26.40–26.71. Work is on Geyser's `feature/26.4` branch (last commit 2026-12-24), open as [GeyserMC/Geyser#7018](https://github.com/GeyserMC/Geyser/pull/7018). Community PR [GeyserMC/Geyser#6982](https://github.com/GeyserMC/Geyser/pull/6982) closed on 17 December 2026 without merging.
- Floodgate: the latest is 2.2.5 build 143 (rechecked 19 December 2026). [GeyserMC/Floodgate#694](https://github.com/GeyserMC/Floodgate/pull/694) "Update to 26.4" merged on 16 December 2026 and is in that build. The container pin stays at 2.2.5 build 141, the 26.3 release, until Geyser publishes a 26.4 build.
- WorldEdit 7.4.6 and Multiverse-Core 5.8.2: both listed up to 26.3. WorldEdit comes from [Modrinth](https://modrinth.com/plugin/worldedit) since Hangar removed its project (seen 2 January 2027).
- ViaVersion 5.13.0 and ViaBackwards 5.13.0 (11 December 2026) add 26.4 client and server support. Neither is installed.

When Geyser and Floodgate publish 26.4 builds, stop skipping them (`plugins.Options.SkipBedrock` in the CLI, the `rm -f` in the Containerfile's 26.4 branch) and retest before 26.4 becomes the default.

## Manual checklist

Automated tests cover version selection, the build floor, and the container pins. The items below need a live server.

### Paper 26.3

1. Install with the default version and confirm the server log is Paper 26.3 build 278 or newer.
2. Confirm `--mc-version latest` still resolves to 26.3, and that `--mc-version 26.5` and `--mc-version 26.4-snapshot-5` fail before a JAR is written. `--mc-version 26.4` prints the alpha warning and installs build 62 or newer.
3. Join with a Java 26.3 client, disconnect, and join again. Chat and movement work.
4. On a parkour course, with `DisablePlayerDamage: true`, stand in fire. Damage is cancelled once. A course death, if the course is set to die in fire, is recorded once.
5. Off a course, in survival, stand in fire. Health drops on each fire tick and the player dies once, not twice.
6. In creative, stand in fire. Vanilla immunity still applies.
7. Die with no bed and no respawn anchor, with the respawn radius left at its world default. The respawn position can land on the far side of that square (the build 233 fix). Parkour checkpoints are a separate teleport and are not this search.
8. Throw a water bottle onto fire. Nothing in this repo cancels `PotionSplashEvent`, so the fire goes out. A cancelling plugin would have to be added before the inverse (fire stays lit) can be tested here.
9. Bedrock client through Geyser on UDP 19132: join, disconnect, join again.
10. WorldEdit `//set`, Multiverse `/mv tp`, and Parkour `/pa join` still load.

### Later 26.4 move

Do not make 26.4 the default until Geyser, Floodgate, WorldEdit, and Multiverse-Core each document a compatible build, and then run:

1. Java client, `online-mode=true`, default `network-compression-threshold`. Login must finish the acknowledgement (`login_acknowledged` or `options_applied`). A miss looks like a timeout or a malformed packet immediately after login success.
2. Reconnect that same Java client three times.
3. Bedrock client through the updated Geyser: fresh login and a reconnect. Geyser has to speak the new packets; this repo does not implement them.
4. Repeat with `network-compression-threshold=-1` and with it set to `256`.
5. RCON `list` still works. That protocol did not change.
