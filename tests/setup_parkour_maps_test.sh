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
while [[ \$# -gt 0 ]]; do
    case "\$1" in
        -o) out="\$2"; shift 2 ;;
        *)  shift ;;
    esac
done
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

echo "setup-parkour-maps tests passed"
