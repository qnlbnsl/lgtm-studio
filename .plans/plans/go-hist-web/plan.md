---
topic: go-hist-web
status: done
tier: M
created: 2026-11-28
updated: 2026-11-28
epic: go-rewrite
---

# Show a failed machine request and prove history recovery

## What changes for a machine after a restore

A machine can come back online after its history is restored. Machines shows its connection or pairing state. The old history warning leaves the page.

If that recovery interrupts a scan or restart someone requested, the bell shows that it did not finish. The person can choose the entry to ask for the same action again. The server removes the entry when it accepts a later request of the same kind, when the machine is removed, or when ten minutes pass.

The paired tests cover older or missing client histories, a rolled-back server database and restores exposed by waiting work. A lost reply leaves one failure entry and keeps queued work unsent until the client sends its first frame.

## Why the bell uses the machine watch

The machine watch updates the open bell after a retry, expiry or removal.

Retiring the old paired cases first keeps the database gate usable during the rollout.

Full log → [decisions.md](decisions.md).

## Workstreams

### Remove the history warning from Machines

The offline detail and pairing flow remain available. The browser test covers the ordinary states and the removed warning.

### Put failed scans and restarts on the bell

Each failure has a retry action and an age. The Buildbox sample shows a failed scan without a real server.

### Prove recovery with both programs

First retire the paired assertions that expect a warning or a stop on a history mismatch. The subsequent tests control the link and read committed history and command state while the real programs reconnect.

### Reserve the former warning field

The generated machine record reserves field 19 and its former name.

## Rollout order

1. Build the Contract plan. It adds the new fields and keeps field 19 and its existing tests working.
2. Build item 1 to retire the obsolete paired cases and update the scripted messages. The paired suite passes with the original client and server behavior. (critic-r1 2, logic-r1 2)
3. Commit the Client plan. The Client and Server builders can work in parallel in their own folders.
4. Commit the Server plan. The database gate runs against both changed programs and the surviving paired suite.
5. Build items 2 and 3 in order. They remove the Machines warning and add the bell entries.
6. Build items 4 and 5 with both real programs in the tree. They add the paired history proofs, including H13.
7. Reserve field 19 and regenerate the contract in item 6. Update the remaining Contract tests in that same item. (critic-r1 1, logic-r1 1)

---
<!-- ⛔ implementation details and gate evidence below; owner overview is complete -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

**Workstream 1: Remove the history warning from Machines**

