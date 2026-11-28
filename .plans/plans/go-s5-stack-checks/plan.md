---
topic: go-s5-stack-checks
status: done
tier: M
created: 2026-11-28
updated: 2026-11-28
epic: go-rewrite
---

# Prove the first project lead on the paired programs and deployed stack

## Overview

Sprint 5 is ready when a lead starts in the chosen checkout, answers, takes a second message and stops on request. This plan tests those steps against the real server, real client and PostgreSQL. A scripted agent makes the timing and answer text repeatable. The owner then repeats the visible flow on the deployed website with a signed-in Claude Code session.

The tests also cover two ways a machine can reconnect with older history. They check what happens to an earlier command, a saved answer and a checkout still held by a running agent. The checkout stays reserved until the client confirms the process group has exited, or the machine is removed.

The first deployment proof uses fresh revision 3 state. The revision 2 refusal, the prior repository checks and the history checks establish the release boundary.

## Key decisions

The contract freeze goes first. Both binaries and the current test fixtures switch protocol revision in one passing step. Saved proofs of old versions stay pinned to their historical builds.

A watch, a command result and a process exit answer different questions. Tests compare all three when a result is uncertain. The browser tests hold back the last answer update to prove the lead still looks busy until that update arrives.

The orchestrator arranges an early adapter preflight under the installed service user on Linux and macOS. The owner’s deployed walkthrough is separate from the private build gates. Failed Sprint 5 actions get feedback at the action’s existing surface. Build and verify the five local restore effects from the design now. Keep the two machine bell kinds. Apply any later owner-approved screen or wording change as a follow-up to the affected Website assertions. (seam 10)

Full log → [decisions.md](decisions.md)

## Workstreams

### The new link keeps the existing proofs green

A revision 3 client and server connect and run the prior folder and history checks. A signed revision 2 peer receives the existing mismatch refusal.

### The paired programs prove that a lead can answer and stop

The scripted agent lets the test pause specific steps and observe what happened before a stop or restart. The saved conversation shows the same text in order when the connection returns.

### A restore cannot repeat work or release an occupied checkout

The machine reports what it still holds after reconnect. The tests show that an old report cannot grant permission to start another lead, and that the original request key still finds a recovered repository.

### The deployed stack and the installed service prove the visible path

The automated check uses the deployed website’s public route and a disposable stack. The owner checks the signed-in installed service on Linux and macOS and completes the real browser walkthrough on the candidate release.

## Rollout order

1. Finish the History proofs and reserve the retired website field. In parallel, the orchestrator arranges the Client Runner's **adapter preflight** outside the work items and records who runs it.
2. Land the Contract declarations separately with the previous live peers. Move the history comparison base to the exact freeze commit after the prior-base comparison passes. Rerun with the new base, then complete the contract's website steps. (seam 11)
3. Hold all active revision changes for one joint candidate including Stack 1 and 2, Runner 9, Link 1–9 and the required Projects and Agents composition. Only that candidate can pass and publish the revision 3 gate. Before Stack dispatch, add `src/linktest/**` to its launch scope. Website item 1 edits `src/frontend/` only and observes the existing standalone sample. If it needs a producer change, assign a separate explicit scope first. Require the private host stack's admission, live certificate and whole-tree proofs on the exact candidate. (critic-r1 1, logic-r1 1) (seam 11)
4. Run the full scripted service and website smoke after the remaining behavior lands. The owner's A22 walkthrough on the owner's deployed stack is release evidence. It is outside the build gates.

---
<!-- ⛔ implementation details and gate evidence below; owner overview is complete -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

**WS-1: The new link keeps the existing proofs green**

The server and client must agree on revision 3 before either lands. The old-revision refusal is a fresh signed admission check. The history proofs still run on the current pair.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 1 | The signed revision 2 peer gets the existing refusal after proof. The genuine peer receives a revision 3 Welcome. Both histories and the repository workflow pass on the current pair. | `TestLinkRevisionTwoRefusal`, the existing paired suite, the live certificate phases and `checks-s5.sh --cutover <candidate-commit>` at rollout step 3. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 1 | Update the active peers and write the private stack launcher and certificate gate. | `src/linktest/sprint_four_run_test.go` at `pairedScript.attempt` and `requirePairedWelcome`. `src/linktest/outbox_test.go` at `authenticateScriptedLink`. `deploy/test/sprint4-certificate.sh` at `certificate_offline_observation` and `certificate_wait_welcome`. `src/linktest/sprint_four_waiting_test.go` at `TestSprintFourWaitingReplay` (seam 8). `src/linktest/sprint_four_history_commands_test.go` at `TestServerAuthorityOnHistoryCommands` (seam 9). New `src/linktest/sprint_five_cutover_test.go` follows `outbox_test.go` at `authenticateScriptedLink`. New `deploy/test/checks-s5.sh` follows `sprint4-fixture.sh` at `sprint4_fixture_open` and `sprint4_fixture_run`. |

**Item 1. Switch the active paired and certificate fixtures.** This medium infrastructure item owns `stack/infra`. It can be drafted alongside items 2 and 8 after the generated contract. The relay observer in item 2 must be frozen before the integrated cutover. The cutover also requires Runner 9, the assembled proofs in Link 7 with Link 1–6, 8 and 9, the Projects hooks and Agents 9 composition. (seam 11) It covers the Sprint 5 revision rule, the retained portion of Sprint 4 R11, History H1–H10 and H13, and foundation D7, R2, R6 and R10.

Change `src/linktest/sprint_four_run_test.go`, `src/linktest/outbox_test.go`, `src/linktest/commands_test.go`, `src/linktest/sprint_four_receipt_test.go` and the certificate script. Replace active revision 1 disk-read cases with same-format receipt and retained-event replay. Keep clock, invalid receipt, standing and watermark checks. Preserve the signed revision 1 refusal and the archived relay and mixed-disk evidence. Restore only snapshots of current-format state. (critic-r1 11)

Write `TestLinkRevisionTwoRefusal` in `outbox_test.go`. Enroll a disposable key. Send a valid revision 2 Hello and signed proof after verifying the challenge. Require no Welcome, `failed_precondition`, `Lgtm-Link-Refusal: link_revision_mismatch` and *The server speaks revision 3 of the link.* Require unchanged mark, generation, connection and run rows. The valid revision 3 control receives Welcome. In `commands_test.go`, freeze `TestSprintFiveCurrentReceiptReplay` with separate loss of the result and the retained scan acknowledgement. Reconnect and require the same identifier and watermark, a renewed attempt where applicable, one applied inventory change and one scan invocation.

In `deploy/test/sprint4-certificate.sh`, use one expected revision in the matcher, messages, offline fixtures and `certificate_wait_welcome`. Test the live predicate offline with a forwarded revision 3 Welcome and a revision 2 negative control. Each live trusted-key phase requires authenticated revision 3 Open and Welcome on the same stream. The wrong-key phase forwards zero application calls. (logic-r1 1)

Create `deploy/test/checks-s5.sh` using the existing ownership library. Stack writes this command and the orchestrator runs it. `--assertions` uses a simulated launcher. `--cutover <candidate-commit>` starts the private stack and runs the current certificate and admission proof. `<candidate-commit>` starts the same guarded fixture and runs item 8. Require a distinct Compose project name, state directory, candidate image tag and loopback port. Recheck their ownership before start, tests, restart and cleanup. Start from preprovisioned local artifacts. Freeze `valid-owner`, `missing-owner`, `foreign-resource`, `wrong-candidate` and `skipped-driver` first. The first reaches fixture discovery on its owned listener. The next three fail before the first request. The last rejects a zero-exit driver with no completion result. Reuse the existing fixture ownership record. The full smoke uses the same isolated launcher and is an independent test item. (critic-r1 9, logic-r1 10)

Stack writes `TestSprintFiveCutoverAdmission` in `src/linktest/sprint_five_cutover_test.go`. The launcher runs it through the owned proxy. The test uses a fresh approved fixture machine, the signed old-peer exchange and the current real fixture client. Retain a real report by dropping its first upstream forwarding and cutting the leg. On reconnect observe its replay and application before the new inventory. Check the retained cutoff and fresh report number independently. The baseline fails at the fresh report or its application. Mutate the runner to omit the report and require that assertion to fail. Extract `certificate_live_on_fixture` from the existing live collector so both it and the admission test use the already-open owned stack. Stack writes that shell function and both certificate entry points read it. Keep the standalone certificate command on its own private fixture for direct reruns. (critic-r1 1, logic-r1 1)

Change `deploy/test/checks.sh` and `deploy/test/checks-s4.sh` at their inherited smoke launchers. For the current certificate and both smoke launchers, use a fixture-only home, configuration and allowlisted executable path for every client launch. Keep real harness detection absent unless a test calls for a local version probe. A probe that would trigger `DescribeHarness` must use only the scripted fixture. Test with a synthetic inherited discovery marker and require the marker absent while the allowed probe runs. The stack wrapper's prepended tool path is insufficient by itself. (logic-r1 2) (seam 11)

Give active scripted Hello a consistent run and range. Approved start peers report fresh empty `AgentStarts` above both marks after replay. Update `src/linktest/sprint_four_waiting_test.go` with the active revision 3 Hello assertion and the three-report approval drain. Keep the waiting leg's two retained reports and no fresh approved inventory before approval. Audit active baseline and drain calculations in `commands_test.go`, `outbox_test.go`, `sprint_four_run_test.go`, `sprint_four_receipt_test.go`, `sprint_four_history_test.go`, `sprint_four_history_commands_test.go` and `sprint_four_project_order_test.go` in the same slice. Measure the fresh suffix from observed numbered reports, and keep each designed held event or result one position above the acknowledged baseline. Update `drainPairedInventory` and `waitForFreshHistoryReports` to observe Facts, HarnessesFound and AgentStarts in order. Preserve the transport-shape-only peers. (seam 8)

In `outbox_test.go`, the actual startup trace must show the three fresh reports before the quiescent mark. Keep the synthetic Facts and Harnesses pressure input pinned. In `commands_test.go`, a duplicate standing revision still produces zero fresh Facts, one inventory report from an explicit scan and zero repeated fresh held-start reports. Item 2 supplies the relay observer before cutover. (seam 8)

