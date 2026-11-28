---
topic: go-hist-client
status: done
tier: M
created: 2026-11-28
updated: 2026-11-28
epic: go-rewrite
---

# The client reconnects when its saved history is older than the server's

## Overview

When a machine loses or restores its saved event history, the client can reconnect using the last event number the server has applied. A client with intact enrollment can create a missing history file, learn the server's number, and send fresh facts and harness inventory without enrolling again.

The client keeps the numbered reports that the server still needs. If the server has already passed the client's last number, the client empties the old events and advances its local counter in one write. The client validates the retained events before deleting them. Its current reports use the new numbers while the existing event sequence still has room.

A mark that is too low closes only that connection. An unreadable or damaged history still stops the client and leaves the file available for inspection.

## Key decisions

The client sends the event numbers it has saved at each new connection. It also sends a boundary that identifies where this process started writing. That boundary stays fixed even when the server advances the event numbers.

Taking the server's mark uses one write. The client saves the next number and removes the old numbered events together. Existing terminal receipts keep their numbers. If the client still has to seal a receipt left unfinished by an earlier process, it saves that process's last number in the same write.

A read failure still stops the client with its existing diagnostic and exit status one. Detected damage still uses its existing recovery diagnostic and exit status zero. (critic-r1 1, logic-r1 3)

Full log → [decisions.md](decisions.md).

## Workstreams

### Each connection announces the client's saved numbers

A signed peer checks the saved numbers on successive connections and the fixed process boundary.

### A higher server mark is saved in one write

A reopened history shows either the complete old state or the complete adoption.

### The client reconnects and reports its current state

A low mark closes the stream. A usable higher mark lets the client resume fresh reports and replay saved results.

### A missing history starts empty after enrollment is verified

The executable creates an empty history after enrollment verification. Existing tests cover unreadable and damaged files.

## Rollout order

1. Land the Contract amendment and the Website's paired-test retirement item before landing the Client build.
2. Land the Client build before Server. The two teams can build in parallel in their own folders.
3. The Client merge is verified with its own signed-peer tests and the Go gate without PostgreSQL. Website owns the later paired history checks.

---
<!-- ⛔ implementation details and gate evidence below; owner overview is complete -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

WS-1 to WS-4 label the workstreams. H1 to H13 are the history checks.

**WS-1: Each connection announces the client's saved numbers**

Item 1 takes one snapshot of the committed event counters just before the client opens a stream. It uses the process announcement from startup for the process boundary and run identifier. Its scope is `client/backend`. It follows Contract and Website retirement. Item 2 shares its outbox file. The test writers for items 1 and 4 can prepare their separate cases in parallel.

**Files.** Change `src/client/internal/link/outbox.go` and `src/client/internal/link/conn.go`. Change the attempt call site in `src/client/internal/link/session.go`. Add `src/client/internal/link/history_hello_test.go`.

**Design.** History decisions 1 and 6, the Hello table and the immutable boundary under “What the client stops doing”. Client evidence for H6, H7, H8 and the valid announcements corresponding to H9.

**Done when**

| # | Criterion | Observed by |
|---|---|---|
| 1 | A dial reports the retained bounds and a later dial reports the new bounds with the same run identifier and boundary. An already empty file still announces its last acknowledged number. | `TestHistoryHelloUsesCommittedBounds` |
| 2 | A reply lost before Welcome leaves the saved announcement bounds and process pair available for the next dial. | `TestHistoryHelloRepeatsAfterLostWelcome` |

**Tasks**

| # | Task | Anchor |
|---|---|---|
| 1.1 | Add the package-private `historyBounds` value and `func (s *Store) historyBounds() historyBounds`. Read `next` and `count` under one store lock. The last number is `next - 1`, and the acknowledged number is `next - uint64(count) - 1`. Use the existing committed cache. | `src/client/internal/link/outbox.go` (`Store.Ack`, `Store.Next`) and `src/client/internal/link/store.go` (`eventSnapshot`, `inspectBuckets`). |
| 1.2 | Pass the snapshot separately from `runIdentity` in `clientRun.attempt` to `openSessionWithRevisionFence`. Send `Hello.AcknowledgedEventNumber` and `Hello.LastEventNumber` with `Hello.FirstEventNumber`. The attempt owner keeps the sample for Welcome handling in item 3. Keep the direct wrapper `openSession` callable with its current parameters, with an unacknowledged fixture whose last equals first minus one. | `src/client/internal/link/session.go` (`Run`, `clientRun.attempt`), `src/client/internal/link/run_identity.go` (`runIdentity`), and `src/client/internal/link/conn.go` (`openSession`, `openSessionWithRevisionFence`). |

**Tests written first.** In `src/client/internal/link/history_hello_test.go`, follow `TestRevisionTwoRunAnnouncement`.

