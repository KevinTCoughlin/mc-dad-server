#!/usr/bin/env bash
set -euo pipefail

repo_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
work_dir="${repo_dir}/.entrypoint-test"
trap 'rm -rf "${work_dir}"' EXIT

rm -rf "${work_dir}"
mkdir "${work_dir}"
cp "${repo_dir}/configs/server.properties" "${work_dir}/server.properties"

export RCON_PASSWORD='abc\def'
export MOTD='Dads \ Kids'

# shellcheck disable=SC1091
source "${repo_dir}/entrypoint.sh"

(
    cd "${work_dir}"
    configure_server_properties
)

grep -Fqx 'rcon.password=abc\\def' "${work_dir}/server.properties"
grep -Fqx 'motd=Dads \\ Kids' "${work_dir}/server.properties"

# A worlds volume from an image that mounted it at /minecraft/world holds the
# world at its root. It moves into worlds/<level-name> inside the same volume.
worlds="${work_dir}/worlds"
mkdir -p "${worlds}/dimensions/minecraft/overworld" "${worlds}/lost+found"
echo level > "${worlds}/level.dat"
echo hidden > "${worlds}/.hidden"
(
    cd "${work_dir}"
    WORLDS_DIR="${worlds}" prepare_world_container
    [[ "${WORLD_ARGS[*]}" == "--world-container ${worlds}" ]]
)
[[ -f "${worlds}/world/level.dat" ]]
[[ -f "${worlds}/world/.hidden" ]]
[[ -d "${worlds}/world/dimensions/minecraft/overworld" ]]
[[ -d "${worlds}/lost+found" ]]
[[ ! -e "${worlds}/level.dat" ]]
[[ ! -e "${worlds}/.mc-dad-world-migration" ]]

# Running again leaves an already-moved world alone.
(cd "${work_dir}" && WORLDS_DIR="${worlds}" prepare_world_container)
[[ -f "${worlds}/world/level.dat" && ! -e "${worlds}/world/world" ]]

# An interrupted move is finished on the next start.
rm -rf "${worlds}" && mkdir -p "${worlds}/.mc-dad-world-migration"
echo level > "${worlds}/.mc-dad-world-migration/level.dat"
mkdir "${worlds}/region"
(cd "${work_dir}" && WORLDS_DIR="${worlds}" prepare_world_container)
[[ -f "${worlds}/world/level.dat" && -d "${worlds}/world/region" ]]

# No worlds mount (an old compose file): no world container argument.
(
    cd "${work_dir}"
    WORLDS_DIR="${work_dir}/missing" prepare_world_container
    [[ ${#WORLD_ARGS[@]} -eq 0 ]]
)

# CRLF in server.properties must not leave a trailing \r on the migrated world name.
crlf_dir="${work_dir}/crlf"
mkdir -p "${crlf_dir}/worlds"
printf 'level-name=myworld\r\n' > "${crlf_dir}/server.properties"
echo level > "${crlf_dir}/worlds/level.dat"
(cd "${crlf_dir}" && WORLDS_DIR="${crlf_dir}/worlds" prepare_world_container)
[[ -f "${crlf_dir}/worlds/myworld/level.dat" ]]
[[ ! -e "${crlf_dir}/worlds/myworld"$'\r' ]]

# Unsafe level-name values fall back to "world" instead of escaping WORLDS_DIR.
for bad_level in '..' '.' '/' '../outside' 'nested/world' 'nested\world' $'..\r'; do
    bad_dir="${work_dir}/bad-level"
    rm -rf "${bad_dir}"
    mkdir -p "${bad_dir}/worlds"
    printf 'level-name=%s\n' "${bad_level}" > "${bad_dir}/server.properties"
    echo level > "${bad_dir}/worlds/level.dat"
    (cd "${bad_dir}" && WORLDS_DIR="${bad_dir}/worlds" prepare_world_container)
    [[ -f "${bad_dir}/worlds/world/level.dat" ]]
    [[ ! -e "${bad_dir}/outside" ]]
done

# A fixed heap stays -Xms/-Xmx. A percentage tracks the container limit.
(
    MEMORY=4G
    build_jvm_flags
    [[ "${JVM_FLAGS[0]}" == "-Xms4G" && "${JVM_FLAGS[1]}" == "-Xmx4G" ]]
    [[ "${MEMORY_DESC}" == "4G RAM" ]]
)
(
    MEMORY=75%
    build_jvm_flags
    [[ "${JVM_FLAGS[0]}" == "-XX:InitialRAMPercentage=75" ]]
    [[ "${JVM_FLAGS[1]}" == "-XX:MaxRAMPercentage=75" ]]
    [[ " ${JVM_FLAGS[*]} " != *" -Xmx"* && " ${JVM_FLAGS[*]} " != *" -Xms"* ]]
    [[ "${MEMORY_DESC}" == "75% of the container memory limit" ]]
)

echo "entrypoint tests passed"
