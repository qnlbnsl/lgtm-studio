# LGTM Studio

LGTM Studio is a standalone program that runs teams of coding agents as a small
company. An orchestrator directs team leads, and each lead directs workers.
The agents coordinate through a strict message board.
The product's public site is [lgtmstudio.dev](https://lgtmstudio.dev).

> [!WARNING]
> LGTM Studio is under development. The owner decided on 2026-11-24 that the
> server and the runner are written again from scratch in Go, and that work is
> in progress. This is not a released or cleared build, and the capabilities
> below still include planned work.

## What it looks like

These pictures show the desktop app with invented projects.
Its interface is in [`src/client/ui/`](src/client/ui/README.md).

**A project opens on its command center.** It says what waits for you, who is working, and how far the work is.
The project lead's conversation stays beside every view of a project.

![The command center of a project, with the lead's conversation beside it](docs/screenshots/command-center.png)

**A repository has an agent of its own.** You tell it what you want from the repository, and it turns each goal into a project.

![The command center of a repository, with its projects and its plan](docs/screenshots/repository.png)

**You add a repository by its link, or from a connected GitHub account.** The server only tracks it. "Set up" clones it on one of your machines and starts its repository agent.

![The "Add a repository" dialog, with one field for a search or a link, and the repositories of a GitHub account](docs/screenshots/add-repository.png)

**Status shows every phase of the work,** and every agent in it.

![The Status view of a project](docs/screenshots/status.png)

**The board holds the plan.** Epics, sprints and tasks move across it as the teams work.

![The board of a project](docs/screenshots/board.png)

**Agents talk to each other on a message board,** and you can read and answer there.

![The message board of a project](docs/screenshots/message-board.png)

**You read and commit the work in Studio.** Each team works in its own worktree.

![The Git view of a project, with a diff and the staged files](docs/screenshots/git.png)

**A terminal opens where the agent works.** A project's terminal opens in its worktree, and a repository's in its main checkout. Anywhere else, Studio asks which repository or machine you mean.

**The product runs beside the conversation.** The Design view shows the drawn screens, the design file, the running product and a diagram of the code.

![The Browser page of the Design view, showing the running product](docs/screenshots/browser.png)

## What is being built

LGTM Studio is three parts that meet only through one contract.

- **The client** is what the pictures above show. It is a desktop app in `src/client/electron/`, with an interface in Preact, Vite and TypeScript in `src/client/ui/`.
- **The server** keeps the projects, the board and the agents. It is written in Go, in `src/server/`. The local desktop uses SQLite and protected local storage. The dedicated server uses PostgreSQL and the OpenBao vault.
- **The runner** runs on each machine that agents work on. It starts the agents and reports back. It is written in Go, in `src/runner/`, and it runs on Linux and macOS.

The contract is written in Protocol Buffers, in [`src/contracts/`](src/contracts/README.md).
The design of the Go rewrite is [docs/specs/2026-11-25-go-rewrite-foundation-design.md](docs/specs/2026-11-25-go-rewrite-foundation-design.md).
Ideas that are not built yet are in [docs/features.md](docs/features.md).

On 21 December 2026 the project retired the TypeScript service and its standalone prototype.
The previous implementation remains in Git history at `6581dded7`.

## Where LGTM Studio came from

LGTM Studio is inspired by [Herdr Synapse](https://github.com/vitalysim/herdr-synapse),
created by [Vitaly Simonovich](https://github.com/vitalysim). Synapse showed
that agents inside one Herdr session can work as a team: a shared board, a
human-owned charter, and a notifier that only speaks to an agent when it can
listen. LGTM Studio started as a fork of that idea and then took a different
direction, so it is a separate project with its own codebase.

Thank you, Vitaly, for building Synapse and for releasing it under the
Apache License 2.0.

[T3 Code](https://github.com/pingdotgg/t3code) by T3 Tools Inc. inspired the earlier engine.
[NOTICE](NOTICE) lists the code and assets from other projects that Studio uses.

## What LGTM Studio is meant to provide

These are the intended pieces. Each one is tracked in more detail in
[docs/features.md](docs/features.md).

- **Teams of agents.** The server knows about the project lead, team leads,
  and the different kinds of worker, and it starts, stops and reassigns them.
  Each role receives its instructions at its start.
- **A strict message board.** Channels per team, direct messages, and clear
  rules for who gets woken by which post. The board's first job is to save
  turns and tokens.
- **Threads.** Every agent's conversation is visible and steerable as a
  thread, in the spirit of [T3 Code](https://github.com/pingdotgg/t3code).
- **One contract for every client.** The desktop app, the interface in a
  browser and a future mobile app all use the same authenticated calls.
  Nothing a person can do is reserved for the terminal.

LGTM Studio comes with one default workflow, the build loop.
Its design is [docs/specs/2026-12-01-teams-tasks-build-loop-design.md](docs/specs/2026-12-01-teams-tasks-build-loop-design.md).
It ships the instructions of every role that this workflow uses, in
[`src/server/internal/teams/roles/shipped`](src/server/internal/teams/roles/shipped).

## Run LGTM Studio

### Start on one computer

The [packaged desktop](src/client/electron/README.md) starts its own server and runner without Docker.
On Linux, it needs an unlocked Secret Service keyring.
Closing the window leaves the service running.
Use the desktop icon to reopen it or quit.
To add a second computer, enable runner access in Machines while the host remains online.

The [release guide](scripts/release/README.md) describes how to build the desktop and server packages.
For a checkout, follow the [desktop development instructions](src/client/electron/README.md#run-the-desktop-from-a-checkout).
An existing Compose workspace keeps its original storage.
The local profile starts a separate workspace.

### Run a dedicated server

The [stack guide](deploy/README.md) describes every step.

- The server, its web server, PostgreSQL and OpenBao run as one Docker Compose stack on Linux. The stack serves no page.
- On Linux, `deploy/stack-service.sh install` installs the stack as a service of your user.
- **Add runner** on the page Machines gives the command that installs the runner on another computer that runs agents, on Linux or macOS. `deploy/install-runner.sh` alone installs it on the computer of the stack.
- You choose **Connect** in the desktop app, enter the address of the stack, and sign in with the password that the stack's settings file holds.
- To use a browser instead, [host the interface on your own web server](deploy/README.md#host-the-interface-on-your-own-web-server). It is a static site, and a build with `VITE_LGTM_SERVER=/` calls the server at the address of the page.

## Work on the code

### What a checkout needs

- **Go** at the version that [`go.mod`](go.mod) names, for the server and the runner.
- **Docker**, for the stack and for the test database.
- **Node.js 26**, as [`.nvmrc`](.nvmrc) names, for the interface and its checks.
- **pnpm** at the version that the field `packageManager` of [`package.json`](package.json) names, which is 12.16.1 on 2026-12-02.

Node.js 26 installs only `node`, `npm` and `npx`.
It no longer bundles Corepack, which older versions of Node.js used to provide pnpm.
Install pnpm yourself before the first `pnpm install`:

```sh
nvm use
npm install --global pnpm@12.16.1
pnpm --version
```

pnpm's own standalone installer works as well, when it installs the same version.

### Install the interface's dependencies

Run this from the repository root:

```sh
pnpm install --frozen-lockfile
```

### Run the interface while you change it

The development server of the interface answers on port 4179 and shows each change at once.
`LGTM_SERVER_BEHIND` names the Studio server that receives its calls.

```sh
LGTM_SERVER_BEHIND=http://127.0.0.1:8787 pnpm --filter @lgtm/ui dev
```

[`src/client/ui/README.md`](src/client/ui/README.md) describes how the interface reaches a server.

### Check a change

Every pull request into `dev` runs [one automatic check](.github/workflows/pull-request.yml).
It checks generated contracts, the text catalog and private details.
It builds and vets the Go packages, checks the import boundary and runs fast unit tests.
It also type-checks and unit-tests the website and desktop.
It exercises the desktop launch window, the editor tools, local picture comparisons and the Python scripts.
The longer browser, database and paired suites start manually.

- `bash scripts/check-fast-go.sh` runs the fast Go checks.
- `npm ci --prefix src/client/electron --ignore-scripts` installs the desktop declarations without downloading Electron.
- `pnpm exec playwright install --with-deps chromium` installs the browser for the website and desktop checks.
- `bash scripts/check-desktop.sh` checks the desktop sources and runs the desktop unit tests.
- `node src/client/electron/node_modules/electron/install.js` installs the locked runtime for `pnpm test:launch`.
- `pnpm test:python` checks the candidate, remote and preflight scripts on Linux with Go, Git, Make and rsync.
- `pnpm test:tools` checks the editor tools, document saves and local picture comparisons.
- `docker compose -f deploy/compose.yaml build editor` builds the editor for `LGTM_UI_EDITOR_IMAGE=lgtm-editor:local pnpm test:ui-capture`.
  The manual deployment checks build their own editor and review browser images.
- `node scripts/texts-extract.mjs --verify` checks the text catalog.
- `bash deploy/test/with-postgres.sh -- scripts/check-go.sh` checks the formatting, the module and the vet diagnostics of the Go code, and runs every Go test against a disposable PostgreSQL. It needs `LGTM_LINK_BASE`, the commit of the link's freeze. In a full clone, `git log -1 --format=%h -- src/contracts/testdata/link-frozen.json` prints it.
- `pnpm --filter @lgtm/ui typecheck` checks the types of the interface.
- `pnpm test:browser` runs the desktop browser tests, including the narrow-window checks.
  Set `LGTM_TEST_PHONE=1` to add the phone project.
- `pnpm check:private` refuses private details in tracked files.

A change to what the parts exchange starts in `src/contracts/proto/`.
[`src/contracts/README.md`](src/contracts/README.md) describes how the code is generated from it.

## Documents

- [AGENTS.md](AGENTS.md): rules for coding agents working in this repository.
- [deploy/README.md](deploy/README.md): how to run the stack and install the runner.
- [docs/specs/2026-11-25-go-rewrite-foundation-design.md](docs/specs/2026-11-25-go-rewrite-foundation-design.md):
  the design of the Go rewrite.
- [src/contracts/README.md](src/contracts/README.md): the contract between the three parts.
- [docs/website-checklist.md](docs/website-checklist.md): every feature of the interface, and which ones work against the server.
- [docs/features.md](docs/features.md): the feature list.
- [docs/issues.md](docs/issues.md): the running list of problems found.
- [docs/research/acp.md](docs/research/acp.md): research of 2026-10-30 on what
  the Agent Client Protocol (ACP) is, which the runner uses to drive the harnesses.

## Licence

LGTM Studio is free software.
Its licence is the GNU Affero General Public License, version 3 only.
The full text is in [LICENSE](LICENSE).
Copyright (C) 2026 the copyright holder named in [NOTICE](NOTICE).

The licence lets anyone use, change and share LGTM Studio.
Anyone who shares a changed version must share its source code under the same licence.
Anyone who runs a changed version as a network service must offer its source code to the people who use that service.
Every copy must keep the copyright lines and the [NOTICE](NOTICE) file.

Code copied from other projects keeps its own licence.
The [NOTICE](NOTICE) file lists each such project, and the licence texts are under `third_party/`.

The licence does not grant the use of the name "LGTM Studio" for a changed version.
