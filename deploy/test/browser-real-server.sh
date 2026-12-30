#!/usr/bin/env bash
# Runs browser specs of the website against the real Go server (issue 1887).
#
#   bash deploy/test/browser-real-server.sh [spec ...]
#
# Without arguments it runs every spec in src/client/ui/e2e/real-server/. It builds the website with the server
# address "/", as the website image does, into a folder of its own. It then starts the test of deploy/test/realserver
# inside deploy/test/with-postgres.sh. For each spec, that test starts the server with a disposable PostgreSQL, a
# runner whose agents run the stand-in of src/server/integration/link/, and the website on the server's loopback address, and runs
# the spec with Playwright in a network namespace that holds only loopback. No real harness starts.
set -euo pipefail
umask 077

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
cd -- "$root"

specs=("$@")
if (( ${#specs[@]} == 0 )); then
    specs=(src/client/ui/e2e/real-server/*.spec.ts src/client/ui/e2e/real-server/views/rest-gap-views.spec.ts)
fi
for spec in "${specs[@]}"; do
    [[ -f $spec && $spec != *[[:space:]]* ]] || { printf 'No spec file at %s.\n' "$spec" >&2; exit 2; }
done

site=$(mktemp -d)
trap 'rm -rf -- "$site"' EXIT
VITE_LGTM_SERVER=/ pnpm --filter @lgtm/ui exec vite build --outDir "$site" --emptyOutDir --logLevel warn

LGTM_REAL_SERVER_SITE=$site LGTM_REAL_SERVER_SPECS="${specs[*]}" \
    bash deploy/test/with-postgres.sh -- \
    go test -count=1 -timeout 30m -v -run '^TestRealServerBrowser$' ./deploy/test/realserver
