#!/usr/bin/env bash
# Build the interface into a new directory with the pinned toolchain.
set -euo pipefail
unset CDPATH
if [[ $# != 1 || $1 == -* || -e $1 ]]; then
    echo 'Usage: interface.sh NEW_DIRECTORY' >&2
    exit 2
fi
output=$1
[[ $output == /* ]] || output=$PWD/$output
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
docker build --progress plain --file "$here/interface.Dockerfile" --output "type=local,dest=$output" "$here/../../.."
[[ -s $output/index.html ]]
