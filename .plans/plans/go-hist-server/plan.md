---
topic: go-hist-server
status: done
tier: M
created: 2026-11-28
updated: 2026-11-28
epic: go-rewrite
---

# The server reconciles a machine's history when it reconnects

## A machine can reconnect after either side loses history

On an authenticated reconnect, the server compares its saved event number with the machine’s range. It raises the number when the machine has already forgotten events the server lost. It resets an older client, including when a waiting result or an earlier run reveals the restore.

The server settles results it already received and fails handed-over work without a result. A reset stream waits for the client’s first frame before offering queued ordinary commands. An affected folder call can return its stored failure promptly. The machine watch carries failed scans and restarts to the website bell for up to ten minutes.

## Key decisions

The current command record remembers whether the latest attempt was sent. A new attempt overwrites that information. Handoff starts with a durable decision to send. A lost commit reply or replacement stream can leave that decision saved before any frame reaches the client. The server fails this command to avoid a possible second execution. (critic-r1 2, logic-r1 3, architect-r1 4)

The command ledger and machine feed supply the bell. Even an idle machine publishes the departure of an expired entry.

The owner approved the behavior on 2026-11-28 in the history design. Full decision log → [decisions.md](decisions.md).

## Workstreams

### The command ledger remembers a possible handoff

Tests distinguish a queued or claimed command from a durable send decision across reassignment and commit faults.

### Admission reconciles the event mark and settles the ledger

The replacement, mark and settlements commit together. Tests observe Welcome, the stored outcomes and the next command.

### A lost folder report ends the website call

Tests hold real website calls open across reset and check the stored failure or successful reply by request key.

### The machine watch announces failed requests and their removal

Tests observe arrival, later same-kind retry, machine removal and idle expiry through the signed-in watch.

## Rollout order

1. Build against the amended Contract. The Website retirement item lands before the Client and Server changes.
2. Build the Server items in their listed dependencies. The Client and Server can build in parallel. The Client is committed first, and the Server items land in one batch, including the folder mapping and the watch list. The whole-tree PostgreSQL gate runs at this Server boundary. (architect-r1 2, architect-r1 3, critic-r1 3, logic-r1 6)
3. The Website follows with its status and bell work, paired history proofs, and field 19 reservation.

---
<!-- ⛔ Implementation details and gate evidence follow. -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

The labels `WS-1` through `WS-4` identify the four workstreams.

**WS-1 — The command ledger remembers a possible handoff**

Item 1 of 4, scope `server/backend`. Backend, medium, because the existing send fence gains one durable transition. It needs the Contract plan for the first build batch. Items 2 through 4 take its ledger and outcome names.

Keep one sticky `link_commands.handoff_started boolean NOT NULL DEFAULT false`. The first durable decision to send ordinary work sets it. A claim alone leaves it false, and reassignment leaves it untouched. The existing `dispatched` flag still governs result acceptance for the current attempt. (critic-r1 2, logic-r1 3, architect-r1 4)

| # | Criterion | Observed by (test id / command / on-device step) |
|---|---|---|
| 1 | Queueing or claiming alone leaves the bit false. A command that reached send retains the bit across reassignment and across a lost dispatch commit. | `TestCommandHandoffSurvivesReassignment`, `TestCommandHandoffSurvivesDispatchFailure`. |
| 2 | The schema permits the new terminal outcome for eligible work and rejects it for a claimed-only command or standing notice. | `TestHistoryRestoredCommandSchema`. |

| # | Task | Anchor (file + symbol) |
|---|---|---|
| 1 | Amend schema change 0003 in place. Add the sticky bit. Drop and recreate `link_commands_outcome` and `link_commands_result_dispatched` in 0003. The first allows `history_restored`. The second requires the bit and a non-`set_state` action for that outcome and keeps its old checks for every other outcome. The existing stage constraint already excludes stages on terminal rows. Add `OutcomeHistoryRestored SettlementOutcome = "history_restored"` to the server type. Link writes the bit and outcome, admission reads the bit, and Projects and the watch projection read the outcome. (architect-r1 4) | `src/server/internal/link/migrations/0003_link_revision_two.sql` (`link_commands_stage`), `src/server/internal/link/migrations/0002_link_commands.sql` (`link_commands_outcome`, `link_commands_result_dispatched`, `link_commands_state_outcome`), `src/server/internal/link/parts.go` (`SettlementOutcome`). |
| 2 | In the current send transaction, do the existing machine, stream, readiness, attempt, terminal, stage and cutoff checks. On the first eligible ordinary send, commit the sticky bit before calling transport. After a confirmed marker commit, keep the existing locked checks immediately before transport and the post-send `dispatched` update. That fence can prevent a stale write. The handoff bit stays set even when it does. Use the same two-second budget across both writes. An already marked command uses the existing single send write. A standing notice uses that path as well. Keep the existing after-claim seam before either write. Keep the assigned attempt and existing error mapping. | `src/server/internal/link/outbox_send.go` (`State.SendNext`, `State.sendClaimed`), `src/server/internal/link/outbox_result.go` (`State.AcceptResult`, `State.lockCommandStream`). |

**Exact files.** Change `src/server/internal/link/migrations/0003_link_revision_two.sql`, `src/server/internal/link/parts.go`, `src/server/internal/link/outbox_send.go` and `src/server/internal/link/migration_v2_test.go`. Create `src/server/internal/link/history_handoff_test.go`.

**Tests written first.** In `history_handoff_test.go`, `TestCommandHandoffSurvivesReassignment` sends and commits one command, then pauses a different-kind command after its claim and observes its false marker. Replace the stream and pause reassignment of the first command to observe its sticky bit while `dispatched` is false. (architect-r1 7, critic-r1 5)

