---
topic: go-s5-stack-checks
status: attack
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

The owner verifies that the adapter can use the installed sign-in from the native service before its packaging is chosen. The five proposed messages after a restore use their local surfaces for this build. Scan and restart failures keep their existing bell entries.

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

1. Finish the History proofs and reserve the retired website field. Run the owner’s service-user preflight before the Runner chooses how to package the adapter.
2. Land the reviewed contract and its revision 3 freeze. Move the history comparison base to that exact freeze commit after the prior-base check passes. Rerun the gate with the new base, then complete the contract’s website steps.
3. Switch both programs and current fixtures together. Integrate project and agent behavior with its server wiring, then land the website and the dependent paired checks. Require a passing whole-tree run at each published step.
4. Run the deployed checks on the reviewed candidate. Record the owner’s real browser result before calling the sprint proven.

---
<!-- ⛔ implementation details and gate evidence below; owner overview is complete -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

**WS-1: The new link keeps the existing proofs green**

The server and client must agree on revision 3 before either lands. The old-revision refusal is a fresh signed admission check. The history proofs still run on the current pair.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 1 | The signed revision 2 peer gets the existing refusal after proof. The genuine peer receives a revision 3 Welcome. Both histories and the repository workflow pass on the current pair. | `TestLinkRevisionTwoRefusal`, the existing paired suite and the full host gate at rollout step 3. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 1 | Update active link peers and the certificate expectations. Pin the past. | `src/linktest/sprint_four_run_test.go` at `pairedScript.attempt` and `requirePairedWelcome`. `src/linktest/outbox_test.go` at `authenticateScriptedLink` and `testRevisionOneRefusal`. `deploy/test/sprint4-certificate.sh` at `certificate_offline_observation`. |

**Item 1. Switch the active paired and certificate fixtures.** This medium infrastructure item owns `stack/infra`. It has no Stack prerequisite after the generated contract and can be prepared alongside items 2 and 8. Its merge joins both program switches. It covers the Sprint 5 revision rule, the retained portion of Sprint 4 R11, History H1–H10 and H13, and foundation D7, R2, R6 and R10.

Change `src/linktest/sprint_four_run_test.go`, `src/linktest/outbox_test.go` and `deploy/test/sprint4-certificate.sh`. Change `src/linktest/commands_test.go` and `src/linktest/sprint_four_receipt_test.go` to take the revision 1 disk-read cases out of the active pair. Replace their coverage with a receipt and retained event written by the current client and replayed once against the current server. Keep the clock, invalid receipt, standing and result-watermark checks. Preserve the revision 1 signed refusal and archived revision 1 to 2 upgrade and relay fixtures with their original bytes and revisions. Run the historical live upgrade only with its reviewed revision 2 candidate. The historical archive records the mixed-version disk evidence. The new pair starts with fresh state. History restores in this plan use earlier snapshots of the **same** revision 3 format.

Write `TestLinkRevisionTwoRefusal` first in `outbox_test.go`. Enroll a disposable test key. Send a revision 2 Hello with a valid run and range. Verify the signed server challenge and send a valid signed proof. Require no Welcome, Connect `failed_precondition`, trailer `Lgtm-Link-Refusal: link_revision_mismatch` and the sentence *The server speaks revision 3 of the link.* Compare the machine's mark, generation, connection and run rows before and after. A revision 3 control must receive Welcome. This goes red on revision 2 admission. Write `TestSprintFiveCurrentReceiptReplay` in `commands_test.go` before retiring the active old fixture. Lose the receipt result and the acknowledgement of a retained scan event in separate subcases. After reconnect, verify the same identifier with the new attempt where applicable, the same result watermark on a repeated result, one applied inventory change and one scan invocation for the request. Reuse the existing exact-once observer. Freeze the certificate assertion data and update its positive evidence to require revision 3 in both Open and Welcome. The negative branch must continue to reject a phase whose proxy observations omit an actual successful Open or have an inconsistent revision.

Any active scripted Hello must report a consistent run, boundary, acknowledged number and last number. A scripted approved stream used for a start sends a fresh empty `AgentStarts` at a number above both announcement marks after replay. Maintain the exact sequencing of legacy folder proofs. Account for the added fresh report in assertions that count startup events or reserve numbered checkpoints. Change `src/linktest/sprint_four_receipt_test.go` at `drainPairedInventory` and `src/linktest/sprint_four_history_test.go` at `waitForFreshHistoryReports` to wait for the fresh inventory before reading a quiescent mark. Check their callers in `src/linktest/sprint_four_history_commands_test.go` and `src/linktest/sprint_four_project_order_test.go` with the named-report fence. In `outbox_test.go` extend the exact resumed suffix by one fresh report. Item 2 exposes the inventory in `relay_test.go` without changing the meaning of the existing scan and folder observations. Extend the outbox trace’s fresh suffix to Facts, HarnessesFound and AgentStarts in the order agreed by the client plan. Stage that observer with the cutover when needed for the active tests. Keep the waiting-stream first two replay events in `sprint_four_waiting_test.go` unchanged until the approval fence releases fresh reports. Prefer assertions on the observed marks and named reports. Preserve tests whose artificial peers check transport shape without taking part in admission.

This item is risky because signed admission and history order share the cutover. Accept revision 2 after proof and require `TestLinkRevisionTwoRefusal` to fail on the missing refusal. Permit repeated execution of the scan or acknowledgement replay to write duplicate effects and require the replay assertion to fail. Substitute a revision 2 Welcome into the current certificate fixture and require its phase assertion to fail. Record mutation and restored green observations separately.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A fixture accidentally hides the mixed-version cutover or omits a retained history case. | High | Inspect the actual trace, assert both directions' revisions and run the unfiltered suite from the integrated commit. Preserve archived wire and disk cases on their pinned candidate. |
| A startup event shifts a bare ordinal and makes a prior check observe the wrong record. | Medium | Correlate the report kind, machine, command and event number. Run the whole prior suite and compare the named H cases with the plan. |

**Verify.** A worker can run `bash -n deploy/test/sprint4-certificate.sh` and `bash deploy/test/sprint4-certificate.sh --assertions` with local shell tools. The orchestrator runs `deploy/test/with-postgres.sh -- go test -race -count=2 -timeout 40m ./src/linktest/...` on the host. Require both counts of the revision, Sprint 4 and History cases to run without skips. The orchestrator runs the live certificate gate in item 8.

**Rollout detail for steps 1–3.** Finish History H1–H13 evidence and field 19 retirement before starting the contract sequence. The baseline for the contract append is the full commit `fd44b066ce2b3ea97207d8c1c6eea78e4fa3fc3d`. The orchestrator supplies it to clean checkouts as `LGTM_LINK_BASE` and verifies it is an ancestor. The first Contract item can land separately. Test the exact integrated Contract item 2 freeze against that prior base. Compare the history record for exactly one inserted revision line and the two earlier entries at their original byte content and line numbers. On that exact landed commit, run the host gate below with the amended revision 2 base. After it passes, the orchestrator writes the full landed freeze commit to `.foundry/go-rewrite/link-base.txt` and runs the gate again with that commit as the base. Contract items 3 and 4 land in order and item 5 follows. The freeze precedes runtime rollout. The runtime cutover neither appends the record nor moves the pointer.

