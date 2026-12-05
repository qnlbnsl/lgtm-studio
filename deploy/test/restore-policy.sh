#!/usr/bin/env bash
set -euo pipefail

guide=$(dirname -- "${BASH_SOURCE[0]}")/../README.md
for line in \
    'Restoring the server database or a client state folder to an earlier point is unsupported.' \
    'After a server rollback, remove and re-enroll every affected machine.' \
    'After a client rollback, remove and re-enroll that machine with fresh state.'; do
    if ! grep -Fxq -- "$line" "$guide"; then
        printf 'The restore policy is missing this line: %s\n' "$line" >&2
        exit 1
    fi
done
printf '%s\n' 'The deployment guide documents the restore policy and recovery.'