`TestCommandHandoffSurvivesDispatchFailure` observes committed rows and peer frames in four fault windows. A rolled-back marker permits no frame and leaves the bit false. A committed marker with a lost reply, or a replacement before transport, leaves the bit true with no frame. An interrupted dispatch commit leaves the bit true after the peer sees a frame. In the last three cases a matching result still needs a dispatched attempt. Workstream 2 exercises the resulting reset outcomes and notice eligibility. (architect-r1 4, critic-r1 2, logic-r1 3)

`TestHistoryRestoredCommandSchema` accepts only a marked ordinary terminal transition and rejects claimed-only, standing and terminal-plus-stage rows. It also rejects `history_restored` as a staged outcome. In `migration_v2_test.go`, adapt `TestLinkRevisionTwoMigration` through `linkMigrationOldRows` so its prior-field comparison excludes the new column. The first red observation is the missing sticky column.

**Risky mutations.** Move the marker to claim, move it to the dispatch commit, clear it on reassignment, or send without the final current-stream recheck. The handoff and replacement assertions must fail for the corresponding mutation. Allowing the bit alone to authorize a result must fail the result assertion.

| Risk | Severity | Mitigation |
|---|---|---|
| A restart reaches a client before its dispatch write is durable. | High | Commit possible handoff before the transport call. The current attempt still requires a successful dispatch write before a result can be accepted. |
| Admission wins between the marker and the transport call. | Medium | Recheck in the existing send fence. Use the saved decision to classify handoff even if the recheck prevents delivery. |

**Verify** with `TestCommandHandoffSurvivesReassignment`, `TestCommandHandoffSurvivesDispatchFailure`, `TestHistoryRestoredCommandSchema`, `TestCommandSendRechecksBeforeWrite`, `TestCommandSendDeadline`, `TestCommandBacklogYieldsToHeartbeats` and `TestCommandSendPoolHeadroom`. The environment uses the disposable PostgreSQL wrapper. Device checks are unnecessary.

**Interfaces and design.** Item 2 uses `link_commands.handoff_started` and `link.OutcomeHistoryRestored`. Item 4 uses the terminal outcome and the existing `finished_at`. This item supports H3 and H4 and foundation rules R4 and R6.

**WS-2 — Admission reconciles the event mark and settles the ledger**

Item 2 of 4, scope `server/backend`. Backend, medium, because it changes the existing locked admission transaction and reuses command settlement and run promotion. It needs item 1. Item 3 and item 4 need it. They may build in parallel after it. The Server lands items 2, 3 and 4 together. (architect-r1 2)

After Proof verifies, reconcile under the machine row lock shared by events, results, sends and removal.

| # | Criterion | Observed by (test id / command / on-device step) |
|---|---|---|
| 3 | Invalid numbers get `invalid_argument` without changing the incumbent or ledger. Existing unknown-machine, revision and Proof errors have precedence. | `TestRevisionTwoProofAndRunAdmission`. |
| 4 | A raise without reset settles only covered stages and returns the new mark in Welcome. A rollback preserves the prior mark and stages. Normal replay and replay after a raise wait at the admitted run’s own boundary. | `TestAdmissionRaisesHistoryMark`, `TestRunAdmissionPersistsAcrossRestart`, `TestRunBarrierDoesNotUseCommandPermit`. |
| 5 | A client behind the mark, a waiting result or an earlier pending boundary is admitted and reset. The run is ready when its own prefix is covered. Staged outcomes survive and previous handoffs fail once. The queued scan keeps its identifier and finishes. | `TestAdmissionResetsOlderClientHistory`, `TestAdmissionResetsUnreachableHistory`, `TestResultAndRunAdmissionUseOneMachineLock`. |
| 6 | Rollback preserves the incumbent and ledger. Losing Welcome after transport leaves ordinary work waiting and redial adds no failure. The warning column and its true projection are gone. | `TestAdmissionHistoryCommitReplyLost`, `TestResetWaitsForFirstClientFrame`, `TestAdmissionResetsOlderClientHistory`, `TestLinkRevisionTwoMigration`. |
| 7 | An aged reset outcome stays terminal through the timeout pass and is removed by the existing terminal retention pass. | `TestHistoryRestoredSurvivesCommandSweep`. |

