# REVISE

The replacement test can stop at an intermittent transport reset before it checks that a displaced stream cannot apply a report.

## Findings

### post-item-3 1 · MAJOR · plan

The frozen replacement test couples the required machine-lock proof to a terminal status that races with the incumbent's acknowledgement write. Confirmed live on the unchanged commit, 13 of 24 repetitions ended with `internal` where the fixture expected `aborted`. A second run with Hypertext Transfer Protocol version 2 (HTTP/2) tracing failed 8 of 12 times and showed the server send an `INTERNAL_ERROR` stream reset on the failing path. The replacing stream had already returned mark 1 and the test had observed exactly one saved callback effect before it failed. The fatal status assertion prevents the test from reaching its direct stale-event check at line 819. [Item 3 race requirement](../plan.md#L157) [Replacement test and stale-event check](../../../../src/server/internal/link/sprint_five_reports_test.go#L803)

By reading, admission cancels the incumbent as superseded. If that cancellation lands during the acknowledgement send, the transport sets an immediate write deadline, which can reset the HTTP/2 stream before Link returns its mapped terminal status. Keep the report hold and the replacement's database lock witness. Use the existing before-acknowledgement barrier to hold the incumbent before its send and release it after the successor is current. Assert the stale event has no effect and the successor can apply the same number. Exercise the promised `aborted` status with a controlled write schedule and record this observed reset ordering against existing issue 1667. [Incumbent cancellation](../../../../src/server/internal/link/hub.go#L135) [Acknowledgement send](../../../../src/server/internal/link/stream.go#L154) [Cancellation deadline](../../../../src/server/internal/transport/deadline.go#L53) [Issue 1667](../../../../docs/issues.md#L7843)

### post-item-3 2 · MINOR · A13, A17 and A18

