#!/bin/sh
# Starts the throwaway OpenPencil container used by run.mjs and check.mjs.
# The page loads Inter 4.001, while OpenPencil bundles Inter 4.00, so the page's own font file is mounted over the bundled one.
# Usage: UIC_OUT=out-live/rN ./start-op.sh      Stop with: docker rm -f uicap-op
set -e
cd "$(dirname "$0")"
mkdir -p "${UIC_OUT:-out}"; chmod -R a+rwX "${UIC_OUT:-out}"
docker rm -f "${UIC_CONTAINER:-uicap-op}" >/dev/null 2>&1 || true
docker run -d --name "${UIC_CONTAINER:-uicap-op}" --entrypoint sleep \
  -v "$PWD/${UIC_OUT:-out}:/work" \
  -v "$PWD/../../third_party/inter/InterVariable-latin.woff2:/src/packages/core/assets/InterVariable.ttf:ro" \
  lgtm-editor:lgtm-stack infinity
