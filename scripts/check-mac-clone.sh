#!/bin/bash
set -euo pipefail
probe_dir=$(cd "$(dirname "$0")" && pwd -P)
source_dir=$(git rev-parse --show-toplevel) || { echo 'Run this from the Studio source checkout.'; exit 1; }
parent=${STUDIO_DIAGNOSTIC_PARENT:-"$HOME/studio-test"}
echo 'Checking the workspace root with the Studio client code.'
STUDIO_INSPECT_ROOT="$parent" "$probe_dir/folders.test" -test.v -test.run '^TestLocalWorkspaceRoot$'
scratch=$(mktemp -d "$parent/.studio-clone-check.XXXXXXXX")
trap 'rm -rf -- "$scratch"' EXIT
echo 'Making a temporary clone of this local Studio checkout.'
git -c core.hooksPath=/dev/null -c core.fsmonitor=false clone --quiet --no-local -- "$source_dir" "$scratch/lgtm-studio"
echo 'Checking the temporary clone with the Studio client code.'
STUDIO_INSPECT_PROBE="$scratch/lgtm-studio" "$probe_dir/folders.test" -test.v -test.run '^TestLocalCheckoutTriage$'
