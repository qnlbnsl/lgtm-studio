# LGTM Studio repository guide

This guide describes source commit `2139ad6c1bcdead627187890c3565d6d002661e3`.
The import that began on 2026-12-27 changed no product code and added `.lgtm/repository.md`, `design/import-interface.fig` and `src/frontend/mockups`.
The repository rules are in [AGENTS.md](../AGENTS.md).

This guide is not a complete map.
Reading reviewed entry points, manifests, contracts and test definitions.
Every part's internals are provisional.

## Path prefixes

`E:` is `src/client/electron/`, `U:` is `src/client/ui/`, and `T:` is `deploy/test/`.
`R:` is `src/runner/internal/`, `S:` is `src/server/internal/`, and `L:` is `src/server/integration/link/`.
Bare `.yml` names are in `.github/workflows`.

## The four parts of the product

| Part | Purpose | Entry points | Supporting paths
|---|---|---|---|
| Server | Holds state and answers clients. | `src/server/cmd/lgtm-server` | `S:`, `src/server/modeldefaults`, `deploy`
| Runner | Runs agents on a machine. | `src/runner/cmd/lgtm-runner` | `R:`, `src/runner/windows-worker`, `deploy/install-runner.sh`
| Website | The Preact, Vite and TypeScript interface. | `U:index.html`, `U:src/main.ts`, `U:src/app.tsx` | `U:assets`, `third_party`
| Desktop | Shows the website; can host a server and runner. | `E:main.mjs` | `src/client/packaging`, `scripts/release`

`AGENTS.md` names three parts and omits the desktop.
`release.yml` releases all four together.

### How the parts relate

Under `src/contracts/proto/lgtm`, the website calls the server through `v1`, the runner uses `link/v1` to the server and `keeper/v1` to its keeper process, and a voice add-on uses `voice/v1`.
The desktop ships the built website, which a Studio server does not serve.
A dedicated server uses PostgreSQL and the OpenBao vault, and the local desktop uses SQLite and the system key store.
[The deployment modes](../docs/modes.md) say where the server and runners live.

### Other supporting paths

`src/contracts` holds the contracts, `src/internal` shared Go packages, `scripts` helpers, and `design` rules and drawings.
`deploy/editor`, `deploy/openpencil-tools` and `deploy/review-browser` belong to the stack.
The runner embeds part of `tools/ui-capture` (`tools/ui-capture/embed.go`).
`skills/reverse-fig` works alone, with no product use found.
The `testdata` folders, `T:`, `.plans`, `design/builds`, `docs/specs/2026-12-20-import-wizard/mockups` and `third_party` are not products.

## Workspaces, tools and supported systems

| Workspace | Tools and versions | Manifest and lockfile (an npm folder holds `package.json`, `package-lock.json`) | Services | Supported systems
|---|---|---|---|---|
| Go module at the root | Go 1.26.0, toolchain 1.26.11 | `go.mod`, `go.sum` | Server storage as above; tests need PostgreSQL in Docker. | Server: Linux amd64. Runner: Linux amd64 and arm64, macOS arm64. The desktop carries both.
| pnpm workspace: root, `src/contracts`, `U:` | Node.js `>=26.13 <27`, pnpm 12.16.1, Buf 1.75.0, Playwright 1.64.1 | Each one's `package.json`; `pnpm-workspace.yaml`, `pnpm-lock.yaml` | A Studio server; `openssl` for development; Chromium for browser tests. | None declared; workflows use Ubuntu.
| Desktop (npm) | Electron 45.4.1 | `E:` | `secret-tool` and a keyring on Linux | Linux amd64 (Debian package), macOS arm64, Windows amd64
| Review browser (npm) | playwright-core 1.63.0 in a Playwright image | `deploy/review-browser` | Docker | Linux container
| Reverse Fig (npm) | Node.js `>=22`, OpenPencil command line 0.16.0, Playwright 1.64.1 | `skills/reverse-fig` | A running interface and a browser | None declared

`.nvmrc` says only 26.
`src/*` in `pnpm-workspace.yaml` matches only `src/contracts`.
The Docker stack needs Linux, Docker Engine 28 and Compose 5.5 or newer.
A Windows desktop runs its runner on Windows Subsystem for Linux 2 (WSL 2).
See `deploy/server-setup.md`, `scripts/release/README.md` and `src/server/local-runtime.md`.

## Setup, build and start commands

Each command is only observed, except the last, which was executed.

