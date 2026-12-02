---
topic: go-rewrite
kind: epic
status: active
parked: false
ship_branch: master
updated: 2026-12-01
---

# LGTM Studio runs on a Go server and a Go client

## Outcome

The website in `src/frontend/` is served by a server written in Go.
The server keeps its state in PostgreSQL.
A client written in Go runs on each machine and runs the agents there.
The old TypeScript engine in `packages/` is removed.

The design is [docs/specs/2026-11-25-go-rewrite-foundation-design.md](../../../docs/specs/2026-11-25-go-rewrite-foundation-design.md).
The owner approved it on 2026-11-25.

## Done when

The epic is shipped when every screen of the website reads from the Go server, and `packages/` is gone.

The four sprints planned here reach a first stop on the way.
At that stop the 13 checks in the design's section "How wave 1 is proven done" pass on a clean machine.
In short:

- One command starts the stack, and the website opens at the loopback address.
- The owner signs in with the password.
- A machine that ran `lgtm-client join` appears on the Machines page, and it shows as online after approval.
- The stack, the server and the client each come back by themselves after a restart.

## How the build loop is applied

The owner decided on 2026-11-25 that this build follows the build loop in [docs/specs/2026-11-05-build-loop-design.md](../../../docs/specs/2026-11-05-build-loop-design.md).
LGTM Studio cannot run the loop yet, so the orchestrator runs it by hand.
The orchestrator is the planning session that wrote this file.

| Phase of the loop | What it is for this build | State |
|---|---|---|
| 1 Define | The design document is the end-result page. The map in `floorplan/` is its mockup. | Done. The owner approved on 2026-11-25. |
| 2 Design and teams | This file, and one brief for each plan. | Done. The owner confirmed the sprints and teams on 2026-11-26. |
| 3 Plan | The planner of each team turns its brief into a full plan. Reviewers attack it in rounds. The orchestrator then compares the plans. | Started on 2026-11-26. |
| 4 Build | For each work item, one agent writes the tests first and another writes the code. | Not started. |
| 5 Verify | The whole sprint is installed and every test runs on the merged work. | Not started. |
| 6 Review | Reviewers from another vendor read the merged code in slices. | Not started. |
| 7 Hand over | The sprint reaches `master` through a pull request. The owner tries the product. | Not started. |
| 8 Keep running | A full run each night. | Not set up for this build. |

Phases 2 to 7 repeat for each sprint.

### What phase 2 found at the starting commit

The loop starts a sprint only from a commit that passed a full run.
The starting commit is `e183b61f`.
These checks passed on it on 2026-11-25:

- `pnpm --filter ./src/contracts check`
- `pnpm --filter ./src/frontend typecheck`
- `pnpm --filter ./src/frontend build`
- `pnpm --filter ./src/mock-server typecheck`
- `node scripts/check-private.mjs`

The test suite of the old engine was not run, because the rewrite does not edit `packages/`.
No Go code exists yet, so no Go test exists.

### The rules of the loop that this build keeps

- **Tests first.** A test writer writes the tests of a work item from the design, before any code. The tests must fail on their assertion. They are then frozen, and the builder may not change them.
- **Another vendor writes the tests.** The test writer never runs on the model that builds.
- **Risky tests are proven.** For a work item that touches sign-in, keys or ordering, a reviewer breaks the code on a temporary branch. The tests must then fail.
- **One writer for each set of files.** Two builders never edit the same file at the same time.
- **A merge needs a passing report.** A lead merges a work item only when its checks passed on that exact commit.
- **A check that needs two teams' work is a gate of the sprint.** A work item is gated on its own tests. A check of the design that needs the server's program and the stack running together is run by the orchestrator once both teams' items are in the branch, and the sprint is not done before it passes.
- **Reviewers return findings, never edits.** No vendor reviews its own code.
- **Findings are tied to statements.** A statement is a row of the design's decisions table (D1 to D23), one of its rules (R1 to R11), or one of its checks (C1 to C13), counted in the order of commit `e183b61f`. A minor finding is 1 point, a major one is 3, and a blocker is 9.
- **A stuck statement goes to the owner.** A statement is stuck when it has at least 12 points and 30% of the points of one round, or when it drew a major or a blocker in three rounds.
- **Review rounds are limited.** Rounds 1 to 3 are full reviews. Round 4 runs only for blockers and majors. The owner approves each round after the fourth.
- **An evaluation round follows each phase step.** It grades the work and records which model did it. It never holds up the next step.

