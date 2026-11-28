# Evidence read for the Sprint 5 client runner plan

## Branch and inputs

The planning scan used `sprint-0` at `756ad5e0` on 2026-11-28. The client files matched the branch at the start. Visible concurrent changes belonged to other assignments. The caller owns the checkout and integration.

- `AGENTS.md` sets the Go client, Protocol Buffers boundary, copying rule, issue ownership and document style. `CLAUDE.md` imports it.
- `.foundry/go-rewrite/common-planner.md` and `.foundry/go-rewrite/tasks/plan-go-s5-client-runner.md` set the four-file assignment, naming, review handoff and worker boundary. The plan directory began empty.
- `docs/specs/2026-11-25-go-rewrite-foundation-design.md` gives the rules numbered R1–R11, the Go module, the frozen-contract boundary and real PostgreSQL proof. Its Agent Client Protocol (ACP) proof used version 1.
- `docs/specs/2026-11-27-running-an-agent-design.md` gives the shared identifier, size, filter and link rules, the Sprint 4 base, and the Sprint 5 command, runner, guard, inventory and release behavior. The final checks are A1–A22.
- `docs/specs/2026-11-28-server-authority-on-history-design.md` gives Hello bounds, durable Welcome adoption, expected corruption behavior, the settlement rule and H1–H13.
- `.plans/plans/go-s5-contract/plan.md` and `.foundry/go-rewrite/results/fold-go-s5-contract-r1.md` give the exact names, the field budgets, sender duties and the separation of a fresh inventory from retained inventory. The generated revision 3 messages are a prerequisite to building this plan.
- `.plans/epics/go-rewrite/epic.md` gives the team boundaries, scope ownership and order. Its client runner row is still `planned`. The epic remains `active` because it has planned or unfinished rows. The orchestrator owns linking the row and the transition beyond planning. `.plans/roadmap.md` describes the epic and needs no intermediate rewrite.
- `docs/specs/2026-11-05-build-loop-design.md` at Phase 4 gives frozen assertion failures, separate seats, mutation proof and exact-commit merge evidence. The planner used the world-class-plan template and tier M self-check. The model sheet's work-area table gives `backend` for these units.
- `docs/issues.md` issues 1632–1635 describe the protocol version question, transport ownership, paired fixture boundary and scale. Issues 1670 and 1671 hold the credential and process-group limitations. Issues 1701 and 1702 give the history and two receive limits. Issue 1718 already records the same-path, same-first-commit gap.
- `.plans/designs/running-an-agent/round-3-fit.md` and `round-3-logic.md` under that folder give the closing review lists. The runner takes adapter preflight, byte limits, Unicode rollover, stop during a full buffer and unborn-branch evidence. The traceability table matches draft labels to final behaviors.
- The other Sprint 4 and History plans were checked for their form and boundaries. The client folder and History client plans and their round-one finding registers supplied the concrete counterexamples. These include late append and credential reads, receipt watermark replay, coverage of a damaged row before deletion, captured inventory retirement, bounds captured in one read, and native Git verification.
- `floorplan/plan.json` is a local planning reference rather than a file at this branch head. Its `files` list places Go process, checkout and protocol work under the client. The newer plan assignment chooses the exact folders, and the live sources below supply build anchors.

## Existing client source and proposed neighbors

Unless marked new, the file and symbols below were read or located on the named branch. The proposed names are Go interfaces for future implementation. They do not imply existing declarations.

