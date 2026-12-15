# Changelog

## Unreleased

- RCON replies over 4096 characters come back whole. Paper sends a long reply (a long `whitelist list`, `minecraft:help`) in several packets. The Bun sidecar returned only the first packet. The Go CLI did the same, and its next command then found the rest of that reply, reconnected and sent that command a second time (in the console, `cmd say hi` after a long reply said hi twice). Both clients now send a marker after the first packet and join every packet up to the marker's answer. The Go client also accepts Paper's packets of 4096 non-ASCII characters (up to 12 KiB), which it refused. Request ids wrap back to 1 after 2^31 - 1 instead of overflowing. Fuzz targets for the Go client's framing run their seeds with `go test`.
- Bun sidecar dashboard: it answers only to an IP address, `localhost`, its bind address and the names in the new `MC_ADMIN_ALLOWED_HOSTS`, so a web page that points its own domain at 127.0.0.1 (DNS rebinding) can no longer stop the server or read the log. It also refuses to be shown in another site's frame, where a page could have the operator click Stop.
- Geyser 2.12.2 build 1336. Floodgate stays at 2.2.5 build 141.
- Release binaries, the nightly build and the container image carry signed build provenance (GitHub artifact attestations). Check a download with `gh attestation verify <file> --repo KevinTCoughlin/mc-dad-server`; see [Verifying a download](SECURITY.md#verifying-a-download). Releases and the nightly build attach the bundle as `provenance.sigstore.json`.
- Geyser 2.12.2 build 1335. Floodgate stays at 2.2.5 build 141.

## v0.5.5

- Paper 26.3 installs require build 277 or newer (was 273).
- `install` and `setup-container` generate the RCON password with Go's `crypto/rand.Text`: 26 base32 characters (A–Z, 2–7). Existing servers keep their password.

## v0.5.4

- Paper 26.4 can be installed as an opt-in alpha with `--mc-version 26.4`. Every default stays on Paper 26.3. See [Trying Paper 26.4 (alpha)](docs/paper-compatibility.md#trying-paper-264-alpha).
- The binary embeds the same `embedded/` tree the tests read. The shipped copy had fallen behind: generated `compose.yml` files missed the MOTD quoting fix from v0.5.3, and `install --experimental-bun` failed.
- Bun scripting sidecar (experimental): it survives startup and stops with the server, `.env` can set the dashboard host, port and start command, and a taken port no longer stops the sidecar. The RCON client reports a wrong password, sends commands one at a time, reconnects when the connection drops, and backs off when each new connection is closed.

## v0.5.3

- Map votes are counted on Paper. Paper logs chat on its async chat thread, which the vote parser did not match, so no vote was counted. Unsigned chat and Floodgate's `.` Bedrock prefix are accepted too.
- MOTDs and sizes that would break the generated configs are rejected.
- Geyser 2.12.2 build 1333.

## v0.5.2

- Map votes read every chat line written during the vote, and the console no longer drops lines that arrive together.
- `backup` in container mode backs up the worlds volume. It used to find no worlds and exit 0 without writing a backup. A backup with nothing to back up now fails, and screen mode includes a custom `level-name` and Multiverse worlds.
- Go toolchain 1.27.5 (security fixes).

## v0.5.1

- Paper 26.3 build 273 and Geyser build 1317.
- Release builds pin GoReleaser v2, and workflow jobs get only the token permissions they need.

## v0.5.0

- `install --memory` defaults to `auto`. Headroom is 25% of RAM, clamped to 1–4 GiB, and the heap is clamped to 512 MiB–12 GiB. An explicit `--memory 4G` still wins.
- Paper builds with no SHA-256 in the PaperMC API are refused. Install preflight checks Java 25, a free TCP port, at least 2 GiB free, and the Minecraft EULA. The systemd unit runs as a dedicated user with `NoNewPrivileges`, `ProtectSystem=strict`, `PrivateTmp`, and `Restart=on-failure`.
- `setup-container` and `generate-compose` default `--memory` to `auto`. The container memory limit uses the same reservation and clamps. The JVM heap is 75% of that limit (`MEMORY=75%`, which becomes `-XX:InitialRAMPercentage` and `-XX:MaxRAMPercentage`, the same form itzg/minecraft-server accepts). `--memory 4G` keeps a fixed heap and a container limit 1 GiB higher.
- Fabric installer jars are verified with the strongest checksum Maven publishes beside the jar: SHA-512, then SHA-256, then SHA-1. `meta.fabricmc.net` does not include a hash. MD5 is ignored. If none of those sidecars is published, the download warns and continues instead of using a hash pinned in this repo, because the installer version comes from the live meta API.

## v0.4.1

- Pin Geyser 2.12.1 build 1307 and Paper 26.3 build 258.
- Dependency updates for `golang.org/x/term` and the container images.

Earlier releases are on the [GitHub releases page](https://github.com/KevinTCoughlin/mc-dad-server/releases).