### Who does what

The owner decided on 2026-11-25 that builds and reviews use a mix of Codex and Claude, and that Cursor with Grok takes part as well.

| Seat | Who takes it |
|---|---|
| Orchestrator | The planning session, on Claude. |
| Planner of a plan | Claude and Codex in turn, plan by plan. |
| Reviewers of a plan | The vendor that did not write it, on the four lenses. One more seat on the logic lens goes to the vendor that wrote it. Grok joins the logic lens. |
| Test writer | The vendor that does not build the work item. |
| Builder | Claude and Codex in turn, work item by work item. |
| Reviewers of the code | The vendor that did not build it. Grok reads beside it. |

Whether Grok also builds is the orchestrator's reading, not a decision.
The reading is that Grok builds only work items of low size that have frozen tests.
The model sheet of the owner's toolkit picks the model and the effort of each seat at launch.

## The sprints

The design names four build waves.
Waves 0 and 1 are cut here into four sprints, so that each sprint ends with something a person can observe.
Cutting wave 1 into three sprints was the orchestrator's choice. The owner confirmed it on 2026-11-26.

| Sprint | What a person can observe at its end | Teams that work in it |
|---|---|---|
| 0. The contract | Go code is generated from the contract, and `go build ./...` passes. The link between a server and a machine is written down as a contract. | Contract |
| 1. Each part stands alone | The server's database layer passes its tests against a real PostgreSQL. The client makes its key and reads its machine. The stack starts PostgreSQL and the vault, and the vault opens again by itself after a restart. | Server, Client, Stack |
| 2. The owner signs in | One command starts the stack. The website opens, and the owner signs in against the Go server. | Server, Stack |
| 3. A machine joins | A machine joins with a token, the owner approves it, and it stays connected through restarts. All 13 checks pass. | Server, Client, Stack |

Wave 2 begins with running an agent. Its design is [docs/specs/2026-11-27-running-an-agent-design.md](../../../docs/specs/2026-11-27-running-an-agent-design.md).
The owner approved it on 2026-11-27, and decided that this unit is cut into sprints of slowly rising difficulty.

| Sprint | What a person can observe at its end | Teams that work in it |
|---|---|---|
| 4. A repository on a machine | The owner adds a repository on a machine from the website. With the real server, the website shows no sample project. | Contract, Server, Client, Website, Stack |
| 5. The first agent | "New project" starts a project lead on Claude Code. The lead's column shows a real agent that answers. | Contract, Server, Client, Website, Stack |
| 6. Resume an interrupted day | The owner stops a lead in the middle of its work, presses "Resume", and the lead carries on in the same conversation. A message sent while the lead works changes what it does. | Contract, Server, Client, Website, Stack |
| 7. A lead runs its own team | A lead starts a builder and a reviewer with LGTM Studio's own tools. Both appear under the project with their own threads, and the lead hears when they finish. | Contract, Server, Client, Website, Stack |
| 8. Codex | An agent runs on Codex. | Not designed yet |
| 9. Several workers at once | Two workers of one lead build at once, each in its own worktree on its own branch, and a finished clean worktree is removed. An agent that a client restart ended is named to the owner on the bell and to its lead after its resume. A kill of the client's whole process group no longer stops the machine from reconnecting. | Contract, Server, Client, Website, Stack |
| 10. The everyday service | The owner builds LGTM Studio from inside LGTM Studio on the Go server and client. One command installs or updates the stack and the client of the computer, and a backup is taken every night. The owner approves an installed machine on the Machines page, reaches the website from a phone through a proxy, and chooses the lead's permission level. An agent commits, tests and pushes this repository from its worktree. | Server, Client, Website, Stack |