The shape test recognizes tool updates, permission notes, harness description failures and explicit repository refusals. The route test sends the text or success form of each corresponding report. Confirmed live, both frozen tests passed with an overlay that acknowledged all four valid forms without calling their owner. That implementation would lose a permission note, leave a superseded harness choice visible, or turn a fixed repository refusal into an operation with missing evidence. Add an approved-stream case for each form and assert the exact payload and owner effect as well as the acknowledgement. For harness and repository refusals, assert the visible refusal through the composed owner when that fixture is available. [Approved report cases](../../../../src/server/internal/link/sprint_five_reports_test.go#L43) [Tool and note shape cases](../../../../src/server/internal/link/sprint_five_reports_test.go#L263) [Harness failure shape case](../../../../src/server/internal/link/sprint_five_reports_test.go#L367) [Repository refusal shape case](../../../../src/server/internal/link/sprint_five_reports_test.go#L406) [Sprint 5 checks](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L778)

### post-item-3 3 · MINOR · plan

The inventory callback has a separate error path and its fixture only gives it a successful outcome. Confirmed live, both frozen tests passed with an overlay that discarded only the inventory callback error. If the callback returned a domain error after writing a marker, that implementation could acknowledge the event and save the new inventory without completing its owner's work. Make the inventory callback write a marker and reject its first attempt. Verify that inventory, presence, marker, queue, feed and mark roll back and that no acknowledgement arrives. Replay the same number with the callback succeeding and verify that the inventory and one description command commit together. [Inventory callback error path](../../../../src/server/internal/link/inbox.go#L124) [Successful inventory fixture](../../../../src/server/internal/link/sprint_five_reports_test.go#L981) [November 28, 2026 decision 10](../decisions.md#L14)

**Grade 7 out of 10.**

## Plan and post-build checks

By reading, the plan and round 1 register contain no `UNREVIEWED FIX` for item 3. The scoped diff routes the seven validated reports on the authenticated machine's locked write. It calls the optional inventory owner after Machines saves the inventory. The same write advances the mark and settles covered results, and the duplicate path returns the committed mark before calling an owner. The builder's handoff explains that its two-file scope puts the validation helpers in `inbox.go`. It also identifies the composed checks that still require the production owners. [Register](round-1-findings.md#L63) [Done when](../plan.md#L78) [Applying write](../../../../src/server/internal/link/inbox.go#L35) [Ordinary report dispatch](../../../../src/server/internal/link/inbox.go#L109) [Builder handoff](../../../../.foundry/go-rewrite/results/s5-link-3-build.md#L14)

Confirmed live, the scoped restart test lost the acknowledgement of a byte-zero piece, reopened the same database, replayed the piece and observed one exact stored fixture report at the original feed position. The same-stream replay controls kept a single fixture effect for branch, output, release and repository reports. The rollback case withheld acknowledgement until the successful replay committed its report, settlement, mark and feed together. Submitting the planted text in that case produced no matching Link diagnostic. [Lost acknowledgement](../../../../src/server/internal/link/sprint_five_reports_test.go#L567) [Duplicate controls](../../../../src/server/internal/link/sprint_five_reports_test.go#L547) [Rollback and settlement](../../../../src/server/internal/link/sprint_five_reports_test.go#L903)

The post-build replay scenario still needs the same live scripted client and production owners to verify the stored text and watch revision across restart, the actual branch, release and creation effects, and terminal finality. The Link fixture uses database-backed owner doubles, including for the offset checks and each contradictory creation fact. The composed check still needs to observe the production Agents mismatch note and the Projects `failed_precondition` reply with “The folder path cannot be used.” The assembled owner effects, real watch, received-byte limits, inventory and creation race, and joined planted-value check need the joint candidate in seam 11. [Owner doubles and integrated checks](../../../../.foundry/go-rewrite/results/s5-link-3-tests.md#L37) [Post-build scenarios](../plan.md#L394) [Seam 11 gate](../../../epics/go-rewrite/sprint-5-seams.md#L173)

## Commands and observed output

Confirmed live on an archive of `d3b97b4ae131f4a5f8726e47682e80dbbc1a2400` using Go 1.26.0 and disposable PostgreSQL 17.12. The frozen test digest matched. The scoped diff and formatting checks printed no diagnostics.

| Command | Observed output |
|---|---|
| `go test ./src/server/internal/link/... ./src/server/servertest -run '^$'` | Exit 0. Link and the server fixture printed `ok` and `[no tests to run]`. |
| `go test ./src/server/internal/link -count=1 -run '^TestSprintFiveLink.*Shape$'` | Exit 0. Link printed `ok` in 0.056 seconds. |
| `go test ./src/server/internal/link ./src/server/servertest -count=1 -v -run TestSprintFive` | Exit 0. Link printed `PASS`, including both item 3 tests and all eight route cases. The server fixture printed `[no tests to run]`. |
| The same two-package command with `-run TestServerLinkRevisionThree` and with `-run TestRevisionThreeProofAndRunAdmission`. | Both exited 0 and both packages printed `[no tests to run]`. |
| The same two-package command with `-run TestResetWaitsForFirstClientFrame`. | Exit 0. The revision 2 reset control printed `PASS`. The server fixture printed `[no tests to run]`. |
| `go test -race -count=2 -v ./src/server/internal/link/... ./src/server/servertest` | Exit 1. Both passes printed `PASS` for the shape test and failed the replacement subtest at line 815 with `internal`. Link printed `FAIL` after 282.812 seconds. The server fixture printed `ok` after 131.563 seconds. |
| `go test -race -count=2 -v ./src/linktest` | Exit 1. The package printed `FAIL` after 405.036 seconds. The real-client cases repeatedly printed `state_open_failed` before enrollment. |
| `go test -count=1 -v ./src/client/internal/state -run '^TestOpenCreatesPrivateFolders$'` | Exit 1. The client rejected the sandbox root as an unsafe state-directory ancestor. |

The orchestrator's paired gate still needs a host run. The whole-tree gate and the private stack gate require the exact joint candidate. [Client state ownership check](../../../../src/client/internal/state/folder.go#L154) [Plan commands](../plan.md#L57)

```sh
deploy/test/with-postgres.sh -- go test -race -count=2 -v ./src/linktest
deploy/test/with-postgres.sh -- bash scripts/check-go.sh
deploy/test/checks-s5.sh --cutover <candidate-commit>
```

## Independent scratch mutations

Each mutation overlaid only the scratch inbox and used the race detector with PostgreSQL. The first four are the independent faults required by item 3. [Mutation requirements](../plan.md#L159)

| Change | Observed output |
|---|---|
| Dispatch each valid ordinary report twice. | Exit 1. The offset test printed “The report callback committed 2 effects for the event. Want exactly one.” at line 641. |
| Settle a covered result before applying its report. | Exit 1. The rollback and settlement test printed “The covered settlement ran before the report callback could finish.” at line 913. |
| Drop an ordinary owner callback error. | Exit 1. The same test printed “The service acknowledged a report whose owner refused the applying write.” at line 910. |
| Substitute the waiting fixture's machine for the authenticated machine. | Exit 1. The approved route cases printed “The report callback received the wrong authenticated machine or owner route.” at line 544. |
| Consume valid tool, note, harness failure and repository refusal reports before dispatch. | Exit 0. Both frozen tests printed `PASS`. |
| Discard the `HarnessesFound` owner's error. | The first full item run hit the unrelated replacement reset. A repeat exited 0 with both frozen tests passing. |
