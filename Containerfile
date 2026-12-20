# MC Dad Server — Multi-stage Minecraft Paper Server Build
# Builder: Debian Trixie slim (curl/jq only)
# Runtime: Eclipse Temurin 25 JRE on Alpine Linux
# https://github.com/KevinTCoughlin/mc-dad-server

# Pinned versions — update these to bump components.
# Paper stays on 26.3. Paper 26.4 is ALPHA and is not selected, even when
# MC_VERSION=latest. It is built only when asked for by name
# (--build-arg MC_VERSION=26.4); see "Trying Paper 26.4 (alpha)" in
# docs/paper-compatibility.md first.
# WorldEdit 7.4.6, Multiverse-Core 5.8.2, and Geyser 2.12.2 support Paper 26.3.
# WorldEdit 7.4.5 and Geyser 2.11.3 do not start on that line.
ARG MC_VERSION=26.3

# ---------------------------------------------------------------------------
# Stage 1: Builder — Downloads Paper JAR + plugins
# ---------------------------------------------------------------------------
FROM docker.io/library/debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS builder

SHELL ["/bin/bash", "-o", "pipefail", "-c"]

# hadolint ignore=DL3008
RUN apt-get update && \
    apt-get install -y --no-install-recommends \
        ca-certificates \
        curl \
        jq \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /minecraft

# Plugin pins also invalidate the download layer when upstream releases change.
ARG GEYSER_VERSION=2.12.2
# Build 1344, channel default. Spigot SHA-256 verified against
# https://download.geysermc.org/v2/projects/geyser/versions/latest/builds/latest
# (2.12.2 build 1344) on 19 December 2026: 9c795161ce48179b15a46190ea3d68b0ab4e3b08ca1afe3b11d43c180889f112
ARG GEYSER_BUILD=1344
ARG FLOODGATE_VERSION=2.2.5
ARG FLOODGATE_BUILD=141
ARG PARKOUR_RELEASE_TAG=Parkour-7.2.8-RELEASE.136
ARG MULTIVERSE_VERSION=5.8.2
ARG WORLDEDIT_VERSION=7.4.6