The owner reordered sprints 6 to 10 on 2026-11-30, by what is needed to build LGTM Studio from inside LGTM Studio.
Sprints 6 and 7 share link revision 4 and are built side by side. Their sections in that design name the work items, the files each item may edit, and the few items that wait for another.
The owner decided on the same day that these items are built straight from the design, without separate plans or plan reviews, and with one review by the other vendor.
Sprints 8 to 10 each get a section in that design before they are built. Sprint 9's section, "Sprint 9: several workers at once", was written on 2026-12-01 and names seven work items.
Sprint 10's section, "Sprint 10: the everyday service", was written on 2026-12-01. It names eight work items and no contract change, and its list "After the move" places the remaining gaps of the day into the work after the move.
Wave 3 of the foundation design gets its sprints later.

### The work after the move

The owner decided on 2026-11-30 the parts of the work after sprint 10, and on 2026-12-01 that they are ordered around an intermediate goal: all development of LGTM Studio moves into LGTM Studio, and LGTM Studio can do enough that Herdr and Herdr Synapse are retired.
The orchestrator ordered the parts on 2026-12-01 at the owner's request.
A part is a feature area with one design of its own, built in one or more sprints.

#### Stage 1: retire Herdr and Herdr Synapse

Each part replaces something that Herdr or Herdr Synapse does for the work today.
The owner starts working in LGTM Studio when sprint 10 is done, and stage 1 is built from inside LGTM Studio as far as it can be; Herdr stays as a fallback until stage 1 ends.

1. **Full survival of a restart.** An update or a restart of the server, the client or the machine no longer ends an agent. LGTM Studio is updated while it builds itself, and Herdr's panes survive such a restart today.
2. **Permissions.** An agent's request for permission waits on the website, the owner answers it there, and standing rules answer later requests. This replaces approving prompts in Herdr's panes.
3. **Teams, tasks and the build loop.** A lead plans on a board, workers claim tasks, agents post and message each other, and the build loop runs as the overridable default workflow, with cross-vendor reviews chosen through the selection registry. This replaces the board of Herdr Synapse.
4. **Usage of each account.** The client reads each account's remaining usage, the registry skips a harness that is nearly out, the website shows the usage, and the bell warns before a limit. This replaces the orchestrator's watch of the harnesses' status lines.
5. **Repositories in full, with the agent of a repository.** Several projects run on one repository at once, and an agent of the repository coordinates them, as an orchestrator with sub-orchestrators does in Herdr today.

When stage 1 is done, Herdr and Herdr Synapse are retired, the Herdr plugin leaves the core as decided earlier, and the old engine's service on port 8787 is stopped.

#### Stage 2: the product

6. **The server holds every sign-in of a harness**, and clients receive it. Each agent gets a harness folder of its own, so that the owner's personal settings no longer reach it (issue 1855). It was first in the order of 2026-11-30; it moved here because one machine with its own sign-in is enough to retire Herdr.
7. **Cursor and Gemini** as harnesses.
8. **Extras of a conversation:** compaction, context usage, a change of model and effort, and files and images in a message.
9. **The rest of the website**, with the lines the owner kept on 2026-12-01 and the terminals.
10. **Guardrail files and harness settings**, global and per project, for every harness (owner, 2026-12-01; see `docs/features.md`).
11. **The testing client.**
12. **Isolation of agents**, with bubblewrap on Linux and Seatbelt on macOS.

A sprint of penetration testing is the very last work.

### The teams, and what each may edit

The server and the client are separate teams.
Neither edits the other's folder.
They meet only in the contract, which sprint 0 writes.

| Team | May edit | Reads only |
|---|---|---|
| Contract | `src/contracts/`, `go.mod`, `go.sum`, `scripts/` | Everything else |
| Server | `src/server/` | `src/contracts/`, the design |
| Client | `src/client/` | `src/contracts/`, the design |
| Stack | `deploy/`, and from sprint 5 the paired tests in `src/linktest/` | `src/server/cmd/`, `src/client/cmd/`, `src/frontend/`, the design |
| Website, from sprint 4 | `src/frontend/` | `src/contracts/`, `src/mock-server/`, the design |