For H8 run `LostWelcome` and `WithPendingSetState`. For H13 run `WaitingResult` and `PendingRun`. Retain the amended History test observations after the suffix change. Name each full subcase in the cutover receipts and require an executed pass for each count. Keep the stable failure identity and time and the per-leg standing controls. (seam 9)

In `TestServerAuthorityOnHistoryCommands/H3`, retain the handed scan's failure through the extra reconnect. Gate the later retry at the relay. Check that it has a distinct identifier and has been handed off, and that the original scan's bell entry clears while the retry is still held. Release it and check that the same retry finishes done. In H5 and H13 `WaitingResult`, keep the known `interrupted` result staged on the real command and watermark. Check settlement and cleared staging at the unchanged mark before releasing the held reports. Keep H5's original reportless folder refusal before its normal wait limit and its successful untouched folder request. Keep the separate inherited done-result control. (seam 9)

In H13 `PendingRun`, keep the queued scan untouched while a later `SetState` proves that the writer reached the earlier ordinary command on the lost-Welcome leg. Keep the pending-run boundary as the sole reset cause at equal marks. On retry, require the same queued scan identifier, sequence and first attempt, with its result after the first client frame. Keep the original handed scan's failure time and absence of reoffer on both legs. (seam 9)

This item is risky because signed admission and history order share the cutover. Accept revision 2 after proof and require `TestLinkRevisionTwoRefusal` to fail on the missing refusal. Permit repeated execution of the scan or acknowledgement replay to write duplicate effects and require the replay assertion to fail. Substitute a revision 2 Welcome into the current certificate fixture and require its phase assertion to fail. Record mutation and restored green observations separately.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A fixture accidentally hides the mixed-version cutover or omits a retained history case. | High | Inspect the actual trace, assert both directions' revisions and run the unfiltered suite from the integrated commit. Preserve archived wire and disk cases on their pinned candidate. |
| A startup event shifts a bare ordinal and makes a prior check observe the wrong record. | Medium | Correlate the report kind, machine, command and event number. Run the whole prior suite and compare the named H cases with the plan. |

**Verify.** A worker can run `bash -n deploy/test/sprint4-certificate.sh` and `bash deploy/test/sprint4-certificate.sh --assertions` with local shell tools. The orchestrator runs `deploy/test/with-postgres.sh -- go test -v -race -count=2 -timeout 40m ./src/linktest/...` on the host. Require both counts of the revision, Sprint 4 and History cases to run without skips. Keep the executed H8 and H13 subcase receipts from the verbose run. (seam 9) The orchestrator runs `bash deploy/test/checks-s5.sh --cutover <candidate-commit>` on the host before publication.

**Rollout detail for steps 1–3.** Land History and field 19 retirement first. Supply `fd44b066ce2b3ea97207d8c1c6eea78e4fa3fc3d` as the amended revision 2 base. Land Contract item 1. Check the exact integrated item 2 against that ancestor. Require one inserted freeze line and unchanged earlier bytes and line numbers. After the host check passes against the prior base, set `LGTM_LINK_BASE` in `.foundry/go-rewrite/link-base.txt` to the full landed freeze commit and rerun. Land Contract items 3–5 in order. The runtime slice moves neither the freeze nor the history base.

Stage the following as **one cutover candidate** before publishing either runtime. Stack owns the paired observer and certificate predicates. The named part owners supply the other changes. Only the assembled candidate can pass and publish the gate. (critic-r1 1, logic-r1 1) (seam 11)

| Owner | Required piece on the same candidate |
|---|---|
| Contract | Land the generated revision 3 binding and exact freeze in the order above. |
| Client Runner | Include Runner 9. (seam 11) Change `linkRevision` in `src/client/internal/link/conn.go`. Emit current `AgentStarts` after retained replay on an approved Welcome and on same-stream approval. Keep the Hello-to-adoption numbering fence. Update active peers and startup assertions in `clienttest/clienttest_test.go`, `cmd/lgtm-client/link_test.go`, and the internal app and link tests named in the result. |
| Server Link | Include Link 1–9 and the assembled Link 7 proofs. (seam 11) Change `LinkRevision`, the `machinetest` peer and the active `admissionRevision` and fixed revision sentence. Validate the approved stream's fresh inventory above both marks. After a reset whose Welcome was lost, carry the pending first-frame wait to the succeeding stream until a qualifying client frame arrives after its Welcome. `SetState` keeps its standing exception. (seam 9) Apply it with the registered participants before enabling starts. Keep first-frame, replay and run readiness. Fail startup when a required route, settlement route, participant or provider is absent. |
| Server Projects, Server Agents and composition | Include the Projects hooks and Agents 9 composition. (seam 11) Register and supply every required report and settlement owner and both inventory participants and the start provider. Reconcile and apply the inventory in the report write. Update active composition peers and report-count assertions while preserving signed refusal controls. Publish service discovery only when the services are registered. |
| Stack | Stage the active link fixtures, shared `relay_test.go` observer and named startup suffix assertions from items 1 and 2. (seam 11) Use the same signed application path in the certificate collector. |
| Orchestrator | Run the whole-tree gate and `--cutover` on the same immutable commit and private stack. Require signed revision 2 refusal, actual revision 3 Welcome and one fresh accepted `AgentStarts` above both marks after replay. Run the live certificate phases against that candidate inside the launcher. Keep the owner's deployed stack out of this gate. |

Projects and Agents may prepare their pieces against the generated contract in parallel. Stage their mutually dependent registration and runtime support together. Further behavior and the Website can land after the cutover as their passing slices are ready. One writer changes a shared fixture at a time. Freeze the relay observer before dependent paired assertions. Require a passing whole-tree run at each published step.

Run these commands from the repository root on the exact candidate. The orchestrator runs the PostgreSQL command on the host. Workers can run the other commands where local dependencies are present. The private cutover proof is part of this step. Item 8 and the owner walkthrough have later acceptance observations.

```bash
git merge-base --is-ancestor "$LGTM_LINK_BASE" HEAD
deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$LGTM_LINK_BASE" bash scripts/check-go.sh
pnpm --filter @lgtm/api check
pnpm --filter @lgtm/frontend typecheck
pnpm --filter @lgtm/frontend build
pnpm --filter @lgtm/mock-server typecheck
node scripts/check-private.mjs
```

Require zero exits and executed database cases. Also require the Website browser run listed under the check assignment. A zero exit caused by absent database configuration or a live selector that skipped its check supplies no completion evidence. Keep the revision 2 baseline gate and the revision 3 candidate gate as separate receipts. Use the private cutover for the first live revision 3 publication, then run the full gate, integrated pair, browser and smoke on the final candidate. (seam 11)

**WS-2: The paired programs prove that a lead can answer and stop**

The test drives the real server through the same authenticated calls as the website. A real client runs a scripted program through the production Agent Client Protocol (ACP) entry path. The assertions join link delivery, saved data and operating-system observations.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 2 | A lead answers twice, handles cancellation of the exact turn and refuses permission requests as designed. | `TestSprintFiveConversation` and `TestSprintFivePermission`. |
| 3 | Recorded groups disappear before a matching release applies. An untouched start retains its hold and runs once on restart. | `TestSprintFiveTermination` and `TestSprintFiveClientRestart`. |
| 4 | Replay and buffer pressure preserve exact accepted output. Planted values stay out of durable and visible records. | `TestSprintFiveOutput` and `TestSprintFiveOutputFilter`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 2 | Freeze the scripted scenario and relay control, then prove the paired conversation. | New `src/linktest/sprint_five_fixture_test.go` and `sprint_five_conversation_test.go` follow `sprint_four_projects_test.go` at `newProjectFixture` and `projectService`. `src/linktest/relay_test.go` at `recordRequest`, `recordReply` and `recordSend`. |
| 3 | Observe process exit and the real restart boundary. | New `src/linktest/sprint_five_lifecycle_test.go` follows `sprint_four_project_receipt_test.go` at `testPairedProjectInterruption`. `src/linktest/fixture_test.go` at `startClientExpecting` and `waitForClient`. |
| 4 | Compare output by byte and exercise filter and buffer pressure. | New `src/linktest/sprint_five_output_test.go` follows `outbox_test.go` at `ackGate`, `checkAudit` and `waitForAck`. |

**Item 2. Script a real conversation and observe its ordered records.** This medium infrastructure item owns `stack/infra`. It follows the generated contract. Draft the scenario and relay checks beside item 1 using Runner's scripted executable. Coordinate shared report observations with item 1 before its cutover. The fixture supports items 3–8. It covers A1–A4 and A13, the design's identifier and command ordering rules, and foundation D8, R5–R6 and R10.

Create the two files in the task table. Change `src/linktest/relay_test.go` and `src/linktest/command_fixture_test.go`. Reuse Client Runner's `src/client/clienttest/testdata/scripted-agent` with the invocation `scripted-agent <scenario-file>`. Runner writes and reads the scenario grammar in its executable. Stack writes its scenarios and observes their marker files and protocol frames. Use its existing `steps` array with `expect_method`, `expect_params`, `write_frame`, `reply_to_last_request`, `expect_response`, `wait_file`, `mark_file`, `spawn_child` and `exit`. Stack writes the private scenario directory and keys each start file by the actual start identifier. (seam 3) Check positive action and barrier controls before freezing the cross-part cases. The script speaks Agent Client Protocol version 1 over newline-delimited JavaScript Object Notation Remote Procedure Call 2.0 on standard input and output. The passive child runs the same executable with `--child`. Use no real account, remote origin or package fetch. Retain only synthetic fixture data. (critic-r1 3, critic-r1 9, logic-r1 10) (seam 3)

For A1, script `initialize`, `session/new` in the chosen checkout, three `session/set_config_option` calls, then `session/prompt` with `paired first goal`. Match the selected configuration and session and echo request identifiers. Stack writes and reads the markers `initialized`, `session-open`, `mode-set`, `model-set`, `effort-set`, `goal-read`, `first-released`, `second-released` and `turn-finished` in order. Emit `first` and ` second` behind separate release files, then finish. The fixture must acknowledge each release before the watch shows `first`, then `first second` on the same item. Verify the script directly first. Use a fresh directory, cancel blocked gates on cleanup and report the missing marker on timeout. For first-commit evidence, run local Git in the independently observed checkout while the script waits. (critic-r1 3)