| Existing file | Anchor and observation | Planned target |
|---|---|---|
| `src/client/internal/folders/checkout.go` | `openFolderDirectory` follows links during inspection. `openAnchoredDirectory` and `openContainedDirectory` are descriptor-based. `sameFolderFile` compares native identity. `checkoutView.facts` owns first-commit and branch selection from a private Git view. | New `src/client/internal/folders/reserved.go` and `reserved_test.go` pin the reserved directory. New `src/client/internal/runner/claims.go` and `claims_test.go` retain path and file identity. |
| `src/client/internal/folders/inspect.go` and `checkout.go` | `Inspect` returns facts or a fixed refusal. `installedFolderGit` and `runFolderGit` select trusted Git, constrain its environment and bound diagnostic output. | New `src/client/internal/folders/make_repository.go` and `make_repository_test.go` add creation. New `publish_linux.go` and `publish_darwin.go` use the native split shown by `link/clock_linux.go` and `link/clock_darwin.go`. |
| `src/client/internal/config/config.go` | `DefaultSettings` gives a default repositories child and limit four. `LoadSettings` accepts a configured path and agent limits from one to 64. | Existing `src/client/internal/app/client.go` at `Run` prepares the default child and passes one configured root to the client link. |
| `src/client/internal/harness/scan.go` and `registry.go` | `DefaultScanOptions`, `scanHarness` and `readVersion` use a filtered service search path. `Claude` is `claude`, and its scan executable is `claude`. A successful scan does not establish signed-in ACP session use. | New `src/client/internal/runner/adapter.go`, `adapter_pins.go` and `adapter_test.go` select and verify the separate adapter. New `acp.go`, `describe.go` and their tests implement the pinned protocol subset. |
| `deploy/test/streamprobe/main.go` | `main` is a separate Go test-program entry point. | New `src/client/clienttest/testdata/scripted-agent/main.go` and `main_test.go` provide the program that speaks the agent side of ACP. |
| `src/client/internal/state/atomic.go` and `folder.go` | `WriteAtomic`, `CreateExclusive` and `SyncDir` provide durable file operations. `Open` takes the state-folder lock. `checkParent` checks ownership and unsafe modes. | New `src/client/internal/runner/guard.go`, `guard_linux.go`, `guard_darwin.go`, `guard_journal.go` and `guard_test.go` use the state helpers and separate native process checks. |
| `src/client/cmd/lgtm-client/main.go` | `runContext` dispatches the existing public commands. `main` installs process cancellation. | The live command adds private inherited-descriptor `agent-guard` and `folder-init` roles. New `sprint5_guard_test.go` checks native execution and startup recovery. |
| `src/client/internal/app/outgoing.go` and `link/filter.go` | `claudeSignInReader` and `secretForms` discover the file values and spellings. `newOutgoingLogger` uses the shared filter. `OutgoingFilter`, `TextStream`, `lockSecrets`, `encodeFilteredReport` and `reportTextSafe` screen ordinary and retained data. | Extend those files, and add `src/client/internal/runner/output.go` and `output_test.go`, `src/client/internal/link/sprint5_filter_test.go` and `src/client/internal/app/sprint5_credentials_test.go`. |
| `src/client/internal/link/report.go` | `reporter.captureFacts` builds fresh Facts. `publish` owns ordered snapshot commit and `retireCaptures` rejects retired work. | `captureFacts` gains the selected root. New `src/client/internal/link/sprint5_inventory.go` and `sprint5_inventory_test.go` apply the current-stream gate. |
| `src/client/internal/link/commands.go` and `folder_command.go` | `commandHandler.handle` screens, admits and records standing before dispatching. `finishCommand` and `reply` stamp saved outcomes. `startFolder` and `finishFolder` show the report-before-result path. | New `src/client/internal/runner/runner.go`, `turn.go` and their tests own local agent order. New `src/client/internal/link/runner_commands.go` and `sprint5_dispatch_test.go` dispatch through the same receipt owner. |
| `src/client/internal/link/receipts.go` and `store.go` | `Store.begin`, `Store.finish` and `inheritedReceiptSeals` keep separate taken, finished and interrupted evidence. `inspectBuckets` requires the current store version. | Reuse the current on-disk receipt and store formats. `sprint5_dispatch_test.go` observes the durable watermark. |
| `src/client/internal/link/outbox.go` and `replay.go` | `appendFilteredReport` and `appendAtNext` check the proposed event number before commit. `adoptWelcomeMark` and `screenReplay` validate the retained range. `isUnnumberedReport` and `decodeNumberedReport` check the event shape. | Extend both existing files for eight new reports and one space notification. New `sprint5_report_test.go` tests the proposed-number boundary. |
| `src/client/internal/link/session.go` | `Run` creates the current store and run identity. `clientRun.attempt` and `reconcileWelcome` establish the stream and mark. `watchOutage` owns disconnected completion. `liveSession.serve` starts fresh reports on approved Welcome or approval and enforces its 32-event ceiling. | Compose one process-lifetime Runner and generation-scoped inventory. Keep the existing send and receive ownership. New `src/client/internal/app/sprint5_runner_test.go` exercises the signed peer and process lifetime. |
| `src/client/internal/link/conn.go` | `linkRevision` is 2 on the planning commit. `openSessionWithRevisionFence` uses both history bounds and signed proof. `validateWelcome` and `session.receiveError` recognize the verified refusal. | Change only the active revision and its fixture expectations. Keep the refusal behavior and history shape. |
| `src/client/internal/app/client.go` and `src/client/clienttest/clienttest.go` | `app.Run` constructs the filter before loading enrollment, settings and link. `clienttest.Options` converts to `app.Options` in `Join` and `Run`. | Extend the existing signatures with identical test-only fixture fields. Retain the public test entry points. |
| `src/client/internal/link/history_session_test.go` and `history_hello_test.go` | `TestHistoryWelcomeAdoptsAndReports`, `TestHistoryWelcomePreservesReceipts`, `TestHistoryWelcomeCoveredDamage` and `TestHistoryHelloUsesCommittedBounds` cover adoption, saved results and validation. | Retain those assertions with a third fresh report in live fixture cases. Keep exact number and durability assertions where material. |
| `src/client/internal/app/revision_two_process_test.go` and `src/client/internal/link/revision_two_session_test.go` | `TestRevisionTwoExecutableStop` uses the running binary, and `TestRevisionTwoRunAnnouncement` checks the active wire. Their revision-named files contain active tests as well as historical controls. | Update current fixture assumptions. Keep explicit previous-version inputs used to prove refusal or disk incompatibility. |
| `deploy/lgtm-client.service`, `deploy/dev.lgtmstudio.client.plist` and `deploy/install-client.sh` | The existing installed Linux user unit and macOS LaunchAgent invoke `lgtm-client run`. The installer supplies the approved search path and supervises the process as its user. | Service files are read-only for this plan. The Stack team owns the service preflight and install assertions. |

