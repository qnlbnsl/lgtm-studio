#!/usr/bin/env bash
# This suite builds the interface from a copy with decoy credentials and opens it in a browser.
set -u -o pipefail
export LC_ALL=C

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../../.." && pwd)
work=$(mktemp -d) || exit 1
snapshot=$work/checkout
dockerfile=src/client/packaging/interface.Dockerfile
export BUILDX_CONFIG=$work/buildx
built=0
passed=0
failed=0
trap 'rm -rf -- "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

check() {
    local name=$1
    if "$name"; then
        printf 'PASS [%s]\n' "$name"
        ((passed += 1))
    else
        printf 'FAIL [%s]\n' "$name"
        ((failed += 1))
    fi
}

marker() { od -An -N16 -tx1 /dev/urandom | tr -d ' \n'; }

build_interface() {
    mkdir "$snapshot" || return 1
    (cd "$root" && git ls-files -z | tar -c --ignore-failed-read --no-recursion --null -T - 2>/dev/null) |
        tar -xf - -C "$snapshot" || return 1
    # The decoys are always created inside the temporary copy.
    mkdir -p "$snapshot/deploy/.state" "$snapshot/src/client/ui/.cert" || return 1
    local path value
    for path in "deploy/.state/sentinel-$(marker)" deploy/.env src/client/ui/.cert/key.pem; do
        value=$(marker) && printf '%s\n' "$value" >>"$work/markers" && printf '%s\n' "$value" >"$snapshot/$path" || return 1
    done
    bash "$snapshot/src/client/packaging/interface.sh" "$work/web" >"$work/build.log" 2>&1
}

interface_base_is_pinned() {
    [[ $(awk 'toupper($1) == "FROM" { print $2, tolower($3), $4 }' "$root/$dockerfile") =~ \
        ^node:26\.13\.0-alpine@sha256:[0-9a-f]{64}\ as\ build$'\n'scratch ]]
}

interface_context_is_allow_listed() {
    diff -u <(sed -E '/^[[:space:]]*(#|$)/d' "$root/$dockerfile.dockerignore") - <<'ALLOW_LIST'
*
!package.json
!pnpm-lock.yaml
!pnpm-workspace.yaml
!tsconfig.base.json
!src/client/ui/**
!src/contracts/**
!src/mock-server/**
!src/server/internal/workflow/build-loop.json
!third_party/inter/**
!third_party/jetbrains-mono/**
!third_party/codemirror/**
**/node_modules
**/dist
**/.cert
ALLOW_LIST
}

interface_leaves_out_state() {
    ((built)) && [[ ! -e $work/web/src && ! -e $work/web/deploy ]] || return 1
    grep -raFf "$work/markers" "$work/web" >/dev/null
    [[ $? == 1 ]]
}

interface_refuses_an_existing_directory() {
    ((built)) && ! bash "$root/src/client/packaging/interface.sh" "$work/web" >/dev/null 2>&1
}

interface_calls_its_own_address() {
    ((built)) || return 1
    (cd "$root" && node - "$work/web") <<'NODE'
const assert = require('node:assert/strict');
const { createServer } = require('node:http');
const { readFileSync } = require('node:fs');
const { chromium, expect } = require('@playwright/test');

async function checkInterface() {
    const server = createServer((req, res) => {
        const { pathname } = new URL(req.url, 'http://studio.invalid');
        const type = { js: 'text/javascript', css: 'text/css', html: 'text/html' };
        if (req.method !== 'GET') return void req.socket.destroy();
        const file = pathname === '/' ? '/index.html' : pathname;
        try {
            const body = readFileSync(process.argv[2] + file);
            res.writeHead(200, { 'content-type': type[file.split('.').pop()] ?? 'application/octet-stream' }).end(body);
        } catch { missing.push(pathname); res.writeHead(404).end(); }
    });
    const missing = [];
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
    const site = new URL(`http://127.0.0.1:${server.address().port}/`);
    const getServer = new URL('/lgtm.v1.SessionService/GetServer', site).href;
    const browser = await chromium.launch();
    try {
        const page = await browser.newPage();
        let requestedOwnServer = false;
        page.on('request', request => {
            if (request.method() === 'POST' && request.url() === getServer) {
                requestedOwnServer = true;
            }
        });
        await page.goto(site.href, { timeout: 10_000 });
        const address = page.getByRole('textbox', { name: 'Server address' });
        const unavailable = page.getByRole('alert').filter({
            hasText: `No LGTM Studio server answers at ${site.host}.`,
        });
        await expect(unavailable.or(address)).toBeVisible({ timeout: 10_000 });
        assert.equal(await address.count(), 0, 'The interface asks for a server address.');
        assert.ok(requestedOwnServer, 'The interface never sent GetServer to its own origin.');
        await expect(unavailable).toBeVisible();
        assert.deepEqual(missing, [], 'The interface names a file it does not hold.');
    } finally {
        await browser.close();
        server.close();
        server.closeAllConnections();
    }
}

checkInterface().catch(error => {
    console.error(error.message);
    process.exitCode = 1;
});
NODE
}

check interface_base_is_pinned
check interface_context_is_allow_listed
if build_interface; then
    built=1
else
    printf '  The interface could not be built.\n' >&2
    tail -n 18 "$work/build.log" >&2
fi
check interface_leaves_out_state
check interface_refuses_an_existing_directory
check interface_calls_its_own_address
printf '%d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
