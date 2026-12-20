#!/usr/bin/env bash
# Exercise the wrapper without a container engine, downloads or a server.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
unset MODE IID SMOKE_ID RUN_STATUS RM_STATUS CONTEND
export XDG_CACHE_HOME="$work/cache" PATH="$work:$PATH"
export STORE="$work/cache/mc-dad-server-podman-candidate" LOG="$work/log"
export CONTAINERS_STORAGE_CONF="$work/production.conf" CONTAINER_HOST=invalid
export IMAGE CID
IMAGE=$(printf 'a%.0s' {1..64})
CID=$(printf 'b%.0s' {1..64})
echo untouched > "$CONTAINERS_STORAGE_CONF"
cat > "$work/podman" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
trap 'echo "Unexpected Podman invocation: $*" >&2; exit 99' ERR
[[ $XDG_DATA_HOME == "$STORE/data" && $XDG_RUNTIME_DIR == "$STORE/runtime" ]]
[[ $TMPDIR == "$STORE"/check.* && $CONTAINERS_STORAGE_CONF == "$TMPDIR/storage.conf" ]]
grep -Fxq "graphroot = \"$STORE/storage\"" "$CONTAINERS_STORAGE_CONF"
grep -Fxq "runroot = \"$STORE/run\"" "$CONTAINERS_STORAGE_CONF"
[[ $CONTAINERS_CONF == /dev/null && $CONTAINERS_CONF_OVERRIDE == /dev/null && ! -v CONTAINER_HOST ]]
[[ -d $TMPDIR/hooks && $(<"$TMPDIR/auth.json") == '{}' ]]
if flock -n "$STORE" true; then echo 'missing store lock' >&2; exit 98; fi
expect() {
    [[ $1 == "$2" ]] || { echo "expected $2, got $1" >&2; exit 97; }
}
for arg in --remote=false --root "$STORE/storage" --runroot "$STORE/run" --tmpdir "$STORE/tmp" \
    --default-mounts-file=/dev/null --hooks-dir="$TMPDIR/hooks"; do
    expect "$1" "$arg"
    shift
done
echo "$1" >> "$LOG"
case $1 in
    build)
        expect "$*" "build --layers=true --format docker --network=private --http-proxy=false --authfile $TMPDIR/auth.json --build-arg SKIP_APPCDS=true --iidfile $TMPDIR/image -f Containerfile ."
        touch "$STORE/storage/cached-layer"
        case ${MODE:-} in
            fail-build) exit 27 ;;
            hold-build)
                echo ready > "$STORE/ready"
                read -rt 10 _ < "$STORE/resume" ;;
            missing) exit 0 ;;
            symlink) ln -s "$STORE/valid-image" "$TMPDIR/image" ;;
            nul) printf '%s\0' "$IMAGE" > "$TMPDIR/image" ;;
            *) printf '%s\n' "${IID-sha256:$IMAGE}" > "$TMPDIR/image" ;;
        esac ;;
    run)
        shift
        for arg in --cidfile "$TMPDIR/cid" --pull=never --network=none --http-proxy=false \
            --image-volume=ignore --no-healthcheck --read-only --cap-drop=all \
            --security-opt=no-new-privileges --user 1000:1000 --entrypoint /bin/sh "$IMAGE" -ec; do
            expect "$1" "$arg"
            shift
        done
        [[ $# == 1 && $1 == *'test -x /entrypoint.sh'* && $1 == *'test -s /minecraft/server.jar'* && $1 == *'java -version'* && $1 != *'-jar'* ]]
        case ${MODE:-} in
            no-cid) exit 42 ;;
            linked-cid) ln -s "$STORE/id" "$TMPDIR/cid"; exit 43 ;;
        esac
        printf '%s' "${SMOKE_ID-$CID}" > "$TMPDIR/cid"
        if [[ ${MODE:-} == hold ]]; then
            echo ready > "$STORE/ready"
            read -rt 10 _ < "$STORE/resume"
        fi
        exit "${RUN_STATUS:-0}" ;;
    rm)
        expect "$*" "rm --force --ignore $CID"
        exit "${RM_STATUS:-0}" ;;
    *) exit 96 ;;