## Public upstream release and protocol evidence

The upstream project is `agentclientprotocol/claude-agent-acp`. Its verified tag `v0.113.0`, commit prefix `764fb84`, supplies six Linux and macOS assets. The release's expanded asset list supplies the outer digests. The tag's readme section “Standalone executables” identifies the adjacent companion and the installed-executable override. The npm package metadata at version `0.113.0` gives the archive integrity and Node.js version floor. These are release data.

The planner fetched all six archives to scratch and calculated the Secure Hash Algorithm 256-bit (SHA-256) digest of each archive and each regular file member. Each archive digest matched the release. Each held exactly two executable members at its root. The plan records the matching archive, adapter and companion pins. No adapter, package or installed service was executed. This verifies release contents. It leaves both actual signed-in service observations to the orchestrator.

The upstream ACP version 1 “Overview”, “Session Config Options” and “Prompt Turn” sections specify session methods, ordered updates, choice setup and end reasons. The pinned adapter `src/v1/acp-agent.ts` exposes `newSession`, typed authentication and configuration responses. Its `src/session-config-ids.ts` identifies the default model and effort sentinel names. Its `src/permissions/options.ts` recognizes `reject_once`. The installed-service preflight must confirm these capabilities under the selected recipe before implementation.

The installed Go module already includes `golang.org/x/sys` at `v0.50.0`. Its native packages expose `Renameat2`, `RenameatxNp` and `SysctlKinfoProcSlice`. The plan introduces no module dependency.

## Commands and outcomes observed during planning

| Command or observation | Outcome |
|---|---|
| `git rev-parse --short sprint-0` and a scoped client diff. | The branch was `756ad5e0`, with no pre-existing changes in the assigned client source. |
| `go version`. | The selected project toolchain reported Go 1.26.0 for Linux amd64. |
| `GOPROXY=off go test ./src/client/internal/folders -run 'Test(Inspect\|Checkout)' -count=1`. | Exit 0. The existing checkout and inspect tests completed in 5.739 seconds. Forcing `GOTOOLCHAIN=local` picked an older bootstrap that rejected the `tool` block. The project's selected toolchain resolved it with module fetching disabled. |
| `scope.py check . client/backend` using the planning skill's scope checker. | Exit 0 with `ok: client/backend`. |
| Six upstream archive and member reads, with no execution. | Six archive digests matched the release. Twelve member digests are recorded in the plan. |
| The installed-service and PostgreSQL steps. | These are host build proofs. No enrolled client, live agent, installed service or database was started by this planner. |

## Tier M self-check