| Command or step | Defined in
|---|---|
| `go mod download`, `pnpm exec playwright install chromium` | `.lgtm/tests.json`
| `pnpm --filter @lgtm/ui... install --frozen-lockfile` | `website.yml`
| `npm ci --prefix src/client/electron --ignore-scripts`, then Electron's install step | `pull-request.yml`
| `npm ci --ignore-scripts` for the review browser | its `Dockerfile`
| `go build ./src/...` | `scripts/check-fast-go.sh`
| `pnpm --filter @lgtm/api generate`, `pnpm --filter @lgtm/ui build` | each package's `package.json`
| `bash scripts/release/build.sh <version> <target> <folder>` | `scripts/release/README.md`
| `deploy/package-server.sh <version> <revision> <archive>`, `deploy/stack-service.sh install` | `deploy/README.md`
| `LGTM_SERVER_BEHIND=<server> pnpm --filter @lgtm/ui dev` | its README
| `npm start` in `E:` | its `package.json`
| `lgtm-server` | `src/server/local-runtime.md`
| `lgtm-runner join <address> <token>`, then `lgtm-runner run` | `T:README.md`
| `scripts/candidate start` | `docs/candidate.md`
| `deploy/up.sh` | the script
| `bash deploy/stage-desktop.sh <folder> <server tag> <editor tag> <interface folder>` | `E:README.md`
| `init`, then `start --confirm`, of the released copy of `deploy/server.sh` | `deploy/server-setup.md`
| `node scripts/check-private.mjs` | `package.json`

`deploy/stack-service.sh` and `deploy/install-runner.sh` change real installations, so they are not checks.

## Test commands

All are only observed and **not run in this import**.
An empty area repeats the one above.
Bare script names in deploy rows and below are in `T:`.

| Area | Command | Defined in
|---|---|---|
| deploy | `package-server.sh` | `deploy/README.md`
| | `node --test browser.test.mjs scheduling.test.mjs` in the review browser image; `installer.sh`, `install-act.sh`, `stack-web.sh --model`, `stack-up-overrides.sh`, `website-start-test.sh`, `test-ports-test.sh`, `restore-policy.sh` | `deploy-checks.yml`
| | `server-image.sh --context-only` | `pull-request.yml`
| | `checks.sh`, `sprint4-fixture-test.sh`, `sprint4-fixture-review-test.sh`, `sprint4-compose.sh` | `T:README.md`
| | `checks-s4.sh`, `checks-s5.sh`, `checks-s5-guide-test.sh` | `README-s4.md`, `README-s5.md`
| | `node --test T:candidate.test.mjs` (no caller was found), `node T:listener-controls-test.mjs`, `bash T:proof/proof.test.sh` (Docker), `node T:desktop-registry-signin.mjs` (opens a provider login), `checks-s5-assertions-test.sh`, `deploy/editor/tests/prototype-links.sh <editor image>`; `sprint4-certificate.sh`, `sprint4-supervisor.sh`, `sprint4-upgrade.sh`: `--assertions` (offline), or `LGTM_SPRINT4_LIVE=1` and `<commit>` (installed, disposable host only) | the files
| deploy, scripts | `pnpm test:tools`, `pnpm test:python` | `package.json`
| | `scripts/check-go.sh` (all Go checks, `deploy` too) | the script
| scripts | `node --test scripts/release/*.test.mjs`, `server.test.sh`, `worker.test.sh` and `installer.test.ps1` (Windows) there, `scripts/test-ci-shell.sh` | `release.yml`
| | `node --test scripts/texts-extract.test.mjs`, `node scripts/texts-extract.mjs --verify`, `bash scripts/check-fast-go.sh` | `pull-request.yml`
| | `bash scripts/real-program-check/run.sh`; probes of real programs, `scripts/preflight/*.sh`; `electron scripts/release/browser-smoke.mjs` | its README, the headers
| src/client | `npm run check` in `E:` | its `package.json`
| | `pnpm typecheck`, `pnpm test`, `pnpm test:browser`, `pnpm test:launch` | `package.json`, `vitest.config.ts`, `U:playwright.config.ts`
| | `T:browser-real-server.sh`, `bash scripts/check-desktop.sh`, `bash src/client/packaging/interface.test.sh` (no caller was found) | the scripts
| | In `E:`: `electron acceptance/browser-forward.mjs`, `electron acceptance/browser.mjs` (also `service-logs.mjs`, `loopback.mjs`), `xvfb-run node acceptance/installations.mjs <built interface>`; `T:desktop-real.sh` runs `real-server.mjs` | its README, file headers; `browser-forward.mjs` has none
| src/contracts | `pnpm --filter @lgtm/api test`, `pnpm --filter @lgtm/api check` (lint, generation and tests) | its `package.json`
| src/internal | `go test ./src/internal/...` | `scripts/check-fast-go.sh`
| src/runner | `bash scripts/go-test-pool.sh -p 4 -race ./src/runner/... ./src/runner/runnertest/testdata/scripted-agent` | `runner-tests.yml`
| src/server | Given below | `server-tests.yml`, `paired-tests.yml`
| tools | `LGTM_UI_EDITOR_IMAGE=<image> pnpm test:ui-capture`, and `tools/ui-capture/compare-local.test.mjs` in `pnpm test:tools` | `package.json`