| # | Task | Anchor (file + symbol) |
|---|---|---|
| 3 | Carry `RunAnnouncement{ID, FirstEventNumber, AcknowledgedEventNumber, LastEventNumber}` from the verified Hello. Require a canonical version 7 universally unique run identifier, first in `[1, 2^63]`, and last and acknowledged in `[0, 2^63-1]`. Require acknowledged ≤ last and first minus one ≤ last. Check first before subtraction and bounds before signed conversion. Keep the run-pair check and refusal of a known superseded run. Reconnect of the latest run repeats first and may report fresh values for the other two numbers. | `src/server/internal/link/handshake.go` (`Service.handshake`), `src/server/internal/link/admission.go` (`RunAnnouncement`, `classifyRun`). |
| 4 | Read the mark, latest pair and pending boundary under the machine lock. Apply the three cases below before committing the new connection. Save the final mark with `admitted_run_id` and generation in the existing upsert, including first admission where the old mark is zero. Keep the saved first-minus-one pair per run. Reset drops the earlier pending pointer. Readiness still requires the admitted run’s own prefix. Keep the superseded run row for the existing identity check. | `src/server/internal/link/presence.go` (`State.BecomeCurrent`), `src/server/internal/link/admission.go` (`classifyRun`, `State.promoteRun`, `runReady`). |
| 5 | Settle the selected commands through `finishCommand` and the same registered part routes. Do this after the connection is stored and before the admission and readiness callbacks. Check and propagate their errors. After known commit, log the reconciliation in the handshake before Welcome and before the after-admission seam. Keep unknown admission commit handling through the normal Hub cleanup path. | New `src/server/internal/link/history_admission.go` follows `src/server/internal/link/inbox.go` (`State.settleCoveredResults`) and `src/server/internal/link/outbox_result.go` (`State.finishCommand`). `src/server/internal/link/handshake.go` (`Service.handshake`), `src/server/internal/link/parts.go` (`PartHooks`). |
| 6 | Remove the warning error, refusal write, handshake error branch, and generation column. Link removes its warning writer and reads in classification, promotion and presence. Machines drops `Presence.EventHistoryNeedsRecovery` and stops assigning the field it served to Website. Keep stream generation and call the promotion hook only when the ready pointer changes. | `src/server/internal/link/migrations/0003_link_revision_two.sql` (`recovery_set_generation`), `src/server/internal/link/admission.go` (`errRunBehindMark`, `recoveryDiagnosticError`, `classifyRun`, `State.promoteRun`), `src/server/internal/link/handshake.go` (`Service.handshake`), `src/server/internal/link/presence.go` (`State.BecomeCurrent`, `State.Presence`), `src/server/internal/machines/link.go` (`Presence`), `src/server/internal/machines/project.go` (`ProjectWithPresence`). |
| 7 | Keep the terminal row in the existing retention query and out of the pending timeout query. Use the existing terminal result path to clear payload and stage, record finish time and notify registered parts with a nil event watermark for the synthesized end. | `src/server/internal/link/outbox_result.go` (`State.finishCommand`), `src/server/internal/link/outbox_sweep.go` (`expiredCommandPage`, `finishedCommandPage`, `State.sweepCommandBatch`). |
| 8 | Carry the reset decision from admission to the writer as a private `reset` field on `Stream` and `Handle`. `State.BecomeCurrent` writes it and `Service.handshake` copies it. `Service.serve` initializes the writer’s private `commandCursor.standingOnly` from it. `claimNext` and `readClaimPage` use that mode to select only SetState, and preserve it across cursor resets until the first valid post-Welcome frame is handled. The writer then resets the cursor and opens the ordinary command path. Keep the current replay barrier in either mode. No state is stored for this wait. (critic-r1 1, logic-r1 1) | `src/server/internal/link/presence.go` (`Stream`), `src/server/internal/link/hub.go` (`Handle`), `src/server/internal/link/handshake.go` (`Service.handshake`), `src/server/internal/link/stream.go` (`Service.serve`, `Service.dispatch`), `src/server/internal/link/outbox_claim.go` (`commandCursor`, `claimNext`, `readClaimPage`). |

**Comparison and write order.** The run’s identifier and its first number still govern identity. The lock protects the mark, connection, ledger and callbacks in one admitting write.

1. If the mark is below acknowledged, raise it to acknowledged. Call `settleCoveredResults` for stages at or below the new mark. A raise alone keeps uncovered stages and result-free work pending. Log `link_history_mark_raised` with `machine_id`, `old_mark` and `new_mark`.
2. **No admission is refused because of history.** The client is behind, and the server resets, when the client's last number is below the mark, below the number of a waiting result, or below the boundary of an earlier pending run minus one. The same holds when a run that is new to the server starts at or below one of those numbers, except that a start at or below a mark raised in this same admission is simply ready. Every place where the built admission refuses a run for its numbers becomes a reset. Apply this rule after any raise and its covered settlements. Check the earlier pending boundary and highest remaining stage even for a reconnect of the latest known run. (architect-r1 1, logic-r1 2)
3. If reset is due, keep the resulting mark. Settle remaining stages by watermark and sequence with their original outcomes. Then settle pending unstaged ordinary commands with `handoff_started` in sequence as `OutcomeHistoryRestored`. Keep never-handed work and result-free SetState pending. Drop the old pending boundary and keep first minus one for the new run’s readiness. Log `link_history_restored` with `machine_id`, `mark` and `client_last_event_number`. In the fit case, keep the mark and use ordinary replay.

Log each applied reconciliation after the admitting write returns success. A definite rollback emits neither line. An unknown commit can leave the transaction durable without its log. The existing Hub path returns unavailable, and the next admission reads the committed state. Link handshake writes the diagnostics and operators read them. (architect-r1 5)

**Exact files.** Change `src/server/internal/link/{admission.go,handshake.go,hub.go,stream.go,outbox_claim.go,presence.go,migrations/0003_link_revision_two.sql,machinetest/machine.go,admission_v2_test.go,recovery_v2_test.go,migration_v2_test.go,settlement_joined_v2_test.go,settlement_v2_test.go,run_gate_test.go}` and `src/server/internal/machines/{link.go,project.go}`. Create `src/server/internal/link/{history_admission.go,history_admission_test.go}`. `Service.handshake` writes the two added `RunAnnouncement` fields from Hello and locked admission reads them. The scripted `machinetest.Machine` gains `AcknowledgedEventNumber, LastEventNumber uint64` set by fixture authors and written into Hello by its handshake. The test writer can give `submitAdmission` acknowledged equal to the fixture mark and last equal to the greater of that mark and first minus one. Use explicit counters for suffix and restore probes. Keep `newRecoveryMachinesClient` and `recoverySnapshot` for the waiting replay test. (logic-r1 4)

**Tests written first.**

