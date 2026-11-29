# Post-build review of item 6, queue and handoff fences

Task `postbuild-go-s5-server-link-item-6`, nonce 7dea3a. Reviewer: claude-sonnet-5-5, high. Commit `e54e820c` on `sprint-0`, read as the diff `1eb124e2..e54e820c`.

## Verdict

**SHIP.** The code does what item 6 says, and I found no defect in it that blocks the next item.

The top finding is `post-item-6 1`: no frozen test repeats the lost-Welcome and handoff cases with a row that already carries a handoff marker, although the plan demands it, so a regression to the old single-write send of a marked row would pass every test.

## What I could and could not run

I ran `go build ./...`, `go vet ./internal/link ./internal/app` and `gofmt -l internal/link`. All three are clean.

I could not run any test that needs PostgreSQL. `go test ./internal/link -run TestSprintFive -v` prints 58 skips, because `LGTM_TEST_POSTGRES` is not set and `deploy/test/with-postgres.sh` starts a Docker container, which is outside my sandbox.

The orchestrator runs these on the host, with the race detector:

- `TestSprintFiveQueuedStartOrder`, `TestSprintFiveInventoryWhilePermitsBusy` and `TestSprintFiveFirstFrameAfterLostWelcome` in `src/server/internal/link`.
- The older controls `TestResetWaitsForFirstClientFrame` and `TestCommandHandoffSurvivesReassignment`.
- `TestServerStopsWithCommandFlushAndSweepHeld` in `src/server/internal/app`, to confirm the question about the builder's change below.

I did not run any mutation in a scratch copy for the same reason. I judged each mutation of the plan by reading the assertions, and the result is under check 3 below. I made no scratch folder, so there is nothing to remove.

## Check 1: the places no reviewer read before the build

The plan has one `UNREVIEWED` mark, "Publication bound in a machine write" (`plan.md:358`). It belongs to item 4, not to item 6, and the register `round-1-findings.md` has no section named "Not reviewed before the build" that lists a place of item 6. Item 6 has no place of its own that needs a scenario.

The "Post-build checks" scenario about a lost stage-only reset Welcome followed by a restart on the same database is the one that touches item 6. The frozen test `testFirstFrameIgnoredFrames` runs it in process, with `restartDeliveryServer` on the same database. It asserts the original outcome and time, no ordinary delivery before a qualifying frame, and no start before its inventory. I could not run it. By reading, the durable bit in `link_machines` survives the restart and `claimNext` reads it, so the scenario should hold.

## Check 2: the code against the plan

Each point of the plan text is present, and the checks match the order in `plan.md:285`.

- **Setting and inheriting the bit.** `presence.go:122` sets `history_first_frame_pending = history_first_frame_pending OR reset` in the admission write and returns the stored value into `Stream.firstFramePending`. `handshake.go:248` carries it on the handle apart from the new `reset`, so the diagnostics still report only a reset that occurred.
- **Clearing the bit.** `stream.go:99` clears it only after `dispatchClassified` returns without error and the frame qualifies. The clear is a machine-locked write fenced to the current stream (`presence.go:153`). The writer turn follows the clear in the same loop, so ordinary claims resume only after it commits.
- **Classification.** A heartbeat qualifies after its acknowledgement. An event qualifies after its acknowledgement when `permittedReportKind` accepts its shape under the current approval. That check also runs for a replay duplicate (`inbox.go:73` precedes the `number <= mark` return). A result qualifies only if the machine is approved, the identifier is canonical, the attempt is positive, the watermark is at most 2^63-1 and the outcome is 1 to 5. An empty or unknown arm, an invalid shape, a waiting machine's result and a failed dispatch return false. `freshInventory` (`agent_readiness.go:68`) and the `AgentStarts` arm of `permittedReportKind` use the same validity, size and approval rules, so a fresh inventory always qualifies.
- **Cursor and order.** When the first blocked ordinary row is a start without inventory, `claimNext` restores `lastSeq` to the row before it and runs `claimStanding` on a separate `lastStandingSeq` (`outbox_claim.go:103`). Nothing at or after the start is claimed. The standing pass returns no command and `more=false` when nothing is due, so the writer releases the permit and waits for a frame or a wake. Skips for terminal, staged and expired rows, and the scan and folder deferral, stay as before. On an approval change the ordinary cursor resets and `lastStandingSeq` is kept.
- **Send fences.** `sendClaimed` reads the gates under the machine lock in both writes. The first write marks the handoff only if the machine is approved, the first-frame wait is clear, and a start has its inventory. The second write repeats the stream, run, approval, first-frame and start checks before transport. The marker is sticky, `assignCommand` never touches it, and both writes share the two-second budget.
- **Compare the diff with the settlement path.** `settleCoveredResults`, `promoteRun` and `applyInventory` are unchanged context lines in `inbox.go`.