The link between a server and a machine is frozen when the plan `go-s3-client-link` has cleared its review and the findings of the review of the built contract (issue 1643) and the requests of the other plans are settled, which is before either team builds against it.
The plans `go-s3-server-stream` and `go-s3-server-commands` are written against the frozen link. A change after the freeze needs a new revision of the contract.
The link was frozen at revision 1 on 2026-11-26, in commit fcfa96c3. Its wire did not change.
(Changed on 2026-11-26: the plan `go-s3-server-machines` was cut in three after it did not clear its fourth review round with fifteen work items, and the freeze no longer waits for the server end of the stream.)
The orchestrator decided this on 2026-11-26, because the reviews of the contract kept finding disagreements with plans that were not yet reviewed.
Until then, a change to the link files is an ordinary work item of the Contract team. After it, a change goes back to phase 3.

From sprint 1 on, a team changes `go.mod` and `go.sum` only to add a module that its plan lists, with the version the plan states.
The builder adds the module in the same change as the first import of it, because the Go check refuses a module that nothing imports.
The orchestrator compares the change of `go.mod` with the plan's list before it commits.

The hook `deploy/test/mutate-feed-lock.sh`, which check 12 calls, is a wrapper that the Stack team owns.
The Server team writes the mutation that the wrapper calls, inside `src/server/`.

## Plans

Each plan is small on purpose: three to nine work items, each one sized low, medium or high.
The work items are listed in the brief of each plan.

| Order | Plan slug | What it delivers | State | Commit |
|---|---|---|---|---|
| 1 | go-s0-contract | The Go module, Go code generated from the contract, the shared `Watch` shape, and the link contract. | linked | 667ede94, and fcfa96c3 for the freeze of the link |
| 2 | go-s1-server-store | The server's database layer: transactions, numbered database changes, the change feed, safe retries and `Watch` streams. | linked | 89d3f656 |
| 3 | go-s1-client-local | What the client does on its own machine: its key, its facts, the harness scan, and the two records it keeps on disk. | linked | dd0c8cba |
| 4 | go-s1-stack-vault | The compose stack with PostgreSQL and OpenBao, where OpenBao opens by itself after a restart. | linked | f072231a |
| 5 | go-s2-server-signin | The server program: settings, request handling, sign-in, web sessions, and the vault client. | linked | f3d461e4 |
| 6 | go-s2-stack-web | The images of the server and the website, and one command that starts everything. | linked | 9a4dacf4 |
| 7 | go-s3-server-machines | The machine registry, join tokens, and the Machines page's calls that need no stream: a machine can join, wait, be approved and be listed. | linked | aa633e16 |
| 8 | go-s3-client-link | The `join` and `run` commands, and the client end of the link. | linked | ff36e948 |
| 9 | go-s3-stack-client | The installer of the client, and the server's own command that makes a join token. | linked | a82e6e16 |
| 10 | go-s3-server-stream | The server end of the link: admission of a stream, presence, and the events a machine sends. Written on 2026-11-26 against the built code of plans 5 and 7 and the frozen link. | linked | 2b615a11 |
| 11 | go-s3-server-commands | Stored commands and the calls of the Machines page that send one. Written on 2026-11-26 against plan 10 and the frozen link. | linked | 02f9aab0 |
| 12 | go-s4-contract | Link revision 2 with the folder messages, and the website's contract for repositories. It was reviewed in two rounds on 2026-11-27, before any other plan of sprint 4 was written. | linked | |
| 13 | go-s4-server-link | The link's Go interface for other parts: a stored command returns its identifier, a part is called when its command is settled or its report is applied, a result waits for the events before it, and a new client process gets no command before its past is applied. | linked | |
| 14 | go-s4-server-projects | The Projects part: repositories, their folders on machines, folder operations that outlive their call, and the cleanup when a machine is removed. | linked | |
| 15 | go-s4-client-folders | The client's run identifier, the event number on each result, the step from revision 1 on disk, and the Folders part that looks at a folder. | linked | |
| 16 | go-s4-web-repositories | The website with a real server: repositories from the server, the two dialogs, no sample record, and the four visible changes that the owner approved. | linked | |
| 17 | go-s4-stack-checks | The checks of sprint 4 against the running stack, and the step of an installed client to the new revision. | linked | |
| 18 | go-hist-contract | The contract change of the rule that the server is the authority on a machine's history: two numbers in the client's first message, the amended text of revision 2, and the list of failed commands for the website. | linked | |
| 19 | go-hist-server | The server compares the numbers when it admits a stream, resets an older client, raises its own mark for a newer one, fails the commands that were handed over, and lists them for the website. | linked | |
| 20 | go-hist-client | The client reports its numbers, takes a higher mark from the server, starts an empty history when the file is missing, and no longer stops on a mismatch. | linked | |
| 21 | go-hist-web | "Out of sync" leaves the website, the bell lists a failed command with its retry, and the paired tests H1 to H8 and H13 prove the rule with a real server and a real client. | linked | |
| 22 | go-s5-contract | The contract of sprint 5, the first agent: link revision 3 with the commands and reports of an agent, the website's contract for projects, agents and threads, and the freeze of revision 3. | linked | |
| 23 | go-s5-server-link | The server speaks revision 3 and delivers the new commands and reports to the parts that own them. | linked | |
| 24 | go-s5-server-projects | Projects on the server: a project with its lead, a new repository by name, and the reservation of a folder. | linked | |
| 25 | go-s5-server-agents | The Agents part on the server: agents, their states, the items of their threads, and what each harness offers on each machine. | linked | |
| 26 | go-s5-client-runner | The Runner on the client: it starts Claude Code, passes prompts, cancels and stops, and makes a repository. | linked | |
| 27 | go-s5-web-agents | The website with a real agent: New project starts the lead, and the lead's column shows its thread. | linked | |
| 28 | go-s5-stack-checks | The checks of sprint 5 with a real server, a real client and a scripted agent. | linked | |
| 29 | web-one-thread | One thread component draws every conversation on the website, with folded tool calls, formatted text of a real lead, the list of projects on a repository's Command center and five screen texts. | linked | |

