#!/usr/bin/env bash
# Exercise the actual training RUN with a stub-only PATH. No JVM or Paper.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

default=$(sed -n 's/^ARG SKIP_APPCDS=//p' Containerfile)
[[ $default == false ]]
# Join the builder's continuation lines before handing the RUN to Bash.
awk '
    /^ARG SKIP_APPCDS=/ { training=1; next }
    training && /^RUN / { sub(/^RUN /,""); body=1 }
    body { if (sub(/\\$/,"")) printf "%s",$0; else { print; exit } }
' Containerfile > "$work/train"
cd "$work"
mkdir bin
for command in cp sed timeout rm mv java; do
    cat > "bin/$command" <<'STUB'
#!/bin/bash
echo "${0##*/} $*" >> calls
STUB
    chmod +x "bin/$command"
done
train() {
    : > calls
    env -i SKIP_APPCDS="$1" PATH="$work/bin" /bin/bash -o pipefail train > out 2>&1
}
train true
[[ ! -s calls && ! -s out ]]
for bad in '' TRUE 1 yes typo; do
    status=0
    train "$bad" || status=$?
    [[ $status == 2 && ! -s calls ]]
done

train "$default"
[[ $(cut -d' ' -f1 calls | xargs) == 'cp sed timeout rm rm mv' ]]
grep -Fq 'cp -a plugins plugins.pristine' calls
grep -Fq 'java -XX:ArchiveClassesAtExit=app-cds.jsa' calls
grep -Fq -- '-jar server.jar nogui' calls
grep -Fq 'mv plugins.pristine plugins' calls
echo 'AppCDS gate tests passed (stub training commands).'