The orchestrator merges the staged Server Link and Client Runner revision edits and all active fixtures on one integration branch before advancing the base branch. It gates that exact commit. Server Projects, Server Agents and Website can build against the generated contract on their own branches. Integrate Server Projects and Server Agents after the Link routes and Runner actions. Put Projects before Agents on the integration branch and publish their mutually dependent runtime wiring in one green step. Land independently testable pieces earlier only when the full gate passes. Keep full-service discovery off until both services are registered. Land Website once the full server slice is green and keep the ProjectService-only behavior covered. Stage the new paired tests on their dependent runtime candidate. A worker may see red on a private build branch. The sprint branch moves only after all named checks for that step pass. Independent scripts and tests can be prepared early in separate checkouts. Only one writer changes a shared fixture at a time.

Run these commands from the repository root on the exact candidate. The orchestrator runs the PostgreSQL command on the host. Workers can run the other commands where local dependencies are present. The deployed stack and native service are separate observations in items 8 and 9.

```bash
git merge-base --is-ancestor "$LGTM_LINK_BASE" HEAD
deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$LGTM_LINK_BASE" bash scripts/check-go.sh
pnpm --filter @lgtm/api check
pnpm --filter @lgtm/frontend typecheck
pnpm --filter @lgtm/frontend build
pnpm --filter @lgtm/mock-server typecheck
node scripts/check-private.mjs
```

Require zero exits and executed database cases. Also require the Website browser run listed under the check assignment. A zero exit caused by absent database configuration or a live selector that skipped its check supplies no completion evidence.

**WS-2: The paired programs prove that a lead can answer and stop**

The test drives the real server through the same authenticated calls as the website. A real client runs a scripted program through the production Agent Client Protocol (ACP) entry path. The assertions join link delivery, saved data and operating-system observations.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 2 | A lead answers twice, handles cancellation of the exact turn and refuses permission requests as designed. | `TestSprintFiveConversation` and `TestSprintFivePermission`. |
| 3 | Real child processes disappear at cancellation, stop or crash. Requests wait for cleanup or safely resume delivery. | `TestSprintFiveTermination` and `TestSprintFiveClientRestart`. |
| 4 | Replay and buffer pressure preserve exact accepted output. Planted values stay out of durable and visible records. | `TestSprintFiveOutput` and `TestSprintFiveOutputFilter`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 2 | Add the scripted program and paired conversation fixture. | New `src/linktest/testdata/scripted-agent/{main.go,main_test.go}` follows the local fake command pattern in `command_fixture_test.go` at `installVersionProbe`. New `src/linktest/sprint_five_fixture_test.go` and `sprint_five_conversation_test.go` follow `sprint_four_projects_test.go` at `newProjectFixture` and `projectService`. `src/linktest/relay_test.go` at `recordRequest`, `recordReply` and `recordSend`. |
| 3 | Observe process exit and the real restart boundary. | New `src/linktest/sprint_five_lifecycle_test.go` follows `sprint_four_project_receipt_test.go` at `testPairedProjectInterruption`. `src/linktest/fixture_test.go` at `startClientExpecting` and `waitForClient`. |
| 4 | Compare output by byte and exercise filter and buffer pressure. | New `src/linktest/sprint_five_output_test.go` follows `outbox_test.go` at `ackGate`, `checkAudit` and `waitForAck`. |

**Item 2. Script a real conversation and observe its ordered records.** This medium infrastructure item owns `stack/infra`. It follows the generated contract. Draft the scripted executable beside item 1. Coordinate shared report observations with item 1 before its cutover. The fixture supports items 3–8. It covers A1–A4 and A13, the design's identifier and command ordering rules, and foundation D8, R5–R6 and R10.

Create the four files in the task table. Change `src/linktest/relay_test.go` and `src/linktest/command_fixture_test.go`. Build the Go scripted program from `testdata/scripted-agent` using existing module dependencies or the standard library. It is a separate, disposable executable. Its input and output are ACP frames. Give each test a private script directory with `script.json` for selected actions, an append-only `observations.jsonl` for ordered fixture checkpoints, and a `release/` directory where the driver enables named barriers. The protocol stream and control records remain distinct. Record ordered calls, session, working directory, mode, model, effort, prompt and turn-correlated cancellation, with safe fixture identifiers. The program can write promptly or at a held boundary, request permission, wait for cancellation, emit a described choice list, exit and start a passive child. An unexpected provider invocation fails the fixture. Use an explicit executable path and a closed test configuration. Use no real account, remote origin, package fetch or credential source. Run sensitive comparisons with invented values held in memory and print only fixed failures.

Expose package-local `newSprintFiveFixture(t *testing.T, options servertest.Options, controls relayControls) *sprintFiveFixture`. Extract the option-aware construction from `newCommandFixture` in `command_fixture_test.go` so both fixtures use the supplied `servertest.Options` and preserve the old default and keyed result-drop behavior. Reuse its approval flow, the signed-in cookie jar and the generated Connect service clients. Construct the watches from the same signed-in client. Extend the existing relay to observe or gate exact command attempts, numbered reports and acknowledgements on one leg. Record upstream receipts and downstream forwarding separately. Release or cancel all gates on stream close and cleanup. Use new test-only runtime seams only where a boundary cannot be observed externally. The Client Runner request proposes `clienttest.Options.Runner *clienttest.RunnerFixture`. Its input includes a local adapter path and expected Secure Hash Algorithm 256-bit (SHA-256) digest, a readable synthetic sign-in path, a private script directory, an optional buffer cap in bytes and a blocking checkpoint callback. Keep the same verification and supervision path. The helper selects the test adapter only through the external test package. A nil fixture keeps ordinary behavior. The callback sees a fixed checkpoint name, agent and start identifiers, and a number that is an event number or byte count according to the checkpoint. Return on context cancellation. The proposed signatures and checkpoint table are in the result file. The Projects and Agents plans own the rollback and deadline seams. The folded public names remain unchanged.

Write the following tests first. Start watches before releasing producer barriers. Use a fresh request key for a deliberate action and reuse the exact key and decoded body for retries. Wait on observed application and committed state or a bounded failure deadline.

| Test | First assertion and expected observations |
|---|---|
| `TestScriptedAgent` in `testdata/scripted-agent/main_test.go` | With the minimal fixture stub, the protocol driver sees no valid scripted session or action observation. Require handshake and session setup, exact ordered choices, one prompt observation, staged output, turn end, both permission replies, a child lifetime observable from the test driver, and rejection of an unexpected operation. |
| `TestSprintFiveConversation` in `sprint_five_conversation_test.go` | Start with the missing published project or scripted session. A1 uses a distinct verbatim goal, a selected saved checkout and explicit mode, model and effort. Require one goal write, the original goal item, at least two separately observed growth steps of the same answer item and idle only after the turn report. A2 uses an immediate complete reply and expects the whole answer once even when the first messages race. A3 sends a second accepted message from idle, refuses a third attempt while it is working as `failed_precondition` with *The agent is already answering.*, and repeats the second key after completion. The original `SendMessageResponse.turn` returns with no new prompt, thread user item or turn. Verify the script and thread have exactly the two accepted texts. A4 cancels a released turn, requires `THREAD_NOTE_KIND_CANCELLED` and a following ordinary message in the same session. Retrying cancellation of the old turn with a fresh key while the successor is active leaves the successor and its script trace intact. A different subcase blocks the prompt before its write and cancels that exact turn. The script receives no held prompt and the same turn gets its cancellation note. Distinguish a known stale turn from an unknown positive turn, which gets `not_found`. |
| `TestSprintFivePermission` in `sprint_five_conversation_test.go` | The first missing observation is the mode set before the goal. Test explicit mode setup and absent permission level selecting `auto`. The scripted session offers a refusal once in one subcase and no refusal option in another. Assert the corresponding refusal or cancellation reply on its side and the two masked `THREAD_NOTE_KIND_PERMISSION_REFUSED` records with expected subject, turn and order. |