- `admission_v2_test.go`, `TestRevisionTwoProofAndRunAdmission`. Verify signed invalid cases for acknowledged above last, first minus one above last, each range edge above the signed storage bound, first zero, and a valid empty history. Accept last = acknowledged = 2^63−1 and first = 2^63. Retain malformed run checks. Combine invalid ranges with unknown machine, unsupported revision and invalid Proof to verify precedence. For H9 use an incumbent with an ordinary pending command and compare its state, stream, command row and feed head.
- `history_admission_test.go`, `TestAdmissionRaisesHistoryMark`. Use mark 5, acknowledged 8, last 12, first 11 and stages at 7, 8 and 9. Check the committed mark, the exact raise log and two original outcomes before Welcome. Keep the stage at 9 and the result-free command waiting. Receive acknowledgements for 9 and 10 before any command. Prove the same write leaves another machine alone, and cover a first admission and the raised-mark exception for an unseen first at or below the new mark. Fail a later admission callback after the covered stages were visited. Assert rollback of the mark, stages, hooks, run pointers, incumbent, feed and reconcile log. Retry for their joint commit. (architect-r1 1, critic-r1 6)
- `history_admission_test.go`, `TestAdmissionResetsUnreachableHistory`. With mark 10 and first 12, report last 11 against pending replay-through 13 or a waiting stage at 13, in separate cases. Expect Welcome at 10, a reset, original stage outcome if present, and ordinary work held until event 11 is acknowledged. Repeat with first at the prior fence and a last number that covers it. Include first 11 as a ready case and a fit control above the old fences. In a raise plus reset, raise 5 to 8 with first 11 and last 12 against replay-through 13 or an uncovered stage at 13. Assert admission at 8 and its own barrier through 10. (architect-r1 1, logic-r1 2)
- `history_admission_test.go`, `TestAdmissionResetsOlderClientHistory`. Start at mark 10 with an earlier pending prefix through 13 and an unseen first 6, acknowledged 0 and last 5. Expect unchanged Welcome, the exact reset log, a ready run and one ready callback. Settle stages in watermark order. A stage at or below mark 10 is a synthetic row seeded through the observer because the normal event and result writes would have settled it. Use true bit fixtures for prior durable handoffs, including a reassigned command and the no-frame windows in item 1. Assert their terminal outcome, notice eligibility for human-requested kinds once item 4 is present, single settlement, nil synthetic watermark and absence of their identifiers on replacement and redial. Put a never-handed scan behind the handed scan. After the client frame, send that original identifier and finish it. Preserve a claim-only command and SetState. Send fresh Facts and HarnessesFound at 11 and 12 and observe Online. Check column absence and that field 19, if present in the descriptor, has no true value. (critic-r1 2, logic-r1 3, critic-r1 5)
- Replace the warning tests in `recovery_v2_test.go`. `TestAdmissionHistoryCommitReplyLost` covers known rollback, a confirmed reset before Welcome transport, and a committed admission with a lost reply. Test both reset and raise on the lost-reply path. Verify the committed mark, ledger, hooks and feed at the write boundary. A raise stays durable and emits no raise line after the lost reply or on a fit retry. (architect-r1 5)
- `TestResetWaitsForFirstClientFrame` uses a transport wrapper to hold Welcome after the server's send succeeds. Give the writer a turn with queued ordinary work and verify no ordinary claim, marker or frame. SetState can pass when ready. Drop the stream and redial. The failed set stays the same. Use a heartbeat as the first frame and observe its acknowledgement before the queued identifier. Item 4 verifies the corresponding watch entries. (critic-r1 1, logic-r1 1)
- `settlement_joined_v2_test.go`, `TestResultAndRunAdmissionUseOneMachineLock`. Drive both lock orders with a real staged result and reset. Assert the stage keeps its result if it wins. If admission wins, the handed command fails and the old result hits the current-stream fence. Observe the competing PostgreSQL row lock before releasing it.
- `history_admission_test.go`, `TestHistoryRestoredSurvivesCommandSweep`. Put a history-restored command past the ordinary pending timeout with a recent finish time and observe no second callback or change in outcome. Age its terminal time beyond seven days, run the existing sweep and observe deletion. Include a neighboring eligible pending timeout and ensure it still settles.

**Existing tests to replace or adapt.** The frozen-file inventory is in [scouting.md](scouting.md). The writer updates these before the build. The first red observation is a signed reset fixture still receiving the old history refusal. A test naming a new member can instead record the compiler error. (critic-r1 4)

| File | Existing test or helper | Reason |
|---|---|---|
| `src/server/internal/link/admission_v2_test.go` | `TestRevisionTwoProofAndRunAdmission`, including `AtMaximumMark` and `ScriptedProcessRepeatsItsPair`. | Replace the behind-mark refusal with maximum-mark admission. Supply valid ranges for the replay peer and preserve the proof and validation controls. |
| `src/server/internal/link/admission_v2_test.go` | `TestRunAdmissionPersistsAcrossRestart` and `submitAdmission`. | Update the `PendingRun` and `StagedWatermark` refusals to the reset rule. Use isolated fixtures or new run identifiers after those attempts succeed. Keep the immutable pair, superseded run, fit, callback and restart checks. |
| `src/server/internal/link/recovery_v2_test.go` | `TestRecoveryWarningFollowsLaterReadyAdmission` and `TestRecoveryDiagnosticCommitReplyLost`. | Remove the warning-only expectation and obsolete helpers. Replace them with `TestAdmissionHistoryCommitReplyLost` and `TestResetWaitsForFirstClientFrame`. |
| `src/server/internal/link/migration_v2_test.go` | `TestLinkRevisionTwoMigration`. | Replace column-exists, warning generation and negative-generation checks with column absence. Retain schema 3, row preservation, run-fence and removal assertions, and compare the prior fields using the helper already adjusted in item 1. |
| `src/server/internal/link/settlement_joined_v2_test.go` | `TestResultAndRunAdmissionUseOneMachineLock` and `TestLinkRemovalSettlesAndCallsParts/FlaggedMachineRollsBackAndRetries`. | Replace the warning-dependent race and replace the flagged removal fixture with `StagedMachineRollsBackAndRetries`. Keep rollback, staged outcome, and part-operation assertions. |
| `src/server/internal/link/run_gate_test.go` | `TestRunBarrierDoesNotUseCommandPermit` and `TestReadyRunNoticeIsTransactional`. | Supply last numbers to the four direct admissions for their existing prefixes. Keep `ClaimFence`, `SendFence`, `LatestAdmittedRun` and the stale acknowledgement case on their original path. |
| `src/server/internal/link/settlement_v2_test.go` | `TestStagedResultSurvivesRestartAndSweep`. | Reconnect the same run directly with acknowledged 5 and last 9. Preserve the stage, payload, dispatch and no-callback checks. (logic-r1 4) |