I found no difference between the plan and the code that I would call a finding. The builder's result file does not exist at `.foundry/go-rewrite/results/`, so I judged the changes on the diff alone.

## The changed first handoff write, judged on its own

The old first write ran `UPDATE ... AND NOT handoff_started`. A row that already carried the marker updated nothing and went straight into the one write that sends. The new first write drops `NOT handoff_started`, so every non-SetState attempt now marks again, takes the pause point after the commit, and sends in a second write.

The change is correct and plan-conformant. The plan says to "repeat the checks before transport" and to "keep the same two-second budget for both writes", and the marker update is idempotent. Two things speak against it.

- Every retry of an already marked attempt now rewrites the row (a new tuple and WAL) and takes two transactions inside the shared two-second budget. See `post-item-6 3`.
- I could not find why the application test needs it. `review_commands_test.go:128` matches the query text `SELECT action, expires_at, clock_timestamp()`, which a fresh command reaches only in the second write in both the old and the new code. The retry phase of that test checks the stored attempt, not the query. I could not run it, so the host run is what settles this.

## Issue 1776

Item 6 changed neither path.

1. The covered settlement that errors after both hooks still returns its error unchanged from `settleCoveredResults`, so the rollback still holds. No test of item 6 or of item 5 forces that error after both hooks.
2. The inventory with ascending start identifiers and descending agent identifiers is still accepted. `validAgentStarts` demands ascending start identifiers and unique agent identifiers, and nothing in the diff changes it. No test uses two differing orders.

`sprint_five_inventory_test.go` and `agent_readiness.go` are not in the diff, and `sprint_five_delivery_test.go` does not carry either case. Issue 1776 stays open. See `post-item-6 5`.

## Check 3: the tests against the mutations of the plan

I judged each mutation of the plan by the assertions. None was run.

| Mutation of the plan | First assertion that should fail |
|---|---|
| Skip the blocked head | `testQueuedStartOrder` at the start-before-prompt reads; `testInventoryDirectBlockedClaim` at the kept cursor |
| Enter the writer before the retained replay | `testInventoryPermitsSaturated`, the permit and waiting check after the event 2 acknowledgement |
| Remove the pre-transport current-stream check | `testQueuedHandoffBarrier`, `ErrNotCurrent` and zero transport writes |
| Clear the sticky marker on reassignment | `testQueuedHandoffBarrier`, `requireHandoff` after the successor's claim |
| Clear the history wait at admission | `testFirstFrameIgnoredFrames`, `requireFirstFramePending(true)` after admission |
| Clear it on a nil dispatch error | `testFirstFrameIgnoredFrames`, the empty request leaves the bit set |

These six are independent as the plan demands. The next section names implementations that every test accepts.

## Findings

### post-item-6 1. MINOR. The prior-handoff repeat the plan demands is missing

**Statement.** The plan says that for the claim and send fault the first-frame test is repeated with a prior handoff, so that reassigning cannot erase it and a later reset settles the identifier once. `testFirstFrameDirectEntryPoints` (`sprint_five_delivery_test.go:825`) marks no row first, and the handoff barrier tests never send a marked row.

**Evidence.** The send of an attempt with `handoff_started` already true is reached by no frozen test. The first write's update gate is `!handoffCommitted && approved && !firstFramePending` (`outbox_send.go:158`), and the second write's `firstFramePending ||` and `action == start && !inventoryReceived` clauses (`outbox_send.go:191`) are reached by no case.

**Failure scenario.** A later edit restores the old single-write send for a marked row, which is `SELECT ... AND (action = 'set_state' OR handoff_started)` with the two clauses dropped. A marked ordinary row then goes out during a stored first-frame wait, and a marked start goes out before its fresh inventory. Every frozen test passes, because each of them sends only a row that is not yet marked.

**Fix.** Add a case that marks the ordinary row and the start (`handoff_started = true`, attempt 1 on an earlier stream), admits a stream under a stored wait, and requires no claim and no transport write from both `claimAt` and `sendClaimed`. Repeat for the start before its inventory.

### post-item-6 2. MINOR. The conditions of a qualifying result are untested

**Statement.** `checkFrame` (`stream.go:196`) requires an approved machine, a watermark in range and an outcome of 1 to 5. The only result test sends an approved machine's `DONE` with watermark 0 and an unknown identifier (`IgnoredEligibleResult`).

