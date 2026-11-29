# Post-build review of item 7: the runner, its turn and its release

Task: postbuild-go-s5-client-runner-item-7, nonce 95bc28. Reviewer model: claude-sonnet-5-5, high effort. Branch `sprint-0`, diff `16707d06..342b1c58`.

## Verdict

REVISE.

The top finding is that two of the mutations which the plan names for item 7, a terminal report published without waiting for the start number and a prompt written after its cancellation withheld it, are accepted by every test, so the plan's rule "independently require the matching case to fail" is not yet met.

The production code itself matches the plan's item 7 text, and I found no race, leak, swallowed error, secret in an error text or folder left open.

Grade: 7 out of 10.

## What I ran

1. The plan's selector for these four tests, with the race detector, on the host:
   `go test -race ./src/client/internal/runner -run '^TestSprint5(FastStart|TurnCancellation|StopBeforeSpawn|UnbornRelease)$' -count=1 -v`.
   It printed `PASS` for `TestSprint5FastStart` (1.78 s), `TestSprint5StopBeforeSpawn` (2.08 s), `TestSprint5UnbornRelease` (2.71 s) and `TestSprint5TurnCancellation` (4.21 s), then `ok` for the package in 11.8 s.
2. `go vet ./src/client/internal/runner` printed nothing.
3. The scripted-agent package prints "no tests to run" for the plan's second selector, which is expected, because its own tests belong to item 3.
4. I could not run the paired suite, the native macOS half, or the whole-tree gate. The orchestrator runs those on the host.

## Check 1: the places no reviewer read before the build

Neither the plan nor any register in `attack/` marks a place of item 7 as `UNREVIEWED FIX`, so there is no scenario for me to run.
The plan's post-build scenarios that belong to item 7 are covered by the frozen tests: the stop before spawn with a substituted checkout, the interrupted initial goal, and the cancellation with the reader parked.
All of them passed in the run above.

## Mutation trials

I copied the client tree and the contract to a scratch folder from `mktemp -d`, changed one place at a time, ran the four tests, and restored the file.
The scratch copy builds only with `GOFLAGS=-buildvcs=false`, because it is not a Git checkout.

| Mutation | Result |
|---|---|
| Output events are not gated on the start number (`turn.go`, `TryEmit`) | Caught by `FastStart/immediate output and natural exit wait for start numbering`. |
| The terminal report is not gated on the start number (`turn.go`, `watchTurnLocked`) | **Accepted by every test.** See finding 1. |
| The start result waits for the end of the first turn (`runner.go`, `runStart`) | Caught by `FastStart` and three `TurnCancellation` subtests. |
| A withheld prompt is written (`turn.go`, `beforeWrite` without the `withheld` test) | **Accepted by every test.** See finding 2. |
| A stale cancellation reaches the live lead (the early return for an older turn is removed) | Caught by `TurnCancellation/written cancellation replays terminal evidence and leaves a successor untouched`. |
| The cancel-frame matcher or the expiry timers ignore the turn number (`l.turn == t` removed) | Accepted, but I judge these equivalent: a successor turn is admitted only after the earlier turn's reply was observed, and every one of those places also tests `turnObserved(t)`. No finding. |
| Release published without the `GroupGone` proof (only the first proof removed) | Accepted, because `recoverGuard` proves the same thing a second time. Removing both proofs is caught by seven subtests of three tests, so the property is guarded. No finding. |
| First commit omitted from the release | Caught by `UnbornRelease` and `StopBeforeSpawn`. |
| `StartAgent` returns done for a withheld initial goal | Caught by both `interrupt initial goal` subtests. |
| The post-delivery cancellation timer never fires while the reader is parked | Caught by `TurnCancellation/delivered cancellation expires while the reader is parked`. |

## Findings

### post-item-7 1 — MAJOR — a terminal report may overtake `AgentStarted` and no test sees it

Statement: the second gate that keeps the first turn's `TurnEnded` behind the numbered `AgentStarted` is untested.

Tie: check A, report-before-result ordering of sprint 5, and the plan's risky-mutation list "mutate start/output order".

Evidence: `turn.go:186-195`, the `select` on `l.startNumber` and `l.startAbort` in `watchTurnLocked`, can be deleted and all four tests still pass. The only test of the order, `runner_test.go:34-37`, scripts the first turn as one text frame followed by the reply. The reply is produced only after that frame was emitted, and the frame's emit is already gated by `TryEmit` at `turn.go:128-135`, so the terminal gate is never the one that holds.