The four plans of the history rule (rows 18 to 21) follow the design `docs/specs/2026-11-28-server-authority-on-history-design.md` of 2026-11-28. They are built after sprint 4 and before sprint 5, the contract first, then the server and the client side by side, then the website with the paired tests.

The six plans of sprint 4 were checked against each other on 2026-11-27. The report is [sprint-4-seams.md](sprint-4-seams.md). It holds the eleven disagreements that the plans then settled, the test that proves each check of the sprint, and one build order in thirteen waves.

`planned` — named slice, no `.plans/plans/<slug>/plan.md` yet.
`linked` — that plan exists and its `epic:` is this slug.
Commit — the commit that landed the plan's build, filled in when the build merges.

Phase 3 turns each brief into a full plan. A plan with `status: attack` is in review.

## Where sprint 4 stands on 2026-11-28

All six plans of sprint 4 are built on the branch `sprint-0`, and every build was reviewed.
The server and the client speak link revision 2.
The website shows the repositories of the server and adds a folder of a connected machine.

These proofs passed on 2026-11-28.

| Proof | Result |
|---|---|
| `scripts/check-go.sh` with the history base `699ce488`, in a clone of the head commit | It exits 0. Formatting, dependencies, vet, 29 Go packages and the frozen link history pass. |
| The paired tests of the real server and the real client in `src/linktest/` | 21 tests pass twice with the race detector, and none is skipped. They hold the checks R3 and R5 to R10, and the second half of R11. |
| The browser tests of the website | 300 tests pass. |
| `deploy/test/sprint4-compose.sh` | The privately built images serve Projects to a signed-in session. |
| `deploy/test/checks-s4.sh` against a private stack | R1, R2, R4, R11, R12 and R13 pass. |
| A dry run of R14 in a browser against a private stack with a real client | Sign-in asks for no server address. The dialog shows the branch, the remote and the uncommitted change of a real checkout. Two repositories are saved from the sidebar and from the Machines page, and both remain after a reload. |

The paired tests were reviewed twice.
The first review found no fault in a program and six cases that could not fail; all six are closed.
The second review found three cases that depend on timing; two are repaired, and issue 1712 records the third.

These steps are still open.