| Gate | Evidence and result |
|---|---|
| 1. Decisions | Eighteen rows use closed or unanswered with explicit assumptions. The two scope rows use dated sources rather than quotations, as `AGENTS.md` requires. The protection boundaries name the material they govern. |
| 2. Acceptance | Each done row has a test or host observation. Nine work items name test-first red assertions and mutations. The new assertions are build instructions. |
| 3. Design artifacts | The linked designs and fold are the text brief. There is no screen or hierarchy change in this plan. |
| 4. Traceability | The traceability fold names its source universe and maps every listed statement category. A1–A22 and H1–H13 have individual rows with local evidence or a named proof owner. |
| 5. Risks | Each of the three workstreams has a completed risk, severity and mitigation table. |
| 6. Verification | Each workstream identifies its gating tests and environment. The plan has one rollout sequence. |
| 7. Review handoff | The pending round row records the phase boundary. The task assigns the actual attack and finding dispositions to the orchestrator after this self-check. |
| 8. Anchors | Each task names a source symbol or a new path with an existing neighboring pattern. The branch scan checked the checkout reader, receipt owner, session owner, filter, fixture and service anchors. |
| 9. Guardrails | The fold cites the repository, foundation, build-loop and worker boundaries. |
| 10. Sizing | All nine units name one valid work area, complexity, reason, scope and dependencies. The scope checker passed. The plan names the one-vendor count, unmet cross-vendor rule and allowance check at dispatch. Live allowance was unavailable in this assignment. |
| Format and linkage | The plan uses the canonical header, section order, divider and five folds. The epic is present and active. The orchestrator owns the still-planned row's linkage, which is outside the four-file assignment. |
| Privacy | The tracked-file script exited zero. The same scanner applied directly to the three untracked plan files also exited zero. The result is checked after its one creation. The planner reviewed the documents for dated decisions, complete sentences, expanded acronyms and private details. |

## Evidence for the round 1 fold

The fold read the plan, original assignment and handoff, four review reports, the two Sprint 5 designs, the foundation rules, the contract fold and the six neighboring request sections. The live source scan was at `d54f0363`. The unresolved source boundaries are listed below.

