#!/bin/sh
# Run from a Studio-patched OpenPencil build with the session files in packages/mcp.
set -eu
out=${1:?Specify an output directory for the runner helper.}
mkdir -p "$out"
out=$(cd "$out" && pwd)
build_helper() {
    node packages/mcp/build-session.mjs "$1" "$out/$2.mjs"
    chmod 755 "$out/$2.mjs"
}
if [ "${2:-}" = organize ]; then
    build_helper ui-organize openpencil-organize
else
    build_helper session openpencil-worker
    build_helper ui-worker ui-worker
    build_helper ui-check ui-check
fi
cp -R packages/core/assets "$out/"
# HarfBuzz locates the shaping binary beside its bundled import.
hb=$(node -p 'require("node:path").dirname(require.resolve("harfbuzzjs",{paths:["./packages/core"]}))')
cp "$hb/harfbuzz.wasm" "$out/"
cp "$hb/../LICENSE" "$out/HarfBuzzJS-LICENSE"
cp packages/canvaskit/LICENSE "$out/CanvasKit-LICENSE"
cp packages/canvaskit/dist/THIRD-PARTY-NOTICES.md "$out/CanvasKit-NOTICES.md"
cp packages/canvaskit/dist/canvaskit.wasm packages/taffy/dist/taffy.wasm dist/THIRD-PARTY-NOTICES.md "$out/"
cp LICENSE "$out/OpenPencil-LICENSE"
cp packages/taffy/LICENSE "$out/Taffy-LICENSE"
if [ "${2:-}" = organize ]; then
    node --test packages/mcp/ui-area-export.test.mjs packages/mcp/ui-organize.test.mjs packages/mcp/ui-catalog.test.mjs
else
    SESSION_WORKER="$out/openpencil-worker.mjs" node --disallow-code-generation-from-strings --test packages/mcp/session.test.mjs
    IMPORT_WORKER="$out" node --test packages/mcp/ui-worker.test.mjs
fi
