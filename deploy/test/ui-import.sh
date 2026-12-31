#!/usr/bin/env bash
# Run from the repository root. Use only the prebuilt editor and the workspace browser runtime.
set -euo pipefail
umask 077
scratch=$(mktemp -d)
name=lgtm-ui-import-${scratch##*.}
editor= browser= network=
cleanup() {
    local status=$?
    trap - EXIT
    trap '' INT TERM
    if [[ $browser ]]; then
        kill "$browser" 2>/dev/null || true
        wait "$browser" || true
    fi
    if [[ $editor ]]; then docker rm -fv "$editor" >/dev/null || status=1; fi
    if [[ $network ]]; then docker network rm "$network" >/dev/null || status=1; fi
    rm -rf -- "$scratch"
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

export LGTM_UI_NODE_MODULES="$PWD/node_modules"
# The review service fetches a keyed frame from the loopback-only test server.
# Use Playwright's default headless shell, as the deployed review service does.
# Forcing the full Chrome executable can put the sandboxed frame in a separate
# process, where page coverage cannot see the module. Keep the sandbox enabled.
mkdir "$scratch/node_modules"
core=$(node -p 'const req = require("node:module").createRequire;
  const test = req(require.resolve("@playwright/test"));
  require("node:path").dirname(req(test.resolve("playwright")).resolve("playwright-core/package.json"))')
ln -s "$core" "$scratch/node_modules/playwright-core"
cp deploy/review-browser/scheduling.mjs "$scratch/"
sed -e 's/\.listen(8090,/.listen(0,/' \
    -e 's/chromium.launch({ timeout:/chromium.launch({ chromiumSandbox: true, timeout:/' \
    deploy/review-browser/browser.mjs > "$scratch/browser.mjs"
grep -Fq "chromium.launch({ chromiumSandbox: true," "$scratch/browser.mjs" || {
    echo "The review browser test must launch Chromium with the sandbox enabled." >&2
    exit 1
}
echo "server.once('listening', () => console.log(server.address().port))" >> "$scratch/browser.mjs"
STUDIO_BROWSER_BIND=127.0.0.1 STUDIO_FRAME_HOST=127.0.0.1 node "$scratch/browser.mjs" > "$scratch/port" &
browser=$!
network=$(docker network create "$name")
editor=$(docker create --pull never --name "$name-editor" --network "$network" \
    --read-only --tmpfs /tmp --user 10004:10004 -p 127.0.0.1::8081 "${LGTM_UI_EDITOR_IMAGE:-lgtm-editor:editorfix}")
docker start "$editor" >/dev/null
export LGTM_UI_TEST_EDITOR="$editor"
binding=$(docker port "$editor" 8081/tcp)
[[ $binding =~ ^127\.0\.0\.1:[0-9]+$ ]]
export LGTM_OPENPENCIL_TOOLS_URL="http://$binding"
curl -fsS --retry 12 --retry-all-errors --retry-delay 1 --max-time 5 "$LGTM_OPENPENCIL_TOOLS_URL/health" >/dev/null
for n in {1..100}; do
    [[ -s "$scratch/port" ]] && break
    kill -0 "$browser"
    sleep 0.05
done
read -r port < "$scratch/port"
[[ $port =~ ^[0-9]+$ ]]
export LGTM_REVIEW_BROWSER_URL="http://127.0.0.1:$port"
curl -fsS --max-time 10 "$LGTM_REVIEW_BROWSER_URL/ready" || {
    echo 'The bundled Chromium could not start with its sandbox enabled.' >&2
    exit 1
}
export LGTM_TEST_REVIEW_BROWSER="${LGTM_REVIEW_BROWSER_URL:?Missing review browser address}"
bash deploy/test/with-postgres.sh --network "$network" -- \
    go test -v -count=1 -timeout 8m -run '^(TestUIImportBuilderPreviews|TestUIImportEndToEnd|TestReviewBrowser|TestReviewBrowserLive)$' ./src/server/integration/link ./src/server/internal/mockups