- `TestHistoryHelloUsesCommittedBounds`. Seed events 1 to 4 and acknowledge 2 before starting the client. The first Hello reports first 5, acknowledged 2 and last 4. Give the client a signed waiting Welcome at 2. Receive and acknowledge 3 and 4. Disconnect after the acknowledgement is processed. The second Hello reports first 5, acknowledged 4 and last 4 with the same run identifier. In the new test file, use the commit seam to signal deletion of event 4 after commit. The existing acknowledgement helper is the pattern and only watches 1 and 2.
- `TestHistoryHelloRepeatsAfterLostWelcome`. Seed events 1 to 4 and acknowledge 2. Read Hello with first 5, acknowledged 2 and last 4, and verify Proof. Close the first attempt before sending Welcome. The next Hello repeats both bounds and the process pair. A second process using that history gets a different run identifier. Keep the new test's assertion on the nonzero wire numbers even if the process pair check already passes.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| An inconsistent sample or stale number can cause the server to settle history using the wrong bounds. | High | The wire test observes both numbers before and after a durable acknowledgement. The run boundary has its own storage. |

**Mutation proof.** This item is risky because the announced order affects admission. Cache the two numbers once at process startup and show `TestHistoryHelloUsesCommittedBounds` fail on the redial. Compute the acknowledged number from last alone and show it fail on the first dial.

**Verify.** Run `go test -race -count=1 -v ./src/client/internal/link -run '^(TestHistoryHelloUsesCommittedBounds|TestHistoryHelloRepeatsAfterLostWelcome|TestRevisionTwoRunAnnouncement)$'` on native Linux and macOS. Require the named passes and no skips.

**Names.** The wire fields are `lgtm.link.v1.Hello.acknowledged_event_number` and `last_event_number`, unsigned 64-bit fields 6 and 7. The existing `run_id`, `first_event_number`, and link revision 2 keep their meaning. Contract defines the fields, Client writes them, and Server reads them at admission. The Website paired tests read the generated getters. `Store.historyBounds` produces the private sample that the dial and Welcome paths read.

**WS-2: A higher server mark is saved in one write**

Item 2 supplies the storage operation. It follows item 1. Item 3 needs it to apply Welcome. Item 4 changes separate production files if its startup call-site edit is integrated after item 3.

**Files.** Change `src/client/internal/link/outbox.go` and `src/client/internal/link/receipts.go`. Add `src/client/internal/link/history_store_test.go`.

**Design.** History decisions 1 and 5, the Welcome branches under “How the two sides compare their numbers”, and the receipt exclusion under “What the client stops doing”. Client evidence for H1, H6, H7 and H10.

**Done when**

| # | Criterion | Observed by |
|---|---|---|
| 1 | Reopening after a higher mark shows an empty outbox, the adopted next number and byte-identical receipts. | `TestHistoryStoreAdoptsHigherMark` |
| 2 | An injected abort rolls back the event deletion and counter change together and leaves the in-memory event snapshot unpublished. | `TestHistoryStoreAdoptionRollsBack` |
| 3 | In-range, stale and unrepresentable marks leave the store unchanged at this step. The last legal mark can be adopted and reopened without overflow. | `TestHistoryStoreWelcomeBoundaries` |
| 4 | A retained row that fails a replay check prevents adoption and leaves the history file unchanged. | `TestHistoryStoreWelcomeBoundaries` |

**Tasks**

| # | Task | Anchor |
|---|---|---|
| 2.1 | Add `func (s *Store) adoptWelcomeMark(ctx context.Context, mark uint64, filter *OutgoingFilter, inheritedThrough *uint64) (adopted bool, err error)`. Return an error for a bad store, cancellation or a mark outside the allowed range. Return false without a write for an in-range mark. For a higher mark, validate the entire retained range with the existing consecutive-row, decode, size and text checks of replay. Hold the filter before the store lock, as replay does. Keep the store lock through validation and commit, and report cancellation through the existing stream path. Only then clear the events and write `meta.next = mark + 1` in one `updateContext` call. Publish the empty cached snapshot and the next number after commit. A failed row returns the existing damage error before any receipt or event write. (logic-r1 1) | `src/client/internal/link/outbox.go` (`Store.Ack`, `Store.appendAtNext`), `src/client/internal/link/store.go` (`Store.updateContext`), `src/client/internal/link/replay.go` (`validateReplayBatch`), and `src/client/internal/link/conn.go` (`errInvalidWelcome`). |
| 2.2 | Reuse the inherited-start sealing logic in the adoption transaction when item 3 supplies the original process boundary minus one in `inheritedThrough`. Validate receipt bounds against the pre-adoption committed last number. Require the supplied sealing number to be at or below that bound. Save the supplied number only on inherited revision 2 starts, using the existing interrupted encoding. Keep the ordinary `prepareRun()` path and its signature. Keep terminal receipts and enrollment records intact. A failed write uses the existing fence and the next process reopens the file. (logic-r1 4) | `src/client/internal/link/receipts.go` (`prepareRun`), and `src/client/internal/link/store.go` (`Store.ready`, `Store.updateContext`, `checkRunReceipts`). |

