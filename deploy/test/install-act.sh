#!/usr/bin/env bash
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT

# Load the provisioning function without joining a client or managing a service.
source <(sed -n '/^install_act() {$/,/^}$/p' "$root/deploy/install-client.sh")
repo=$root

mkdir "$scratch/archive"
cat >"$scratch/archive/act" <<'PROGRAM'
#!/bin/sh
printf '%s\n' 'act version 0.2.82'
PROGRAM
tar -czf "$scratch/fixture.tar.gz" -C "$scratch/archive" act

act_bin="$scratch/lgtm-act"
tmp_act_archive=''
tmp_act_bin=''
os=Linux
uname() { printf '%s\n' x86_64; }
fail() { printf '%s\n' "$1" >&2; exit 1; }
replace_file() { mv -f -- "$1" "$2"; }
curl() {
    local output=''
    while [[ $1 == --* ]]; do
        if [[ $1 == --output ]]; then output=$2; shift; fi
        if [[ $1 == --max-time ]]; then shift; fi
        shift
    done
    [[ $1 == https://github.com/nektos/act/releases/download/v0.2.82/act_Linux_x86_64.tar.gz ]]
    cp "$scratch/fixture.tar.gz" "$output"
    printf '%s\n' downloaded >>"$scratch/downloads"
}
sha256sum() { printf '%s  -\n' "$fixture_digest"; }

fixture_digest=invalid
if (install_act) >"$scratch/rejected" 2>&1; then
    fail 'The runner accepted an archive with a different checksum.'
fi
[[ ! -e $act_bin ]]
grep -q 'did not match its pinned checksum' "$scratch/rejected"

fixture_digest=76645c0bbe4bb69a8f0ba3caefa681b2f4c04babd4679c67861af9a276a3561f
install_act
[[ -x $act_bin ]]
install_act
[[ $(wc -l <"$scratch/downloads") -eq 2 ]]
printf '%s\n' 'The pinned Actions runner was verified, installed and reused.'