esac
STUB
chmod +x "$work/podman"

wrapper=scripts/podman-candidate.sh
check() {
    local status=0
    : > "$LOG"
    bash "$wrapper" > "$work/out" 2>&1 || status=$?
    if [[ $status != "$1" || $(xargs < "$LOG") != "$2" ]]; then
        cat "$work/out" >&2
        echo "expected $1 ($2), got $status ($(xargs < "$LOG"))" >&2
        exit 1
    fi
    [[ $(<"$work/production.conf") == untouched ]]
    if compgen -G "$STORE/check.*" > /dev/null; then exit 1; fi
}

check 0 'build run rm'
echo "$IMAGE" > "$STORE/valid-image"
IID="$IMAGE" check 0 'build run rm'
MODE=fail-build check 27 build
for mode in missing symlink nul; do MODE=$mode check 1 build; done
for bad in '' latest --all abc "sha256:${IMAGE}0" "$IMAGE"$'\n'other "$IMAGE"$'\n'; do
    IID=$bad check 1 build
done
RUN_STATUS=31 RM_STATUS=55 check 31 'build run rm'
RM_STATUS=55 check 55 'build run rm'
MODE=no-cid check 42 'build run'
echo "$CID" > "$STORE/id"
MODE=linked-cid check 43 'build run'
for bad in '' --all short "sha256:$CID" "$CID"$'\n'other; do
    SMOKE_ID=$bad check 1 'build run'
done

# Hold the first smoke open, queue another invocation, then interrupt just
# the first wrapper. Its cleanup must finish before the next build.
: > "$LOG"
# Signal when the second process has actually encountered the held lock.
cat > "$work/flock" <<'LOCK'
#!/usr/bin/env bash
set -eu
if [[ ${CONTEND:-} == yes && $1 == -x ]]; then
    if /usr/bin/flock -n "$2"; then exit 95; fi
    echo blocked > "$STORE/ready"
fi
exec /usr/bin/flock "$@"
LOCK
chmod +x "$work/flock"
mkfifo "$STORE/ready" "$STORE/resume"
exec 8<> "$STORE/ready" 7<> "$STORE/resume"
MODE=hold-build bash "$wrapper" &
building=$!
read -rt 10 -u 8 _
kill -HUP "$building"
status=0
wait "$building" || status=$?
[[ $status == 129 && $(<"$LOG") == build ]]
: > "$LOG"
MODE=hold bash "$wrapper" &
first=$!
read -rt 10 -u 8 _
CONTEND=yes bash "$wrapper" &
second=$!
read -rt 10 -u 8 _
kill -TERM "$first"
status=0
wait "$first" || status=$?
[[ $status == 143 ]]
wait "$second"
[[ $(xargs < "$LOG") == 'build run rm build run rm' && -e $STORE/storage/cached-layer ]]

if compgen -G "$STORE/check.*" > /dev/null; then exit 1; fi
mkdir "$work/target" "$work/writable"
chmod 777 "$work/writable"
ln -s "$work/target" "$work/link"
for bad in / relative "$PWD/cache" "$work/../other" "$work/link" "$work/link/nested" "$work/writable"; do
    XDG_CACHE_HOME="$bad" check 1 ''
done
for path in "$STORE"/{storage,run,tmp,data,runtime/libpod/tmp,runtime/libpod,runtime} "$STORE"; do
    mv "$path" "$path.saved"
    ln -s "$work/target" "$path"
    check 1 ''
    unlink "$path"
    mv "$path.saved" "$path"
done
[[ -z $(ls -A "$work/target") ]]
echo 'Candidate wrapper tests passed (stub Podman).'