This item is risky because the runner can expose the first output before its start or cancel the wrong turn. Send early output before the start, lose the keyed reply lookup, deliver the unwritten prompt after cancellation and cancel the successor with the old turn number in separate trials. Require the named conversation assertions to fail. Send an approval in place of the fixed refusal and require the permission test to fail. Pair observations with the affected component tests when the mutation crosses a test seam.

**Item 3. Prove real teardown, stop retries and client death.** This medium infrastructure item owns `stack/infra`. It follows item 2 and can run beside items 4 and 7 once the common fixture is frozen. It covers A5–A7, A9–A12 and A21, the reservation and process-guard rules, and foundation D13, R6–R7 and R10.

Create `src/linktest/sprint_five_lifecycle_test.go`. Prefer the in-process clients for reconnect and ordinary stops. For crash subcases run `TestSprintFiveClientProcess` from the same compiled test binary as a child which calls `clienttest.Run` with the disposable state. Select the helper explicitly with a private file. The parent retains the real server, PostgreSQL and relay. Kill only the known fixture client, wait for its exit and check the guard and every recorded child against process identity and group membership. Choose the next client only after the old one exits. Check group liveness at the replacement client’s pre-dial fixture checkpoint. Observe the first Hello independently at the relay after releasing that checkpoint. Do not have the parent clean up the group before this assertion. In failure cleanup, terminate only processes created by the fixture. Gates use channels in process and private checkpoint files for child processes, with deadline and cancellation handling.

Write `TestSprintFiveTermination` and `TestSprintFiveClientRestart` in this file first. The baseline fails when a requested lead cannot be observed in the script or watch. Write the child helper `TestSprintFiveClientProcess` in the same file as fixture infrastructure.

| Subcase | Required observation |
|---|---|
| `Termination/CancelIgnored` and `/StopWithChild` | The script records agent and passive child identities. For ignored cancellation, measure the ten-second grace from the delivered cancel, with a bounded scheduling margin, and require `AGENT_FAILURE_REASON_CANCEL_IGNORED`. In the stop case observe the recorded intent and `Agent.stopping` before cleanup. For both, log exit separately from report delivery. Keep `Agent.holds_folder` true until a matching release applies, even when an event acknowledgement or command result is delayed. The stop case reaches stopped only after exit. |
| `Termination/StopDuringStart` and `/StopOffline` | Hold a start at a pre-spawn checkpoint. Record a stop, release the gate and require no adapter marker or process. Replaying the exact start cannot spawn. Separately have a group running during a relay cut, request `StopAgent` while Offline, and observe one durable attributed intent and `Agent.stopping`. Reopen the same client's link and verify cleanup and the final stopped watch. |
| `Termination/StartupFailureWithChild` | Fail session setup after the adapter has created a child. At the fixture checkpoint before teardown the group is alive and the checkout is still held. Hold the release report separately and compare the numbered event with the independent group exit. A matching `AgentStartFailed` then frees the folder. Replay that start and require durable refusal and no new child. |
| `Termination/ExpiredStop` | On a connected stream, hold the first stop in the relay across its real expiry before forwarding. Keep client-to-server heartbeats flowing and verify that the machine stays connected. Use the observed command expiry as the release bound. Confirm the client declines that exact attempt without exiting the still-running group. The ledger records expired. The normal sweep or ready-stream retry queues a fresh stop with a new command identifier for the same start, and its report frees the hold. Repeat with a second nonconfirming attempt to prove the same intent and eventual cleanup. Verify the normal two-minute expiry independently in the Agents part. |
| `Termination/RemoveWorkingMachine` | Remove an offline machine that still has a working lead, and observe the project, original references, thread, failed lead with `AGENT_FAILURE_REASON_MACHINE_REMOVED` and released folder on protected watches. Its real client returns and learns the removal. Require group exit and cessation of command processing. A connected removal is a control. |
| `ClientRestart/Running`, `/BeforeStartedBuffer` and `/AfterStartedBuffer` | Kill the client in three separately witnessed positions. Hold after actual process spawn before numbering, or after durable `AgentStarted` and before receipt completion as appropriate. Every old group is gone by the next client's first Hello. Confirm final failed and free only after cleanup. The recorded after-start run-change reason wins over fresh inventory. Preserve the older producer on any applied retained evidence. |
| `ClientRestart/StartNotSent` | Gate send before handoff. Commit the project, confirm starting and the live reservation, then kill the client. Its replacement gets the same untouched start once, with exactly one goal invocation. Observe the hold across absence and the new run. |
| `ClientRestart/StartTimeoutUnsent` and `/StartTimeoutRetained` | Disconnect after creation. In the first case prove no handoff. Keep the connection down past the start command’s expiry or use a targeted fixture deadline before the command is offered. In the second prove durable `AgentStarted` and held relay delivery. Age only the disposable lead past eight minutes and wait on the real sweep. Check starting before the deadline boundary and then failed with start timed out while the machine stays Offline and the hold persists. On return, let fresh reconciliation pass and hold release application. Require a fresh project then to get `already_exists` with *A lead already holds this folder.* The unsent expired start is declined, or the buffered late start and its output are applied without revival. The stop ends the process where present, and only matching release frees the folder. |

This item is risky because command success and process death are different observations. Confirm teardown before the child exits, remove the stop retry and reopen a final lead on late start in independent trials. The corresponding hold, retry and finality assertions must fail. Disable the crash guard's cleanup in the disposable fixture and require the replacement-Hello observation to fail. Any host crash proof needs the real child process. A graceful context cancellation cannot supply that observation.

**Item 4. Prove replay, backpressure and the filtered output boundary.** This medium infrastructure item owns `stack/infra`. It follows item 2 and can run alongside items 3 and 7. It covers A8, A15 and A16, the message budgets, and foundation R6–R7, R9 and R10.

Create `src/linktest/sprint_five_output_test.go`. Write `TestSprintFiveOutput` and `TestSprintFiveOutputFilter` first. The baseline fails on the absent durable output or mask observation. Run these subcases.

| Subcase | Required observation |
|---|---|
| `Output/AppliedAckLost` | Gate an acknowledgement after the corresponding output write commits. Restart the real server with the same database and vault. Keep the client and scripted agent alive. Assert the Hello range still covers the retained event and that Welcome acknowledges its committed number. Require application count one, stable item number and exact concatenated bytes in a fresh `WatchThread`. The committed event can be retired by Welcome without another transmission. Distinguish deduplication on reconnect from application of unapplied retained events. Item 5 covers the latter under rollback. |
| `Output/PieceAndItemBoundary` | For 16,383 single-byte characters, one four-byte character and one one-byte character, verify piece lengths 16,383 and 5 with offsets 0 and 16,383. For 32,767 single-byte characters and the same suffix, verify pieces 16,384 and 16,383 in the first item and 5 at offset zero in a new item. Split a character over a timer flush. Compare wire, persisted item order and exact watch text. Keep separate component coverage for identical contained repeats, conflicting producer or offset, malformed bytes, higher tool revision and overflow. |
| `Output/BackpressureThenDrain` and `/StopWhileFull` | Use a small fixture buffer through a test-only seam. Cut the server connection after the turn starts. Witness actual saturation and a paused read. Let the writer exceed capacity. Restore the connection and compare every expected byte for the ordinary drain. In a separate subcase deliver `StopAgent` immediately before withholding acknowledgements and cutting the link while the buffer is full. Observe process exit while capacity is still unavailable. Resume delivery and compare all bytes that had been accepted before teardown in exact order, then the end report and `THREAD_NOTE_KIND_AGENT_STOPPED`. Script-side written bytes and runner-side accepted bytes are distinct observations. The fixture must observe the accepted prefix independently of the drained thread. Require at most 65,536 pending bytes for the agent. |
| `OutputFilter/DisplayAndPath` and `/Rotation` | Use a fixture connection token and two invented readable sign-in values. Split the token over a scripted write and flush and put a value in a tool title. Start description before the lead. Change the fixture sign-in while the first agent still writes, and reconnect during a held suffix. Confirm safe control text and title fragments survive. Compare the event buffer and frames, persisted thread items, watch responses and captured client and server diagnostics for absence of all planted values. Use the existing folder inspection with a synthetic path containing the planted value and require a fixed path refusal, no saved folder and no lead. Keep unmasked test values out of all reported diagnostics and artifacts. |