Audit shared signed peers and direct admissions after a nonzero mark. Give healthy replay fixtures compatible history. Zero acknowledged and last mean empty history, with first 1. (logic-r1 4)

**Risky mutations.** Move reset or raise before Proof, use the wrong machine identifier for selection, move the history write outside admission, keep an old history refusal, bypass the post-Welcome frame gate, fail staged work with the synthesized outcome, filter reset settlements by `dispatched` only, fail claimed-only or standing work, or call a settlement hook for a terminal row on redial. Mutate the normal replay gate to send before the last replay acknowledgement. The decision-order, transaction, callback, readiness and command-frame assertions must detect their corresponding mutations.

| Risk | Severity | Mitigation |
|---|---|---|
| A reset and an old stream result can select incompatible outcomes. | High | Use one machine lock. Test both lock orders and verify the winning result, terminal row and old-stream fence. |
| A mark raise can settle work or release the run too early. | High | Keep uncovered stages, exercise a second machine and wait for the new run's remaining replay prefix before releasing its first command. |

**Verify** with the tests in rows 3–7, `TestEventTable`, and `TestReadyRunNoticeIsTransactional`. Use signed scripted peers and the disposable PostgreSQL wrapper. Device checks are unnecessary.

**Interfaces and design.** The wire uses `Hello.acknowledged_event_number` (6), `Hello.last_event_number` (7), and `Welcome.last_event_number`. Keep `State.BecomeCurrent(ctx context.Context, machineID, streamID, address string, announcement RunAnnouncement) (Stream, error)` and existing `PartHooks` signatures. The history checks are H1, H2, H3, H4, H5, H6, H7, H8, H9 H13, and the server projection part of H11. This item preserves foundation D5, D7, R3, R4, R6 and C10–C12.

**WS-3 — A lost folder report ends the website call**

Item 3 of 4, scope `server/backend`. Backend, low, because an existing settlement hook carries the new outcome. It takes the outcome name from item 1 and builds its real waiting-call test with item 2 present. Item 4 may build alongside it. The reset and mapping land together. (architect-r1 2)

Use the registered folder settlement hook so the caller reads the failure on its next poll.

| # | Criterion | Observed by (test id / command / on-device step) |
|---|---|---|
| 8 | A handed folder look without a report fails while its original call waits. A lost report with an already staged result fails the folder call and preserves the command's own outcome. A finished report keeps its reply. A never-handed look can still complete. | `TestProjectCallEndsAfterHistoryRestore`. |
| 9 | A failed large removal leaves the staged command, open operation and repository rows intact. A retry removes the machine and records the matching settlements and visible repository changes. | `TestProjectStartupRepositoryWatch/LargeStagedRemoval`. |

| # | Task | Anchor (file + symbol) |
|---|---|---|
| 9 | Route `history_restored` to the existing `no_answer` failure for an open matching folder operation. Use the same stored error code `deadline_exceeded` and sentence `The machine did not answer the folder request.` Link passes the stored outcome through the application’s registered hook, and Projects writes the failed row that the website call reads. A stage settled as `done` with no report already takes that route. Keep the outcome-specific mapping for other real outcomes. A completed operation ignores later settlement. A never-handed look keeps its open operation and goes out in order. | `src/server/internal/projects/reports.go` (`Service.SettleCommand`, `Service.ApplyFolderSeen`), `src/server/internal/projects/errors.go` (`storedFolderFailure`), `src/server/internal/projects/operations.go` (`waitFolderOperation`), `src/server/internal/app/projects_hooks.go` (`registerProjectHooks`). |
| 10 | Replace the artificial warning setup in the large-removal test with the existing prepared stage and open operation. Retain the 257-repository fixture, rollback and retry, and command and operation checks. | `src/server/internal/app/projects_test.go` (`TestProjectStartupRepositoryWatch`, `testProjectAppLargeRemoval`). |

**Exact files.** Change `src/server/internal/projects/reports.go` and `src/server/internal/app/projects_test.go`. Create `src/server/internal/app/history_projects_test.go`. The existing frozen `TestProjectStartupRepositoryWatch/LargeFlaggedRemoval` is replaced by `LargeStagedRemoval` because its refused-run warning setup is obsolete. Update `testProjectAppLargeRemoval` with the replacement setup. Its unflagged `LargeRemoval` control keeps the same coverage.

**Test written first.** In `history_projects_test.go`, `TestProjectCallEndsAfterHistoryRestore` holds real keyed InspectFolder and AddRepository calls that lack a report. A signed reset after durable dispatch yields `history_restored`, an operation with `no_answer`, and the fixed `deadline_exceeded` well before 25 seconds. A replayed key returns that same failure. This caller response is the first red assertion. A waiting `done` keeps its outcome and the call fails. An already applied report keeps its reply. A never-handed look goes out after reset and its original call can succeed. Use the application’s registered hook and match machine, operation and command identifiers.

**Risky mutations.** Drop the settlement mapping, remove the open-state predicate, or settle the operation outside the Link write. Test with a later failing admission hook or a pre-commit admission fault to show the folder call and operation remain open when reset rolls back. Prove each mutation violates a matching assertion.

| Risk | Severity | Mitigation |
|---|---|---|
| A call waits until its ordinary timeout or a successful folder record is overwritten. | High | Assert the stored operation and the prompt response together. Preserve the open-state predicate and test a successful report followed by a reset. |

**Verify** with `TestProjectCallEndsAfterHistoryRestore`, `TestProjectStartupRepositoryWatch`, and `TestFolderReportPrecedesSettlement` against the disposable PostgreSQL environment. Device checks are unnecessary.

**Interfaces and design.** Keep `projects.Service.SettleCommand(ctx context.Context, tx *store.Tx, machineID, commandID, outcome string) error`, `folder_operations.state`, and `folder_operations.failure = 'no_answer'` as the call boundary. This item covers the server portion of H5 and foundation R3, R4, R6 and R8.