**Tests written first.** In `src/client/internal/link/history_store_test.go`, follow `TestAckRemovesUpToNumber` and the `swapCommit` fixture.

- `TestHistoryStoreAdoptsHigherMark`. Seed events 1 to 4, acknowledge 2 and save a receipt. Adopt 9. Observe one commit and zero retained bytes and rows. Reopen and read next 10 and bounds 9 and 9. Compare the saved receipt bytes. Append the next report and receive 10.
- `TestHistoryStoreAdoptionRollsBack`. Use the commit seam to run the reset callback in a real transaction and then abort before commit. Assert that the callback attempted both state changes. Inspect the still-old cached snapshot and fence, and reopen on a fresh object to observe the old counter, numbered rows and receipts. Add an uncertainty case that commits successfully and then reports an error. Seed an inherited started receipt for both cases, with process first 5. An aborted write keeps it started. A committed write seals it at 4. Assert that the failing store object permits no further writes.
- `TestHistoryStoreWelcomeBoundaries`. Check the acknowledged and last endpoints on a retained suffix and on an empty advanced store. Check one below the floor and marks above the legal ceiling, including the maximum unsigned value. No transaction runs for these cases. Seed a structurally sound store with one malformed event payload below the higher mark. Require `ErrStoreDamaged`, no commit, unchanged cached counters and byte-identical history. (logic-r1 1) Adopt `math.MaxInt64`, reopen at `math.MaxInt64+1`, and prove a later append cannot allocate another event.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A partial reset can resurrect the old events under a new counter, or lose them under the old counter. | High | Assert one transaction, inject rollback after the callback, and inspect both sides after reopening. |
| A large unsigned mark can produce an invalid saved counter. | High | Check the event ceiling before adding one and retain the existing exhausted-store behavior. |

**Mutation proof.** This item is risky because it deletes numbered rows. Remove the event deletion, commit the counter separately, or publish the in-memory snapshot before the commit result. Each mutation fails an adoption or rollback assertion. Remove the replay check or the legal ceiling check and show the boundary test fail. Seal the inherited receipt after the adoption commit and show the uncertain-commit case fail. (logic-r1 1, logic-r1 4)

**Verify.** Run `go test -race -count=1 -v ./src/client/internal/link -run '^(TestHistoryStoreAdoptsHigherMark|TestHistoryStoreAdoptionRollsBack|TestHistoryStoreWelcomeBoundaries|TestAckRefusesAhead)$'` on native Linux and macOS. Require the named passes and no skips.

**Names.** Item 2 provides `(*Store).adoptWelcomeMark`, which the stream owner in item 3 calls with the verified mark, report filter and optional original receipt watermark. The Client store writes `client.db`; Client startup and the paired fixtures read `meta.next` as an unsigned 64-bit big-endian counter and `events` as the bucket of numbered rows. The Client receipt code keeps reading the existing `receipts` encoding.

**WS-3: The client reconnects and reports its current state**

Item 3 uses the Welcome classification before the client exposes a live session to commands or starts gathering fresh reports. It follows items 1 and 2. Item 4 follows it because both edit the session and the old terminal-history test file.

**Files.** Change `src/client/internal/link/session.go` and `src/client/internal/link/report.go`. Add `src/client/internal/link/history_session_test.go`. Change `src/client/internal/link/replay_test.go`, `src/client/internal/link/session_test.go`, `src/client/internal/link/revision_two_recovery_test.go`, `src/client/internal/link/review_f_ack_test.go` and `src/client/internal/app/client_test.go` as inventoried below.

**Design.** History decisions 1, 3 and 5, the three Welcome branches and the final paragraph under “How the two sides compare their numbers”, and the receipt and stop rules under “What the client stops doing”. Client evidence for H1 and H3 to H8, with H10 for damage. H13 changes admission on the server. The first-frame rule applies with either usable Welcome case.

**Done when**

| # | Criterion | Observed by |
|---|---|---|
| 1 | A higher Welcome drops the old numbered events and sends current Facts and HarnessesFound above the mark when two event numbers remain. A reconnect repeats the run boundary and announces the adopted bounds. (critic-r1 5) | `TestHistoryWelcomeAdoptsAndReports` |
| 2 | A stale Welcome closes only that stream. The later usable mark permits replay. An in-range Welcome still screens the required suffix before dropping the prefix. | `TestHistoryWelcomeRetries`, `TestReplayResumesAboveFreshWelcomeAfterGap`, `TestRevisionTwoTerminalHistory` |
| 3 | The peer receives original receipt numbers on repeats and the exact durable finish number on each new result. A repeated scan does no second work. A repeated SetState keeps its standing-result semantics. (critic-r1 3, logic-r1 7) | `TestHistoryWelcomePreservesReceipts` |
| 4 | An invalid live acknowledgement is rejected at its arrival-time ceiling and never adopts a mark. The process can reconnect. | `TestReviewFAckCeilingUsesReceipt`, `TestHistoryLiveAckRetries` |
| 5 | The client hands off its first frame only after saving the Welcome mark. An old in-flight scan cannot publish above that mark, and a new scan can run. | `TestHistoryWelcomeAdoptsAndReports` |
| 6 | A new invocation after a failed or committed adoption announces the corresponding saved bounds. A committed adoption keeps the inherited receipt number. | `TestHistoryWelcomeRestartsAtCommit` |