**Evidence.** No frozen test sends a result from a waiting machine that holds the bit, a result with outcome 0 or above 5, or a result with a watermark above 2^63-1.

**Failure scenario.** A wrong implementation that returns true for every result after `AcceptResult` returns nil, or that returns true before the approval check, passes every test. A waiting machine's ignored result then clears the wait that the plan says it must keep.

**Fix.** Add three negative cases next to the positive controls of `TestSprintFiveFirstFrameAfterLostWelcome`. They are a waiting machine's result, an out-of-range outcome and a watermark above the bound. Each must keep the bit set.

### post-item-6 3. MINOR. A marked attempt takes two transactions and rewrites its row on every retry

**Statement.** The first write marks again even when the marker is stored (`outbox_send.go:160`), so each retry rewrites the row and spends two of the two-second budget's transactions.

**Evidence.** The update has no `NOT handoff_started` any more. `tag.RowsAffected() != 0` is then true for every row that passes the gates.

**Failure scenario.** Under a backlog of retried commands after a reconnect, every send writes a dead tuple and one extra round trip while it holds the machine lock. The effect is small, and the two-second budget bounds it.

**Fix.** Keep the two writes, since the plan wants the pause point, but read `handoff_started` in the first write's gate query and set `needsTransport` without an update when it is already true. If the host run shows that `review_commands_test.go:128` does not need the unconditional update, record the reason in the decisions file.

### post-item-6 4. MINOR. A live seam sits in a file named as a stub

**Statement.** `sprint_five_delivery_stub.go` is a non-test file that declares `afterCommandHandoffKey`, which `outbox_send.go:209` reads on every send. Its name says that it is scaffolding for a test writer.

**Evidence.** `afterCommandClaimKey` is declared beside its use at `outbox_send.go:23`.

**Failure scenario.** A later cleanup of "stub files" deletes the key and breaks `testQueuedHandoffBarrier` at compile time, or a reader takes the production read as dead code.

**Fix.** Move the key next to `afterCommandClaimKey` and delete the stub file.

### post-item-6 5. MINOR. Issue 1776 is not carried

**Statement.** Issue 1776 says that item 6 may carry both untested paths of item 5 because it changes the same files. It did not (see above).

**Evidence.** `sprint_five_inventory_test.go` is not in the diff, and `sprint_five_delivery_test.go` has no such case.

**Failure scenario.** The two mutations of issue 1776 still pass every test: ignoring a covered settlement error after both hooks for a fresh inventory, and demanding ascending agent identifiers.

**Fix.** Leave the issue open and name the later item that will carry both cases, or add them to `sprint_five_inventory_test.go` with the next fix of these files.

## Check 4: defects of the code itself

I found no race, leak, swallowed error, secret in a log or error text, or open file.

- Each new write is a single store transaction, and the store does not retry a callback, so `needsTransport` cannot survive a rolled-back attempt (`store/pool.go:301`).
- The clear of the wait is a separate write after the acknowledgement, so a crash between them leaves the bit set, which is the safe direction.
- `readCommandGates` runs after `lockCommandStream`, so the connection row exists for the machine.
- The new logs carry only the machine identifier, marks and numbers that the old logs carried.
- The `h.handle.reset` edit in `handshake.go:251` is a no-op rewrite of the same value.

The second write's `firstFramePending` and start-inventory clauses are not reachable by any state change that keeps the stream current, because the bit and the inventory flag change only in `BecomeCurrent`, which replaces the stream and fails the stream lock first. They are defense in depth that the plan asks for. A mutation that removes them is an equivalent mutant of the current code, which is why `post-item-6 1` is about the regression path, not about this code.

## Check 5: the design

- **A7 to A12 and A16.** Item 6 supplies only the Link part: the order of a held start and its fences. The stop, restart, killed-client and buffer behavior belongs to Runner and Stack.
- **H6.** A mark older than the server's within what the client retains is replayed, and the writer still waits for `replayComplete` (`stream.go:61`).
- **H8.** The wait is durable and inherited, so a client that lost the Welcome receives only SetState before its first qualifying frame (`history` design, line 84). The qualifying set is the narrower rule of the plan, which the plan's own text and the finding record (`critic-r1 3`) set. The design says "one frame", so I read the narrowing as a ruling, not a deviation.
- **H13.** Admission is unchanged by item 6. The bit is set only for a reset or inherited.

Nothing in the diff asks for compatibility with an earlier state.

## Grade

8 out of 10. The code matches the plan, the six mutations of the plan are each caught by a distinct assertion, and the changed handoff write is sound. Two plan-demanded test cases are missing, and the host must run the DB-backed suites that I could not.
