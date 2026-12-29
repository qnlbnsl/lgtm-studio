#!/bin/sh
# Run from a Studio-patched OpenPencil build with the session files in packages/mcp.
set -eu
out=${1:?Specify an output directory for the runner helper.}
mkdir -p "$out"
out=$(cd "$out" && pwd)
# The CommonJS entry includes css-tree's data tables statically. Its ESM entry
# looks for them relative to import.meta.url, which changes when bundled.
css=$(node -p 'require.resolve("css-tree", {paths:["./packages/dom-css"]})')
./node_modules/.bin/esbuild packages/mcp/session.mjs \
    --bundle --platform=node --format=esm --target=node22 --minify --define:STUDIO_BUNDLED_WORKER=true \
    --alias:css-tree="$css" --log-override:ignored-bare-import=silent \
    --banner:js='#!/usr/bin/env node
import { createRequire as nodeRequire } from "node:module"; const require = nodeRequire(import.meta.url);' \
    --outfile="$out/openpencil-worker.mjs"
chmod 755 "$out/openpencil-worker.mjs"
cp -R packages/core/assets "$out/"
cp packages/canvaskit/LICENSE "$out/CanvasKit-LICENSE"
cp packages/canvaskit/dist/THIRD-PARTY-NOTICES.md "$out/CanvasKit-NOTICES.md"
cp packages/canvaskit/dist/canvaskit.wasm packages/taffy/dist/taffy.wasm dist/THIRD-PARTY-NOTICES.md "$out/"
cp LICENSE "$out/OpenPencil-LICENSE"
cp packages/taffy/LICENSE "$out/Taffy-LICENSE"
SESSION_WORKER="$out/openpencil-worker.mjs" node --test packages/mcp/session.test.mjs