- R14 is the owner's own check on the deployed stack with a real machine. The list of steps is in `deploy/test/README.md`.
- The checks of an installed client run only in live mode and were not run: the restart of the service under systemd and launchd, and the certificate pin away from loopback.
- The check of an installed upgrade from sprint 3 was not run. No installation of sprint 3 exists, by a decision of 2026-11-28 that nothing has shipped.
- The client has not been accepted on macOS.
- The rule of issue 1701, that the server is the authority on a machine's history, is designed next, before sprint 5.

## Tests that are written before any plan

The loop writes the user-flow tests in phase 2, from the end-result page, so that a wrong plan cannot shape them.
They stay red until phase 5 of the sprint that makes them pass.

| Test | Covers | Goes green in |
|---|---|---|
| A script that drives the running stack through the 13 checks of the design | C1 to C13 | Sprint 1 for C12 and the first half of C13. Sprint 2 for C1 to C4 and the rest of C13. Sprint 3 for C5 to C11. |
| Go tests that run a real client against a real server in one process | The link: C6 to C11 | Sprint 3 |

The script is `deploy/test/checks.sh`. It was written on 2026-11-26 from the design alone, and all 13 checks fail today, as intended.
The Go tests of the link wait until sprint 0 has frozen the contract, because they cannot compile before the generated code exists.

For sprint 4, the script `deploy/test/checks-s4.sh` was written on 2026-11-27 from the design and the contract alone. It holds the checks R1, R2, R4, R12 and R13, and the refusal of a client of revision 1 from R11, and all six fail today, as intended.
The checks R3 and R5 to R10, and the second half of R11, need an interruption at an exact point. They are Go tests that run both programs in one process, and they are written when the contract of sprint 4 is built.
R14 is a step that the owner performs on the deployed stack.

## What the teams must agree on

The orchestrator compares the plans on these points at the end of phase 3.

1. **The link contract.** Sprint 0 writes it. The server and the client both build against it in sprint 3.
2. **The Go interface of the database layer.** Sprint 1 writes it. Every later part of the server calls it.
3. **How the server gets its credential for the vault.** The Stack team writes it to a file in sprint 1. The Server team reads it in sprint 2.
4. **The layout of the client's state folder.** `go-s1-client-local` makes it, and `go-s3-client-link` uses it.
5. **The entry points that tests use to start each program.** See issue 1634.

## Problems found while planning

They are in [docs/issues.md](../../../docs/issues.md).

- **Issue 1633.** The design does not say where encryption ends for the link inside the compose stack.
- **Issue 1634.** A Go test cannot import both programs, and the design asks for one that does.
- **Issue 1635.** The build loop sizes work in points and gives each lead a cap. No document defines either, so this epic sizes work items as low, medium or high.

Two facts about OpenBao were read in its documentation and never run.
`go-s1-stack-vault` runs them first, before anything else builds on them.

## A first count of agent launches

This is an estimate from the 55 work items of the nine briefs.
It assumes two review rounds for each plan.

| What | Launches |
|---|---|
| Planners | 9 |
| Reviewers of plans | about 95 |
| Test writers and builders | about 110 |
| Reviewers of code | about 45 |

That is about 260 launches over four sprints: about 105 on Claude, about 115 on Codex and about 40 on Grok.
The orchestrator reads the usage meter of each vendor at the start of each sprint.

## Out of scope

- Running an agent. It is the first work of wave 2.
- Every service of the contract except `SessionService` and `ClientService`.
- Any import of the old engine's data.
- A client on Windows.

## Choices

- 2026-11-25: the owner approved the design of waves 0 and 1.
- 2026-11-25: the owner decided that builds and reviews use a mix of Codex and Claude, and that Cursor with Grok takes part as well.
- 2026-11-25: the owner asked for proper phases, separate plans for the server and the client, and smaller work items.
- 2026-11-25: the owner decided that this build follows the build loop.
- 2026-11-25: the orchestrator cut wave 1 into three sprints.
- 2026-11-26: the owner confirmed the four sprints and the teams, and told the orchestrator to start.
- 2026-11-30: the owner reordered sprints 6 to 10 by what is needed to build LGTM Studio from inside LGTM Studio, and decided that their work items are built from the design without separate plans.
- Not decided: whether each builder works in a Git worktree of its own. On 2026-11-25 the owner told the planning session to start none. Phase 4 needs an answer, because builders that share one checkout collide.