**Tasks**

| # | Task | Anchor |
|---|---|---|
| 3.1 | After verified Welcome, reject a mark below the announced acknowledgement or above the signed event ceiling before calling `welcomed()` or joining the outage worker. The outage can append, so its acknowledged floor is stable. The existing failed-connect delay applies and the outage worker keeps running. Join it before comparing a usable mark with the current durable last number. (logic-r1 5) | `src/client/internal/link/session.go` (`clientRun.attempt`, `clientRun.stopOutage`, `clientRun.watchOutage`), and `src/client/internal/link/retry.go` (`supervise`). |
| 3.2 | If the mark is above the announced last number, hold the reporter publication lock across reconciliation. For a mark above the current last number, call the adoption operation from item 2 and supply the original process boundary minus one if receipts are still unprepared. For an in-range mark, use `newReplayWithFilter` to screen the required suffix and acknowledge the covered prefix. Keep any already-numbered suffix above the mark. After a successful reconciliation above the announced last number, discard the two unnumbered slots and advance both queue order floors to the current capture order. Publication already rejects an order at or below its floor. While still holding the publication lock, cancel any active requested scan. Release the lock before joining and settling it through the current command handler, with no session attached. This frees the active slot and settles the local receipt without sending a result for that attempt. For a recovery fault found in reconciliation, fence local writes before releasing a parked publisher. (critic-r1 2, logic-r1 2) | `src/client/internal/link/report.go` (`reportQueue`, `reporter.publish`, `reporter.flush`), `src/client/internal/link/commands.go` (`startScan`, `stopScan`, `settleScan`), and `src/client/internal/link/session.go` (`liveSession.serve`, `stopLocal`). |
| 3.3 | Finish Welcome reconciliation before enabling any post-Welcome handoff, including heartbeat and SetState results. After adoption, initialize the existing replay and handoff ceilings at the saved mark. For an in-range Welcome, keep ordinary receipt preparation. After adoption, the same write already sealed the inherited starts if preparation was due. Keep the existing terminal and fresh receipt readers and writers. A new result uses the durable last number at receipt finish, which may equal the adopted mark. Only after reconciliation, let the existing approved Welcome path gather current Facts and HarnessesFound. (logic-r1 4, critic-r1 3, logic-r1 7) | `src/client/internal/link/replay.go` (`newReplayWithFilter`, `screenReplay`, `replay.next`), `src/client/internal/link/receipts.go` (`prepareRun`, `writeFinishedReceipt`), and `src/client/internal/link/session.go` (`liveSession.serve`, `queueResult`). |
| 3.4 | Keep the live acknowledgement arrival and replay ceilings. Map an above-ceiling live acknowledgement to `errInvalidFrame` and end that stream. Keep `ErrAckAhead` for defensive store and replay calls. Remove `impossible_ack` from `recoveryStoreCode`. Genuine local faults and verified revision refusal still use their existing paths. | `src/client/internal/link/session.go` (`liveSession.serve`, `liveSession.receive`, `recoveryStoreCode`), `src/client/internal/link/replay.go` (`replay.ack`), and `src/client/internal/link/outbox.go` (`Store.Ack`). |

**Tests written first.** In `src/client/internal/link/history_session_test.go`, use the signed `runPeerFixture` and the actual `Run` entry point.