Stack writes `newSprintFiveFixture(t *testing.T, options servertest.Options, controls relayControls) *sprintFiveFixture` for the paired items. Reuse `newCommandFixture` approval, cookies and keyed result drop. Use `beforeReply`, `holdReport`, `holdEvent` and the upstream observer. In the control, hold a valid numbered event after receipt and require it once upstream after release. Cancellation aborts the gates. Use `AfterHistoryAdoption` for the first-frame block. Stack observes actual transmitted revision, identities, reports, outcomes and watermarks separately from application. (critic-r1 2, critic-r1 3, logic-r1 3, logic-r1 10) (seam 4)

Set `clienttest.Options.Runner` to `&clienttest.RunnerFixture{HelperExecutable: helper, AdapterPath: scriptedAgent, AdapterSHA256: digest, ScriptDirectory: scripts, SignInPath: signIn, BufferBytes: capacity, Checkpoint: checkpoint}`. Use `describe.json` for a description and `<start-id>.json` for a start. Use `Checkpoint func(context.Context, string, string, string, uint64) error` with context, checkpoint, agent identifier, start identifier and number. A callback exits on context cancellation. The fourth argument is the start-or-command identifier as specified below. `AdapterSHA256` is a fixed `[32]byte` digest. Set `SignInPath` under the private fixture and size `BufferBytes` to admit the largest event in the scenario. A nil `Options.Runner` selects ordinary operation. Stack calls the existing `clienttest.Join(ctx context.Context, opts clienttest.Options, address, token string) error` and `clienttest.Run(ctx context.Context, opts clienttest.Options) int`, and uses `servertest.Start(t testing.TB, options servertest.Options) *servertest.Server`, `Server.Link()` and `Server.Restart(t testing.TB)`. (seam 3)

Runner writes the checkpoints. Stack reads context, checkpoint, agent, start-or-command and number. Callbacks hold no production lock. For a pause, the callback waits for its own release or context cancellation. (seam 4)

| Checkpoint | Stack observation (seam 4) |
|---|---|
| `before-first-dial` | Cleanup has completed and the replacement has yet to dial. Both identifiers are empty and the number is zero. |
| `before-guard-spawn`, `after-guard-spawn` | The exact start reaches the attempt boundary, then gains durable spawn acknowledgement. Both use zero. |
| `stop-latched`, `before-prompt-write` | The exact start is durably refused before spawn proceeds, with number zero. For the held prompt the number is the exact turn. |
| `before-agent-started-buffered`, `after-agent-started-buffered` | The first uses zero immediately before append. The second supplies the actual event number after append and before receipt completion. |
| `before-startup-teardown`, `before-release-buffered`, `after-release-buffered` | The first uses zero with the child still held. The second uses zero after verified group exit and before append. The third supplies the positive durable release event number. |
| `before-repository-root-recheck`, `after-repository-created` | The first pauses before the final root check. The second pauses after publication and before the report. Both use the command identifier, an empty agent identifier and zero. |
| `output-backpressured`, `output-accepted` | Backpressure is the zero-valued parked-reader signal. Stack separately reads durable buffer occupancy. Accepted output supplies cumulative accepted bytes. |

Write the following tests first. Start watches before releasing producer barriers. Use a fresh request key for a deliberate action and reuse the exact key and decoded body for retries. Wait on observed application and committed state or a bounded failure deadline.

| Test | First assertion and expected observations |
|---|---|
| `TestSprintFiveFixtureControl` in `sprint_five_fixture_test.go` | The stub lacks the staged barrier acknowledgement or matching upstream frame. Drive the A1 script directly and prove both barriers block and release. Exercise the relay hold and cancellation on an otherwise valid frame. The fixture test passes before the paired conversation freezes. |
| `TestSprintFiveConversation` in `sprint_five_conversation_test.go` | A1 first establishes the route, checkout, project and handshake. The first failing assertion is missing answer growth. Require the exact goal once, mapped mode from website `permission_level`, chosen model and effort, goal item, two increases of one answer and idle after turn end. A2 answers immediately and saves the whole answer once. A3 sends a second message from idle and rejects a third while busy with `failed_precondition` and *The agent is already answering.* Replay the second key after completion. Require the original turn, two prompts and two user items. A4 cancels a written turn, adds `THREAD_NOTE_KIND_CANCELLED` and accepts a successor in the same session. Cancelling the older turn again leaves the successor intact. Cancelling before prompt write on an established lead withholds that prompt and notes the exact turn. The server sends no `CancelTurn` before a lead's start has applied. Runner owns the separate turn-1 interrupted-start fixture. Cancelling an unknown positive turn returns `not_found`. (seam 12) |
| `TestSprintFivePermission` in `sprint_five_conversation_test.go` | The first missing observation is the mode set before the goal. Test explicit mode setup and absent permission level selecting `auto`. The scripted session offers a refusal once in one subcase and no refusal option in another. Assert the corresponding refusal or cancellation reply on its side and the two masked `THREAD_NOTE_KIND_PERMISSION_REFUSED` records with expected subject, turn and order. |

This item is risky because the runner can expose the first output before its start or cancel the wrong turn. Send early output before the start and require the raw trace to fail even if the saved thread is reordered. Lose the keyed reply lookup, deliver the unwritten prompt after cancellation and cancel the successor with the old turn number in separate trials. Require the named conversation assertions to fail. Send an approval in place of the fixed refusal and require the permission test to fail. Pair observations with the affected component tests when the mutation crosses a test seam.

**Item 3. Prove real teardown, stop retries and client death.** This medium infrastructure item owns `stack/infra`. It follows item 2 and can run beside items 4 and 7 once the common fixture is frozen. It covers A5–A7, A9–A12 and A21, the reservation and process-guard rules, and foundation D13, R6–R7 and R10.

Create `src/linktest/sprint_five_lifecycle_test.go` and reuse `fixture_test.go`. Use in-process stops unless the test needs a client kill. The child `TestSprintFiveClientProcess` reads private inputs and calls `clienttest.Run`. Set `RunnerFixture.HelperExecutable` to the built `lgtm-client` in both launch modes and item 8. Runner dispatches the real inherited-descriptor `agent-guard` and `folder-init` there. Require a matching guard record and independently observed child and group before killing the client. The child uses `before-first-dial` to signal a private marker and pause until released or cancelled. (seam 4) Assert group absence there and observe Hello separately at the relay. The parent cleans only its fixture processes and only after the assertion. Freeze a positive process control first. (critic-r1 2, critic-r1 9, logic-r1 10)

Write `TestSprintFiveClientProcess` and its positive launch control first. Then freeze `TestSprintFiveTermination` and `TestSprintFiveClientRestart` with the group independently established. Their baseline fails on the missing stop, cleanup or restart evidence in the selected case. The ten-second cancellation grace uses wall-clock time from delivery of the cancel frame, including while output backpressure pauses reads. A terminal reply already observed at expiry wins. If none was observed, confirm group exit and drain accepted output before reporting `AgentEnded(CANCEL_IGNORED)`. Runner independently bounds a blocked attempt to write the cancel frame. (seam 12)

| Subcase | Required observation |
|---|---|
| `Termination/CancelIgnored` and `/StopWithChild` | The script records agent and passive child identities. For ignored cancellation, measure the ten-second grace from the delivered cancel, with a bounded scheduling margin, and require `AGENT_FAILURE_REASON_CANCEL_IGNORED`. In the stop case observe the recorded intent and `Agent.stopping` before cleanup. For both, log exit separately from report delivery. Keep `Agent.holds_folder` true until a matching release applies, even when an event acknowledgement or command result is delayed. The stop case reaches stopped only after exit. |
| `Termination/CancelIgnoredWhileFull` | Reuse item 4's small-buffer and acknowledgement gate. Confirm a parked reader at `output-backpressured` and independently read durable occupancy at the configured bound. The script records delivery of the exact cancel frame and withholds its terminal response. Keep the acknowledgement gate closed until both guard and child are gone at the ten-second wall-clock deadline, with the same bounded scheduling margin as `CancelIgnored`. Release credit and check the independently accepted prefix is saved once before `AgentEnded(CANCEL_IGNORED)`. Require matching release before the hold clears. Pausing the grace with the reader must fail this case. (seam 12) |
| `Termination/StopDuringStart` and `/StopOffline` | Park the exact start at `before-guard-spawn` with no process yet. Deliver the matching stop and wait for `stop-latched` before releasing the gate. Require no later `before-guard-spawn` attempt, no `after-guard-spawn` acknowledgement or actual child, and durable refusal on replay. Keep the separate running-child stop control. (seam 4) (logic-r1 5) Separately have a group running during a relay cut, request `StopAgent` while Offline, and observe one durable attributed intent and `Agent.stopping`. Reopen the same client's link and verify cleanup and the final stopped watch. |
| `Termination/StartupFailureWithChild` | Fail session setup after the adapter has created a child. At `before-startup-teardown` the group is alive and the checkout is still held. Independently verify that the guard and child are gone at `before-release-buffered`. At `after-release-buffered` capture the positive durable number, and hold the matching relay report separately. (seam 4) A matching `AgentStartFailed` then frees the folder. Replay that start and require durable refusal and no new child. |
| `Termination/ExpiredStop` | Keep the stream connected and hold only the selected stop until its observed expiry. Forward heartbeats and acknowledgements. Require the client to decline the expired attempt with the group still alive. The ledger records expired. Observe a fresh identifier for the same start and confirmed exit and release. Agents owns the expiry boundary and the two-replacement control. (critic-r1 9, logic-r1 10) |
| `Termination/RemoveWorkingMachine` | Remove an offline machine that still has a working lead, and observe the project, original references, thread, failed lead with `AGENT_FAILURE_REASON_MACHINE_REMOVED` and released folder on protected watches. Its real client returns and learns the removal. Require group exit and cessation of command processing. Agents and Projects own connected removal, the 254-membership fixture and the bound of five feed references. |
| `ClientRestart/Running`, `/BeforeStartedBuffer` and `/AfterStartedBuffer` | Kill the client in three separately witnessed positions. Use `after-guard-spawn` for the spawn acknowledgement. Hold at `before-agent-started-buffered`, or at `after-agent-started-buffered` with the positive durable number and before receipt completion. Require every old group gone at `before-first-dial` and observe the next Hello separately. (seam 4) Confirm final failed and free only after cleanup. The recorded after-start run-change reason wins over fresh inventory. Preserve the older producer on any applied retained evidence. |
| `ClientRestart/StartNotSent` | Use `servertest.LinkSeams.BeforeCommandSend` for the exact command after claim. Require `handoff_started=false`, `dispatched=false`, no relay frame and a live reservation. A prepared attempt is allowed. Kill the client and stop or cancel and join the old writer before unblocking its hook. The replacement gets that identifier once and the script observes one goal. (critic-r1 4) |
| `ClientRestart/StartTimeoutUnsent` and `/StartTimeoutRetained` | Disconnect after creation. In the first case cancel and join the pre-handoff writer and wait past command expiry. In the second capture durable `AgentStarted` and withhold it. In Stack's disposable database, update the exact test lead's `agents.created_at` to just before or just beyond eight minutes, then observe the ordinary thirty-second sweep and its real failure transition. Agents item 5 proves both sides of the threshold against the same column. Stack writes this fixture and uses no production clock setter. (seam 9) Require starting before the sweep, then failed with start timed out, Offline and held. On reconnect, apply fresh reconciliation while holding release. New creation gets `already_exists` with *A lead already holds this folder.* The expired start is declined or the late report and text apply without revival. A matching release follows exit where a process exists. |

