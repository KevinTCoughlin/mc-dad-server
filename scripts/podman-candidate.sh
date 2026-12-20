#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."

if [[ $(uname -s) != Linux || $EUID == 0 ]]; then
    echo 'Requires local rootless Podman on Linux; do not use sudo.' >&2
    exit 1
fi

store=${XDG_CACHE_HOME:-$HOME/.cache}/mc-dad-server-podman-candidate
mkdir -p -- "$store"
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
mkdir -- "$tmp/hooks"
printf '{}\n' > "$tmp/auth.json"
p() {
    CONTAINERS_CONF=/dev/null CONTAINERS_CONF_OVERRIDE=/dev/null \
        podman --remote=false --root "$store/storage" --runroot "$store/run" \
        --tmpdir "$store/tmp" --default-mounts-file=/dev/null --hooks-dir="$tmp/hooks" "$@"
}

p build --format docker --network=private --http-proxy=false --authfile "$tmp/auth.json" \
    --build-arg SKIP_APPCDS=true --iidfile "$tmp/image" -f Containerfile .
p run --rm --pull=never --network=none --http-proxy=false --image-volume=ignore \
    --no-healthcheck --read-only --cap-drop=all --security-opt=no-new-privileges \
    --entrypoint /bin/sh "$(<"$tmp/image")" -ec '
        test -x /entrypoint.sh
        test -s /minecraft/server.jar
        java -version
    '
echo 'Paper candidate packaging smoke passed (no server boot).'