- `TestHistoryWelcomeAdoptsAndReports`. Seed old Facts and inventory under 1 and 2. Verify Hello at first 3 and last 2. Give an approved Welcome at 9. Park the history commit, queue a valid SetState on the peer, and assert no post-Welcome frame of any kind before releasing the commit. Observe current Facts and inventory under 10 and 11. After the acknowledgements, redial with the same process pair and bounds at least 11. In a separate in-range case, park the write that acknowledges a retained prefix and check the same first-frame rule. (H8, ruling 9)
- In the same test, hold an old requested scan across the second Welcome and hold the fresh Facts probe independently. In the jump case, fill the outbox to leave reports pending. For the late-suffix case, commit two writes after Hello and set the mark to the first of their numbers. Release the old scan after reconciliation and before the fresh probe. The old scan and pending reports contribute no newly numbered inventory. The next fresh capture supplies the inventory and a different requested scan completes. In the late-suffix case, require the already-numbered suffix above the mark at its original number and payload. (critic-r1 2, logic-r1 2)
- `TestHistoryWelcomeRetries`. With acknowledged 2 and retained events 3 and 4, reject a verified Welcome at 1 and accept 2 on redial with the same process pair. Replay 3 and 4. With an empty store at next 5, reject a mark below 4 and accept 4 on redial. Reject a mark above the event ceiling without wrapping. Measure the existing failed-connect delay for consecutive invalid marks with virtual time. On an approved outage, hold a folder completion until an unusable Welcome is rejected. Require the existing outage worker to settle it before a later valid Welcome, then verify replay of its numbered report. (logic-r1 5)
- `TestHistoryWelcomeCoveredDamage`. Seed a valid numbered row and a malformed retained payload, plus an inherited started receipt. Present a verified higher mark. Require the existing damage stop with one `link_stopped` diagnostic and no frame after Welcome. Compare file bytes after the client closes. Use the existing executable invalid-required-event case to verify the exit-status mapping. (logic-r1 1)
- `TestHistoryWelcomeRestartsAtCommit`. Seed events 1 to 4, acknowledge 2 and add an inherited started receipt. Abort the adoption before commit in one run and commit with an uncertain return in the other. Start a new invocation of the real `Run` on the same file in each case. Require a new identifier and Hello values `(first, acknowledged, last)` of `(5, 2, 4)` after abort and `(10, 9, 9)` after commit. Hold fresh appends until the second Hello is seen. On the committed branch retry the inherited command and require the interrupted result at 4. (critic-r1 4, logic-r1 4)
- `TestHistoryWelcomePreservesReceipts`. Seed three events, a finished scan at 2, a finished SetState at 3 and an inherited start. After an approved Welcome at 9, repeat those identifiers and require saved results at 2, 3 and 3 with the current attempts. Check the original terminal receipt bytes and no duplicate scan. In a named subtest, hold fresh report appends, send a new SetState and require its persisted and transmitted number to equal 9. In another, record the exact last number at the fresh scan's receipt commit, including its inventory. Append a separate report before result handoff and require the frame to keep the receipt's number, at or below the last at handoff. Run the same scan barrier assertion on a Welcome without adoption. (critic-r1 3, logic-r1 7)
- `TestHistoryLiveAckRetries`. Use a waiting peer with retained events 1 and 2. On the first stream only, park the sender after handoff of 1 while 2 is still unhanded. Send `EventAck.through` for 2. Require stream closure, zero acknowledgement writes, the same retained suffix on a second dial, and successful replay after a usable Welcome. Require a stream diagnostic and zero `link_stopped` lines before explicit cancellation.
- Replace the old terminal mark cases as inventoried below. Preserve the late-worker write-fence test by making event 3, the outage Facts append, unreadable through the existing commit seam after two good, acknowledged events. Give the second proven stream mark 2 and hold the requested scan until that stream closes. Assert that corruption of required event 3 still fences the late scan before its append or receipt write. Keep the separate valid last-event and revision refusal tests.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A low Welcome or live acknowledgement could drop valid queued events or permanently fence writes. | High | Check events and the next attempt on the wire and keep the delayed acknowledgement test. |
| Late writes or a receipt reseal could either reuse a number or create a false ordering barrier. | High | Join the outage owner before reconciliation and seal any inherited start in the adoption write. Test both inherited and current receipts. |
| An older capture or requested scan could publish after a reset. | Medium | Fence publication during reconciliation and retire the old scan before accepting commands. Observe the fresh payloads and their numbers. |

**Mutation proof.** This item is risky because it controls ordering. Classify a low mark as a store fault, accept a live acknowledgement at the processing-time ceiling, join the outage worker on rejected Welcome, bypass the publication cutoff, send a heartbeat before the history write, or stamp a fresh result with the adopted mark. Require the associated retry, report, first-frame or receipt test to fail. Bypass required suffix screening and show the retained corruption assertion fail.

**Verify.** On native Linux and macOS, run `go test -race -count=1 -v ./src/client/internal/link ./src/client/internal/app -run '^(TestHistoryWelcomeAdoptsAndReports|TestHistoryWelcomeRetries|TestHistoryWelcomeCoveredDamage|TestHistoryWelcomeRestartsAtCommit|TestHistoryWelcomePreservesReceipts|TestHistoryLiveAckRetries|TestReviewFAckCeilingUsesReceipt|TestReplayRejectsUnhandedAcknowledgement|TestReplayResumesAboveFreshWelcomeAfterGap|TestRevisionTwoTerminalHistory|TestAppRunStoreStatus)$'`. Require named passes and no skips. Run the full client suite on both systems.

**Names.** Keep `Welcome.last_event_number`, `EventAck.through` and `CommandResult.last_event_number`. Keep the existing `receipts` values and the exported `clienttest.Options` and `clienttest.Run` seams. The simulated retried commands use existing outcomes, including `COMMAND_OUTCOME_INTERRUPTED`. Client writes ordinary outcomes and Server reads them. Server owns `history_restored`. An H13 reset with a mark at or below the announced last uses the ordinary in-range rule.

**WS-4: A missing history starts empty after enrollment is verified**

Item 4 uses the existing safe creation path at the same point where Run now opens history. It follows item 3 for its first Welcome proof and for shared files. The existing application path validates the saved enrollment and matching key first.

