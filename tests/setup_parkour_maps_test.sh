#!/usr/bin/env bash
set -euo pipefail

repo_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
work_dir="$(mktemp -d)"
trap 'rm -rf "${work_dir}"' EXIT

# Build a minimal valid parkour map zip containing a nested level.dat.
fixture_dir="${work_dir}/fixture"
mkdir -p "${fixture_dir}/Parkour Map"
printf 'level-data\n' > "${fixture_dir}/Parkour Map/level.dat"
map_zip="${work_dir}/map.zip"
(
    cd "${fixture_dir}"
    zip -qr "${map_zip}" "Parkour Map"
)

# Stub curl and screen on PATH so the script runs offline without a server.
stub_bin="${work_dir}/bin"
mkdir -p "${stub_bin}"
cat > "${stub_bin}/curl" <<EOF
#!/usr/bin/env bash
out=""
url=""
while [[ \$# -gt 0 ]]; do
    case "\$1" in
        -o) out="\$2"; shift 2 ;;
        -*) shift ;;
        *)  url="\$1"; shift ;;
    esac
done
if [[ "\${url}" =~ [[:space:]] ]]; then
    printf 'curl: (3) URL rejected: Malformed input to a URL function: %s\n' "\${url}" >&2
    exit 3
fi
if [[ -n "\${CORRUPT_URL_SUBSTR:-}" && "\${url}" == *"\${CORRUPT_URL_SUBSTR}"* ]]; then
    printf 'not a zip archive\n' > "\${out}"
    exit 0
fi
cp "${map_zip}" "\${out}"
EOF
chmod +x "${stub_bin}/curl"

cat > "${stub_bin}/screen" <<'EOF'
#!/usr/bin/env bash
exit 1
EOF
chmod +x "${stub_bin}/screen"

run_setup() {
    local dir="$1"
    local rc=0
    output="$(PATH="${stub_bin}:${PATH}" bash "${repo_dir}/scripts/setup-parkour-maps.sh" --dir "${dir}" 2>&1)" || rc=$?
    if [[ "${rc}" -ne 0 ]]; then
        printf 'setup-parkour-maps.sh exited with status %d for %s:\n%s\n' "${rc}" "${dir}" "${output}" >&2
        return 1
    fi
}

# 1. Fresh install of all 5 maps: verifies ((installed++)) does not abort
#    under set -e after the first map and level.dat discovery works portably.
server_dir="${work_dir}/server-fresh"
mkdir -p "${server_dir}"
run_setup "${server_dir}"
grep -Fq "Setup complete: 5 installed, 0 skipped" <<< "${output}"
for name in parkour-spiral parkour-spiral-3 parkour-volcano parkour-pyramid parkour-paradise; do
    [[ -f "${server_dir}/${name}/level.dat" ]]
    [[ -f "${server_dir}/${name}/paper-world.yml" ]]
done
# No leftover staging directories.
leftovers="$(find "${server_dir}" -maxdepth 1 -name '.parkour-map-*')"
[[ -z "${leftovers}" ]]

# 2. Re-run when all maps already exist: verifies ((skipped++)) does not abort
#    under set -e on the first skipped map.
run_setup "${server_dir}"
grep -Fq "Setup complete: 0 installed, 5 skipped" <<< "${output}"

# 3. Mixed run (2 existing, 3 installed).
mixed_dir="${work_dir}/server-mixed"
mkdir -p "${mixed_dir}/parkour-spiral" "${mixed_dir}/parkour-volcano"
run_setup "${mixed_dir}"
grep -Fq "Setup complete: 3 installed, 2 skipped" <<< "${output}"

# Replace screen stub with one driven by SCREEN_LIST_OUT that records calls
# to `screen -S ... -X stuff ...` in SCREEN_CALLS.
screen_calls="${work_dir}/screen-calls"
cat > "${stub_bin}/screen" <<'EOF'
#!/usr/bin/env bash
if [[ "${1:-}" == "-list" ]]; then
    printf '%s\n' "${SCREEN_LIST_OUT:-}"
    exit 0
fi
printf '%s\n' "$*" >> "${SCREEN_CALLS}"
exit 0
EOF
chmod +x "${stub_bin}/screen"

# 4. Unrelated screen sessions whose names contain "minecraft" (or prose
#    mentioning it) must not be treated as the running server session.
for list_out in \
    $'There are screens on:\n\t1234.minecraft-backup\t(Detached)\n\t5678.my-minecraft\t(Attached)\n2 Sockets in /run/screen/S-user.' \
    $'No Sockets found in /run/screen/S-minecraft.'; do
    : > "${screen_calls}"
    false_pos_dir="${work_dir}/server-false-pos-$(wc -c <<< "${list_out}" | tr -d ' ')"
    mkdir -p "${false_pos_dir}"
    SCREEN_LIST_OUT="${list_out}" SCREEN_CALLS="${screen_calls}" run_setup "${false_pos_dir}"
    if [[ -s "${screen_calls}" ]]; then
        printf 'setup-parkour-maps.sh invoked screen unexpectedly for list:\n%s\ncalls:\n%s\n' "${list_out}" "$(cat "${screen_calls}")" >&2
        exit 1
    fi
    grep -Fq "Server not running; import with: mv import parkour-spiral normal" <<< "${output}"
done

# 5. Exact session match (<pid>.minecraft) is detected and triggers mv import.
: > "${screen_calls}"
exact_dir="${work_dir}/server-exact"
mkdir -p "${exact_dir}"
SCREEN_LIST_OUT=$'There is a screen on:\n\t4321.minecraft\t(Detached)\n1 Socket in /run/screen/S-user.' \
    SCREEN_CALLS="${screen_calls}" run_setup "${exact_dir}"
grep -Fq "Importing into Multiverse..." <<< "${output}"
grep -Fq -- "-S minecraft -p 0 -X stuff mv import parkour-spiral normal" "${screen_calls}"

# 6. A corrupt zip archive skips that map, cleans up staging, and installs the rest.
corrupt_dir="${work_dir}/server-corrupt"
mkdir -p "${corrupt_dir}"
CORRUPT_URL_SUBSTR="Parkour%20Spiral.zip" run_setup "${corrupt_dir}"
grep -Fq "ERROR: Extraction failed for parkour-spiral, skipping" <<< "${output}"
grep -Fq "Setup complete: 4 installed, 0 skipped" <<< "${output}"
[[ ! -e "${corrupt_dir}/parkour-spiral" ]]
for name in parkour-spiral-3 parkour-volcano parkour-pyramid parkour-paradise; do
    [[ -f "${corrupt_dir}/${name}/level.dat" ]]
done
leftovers="$(find "${corrupt_dir}" -maxdepth 1 -name '.parkour-map-*')"
[[ -z "${leftovers}" ]]

echo "setup-parkour-maps tests passed"