**WS-4 — The machine watch announces failed requests and their removal**

Item 4 of 4, scope `server/backend`. Backend, medium, because arrivals, retries, removal and idle expiry publish into the same ordered feed. It needs item 2 and may run beside item 3.

The nullable command deadline records display eligibility. Clearing it leaves the terminal outcome available for ordinary retention.

| # | Criterion | Observed by (test id / command / on-device step) |
|---|---|---|
| 10 | A snapshot or saved update has one entry per eligible scan or restart with the command identifier, kind and finish time. The list survives a restart within its lifetime. Staged and standing work, folder looks and other outcomes are absent. | `TestWatchClientsListsRestoredRequests`. |
| 11 | A new same-kind request, removal, and the ten-minute expiry each remove the entry from a live watch. A rolled-back or replayed request key cannot dismiss an entry. An idle expiry needs no other machine event. | `TestWatchClientsDismissesRestoredRequestsOnRetryAndRemoval`, `TestWatchClientsExpiresRestoredRequestsWhileIdle`. |

| # | Task | Anchor (file + symbol) |
|---|---|---|
| 11 | In schema change 0003 add `link_commands.failed_request_until timestamptz` and a partial due index over `(failed_request_until, machine_id, seq)` for rows with a deadline. Require a terminal `history_restored` outcome on scan or restart whenever the deadline is non-null. Require a finish time before that deadline. In `finishCommand` sample the database clock once for `finished_at` and the deadline. Set the deadline only for those two kinds. Item 2's same-write machine touch publishes arrival. Link settlement writes the deadline. Link’s projection and expiry worker read it, and Link enqueue, removal and expiry clear it. | `src/server/internal/link/migrations/0003_link_revision_two.sql` (`link_commands_stage`), `src/server/internal/link/outbox_result.go` (`State.finishCommand`), `src/server/internal/link/presence.go` (`State.BecomeCurrent`). |
| 12 | Load failures for the requested machine identifiers after closing the presence query, in the same repeatable read. Each committed membership change records a Machines reference. A delayed watch loads the current record at each saved reference and can pass over a transient membership. (architect-r1 6, logic-r1 5) Use one database time per query and `failed_request_until > time`. Sort by `finished_at DESC, seq DESC`. Map scan and restart to the matching generated enum values. Link writes `machines.Presence.FailedRequests []*lgtmv1.FailedClientRequest` and `ProjectWithPresence` reads it for the client projection even when the stream is offline. Website reads the generated `Client.failed_requests` in the normal watch. Use `WatchingPresence` to avoid loading the list for action eligibility and other callers. | New `src/server/internal/link/failed_requests.go` follows `src/server/internal/link/presence.go` (`State.Presence`). `src/server/internal/machines/link.go` (`Presence`), `src/server/internal/machines/project.go` (`ProjectWithPresence`), `src/server/internal/machines/watch.go` (`WatchClients`, `WatchingPresence`), `src/server/internal/watch/watch.go` (`Serve`, `readChange`). |
| 13 | In the locked successful enqueue write, clear deadlines of earlier `history_restored` commands for the same machine and action. Work queued before that failure does not dismiss it. Touch Machines once if the update cleared a row. Run the clear only after the insert succeeds. Store request receipt replay never reaches that insert. In `Forget`, clear outstanding deadlines for the removed machine in the removal write. The registry already publishes the removed key. | `src/server/internal/link/outbox.go` (`State.EnqueueCommand`), `src/server/internal/link/presence.go` (`State.Forget`), `src/server/internal/machines/commands.go` (`Service.queueConnectedAction`), `src/server/internal/machines/store.go` (`Registry.Touch`, `Registry.Delete`). |
| 14 | Page the due index at startup and each second, using one database cutoff per pass. Under the sweep’s no-wait machine lock, recheck the deadlines, clear them and touch Machines once per committed batch. Advance past busy or failed batches and retry them next pass. Join expiry on Link shutdown. The hourly sweep still handles terminal retention. | New `src/server/internal/link/failed_requests.go` follows `src/server/internal/link/outbox_sweep.go` (`State.sweepCommandBatch`, `State.RunCommandSweep`). `src/server/internal/link/run.go` (`Service.Run`). |

**Exact files.** Change `src/server/internal/link/{migrations/0003_link_revision_two.sql,outbox_result.go,outbox.go,presence.go,run.go,migration_v2_test.go}` and `src/server/internal/machines/{link.go,project.go}`. Create `src/server/internal/link/failed_requests.go` and `src/server/internal/link/failed_requests_test.go`. Set the private `State.failedRequestLifetime time.Duration` to ten minutes in `NewState`. Configure it before workers start in package tests. Use the real worker and pause the first due-query read until the signed watch observes arrival. (critic-r1 7) A deadline is stable across server restarts. The test writer updates the existing frozen `TestLinkRevisionTwoMigration` through `linkMigrationOldRows` so its historical row comparison excludes this new nullable column. Keep `WatchClients`, the generic watcher, and existing signed-in action entry points.

**Tests written first.** In `failed_requests_test.go` use `integrationRemovalRoutes` for a signed-in Machines watch and command calls with both Link and Commands registered. Use signed peers and a PostgreSQL observer. Start and join the Link expiry worker in idle cases. The first red observation is an empty failed list after a recorded reset, or the missing private lifetime setting at compile time. (critic-r1 4, critic-r1 7)

