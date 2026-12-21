#!/bin/sh
# Runs the prototype link round-trip checks inside a built editor image, in a throwaway container.
# Usage: deploy/editor/tests/prototype-links.sh [image]   (default lgtm-editor:op-links)
set -eu
image="${1:-lgtm-editor:op-links}"
here="$(cd "$(dirname "$0")" && pwd)"
work="$(mktemp -d "${TMPDIR:-$PWD}/prototype-links.XXXXXX")"
trap 'rm -rf "$work"' EXIT
cp "$here/prototype-links.mjs" "$work/"
docker run --rm --user "$(id -u):$(id -g)" -e HOME=/w -e WORK=/w -v "$work:/w" -w /w \
  --entrypoint bun "$image" /w/prototype-links.mjs
