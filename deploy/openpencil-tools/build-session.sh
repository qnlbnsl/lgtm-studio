#!/bin/sh
# Run from a Studio-patched OpenPencil build with the session files in packages/mcp.
set -eu
out=${1:?Specify an output directory for the runner helper.}
mkdir -p "$out"
out=$(cd "$out" && pwd)
# The CommonJS entry includes css-tree's data tables statically. Its ESM entry
# looks for them relative to import.meta.url, which changes when bundled.
css=$(node -p 'require.resolve("css-tree", {paths:["./packages/dom-css"]})')
build_helper() {
./node_modules/.bin/esbuild "packages/mcp/$1.mjs" \
    --bundle --platform=node --format=esm --target=node22 --minify --define:STUDIO_BUNDLED_WORKER=true \
    --alias:css-tree="$css" --log-override:ignored-bare-import=silent \
    --banner:js='#!/usr/bin/env node
import { createRequire as nodeRequire } from "node:module"; const require = nodeRequire(import.meta.url);' \
    --outfile="$out/$2.mjs"
chmod 755 "$out/$2.mjs"
}
if [ "${2:-}" = organize ]; then
    build_helper ui-organize openpencil-organize
else
    build_helper session openpencil-worker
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
    SESSION_WORKER="$out/openpencil-worker.mjs" node --test packages/mcp/session.test.mjs
fi