The design brief for both visible items is [What leaves and what arrives on the website](../../../docs/specs/2026-11-28-server-authority-on-history-design.md#what-leaves-and-what-arrives-on-the-website).

**Done when:**

| # | Criterion | Observed by (test id / command / on-device step) |
|---|---|---|
| 1 | The initial snapshot shows one of two machines online. The saved update shows two of two. The offline detail, removal confirmation and pairing dialog remain available. The history status and reason are absent. | `machines show their ordinary state without a history warning` in `machine-status.spec.ts`, at both configured widths. |

**Tasks:**

| # | Task | Anchor (file + symbol; line optional) |
|---|---|---|
| 2 | Change `src/frontend/src/screens/service.tsx`, `src/frontend/src/server/sync.ts` and `src/frontend/src/types.ts`. Add `src/frontend/e2e/machine-status.spec.ts`. Delete `src/frontend/e2e/machine-recovery.spec.ts` and `src/frontend/e2e/machine-recovery-review.spec.ts`. | `service.tsx` `Machines`, `MachineDetail`, `MachineRecoveryReason`, `PairMachine` and `machineAction`. `sync.ts` `toMachine`, `toJoining` and `applyClientChange`. `types.ts` `Machine` and `JoiningClient`. The target browser file follows `machine-recovery.spec.ts` `openMachines` and the shared `controlledWatch`. |

Remove the diagnostic label, its detail callout, the separate waiting row and the two warning projections. Keep the existing offline detail, master removal guard, removal confirmation and pairing dialog. The browser fixtures supply the warning. The mock has no old warning seed.

First write `machines show their ordinary state without a history warning`. Watch an offline worker, an online host and a waiting enrollment tied to the Add machine token. Set the old warning in the red fixture by decoding Protocol Buffers tag 19. The fixture avoids the removed generated property. Assert the `Offline` and `Online` cells, `1 of 2 online` and `<name> stopped answering at <time>` using a known last-seen time. Check the disabled master action and its reason, `The master runs the service and cannot be removed.` Require the worker confirmation `<name> is disconnected and forgotten. Its folders stay on its disk. Pair it again to bring it back.` The pairing dialog names the waiting machine and shows `Code matched`. Update the worker to Online and require `2 of 2 online`. `Out of sync` and `This machine's saved history is older than the server's.` are absent before and after the update. The initial run fails on the old status or reason.

Item 2 implements H11 and history decision 2. It preserves the ordinary website observations in foundation checks C6 to C9.

**Risks:**

| Risk | Severity | Mitigation |
|---|---|---|
| Removing the diagnostic branch hides the waiting enrollment or drops ordinary offline context. | Medium | Observe the pairing dialog and expanded ordinary details in the same controlled watch fixture. |

**Verify:** Run the website type check and the Machines spec at both Chromium widths.

**Workstream 2: Put failed scans and restarts on the bell**

The bell uses the machine watch and existing retry actions. Both samples share the mock engine.

**Done when:**

| # | Criterion | Observed by (test id / command / on-device step) |
|---|---|---|
| 2 | A failed scan appears with error tone, the action and the elapsed time. Its selection calls the original procedure for that machine. The next watched record clears it. | `failed scan retries the watched machine and clears on save`. |
| 3 | Restart uses its own procedure. The active command keeps its identity through a reorder. Removing it makes Enter inert until another entry is selected. A removed machine loses its entries and an old session cannot act. | `failed restart and long names stay inside the bell`, `keyboard selection follows the failed command` and `failed requests follow watch replacement and session loss`. |
| 4 | The watched entry leaves at ten minutes. The Buildbox sample clears it on retry or at its own deadline. | `an expiring failed request leaves on the watch`, `TestWatchClientsExpiresRestoredRequestsWhileIdle`, `the mock Buildbox offers one failed scan` and `the in-page sample expires a failed scan`. |

**Tasks:**

| # | Task | Anchor (file + symbol; line optional) |
|---|---|---|
| 3 | Change `src/frontend/src/app.tsx`, `src/frontend/src/ui.tsx`, `src/frontend/src/types.ts`, `src/frontend/src/server/sync.ts`, `src/frontend/src/screens/service.tsx`, `src/frontend/src/css/base.css`, `src/mock-server/src/sample.ts` and `src/mock-server/src/engine.ts`. Add `src/frontend/e2e/failed-machine-requests.spec.ts`. Extend `src/frontend/e2e/support/repository-server.ts` with restart procedure recording. Record the retry procedure and machine identifier. | `app.tsx` `Bell`. `ui.tsx` `Menu` and `MenuItem.hint`. `base.css` `.menu-item.two` and `.count.error`. `lib.tsx` `ago` and `useNow`. `sync.ts` `captureSession`, `machineCall`, `applyClientChange` and `clearMachines`. `service.tsx` `machineAction`. `sample.ts` `sampleClients`. `engine.ts` `createEngine`, `watchClients`, `save` and `scanClientHarnesses`. The target spec follows `machine-recovery.spec.ts` `openMachines` and `repository-server.ts` `serveRepositorySession`, `controlledWatch` and `startStandaloneMock`. |

Project `Client.failed_requests` as optional `Machine.failedRequests` records of `{ id, kind, failedAt }`. The machine watch projection writes them and `Bell` reads them. Accept `FailedClientRequestKind.SCAN_HARNESSES` and `FailedClientRequestKind.RESTART` with a nonempty identifier and a present timestamp converted to milliseconds by `timestampMs`. The watch owns membership. A timed-out command or another outcome does not appear. A same-kind command stored after the failure hides that entry. The earlier queued scan in H3 leaves it visible. (Ruling 12.)

List failed entries above the existing open requests and outside their six-entry limit. Keep the header, footer and trigger wording when there is no failure. When there are failures, use the error style for the combined count and give the trigger both counts when present. Each failure has its action label and the age line from decision 11. Wrap an unbroken name inside the current width.

Give the bell items a stable optional `MenuItem.id: string`. `Bell` writes it using the machine and command identifiers for failures, the existing request identifier for open requests, and a fixed identifier for the footer. `Menu` reads it for rendering and keyboard activation. A selection stays with its identifier across a reorder. Clear it and focus the menu container if it leaves. Enter then makes no call and opens no request until navigation selects a live item. Items without identifiers retain their current behavior. (critic-r1 3, logic-r1 3)

Reuse `scanClientHarnesses(scope: SessionScope, id: string): Promise<void>` and `reconnectClient(scope: SessionScope, id: string): Promise<void>` in `sync.ts`. Export the existing `machineAction(scope: SessionScope | null, call: (scope: SessionScope) => Promise<void>, done?: () => void): void` from `service.tsx` for `Bell` in `app.tsx`. Validate the rendered session and current machine and command membership on activation. The successful call leaves removal to the watch. A refusal shows the existing error toast only in the same session.

Seed one Buildbox scan at the engine's current time. The mock clears it through `save` on an accepted scan or ten minutes after failure, independently of simulation pace. The expiry callback checks for the same machine and request before saving the cleared record.

First write these tests in `failed-machine-requests.spec.ts`.

| Test | Assertions before production code |
|---|---|
| `failed scan retries the watched machine and clears on save` | Freeze the browser clock before the page loads. Start with an empty watch, then send a saved machine bearing one failed scan timestamped two minutes before that same instant. (critic-r1 9) Open the bell and assert an error count of one, the exact label, and “Did not finish 2 min ago.” Activate it and inspect one authenticated `ScanClientHarnesses` request with the machine identifier and zero `ReconnectClient` calls. Hold the saved update beyond the call reply and reopen the bell to prove watch ownership. Send an empty failed list and assert removal without reload. |
| `failed restart and long names stay inside the bell` | Use a snapshot with two distinct failure identifiers for one machine, including restart, and an unaffected machine. Use an unbroken long name at both widths. Use the frozen fixture clock to put the restart within the current minute and assert `Did not finish just now.` Seed one ordinary open request and its project from the sample state pattern. Assert a combined error count of three, both failure labels, the ordinary request and the existing header and footer. Require the failure rows to contain just their labels and age lines. (critic-r1 9) Compare the menu's scroll and client widths and each entry's width. Activate restart by keyboard and assert one `ReconnectClient` with the owning identifier, no scan, and no action on the other machine. |
| `keyboard selection follows the failed command` | Focus the scan with restart and an open request also available. Reorder the watched records and keep focus on the scan. Remove the scan while it is focused. Press Enter and assert zero calls and no navigation. Select restart by keyboard and assert exactly one call for that machine. (critic-r1 3, logic-r1 3) |
| `failed requests follow watch replacement and session loss` | Keep an open bell as a saved frame removes a failure or a removed frame removes its machine. Replace the watch with an empty snapshot and assert no retained count. Hold a retry reply across sign-out and sign-in to a fresh scope. Assert that the old result cannot show a toast in the new session and the old entry cannot issue a request there. Also reject a retry while current and assert the existing error toast with the entry still present. |
| `an expiring failed request leaves on the watch` | Install the browser clock, open the watched entry at failure age below ten minutes, and advance to one moment before expiry. Assert it remains. Advance to the ten-minute boundary and release the server fixture's empty saved record. Assert the open menu and count clear with no calls or reload. The Server plan supplies the real deadline and feed proof. |
| `the mock Buildbox offers one failed scan` | Open the standalone sample through `startStandaloneMock`. Assert one Buildbox scan entry, choose it, and assert the watch clears it. Smoke the same fixture record in the in-page sample. |
| `the in-page sample expires a failed scan` | Control the clock before the in-page engine starts. Leave Buildbox unselected. Check the entry just before its deadline and its removal on the engine’s saved update at expiry. Sign out and back in without changing the selected sample. Assert its new watch snapshot omits the entry. Disable the expiry callback and require this test to fail. (logic-r1 6) |

Item 3 implements the visible part of H12 and history decisions 3 and 4. Show red for the wrong procedure or machine, use of a replacement session or stale toast, merging an empty saved list into the old list, deletion of the mock timer, and index-based activation.

**Risks:**

| Risk | Severity | Mitigation |
|---|---|---|
| A stale action targets a second server or a signed-out session. | High | Use the current authenticated scope and the machine and command identifiers. Freeze the delayed checked calls and assert the stale route fails. |
| A long name changes the menu width or hides an action on a phone. | Medium | Wrap only the failed label and assert overflow and keyboard selection at both widths. |
| Reload or retry reintroduces a failure that already left the list. | Medium | Derive rows directly from watch snapshots and changes. Assert removal after reply, replacement, removal and expiry. |

**Verify:** Run both type checks and the bell spec at both Chromium widths and in both sample transports. Confirm real expiry with the Server’s `TestWatchClientsExpiresRestoredRequestsWhileIdle`.

**Workstream 3: Prove recovery with both programs**

Item 1 retires the superseded cases before the programs change. Items 4 and 5 add the new proofs after both programs and the website changes are present.

**Done when:**

| # | Criterion | Observed by (test id / command / on-device step) |
|---|---|---|
| 5 | The old paired warning and terminal mismatch expectations are retired. The surviving suite runs against the original client and server on the amended Contract. | Rollout step 2 exits zero. `TestSprintFourPendingRun`, `TestSprintFourWaitingReplay`, `TestRelaySprintFourControls/RunPair`, `TestLinkRevisionOneRefusal` and the corruption and receipt proofs run. (critic-r1 2, logic-r1 2) |
| 6 | The same enrollment survives a restored or missing history. A rollback within the retained range replays its suffix, and a larger rollback raises the server's mark. | `TestServerAuthorityOnHistory/H1`, `/H2`, `/H6` and `/H7`. |
| 7 | Reset settles delivered and staged work, preserves work never handed over and waits for a client frame before sending queued work. A waiting result or a pending run alone can trigger reset. | `TestServerAuthorityOnHistoryCommands/H3`, `/H4`, `/H5`, `/H8` and `/H13`. |
| 8 | The revision 1 refusal and receipts, ordinary replay and damaged history and receipts continue to run. | `TestLinkRevisionOneRefusal`, `TestSprintFourReceiptReplay/R11/LegacyReceiptAndBuffer`, `TestSprintFourPendingRun`, `TestSprintFourReceiptReplay`, `TestSprintFourCorruptRequiredHistoryStops` and the full paired command below. |

**Tasks:**

| # | Task | Anchor (file + symbol; line optional) |
|---|---|---|
| 1 | Change `src/linktest/sprint_four_history_test.go`, `src/linktest/sprint_four_run_test.go`, `src/linktest/outbox_test.go`, `src/linktest/relay_controls_test.go` and `src/linktest/relay_test.go`. | The old suite, `pairedMachineWatch` and `requireSingleHistoryStop` in `sprint_four_history_test.go`. `pairedScript.attempt` and `TestSprintFourPendingRun` in `sprint_four_run_test.go`. `authenticateScriptedLink` in `outbox_test.go`. `TestRelaySprintFourControls` in `relay_controls_test.go`. `legObservation`, `helloObservation` and `recordRequest` in `relay_test.go`. |
| 4 | Add H1, H2, H6 and H7 to `src/linktest/sprint_four_history_test.go`. | `pairedMachineWatch` and the closed file pattern in `command_fixture_test.go` `withClosedClientDB`. `checkAcknowledgedOutbox` in `sprint_four_fixture_test.go`. `installAudit`, `checkAudit` and `waitForAck` in `outbox_test.go`. |
| 5 | Add `src/linktest/sprint_four_history_commands_test.go`. Extend the controls in `src/linktest/command_fixture_test.go` and `src/linktest/relay_test.go`. | The target follows `TestLinkRestartReplaysAfterDroppedResult` in `commands_test.go` and `testPairedStagedFolder` in `sprint_four_settlement_test.go`. Use `newCommandFixture`, `requirePending` and `waitForStoredResult` in `command_fixture_test.go`, `newProjectFixture`, `beginAdd` and `waitProjectOperation` in `sprint_four_projects_test.go`, and `relay.Open` and `relayLeg.forwardRequests` in `relay_test.go`. |

**Item 1 retirement.** Delete the superseded cases listed in the existing-test inventory. Keep the standalone revision 1 refusal. Preserve the corrupt required-payload case as `TestSprintFourCorruptRequiredHistoryStops`, with its existing payload, clean stop, diagnostic and unchanged bytes. The item 1 writer names the retained test, and the paired gate runs it. Keep `requireSingleHistoryStop` for the damaged-receipt callers and keep `pairedMachineWatch` for item 5. Remove the warning-column read and retain mark, generation and run checks in `RestartMidDrain`. (critic-r1 2, logic-r1 2)

Populate both new history numbers at each existing scripted Hello. In `sprint_four_run_test.go`, `pairedScript.attempt` uses acknowledged zero and last equal to first minus one for prospective replay and equal-ready fixtures. In `outbox_test.go`, `authenticateScriptedLink` uses both equal to first minus one for its ready fixtures. In `relay_controls_test.go`, `RunPair` uses last equal to first minus one and acknowledged zero. `FolderIdentity` announces first one and both numbers zero to its scripted peer. The archived revision 1 Hello has no event boundary and both history numbers are zero. Keep the relay's original run-pair equality assertion. Record the mutable values as `legObservation.acknowledgedEventNumber` and `lastEventNumber`. `recordRequest` writes them and the history tests read them. The retirement test writer edits the named cases. The passing suite at rollout step 2 is its only proof. (critic-r1 8, logic-r1 7)

**Paired fixtures.** Use `servertest.Start` and `clienttest.Run` with disposable PostgreSQL and state folders. Key each gate and read, and release gates on cancellation. Stop and join the real client before saving, restoring or inspecting only its `client.db`. Item 4 writes package-local `saveHistory`, `restoreHistory` and `readClosedHistory(t *testing.T, opts clienttest.Options) (next uint64, retained []uint64, acknowledged uint64)` in `sprint_four_history_test.go`. Items 4 and 5 read those helpers. The read-only observer follows `checkAcknowledgedOutbox` for the eight-byte big-endian `meta.next` and numbered `events` keys.

First write these four cases in `sprint_four_history_test.go`. The Client builder supplies a test-only `clienttest.Options.AfterHistoryAdoption func(context.Context)`. Its session code invokes it synchronously after saving what an accepted Welcome asks of the history and before a report can append or any post-Welcome frame can leave. A nil callback leaves the ordinary path. The paired builder sets this callback in H1 and H8. The gate returns on cancellation. (logic-r1 4, ruling 9.)

| Test | Existing helpers and fixture | New observation and assertable result |
|---|---|---|
| H1 | Use `newCommandFixture`, `holdEvent`, `waitForAck` and the version probe. Save an older file containing a real retained scan report. Drain the original client to a mark above that file's last number, stop it, and restore the file. | Hold at `AfterHistoryAdoption`, observe Welcome and the unchanged server mark, then cancel and join the real client. Read the stopped history and require next exactly mark plus one and an empty retained suffix. Restore the same older file again and let the real client continue. Require the first new event at mark plus one, no overlapping number on the wire, both fresh report kinds applied and acknowledged, and the distinct version and inventory on the same Online machine. (logic-r1 4) |
| H2 | Start and stop a real approved fixture after acknowledged Facts and inventory. Use `join`, `startClient`, `waitForClient`, the Welcome observer and `mark`. Delete only `client.db`, leaving the original key and identity. | Read and compare the identity and key files before and after. Assert an accepted empty Hello with acknowledged and last both zero, a Welcome at the original nonzero mark, first report at mark plus one and Online for the original identifier. Confirm a new history file after a clean stop. |
| H6 | In a disposable pair, use the closed-store pattern of `seedPairedEvents` and `retainedPairedEvent` to leave only Facts at 11, 12 and 13 with next 14. Confirm acknowledged 10. Set the disconnected server fixture's mark to 13 and lower only that machine's mark to 11. Install the existing keyed `installAudit` after setup. | Hold event 14 and later effects. Require Welcome at 11, initial transmissions exactly 12 then 13 and durable acknowledgment through 13. `checkAudit` reads exactly the prior marks 11 and 12 in order, so event 11 is never applied again. Release fresh reports afterward. The ordinary replay suite preserves the equality case. (critic-r1 5) |
| H7 | Use `drainPairedInventory` and `requireAcknowledgedOutbox` to establish an acknowledged number above zero, then stop. Lower the disconnected machine's mark below that number with `execute` and read it keyed by machine. | Hold new report handoff and assert the real client's Hello floor minus one, Welcome at that number and committed database mark at that number before any report applies. Release reports, assert fresh Facts and HarnessesFound apply, and observe Online and a normal stop. The test fails if the client keeps redialing at the old mark. |

First write these five cases in `sprint_four_history_commands_test.go`. Start `pairedMachineWatch` before the observed reset. The Server writes `link_commands.handoff_started` when it durably decides to send a command. Items 4 and 5 use the ledger, and item 5 reads this flag for the handoff assertions. A prepared attempt does not establish handoff. Compose the optional keyed `relayControls.dropResult` predicate in `newCommandFixture` with its existing one-shot fallback. For H3, H4 and the result-free H13 case, capture the target identifier in `beforeReply` before its first delivery. The predicate drops only that identifier on its original leg. For H8, add a package-local `relayControls.observeUpstreamReply func(*linkv1.OpenResponse)`. The relay calls it immediately on upstream receipt, before waiting on downstream delivery. H8 supplies it and records the queued command even if the Welcome is held. Use `relayLeg.recordSend` for the first post-Welcome request sent upstream, including a heartbeat, and the upstream observer for command receipt. (critic-r1 4, critic-r1 7, rulings 9 and 10.)

| Test | Existing helpers and fixture | New observation and assertable result |
|---|---|---|
| H3 | Save an older file, advance the real client, and hold the first requested scan with the version probe. Drop any result of that exact scan on the original stream, even if the probe runs out of time. Queue another scan and record its identifier and sequence using the `requireUnclaimedScan` pattern. | After cutting and joining the original leg, confirm durable handoff of the first scan with no staged or final result and no handoff of the second. Restore the file. The first row becomes `history_restored` and its identifier stays off later streams. The queued scan keeps its identifier and completes as `done`. The watch holds exactly one failure with the first command's identifier, kind and failure time. On the extra reconnect, wait for acknowledged fresh Facts and HarnessesFound and the same machine to be Online. Require the entry still present before storing a later scan, then absent in its saved watch update. (critic-r1 7, logic-r1 5, rulings 10 and 12.) |
| H4 | Save the stopped enrolled file before requesting restart. Advance the mark using the real client. Follow `TestLinkRestartReplaysAfterDroppedResult`, dropping only the result for the original restart identifier and requiring exit 75. Restore the file without that receipt. | Confirm the original restart was handed over and its result was neither staged nor settled. After restore it ends as `history_restored` and the watch lists that identifier as a restart. No new leg carries it. A separately requested scan completes, and the replacement client stops with code zero. |
| H5 | Use `newProjectFixture` and `testPairedStagedFolder`'s result and event gates. Save an older file and advance the real client. Gate a scan event so its result stages. Start two distinct Add calls while the machine still holds its stream. Hold the first keyed inspection before its report, leaving the second folder command queued behind it without handoff. | Restore the file. Require the staged scan to settle with its original outcome. The first Add returns `deadline_exceeded` with `The machine did not answer the folder request.` before the ordinary wait ends. Its keyed operation becomes `failed` with `no_answer` and no reply. The second operation stays open, is sent with its original command and operation identifiers, and succeeds when its report gate is released. Only that operation saves a repository. Keep its report gate shut until the original call and failed row are both observed. The settled scan and both folder commands add no bell entries. (Rulings 11 and 12.) |
| H8 | Use H3's older file, one handed result-free scan and one queued scan. Hold the first reset's upstream Welcome in `beforeReply`. Capture its mark there. Set `relay.blockNew` before dropping that reply. The upstream observer records any commands sent while the Welcome is withheld. | With no post-Welcome client frame, require the first scan's terminal row and one matching watch entry **before** allowing another admission. After the cut and disconnection, the queued scan has no durable handoff or terminal result and its identifier never appeared upstream on that leg. No Welcome crossed downstream. Reopen the relay. Require the next upstream Welcome to repeat the run, boundary and mark. Hold the client in `AfterHistoryAdoption` and check that the queued scan still has no handoff. Release the callback. Observe the first client frame reach upstream, then the original queued scan arrive and finish. The original failed entry and its terminal time stay identical across the retry. (critic-r1 4, ruling 9.) |

| H13 | Use separate `WaitingResult` and `PendingRun` subcases. In the first, save an acknowledged file at mark M and stage a real scan result at M plus one behind its held event. Keep the run ready and the mark at M. In the second, leave a handed result-free scan and admit a signed `pairedScript.attempt` with a boundary at M plus three without draining it. Confirm the prior run is pending and there is no staged result. | Restore the real client's file with acknowledged and last both M. Assert Hello reports last at the mark and below the sole blocking number in each subcase. Every restored attempt receives Welcome at M, including a same-run retry after cutting its first Welcome. In `WaitingResult`, the original staged command settles with its known outcome and the bell stays empty. In `PendingRun`, the restored run is admitted and ready at its own boundary. The prior pending run no longer gates admission, and the handed result-free scan becomes `history_restored` without redelivery. Fresh reports are acknowledged and the original machine becomes Online in both subcases. (Ruling 8, design at `5d8d91db`.) |

Items 4 and 5 are medium and risky at the stream, transaction and file boundaries. Use bounded observations and cancellation-aware gates. H1 must fail if the adoption write waits for the first append or the fresh reports are suppressed. H2 must fail if a missing file still stops the client. H6 must fail if recovery skips replay. H7 must fail if admission leaves the old mark. H3 and H4 must fail if a handed scan or restart is reoffered, and H3 must fail if reset fails the queued scan. H5 must fail if the staged outcome changes, the original Add waits for its deadline, or the queued look fails. H8 must fail if settlement is deferred to redial, an entry is duplicated or its time changes, or the first-frame fence is removed. Observe early handoff under the H8 mutation while a reset leg has its first frame withheld. The Server test `TestResetWaitsForFirstClientFrame` also controls the writer turn. H13 must fail if either prior history-refusal predicate is restored. These integrated tests go red under a focused mutation. Where a first test names a member the build adds, record the expected compiler message as red under ruling 15.

Items 4 and 5 implement H1 to H8 and H13. Item 1 removes superseded Sprint 4 history assertions while retaining the ordinary R5, R6, R9, R10 and R11 proofs. This workstream implements history decisions 1, 3, 5 and 6. It uses foundation D1, D4, D5, D7 and D16, rules R4 to R6, R8 and R10, and C6 to C11.

**Risks:**

| Risk | Severity | Mitigation |
|---|---|---|
| Later events hide a bad mark or an early command delivery. | High | Gate events and read committed marks, terminal rows and run identifiers before releasing them. Check stream order and positive controls. |
| A header or prepared row looks like execution even though the real program never took the action. | High | Use client process results, a real version probe or folder inspection gate, and real command receipts or results as appropriate. |
| A late redial or gate races disposal and makes an absence assertion meaningless. | High | Observe complete relevant legs or successful later work before checking absence. Join the process before file operations. |
| Updating the shared scripted Hello changes the meaning of an existing proof. | Medium | Tell fixtures their modeled last and acknowledged values explicitly. Re-run the independent revision 1, stream fencing and deferred result cases. |

**Verify:** Run `deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 25m ./src/linktest/...`. Require exit zero under real PostgreSQL. Run again with `-v -run ^TestServerAuthorityOnHistory` and confirm both history families run.

**Workstream 4: Reserve the former warning field**

Item 6 removes the field and its remaining test references in one build.

**Done when:**

| # | Criterion | Observed by (test id / command / on-device step) |
|---|---|---|
| 9 | The live descriptor lacks field 19 and reserves its number and name. Field 20 and its shape are retained. Generated Go and TypeScript are reproducible. | `TestClientHistoryFieldIsReserved`, contract lint and a second identical generation. |
| 10 | The integrated tree passes the repository gate with the amended history base. | Rollout step 7 exits zero. |

**Tasks:**

| # | Task | Anchor (file + symbol; line optional) |
|---|---|---|
| 6 | Change `src/contracts/proto/lgtm/v1/clients.proto`, `src/contracts/review_a_test.go` and `src/contracts/service_discovery_test.go`. Regenerate `src/contracts/gen/go/lgtm/v1/clients.pb.go`, `src/contracts/gen/lgtm/v1/clients_pb.d.ts` and `src/contracts/gen/lgtm/v1/clients_pb.js`. Add `src/contracts/client_history_reservation_test.go`. | `clients.proto` `Client`, `buf.gen.yaml` outputs and `package.json` `generate` and `lint`. The Go target follows `TestGetServerServiceDiscoveryIsAdditive` and `TestProjectsMatchItsDescription`. |

Before editing the schema, write `TestClientHistoryFieldIsReserved`. Require the live field lookup at number 19 and name `event_history_needs_recovery` to be absent and both reservations to be present. Verify `failed_requests` stays repeated field 20 of type `lgtm.v1.FailedClientRequest`. The new test fails on the old descriptor. In the same item, retire `TestClientHistoryRecoveryIsAdditive` and delete `TestClientRecoveryFlagKeepsItsWatchJSONName`. Keep Contract's `TestClientFailedRequestsKeepTheirWatchJSONNames` in `service_discovery_test.go`, which checks the new list in both JavaScript Object Notation (JSON) watch arms. In `TestClientFailedRequestsAreAdditive`, replace the transitional field 19 shape assertion with number and name reservation assertions. Keep its other fields, enum, entry and binary watch assertions. If its descriptor check expects consecutive tags, use explicit tag checks across the reserved gap. Item 6 writes the reservation and regenerates the Go and TypeScript bindings. The reservation test reads the new descriptor. The server, website and sample use field 20 through the generated bindings. (critic-r1 1, logic-r1 1, ruling 1.)

Item 6 implements the history design's field reservation and foundation rule R2.

**Risks:**

| Risk | Severity | Mitigation |
|---|---|---|
| A field is dropped without reserving its name, or a remaining reader fails compilation. | Medium | Freeze the reservation test first. Inspect historical readers before regeneration, and run type checks for both website packages and the Go gate. |

**Verify:** Run `go test ./src/contracts -count=1` and `pnpm --filter @lgtm/api lint`. Run `pnpm --filter @lgtm/api generate` twice and require identical bindings. Run `pnpm --filter @lgtm/api check` on the committed build. No device check applies.

**Existing tests and frozen files**

| File and existing test | Owning item and reason |
|---|---|
| `src/linktest/sprint_four_history_test.go`, `TestSprintFourHistoryRecovery` and its `RevisionOneRefusal`, `WarningSurvivesRestart/WithoutStagedResult`, `WarningSurvivesRestart/WithStagedResult`, `RemoveInstead`, `DiagnosticCommit/BeforeDelivery`, `DiagnosticCommit/AfterCommit`, `ClientStop/MissingHistory`, `ClientStop/CorruptRequiredPayload` and `ClientStop/IncompatibleWelcomeMark` cases. Frozen in `frozen-s4-paired-1.sha256`. | Item 1 deletes the warning and terminal mismatch paths. It removes the duplicate revision refusal and retains `TestLinkRevisionOneRefusal` in `outbox_test.go`. It moves genuine corruption to the standalone test in the same file with its existing assertions. Item 4 appends new proofs. |
| `src/linktest/sprint_four_run_test.go`, `TestSprintFourPendingRun/RestartMidDrain` and `/EqualReadyBoundary`. Frozen in `frozen-s4-paired-1.sha256`. | Item 1 removes the warning-column check from `RestartMidDrain` and sets valid Hello values via `pairedScript.attempt`. Keep the ordinary fencing, readiness and gap proofs. |
| `src/linktest/outbox_test.go`, `TestLinkOutboxReplayAfterServerFailure` and `TestLinkRevisionOneRefusal`. Its helper also serves `src/linktest/reserved_result_test.go`, `TestLinkReservedCommandResult`. Frozen outbox file in `frozen-linktest-a.sha256` and `frozen-s4-paired-1.sha256`. | Item 1 populates the scripted Hellos with valid history and retains the same test behavior and revision refusal. |
| `src/linktest/relay_controls_test.go`, `TestRelaySprintFourControls/FolderIdentity` and `/RunPair`. The fixture `src/linktest/relay_test.go` is in `frozen-linktest-a.sha256` and `frozen-s4-paired-1.sha256`. The controls file is in the latter. | Item 1 adjusts the scripted Hello and records its numbers, keeping the existing run-pair assertion. Item 5 adds an upstream observation hook to the shared fixture. (critic-r1 8, logic-r1 7) |
| `src/linktest/sprint_four_waiting_test.go`, `TestSprintFourWaitingReplay` including `/StreamFencing`. The shared `pairedScript.attempt` also serves `TestSprintFourPendingRun/EqualReadyBoundary/ProjectsEffect` and `src/linktest/sprint_four_settlement_test.go`, `TestSprintFourFolderSettlement/R10/StagedAcrossRestart`. Frozen in `frozen-s4-paired-1.sha256`. | Item 1 changes the shared scripted setup. The named bodies stay as regression consumers. Run the full waiting-replay parent and the paired suite. (critic-r1 8, logic-r1 7) |
| `src/linktest/sprint_four_receipt_test.go`, `TestSprintFourReceiptReplay/DamagedMetadata/MissingWatermark` and `/InvalidWatermark`. Frozen in `frozen-s4-paired-1.sha256`. | Keep both callers and their existing stop assertions through item 1. `requireSingleHistoryStop` remains in the history fixture. |
| `src/linktest/command_fixture_test.go`, frozen in `frozen-linktest-a.sha256` and `frozen-s4-paired-1.sha256`. The `newCommandFixture` consumers in `src/linktest/commands_test.go` include `TestLinkCommandAttemptsAcrossReconnect`, `TestLinkRestartReplaysAfterDroppedResult`, `TestLinkSameStreamApproval`, `TestLinkScanDoesNotDelayRestart` and `TestLinkBusyScanExpiry`. | Item 5 composes the keyed result gate and preserves the one-shot default for existing callers. |
| `src/frontend/e2e/machine-recovery.spec.ts`, `machine recovery follows snapshots and updates` and `recovery state survives stale approval and clears on watched readiness`. Frozen in `frozen-s4-web-8.sha256` and `frozen-s4-web-wrap.sha256`. | Item 2 deletes old warning expectations. H11 covers the statuses and the repository session tests keep stale approval coverage. |
| `src/frontend/e2e/machine-recovery-review.spec.ts`, `open removal confirmation follows a watched recovery flag` and `a saved frame clears the warning and keeps the waiting machine`. Frozen in `frozen-s4-web-8r.sha256` and `frozen-s4-web-wrap.sha256`. | Item 2 deletes the obsolete wording and row expectations. H11 keeps the ordinary confirmation and pairing observations. |
| `src/frontend/e2e/support/repository-server.ts`, `sessionProcedure` and `serveRepositorySession`. Frozen in `frozen-s4-web-1.sha256` and `frozen-s4-web-wrap.sha256`. | Item 3 extends the fixture to record restart. The existing browser assertions stay. (critic-r1 8) |
| `src/contracts/service_discovery_test.go`, `TestClientHistoryRecoveryIsAdditive` with `all` and `saved`, and the new Contract test `TestClientFailedRequestsAreAdditive`. The file is frozen in `frozen-s4contract-a.sha256`. | Contract keeps the old field test green through addition by including field 20 in its exact field list and retaining the tested field 19 comment. Item 6 deletes that old test. It amends the new test's transitional requirement in the reserved descriptor. Preserve `TestGetServerServiceDiscoveryIsAdditive`. (logic-r1 1, logic-r1 7) |
| `src/contracts/review_a_test.go`, `TestClientRecoveryFlagKeepsItsWatchJSONName` with `all` and `saved`. Frozen in `frozen-s4contract-c.sha256`. | Contract keeps the test green. Item 6 deletes it in the reservation commit because it constructs the retired generated field. Keep Contract's new watch-name test in `service_discovery_test.go`. (critic-r1 1, critic-r1 8, logic-r1 7) |

**Rollout detail.** Use the amended Contract commit from the history base file. The orchestrator runs this command at steps 2, 4, 6 and 7. Require exit zero with PostgreSQL enabled at each boundary. Step 2 runs the surviving suite against the pre-history programs. Step 4 runs it after both programs change. Step 6 adds the new paired assertions. Step 7 includes all Contract tests after regeneration.

```bash
LGTM_LINK_BASE=$(sed -n 's/^LGTM_LINK_BASE=//p' .foundry/go-rewrite/link-base.txt)
deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$LGTM_LINK_BASE" bash scripts/check-go.sh
```

Step 5 runs both website package type checks and the browser suite. Run them again after the final reservation. Step 6 also runs the standalone paired race gate. Step 7 runs the generation checks above.

```bash
pnpm --filter @lgtm/frontend typecheck
pnpm --filter @lgtm/mock-server typecheck
pnpm exec playwright test --config src/frontend/playwright.config.ts
deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 25m ./src/linktest/...
```

**Post-build checks**

- Open the bell with a long name, ordinary requests and a failed command at both configured widths. Repeat in both sample transports and against the real stack. Reorder or expire the focused row over the watch. Its identity survives reordering, while removal leaves Enter inert until a new choice. The labels stay inside the menu and its ordinary actions remain available. (critic bell check, logic WEB-1)
- Send a machine with an omitted list, an unspecified kind, an empty command identifier or a missing timestamp. Each input produces zero actionable retries. A valid entry for the same machine appears and clears on its watched update. A valid future timestamp shows the bounded age text. (logic WEB-2)
- Repeat H4 and H5 with the race detector. Require durable handoff keyed to the original commands and completion of the cut leg before restoring the file. The original restart stays off the new stream. The stored folder failure arrives before the original Add deadline and the unhanded look succeeds. (critic H5 check, logic PAIR-1)
- Repeat H8 with a pending handed SetState beside the failed scan. It stays pending through the reset and can finish after Welcome. The queued scan stays unsent before the first client frame, and the one failed entry keeps its original time and identifier. Check upstream and downstream traces separately. (critic SetState check, logic PAIR-2)
- Collect the real database gate receipts for steps 2, 4, 6 and 7. Each must show exit zero. At steps 6 and 7, require the paired history tests to run. (critic gate check)

</details>

<details><summary><b>Traceability (gate 4)</b></summary>

The source universe is the five task deliverables, the six history decisions and checks H1 to H13, the shared names and the 2026-11-28 rulings. It includes the foundation decisions (D), rules (R) and checks (C) named below and affected Sprint 4 checks R5, R6, R9, R10 and R11.

| Source item | Workstream | Status |
|---|---|---|
| Task 1, history decision 2, H11 | Workstream 1 | Covered by item 2. |
| Task 2, history decisions 3 and 4, H12 | Workstream 2 and Workstream 3 | Browser and mock prove the entry and request. H3 proves the real watch and retry. The Server owns controlled real expiry and early removal. |
| Task 3, website names table and field 19 removal order | Workstream 4 | Covered by item 6. |
| Task 4, history decisions 1, 5 and 6, H1, H2, H6 and H7 | Workstream 3 | Covered by item 4. |
| Task 4, history decisions 1 and 3, H3, H4, H5, H8 and H13 | Workstream 3 | Covered by item 5. |
| Task 5 and the history-related portions of Sprint 4 R5, R6, R9, R10 and R11 | Workstream 3 | Item 1 retires superseded checks. H1 to H8 and H13 prove the amended cases. Preserve ordinary Sprint 4 proofs and send the exact Stack wording to the orchestrator. |
| Rulings 1 to 15 | Workstreams 1 to 4 | The rollout, bounded files, declaration of vendor and test-writing rules follow the rulings. Items 3 to 5 prove the amended runtime observations. Contract, Client and Server own their corresponding behavior. |
| H9 and H10 | Workstream 3 | Server and Client test ownership. Paired tests use valid announcements and preserve existing damaged receipt coverage. |
| Shared Hello fields, Welcome mark and `history_restored` | Workstream 3 | Fixture reads, operation and command assertions from the published names. |
| Shared field 20 message, kinds and watched lifetime | Workstream 2 and Workstream 3 | Covered by browser menu and H3, H4, H5 and H8 watch assertions. |
| Foundation D1 and D5, rules R2, R5 and R8, C6 to C9 | Workstream 1 and Workstream 2 | Reuse the attached machine watch, actions and status. |
| Foundation D4, D7 and D16, rules R4, R6 and R10, C10 and C11 | Workstream 2 and Workstream 3 | Use the real authenticated pair, preserve event order and run the unchanged revision fence. |

</details>

<details><summary><b>Guardrails triggered (gate 9)</b></summary>

| Repo rule | How this plan satisfies it |
|---|---|
| `AGENTS.md` directs website work to `src/frontend/` and contract changes to `src/contracts/proto/`. | The visible changes use the existing website. The field change starts in `clients.proto`. The task supplies the mock and paired-test exceptions. |
| `AGENTS.md` treats the old TypeScript engine as reference and requires credit for copied external code. | The work reuses repository fixtures. |
| `AGENTS.md` says the three programs meet through the contract. | The fixtures use real program entry points and read only disposable keyed state. The website uses generated records. |
| `AGENTS.md` records repository problems and sends finished work to the base through a pull request. | The bounded result carries the new seam and Stack findings for the orchestrator. The orchestrator handles the eventual integration. |
| `AGENTS.md` requires full sentences and repository-relative paths, and the assignment restricts file edits. | The fold verifies its files. Stack edits are requested in the result. |
| The build loop freezes tests and requires a mutation for risky changes. | Each item specifies the tests and observation. Risky items 3, 4 and 5 name the mutations. The test writer records an expected compiler diagnostic when a test names a member the build adds. The retirement adds no proof. |

</details>

<details><summary><b>Execution sizing (gate 10)</b></summary>

| Unit | Work area | Builder's permitted folders | Complexity | Why this complexity | Risky | Depends on |
|---|---|---|---|---|---|---|
| Item 1 | `backend` | `src/linktest/` | low | Retire superseded cases and set the numbers in existing scripted messages. | No | Contract. |
| Item 2 | `mobile-ui` | `src/frontend/` | low | Remove a conditional presentation and replace its fixtures. | No | Item 1 and both program commits. |
| Item 3 | `mobile-ui` | `src/frontend/` and `src/mock-server/` | medium | Join one menu to watched records and exercise the existing actions and sample engine. | Yes | Item 2. |
| Item 4 | `backend` | `src/linktest/` | medium | Reuse one closed-file pattern and existing stream controls for four history cases. | Yes | Item 3 and the Client test callback. |
| Item 5 | `backend` | `src/linktest/` | medium | Reuse the established command and Projects fixtures for reset, dispatch and redial. | Yes | Item 4. |
| Item 6 | `contracts` | Named files under `src/contracts/` | low | Reserve one descriptor field and regenerate after its consumers move. | No | Item 5 and the server's removal of the field writer. |

Items run in sequence. The Client and Server builders can build independently after retirement. Their commits land in that order. The builder tasks supply the folder limits under ruling 6. (critic-r1 6)

The plan counts 18 OpenAI launches. The planner, test writers, builders and reviewers are workers of one vendor. The cross-vendor rule is unmet, per the owner's 2026-11-26 decision and ruling 14.

</details>

<details><summary><b>Attack log (gate 7 — M/L only)</b></summary>

| Round | New findings (B/M/m) | Outcome |
|---|---|---|
| 1 | 3 blockers, 5 majors and 5 minors after grouping. | Folded in [the round 1 register](attack/round-1-findings.md). The plan remains at `attack`. |

</details>
