# Post-build review of item 8: stored action dispatch and event validation

Task: `postbuild-go-s5-client-runner-item-8`, nonce `6f8f9a`. Requested reviewer model: `gpt-daybreak-blue-latest`, high effort. This interface did not expose the model to which that alias resolved. Branch `sprint-0`, diff `d3593c95..f63f117f`.

## Verdict

REVISE.

The top finding is that `HarnessDescribed` and `RepositoryMade` bypass the Hello numbering fence, so a higher Welcome can delete a completed action's report before the client saves and sends its done result.

## Findings

### post-item-8 1 — BLOCKER — required description and repository reports bypass the Hello fence and the space retry

Statement: The two reports that item 8 creates itself use a direct store append instead of the fenced, nonblocking runner append.

Tie: H1, H5, plan item 8, and the plan's risky mutation “number during Hello.” The history design permits a higher Welcome to delete the retained suffix and adopt the server's mark (`docs/specs/2026-11-28-server-authority-on-history-design.md:65-70`). The plan requires the fence and the pre-append space subscription (`.plans/plans/go-s5-client-runner/plan.md:316-320`).

Evidence: `runDescription` and `runCreation` call `appendRequired` at `src/client/internal/link/runner_commands.go:266-268` and `src/client/internal/link/runner_commands.go:307-309`. `appendRequired` calls `Store.appendFilteredReport` directly at `src/client/internal/link/runner_commands.go:316-323`. Only `tryAppendEvent` checks `helloHeld` at `src/client/internal/link/runner_commands.go:367-386`. The process holds the fence before sampling Hello at `src/client/internal/link/session.go:199-202`. The frozen numbering test calls only `tryAppendEvent` at `src/client/internal/link/sprint5_numbering_test.go:65-70`; it never completes a description or repository action while Hello is held.

Failure scenario: A description started on the previous stream finishes after the replacement stream sampled Hello at event N. It takes N+1 through `appendRequired`. The server then welcomes the client at a higher authoritative mark, and reconciliation deletes N+1 as an overlapping retained row. The owner later saves DONE at the adopted global mark, although the server never receives `HarnessDescribed`. The same sequence can erase `RepositoryMade` after a verified folder was created. A full outbox also makes `appendRequired` turn either successful operation into FAILED immediately, instead of waiting for the space broadcast outside the owner.

Fix: Route every required action report through one `clientRun` emitter that applies the numbering fence. Subscribe to `spaceAvailable` before each nonblocking attempt, retry after fence release or freed room, and finish the receipt only after the required report has a positive durable number.

### post-item-8 2 — MAJOR — runner admission and execution errors are converted into ordinary failed results

Statement: The dispatch layer swallows every non-cancellation error returned by `Runner.Admit` or an admitted action, even when the error says that required local evidence could not be saved.

Tie: plan item 8's report-before-result rule and checks A6, A10 and A16. The running-agent design says that a report is buffered before the answer of the command that owns it (`docs/specs/2026-11-27-running-an-agent-design.md:547-561`).

Evidence: A synchronous admission error is converted to FAILED at `src/client/internal/link/runner_commands.go:188-191`. `runAdmitted` converts every later error to FAILED and drops the error at `src/client/internal/link/runner_commands.go:235-248`. The completion therefore reaches `finishRunner`, which calls `Store.finish` and may send the result at `src/client/internal/link/runner_commands.go:329-358`. One concrete source is the durable emitter: a non-full append error becomes `errRunnerReport` at `src/client/internal/runner/runner.go:538-555` in commit `f63f117f`.

Failure scenario: The store returns an input/output error while a stop is committing `AgentEnded`, or while a start is committing `AgentStarted`. The Runner returns an error because the required event is not durable. If the store accepts the following receipt transaction, item 8 sends FAILED and keeps the stream alive instead of treating the report failure as a local fault. The result can therefore overtake missing cleanup or start evidence.

Fix: Preserve admission and execution errors in `runnerCompletion.err` and let the owner stop on them. Only explicit, contract-level refusals should return a fixed outcome with a nil error.

### post-item-8 3 — MAJOR — `DescribeHarness` can start after the conservative clock becomes unavailable

Statement: The description worker does not call its `canStart` seam immediately before its first effect, and a failed elapsed-clock read produces the maximum timeout instead of an expiry.

Tie: plan item 8, which requires another conservative-clock check before the first effect and requires the description to be bounded by expiry (`.plans/plans/go-s5-client-runner/plan.md:308`). This is the client component of A18.

Evidence: `serverClock.upperBound` returns the zero time when `elapsed` fails at `src/client/internal/link/commands.go:42-61`. `startRunner` subtracts that zero time from the expiry to make the description budget at `src/client/internal/link/runner_commands.go:197-208`. `runDescription` then calls the describer without first calling `canStart`; it consults `canStart` only after the describer returned an error at `src/client/internal/link/runner_commands.go:251-270`.

Failure scenario: The elapsed clock succeeds at common admission, then its next read fails in the newly scheduled description worker. `expiry.Sub(time.Time{})` saturates to a very long duration, the description process can start, and a successful result becomes DONE even though the client can no longer prove that execution is before expiry.