- `TestWatchClientsListsRestoredRequests` opens a watch before reset and sees scan and restart entries with the exact command identifiers, kinds and database finish times in the saved frame. Verify the standard deadline equals finish plus ten minutes without waiting. Check that the schema rejects a deadline on a pending row. Include a stage, standing notice, folder look, ordinary failure and another machine. Confirm a restarted server's snapshot includes only the eligible entries. Lose a reset Welcome, redial and verify no second entry for the same identifier and no changed finish time. A same-kind command queued before failure does not suppress the entry.
- `TestWatchClientsDismissesRestoredRequestsOnRetryAndRemoval` first observes two kinds on one machine and the same kind on another. Enqueue the scan through the signed-in action after fresh facts permit it, using a fresh request key. Read a saved frame with the scan gone and the restart and other machine unaffected. Prove a failed or rolled-back enqueue and replay of a key from before a later failure leave that entry. Read a removed-key frame on machine removal and a fresh snapshot without the machine. Check the deadlines and feed for retry/removal serialization. Delay a second watcher before the saved-record read, commit reset and retry, then release it. Both ordered references carry the current list without resurrecting the failure. (architect-r1 6, logic-r1 5)
- `TestWatchClientsExpiresRestoredRequestsWhileIdle` uses a short configurable lifetime and sends no traffic during expiry. Subscribe before reset and observe the arrival before letting the expiry pass publish. Read the entry first, then the saved frame that removes it. A fresh watch at or after the deadline omits the entry even before publication. Verify one expiry change, no new settlement call, and continued expiry for a second machine while the first machine is locked. Retry the first batch after releasing its lock. Verify an expiry write that rolls back leaves the deadline available for retry.

**Risky mutations.** Remove the arrival or expiry feed reference, clear a deadline in a write separate from enqueue, clear both scan and restart kinds on a scan enqueue, skip the deadline recheck, or use a memory-only expiry list. The live watch, rollback, competing removal and restarted snapshot assertions must catch the respective changes.

| Risk | Severity | Mitigation |
|---|---|---|
| The bell remains stale after an idle expiry or after a retry. | High | Publish under the same write as the departure, assert the delivered watch frames, and test a fresh snapshot at the exact deadline. |
| A busy machine or failed feed write delays expiry for other machines. | Medium | Use bounded pages and a no-wait lock. Test a locked machine and a separate expiring machine in the same pass. |

**Verify** with the three watch tests, `TestWatchClientsSharedFollower`, and the Machines and Link package suites. The environment uses the disposable PostgreSQL wrapper. Device checks are unnecessary.

**Interfaces and design.** `Client.failed_requests` (20) contains `FailedClientRequest{id, kind, failed_at}` with `FAILED_CLIENT_REQUEST_KIND_SCAN_HARNESSES` or `FAILED_CLIENT_REQUEST_KIND_RESTART`. `id` is `link_commands.id` and `failed_at` is `finished_at`. The normal Machines saved and removed frames carry the changes. This item covers the notice side of H3, H4, H8 and H12 and foundation D5, R3–R5 and C12.

**Rollout detail for the Server boundary.** After the Website retirement item and Client commit, use the amended link base supplied by Contract and the orchestrator. Run the following command with the complete Server batch. Expect exit zero and execution of the Server and existing paired PostgreSQL cases. The handoff names the fixtures covered by the earlier builds. (architect-r1 3, critic-r1 3, logic-r1 6)

```sh
. .foundry/go-rewrite/link-base.txt
deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$LGTM_LINK_BASE" bash scripts/check-go.sh
```

Run each risky mutation’s selected test with the wrapper and `-count=1`. Record the failing observation, restore the implementation and rerun the test. Before implementation the writer records the expected red assertion or, for a test using a new member, the compiler’s actual diagnostic. The changed frozen tests are listed by work item. (critic-r1 4)

</details>

## Post-build checks

| Review check | Scenario and expected result |
|---|---|
| architect-r1 P1, critic-r1 P3 | Observe Welcome and command frames in the raise and higher-predecessor cases. A raise alone settles only covered stages. The admitted run waits for its own final replay acknowledgement. A failed downstream callback leaves mark, stages, run pointers, incumbent and feed unchanged and emits no reconciliation log. |
| architect-r1 P2, logic-r1 P2 | On the same machine, hold distinct waiting folder calls for staged, handed and never-handed commands. Abort the admitting write before commit, then retry. The calls stay open through rollback. On commit each operation ends only for its command, the stage keeps its outcome, and the never-handed look can finish on its original key. |
| architect-r1 P3, critic-r1 P2, logic-r1 P1 | Observe frames and ledger state around marker rollback, lost marker reply, replacement before transport and failed dispatch commit after transport. A saved marker alone never authorizes a result. Reset fails marked ordinary commands only once. Stall both send writes and verify they share a two-second budget and release the permit with the existing error. |
| critic-r1 P1 | Withhold a successfully sent reset Welcome from the client and let the writer run. Redial shows the original failed set and preserves the queued command, which goes out after the new client frame. |
| architect-r1 P4, critic-r1 P4, logic-r1 P3, logic-r1 P4 | Pause a watch before its saved-record read and commit reset and retry. References stay ordered and show the current list. Equal-time same-kind failures both appear in descending sequence and a later retry removes both. If retry wins after expiry selection, the worker emits no extra departure. With a full page of locked machines, an unrelated due machine publishes in the first pass. Retry busy or rolled-back writes later and verify one publication per remaining machine, including a due entry found at startup. |
| architect-r1 P5, critic-r1 P5 | Capture the integrated PostgreSQL gate at the orchestrator’s paired-test boundary. Verify that H1 to H8 and ordinary replay and revision 1 refusal cases executed. The Website runs both browser replacements. |
| logic-r1 P5 | For issue 1714, confirm that the authenticated machine named by Proof is the only machine whose mark can rise. Assert range validation precedes signed conversion and check both machines’ marks and feed head. This is a nonblocking security check. |

<details><summary><b>Traceability (gate 4)</b></summary>

Source universe is the six numbered deliveries in the Server assignment, H1 to H13 in `docs/specs/2026-11-28-server-authority-on-history-design.md`, the relevant foundation decisions D5 and D7, rules R3, R4, R5, R6, R8 and R10, checks C10, C11 and C12, and issue 1714.