This item is risky because a mutator can lose a suffix, duplicate output or bypass masking. Require failures when advancing the saved acknowledgement before commit, splitting at an arbitrary byte, dropping accepted output on full-buffer stop or disabling the fixture's cross-piece filter. Use only synthetic values and discard captured raw fixture material on cleanup.

**Design artifact.** The [running-agent design](../../../docs/specs/2026-11-27-running-an-agent-design.md) specifies the first lead, the ordered reports and all of its existing controls. The plan exercises those surfaces and asks the Website plan to own changes in their layout.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A transcript looks complete while the process or reservation is still live. | High | Observe the process group, its numbered release report and the post-commit hold independently. |
| A timing race looks green because a gate was never reached. | High | Require the checkpoint and a positive control on the same stream boundary before releasing it. |
| Fixture output leaks a planted value into a report. | Medium | Compare captured private files without printing their contents. Use fixed diagnostic strings. |

**Verify.** Workers can run `go test ./src/linktest/testdata/scripted-agent -count=1` and `go test ./src/linktest -run '^$'` as the fixture compiles. The orchestrator runs `deploy/test/with-postgres.sh -- go test -race -count=2 -timeout 40m ./src/linktest -run '^TestSprintFive(Conversation|Permission|Termination|ClientRestart|Output|OutputFilter)$'` on the host. Require both counts and every named subcase. Run mutation probes on the host for the corresponding subcase. The host needs a state ancestor the client accepts, an available local Git executable and process-group observation. The Windows client is outside this sprint.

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
| 5 | Hold the start gate across replay, then reconcile an unknown start and missing liveness. | New `src/linktest/sprint_five_held_starts_test.go` follows `sprint_four_run_test.go` at `testPairedReplayWithOccupiedPermits` and `sprint_four_waiting_test.go` at `seedPairedEvents`. |
| 6 | Observe the five local history effects and known outcomes under both history repairs. | New `src/linktest/sprint_five_history_test.go` follows `sprint_four_settlement_test.go` at `testPairedStagedFolder`, and `sprint_four_history_test.go` at `testHistoryOlderFile` and `testHistoryRaisedMark`. |
| 7 | Observe creation on disk, keyed recovery and choice data with a real pair. | New `src/linktest/sprint_five_repository_test.go` and `src/linktest/sprint_five_choices_test.go` follow `sprint_four_projects_test.go` at `gitCheckout`, `addFolder` and `waitProjectOperation`, and `command_fixture_test.go` at `waitForCommittedInventory`. |

**Item 5. Prove that only fresh held-start evidence opens the gate.** This medium infrastructure item owns `stack/infra`. It follows items 1 and 2. It can run beside items 6 and 7. It covers the added 2026-11-28 held-start rules, A9–A12, H1, H2, H6–H8 and H13, and foundation R4, R6, R7 and R10.

Create `src/linktest/sprint_five_held_starts_test.go`. Write `TestSprintFiveHeldStarts` first. Its first red assertion is a new project storing while the observed inventory gate is closed, or the missing required fresh report with readiness still blocked. Assert protected `CreateProject` returns `unavailable` with *The machine is checking its running agents.* during the gate. Assert no project, goal item, lead, hold or command for that attempt. A successful control on the same machine after reconciliation proves that the gate can open.

| Subcase | Required observation |
|---|---|
| `OldInventoryLostWelcome` | Leave a genuinely numbered inventory in the retained suffix. Hold the first reset's upstream Welcome, prove it never crossed downstream and wait for that leg to join before redial. Check any queued starts against a separate upstream command trace and the durable ledger, on both legs. A first client frame clears the history fence independently of the later inventory fence. Replay the old report and require no opening of the gate. Hold the new report after replay and before application, then release it. Require exactly one accepted fresh snapshot numbered above both Hello and Welcome marks. For an empty runner use an empty snapshot. Also connect as awaiting approval and observe that the initial fresh report and start readiness occur only upon approval. Exercise replay with all three command permits held and show that the old events apply before the gate opens, with no advancement past the blocked claim and no shared permit held by a waiting stream. Use the existing Sprint 4 saturated replay regression plus the new start-specific queue assertion. |
| `ServerBehindUnknownStart` | Capture a consistent image of the disposable database before creation. Run a real start and child to a committed, client-acknowledged state. Stop only the server and restore its pre-start image with the same enrollment, signing seed and server address. Keep the original client and process group alive. Require the raised mark and a fresh inventory above it. Observe that a durable cleanup for the unknown start has the exact agent and start identifiers. During held teardown, both the group and unavailability of a new start are observable. Observe no new start stored before matching cleanup. For an already queued start in the same checkout, make a second disposable snapshot from the pre-create baseline by accepting a project with send held before handoff. Restore the pre-create baseline before admitting the client to the timeline that launches the unknown live start. Restore the queued snapshot for the controlled case. The untouched queued start keeps link order and the local runner refuses it until cleanup is buffered. A matching `AgentEnded` and process-exit observation precede the next successful reservation and one new goal. |
| `MissingRecordedStart` | Keep the recorded lead and active turn on the server. In the absent case, snapshot the server before release, let the real client finish teardown and receive an acknowledgement, then restore that earlier server snapshot without stopping the client. The next Hello’s retained floor passes the lost release. In the dead case, hold a completed group exit before its release is buffered. Reconnect in the same run and require a dead exact entry while teardown is held. Before the report applies the lead remains recorded living. After a report without matching liveness, require `AGENT_FAILURE_REASON_PROCESS_NOT_REPORTED` and one `THREAD_NOTE_KIND_AGENT_FAILED` on the active turn, with the hold and cleanup request still present. Let the cleanup stop produce a new matching confirmation in the absent case. Release the held confirmation in the dead case. Require the hold to end in both. A matching live control stays live. A changed run keeps the earlier run-change reason, and a late start or a mismatched report cannot replace an earlier producer, free the hold or revive a final lead. |

Restore fixtures are disposable. Use a consistent snapshot of the tables needed by the scenario or a database dump and restore that preserves the existing server connection settings. Stop the server and close fixture database handles before replacing its data. Bind restoration to this test's database identity and use a fresh observer connection after restart. For client restore cases stop and join before closing or replacing the history file. Keep identity and ordinary state outside the replaced file untouched. Do not use these fixture controls on an installed database.

This item is risky at admission and cleanup. Accept retained inventory, skip the first-frame wait after a lost Welcome, permit a start while unknown cleanup is outstanding, release on inventory absence or ignore missing liveness in separate trials. Require the corresponding locked gate, renewal, hold or failure-note assertion to go red.

**Item 6. Prove which evidence survives either history repair.** This medium infrastructure item owns `stack/infra`. It follows items 1 and 2 and can run beside items 5 and 7. It covers the five local restore effects, A7–A8 and A11–A12, H3–H5, H7–H8 and H13, and foundation R4, R6–R8 and R10.