Fix: Call `canStart` immediately before `describe`. Treat a zero upper bound as expired, and derive the timeout only from a nonzero conservative bound that is still before the command expiry.

### post-item-8 4 — MINOR — one held row writes a warning every heartbeat

Statement: The paused-handoff implementation does not log one fixed warning per pause as the build report says; a permanently held row logs again every ten seconds.

Tie: A15 and plan item 8's fixed screening diagnostic (`.plans/plans/go-s5-client-runner/plan.md:322`). This is a local hardening point; the warning contains no secret.

Evidence: A heartbeat resets `held` to false at `src/client/internal/link/session.go:772-776`. The next failed handoff logs whenever `held` is false at `src/client/internal/link/session.go:839-847`.

Failure scenario: A retained row permanently matches a credential. The stream remains healthy and preserves the row, but it appends one warning to the local log every heartbeat for as long as the process runs.

Fix: Keep retry eligibility separate from a `warningWritten` flag, and reset that flag only after the row advances or the stream ends.

## Judgments on the two stated departures

The differing screening of legacy and Sprint 5 rows is correct. The frozen contract requires an unsafe required legacy row to stop replay and preserve its bytes and number (`src/contracts/proto/lgtm/link/v1/folders.proto:3-8`). The implementation retains that rule in `validateReplayBatch` and `replay.next` (`src/client/internal/link/replay.go:95-115` and `src/client/internal/link/replay.go:134-149`). It pauses a structurally valid Sprint 5 row instead, and adoption can discard that row only when the authoritative mark covers it. This reconciles the old contract with the new plan without inventing an upgrade path.

Keeping the paused stream open and retrying at heartbeats and appends is an acceptable reading of the plan's option to wait on refresh. It preserves the row, its number and ordering, while heartbeats and exact controls continue. A later Welcome can still cover the row after an ordinary reconnect. The mechanism itself is not a finding. Its claim of one warning per pause is false, as finding `post-item-8 4` records.

## Issue 1767

Issue 1767 holds. `startRunner` calls `Runner.Admit` synchronously, then starts each start, prompt, cancellation or stop in its own goroutine at `src/client/internal/link/runner_commands.go:177-196`. The Runner's cancellation and stop admission paths create immediately executable actions rather than joining the per-agent ordered start and prompt path (`src/client/internal/runner/runner.go:173-194` in commit `f63f117f`). The initial-goal exception delays only receipt settlement in `finishRunner` at `src/client/internal/link/runner_commands.go:338-343`; the cancellation has already run. No exact cancellation or exact stop is queued behind earlier ordered work.

## The places no reviewer read before the build

Neither the final plan nor the final finding register marks an item 8 place as `UNREVIEWED FIX`, and neither contains a “Not reviewed before the build” item for this work. There was therefore no special unreviewed scenario to run. The applicable plan scenarios are represented by the frozen item 8 tests and by the independent fence probe below.

## Test adequacy and mutation trial

The concrete wrong implementation accepted by every frozen test is the production implementation in finding `post-item-8 1`: `HarnessDescribed` and `RepositoryMade` can number through `appendRequired` while Hello is held. An independent scratch-only test held the production fence, called `appendRequired` with a valid `HarnessDescribed`, and required the event number to stay unused. It failed with `required action report took event 1 while Hello held; want no number`. The frozen item 8 selector passed immediately before this probe.

I also tried the plan's named mutation that removes the `helloHeld` refusal from `tryAppendEvent`. `TestSprint5HelloNumberingFence/one_past_Hello` failed at `sprint5_numbering_test.go:70` with `a runner candidate was numbered between the Hello sample and reconciliation`. The mutation was restored before the remaining checks.

## What I ran

The three frozen test files matched `.foundry/go-rewrite/frozen-s5-runner-8.sha256` byte for byte.

The plan's item 8 selector ran in one disposable copy with the race detector:

`go test -race -count=1 ./src/client/internal/link/ -run 'TestSprint5(DispatchReceipts|ReportShapes|HelloNumberingFence|SpaceNotification)$' -v`

It printed PASS for all four named tests and every subtest, then `ok` for the Link package in 2.994 seconds. The sandbox maps the owner of its root to an unprivileged identifier, so the disposable copy contained a test-only ownership shim outside the reviewed files. The first unchanged run stopped at the state-folder ownership check; no product assertion ran in that first attempt.

The full client gate ran as:

`go test -race ./src/client/... -count=1 -v`

It exited zero. The output included the four Linux and macOS cross-build cases, the active history tests, all item 8 tests and all Runner tests. The scripted agent was also run explicitly with `go test -race ./src/client/clienttest/testdata/scripted-agent -count=1 -v`; its eight cases passed and the package printed `ok` in 1.589 seconds.

`gofmt -l` on the six changed production files printed nothing. `go vet ./src/client/internal/link/` printed nothing.

I did not run the paired PostgreSQL suite `deploy/test/with-postgres.sh -- go test -race ./src/linktest -count=2 -v`, the whole-tree PostgreSQL gate `deploy/test/with-postgres.sh -- bash scripts/check-go.sh`, or the same full client gate on native macOS. Those commands require the host database or the native host, which this assignment forbids me to start or use outside the sandbox. The orchestrator runs them.

## Grade

4 out of 10.