Failure scenario: a first turn that ends at once with no output frame, for example a refused or empty answer with `end_turn`. With the gate removed, `publishTerminal` numbers `TurnEnded` before the buffered `AgentStarted`, and the server sees a terminal report for a start it has not applied.

Fix: add a `FastStart` subtest whose scripted first turn replies at once with no output frame, hold the `before-agent-started-buffered` gate, and require that the first numbered report is `AgentStarted`.

### post-item-7 2 — MAJOR — the guard against writing a withheld prompt is untested

Statement: no test fails when the `withheld` flag is ignored by the prompt writer.

Tie: check A on exact-turn cancellation, and the plan's risky-mutation list "write a withheld prompt".

Evidence: `turn.go:155` tests `t.withheld`, and removing that term changes no result. The test `turn_test.go:28-52` opens the `before-prompt-write` gate only after the cancel returned done, which is after `publishTerminal` finished the turn, so `t.finished` at the same line refuses the write by itself. The flag matters only in the window where the cancelled terminal report is still waiting for numbering and the prompt has already passed `<-t.previous` at `turn.go:81`.

Failure scenario: turn 2 is admitted while the terminal report of turn 1 is still unnumbered. `CancelTurn` for turn 2 sets `withheld`, then turn 1 is numbered. The prompt reaches `beforeWrite` before turn 2's cancelled terminal report is numbered, and with the flag ignored it writes bytes that the server has been told were cancelled.

Fix: add a subtest that blocks numbering of turn 1's terminal report with the report double's block, admits the prompt, sends the cancel, releases turn 1's numbering, and requires zero prompt bytes written and the cancelled terminal report for turn 2.

### post-item-7 3 — MINOR — the cancellation clock starts at execution, not at admission

Statement: the ten-second bound for writer acquisition and delivery is measured from the start of `deliverCancel`, not from `Admit`.

Tie: plan item 7 row "Cancel during a written turn", seam 12.

Evidence: `turn.go:365` creates the first timer inside `deliverCancel`, which runs after `action` took the lifecycle lock and after `cancelTurn` walked its branches. `Admit` at `runner.go:173` creates no timer.

Failure scenario: if item 8 queues a cancel behind earlier ordered work, the bound the plan states ("ten seconds from admission") is longer than ten seconds in wall-clock time.

Fix: what must hold is that the delivery clock is armed when the cancel is admitted, or that item 8 dispatches exact cancellation without queueing; state which one in item 8's test and keep the other as the fallback.

### post-item-7 4 — MINOR — file work under the lifecycle lock

Statement: the lifecycle mutex is held across journal reads and writes that can block on a slow disk.

Tie: check A on stop and cancellation that signal "without waiting", and the comment on `Runner.mu` that numbering callbacks take it.

Evidence: `admitStart` calls `readGuardJournal` under `r.mu` (`runner.go:257-258`), `prepareStart` calls `saveJournal` under it (`runner.go:411`), and the stop-before-spawn path of `stopAgent` saves the refusal under it (`turn.go:493-497`). `CommitRelease` and `WithInventory`, which item 9 calls inside the numbering gate, take the same lock.

Failure scenario: a stalled disk during one start's journal write blocks every admission, every exact stop, and the numbering of every release.

Fix: security-free hardening only: what must hold is that no journal I/O runs while a numbering callback can be waiting for the same lock; keep the I/O outside the lock where the state it protects allows, or document the bound.

## Other checks

- Check 4 (defects): errors are fixed texts (`errRunner*`, `errGuard*`); the only formatting call is the journal file name from a SHA-256 of the start identifier (`runner.go:161`). The runner folder is created at mode 0700 and checked for owner and mode (`runner.go:147-154`). Checkout folders are closed on every refusal path, in `CommitRelease`, and in `Shutdown` after the workers join. I found no use of a wait group that adds while a wait is in progress: every `turnReports` and `promptWrites` addition happens under the lock before the release sealing can start, and `promptWrites.Done` follows `watchTurnLocked` in the same locked region.
- Check 5 (design): the order of start receipt, first-turn output and terminal report; the exact-start refusal before spawn and `stop-latched` checkpoint; the interrupted initial goal returning `INTERRUPTED` for the start and `DONE` for the cancel with the hold kept; the matching cleanup waiting for a fresh stop; the sealed first commit; the numbered release retiring the claim in the same boundary; and recovery proving group absence before dial all agree with plan item 7 and with seams 4, 6 and 12. The history-authority rules (H1 to H13) bear on items 8 and 9, not on this item.
- Nothing here asks for compatibility with an earlier state.