### Server and paired commands

```sh
# Server (server-tests.yml).
bash deploy/test/with-postgres.sh -- bash scripts/go-test-pool.sh -p 4 -race ./src/server/cmd/... ./src/server/internal/... ./src/server/modeldefaults ./src/server/servertest -- -test.timeout=600s

# Paired (paired-tests.yml). The full run needs bubblewrap, act and:
pnpm --filter lgtm-studio --filter @lgtm/ui... install --frozen-lockfile
pnpm exec playwright install chromium
VITE_LGTM_SERVER=/ pnpm --filter @lgtm/ui build
export LGTM_TEST_POOL_SITE=<absolute path of the website build output>

# Full run
bash deploy/test/with-postgres.sh -- bash scripts/go-test-pool.sh -p 4 -race ./src/server/integration/link/... -- -test.timeout=30m

# Or the link run only
bash deploy/test/with-postgres.sh -- go test -race -count=1 -timeout=10m -run '^(TestWorkflowCompatibilityAcrossTheLink|TestActionDispatchDescriptionCrossesTheRunnerLink|TestStageTwoRestF[1-5].*)$' ./src/server/integration/link
```

Other `T:` scripts, run as their headers say:
`desktop-*.sh`, `editor-*.sh`, `installer-*.sh`, `stack-*.sh`, `vault-*.sh`, `web-*.sh`, `link-stream.sh`, `postgres.sh`, `seal.sh`, `smtp-policy.sh`, `website-startup-live.sh`, `ui-import.sh` and `runner-unit-keeps-keepers.sh`.
Helpers are `sprint4-fixture.sh`, `test-ports.sh`, `mutate-feed-lock.sh` and `*testlib.sh`.
Some change user services, so read one first.

`pnpm check` joins the privacy and type checks, `pnpm test` and `pnpm test:browser`; `make remote-check` runs it remotely (`Makefile`).

## What `.lgtm/tests.json` covers and misses

| Suite | What it runs | What it misses
|---|---|---|
| `go` | `./...` and the scripted agent, with the race detector and PostgreSQL | Shell, Node.js and Python checks
| `web` | `pnpm test`: the contract's Node.js tests, two of them for the desktop, and Vitest for `U:test` | Other desktop tests, the launch test, type checks and contract generation
| `browser` | The website's Playwright specs against fixture servers | Real server specs, and the phone project unless `LGTM_TEST_PHONE` is 1

- No suite runs `pnpm test:tools`, `test:python`, `test:ui-capture`, or release, review browser or deployment checks.
- The `go` suite names Go, Git and PostgreSQL, but not a C compiler, `act`, Node.js, Chromium, interface packages or Linux isolation.
- Its `*.go` path reaches every folder's Go files (`R:testrun/changed.go`), but misses the embedded JavaScript of `tools/ui-capture`.
- Its macOS pass is unverified, and some tests skip there.
- The `web` paths omit `E:`, whose tests `pnpm test` partly runs.

## Prerequisites and skips that can hide tests