This item is risky because command success and process death are different observations. Confirm teardown before the child exits, remove the stop retry and reopen a final lead on late start in independent trials. The corresponding hold, retry and finality assertions must fail. Disable the crash guard's cleanup in the disposable fixture and require the replacement-Hello observation to fail. Any host crash proof needs the real child process. A graceful context cancellation cannot supply that observation.

**Item 4. Prove replay, backpressure and the filtered output boundary.** This medium infrastructure item owns `stack/infra`. It follows item 2 and can run alongside items 3 and 7. It covers A8, A15 and A16, the message budgets, and foundation R6–R7, R9 and R10.

Create `src/linktest/sprint_five_output_test.go`. Write `TestSprintFiveOutput` and `TestSprintFiveOutputFilter` first. The baseline fails on the absent durable output or mask observation. Run these subcases.

| Subcase | Required observation |
|---|---|
| `Output/AppliedAckLost` | Gate an acknowledgement after the corresponding output write commits. Restart the real server with the same database and vault. Keep the client and scripted agent alive. Assert the Hello range still covers the retained event and that Welcome acknowledges its committed number. Require application count one, stable item number and exact concatenated bytes in a fresh `WatchThread`. The committed event can be retired by Welcome without another transmission. Distinguish deduplication on reconnect from application of unapplied retained events. Item 5 covers the latter under rollback. |
| `Output/PieceAndItemBoundary` | For 16,383 single-byte characters, one four-byte character and one one-byte character, verify piece lengths 16,383 and 5 with offsets 0 and 16,383. For 32,767 single-byte characters and the same suffix, verify pieces 16,384 and 16,383 in the first item and 5 at offset zero in a new item. Split a character over a timer flush. Compare wire, persisted item order and exact watch text. Keep separate component coverage for identical contained repeats, conflicting producer or offset, malformed bytes, higher tool revision and overflow. |
| `Output/BackpressureThenDrain` and `/StopWhileFull` | Set `Options.Runner.BufferBytes`. Use `output-backpressured` as the zero-valued parked-reader witness, read durable occupancy separately, and measure the accepted prefix with `output-accepted`. For the drain case cut the link and witness the paused read, then restore the connection and compare every byte. (seam 4) For the separate stop case keep command delivery usable and hold acknowledgements before filling the buffer. Observe the durable buffer at its configured bound and the target Runner paused. Deliver the matching stop only after both witnesses. Require group exit while the acknowledgement gate is still held and reservation until confirmation applies. Drain the independently measured accepted prefix exactly once before the end and stop note. A script release controls a known unread suffix. That suffix cannot appear as accepted output. Mutate stop to wait behind the output writer and require the group-exit assertion to fail. (logic-r1 4) |
| `OutputFilter/DisplayAndPath` and `/Rotation` | Use a fixture connection token and two invented readable sign-in values. Split the token over a scripted write and flush and put a value in a tool title. Start description before the lead. Change the fixture sign-in while the first agent still writes, and reconnect during a held suffix. Confirm safe control text and title fragments survive. Compare the event buffer and frames, persisted thread items, watch responses and captured client and server diagnostics for absence of all planted values. Use the existing folder inspection with a synthetic path containing the planted value and require a fixed path refusal, no saved folder and no lead. Keep unmasked test values out of all reported diagnostics and artifacts. |

This item is risky because a mutator can lose a suffix, duplicate output or bypass masking. Require failures when advancing the saved acknowledgement before commit, splitting at an arbitrary byte, dropping accepted output on full-buffer stop or disabling the fixture's cross-piece filter. Use only synthetic values and discard captured raw fixture material on cleanup.

**Design artifact.** The [running-agent design](../../../docs/specs/2026-11-27-running-an-agent-design.md) specifies the first lead, the ordered reports and all of its existing controls. The plan exercises those surfaces and asks the Website plan to own changes in their layout.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A transcript looks complete while the process or reservation is still live. | High | Observe the process group, its numbered release report and the post-commit hold independently. |
| A timing race looks green because a gate was never reached. | High | Require the checkpoint and a positive control on the same stream boundary before releasing it. |
| Fixture output leaks a planted value into a report. | Medium | Compare captured private files without printing their contents. Use fixed diagnostic strings. |

**Verify.** Workers run `go test ./src/client/clienttest/testdata/scripted-agent -count=1` and compile `go test ./src/linktest -run '^$'`. With accepted client state ownership, local Git and process-group observation, the host runs `deploy/test/with-postgres.sh -- go test -race -count=2 -timeout 40m ./src/linktest -run '^TestSprintFive(FixtureControl|Conversation|Permission|Termination|ClientRestart|Output|OutputFilter)$'` and the named mutations. Both counts and the named subcases execute.

**WS-3: A restore cannot repeat work or release an occupied checkout**

The tests hold a running client across a server restore and restore only the history file in the client-behind cases. They distinguish what each side remembers from what a fresh report proves. The repository checks use a real Git directory and prove what the saved operation returns after a lost report.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 5 | An old inventory and a lost Welcome do not open the start gate. Unknown and missing starts follow their distinct cleanup rules. | `TestSprintFiveHeldStarts` and the H1, H2, H6, H7 and H8 regressions. |
| 6 | Repair holds the recorded outcome and applies each local effect at the fresh report cutoff. The original project and valid output survive. | `TestSprintFiveHistoryEffects` and the H3–H5 and H13 regressions. |
| 7 | A repository is created under the reported root, can be recovered after a lost report and stays tied to the same saved folder. A trimmed harness choice stays usable. | `TestSprintFiveRepository` and `TestSprintFiveHarnessChoices`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 5 | Hold the start gate across replay, then reconcile an unknown start and missing liveness. | New `src/linktest/sprint_five_snapshot_test.go` follows `fixture_test.go` at `openObserver` and `src/server/servertest/server.go` at `Stop` and `Restart`. New `src/linktest/sprint_five_held_starts_test.go` follows `sprint_four_run_test.go` at `testPairedReplayWithOccupiedPermits` and `sprint_four_waiting_test.go` at `seedPairedEvents`. |
| 6 | Observe the five local history effects and known outcomes under both history repairs. | New `src/linktest/sprint_five_history_test.go` follows `sprint_four_settlement_test.go` at `testPairedStagedFolder`, and `sprint_four_history_test.go` at `testHistoryOlderFile` and `testHistoryRaisedMark`. |
| 7 | Observe creation on disk, keyed recovery and choice data with a real pair. | New `src/linktest/sprint_five_repository_test.go` and `src/linktest/sprint_five_choices_test.go` follow `sprint_four_projects_test.go` at `gitCheckout`, `addFolder` and `waitProjectOperation`, and `command_fixture_test.go` at `waitForCommittedInventory`. |

**Item 5. Prove that only fresh held-start evidence opens the gate.** This medium infrastructure item owns `stack/infra`. It follows items 1 and 2. Freeze its full-database fixture control before item 6 freezes its restore scenarios. Item 7 can run in parallel. It covers the added 2026-11-28 held-start rules, A9–A12, H1, H2, H6–H8 and H13, and foundation R4, R6, R7 and R10.

Create both files in the task table. Write `TestSprintFiveSnapshotControl` in `sprint_five_snapshot_test.go` and `TestSprintFiveHeldStarts` in `sprint_five_held_starts_test.go` first. Freeze the snapshot control before the scenario assertions. Its first red assertion is a new project storing while the observed inventory gate is closed, or the missing required fresh report with readiness still blocked. Assert protected `CreateProject` returns `unavailable` with *The machine is checking its running agents.* during the gate. Assert no project, goal item, lead, hold or command for that attempt. A successful control on the same machine after reconciliation proves that the gate can open.