# Download plugins sequentially with SHA-256 verification where available.
# GeyserMC/Floodgate hashes come from their builds API; Hangar provides SHA-256
# via fileInfo; GitHub (Parkour) has no hash so we verify file size instead.
# fetch_url retries every failure, including HTTP 403. Unauthenticated
# api.github.com calls from GitHub Actions share a runner address and return
# 403 once that address is rate limited.
#
# NOTE: Geyser/Floodgate snapshot builds may have compatibility issues with
# certain Paper versions. If AppCDS training fails (plugin crash),
# entrypoint.sh will start the server without the JVM warmup cache.
# hadolint ignore=SC2016,SC2317
RUN validate_sha256() { \
        echo "$1" | grep -qE '^[a-f0-9]{64}$' || \
            { echo "Invalid SHA-256 for $2: $1"; exit 1; }; \
    } && \
    fetch_url() { \
        curl -fsSL --retry 5 --retry-all-errors --retry-delay 3 \
            -A "mc-dad-server-container" "$@"; \
    } && \
    set -e && mkdir -p plugins && \
    # Geyser — metadata and JAR use the same pinned build.
    GEYSER_META=$(fetch_url "https://download.geysermc.org/v2/projects/geyser/versions/${GEYSER_VERSION}/builds/${GEYSER_BUILD}") && \
    GEYSER_SHA256=$(echo "$GEYSER_META" | jq -r '.downloads.spigot.sha256') && \
    echo "Downloading Geyser build ${GEYSER_BUILD}" && \
    validate_sha256 "$GEYSER_SHA256" "Geyser" && \
    fetch_url -o plugins/Geyser-Spigot.jar \
      "https://download.geysermc.org/v2/projects/geyser/versions/${GEYSER_VERSION}/builds/${GEYSER_BUILD}/downloads/spigot" && \
    echo "${GEYSER_SHA256}  plugins/Geyser-Spigot.jar" | sha256sum -c - && \
    # Floodgate — metadata and JAR use the same pinned build.
    FLOODGATE_META=$(fetch_url "https://download.geysermc.org/v2/projects/floodgate/versions/${FLOODGATE_VERSION}/builds/${FLOODGATE_BUILD}") && \
    FLOODGATE_SHA256=$(echo "$FLOODGATE_META" | jq -r '.downloads.spigot.sha256') && \
    echo "Downloading Floodgate build ${FLOODGATE_BUILD}" && \
    validate_sha256 "$FLOODGATE_SHA256" "Floodgate" && \
    fetch_url -o plugins/Floodgate-Spigot.jar \
      "https://download.geysermc.org/v2/projects/floodgate/versions/${FLOODGATE_VERSION}/builds/${FLOODGATE_BUILD}/downloads/spigot" && \
    echo "${FLOODGATE_SHA256}  plugins/Floodgate-Spigot.jar" | sha256sum -c - && \
    # Parkour — GitHub releases API does not provide SHA-256; verify file size.
    # The size comparison is grouped so an earlier failed download is not
    # reported as an empty size mismatch.
    PARKOUR_RELEASE=$(fetch_url "https://api.github.com/repos/A5H73Y/Parkour/releases/tags/${PARKOUR_RELEASE_TAG}") && \
    PARKOUR_URL=$(echo "$PARKOUR_RELEASE" | jq -r '[.assets[] | select(.name | endswith(".jar"))][0].browser_download_url') && \
    PARKOUR_EXPECTED_SIZE=$(echo "$PARKOUR_RELEASE" | jq -r '[.assets[] | select(.name | endswith(".jar"))][0].size') && \
    if [ -z "$PARKOUR_URL" ] || [ "$PARKOUR_URL" = "null" ] || \
       [ -z "$PARKOUR_EXPECTED_SIZE" ] || [ "$PARKOUR_EXPECTED_SIZE" = "null" ]; then \
        echo "Failed to resolve Parkour JAR asset from GitHub releases API"; exit 1; \
    fi && \
    fetch_url -o plugins/Parkour.jar "$PARKOUR_URL" && \
    PARKOUR_ACTUAL_SIZE=$(stat -c%s plugins/Parkour.jar) && \
    { [ "$PARKOUR_ACTUAL_SIZE" = "$PARKOUR_EXPECTED_SIZE" ] || \
        { echo "Parkour size mismatch: expected ${PARKOUR_EXPECTED_SIZE}, got ${PARKOUR_ACTUAL_SIZE}"; exit 1; }; } && \
    echo "Parkour SHA-256: $(sha256sum plugins/Parkour.jar)" && \
    # Multiverse-Core — SHA-256 from Hangar API
    MV_SHA256=$(fetch_url "https://hangar.papermc.io/api/v1/projects/Multiverse-Core/versions/${MULTIVERSE_VERSION}" \
      | jq -r '.downloads.PAPER.fileInfo.sha256Hash') && \
    validate_sha256 "$MV_SHA256" "Multiverse-Core" && \
    fetch_url -o plugins/Multiverse-Core.jar \
      "https://hangar.papermc.io/api/v1/projects/Multiverse-Core/versions/${MULTIVERSE_VERSION}/PAPER/download" && \
    echo "${MV_SHA256}  plugins/Multiverse-Core.jar" | sha256sum -c - && \
    # WorldEdit — SHA-256 from Hangar API
    WE_SHA256=$(fetch_url "https://hangar.papermc.io/api/v1/projects/WorldEdit/versions/${WORLDEDIT_VERSION}" \
      | jq -r '.downloads.PAPER.fileInfo.sha256Hash') && \
    validate_sha256 "$WE_SHA256" "WorldEdit" && \
    fetch_url -o plugins/WorldEdit.jar \
      "https://hangar.papermc.io/api/v1/projects/WorldEdit/versions/${WORLDEDIT_VERSION}/PAPER/download" && \
    echo "${WE_SHA256}  plugins/WorldEdit.jar" | sha256sum -c - && \
    ls -la plugins/*.jar && \
    echo "All plugins downloaded and verified"

# ARG placed here so MC_VERSION changes only bust the Paper download layer.
# PAPER_MIN_BUILD is the current stable Paper 26.3 build. Images refuse
# anything older so they cannot regress. Builds 228, 229, and 233 (fire
# damage, cancelled splash potions, and the full respawn square) are included.
# Keep this in sync with server.MinPaperBuild.
# PAPER_OPT_IN_MIN_BUILD is the oldest Paper 26.4 build an explicit
# MC_VERSION=26.4 accepts. Keep it in sync with server.MinOptInPaperBuild.
ARG MC_VERSION
ARG PAPER_MIN_BUILD=277
ARG PAPER_OPT_IN_MIN_BUILD=62

# Download Paper server JAR via PaperMC Fill v3 API with SHA-256 verification.
# "latest" means the newest stable release at or below 26.3, so it never picks
# 26.4. An explicit MC_VERSION=26.4 is accepted with a warning, and its Geyser
# and Floodgate jars are left out because neither enables on 26.4. Newer ids,
# snapshots, previews, and release candidates are refused. 26.3 builds older
# than PAPER_MIN_BUILD and 26.4 builds older than PAPER_OPT_IN_MIN_BUILD are
# refused. Fill v3 requires a User-Agent header.
# hadolint ignore=SC2016
# pipefail comes from the SHELL instruction above. set -o pipefail is not POSIX
# and Hadolint flags it (SC3040) even though this RUN is bash.
RUN set -eu && \
    UA="mc-dad-server (https://github.com/KevinTCoughlin/mc-dad-server)" && \
    SUPPORTED="26.3" && \
    OPT_IN="26.4" && \
    MIN_BUILD="${PAPER_MIN_BUILD}" && \
    OPT_IN_MIN_BUILD="${PAPER_OPT_IN_MIN_BUILD}" && \
    version_newer() { \
        awk -v a="$1" -v b="$2" 'BEGIN { \
            n = split(a, aa, "."); \
            m = split(b, bb, "."); \
            if (m > n) n = m; \
            for (i = 1; i <= n; i++) { \
                av = aa[i] + 0; bv = bb[i] + 0; \
                if (av > bv) exit 0; \
                if (av < bv) exit 1; \
            } \
            exit 1; \
        }'; \
    } && \
    MC_VER="${MC_VERSION}" && \
    if [ "$MC_VER" = "latest" ] || [ -z "$MC_VER" ]; then \
        VERSIONS=$(curl -fsSL -H "User-Agent: ${UA}" \
            "https://fill.papermc.io/v3/projects/paper/versions") && \
        printf '%s\n' "$VERSIONS" | jq -r '.versions[].version.id | select(test("^[0-9]+(\\.[0-9]+){1,2}$"))' > /tmp/paper-versions && \
        MC_VER="" && \
        while IFS= read -r candidate; do \
            [ -n "$candidate" ] || continue; \
            if version_newer "$candidate" "$SUPPORTED"; then continue; fi; \
            if [ -z "$MC_VER" ] || version_newer "$candidate" "$MC_VER"; then \
                MC_VER="$candidate"; \
            fi; \
        done < /tmp/paper-versions && \
        [ -n "$MC_VER" ] || { echo "No stable Paper version at or below ${SUPPORTED}"; exit 1; }; \
    fi && \
    printf '%s\n' "$MC_VER" | grep -qE '^[0-9]+(\.[0-9]+){1,2}$' || { \
        echo "Refusing Paper version ${MC_VER}: snapshots, previews, and release candidates are not installed"; \
        exit 1; \
    } && \
    FLOOR="" && \
    case "$MC_VER" in \
        "$SUPPORTED"|"${SUPPORTED}.0") FLOOR="$MIN_BUILD" ;; \
        "$OPT_IN"|"${OPT_IN}.0") \
            FLOOR="$OPT_IN_MIN_BUILD"; \
            echo "WARNING: Paper ${OPT_IN} is an opt-in version. Paper marks every ${OPT_IN} build ALPHA."; \
            echo "WARNING: The first ${OPT_IN} start upgrades an existing world, and the upgrade cannot be undone. Back up your worlds first."; \
            echo "WARNING: Every player needs a Minecraft ${OPT_IN} client."; \
            echo "WARNING: Geyser and Floodgate do not run on ${OPT_IN} yet, so this image has no Bedrock cross-play. Their jars are left out."; \
            echo "WARNING: See Trying Paper ${OPT_IN} (alpha) in docs/paper-compatibility.md."; \
            rm -f plugins/Geyser-Spigot.jar plugins/Floodgate-Spigot.jar ;; \
        *) \
            if version_newer "$MC_VER" "$SUPPORTED"; then \
                echo "Refusing Paper ${MC_VER}: newest supported release is ${SUPPORTED} (${OPT_IN} is an alpha opt-in)"; \
                exit 1; \
            fi ;; \
    esac && \
    BUILD_JSON=$(curl -fsSL -H "User-Agent: ${UA}" \
        "https://fill.papermc.io/v3/projects/paper/versions/${MC_VER}/builds/latest") && \
    BUILD_ID=$(echo "$BUILD_JSON" | jq -r '.id') && \
    case "$FLOOR" in \
        ?*) \
            printf '%s\n' "$BUILD_ID" | grep -qE '^[0-9]+$' || { \
                echo "Paper ${MC_VER} response has no build id"; exit 1; \
            }; \
            if [ "$BUILD_ID" -lt "$FLOOR" ]; then \
                echo "Refusing Paper ${MC_VER} build ${BUILD_ID}: need build ${FLOOR} or newer"; \
                exit 1; \
            fi ;; \
    esac && \
    JAR_NAME=$(echo "$BUILD_JSON" | jq -r '.downloads["server:default"].name') && \
    EXPECTED_SHA256=$(echo "$BUILD_JSON" | jq -r '.downloads["server:default"].checksums.sha256') && \
    DOWNLOAD_URL=$(echo "$BUILD_JSON" | jq -r '.downloads["server:default"].url') && \
    echo "$EXPECTED_SHA256" | grep -qE '^[a-f0-9]{64}$' || \
        { echo "Invalid SHA-256 for Paper: ${EXPECTED_SHA256}"; exit 1; } && \
    curl -fsSL -H "User-Agent: ${UA}" -o server.jar "$DOWNLOAD_URL" && \
    echo "${EXPECTED_SHA256}  server.jar" | sha256sum -c - && \
    echo "Downloaded and verified Paper ${MC_VER} build ${BUILD_ID}: ${JAR_NAME}"

# Accept EULA
RUN echo "eula=true" > eula.txt

# ---------------------------------------------------------------------------
# Stage 2: Runtime — Eclipse Temurin 25 JRE on Alpine Linux.
# Paper 26.3 requires Java 25. Do not switch this base to Java 21.
# ---------------------------------------------------------------------------
FROM docker.io/library/eclipse-temurin:25-jre-alpine@sha256:69c2a26e9894016e274c880fa542956d005b3755f84db765145185e87405bd89 AS runtime

# Install bash (required by entrypoint.sh for arrays and parameter expansion)
# hadolint ignore=DL3018
RUN apk add --no-cache bash && \
    rm -rf /tmp/* /var/tmp/*

SHELL ["/bin/bash", "-o", "pipefail", "-c"]

# Non-root user
RUN addgroup -g 1000 -S minecraft && \
    adduser -u 1000 -D -S -G minecraft -s /sbin/nologin minecraft

# Copy server files from builder
COPY --from=builder --chown=minecraft:minecraft /minecraft /minecraft
# Mount point for the worlds volume; a new named volume copies this ownership.
RUN mkdir -p /minecraft/worlds && chown minecraft:minecraft /minecraft/worlds
COPY --chmod=755 entrypoint.sh /entrypoint.sh

# Copy config files into image (avoids rootless podman bind-mount permission issues)
COPY --chown=minecraft:minecraft configs/server.properties /minecraft/server.properties
COPY --chown=minecraft:minecraft configs/bukkit.yml /minecraft/bukkit.yml
COPY --chown=minecraft:minecraft configs/spigot.yml /minecraft/spigot.yml
COPY --chown=minecraft:minecraft configs/paper-global.yml /minecraft/config/paper-global.yml
COPY --chown=minecraft:minecraft configs/paper-world-defaults.yml /minecraft/config/paper-world-defaults.yml

LABEL org.opencontainers.image.title="MC Dad Server" \
      org.opencontainers.image.description="Containerized Minecraft Paper 26.3 server on Eclipse Temurin 25, with Geyser cross-play, Parkour, and tuned configs" \
      org.opencontainers.image.base.name="eclipse-temurin:25-jre-alpine" \
      org.opencontainers.image.source="https://github.com/KevinTCoughlin/mc-dad-server" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.vendor="KevinTCoughlin"

# Remove setuid/setgid bits after all COPY steps to cover files from builder stage
RUN find / -xdev -perm /6000 -type f -exec chmod a-s {} + 2>/dev/null || true

USER 1000:1000
WORKDIR /minecraft

# ---------------------------------------------------------------------------
# AppCDS training — boot server once to pre-cache class metadata.
# Uses -XX:ArchiveClassesAtExit to dump a shared archive on JVM exit.
# Speeds up subsequent container starts by ~30-40% (skips class loading).
# Plugins are backed up before training and restored after because some
# plugins (Geyser) auto-update on first boot, and killing the server
# mid-download truncates JARs. Local candidate checks opt out so they never
# boot Paper or execute plugins during the build.
# ---------------------------------------------------------------------------
ARG SKIP_APPCDS=false
# hadolint ignore=SC2016
RUN if [ "${SKIP_APPCDS}" = true ]; then exit 0; fi; \
    cp -a plugins plugins.pristine && \
    sed -i \
        -e 's/%%MC_DIFFICULTY%%/normal/' \
        -e 's/%%MC_GAMEMODE%%/survival/' \
        -e 's/%%MC_MAX_PLAYERS%%/20/' \
        -e 's|%%MC_MOTD%%|AppCDS Training|' \
        -e 's/%%MC_PORT%%/25565/g' \
        -e 's/%%MC_RCON_PASSWORD%%/training/' \
        -e 's/%%MC_WHITELIST%%/false/' \
        server.properties && \
    timeout 180 bash -c ' \
        java -XX:ArchiveClassesAtExit=app-cds.jsa \
            -Xms512M -Xmx512M -XX:+UseG1GC \
            -jar server.jar nogui & \
        PID=$! && \
        until grep -qE "INFO\]: Done \([0-9.]+s\)!" logs/latest.log 2>/dev/null; do \
            kill -0 $PID 2>/dev/null || { echo "Server process died during AppCDS training"; break; }; \
            sleep 2; \
        done && \
        kill $PID 2>/dev/null; wait $PID 2>/dev/null; true' || true && \
    if test -f app-cds.jsa; then \
        echo "AppCDS archive created successfully"; \
    else \
        echo "WARNING: AppCDS archive not created. This may be due to plugin compatibility issues with the selected Paper/MC version."; \
        echo "The container will start without JVM warmup — functionality is unaffected."; \
        echo "Check logs above for plugin startup errors, or see: https://github.com/GeyserMC/Geyser/issues/6297"; \
    fi && \
    rm -rf world world_nether world_the_end logs cache version_history.json && \
    rm -rf plugins && mv plugins.pristine plugins

# Training settings must not become the runtime defaults.
COPY --chown=minecraft:minecraft configs/server.properties /minecraft/server.properties

# Java (25565/tcp), Bedrock/Geyser (19132/udp), RCON (25575/tcp)
EXPOSE 25565/tcp 19132/udp 25575/tcp

HEALTHCHECK --interval=30s --timeout=5s --start-period=90s --retries=3 \
    CMD ["bash", "-c", "exec 3<>/dev/tcp/127.0.0.1/${PORT:-25565}"]

ENTRYPOINT ["/entrypoint.sh"]