| A test skips when | File
|---|---|
| `LGTM_TEST_POSTGRES` unset | `S:store/storetest/postgres.go`, `L:fixture_test.go`
| No `act` 0.2.82 | `R:actions/run_test.go`
| No bubblewrap or user namespaces | `R:sandbox/probe_test.go`, `R:agents/sandbox_launch_test.go`, `R:testrun/isolation_test.go`, `L:isolation_fixture_test.go`
| No systemd user session | `L:testing_runner_test.go`, `R:sandbox/limits_linux_test.go`
| No Node.js or Playwright | `R:serve/ui_capture_test.go`, `S:testdefinition/fixture_test.go`
| No website packages | `L:preview_role_linux_test.go`
| No PostgreSQL image or program | `R:testrun/postgres_test.go`
| No trusted `pasta` | `R:sandbox/network_linux_test.go`
| `LGTM_UI_BROWSER_TEST` not 1 | `R:serve/ui_capture_test.go`
| `LGTM_TEST_CURSOR_LIVE` unset (real model calls) | `R:agents/profile_cursor_live_test.go`
| `LGTM_TEST_INSTALLED_TOOLS` not 1 | `R:agents/installed_proof_test.go`
| `LGTM_TEST_OPENCODE_ARCHIVE` unset | `L:opencode_test.go`, `L:opencode_repair_test.go`
| `LGTM_TEST_REVIEW_BROWSER` unset | `S:mockups/review_browser_test.go`
| `LGTM_UI_TEST_EDITOR` unset | `L:ui_import_fixture_test.go`
| `LGTM_SPRINT4_LIVE` not 1, except with `--assertions` | `sprint4-certificate.sh`, `sprint4-supervisor.sh`, `sprint4-upgrade.sh` in `T:`
| `LGTM_INSTALL_LIVE` not 1 (it exits 2) | `T:installer-live.sh`
| `LGTM_ARCHITECTURE_STUDIO` not 1 | `T:architecture/studio_test.go`
| Its wrapper script did not start it | `T:realserver/realserver_test.go`
| Not Linux x64, or no `dpkg-deb` | `release.test.mjs`, `desktop.test.mjs` in `scripts/release`
| The browser project is wrong for it | specs in `U:e2e`

Other skips exist.

## Gaps and mistakes in existing files

- No command was found for the tests in `L:testdata/stand-in`.
- `docs/remote-checks.md` names `live-check` and `live-check:web`, which are not package scripts.
- Pull requests go to the base branch `feat/agents-and-workflows-as-data`, but `pull-request.yml` covers only `dev`.
- `scripts/check-go.sh` fails at its end without `LGTM_LINK_BASE` (the link freeze commit).

## The design reference

The code in `U:` is the design reference, and `design/DESIGN.md` holds its rules.
The live colours are in `U:src/css/tokens.css`.
The import draws in `design/import-interface.fig`, which began as a copy of the original, `design/lgtm.fig`.

Stale design files:

- `design/tokens.css` holds older colours.
- `design/README.md` and `design/DESIGN.md` describe sample data, although sample mode was removed on 2026-12-23 (commit `d7c96be17`).
- `tools/ui-capture/run.mjs` clicks "Use sample data" unless `UIC_NO_SAMPLE` is set.

Discovery counted 73 screens: 8 start, 11 global, 14 settings, 4 repository, 23 project, 4 shared, 9 design (unverified).
The desktop tray menu and native dialogs are not captured.

## The sample preview, screen counts and gaps

`node src/frontend/mockups/serve.mjs --port <port>` served the saved pages locally without packages.
Open `/shared-app-shell.html`.
The unchanged website runs on invented records without a Studio server.
After a source change, rebuild with `node src/frontend/mockups/host/build.mjs` and the packages of `U:`.
The preview teams ran this build.
See `src/frontend/mockups/README.md` for the records, pages and limits.
A corner of the page names calls without sample answers.

The sample record covers 86 screens.
`design/import-interface.fig` has 1,026 screen and shared component states with 1,181 links.
Three start links work only in the saved pages.
The drawing shows the top 1280 by 800 pixels.
Some controls, maps and editors are pictures.
It omits the tray menu, native dialogs and the phone layout of the workflow sheet.

The comparison found differences in 126 states.
On 2026-12-28 the owner accepted differences of about one pixel in 104 states as known limits.
`src/frontend/mockups/captures/` lists these in `*-open-pages.json` and `shared-open-failures.json`.
The review classified 136 regions in 22 other component states as false positives.
The same folder lists those states separately in `shared-component-differences.json`.

## The owner's scope for this import, recorded on 2026-12-27

The user interface is Now for `src/client`, and previews are prepared when needed.
Tests are Now for the eight areas of the test table.
No test suite is selected to run, and no requirement beyond Extras was approved.

### Machine capabilities that deferred work needs

| Deferred work | Capabilities
|---|---|
| Go and Actions tests | Go, a C compiler, Linux command line tools, Docker with PostgreSQL, `act`
| Isolation tests | Linux user namespaces, bubblewrap, `pasta`, systemd
| Browser tests | Chromium, permission to create a network namespace
| Stack checks | Linux, Docker Compose, `jq`, Python 3, `ip`; Sprint 4 installed checks need a disposable systemd user and journal
| Desktop checks | Electron, a display, macOS and Windows (WSL 2) machines
| Live program checks | The pinned programs, provider accounts
| Releases | Linux, macOS and Windows runners, signing certificates
| Sample previews | Node.js, pnpm, the packages of `U:` and Chromium