| Subcase | Required observation |
|---|---|
| `OldInventoryLostWelcome` | Queue a scan with no start gate and a start without handoff. Lose the first reset's upstream Welcome and join that leg before redial. Hold `AfterHistoryAdoption` on the new leg before its first client frame. Check no handoff marker or upstream command trace for either identifier on either leg. Forward the first non-inventory frame with fresh inventory held and require the same scan to pass while the start still waits. Replay genuinely retained old inventory and require the start gate to stay closed. Then apply the fresh snapshot and require the queued start once. Capture the two marks and the accepted number. In the waiting-stream control, require fresh reporting and start permission only after approval. Reuse the existing occupied-permit regression for three occupied send slots. (logic-r1 3) |
| `ServerBehindUnknownStart` | Capture before creation. Commit and acknowledge a real start with a child, then restore while the group lives. Observe the raised mark, fresh inventory, exact cleanup and start refusal while teardown is held. Require exit and matching release before the next reservation. For the queued variant, restore a second image from the same baseline containing an accepted project and its prepared claim. Use `BeforeCommandSend` to prove both handoff and dispatch false with no wire frame. Cancel and join the writer before capture. The queued start keeps its order and the client refuses in the held checkout. In a client-behind reset control, a handed offer instead ends as `history_restored` and is never reoffered. (critic-r1 4, critic-r1 9, logic-r1 10) |
| `MissingRecordedStart` | For absent, snapshot a living lead before release. Acknowledge the real release, then restore the server with the client alive. For dead, hold `before-release-buffered` after independently observing group exit and reconnect the same run with its exact dead entry. (seam 4) Confirm both were live on the server before fresh apply. Require `AGENT_FAILURE_REASON_PROCESS_NOT_REPORTED`, one `THREAD_NOTE_KIND_AGENT_FAILED` on the active turn, a cleanup request and the existing hold. Apply a newly confirmed release in the absent case and the held release in the dead case. A matching live start stays live. An older run-change failure, final state or first producer remains authoritative. |

Stack writes `captureSprintFiveSnapshot(t *testing.T, server *servertest.Server) string` and `restoreSprintFiveSnapshot(t *testing.T, server *servertest.Server, snapshot string)`. Item 5 supplies them and items 5 and 6 call them. Capture stops the server, closes observers and dumps the whole private database in custom format. Restore stops the server, replaces its saved objects in one transaction and restarts on the same address and key. Open fresh observers. Freeze `TestSprintFiveSnapshotControl` with a receipt, command sequence and mark in one image. Commit a later change, restore and require the original values and no later change. Use the PostgreSQL tools on the host. For client restore, stop it and replace just its same-format history. (logic-r1 10)

This item is risky at admission and cleanup. Accept retained inventory, skip the first-frame wait after a lost Welcome, permit a start while unknown cleanup is outstanding, release on inventory absence or ignore missing liveness in separate trials. Require the corresponding locked gate, renewal, hold or failure-note assertion to go red.

**Item 6. Prove which evidence survives either history repair.** This medium infrastructure item owns `stack/infra`. It follows items 1 and 2 and item 5's frozen snapshot control. It can run beside item 7 and the independent held-start scenarios. It covers the five local restore effects, A7–A8 and A11–A12, H3–H5, H7–H8 and H13, and foundation R4, R6–R8 and R10.

Create `src/linktest/sprint_five_history_test.go`. Write `TestSprintFiveHistoryEffects` first. Each missing ledger, state or note observation is a failing assertion on the baseline. Pin the original command, turn, run, operation and key before changing history. Arrange held event and result gates independently and wait for the durable handoff or staged row. Read known ledger results directly in the disposable fixture and read domain behavior through authenticated watches and actions. Check the same values through a lost Welcome and another reconnect. Build and verify the five local restore effects from the design now. Keep the two machine bell kinds. Apply any later owner-approved screen or wording change as a follow-up to the affected Website assertions. (seam 10)

| Subcase | Required observation |
|---|---|
| `StartWithRetainedEvidence` | Make a client-behind reset with a real retained matching start report and text within the replayed suffix, followed by a missing awaited event. The command's stored outcome stays the known one. The matching start and text apply once before inference. Repeat with a lead already failed by timeout to show a first late producer binding permits historical text without changing finality, branch or hold. A changed-run subcase preserves the prior run-change failure. |
| `StartWithoutEvidence` | Make the handed `StartAgent` unresolved at the fresh-report cutoff, after a repair. Require the actual `history_restored` ledger outcome, a before-start failure with `AGENT_FAILURE_REASON_HISTORY_RESTORED` when still starting, and one `THREAD_NOTE_KIND_AGENT_FAILED` on turn 1. Keep the project, cleanup request and hold until a matching report. Offer no replacement start by reusing the prior key. Agents owns the ordinary done result without an applied `AgentStarted` control, including start failure and preserved hold. (logic-r1 6) |
| `KnownDoneAcrossRaisedMark` | Stage a real known done `Prompt` whose awaited event belongs to a different lead. Verify the durable staged row and hold that event off application. Capture the entire database at this boundary. Restart, forward the awaited event and wait for the client to persist its acknowledgement. Restore the staged image with the live client unchanged. The next admission raises the mark to the announced floor and settles the command as done while fresh inventory is held. Require the exact healthy turn and hold to remain. Deliver its matching `TurnEnded` and observe idle. Agents owns the equivalent done `CancelTurn` control. (logic-r1 10) |
| `LostPromptResult` | With a healthy exact start, hold a real handed prompt's result and independently record its still-active turn. Force a same-run client-behind comparison using only the disposable server mark. Hold fresh inventory and observe the `history_restored` ledger outcome with no new local note. Lose Welcome and require the same ledger and absence again on redial. Release retained evidence and then fresh inventory separately. Only after fresh apply require exactly one `THREAD_NOTE_KIND_HISTORY_RESTORED` on the unresolved turn. Require no reoffer of the original command. (logic-r1 6) |
| `LostCancellationTerminal` | Observe the exact scripted turn end and actual numbered `TurnEnded`. Hold the report and result separately. Close the leg and set the disposable server mark above the event. Correlate Hello, Welcome and durable adoption before any new frame. Repeat the lost-Welcome ledger and absent-note checks. Release retained evidence, then fresh inventory. Only its apply adds one `THREAD_NOTE_KIND_CANCELLATION_UNCONFIRMED` on the unresolved reply. The Website keeps Stop this reply available while that reply is active. (seam 10) Preserve the active turn and hold. A fresh keyed cancellation uses a new identifier and re-reports the exact end or confirms teardown with no known successor. Only that evidence ends the active state. A retained end or stale turn gets no extra note or end. (critic-r1 5, logic-r1 6) |
| `LostStopAndCreation` | Restore after a handed StopAgent with no result. Observe the same requester, `Agent.stopping` and hold until a fresh stop identifier and matching cleanup. Agents owns two nonconfirming replacements. Separately make a handed `MakeRepository` lack a report after repair. Before the cutoff the keyed operation is open. Afterwards it returns `deadline_exceeded` with *The outcome of the folder request is unknown.* A matching late report before retirement resolves it on the same key without replacing its original ledger outcome. Include another otherwise valid report with a different operation or command as a negative correlation control. |
| `DescriptionAndBell` | A lost `DescribeHarness` leaves the latest usable choice intact when fresh `HarnessesFound` still lists that harness. A later valid `HarnessesFound` without it, or a newer matching refusal, clears selectability. `AgentStarts` is the reconciliation cutoff evidence. (critic-r1 6) Keep the five new actions and DescribeHarness off the machine's `failed_requests` list. An existing handed scan or restart that ends `history_restored` is the positive control. |

Rerun the paired H cases in the primary matrix. Keep H5's waiting reply ahead of its usual deadline, H8's stable failure identity and time, and H13's two independent reset causes.

This item is risky because the ledger and local evidence need distinct cutoffs. Settle local effects at admission, repeat them on a later Welcome, synthesize idle from done, drop a known outcome, and release from a stop result in separate trials. The retained evidence, note count, turn, outcome or hold assertion must fail respectively. A mutation that lists the new requests on the bell must fail the projection check even when their local effects remain correct.

**Item 7. Prove that repository creation and harness choices survive the link.** This medium infrastructure item owns `stack/infra`. It follows item 2 and can run beside items 3–6. It covers A17–A19, repository facts and harness choices, and foundation R4, R6, R8 and R10.

Create `src/linktest/sprint_five_repository_test.go` and `src/linktest/sprint_five_choices_test.go`. Write `TestSprintFiveRepository` and `TestSprintFiveHarnessChoices` first. The baseline fails on the missing create route or the absent usable choice. Run these cases.

| Subcase | Required observation |
|---|---|
| `Repository/CreateAndFirstCommit` | Require captured `MakeRepository.expected_root` to equal the applied `Facts.repository_root`. Require the exact direct child, unborn and clean `main`, both saved branches `main`, no origin or first commit and `remote_omitted=false`. Existing names and links return `already_exists`. Traversal returns `invalid_argument`. Hold `before-repository-root-recheck` for the exact command, change the opened configured root and release the checkpoint. Require the fixed path refusal and unchanged sentinels. Runner supplies the lock-free checkpoint and Stack drives the race. (seam 4) Stack makes the first commit in the observed held checkout. Confirm it on release and start a second lead in the same checkout. Projects verifies conflicting evidence. (logic-r1 8) |
| `Repository/LostReport` and `/LateReport` | At `after-repository-created` for the exact command, kill the client before numbering. The original key returns a settled unknown outcome and `AddRepository` attaches the checkout. In the late variant, hold the same checkpoint. (seam 4) Age the private command to the real sweep and distinguish a settled unknown from an in-call timeout. Release before retirement. Test report-before-attach and attach-before-report. Both retain identity, later facts, the live hold and the original key. Projects tests mismatched reports. |
| `Repository/SelectionAndCapacity` | Save two checkouts for the same repository on one machine. Observe the lowest saved folder identifier selected in byte order. With the selected folder held, a fresh project returns `already_exists` and never launches in the second. A separate repository and fixture with a machine limit of one gets `resource_exhausted` with *The machine has reached its agent limit.* when a live or failed-held lead counts. Check the count in the machine watch. Release by matching cleanup and create one new lead. Use a lost `CreateProject` reply to prove one project, lead, goal, hold and start. Require Projects 2's isolated outbox-insert fault and `TestCreateProjectIntegratedAtomicity` in Agents 8–9. The joined app proof uses a disposable `BEFORE UPDATE OF start_id` bind fault after the real enqueue, leaves no committed rows or feed, and retries the same key. Those owners also prove the 262,144-byte protected request and 32,768-byte goal or message boundaries. Stack consumes the proofs. (seam 11) Stack keeps paired creation, lost reply, capacity and choices, and uses no cross-part rollback seam. (critic-r1 9, logic-r1 10) |
| `HarnessChoices/CutAndUnusable` | Script a signed-in choice list that exceeds the encoded description budget. Capture the encoded `HarnessDescription` and its cut flag. Accept the valid 32,768-byte encoded nested `HarnessDescription` including `cut` when its enclosing report is larger. Consume a decodable event with a 32,769-byte received description without applying choice changes. Keep the complete Event and outer link limit independent. Measure the nested description, enclosing report, complete Event and outer frame separately. The reference layout measures 32,818 / 32,852 / 32,856 bytes for report / Event / Open with a 32,768-byte description. At one byte over, assert mark advance for the exact event number and the same saved choice and watch state. The 49,152-byte Command or Event and 65,536-byte link frame caps keep their own controls in Link. (seam 5) Require whole entries with the recognized mode and default priorities, and the same usable choice through `WatchHarnessChoices`. Start with defaults and once with a still-advertised explicit choice. Refuse an explicit choice cut from the description. A newer matching refusal produces an unusable entry. Runner and Agents own the signed-out and scan controls. Record actual starter choices and stable machine-harness identity. |

