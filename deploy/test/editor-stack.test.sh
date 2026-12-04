#!/usr/bin/env bash
# Check that both launch paths build the editor and that a no-build start waits for it.
set -euo pipefail
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
cd "$root"

for script in deploy/up.sh deploy/stack-service.sh; do
    if ! rg -q 'compose build server web editor' "$script"; then
        printf '%s does not build the editor.\n' "$script" >&2
        exit 1
    fi
done
rg -q '\.services\.editor\.image' deploy/up.sh
rg -q 'compose up .*--wait .*editor' deploy/up.sh
awk '
    /^phase editor start_editor$/ { editor = NR }
    /^phase server start_server$/ { server = NR }
    END { exit !(editor && server && editor < server) }
' deploy/up.sh
printf 'The editor is built, checked and started before the server.\n'