**Files.** Change `src/client/internal/link/session.go`, `src/client/internal/app/revision_two_process_test.go`, `src/client/internal/app/client_test.go` and `src/client/internal/link/revision_two_recovery_test.go` as inventoried below.

**Design.** History decision 1 and the two file cases under “What the client stops doing”. H2 and H10. Keep the process mapping in `app.Run` and the installed service definitions.

**Done when**

| # | Criterion | Observed by |
|---|---|---|
| 1 | With intact enrollment, the real executable recreates the missing history, announces first 1 and both bounds zero, and sends the first fresh report above a higher Welcome. The saved key and identity bytes match. | `TestRevisionTwoExecutableStop/missing history resumes` |
| 2 | A true read failure retains status one and its plain `link_stopped` line. Detected damage retains status zero and its existing recovery diagnostic. A readable file with only write access denied retains its failure behavior. (critic-r1 1, logic-r1 3) | `TestRevisionTwoExecutableStop/unreadable store`, `TestRevisionTwoExecutableStop/invalid counter`, `TestRevisionTwoStoreOpenPermissionFailure`, and Linux `TestRevisionTwoStoreMetadataRead/temporary read fault` |
| 3 | Missing or mismatched enrollment prevents history creation and transport. | `TestRevisionTwoExecutableStop/missing history without usable enrollment` |

**Tasks**

| # | Task | Anchor |
|---|---|---|
| 4.1 | Call `CreateStore` from `link.Run` after the caller has validated the enrollment. The creation path runs only after the store path is confirmed missing. Reuse the folder claim, private temporary file, atomic placement and directory sync. Keep `OpenStore` available as the open-only entry point. | `src/client/internal/app/client.go` (`Run`, `Join`), `src/client/internal/link/session.go` (`Run`), `src/client/internal/link/store.go` (`CreateStore`, `OpenStore`, `openStore`, `createStoreFile`), `src/client/internal/state/folder.go` (`Open`), and `src/client/cmd/lgtm-client/main.go` (`run`). |

**Tests written first.**

- `src/client/internal/app/revision_two_process_test.go`, `TestRevisionTwoExecutableStop/missing history resumes`. Seed valid enrollment, remove only `client.db`, then start the built binary. Add the test-only optional `observeHello func(*linkv1.Hello)` field on `appPeer` and call it in `challenge` after basic validation. Use the signed peer to observe the zero bounds and first 1. Give the peer a higher mark such as 7 and require reports 8 and 9. Send the process a termination signal after both observations, wait for clean exit, and verify a durable store and unchanged enrollment bytes. Require zero history-stop logs before cancellation. Use the same process fixture for the missing or mismatched enrollment control. Observe status one, a startup error, no new file and zero connections.
- Run the unchanged executable unreadable and damaged-file cases, the portable open-permission cases, and the Linux metadata read-fault case. These assert the existing diagnostic and status for each failure. Keep the startup metadata classifiers and process mapping intact. (critic-r1 1, logic-r1 3)

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| Creating history after an arbitrary failure can replace important evidence or bypass enrollment. | High | Reuse the missing-only store operation and assert enrollment, unreadable and corruption controls at the executable. |
| Treating write or lock failures as unreadable would change supervisor behavior. | Medium | Reuse the same existing-file inspection and error paths. Run the present read and write denial controls. |

**Mutation proof.** This item is risky because it touches the enrollment gate and saved history. Recreate a store on a read failure, move creation ahead of enrollment verification, or treat every existence or access error as a missing file. Show the executable controls fail. Turn the existing unreadable case into a successful process exit and show the executable and Linux metadata tests fail.

**Verify.** Run `go test -race -count=1 -v ./src/client/internal/link ./src/client/internal/app -run '^(TestRevisionTwoExecutableStop|TestRevisionTwoStoreOpenPermissionFailure|TestRevisionTwoStoreMetadataRead|TestOpenStoreMissingAfterJoin|TestOpenStoreCrashDuringCreation)$'` as an ordinary user on native Linux and macOS. Require each applicable named pass. The metadata fault test is explicitly Linux-only. The portable executable and permission tests prove the same stop policy on macOS. Require no permission subtest skips.

**Names.** Keep `machine.key`, `identity.json` and `client.db`. Keep the `clienttest.Run` signature and application exit mapping. The new missing-file path uses the existing `CreateStore` function and creates the existing empty format.

**Existing test changes**

