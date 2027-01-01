#!/bin/sh
# Run from this directory. Each invocation reads a private copy on standard input.
set -eu
image=${1:?Specify the locally installed editor image}
file=${2:?Specify a disposable copy of a trusted drawing}
project_limit=${3:-4g}
test -r "$file"
run_probe() {
  limit=4g
  if [ "$1" = project ]; then limit=$project_limit; fi
  docker run --rm -i --pull=never --network=none --read-only \
    --tmpfs /tmp:rw,nosuid,nodev,size=256m --cap-drop=ALL --security-opt=no-new-privileges \
    --memory="$limit" --memory-swap="$limit" --cpus=2 -w /src/packages/mcp \
    -e MODE="$1" -e TARGET="${target:-}" --entrypoint /usr/local/bin/bun \
    "$image" -e "$(cat read-probe.mjs)" < "$file"
}
target=$(run_probe choose)
reference=$(run_probe canvas)
test -n "$reference"
for mode in root project; do
  candidate=$(run_probe "$mode")
  if [ "$candidate" != "$reference" ]; then
    echo "The $mode result disagrees with the canvas." >&2
    exit 1
  fi
done
echo 'The selected screen identifier, snapshot, proof and expanded properties matched in all three runs.'