| Source item | Workstream | Status |
|---|---|---|
| Delivery 1, admission comparison | WS-2 | Server proof. |
| Delivery 2, older-client reset | WS-1, WS-2, WS-3 | Server proof. |
| Delivery 3, older-server raise | WS-2 | Server proof. |
| Delivery 4, terminal outcome, callbacks and sweep | WS-1, WS-2, WS-3 | Server proof. |
| Delivery 5, failed requests | WS-4 | Server proof. |
| Delivery 6, warning removal | WS-2 | Server projection and schema proof. |
| H1 | WS-2 | Scripted older history, Welcome, fresh reports and Online. Website plan owns the paired proof. |
| H2 | WS-2 | Empty-range server acceptance. Website plan owns the missing-file paired proof. |
| H3 | WS-1, WS-2, WS-4 | Handed and queued scan paths and failed notice. Website plan owns the paired proof. |
| H4 | WS-1, WS-2, WS-4 | No restart command re-offer and correct notice kind. Website plan owns the paired proof. |
| H5 | WS-2, WS-3 | Staged result and waiting folder call. Website plan owns the paired proof. |
| H6 | WS-2 | Normal replay and command barrier. Website plan owns the paired proof. |
| H7 | WS-2 | Covered stages, retained suffix and Welcome at raised mark. Website plan owns the paired proof. |
| H8 | WS-2, WS-4 | Redial keeps terminal outcome and one notice. Website plan owns the paired proof. |
| H9 | WS-2 | Signed malformed-range tests. |
| H10 | Outside Server | The Client plan owns the file check and local exit. |
| H11 | WS-2 | The server stops projecting the field. Website owns the screen and field reservation. |
| H12 | WS-4 | Live list, enqueue, removal and expiry frames. Website owns the bell and repeat action. |
| H13 | WS-2 | A waiting result or pending boundary ahead of the restored history triggers reset without refusal. |
| Foundation D5 | WS-2, WS-4 | Retain the saved state and ordered feed. |
| Foundation D7 | WS-2 | Keep machine key proof ahead of an admitting write. |
| Foundation R3 | WS-2, WS-3, WS-4 | Use part interfaces for other parts' records. |
| Foundation R4 | WS-1, WS-2, WS-3, WS-4 | Keep changes within Store writes. |
| Foundation R5 | WS-4 | Use the common Watch source and follower. |
| Foundation R6 | WS-1, WS-2, WS-3 | Keep every affected command in the Link ledger. |
| Foundation R8 | WS-3 | Return the established Connect error sentence. |
| Foundation R10 | WS-1, WS-2, WS-3, WS-4 | Run server proofs against PostgreSQL and hand paired checks to Website. |
| Foundation C10 | WS-2 | Keep authentication and refusal precedence. |
| Foundation C11 | WS-2 | Exercise repeat, gap and replay ordering with real event writes. |
| Foundation C12 | WS-2, WS-4 | Whole-tree PostgreSQL gate and Server tests for joined history and feed writes. |
| Issue 1714 | WS-2 | Authenticated machine-scoped mark write. The hardening note is in the planner handoff. |

</details>

<details><summary><b>Guardrails triggered (gate 9)</b></summary>

| Repo rule (CLAUDE.md etc.) | How this plan satisfies it |
|---|---|
| `AGENTS.md`, What this project is. The server is written in Go and the parts meet through the contract. | The server consumes generated Go types after the Contract plan and publishes through the existing watch. |
| `AGENTS.md`, Where things are. The old engine and mock are references and contract changes start in `src/contracts/proto/`. | The Server scope is `src/server/`. Requests for wire and website changes go to their respective plans. |
| `AGENTS.md`, Habits 1 and 2. Credit copied code and record findings in the repository. | The plan reuses local code. The bounded result records the existing issue 1714 and hands dependencies to the orchestrator. |
| `AGENTS.md`, Habits 3 and 4. Work reaches the base through a pull request and the Herdr Synapse project is outside the push scope. | The planner hands off the files locally. The orchestrator owns integration. |
| `AGENTS.md`, Writing style for documents. Keep decisions dated and private details out. | The plan uses dated, attributed decisions and repository-relative paths. Verify it with the private-data check and direct review. |

</details>

<details><summary><b>Execution sizing (gate 10)</b></summary>

| Unit | Work area | Scope | Complexity | Why this complexity | Attack pass | Depends on |
|---|---|---|---|---|---|---|
| 1, command handoff | backend | `server/backend` | medium | A durable send boundary extends the current command fence and ledger constraints. | Yes. It changes the transport write path. | Contract. |
| 2, admission and warning removal | backend | `server/backend` | medium | The existing admission transaction combines the three history cases with settlement and readiness. | Yes. It changes verified stream admission. | Item 1. |
| 3, folder settlement | backend | `server/backend` | low | One additional outcome follows the existing route for a stored error. | Yes. It changes the outcome of a callable website operation. | Items 1 and 2. |
| 4, failed-request list and expiry | backend | `server/backend` | medium | A projection and a bounded expiry worker reuse the command ledger and machine feed. | Yes. It changes the watch and enqueues. | Item 2. |

Items 3 and 4 edit disjoint files and can run together. Items 1, 2 and 4 edit the Link schema in order. Ruling 6 assigns folders through the builder task files.

Load. Thirteen launches before repeated reviews, from one vendor. The cross-vendor rule is unmet under the owner's 2026-11-26 decision. (critic-r1 8)

</details>

<details><summary><b>Attack log (gate 7 — M/L only)</b></summary>

| Round | New findings (B/M/m) | Outcome |
|---|---|---|
| 1 | 0 blockers, 11 major reports, 10 minor reports. | Adjudicated in [the round register](attack/round-1-findings.md). The build and post-build checks carry the revised proofs. |

</details>