This item is risky because a late write can replace saved identity or drop a hold. Make a late report create a second folder identity, use a fallback folder while the selected one is held and count a failed-held lead as free. Require the corresponding acceptance assertions to fail. Remove the cut flag or keep the old selectable choice after a newer refusal. Require the description and fresh-action assertions to fail. Charge the whole report to the nested cap and require the exact-boundary control to fail. Apply the decodable oversized description and require the unchanged-choice assertion to fail. (seam 5)

**Design artifacts.** Use the [history design](../../../docs/specs/2026-11-28-server-authority-on-history-design.md), the [contract fold](../../../.foundry/go-rewrite/results/fold-go-s5-contract-r1.md) and the [running-agent design](../../../docs/specs/2026-11-27-running-an-agent-design.md) for the comparisons, effect cutoff and folder evidence.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A test accidentally repairs a shared store or overwrites open client state. | High | Own a disposable database and client history and verify identity before restoring. Stop the relevant owner before replacing its data. |
| A reset test only observes acknowledgement and misses an incorrect durable effect. | High | Check the command row and watch data or the keyed response on both sides of each barrier. |
| A late report silently changes a live folder identity or releases a checkout. | High | Keep an independent live hold and verify the original identifiers and actual process state. |

**Verify.** Workers compile `go test ./src/linktest -run '^$'`. The host runs `deploy/test/with-postgres.sh -- go test -race -count=2 -timeout 40m ./src/linktest -run '^(TestSprintFive(SnapshotControl|HeldStarts|HistoryEffects|Repository|HarnessChoices)|TestServerAuthorityOnHistory.*|TestSprintFour.*)$'` and the ordering mutations. The host must be able to dump and restore the fixture database. Freeze the snapshot control first.

**WS-4: The deployed stack and the installed service prove the visible path**

The automated check uses an isolated stack and a local scripted agent. A signed-in production adapter and the native client service are separate owner observations. The installed proof uses the existing website and records how the real session looks after a reload.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 8 | The exact candidate's deployed website discovers both services, streams real server records through the proxy, and preserves them through a restart. Current Transport Layer Security (TLS) pinning and the Sprint 4 repository checks still pass. | `checks-s5.sh --assertions`, `TestSprintFiveDeployed`, the live certificate gate and the selected deployed foundation and Sprint 4 checks. |
| 8 | The wrong digest executes no local marker. The right digest starts the scripted program through the same production load and launch path used by the service. | `TestSprintFiveDeployed/AdapterDigest`. |
| 9 | The signed-in owner observes two answers, cancels a separate reply, reloads and stops the idle lead. | Owner step A22 in `deploy/test/README-s5.md`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 8 | Drive a private deployed stack through the public procedures and read its watch streams. | New `src/linktest/sprint_five_deployed_test.go` follows `sprint_four_projects_test.go` at `projectService` and item 2's fixture. |
| 9 | Write the A22 walkthrough and its ordered evidence check. Link the independent adapter preflight. | New `deploy/test/README-s5.md` follows `deploy/test/README-s4.md` at Run the deployed check for R14 and `deploy/README.md` at the client service instructions. New `deploy/test/checks-s5-guide-test.sh` follows `deploy/test/sprint4-fixture-test.sh` at its shell assertion runner. |

**Item 8. Exercise the current candidate through the deployed proxy.** This medium infrastructure item owns `stack/infra`. It follows items 1–3 and the registered server services. Fixture assertions can be drafted beside item 1, and the owner guide can be drafted beside this item. It covers the automated portion of A14 and A22, Sprint 4 R1, R2, R4 and R11–R13, and foundation C1, C3, C7, C9–C13 and R10.

Create `src/linktest/sprint_five_deployed_test.go` and reuse item 1's launcher. Stack writes `TestSprintFiveDeployed` and the launcher runs it in full mode. Before the case runs require the driver's candidate ownership record and one non-skipped result. Use a closed fixture environment, an explicit local script and its expected Secure Hash Algorithm 256-bit digest (SHA-256). Call the real client through item 3's production guard entry. Run from locally preprovisioned artifacts.

| Frozen test | Acceptance observations |
|---|---|
| `TestSprintFiveDeployed/Lead` | Require real `GetServer` on the owned proxy, website revision 1, `sample=false` and both service names. A missing session gets `unauthenticated` and *Sign in to continue.* Sign in and open the protected watches. Enroll with a fresh token and approve through the proxy. Match the machine across Welcome, applied root, fresh inventory and usable choice. Protected repository creation proves root readiness. Protected project creation proves inventory and choices. Watch the returned lead and project and two steps of growth. Restart only the server and reopen the thread on the same proxy. Require the saved answer once, the same hold, fresh Welcome and inventory, then stop with confirmed release. The first missing discovery or readiness observation fails baseline. (logic-r1 7) |
| `TestSprintFiveDeployed/AdapterDigest` | Start both controls with the production verifier and guarded launch path the service uses, under the disposable fixture account settings. Stack sets `Options.Runner.AdapterSHA256` to the calculated matching or wrong `[32]byte` value for the same local executable. (seam 3) The wrong digest leaves the executable marker absent, offers no usable description and spawns no adapter child. The matching digest opens the scripted session and writes the marker after initialization. The baseline fails on the missing matching-digest launch. The independent adapter preflight covers the installed native service account on each platform. (critic-r1 8, logic-r1 9) |

This item is risky at the proxy and adapter launch. Advertise only one service, omit proxy stream forwarding and allow a mismatched digest in separate fixture trials. Require the discovery, growth and marker assertions respectively to fail.

**Item 9. Give the owner an installed proof that can be repeated.** This low infrastructure item owns `stack/infra`. It can run beside item 8. The walkthrough executes after item 8. It covers A22, the R14 regression and the five visible changes approved on 2026-11-28. It uses foundation D8, D14, C1 and C7.

Create `deploy/test/README-s5.md` and `deploy/test/checks-s5-guide-test.sh`. Stack writes the guide and its assertion command. The owner reads the guide and the assertion command reads the ordered step labels. Freeze `complete`, `missing-native-start`, `missing-reload` and `reordered-reload`. The headings stay in the negative fixtures. Under the adapter preflight reference require the step label `Native service start`. Under `A22. First real lead`, require `First answer`, `Second answer`, `Cancel a separate reply`, `Idle after cancel`, `Reload the project` and `Stop the lead` in order. Require the fixed diagnostic `The guide lacks the native service start evidence step.` or `The guide lacks the required browser evidence order.` for the matching mutation. The complete case exits zero. (critic-r1 10, logic-r1 11)

**Adapter preflight, outside the work items.** Client Runner writes the Linux and macOS procedure before choosing packaging. For each installed service account it records candidate commit, platform, packaging, adapter version, verified digest, a signed-in session opening and an answer. If the self-contained adapter fails, Runner identifies affected items and its fallback. The orchestrator asks the owner who runs it and records each platform as pending until observed. Runner 3–6 freeze recipe-dependent tests after the operator records the preflight and the platform recipe. Their fixture preparation and recipe-independent tests may proceed. The guide links to Runner's procedure and records the native results separately from A22 and the private smoke. (critic-r1 7, logic-r1 11) (seam 12)

For A22, add a real repository from the deployed browser and confirm its fields on the Machines page and from the sidebar. Create a lead in New project and observe the actual project, saved goal and growing first answer. Wait for idle, send a second message and observe its complete answer. Ask for a separate, long reply. Cancel while it is active and require the cancellation note. Wait for idle, reload the same address, then verify the saved goal, answers and note. Stop the idle lead from its menu and observe Stopping followed by stopped after confirmed exit. Record the candidate and release of the checkout. The deployed stack is the owner's step. (critic-r1 7)