Create `src/linktest/sprint_five_history_test.go`. Write `TestSprintFiveHistoryEffects` first. Each missing ledger, state or note observation is a failing assertion on the baseline. Pin the original command, turn, run, operation and key before changing history. Arrange held event and result gates independently and wait for the durable handoff or staged row. Read known ledger results directly in the disposable fixture and read domain behavior through authenticated watches and actions. Check the same values through a lost Welcome and another reconnect. The fold is the expected domain behavior for these observations.

| Subcase | Required observation |
|---|---|
| `StartWithRetainedEvidence` | Make a client-behind reset with a real retained matching start report and text within the replayed suffix, followed by a missing awaited event. The command's stored outcome stays the known one. The matching start and text apply once before inference. Repeat with a lead already failed by timeout to show a first late producer binding permits historical text without changing finality, branch or hold. A changed-run subcase preserves the prior run-change failure. |
| `StartWithoutEvidence` | Make the handed `StartAgent` unresolved at the fresh-report cutoff, and separately stage a known done result whose required start report never arrives. Require the actual ledger outcome in each leg, a before-start failure with `AGENT_FAILURE_REASON_HISTORY_RESTORED` when still starting, and one `THREAD_NOTE_KIND_AGENT_FAILED` on turn 1. Keep the project, cleanup request and hold until a matching report. Offer no replacement start by reusing the prior key. |
| `KnownDoneAcrossRaisedMark` | Stage a known done `Prompt` on a healthy lead while its awaited event belongs to a different lead. Lower the server below the client's retained floor, so raising the mark settles the staged result. Hold fresh inventory to prove the ledger is done first. The healthy lead's exact active turn stays active, with its valid observations and hold. Release a matching `TurnEnded` and observe idle. Repeat the terminal-evidence distinction with a done `CancelTurn`; there is no synthesized idle state. |
| `LostPromptAndCancellation` | Lose a handed prompt’s result during a same-run client-behind reset with a healthy exact start. Keep the real client and group alive. In this disposable case, advance the server-side mark past what that client describes, after holding the target result and closing that stream. Use the current run and the real Welcome adoption. Do not replace an open history file. After fresh reconciliation require one `THREAD_NOTE_KIND_HISTORY_RESTORED` on its active turn, with that turn, lead and hold unchanged. Separately lose a handed cancellation that targeted a same-run turn whose end report is unavailable. Require one `THREAD_NOTE_KIND_CANCELLATION_UNCONFIRMED`, with the same active turn. A fresh keyed cancellation re-reports the exact remembered terminal result or confirms teardown if that turn cannot be cancelled or proved ended and has no successor. A retained matching end, an old turn and an earlier run-change failure are controls. |
| `LostStopAndCreation` | Restore after a handed StopAgent with no result. Keep the same requester, `Agent.stopping` and hold across two nonconfirming attempts, and observe fresh stop identifiers until matching cleanup. Separately make a handed `MakeRepository` lack a report after repair. Before the cutoff the keyed operation is open. Afterwards it returns `deadline_exceeded` with *The outcome of the folder request is unknown.* A matching late report before retirement resolves it on the same key without replacing its original ledger outcome. Include another otherwise valid report with a different operation or command as a negative correlation control. |
| `DescriptionAndBell` | A lost `DescribeHarness` leaves the latest stored usable choice intact when a fresh inventory still reports the harness. A valid inventory without the harness, or a newer matching refusal, clears selectability. Keep the five new actions and DescribeHarness off the machine's `failed_requests` list. An existing handed scan or restart that ends `history_restored` is the positive control. |

Use the paired H tests at revision 3 for exact scope and mark observations. In particular, H5 still settles the known result with its own outcome and fails the unresolved folder look before the caller's ordinary deadline. H8 checks settlement before the second admission, a stable failed-request identifier and time, and no queued command before the first post-Welcome frame. Exercise H13 both with the waiting-result watermark and the earlier pending run as the sole reason to reset. The existing waiting and replay cases cover retained folder events and staged results at equal marks.

This item is risky because the ledger and local evidence need distinct cutoffs. Settle local effects at admission, repeat them on a later Welcome, synthesize idle from done, drop a known outcome, and release from a stop result in separate trials. The retained evidence, note count, turn, outcome or hold assertion must fail respectively. A mutation that lists the new requests on the bell must fail the projection check even when their local effects remain correct.

**Item 7. Prove that repository creation and harness choices survive the link.** This medium infrastructure item owns `stack/infra`. It follows item 2 and can run beside items 3–6. It covers A17–A19, repository facts and harness choices, and foundation R4, R6, R8 and R10.

Create `src/linktest/sprint_five_repository_test.go` and `src/linktest/sprint_five_choices_test.go`. Write `TestSprintFiveRepository` and `TestSprintFiveHarnessChoices` first. The baseline fails on the missing create route or the absent usable choice. Run these cases.

| Subcase | Required observation |
|---|---|
| `Repository/CreateAndFirstCommit` | Point the real client at a separate configured repository root and wait for `Facts.repository_root`. `CreateRepository` returns the exact direct child. Read its Git metadata and require unborn `main`, both saved branches `main`, clean state and absent origin and first commit. An existing name and a pre-existing symbolic link out of the root get `already_exists`. A traversal name gets `invalid_argument`. Read the fixture root and outside sentinel after each refusal. A runner that starts in the expected checkout creates the first commit locally. A matching release supplies it and a second lead can start in the same checkout. Projects’ part tests establish that conflicting evidence cannot overwrite the identity. |
| `Repository/LostReport` and `/LateReport` | Kill the real client between on-disk creation and the numbered report. After restart the original key returns an unknown outcome and `AddRepository` attaches the real checkout. In a separate late-report case, hold the real client after creation and before numbering. Age only the pending command in the disposable database to reach the real sweep’s timed-out settlement. Wait for the unknown reply, then release the real report within retention. Exercise both report-before-attach and attach-before-report. Require the same repository and folder identifiers, later facts and any live hold to survive. A replay with the old key returns those identifiers. The correlated facts describe the original creation, even if the later inspection found a first commit. Test mismatched and contradictory success evidence in Projects' own tests. |
| `Repository/SelectionAndCapacity` | Save two checkouts for the same repository on one machine. Observe the lowest saved folder identifier selected in byte order. With the selected folder held, a fresh project returns `already_exists` and never launches in the second. A separate repository and fixture with a machine limit of one gets `resource_exhausted` with *The machine has reached its agent limit.* when a live or failed-held lead counts. Check the count in the machine watch. Release by matching cleanup and create one new lead. Use a lost `CreateProject` reply to prove one project, lead, goal, hold and start. Stage a Projects-owned rollback probe after the lead and goal are written. After rollback no partial rows, hold or command remain. |
| `HarnessChoices/CutAndUnusable` | Script a signed-in choice list that exceeds the encoded description budget. Capture `HarnessDescribed` at at most 32,768 encoded bytes, its cut flag, whole entries with the recognized mode and default priorities, and the same usable choice through `WatchHarnessChoices`. Start with defaults and once with a still-advertised explicit choice. Refuse an omitted explicit choice. A newer matching refusal and a signed-out variant produce unusable entries. A newer real scan without this harness also removes selectability. Record actual starter choices and stable machine-harness identity. |

This item is risky because a late write can replace saved identity or drop a hold. Make a late report create a second folder identity, use a fallback folder while the selected one is held and count a failed-held lead as free. Require the corresponding acceptance assertions to fail. Remove the cut flag or keep the old selectable choice after a newer refusal. Require the description and fresh-action assertions to fail.

