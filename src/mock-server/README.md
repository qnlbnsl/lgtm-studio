# The mock server

This folder holds a server with sample data. It answers the contract in `src/contracts/`.
The website is built against it, so the real server can be written later, in Go, against the same contract.
Nothing here is meant to be copied into the real server.

## How to run it

Run `pnpm --filter @lgtm/mock-server dev`. It answers at `http://127.0.0.1:4180` and starts again when a file changes.
Its data lives in memory, so a restart brings the sample back.

| Variable | Meaning | When not set |
|---|---|---|
| `LGTM_MOCK_PORT` | The port | 4180 |
| `LGTM_MOCK_HOST` | The address to listen on | `127.0.0.1` |
| `LGTM_WEB_PASSWORD` | The password to sign in with | Any password except `wrong` |
| `LGTM_WEBSITE_ORIGIN` | More origins a website may call from, separated by commas | None |
| `LGTM_MOCK_MAP` | A `floorplan` folder whose map the Architecture page shows | A placeholder page |
| `LGTM_MOCK_DATA` | Set to `worst` for the workflow layout stress data | The usual sample |

## What is here

- `src/engine.ts` holds the data and answers the calls. It uses no file, no network and no Node API.
- `src/sample.ts` holds the sample records.
- `src/onboarding.ts` answers the calls of the guided first run: folder scans, the folder tree of a clone, and the GitHub sign-in.
- `src/workflows.ts` answers every workflow service call and keeps the overrides and their last 20 versions in memory.
- `src/serve.ts` puts the engine behind a network port.

The website can also run the engine inside its own page. The address `sample` does that.

## What the sample makes up

- The Workflows page has LGTM Studio's build loop, this server's override with four versions, billing-api's own loop with one problem, and a broken override file for atlas-docs.
- A token made on the Machines page is used about three seconds later by a machine named `mini.lan`.
- An approved machine is online about three seconds after that.
- A machine that is asked to reconnect is online after a moment.
- The project `console` has a codebase map from the start. Another project gets one about five seconds after "Draw the architecture".
- A scan of `~/studio-test` finds three repositories, and `lgtm-studio` is already in Studio. A scan of `~/code` finds three more. `~/Documents` holds no repository, and any other folder is not on the machine.
- A GitHub sign-in shows the code `WDJB-MJHT` and is signed in as `mayaokafor` after two polls of one second. The person then reaches the accounts `mayaokafor` and `acme`.
- Every project has two previews: "Website", which runs, and "Phone app", which is stopped. A stopped preview runs about three seconds after "Run". No command runs: every preview shows one small sample page. A preview that is added or changed is kept until the server stops.

## The workflow samples

The shipped workflow is imported directly from the Go server's `build-loop.json`.
The usual sample counts only active projects.
Four projects use the server's override, including the project whose atlas-docs file is broken.
One project uses the Payments loop.
The shipped workflow has no projects.
The broken file has an empty name in the list, because the contract has no validity field.
Reading that file returns a failed precondition.
Payments loop version 2 deliberately contains one gate outside its scope.
Version 1 is valid.

For the in-page address `sample`, put `?data=worst` before the hash in the website address.
The engine reads that query when it is created.
For a separate mock server, set `LGTM_MOCK_DATA=worst` before starting it.
A separate server cannot read the website's query string.
Tests and other callers can pass `worst: true` to `createEngine`.
The stress sample has 60 repository overrides and 20 versions per override.
Its large workflow has 14 phases, 32 blocks in one phase, 40 moves, and instructions on both sides of the 24-kibibyte limit.
The example phase name in the brief is padded to 82 characters.

All workflow state is private to one engine.
Changing the service folder selects a separate history and preserves the previous folder's history.
The mock checks folder syntax and stale folder choices without touching the filesystem.
It does not model filesystem permissions, offline machines, or request-key replay receipts.

Run `pnpm --filter @lgtm/mock-server test` for the workflow service tests.

## The sample map

The Architecture page of the Design view shows a page that [Floorplan](https://github.com/haydenschmitty/floorplan) built.
No such page is in this repository, and no Floorplan code is copied here.
Name a `floorplan` folder of any checkout with `LGTM_MOCK_MAP`, and the mock server reads its `index.html` and `graph.json`.
With no folder, the Architecture page shows a small placeholder page.
