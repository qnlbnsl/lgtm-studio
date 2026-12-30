#!/usr/bin/env bash
# Build the programs on Linux. The desktop jobs run them on their target systems.
set -euo pipefail
cd "$(dirname "$0")/../.."
version=${1:?expected vX.Y.Z}
target=${2:?expected platform}
out=${3:?expected a new output directory}
[[ $version =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]
case "$target" in
  linux-amd64)   export GOOS=linux GOARCH=amd64 ;;
  linux-arm64)   export GOOS=linux GOARCH=arm64 ;;
  macos-arm64)   export GOOS=darwin GOARCH=arm64 ;;
  windows-amd64) export GOOS=windows GOARCH=amd64 ;;
  *) echo "Unknown target: $target" >&2; exit 1 ;;
esac

mkdir "$out"
flags=(-mod=readonly -trimpath -buildvcs=false -ldflags="-s -w -X main.version=${version#v}" -o "$out/")
CGO_ENABLED=0 go build "${flags[@]}" ./src/server/cmd/lgtm-server
if [[ $GOOS == windows ]]; then
  CGO_ENABLED=0 go build "${flags[@]}" ./src/runner/cmd/lgtm-runner
else
  bash deploy/build-runner.sh "${flags[@]}"
fi
for name in lgtm-server lgtm-runner; do
  program="$out/$name"
  if [[ $GOOS == windows ]]; then program+=.exe; fi
  metadata=$(go version -m "$program")
  grep -Fq "GOOS=$GOOS" <<<"$metadata"
  grep -Fq "GOARCH=$GOARCH" <<<"$metadata"
done
