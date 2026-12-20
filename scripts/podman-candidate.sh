#!/usr/bin/env bash
set -euo pipefail
cd -P -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
umask 077

die() { echo "$*" >&2; exit 1; }
[[ $(uname -s) == Linux && $EUID != 0 ]] ||
    die 'Requires local rootless Podman on Linux; do not use sudo.'

# Check each component before descending. A sticky system ancestor like
# /tmp is fine, but the cache and store must belong to this user.
cache=${XDG_CACHE_HOME:-$HOME/.cache}
store=$cache/mc-dad-server-podman-candidate
[[ $cache =~ ^/[[:alnum:]_./+@\ -]+$ && $cache == "$(realpath -ms -- "$cache")" &&
   $store != "$PWD/"* ]] || die 'Unsafe candidate cache path'
check_dir() {
    local dir=$1 owner mode
    [[ ! -L $dir ]] || die "Refusing symlink: $dir"
    mkdir -p -- "$dir"
    read -r owner mode < <(stat -c '%u %a' -- "$dir")
    if [[ $owner == 0 && $cache == "$dir/"* ]]; then
        if [[ -k $dir ]]; then return; fi
    elif [[ $owner != "$EUID" ]]; then
        die "Unsafe owner: $dir"
    fi
    (( (8#$mode & 0022) == 0 )) || die "Unsafe directory: $dir"
}
IFS=/ read -ra parts <<< "${store#/}"
path=
for part in "${parts[@]}"; do
    path+=/$part
    check_dir "$path"
done

# Lock the directory itself, avoiding a replaceable lock file. Keep the
# lock through cleanup, but never pass it to Podman or its helper processes.
exec 9<"$store"
flock -x 9
# Pre-existing stores may skip creation of the new rootless pause directory.
for dir in storage run tmp data runtime runtime/libpod runtime/libpod/tmp; do
    check_dir "$store/$dir"
done
tmp=$(mktemp -d "$store/check.XXXXXXXX")
child=
smoking=false

# Reject truncated IDs, names, options, extra lines, NULs and symlinks.
read_id() {
    local id
    [[ -f $1 && ! -L $1 ]] || return 1
    if IFS= read -r -d '' id < "$1"; then return 1; fi
    id=${id%$'\n'}
    if [[ $2 == image ]]; then id=${id#sha256:}; fi
    [[ $id =~ ^[0-9a-f]{64}$ ]] || return 1
    printf '%s' "$id"
}

cleanup() {
    local status=$? cid rc=0
    trap '' HUP INT TERM
    if [[ -n $child ]]; then
        kill -TERM "$child" 2>/dev/null || :
        wait "$child" || :
    fi
    if $smoking; then
        if cid=$(read_id "$tmp/cid" container); then
            "${podman[@]}" rm --force --ignore "$cid" 9<&- || rc=$?
        else
            echo 'No valid smoke container ID; refusing cleanup by name.' >&2
            rc=1
        fi
    fi
    rm -rf -- "$tmp" || rc=$?
    if (( status != 0 )); then exit "$status"; fi
    if (( rc != 0 )); then exit "$rc"; fi
    echo 'Paper candidate packaging smoke passed (no server boot).'
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

mkdir -- "$tmp/hooks"
printf '{}\n' > "$tmp/auth.json"
unset CONTAINER_HOST CONTAINER_CONNECTION STORAGE_DRIVER STORAGE_OPTS BUILDAH_ISOLATION
# Keep Podman's blob cache and rootless runtime state out of the user store.
export XDG_DATA_HOME="$store/data" XDG_RUNTIME_DIR="$store/runtime"
export CONTAINERS_CONF=/dev/null CONTAINERS_CONF_OVERRIDE=/dev/null
export CONTAINERS_STORAGE_CONF="$tmp/storage.conf" TMPDIR="$tmp"
cat > "$CONTAINERS_STORAGE_CONF" <<EOF
[storage]
graphroot = "$store/storage"
runroot = "$store/run"
EOF
podman=(podman --remote=false --root "$store/storage" --runroot "$store/run"
    --tmpdir "$store/tmp" --default-mounts-file=/dev/null --hooks-dir="$tmp/hooks")

# wait is interruptible even when a signal targets just this wrapper.
p() {
    local status=0
    "${podman[@]}" "$@" 9<&- &
    child=$!
    wait "$child" || status=$?
    child=
    return "$status"
}

p build --layers=true --format docker --network=private --http-proxy=false --authfile "$tmp/auth.json" \
    --build-arg SKIP_APPCDS=true --iidfile "$tmp/image" -f Containerfile .
image=$(read_id "$tmp/image" image) || die 'Invalid candidate image ID'
smoking=true
p run --cidfile "$tmp/cid" --pull=never --network=none --http-proxy=false --image-volume=ignore \
    --no-healthcheck --read-only --cap-drop=all --security-opt=no-new-privileges \
    --user 1000:1000 --entrypoint /bin/sh "$image" -ec '
        test -x /entrypoint.sh
        test -s /minecraft/server.jar
        java -version
    '