| File | Existing test or helper | Change and reason | Prior freeze |
|---|---|---|---|
| `src/client/internal/link/revision_two_recovery_test.go` | `TestRevisionTwoTerminalHistory` | Remove `welcome at next`, `empty suffix below floor` and `welcome below retained floor` in item 3. Replace them with adoption and retry assertions in the new session tests. In item 4 remove `missing database` and its table-only assertions in favor of the executable case. Change `late scan cannot settle after recovery` to use a damaged required event. Preserve genuine terminal cases and handoff controls. | Sprint 4 Client 3 and 8. |
| `src/client/internal/link/replay_test.go` | `TestReplayRejectsImpossibleMarks` | Keep the live replay ceiling part and name it `TestReplayRejectsUnhandedAcknowledgement`. Remove the old assertion that a high Welcome is terminal. Direct `newReplay` remains the normal replay primitive. | Sprint 3 Link B and Sprint 4 Client 1, 2, 3 and 8. |
| `src/client/internal/link/session_test.go` | `TestRetryFailureExitsAndKeepsStore` | Remove the impossible Welcome and live mark rows. The new session tests verify adoption and retry. Keep open, read, commit, exhaustion and cancellation cases. | Sprint 3 Link B and Sprint 4 Client 1, 2, 3 and 8. |
| `src/client/internal/link/review_f_ack_test.go` | `TestReviewFAckCeilingUsesReceipt` | Keep the arrival-time ceiling, stream-end timestamp and retained events. Give the manually constructed run a valid immutable boundary. Assert the stream protocol error and disconnect diagnostic in place of the store fault and terminal diagnostic. | Sprint 3 Link B and Sprint 4 Client 2, 3 and 8. |
| `src/client/internal/app/client_test.go` | `TestAppRunStoreStatus`, `appPeer.challenge` | In item 3 drop both impossible-mark rows and their peer scripts. Keep the sequence exhaustion and status mapping cases. In item 4 add the optional Hello observer for the executable fixture. Current peer behavior is preserved when the observer is absent. | Sprint 3 Link B and Sprint 4 Client 1b, 3 and 8. |
| `src/client/internal/app/revision_two_process_test.go` | `TestRevisionTwoExecutableStop` | Replace the old missing-history case with the executable recovery and enrollment controls. Retain the existing unreadable, damaged-store, verified revision refusal, restart and cleanup controls. | Sprint 4 Client 3 and 8. |

**Rollout detail**

1. The orchestrator checks the entry boundary after Contract and Website retirement. Load the amended base as below. Run `deploy/test/with-postgres.sh -- env "LGTM_LINK_BASE=$LGTM_LINK_BASE" bash scripts/check-go.sh` and require exit zero.
2. For each Client item, record the expected red assertion or, for a new member, the compiler's expected error. Rerun the named tests and mutations after the build.
3. At the Client-only merge, run `go test -race -count=1 -v ./src/client/...` on native Linux and macOS as an ordinary user. Run the Go gate without the optional paired database setting. Require exit zero from the client suite on both platforms and from the Go gate. Use the amended contract base in `.foundry/go-rewrite/link-base.txt`.

```sh
set -a
. .foundry/go-rewrite/link-base.txt
set +a
env -u LGTM_TEST_POSTGRES bash scripts/check-go.sh
```

**Post-build checks**

- Overlap the Hello sample with an append from last 4 to last 5 while the acknowledged number is 2. Hello must report 2 with either committed last number. In a test-only split-read mutation, force the append between the two reads and require the same assertion to catch the false floor. (logic-r1 6)
- Give an approved client signed marks at the existing maximum event number and one below it. At the ceiling no report fits. One below it, acknowledge the one remaining event so the existing exhaustion stop can run. On both, expect no wrapped number, durable next at `math.MaxInt64+1`, and the existing `sequence_exhausted` stop and status zero. Recovery after exhausting event numbers is outside this design. (critic-r1 5)

</details>

<details><summary><b>Traceability (gate 4)</b></summary>

Source universe. The history design of 2026-11-28 supplies its six decisions in table order, its three Welcome branches, client stop and receipt rules, inter-team work and checks H1 to H13. The bounded assignment supplies the five Client deliverables. The names table supplies the fields. The fold rulings of 2026-11-28 supply the revised build order, boundary gates and first-frame rule. The foundation design supplies decisions D1 to D23, rules R1 to R11 and checks C1 to C13 in document order. The affected sprint 4 proof references are R5, R6, R9, R10 and R11 as named by the history design. Issues 1632 to 1635, 1701 and 1702 point 1 and build loop phase 4 are the other source items.

