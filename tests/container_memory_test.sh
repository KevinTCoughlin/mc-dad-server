#!/usr/bin/env bash
# Verify HotSpot's actual heap under a cgroup limit. Only start java -version,
# never the server. Source the same entrypoint and use the shipped G1 region
# size, but do not pre-touch the heap on shared CI runners.
set -euo pipefail

image=${1:?Usage: container_memory_test.sh IMAGE [--full]}
runtime=${CONTAINER_RUNTIME:-podman}

check_heap() {
    local limit=$1 memory=$2 expected_mib=$3 flags initial maximum
    flags=$("$runtime" run --rm -i --network=none --pull=never \
        --memory="$limit" -e MEMORY="$memory" -e RCON_PASSWORD=offline-test \
        --entrypoint /bin/bash "$image" -s <<'JVM'
            source /entrypoint.sh
            build_jvm_flags
            echo "$MEMORY_DESC" >&2
            exec java "${JVM_FLAGS[@]}" -XX:+UseG1GC -XX:G1HeapRegionSize=8M \
                -XX:+PrintFlagsFinal -version
JVM
    )
    initial=$(awk '$2 == "InitialHeapSize" {print $4}' <<< "$flags")
    maximum=$(awk '$2 == "MaxHeapSize" {print $4}' <<< "$flags")
    if [[ $initial != "$((expected_mib * 1024 * 1024))" || $maximum != "$initial" ]]; then
        echo "Limit $limit MEMORY=$memory expected ${expected_mib} MiB, got initial=$initial max=$maximum bytes" >&2
        return 1
    fi
    echo "Limit $limit MEMORY=$memory initial=max=${expected_mib} MiB"
}

# Limits selected for 1, 2 and 4 GiB hosts, plus a fixed 4 GiB heap.
check_heap 512m 75% 384
check_heap 1g 75% 768
check_heap 3g 75% 2304
check_heap 5g 4G 4096
# HotSpot can ignore a cgroup limit larger than the available host RAM.
if [[ ${2:-} == --full ]]; then
    check_heap 6g 75% 4608
    check_heap 12g 75% 9216
fi