**Design artifacts.** Use the [five approved visible changes](../../../docs/specs/2026-11-27-running-an-agent-design.md#the-website-in-sprint-5) and the [stack design](../../../docs/specs/2026-11-25-go-rewrite-foundation-design.md#the-compose-stack).

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A smoke check reaches the wrong stack or current deployment records disappear on restart. | High | Verify ownership before each lifecycle action. Compare protected and public observations with the exact candidate's saved identities. |
| A local program passes the scripted scenario while the installed user cannot open a signed-in session. | High | Require the owner preflight by platform and the real A22 observation separately. Record unavailable platform evidence as pending. |

**Verify.** Workers run `bash -n deploy/test/checks-s5.sh`, `bash deploy/test/checks-s5.sh --assertions`, `bash deploy/test/checks-s5-guide-test.sh` and compile the deployed test when dependencies are present. The orchestrator runs `bash deploy/test/checks-s5.sh "$candidate"` on the host with local Compose, PostgreSQL, OpenBao and a browser. Require each deployed case to pass. Run `bash deploy/test/checks-s4.sh --only R1,R2,R4,R12,R13` and `bash deploy/test/checks.sh --only C1,C2,C3,C4,C5,C6,C7,C8,C9,C10,C11,C13` through that owned stack with closed client discovery. Run `deploy/test/with-postgres.sh -- bash deploy/test/checks.sh --only C12` with the existing repository mutation hook. The active R11 proof is the signed refusal and fresh-format replay in item 1. Old installed upgrade evidence stays archived. (critic-r1 11, logic-r1 2) Record A22 and Sprint 4 R14 as owner evidence, pending until observed.

**Rollout detail for step 4.** Run the automated gates on the reviewed commit and images. Record the candidate, revisions and outcomes. Keep the owner's private session and address out of the handoff.

**Check assignment across the parts**

The primary observation in each row decides that check. Supporting observations preserve the existing proof boundaries. The private scripted smoke, the new revision 3 restore scenarios and the adapter preflight are separate from the numbered proofs. (critic-r1 8, logic-r1 9)

| Check | Accountable proof and passing observation | Supporting observation |
|---|---|---|
| A1 | `TestSprintFiveConversation` observes the one exact launch and two increases of the same saved answer. | Runner verifies option translation. |
| A2 | `TestSprintFiveConversation` observes the whole immediate answer once, then idle. | Runner verifies start before output. |
| A3 | `TestSprintFiveConversation` observes two accepted messages and one replayed reply with no new turn. | Agents verifies precedence and atomic prompt storage. |
| A4 | `TestSprintFiveConversation` observes exact-turn cancellation, an unwritten prompt withheld and a successor unaffected. | Runner verifies cancellation locally. |
| A5 | `TestSprintFiveTermination/CancelIgnored` observes grace, group exit, failure and matching release. | `TestSprintFiveTermination/CancelIgnoredWhileFull` observes the same wall-clock deadline with a parked reader. Runner separately bounds delivery of a blocked cancel frame. (seam 12) |
| A6 | `TestSprintFiveTermination` observes running stop, zero spawn after the stop latch and offline delivery. | Agents verifies attributed intent. |
| A7 | `TestSprintFiveTermination/ExpiredStop` observes expiry and a fresh attempt that ends the group. | Agents verifies two nonconfirming replacements. |
| A8 | `TestSprintFiveOutput/AppliedAckLost` observes the same saved text once after restart. | Link and Runner verify replay ordering. |
| A9 | `TestSprintFiveClientRestart` observes three kills and clean groups before replacement Hello. | Runner verifies native guard behavior. |
| A10 | `TestSprintFiveClientRestart/StartNotSent` observes one later launch, an uninterrupted hold and the same identifier. | Link verifies the handoff boundary. |
| A11 | `TestSprintFiveClientRestart/StartTimeoutUnsent` observes starting, timeout, refusal and verified release. | Agents verifies the sweep boundary. |
| A12 | `TestSprintFiveClientRestart/StartTimeoutRetained` observes late start without revival and exit before release. | Item 6 checks the restore variant. |
| A13 | `TestSprintFivePermission` observes mode before goal, default `auto`, both refusal paths and stored notes. | Website verifies saved and default permission inputs. |
| A14 | `TestSprintFiveDeployed/AdapterDigest` observes no marker with the wrong digest and actual start with the right digest through the production service launch path. | Runner owns loader tests. The adapter preflight proves native packaging separately. |
| A15 | `TestSprintFiveOutputFilter` observes masking in persisted, visible and diagnostic records and path refusal. | Runner verifies the filter across boundaries. |
| A16 | `TestSprintFiveOutput/BackpressureThenDrain` compares exact output after drain. `TestSprintFiveOutput/StopWhileFull` verifies stop after observed saturation. | Stack reads durable occupancy separately from Runner's parked-reader signal and observes cumulative accepted bytes. (seam 4) |
| A17 | `TestSprintFiveRepository` observes confined creation, lost report, original key and manual attachment to the same checkout. | Runner owns the stale-root fixture. Projects verifies late evidence. Website scripts the exact unknown outcome through Add to, then checks the returned repository, same machine and restored goal in New project. (logic-r1 8) |
| A18 | `TestSprintFiveHarnessChoices` observes a cut usable list, the exact nested-size acceptance and the one-byte-over event consumed without a choice change. It observes a newer refusal making the choice unusable. | Runner and Agents verify sizing, priority and signed-out and absent-harness controls. Link verifies the outer caps independently. (seam 5) |
| A19 | `TestSprintFiveRepository/SelectionAndCapacity` observes capacity refusal and successful creation after release. | Projects verifies transactional rollback and Agents verifies the count. |
| A20 | Website's `lead stays working until the answer is shown` in `agent-views.spec.ts` observes working until the final thread update, including after watch replacement. | Agents verifies ordered rereads and the empty snapshot. |
| A21 | `TestSprintFiveTermination/RemoveWorkingMachine` observes the retained project and failed lead, then the returning client ends the group. | Agents and Projects verify the large removal fixture and bounded publication. |
| A22 | The owner runs `A22. First real lead` in `deploy/test/README-s5.md` and observes both responses, separate cancellation, reload and idle stop. | `TestSprintFiveDeployed/Lead` is the private scripted smoke. |
| H1 | `TestServerAuthorityOnHistory/H1` observes same-format older client history repair. | Item 5 covers fresh held starts. |
| H2 | `TestServerAuthorityOnHistory/H2` observes a missing file recover with intact identity. | Runner verifies store creation. |
| H3 | `TestServerAuthorityOnHistoryCommands/H3` observes no reoffer of the handed scan, completion of the queued scan and dismissal of the old bell entry while the later retry is held at the relay. | Server verifies projections. (seam 9) |
| H4 | `TestServerAuthorityOnHistoryCommands/H4` observes no repeated restart. | Server verifies projections. |
| H5 | `TestServerAuthorityOnHistoryCommands/H5` observes the known staged `interrupted` outcome settle before held reports are released and the original reportless look fail before its wait limit. | Item 6 checks deferred lead effects. (seam 9) |
| H6 | `TestServerAuthorityOnHistory/H6` observes retained replay on the current pair. | Item 4 checks exact text replay. |
| H7 | `TestServerAuthorityOnHistory/H7` observes mark raise and Online. | Item 5 checks the unknown-start restore. |
| H8 | `TestServerAuthorityOnHistoryCommands/H8/LostWelcome` and `TestServerAuthorityOnHistoryCommands/H8/WithPendingSetState` observe the stable bell identity and ordinary handoff blocked before the post-Welcome frame, with the standing exception. | Item 5 independently withholds first frame and fresh inventory. (seam 9) |
| H9 | `TestRevisionThreeProofAndRunAdmission` in `admission_v2_test.go` observes `invalid_argument` for both ranges. | The paired revision refusal keeps the signed admission control. |
| H10 | `TestSprintFourCorruptRequiredHistoryStops` observes the fixed diagnostic and terminal exit. | Runner verifies store validation before modification. |
| H11 | Website's `failed-machine-requests.spec.ts` observes the status and reason absent. | Server verifies retired fields and projection. |
| H12 | Website's `real agents keep the history bell limited to machine requests` in `agent-workspace.spec.ts` observes the bell, retry call and entry and count disappearing after the retry update. An untouched second case remains visible after advancing only the browser clock and leaves when the server update arrives. | Server proves real ten-minute expiry and same-kind supersession from its clock by observing the protected projection. (critic-r1 8, logic-r1 9) |
| H13 | `TestServerAuthorityOnHistoryCommands/H13/WaitingResult` observes staged `interrupted` settle at the unchanged mark. `TestServerAuthorityOnHistoryCommands/H13/PendingRun` isolates the pending-run boundary and observes the original queued scan complete after the first client frame on retry. | Link verifies the individual predicates. (seam 9) |

The orchestrator or a browser-capable worker runs `pnpm --filter @lgtm/frontend exec playwright test`. Require A20, H11 and H12, session teardown, both actual sample replies in `e2e/repository-discovery.spec.ts` and the ProjectService-only control. Both sample replies have website revision 1, `sample=true`, no `lgtm.v1.AgentService` and working sample actions. The Go composition tests require protected `CreateProject` and `SendMessage` at the exact decoded limit and one byte over in binary and escaped JavaScript Object Notation (JSON). Link's `TestSprintFiveLinkFrameBudgets` keeps independent wire, decompressed and command and event caps. Build and verify the five local restore effects from the design now. Keep the two machine bell kinds. Apply any later owner-approved screen or wording change as a follow-up to the affected Website assertions. (seam 10)

**Sprint 4 and foundation regression assignments**

| Source | Required evidence on the release candidate |
|---|---|
| Sprint 4 R1–R4 and R12 | Existing paired project and folder settlement tests plus deployed R1, R2, R4 and R12. Keep a protected real watch and repository identity on removal. |
| Sprint 4 R5–R10 | Existing `TestSprintFourReceiptReplay`, `TestSprintFourPendingRun`, `TestSprintFourFolderSettlement` and `TestSprintFourWaitingReplay` families under the full paired gate. Cover lost reply, retained FolderSeen before interrupted outcome, expired undelivered operation, commit order, saturated run gate and staged result. Use the newer history expectations where applicable. |
| Sprint 4 R11 | Keep the signed revision 1 refusal and add signed revision 2 refusal on the current pair. Keep the revision 1 to 2 upgrade fixtures and their pinned proof as history. Prove current-format receipt and replay in item 1. |
| Sprint 4 R13–R14 | Browser discovery and simulation in both sample modes plus deployed R13. The owner performs R14 during item 9. |
| Foundation C1–C5 and C13 | Existing stack, session and vault proofs. The live candidate reuses the Sprint 4 fixture checks and its same-origin sign-in. Existing vault proofs continue to use the private stack. |
| Foundation C6–C11 | Existing paired presence, enrollment, authentication and replay tests, the certificate gate and the revision cutover. A8 and A21 exercise server restart and removal during an actual lead. |
| Foundation C12 | Full Go gate from step 3 with real PostgreSQL, including the existing feed-order mutation evidence. |

**Open design questions**

| Question | Disposition |
|---|---|
| Can the self-contained adapter see the installed sign-in under the service user? | Runner chooses packaging after the independent Linux and macOS adapter preflight. Each platform stays pending until its result is recorded. |
| What happens to a staged result when its awaited history was lost? | The amended History design settles the link outcome. Item 6 checks the deferred domain cutoff and owned local effects. |
| Where do the five lost-action messages appear? | Build and verify the five local restore effects from the design now. Keep the two machine bell kinds. Apply any later owner-approved screen or wording change as a follow-up to the affected Website assertions. (seam 10) |
| Can an identical-commit directory replacement at the same canonical path be detected after attachment? | Projects and Runner verify the opened directory and guard. File identity from attachment to a later open is a follow-up issue. |
| How does a message steer a running turn? | Sprint 6. The paired suite exercises refusal while working and exact-turn cancellation. |
| Does the provider sandbox still apply through ACP? | The tools-secrets design owns it. The Sprint 5 release retains the designed output filter boundary. |

</details>

<details><summary><b>Traceability (gate 4)</b></summary>

The source universe is the task deliverables and boundaries, the foundation decisions D1–D23, rules R1–R11 and checks C1–C13 in document order, the running-agent design's Sprint 4 release checks R1–R14, its common rules and Sprint 5 sections and checks A1–A22, the History design's six decisions and H1–H13, the Sprint 5 contract plan and fold's stack requests, the two round-3 design review closing lists, build loop phase 4, issues 1632–1635, the assigned [Sprint 5 seams](../../epics/go-rewrite/sprint-5-seams.md) and the numbered decisions in [decisions.md](decisions.md). (seam 3) (seam 4) (seam 5) (seam 8) (seam 9) (seam 10) (seam 11) (seam 12) Foundation rule labels and Sprint 4 release labels use the same prefix. Each reference specifies its source when the context could be ambiguous.

| Source item | Workstream | Status |
|---|---|---|
| Foundation D1–D5, D7–D8, D11 and D15–D17. Foundation R1–R8 and R10–R11. | WS-1, WS-2, WS-3, WS-4 | Test the agreed contracts, Go parts, real database, session, ordered watches and stored link. Keep ownership and copying rules. |
| Foundation D6, D9–D10, D12–D14 and D18–D23. Foundation R9. | WS-2, WS-4 | Use the designed filter, fixture-local client and installed account, and preserve the existing vault proof. Steering, credential distribution, additional processes outside the guard, memory, relocation, product port routing and investigation behavior remain with their later designs. |
| Foundation C1–C13 and Sprint 4 R1–R14. | WS-1, WS-3, WS-4 | The regression table names the retained gate, active refusal or pinned historical evidence for every check. |
| Common running-agent rules. | WS-1, WS-2, WS-3 | Match the four identities, measure frame and semantic budgets, check recorded outcomes, replay before commands and apply the filter before reporting. |
| Sprint 5 link and procedures, stored outcomes, runner, checkout, ordered output, choices, repository, removal, state and website sections. A1–A22. | WS-1, WS-2, WS-3, WS-4 | The check-assignment table covers every A check. Open questions above assign the later decisions. |
| History decisions 1–6 and H1–H13. | WS-1, WS-3, WS-4 | Preserve the amended comparison in revision 3. Check the two mark directions, missing and corrupt state, first-frame and staged-result fences, and scan and restart projection. |
| Contract plan and fold stack request. | WS-1, WS-2, WS-3, WS-4 | Use generated names, one fixture cutover, clean frozen baseline change, the two restore directions, held child, retained output, same-run lost terminal event and unrelated awaited event. |
| Round-3 logic and fit closing lists. | WS-1, WS-2, WS-3, WS-4 | Saturated permits, complete output with multibyte rollover, full-buffer stop, lost create reply and rollback, and real unborn Git proof are integrated. Composition startup, bounded watches, sample transports, protected limits, selected view inventory, scrolling and late replies are assigned to their part owners. Native preflight belongs to the owner. The review's earlier labels refer to different scenarios, so the final design numbers govern. |
| Sprint 5 seams 3, 4, 5, 8, 9, 10, 11 and 12. | WS-1, WS-2, WS-3, WS-4 | Items 1–4, 6–8 and the acceptance and rollout tables carry the numbered amendments. (seam 3) (seam 4) (seam 5) (seam 8) (seam 9) (seam 10) (seam 11) (seam 12) |
| Build loop phase 4, issues 1632–1635, and decisions 1–29. | WS-1, WS-2, WS-3, WS-4 | Use tests-first written checks, separate test writer and builder, exact-commit reports, scoped parts, PostgreSQL, the stack's certificate boundary and low or medium sizing. Record the same-vendor exception. |

</details>

<details><summary><b>Guardrails triggered (gate 9)</b></summary>

| Repository rule | How the plan satisfies it |
|---|---|
| `AGENTS.md` places cross-part messages in the contract and keeps the old engine for reference. | Use the folded generated names. Edit the paired-test and deployment folders. Requests for other changes go to their owners. |
| `AGENTS.md` requires third-party credit and records problems in the issue list. | Reuse local fixtures. Plan no copied code. Pass the same-path identity follow-up and any new discoveries to the orchestrator for the issue list. |
| `AGENTS.md` requires dated decisions, private-detail checks and pull-request integration. | Keep paths repository-relative and use synthetic data. The orchestrator owns landing. |
| Foundation R3–R10 require owned tables, stored commands, shared watches, fixed errors and real-program evidence. | Tests use ordinary protected entry points. Scoped observation and fault setup use only disposable fixture data. Maintain real process and database evidence on the host. |
| The task permits only `src/linktest/` and `deploy/` builds. | Assign the test package and deployment items to `stack/infra`. The task grants the paired-folder launch scope. The orchestrator records it before dispatch. (seam 11) |
| Phase 4 freezes the tests before building. | Freeze each named test, fixture and any approved fixture updates before the corresponding builder begins. A red assertion must reach the expected observation. A compile failure or infrastructure skip is insufficient. For an integrated proof whose assertion is already green, use its focused mutation for the red control and preserve the existing positive result. Run each risky mutation on a disposable branch. Record the initial assertion, clean commit result, mutation and exact failing assertion. The orchestrator runs host-only evidence. |

</details>

<details><summary><b>Execution sizing (gate 10)</b></summary>

| Unit | Work area | Scope | Complexity | Why this complexity | Attack pass | Depends on |
|---|---|---|---|---|---|---|
| 1 | infra | `stack/infra` | medium | It updates assertions and measured baselines [in the existing paired fixtures](scouting.md) and reuses the launcher and certificate collector. (seam 8) (seam 9) | Yes | Draft beside 2 and 8 after the contract. Cutover requires item 2's relay observer, Runner 9, Link 1–9, Projects hooks and Agents 9. (seam 11) |
| 2 | infra | `stack/infra` | medium | It reuses Runner's scripted executable and freezes a relay control before the conversation cases. | Yes | Generated contract. Draft beside 1. |
| 3 | infra | `stack/infra` | medium | It reuses Runner's guard dispatch and existing paired fixtures. Part tests own boundary-only cases. | Yes | 2 and runtime hooks. Parallel with 4 and 7. |
| 4 | infra | `stack/infra` | medium | It compares the existing event buffer and watch to independently controlled output. | Yes | 2 and runner fixture controls. Parallel with 3 and 7. |
| 5 | infra | `stack/infra` | medium | One reusable whole-database image control supports the three held-start scenarios. | Yes | 1, 2 and runtime reconciliation. Snapshot control first. The scenarios run beside 6 and 7. |
| 6 | infra | `stack/infra` | medium | It reuses one snapshot seam and the existing ledger and replay fixtures for cutoff observations. | Yes | 1, 2 and item 5's frozen snapshot control. Parallel with 5 scenarios and 7. |
| 7 | infra | `stack/infra` | medium | It uses existing repository fixtures and two protected collection watches. | Yes | 2 and runtime creation and choice routes. Parallel with 3–6. |
| 8 | infra | `stack/infra` | medium | It uses the owned launcher, scripted fixture and real proxy without adding new stack lifecycle code. | Yes | 1–3 and server registration. Draft beside 1 and 9. |
| 9 | infra | `stack/infra` | low | It supplies a guide and ordered evidence checks for existing actions. | Yes | Draft beside 8. Owner executes A22 after item 8. |

Load. The one-vendor estimate is one planner, four plan review seats, nine test writers, nine builders and one post-build reviewer. The owner chose one vendor on 2026-11-26. The cross-vendor rule is unmet. The completed plan review has no new round before the build. The orchestrator checks the remaining allowance before dispatching the estimated 19 remaining seats. (seam 11)

The epic links the plan. The orchestrator owns the launch scope and records the task's `src/linktest/**` allowance before dispatching paired edits. (seam 11)

</details>

<details><summary><b>Attack log (gate 7, tier M)</b></summary>

| Round | New findings | Outcome |
|---|---|---|
| 1 | Two reports and 22 findings. | The [findings register](attack/round-1-findings.md) gives the dispositions. The [Sprint 5 seam report](../../epics/go-rewrite/sprint-5-seams.md) is folded through decisions 22–29. The bounded assignment sends the aligned plan straight to the build. (seam 3) (seam 4) (seam 5) (seam 8) (seam 9) (seam 10) (seam 11) (seam 12) |

</details>

## Post-build checks

- On the exact private cutover candidate, retain the actual signed refusal, revision 3 Welcome, fresh held-start report and three certificate outcomes from item 1. Run the whole-tree gate on that commit.
- Repeat the pre- and post-`AgentStarted` kills, saturated stop and saturated cancel with the independent group and accepted-byte observations from items 3 and 4. Require cleanup before replacement Hello or before restoring output credit in the corresponding case. (seam 12)
- At the maximum held-start count, abort the first fresh report transaction using `BeforeEventCommit`. Require no mark advance, acknowledgement, inferred note, hold release or start permission. Replay with cleanup and a ready sweep outstanding. Require one applied effect and one cleanup intent. Link and Agents own the durable instrumentation and Stack owns the paired scenario.
- Fail a private smoke after fixture-client launch, then rerun with another owned fixture present. Require one executed result on the second candidate and no change to the unrelated fixture's listener or volumes.
- In the owner's separate A22 observation, record the native package and platform. The original address must show both saved answers and the cancellation note after reload. The stop ends only after confirmed exit.
