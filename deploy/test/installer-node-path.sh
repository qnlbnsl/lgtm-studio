#!/usr/bin/env bash
set -euo pipefail

deploy=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
mkdir -p -- "$scratch/bin" "$scratch/version/bin"
printf '#!/bin/sh\nexit 0\n' >"$scratch/version/bin/node"
chmod 700 -- "$scratch/version/bin/node"

# Source the functions without running the installer or using the machine's service managers.
source <(sed '$d' "$deploy/install-client.sh")
caller_dir=$scratch
for candidate in version/bin "$scratch/version/bin"; do
    found=$(PATH="$scratch/bin:$candidate" NVM_BIN='' service_path)
    if [[ $found != "$scratch/bin:$scratch/version/bin" ]]; then
        printf 'The service path did not keep the absolute folder of node: %s\n' "$found" >&2
        exit 1
    fi
done
found=$(PATH="$scratch/bin" NVM_BIN="$scratch/version/bin" service_path)
if [[ $found != "$scratch/bin:$scratch/version/bin" ]]; then
    printf 'The service path missed the Node.js version manager folder: %s\n' "$found" >&2
    exit 1
fi
printf '%s\n' 'The service path includes the discovered node folder once.'