| Source item | Workstream | Status |
|---|---|---|
| History decisions 1 and 5. Server authority and dropping covered events. | WS-1 to WS-4. | Client applies the mark and produces current reports. Server makes the admitting decision. |
| History decisions 2 to 4. Standing, commands and notification. | WS-3. | Server and Website own the settling and display. Client proves persisted receipt and result behavior and sends the ordinary result vocabulary. |
| History decision 6. Revision 2 is amended. | WS-1. | Build on Contract fields at revision 2. |
| History Hello table, Welcome branches, fresh reports, client stops and receipts. | WS-1 to WS-4. | Implement all assigned client behavior. |
| History H1 and H2. | WS-2 to WS-4. | Store, signed peer and executable proofs here. The paired owner proves Online. |
| History H3 to H5. | WS-3. | Client proves receipt replay and result bounds. Server and the paired owner prove command and folder outcomes. |
| History H6 and H7. | WS-1 to WS-3. | Replay, inclusive endpoints, announced floor and stale retry are tested. The pair proves server mark advancement. |
| History H8. | WS-1 and WS-3. | The Client proves loss before Welcome and no post-Welcome frame before reconciliation. The pair proves the server wait, repeat reset and bell display. |
| History H9 and H10. | WS-1, WS-3 and WS-4. | Client sends consistent Hello values. Server tests refusal. Client tests terminal damage. |
| History H11 and H12. | Other plans. | Website owns the display. Server owns the failed-request data. |
| History H13. | WS-3. | Server and Contract own admission. The Client uses the existing Welcome mark in both reset cases. |
| Fold rulings of 2026-11-28. | WS-1 to WS-4. | The Client follows the build order, preserves file stop behavior, and saves history before its first frame. |
| Assignment points 1, 2 and 3. | WS-1, WS-2, WS-3 and WS-4. | Announce, reconcile, retry and create a missing history after verification. |
| Assignment points 4 and 5. | WS-2 and WS-3. | Keep receipts and verify bounded results and fresh state. |
| Shared names and build order. | WS-1 to WS-4. | Keep contract field names and the independent client gate. |
| Foundation D1, D2, D4, D5, D7, D16, D17 and D19. | WS-1 to WS-4. | Keep component boundaries, Go, real PostgreSQL for paired tests, the server's held mark, proof and outbound retry. |
| Foundation D3, D6, D8 to D15, D18 and D20 to D23. | WS-1 to WS-4. | These belong to other parts or later waves. |
| Foundation R1 to R5. | WS-1 and WS-2. | Client edits its own folder and uses the reviewed contract. Database and Watch behavior belong to Server. |
| Foundation R6 to R11. | WS-1 to WS-4. | Keep stored commands, durable local numbering, screened reports and verification boundaries. The paired owner exercises the real link and database. |
| Foundation C6 to C11. | WS-1 to WS-4. | Keep enrollment, approval, liveness, authenticated peer and ordered replay for existing valid inputs. |
| Foundation C1 to C5, C12 and C13. | WS-1 to WS-4. | Stack and Server retain their own checks. The client's merge gate still runs repository-wide. |
| Sprint 4 R5, R6, R9, R10 and R11. | WS-1 to WS-4. | Preserve folder and receipt ordering, the run barrier and existing revision 1 behavior. Replace superseded history expectations in the Client suite and hand off the paired changes. |
| Issues 1632 to 1635. | WS-1 to WS-4. | Keep outbound retries and the existing proof, the public test entry points and complexity sizing. |
| Issue 1701 and issue 1702 point 1. | WS-1 to WS-4. | Implement the Client share of history reconciliation. The wire-size wording belongs to Contract. |
| Build loop phase 4. | WS-1 to WS-4. | Write tests first, freeze them, assign one writer for shared files and verify mutations for risky changes. |

</details>

<details><summary><b>Guardrails triggered (gate 9)</b></summary>

| Repo rule | How this plan satisfies it |
|---|---|
| `AGENTS.md`, “What this project is” and “Where things are”. | All build edits stay in the Go Client tree. Shared fields are requested from Contract. |
| `AGENTS.md`, “Habits”. | Reuse repository code without importing external material. Put new coordination requests in the bounded result. The orchestrator owns integration by pull request and any issue record. |
| `AGENTS.md`, “Writing style for documents”. | Use dated decisions, relative paths and no private addresses or quotations. Run the private-detail guard. |
| `.plans/epics/go-rewrite/epic.md`, “The teams, and what each may edit”. | The builder's task grants the Client folder. Website owns the paired change and Contract owns the fields. |

</details>

<details><summary><b>Execution sizing (gate 10)</b></summary>

| Unit | Work area | Scope | Complexity | Why this complexity | Attack pass | Depends on |
|---|---|---|---|---|---|---|
| 1 | backend | `client/backend` | low | Adds two fields from a locked sample to an existing announcement, with a signed fixture. | Yes | Contract and Website retirement. |
| 2 | backend | `client/backend` | medium | Adds one transaction, reuses replay checks and receipt sealing, and tests rollback and uncertain commit. | Yes | Item 1 for the shared outbox file. |
| 3 | backend | `client/backend` | medium | Reuses the stream owner, report order and scan cancellation at one Welcome boundary. | Yes | Items 1 and 2. |
| 4 | backend | `client/backend` | medium | Reuses file creation and exercises the existing startup outcomes with an executable fixture. | Yes | Item 3 for shared files and the first Welcome proof. |

Load. This plan counts 16 launches, including two planners, two plan reviewers, four test writers, four builders and four post-build reviewers. All are workers of one vendor under the decision of 2026-11-26. The cross-vendor rule is not met.

</details>

<details><summary><b>Attack log (gate 7)</b></summary>

| Round | New findings | Outcome |
|---|---|---|
| 1 | 12 findings in nine groups. | The [round register](attack/round-1-findings.md) records the individual outcomes and the changed headings. |

</details>