| Evidence read | What it establishes |
|---|---|
| `src/client/internal/folders/checkout.go:465`, `openAnchoredDirectory`, and `src/client/internal/config/config.go:43` and `:69`. | The existing walk can pin a canonical open directory. Settings retain the value alone, which permits the effective-default equality rule without a configuration change. |
| `src/client/internal/link/session.go:193`, `:244` and `:268`, and `src/client/internal/link/receipts.go:169`. | Hello samples committed bounds. The current reconciliation can compare with live bounds. The store already seals an interrupted receipt using the old last number before new appends. Item 8 fences new runner numbering at these anchors. |
| `src/client/internal/link/commands.go:169` and `:213`, `src/client/internal/link/outbox.go:26`, `:133` and `:218`, and `src/client/internal/link/replay.go:90` and `:129`. | The existing command screen, busy path and append lock have distinct ownership. Structural decode and current screening currently share a fault return. Items 8 and 9 change those boundaries without changing the wire. |
| `src/client/internal/link/revision_two_recovery_test.go:307` and `:339`, and `src/client/internal/link/history_hello_test.go:115`. | The live recovery fixture assumes two startup reports. The overlapping-write fixture allows an already committing older append to finish on either side of its committed sample. Keep the existing fixture assertions while adding the fence for new runner reports. |
| `src/client/clienttest/clienttest.go:24` and `:29`, and `deploy/test/with-postgres.sh:71`. | The published history callback and paired entry points already exist. Item 9 keeps them and adds the fixture. The paired PostgreSQL run is a host gate. |
| `src/client/internal/state/atomic.go` at `WriteAtomic`, `src/client/cmd/lgtm-client/main.go` at `runContext`, and `src/client/internal/link/clock_darwin.go`. | The supervisor and journal are new. They follow the existing atomic write, private executable dispatch and platform-file boundaries. |
| The pinned [session failure metadata](https://github.com/agentclientprotocol/claude-agent-acp/blob/v0.113.0/docs/air-extensions.md#session-failure). | The opt-in terminal metadata can accompany `end_turn`. The classification used by item 5 must precede generic success. |
| Linux [child wait and reaping semantics](https://man7.org/linux/man-pages/man2/waitpid.2.html) and Darwin [process identifier allocation](https://github.com/apple-oss-distributions/xnu/blob/main/bsd/kern/kern_fork.c). | A separate supervisor can retain its direct child without reaping. Darwin also excludes an extant process group from identifier allocation. Actual native process and guard behavior is a build proof. |

## Tier M probes after the fold

| Gate | Observation |
|---|---|
| 1. Decisions | The 29 decisions retain dated sources and use closed or unanswered. The new unanswered rows state assumptions. The contract and owner cases have a named disposition and handoff. |
| 2. Acceptance | The nine Done when rows name runnable test identifiers or adapter preflight. Every work item retains a frozen assertion and an independent mutation. |
| 3. Artifacts | No screen hierarchy changes. The local design and contract fold are the text brief. |
| 4. Traceability | The source universe is named. A1–A22 and H1–H13 each map to an existing workstream and assigned proof owner. |
| 5. Risks | All three workstreams have severity and mitigation rows. The result carries the new residual process, source and repository-path risks. |
| 6. Verification | The one rollout and three Verify blocks assign direct, subprocess, native, paired and deployed observations. The current direct text-filter case passed. The report and History store cases reached the sandbox ownership refusal before their store assertions. The corresponding host probes remain assigned. No installed service or signed-in harness was used in this fold. |
| 7. Review | The round register resolves 41 findings from four reviews. The three blockers are marked fixed in the plan. The shared contract and owner choices remain explicitly handed off. |
| 8. Anchors | Checkout, command, receipt, session, replay, app and fixture anchors were checked this session. Greenfield guard and decoder files name their existing neighbors. |
| 9. Guardrails | The guardrail table links the allowed folders, frozen contract, privacy, tests-first and host boundaries to this work. |
| 10. Sizing | Nine medium backend items have writers, scope, dependencies, test gates and reasons. A fresh scope check returned `ok: client/backend`. The orchestrator checks the single vendor's allowance at dispatch. |
| Format and linkage | The plan retains tier M, status `attack`, the divider and all five folds. The epic row is still `planned`. Its linkage is an orchestrator edit outside the assigned paths. |
| Privacy | The tracked private-text check exited zero. The new register and result require the same rules to be applied directly because they are untracked. |

## Alignment evidence and tier M self-check

The alignment on 2026-11-28 read the Sprint 5 seam report, the two orchestrator rulings and the previous fold. The source scan at `9a7dd329` showed revision 2 still active at `src/client/internal/link/conn.go:22`. The epic linked this plan in row 26. Confirmed source anchors include `clienttest.Options`, `clienttest.Join` and `clienttest.Run` in `src/client/clienttest/clienttest.go`, `openAnchoredDirectory` in `src/client/internal/folders/checkout.go`, `commandHandler.handle` in `src/client/internal/link/commands.go`, and `Store.appendAtNext` and `clientRun.attempt` in `src/client/internal/link/`. The fixture callbacks follow the existing `AfterHistoryAdoption` injection. The new lifecycle callbacks run around the proposed append and refusal boundaries. The existing `TestRevisionTwoTerminalHistory` at `src/client/internal/link/revision_two_recovery_test.go:27` owns the active late-scan case. (seam 4) (seam 11)

| Gate | Alignment evidence |
|---|---|
| 1. Decisions | Verified append-only rows 30–33 and the explicit assumptions in each unanswered row. Rows 31 and 33 supersede the earlier open decisions on the initial goal and timer. (seam 6) (seam 12) |
| 2. Acceptance | The nine criteria still name tests or a named operator step. The amended tests assert exact interrupted and done receipts, a durable latch, actual before and after numbers and ten seconds under saturation. Each ordering change retains a named red control. (seam 4) (seam 6) (seam 12) |
| 3. Design artifacts | The design references stand. The alignment adds no screen changes. |
| 4. Traceability | Verified A1–A22, H1–H13, decisions 1–33 and the link to the seam report. The paired and browser proof owners follow its matrix. (seam 11) |
| 5. Risks | Each of the three workstreams still names a risk, severity and mitigation. The timing and release controls cover their changed failure paths. (seam 4) (seam 12) |
| 6. Verification | The three Verify blocks and one rollout order retain the narrow, native, paired and deployed observations. The previous-peer freeze, joint cutover and final candidate have separate PostgreSQL gates. (seam 11) (seam 12) |
| 7. Review | The existing round and 41 dispositions remain recorded. The plan links the formerly open initial-goal and timer findings to their closing decisions. This assignment ends after the self-check. (seam 6) (seam 12) |
| 8. Anchors | The file and symbol probes above passed. The new fixture names have writers in items 2, 7, 8 and 9 and reuse the existing command, append and test configuration boundaries. (seam 4) |
| 9. Guardrails | Checked the client-only scope, contract ownership, private-text rules, tests-first rule and host boundaries. Other plans own the scope, runtime changes and acceptance observations outside the client. (seam 11) |
| 10. Sizing | The plan keeps nine medium backend items. The scope checker printed `ok: client/backend`. The 27 future build assignments and the dispatch-time allowance check remain recorded. (seam 11) |
| Format and privacy | Checked the frontmatter, section order, divider and five folds. `git diff --check` and `node scripts/check-private.mjs` passed. Runtime tests, service preflight and PostgreSQL gates remain assigned build observations. |