**Design artifact.** The [history design](../../../docs/specs/2026-11-28-server-authority-on-history-design.md) defines the two comparisons and the scan and restart projection. The [contract fold](../../../.foundry/go-rewrite/results/fold-go-s5-contract-r1.md) defines the accepted fresh report and domain cutoff. The [running-agent design](../../../docs/specs/2026-11-27-running-an-agent-design.md) defines the local surfaces, the folder evidence and the repository actions.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A test accidentally repairs a shared store or overwrites open client state. | High | Own a disposable database and client history and verify identity before restoring. Stop the relevant owner before replacing its data. |
| A reset test only observes acknowledgement and misses an incorrect durable effect. | High | Check the command row and watch data or the keyed response on both sides of each barrier. |
| A late report silently changes a live folder identity or releases a checkout. | High | Keep an independent live hold and verify the original identifiers and actual process state. |

**Verify.** A worker can compile `go test ./src/linktest -run '^$'` and review the staged reports with no database. The orchestrator runs `deploy/test/with-postgres.sh -- go test -race -count=2 -timeout 40m ./src/linktest -run '^(TestSprintFive(HeldStarts|HistoryEffects|Repository|HarnessChoices)|TestServerAuthorityOnHistory.*|TestSprintFour.*)$'` on the host. Require all planned History checks to execute across this and the component and browser gates. The database must let the fixture create and restore its own disposable database. The host runs each ordering mutation on a disposable branch and restores the normal behavior before the clean run.

**WS-4: The deployed stack and the installed service prove the visible path**

The automated check uses an isolated stack and a local scripted agent. A signed-in production adapter and the native client service are separate owner observations. The installed proof uses the existing website and records how the real session looks after a reload.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 8 | The exact candidate's deployed website discovers both services, streams real server records through the proxy, and preserves them through a restart. Current Transport Layer Security (TLS) pinning and the Sprint 4 repository checks still pass. | `checks-s5.sh --assertions`, `TestSprintFiveDeployed`, the live certificate gate and the selected deployed foundation and Sprint 4 checks. |
| 8 | A different or damaged adapter does not execute. The valid digest permits service-like launch of the scripted program. | `TestSprintFiveDeployed/AdapterDigest`. |
| 9 | The pinned real adapter starts under the actual service user. The signed-in owner can create, read, send, cancel, reload and stop one real lead. | Owner steps P1, P2 and A22 in `deploy/test/README-s5.md`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 8 | Drive a private deployed stack through the public procedures and read its watch streams. | New `deploy/test/checks-s5.sh` follows `sprint4-compose.sh` at `s4_projects_uses_existing_stack` and `sprint4-fixture.sh` at `sprint4_fixture_open` and `sprint4_fixture_ready`. New `src/linktest/sprint_five_deployed_test.go` follows `sprint_four_projects_test.go` at `projectService` and item 2's fixture. |
| 9 | Record the owner preflight and A22 walkthrough, with evidence for each step. | New `deploy/test/README-s5.md` follows `deploy/test/README-s4.md` at Run the deployed check for R14 and `deploy/README.md` at the client service instructions. New `deploy/test/checks-s5-guide-test.sh` follows `deploy/test/sprint4-fixture-test.sh` at its shell assertion runner. |

**Item 8. Exercise the current candidate through the deployed proxy.** This medium infrastructure item owns `stack/infra`. It follows items 1 and 2 and the registered server services. Fixture assertions can be drafted beside item 1, and the owner guide can be drafted beside this item. It covers the automated portion of A14 and A22, Sprint 4 R1, R2, R4 and R11–R13, and foundation C1, C3, C7, C9–C13 and R10.

Create `deploy/test/checks-s5.sh` and `src/linktest/sprint_five_deployed_test.go`. Expose `bash deploy/test/checks-s5.sh --assertions` for local fixture checks and `bash deploy/test/checks-s5.sh <candidate-commit>` for the host integrated live run. Use the repository’s disposable stack fixture and ownership checks before stack startup, protected requests, restart or cleanup. Make the candidate immutable from the driver's point of view. Assert that each image, the loopback listener, test process and volume belong to this run. Freeze tests for missing ownership, conflicting resources, skip and candidate mismatch. Run the fixture toolchain from preprovisioned local artifacts. Use no installed account or native service. Serve the existing static website from the same origin, and drive the generated Connect clients through the public proxy. Start a real client through the opt-in fixture path from item 2 with a private environment and a locally built stand-in. Give it a locally computed pin. Pass the built test executable the fixture owner record and loopback address through private inputs. The driver calls the real client join and run code and the same application loaders used by the paired suite. Leave the actual production pin and packaging decisions to the Runner team. Preserve the installed-service preflight as owner evidence. Restore only test-created resources during cleanup.

Write the `--assertions` cases and `TestSprintFiveDeployed` first. Keep live execution explicit. Require a non-skipped completion record in the candidate driver. For the live test, the first missing observation is the discovery or started report over the deployed route. Use the tests in this table.

| Test or case | Acceptance observations |
|---|---|
| `--assertions` | Require a valid private candidate record to reach the launch branch in a simulated launcher. Require a missing, mismatched or stale record to fail before any request. A zero-work child cannot produce an accepted candidate result. A wrong revision in the certificate observation fails the current phase. |
| `TestSprintFiveDeployed/Lead` | The served website opens on loopback. An actual `GetServer` has website revision 1, `sample=false` and both named services. A stale or absent session gets the protected refusal and the live session can open the project, agent, choice and selected thread watches. The real client reaches the proxy through the test relay. Observe revision 3 in its forwarded Hello and the proxy’s returned Welcome. Then require the machine to become Online. The separate certificate gate exercises the real client directly. Add an existing checkout through the proxy and create a repository by name in the fixture root. Create a project with the real protected call. Observe the same returned identifiers in both watches, a growing answer, a second message and cancellation on the exact turn. Restart only the server on that owned stack while the lead is idle and live. Reopen the same thread with the original cookie. The complete prior text and reservation on the same checkout survive. Observe a new Welcome and fresh held starts, send the next message and then stop. Check durable identities and content from a fresh watch after stop. |
| `TestSprintFiveDeployed/AdapterDigest` | As the fixture user with service-like environment and working directory, give the same loader a wrong pin for a local executable with a marker and require refusal before the marker, agent output or a child appears. A control with the matching pin and proper metadata actually starts and writes the marker after initialization. Capture the fixed failure or unusable description and the successful process start separately. Owner P1 and P2 provide the native service counterpart. |

This item is risky because a probe that bypasses the public route or skips the client would not catch a broken deployment. Advertise only one service, omit the stream forwarding and allow a mismatched fixture digest in separate disposable trials. Require the discovery, growing watch or marker assertion respectively to fail. Also require the isolated script's ownership assertion to fail when its simulated launcher touches a mismatched candidate. Security hardening that is outside the feature remains on the security list.

**Item 9. Give the owner an installed proof that can be repeated.** This low infrastructure item owns `stack/infra`. It follows item 8's evidence contract. Drafting can proceed beside item 8. It covers A14's installed positive control, A22, the R14 regression and the five visible changes approved on 2026-11-28. It uses foundation D8, D14, C1 and C7.

Create `deploy/test/README-s5.md` and `deploy/test/checks-s5-guide-test.sh`. Write the guide check first. Run it against an absent or deliberately incomplete guide and require an assertion for a missing step. Have it check the fixed headings `P1. Linux service preflight`, `P2. macOS service preflight`, `A22. First real lead` and `Evidence to record`. The host and browser actions give the actual behavioral observations. The guide check is a completeness check. This item is low because it writes a walkthrough and its checks. It does not change the service or any credential handling. It is risky at the service ordering boundary. In the guide fixture omit the service-user start or omit reload before stop. Require the corresponding named step assertion to fail.

The preflight comes before the Runner's packaging choice. The owner uses a signed-in account on each supported platform, starts the pinned local adapter under the actual installed client service account and records candidate commit, platform, packaging choice, adapter version, checksum verification and successful session opening. Prove the self-contained candidate first. If it cannot see the installed sign-in in that service context, the Runner plan chooses its reviewed package path and required runtime. Repeat P1 or P2 for the resulting package before counting the platform as verified. Automated workers use only the scripted control. The orchestrator's host checks do not call the provider or install a native service.

For A22, the owner adds a real repository from the deployed browser and confirms the fields on the Machines page and from the sidebar as in Sprint 4 R14. Open New project, type a recognizable local-only goal, choose the real machine, saved repository and signed-in agent choice, and create. Observe the project on End result, the saved goal and a growing answer in the lead's column. Wait for idle, send another message, and cancel an active reply with Stop this reply. Require a cancelled note. Reload the exact project address and compare the saved goal, answer and note. Stop the idle lead from its menu and observe Stopping, then stopped after the client confirms exit. Record whether these milestones occurred at the tested commit and whether the checkout is available again. Report results without the account or network address. Review the five approved visible changes on the real page. The local history UI belongs to the browser and paired gates. The installed walkthrough does not require restoring live state.

**Design artifact.** Use the existing [website design and its five approved changes](../../../docs/specs/2026-11-27-running-an-agent-design.md#the-website-in-sprint-5) for the owner walkthrough. Use the deployment architecture in the [foundation design](../../../docs/specs/2026-11-25-go-rewrite-foundation-design.md#the-compose-stack).

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A smoke check reaches the wrong stack or current deployment records disappear on restart. | High | Verify ownership before each lifecycle action. Compare protected and public observations with the exact candidate's saved identities. |
| A local program passes the scripted scenario while the installed user cannot open a signed-in session. | High | Require the owner preflight by platform and the real A22 observation separately. Record unavailable platform evidence as pending. |

**Verify.** Workers can run `bash -n deploy/test/checks-s5.sh`, `bash deploy/test/checks-s5.sh --assertions`, `bash deploy/test/checks-s5-guide-test.sh` and compile the deployed test. The orchestrator runs `bash deploy/test/checks-s5.sh "$candidate"` on the host, and requires each deployed case to report pass. It runs `LGTM_SPRINT4_LIVE=1 bash deploy/test/sprint4-certificate.sh "$candidate"` and requires all certificate phases to pass. On a disposable current stack, the host runs `bash deploy/test/checks-s4.sh --only R1,R2,R4,R12,R13` via the ownership wrapper. It uses the pinned older candidate for the archived upgrade. The paired signed refusal covers the active portion of R11. A distinct historical run may use `LGTM_SPRINT4_LIVE=1 bash deploy/test/sprint4-upgrade.sh "$revision_two_candidate"` with that earlier candidate, its expected revision 1 input and an owner-authorized native service. Its result cannot stand in for the current release. The host also runs `bash deploy/test/checks.sh --only C1,C2,C3,C4,C5,C6,C7,C8,C9,C10,C11,C13` through the owner-checked disposable stack. It runs `deploy/test/with-postgres.sh -- bash deploy/test/checks.sh --only C12` with the repository mutation hook. Check the named results and zero exit. The deployed run needs local Compose, PostgreSQL, OpenBao, a browser for the existing R12 and R13 checks, and fixture-owned process and listener access. The owner runs P1, P2, R14 and A22 with the real service. Record owner checks as pending until observed.

**Rollout detail for step 4.** Run the automated host gates against the same reviewed commit and images that the owner will try. Keep the deployed browser's private session and its address out of the handoff. Record the tests, commit, revision observations and outcomes. Use a fresh isolated state for the revision 3 release proof. The current release has no upgrade path. Evidence for older builds stays on their pinned candidate.

**Check assignment across the parts**

A part's tests prove its local state and error precedence. These assignments identify the complementary release proof. The repeated history and previous sprint tests are part of the host gate. Source references for every row are in the traceability fold.

| Check | Paired or host proof in this plan | Proof owned elsewhere |
|---|---|---|
| A1–A4 | Item 2, ordered protocol and saved thread from both programs. | Client Runner owns exact translation, prompt scheduling and receipt behavior. Server Agents owns request precedence, turn correlation and atomically stored prompts. Website owns the existing send and cancel controls. |
| A5–A7 | Item 3, actual group exit, holds, offline stop and retry. | Client Runner owns the cancellation timeout, durable local refusal and group guard. Server Agents owns attributed stop and keyed retries. |
| A8 | Item 4, restart with lost acknowledgement and exact durable text. Item 5 covers replay of retained history. | Server Link and Client Runner own commit and acknowledgement ordering, replay identities and numbered event validation. |
| A9–A12 | Item 3, real client death, timeout, untouched and late starts. Items 5 and 6 cover the related restore variants. | Client Runner owns pre-dial cleanup and receipt transitions. Server Link and Agents own run promotion, exact producer binding and the durable stop loop. |
| A13 | Item 2, refusal and cancellation at the script and note in storage. | Client Runner owns mode mapping and setup order. Website owns the saved/default lead level transmitted on creation. |
| A14 | Item 8, deployed loader with a matching scripted-program digest and a wrong-digest control. | Client Runner owns the pinned production packaging and loader tests. The owner verifies the signed-in actual platform services in item 9. |
| A15–A16 | Item 4, planted-value absence, durable text order and stop under pressure. | Runner and Link own character boundaries, bounded buffer and independent transport caps. Agents owns conflicting text and tools. |
| A17 | Item 7, configured root, real disk, death between creation and report, late attach and first commit. | Client Folders owns exact root and fixed refusals. Projects owns contradictory report and retention boundaries. Website owns New repository by name and field retention. |
| A18 | Item 7, exact bounded description and observed choices. | Client Runner owns priority and size edge cases. Agents owns most recent matching report and choice rejection. Website owns choice display and defaults. |
| A19 | Item 7, machine count, hold and later capacity. | Projects and Agents own transactional count, hold and rollback. |
| A20 | Coverage is required at the final browser gate. | Website owns the browser test that withholds the exact thread revision while the later agent state arrives, including an empty snapshot and interleaved reread. Agents owns the delivery revision and snapshot cut. |
| A21 | Item 3, actual removal and termination on a returning client. | Agents and Projects own atomic bounded removal, the shared refresh behavior and the retained records. Website owns the replacement snapshots and confirmation wording. |
| A22 | Item 8 exercises the same deployed transport with a scripted agent. Item 9 supplies the owner walkthrough. | The owner provides the signed-in installed observation. Website supplies the browser behaviors that can be checked with controlled local replies. |
| H1–H2 and H6–H7 | Rerun the existing `TestServerAuthorityOnHistory` subcases on revision 3. Items 5 and 6 cover fresh starts and staged effects. | Client Runner and Server Link preserve their local store and comparison tests. |
| H3–H5, H8 and H13 | Rerun the existing `TestServerAuthorityOnHistoryCommands` cases on revision 3. Items 5 and 6 add Sprint 5 effects. | Server Link owns individual reset predicates and waiting settlement. Machine projection owns expiry, replacement and removal. |
| H9 | Paired checks use valid same-revision announcements except for the signed revision refusal. | Server Link owns both invalid Hello ranges through the authenticated admission path. |
| H10 | Rerun `TestSprintFourCorruptRequiredHistoryStops` on revision 3 and require its fixed diagnostic and terminal status. | Client Runner owns the remaining damaged history and receipt controls. |
| H11–H12 | H3/H4/H8 and item 6 prove the real watch projection, including the same keyed failed entry after a lost Welcome. | Website proves absence of Out of sync and the reason, the actual retry request, keyboard selection and ten-minute browser expiry. Server owns the real expiry and early removal from the projection. |

The orchestrator runs `pnpm --filter @lgtm/frontend exec playwright test` for the Website gate with local browser dependencies. A worker with those dependencies can independently run the scripted browser tests with no real client or PostgreSQL. Require the A20 delayed-revision case, H11 and H12 cases, expired/sign-out/session-change behavior, and both cases in `e2e/repository-discovery.spec.ts` that inspect actual discovery from the in-page and standalone sample transports. Require website revision 1, `sample=true`, no `lgtm.v1.AgentService` and preserved sample actions. Require a real ProjectService-only control. Require protected `CreateProject` and `SendMessage` exact-limit acceptance and one decoded byte over in Protocol Buffers binary and escaped JavaScript Object Notation (JSON) in the server composition tests. The whole Go gate runs those component boundaries, including both transport caps. Keep the browser recovery display at the five proposed local locations from the fold. Use the prior bell only for failed scans and restarts.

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
| Can the self-contained adapter see the installed sign-in under the service user? | The Client Runner owns pin selection and the packaging decision. The owner records P1 and P2 before that choice. The scripted check establishes our launch path independently. The compatibility observation remains pending until the owner runs it. |
| What happens to a staged result when its awaited history was lost? | The amended History design settles the link outcome. Item 6 checks the deferred domain cutoff and owned local effects. |
| Where do the five lost-action messages appear? | Use the proposed local surfaces in the fold and the current scan and restart bell. The placement choice and proposed fixed text remain with the owner and the Website plan. |
| Can an identical-commit directory replacement at the same canonical path be detected after attachment? | The folded contract requires an exact opened directory and physical guard through teardown. Server Projects and Client Runner own matching tests. Persisted file identity across attachment and reopen is a follow-up issue. |
| How does a message steer a running turn? | Sprint 6. The paired suite exercises refusal while working and exact-turn cancellation. |
| Does the provider sandbox still apply through ACP? | The tools-secrets design owns it. The Sprint 5 release retains the designed output filter boundary. |

</details>

<details><summary><b>Traceability (gate 4)</b></summary>

The source universe is the task deliverables and boundaries, the foundation decisions D1–D23, rules R1–R11 and checks C1–C13 in document order, the running-agent design's Sprint 4 release checks R1–R14, its common rules and Sprint 5 sections and checks A1–A22, the History design's six decisions and H1–H13, the Sprint 5 contract plan and fold's stack requests, the two round-3 design review closing lists, build loop phase 4, issues 1632–1635, and the numbered decisions in [decisions.md](decisions.md). Foundation rule labels and Sprint 4 release labels use the same prefix. Each reference specifies its source when the context could be ambiguous.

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
| Build loop phase 4, issues 1632–1635, and decisions 1–13. | WS-1, WS-2, WS-3, WS-4 | Use tests-first written checks, separate test writer and builder, exact-commit reports, scoped parts, PostgreSQL, the stack's certificate boundary and low or medium sizing. Record the same-vendor exception. |

</details>

<details><summary><b>Guardrails triggered (gate 9)</b></summary>

| Repository rule | How the plan satisfies it |
|---|---|
| `AGENTS.md` places cross-part messages in the contract and keeps the old engine for reference. | Use the folded generated names. Edit the paired-test and deployment folders. Requests for other changes go to their owners. |
| `AGENTS.md` requires third-party credit and records problems in the issue list. | Reuse local fixtures. Plan no copied code. Pass the same-path identity follow-up and any new discoveries to the orchestrator for the issue list. |
| `AGENTS.md` requires dated decisions, private-detail checks and pull-request integration. | Keep paths repository-relative and use synthetic data. The orchestrator owns landing. |
| Foundation R3–R10 require owned tables, stored commands, shared watches, fixed errors and real-program evidence. | Tests use ordinary protected entry points. Scoped observation and fault setup use only disposable fixture data. Maintain real process and database evidence on the host. |
| The task permits only `src/linktest/` and `deploy/` builds. | Assign the test package and deployment items to `stack/infra`. The orchestrator owns the scope update before the paired workers are dispatched. |
| Phase 4 freezes the tests before building. | Freeze each named test, fixture and any approved fixture updates before the corresponding builder begins. A red assertion must reach the expected observation. A compile failure or infrastructure skip is insufficient. For an integrated proof whose assertion is already green, use its focused mutation for the red control and preserve the existing positive result. Run each risky mutation on a disposable branch. Record the initial assertion, clean commit result, mutation and exact failing assertion. The orchestrator runs host-only evidence. |

</details>

<details><summary><b>Execution sizing (gate 10)</b></summary>

| Unit | Work area | Scope | Complexity | Why this complexity | Attack pass | Depends on |
|---|---|---|---|---|---|---|
| 1 | infra | `stack/infra` | medium | It coordinates the active test peers and signed refusal across one staged cutover. | Yes | Generated contract. Draft beside 2 and 8. |
| 2 | infra | `stack/infra` | medium | A small scripted executable and relay observers reuse the approved pair. | Yes | Generated contract. Draft beside 1. |
| 3 | infra | `stack/infra` | medium | The real client subprocess and guarded lifecycle checks reuse one test fixture. | Yes | 2 and runtime hooks. Parallel with 4 and 7. |
| 4 | infra | `stack/infra` | medium | It compares the existing event buffer and watch to independently controlled output. | Yes | 2 and runner fixture controls. Parallel with 3 and 7. |
| 5 | infra | `stack/infra` | medium | It focuses on held-start admission and process evidence on a disposable pair. | Yes | 1, 2 and runtime reconciliation. Parallel with 6 and 7. |
| 6 | infra | `stack/infra` | medium | It extends the existing staged-result and restore fixtures for six bounded observations. | Yes | 1, 2 and runtime repair. Parallel with 5 and 7. |
| 7 | infra | `stack/infra` | medium | It uses existing repository fixtures and two protected collection watches. | Yes | 2 and runtime creation and choice routes. Parallel with 3–6. |
| 8 | infra | `stack/infra` | medium | It reuses the disposable stack ownership library and the scripted lead fixture. | Yes | 1, 2 and server registration. Draft beside 1 and 9. |
| 9 | infra | `stack/infra` | low | It supplies a guide and fixed section checks for existing native service and browser actions. | No | Item 8 evidence contract. Draft beside 8. |

Load. One vendor supplies one planner, four plan review seats, nine test writers, nine builders and one post-build review seat. That is 24 seats including this planner. The owner decided on 2026-11-26 that this sprint uses one vendor. The cross-vendor rule is unmet. The remaining 23 seats are a sizing estimate. The orchestrator checks the live allowance before dispatch and serializes or defers seats within that allowance. This planner launches no other worker.

The current `stack/infra` manifest passes the scope hash check and lists `deploy/**`. The bounded assignment also gives this plan `src/linktest/`. The orchestrator adds that test folder in the launch scope and reruns its authority check before dispatching paired edits. Epic linkage is also an orchestrator edit after planning.

</details>

<details><summary><b>Attack log (gate 7, tier M)</b></summary>

| Round | New findings | Outcome |
|---|---|---|
| 1 | Pending. | The bounded assignment stops after self-check. The orchestrator starts the round from status `attack` and owns its findings and exit. |

</details>
