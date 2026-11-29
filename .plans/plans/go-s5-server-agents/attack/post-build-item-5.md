# Post-build review of item 5 of the plan go-s5-server-agents

- Task identifier `postbuild-go-s5-server-agents-item-5`, nonce `0b403e`.
- Reviewer: claude-sonnet-5-5 at high effort. The reviewer did not build the code and did not write its tests.
- Range read: `00db561f..c6e04e04`, checked out as commit 4f3d8406 in a scratch copy.
- Files read: `settlement.go`, `sweep.go`, `history.go`, `reports.go` and `stop_intents.go` of `src/server/internal/agents`, the three frozen tests of the item, the migration for the deferred rows, and the settlement parts of `src/server/internal/link`.

## Verdict

SHIP, with minors.

The top finding is that no test proves that a start or prompt settled as failed asks for its stop at once, because the direct stop path in `failSettledLead` can be removed and every test still passes.
The code matches the settlement table, the deadline rule and the cutoff order of the plan.
The sweep would still ask for the stop within 30 seconds, so no behaviour is lost, only coverage.

## What was run

All commands ran inside the scratch copy, against real PostgreSQL started by `deploy/test/with-postgres.sh`.

| Command | Result |
|---|---|
| `go test -race -count=1 -timeout 8m -v ./src/server/internal/agents -run '^TestAgent(CommandOutcomeMatrix\|StartDeadline\|StopReplacement\|HistoryCutoff\|WatermarkFanout\|HistoryFanout)$'` | Exit 0, `ok ... 122.507s`, no test skipped. Both fan-out tests pass with Link item 4 present. |
| Twenty-three mutations of the production code, one at a time, each file restored afterwards | Nineteen were rejected by a test. Four survive, and they are findings 1 and 2. One was a build error of my own patch and was redone as M9b, which a test rejects. |

The scratch copy contains no change to the repository, and the repository files were not edited.

### What I could not run

I could not run the paired suite and the real client in this sandbox. The orchestrator should run this on the host:

`deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 10m -v ./src/linktest -run '^TestServerAuthorityOnHistoryCommands$/^(H8|H13)$/^(LostWelcome|WithPendingSetState|WaitingResult|PendingRun)$'`

The builder reported that these four cases stop at `state_open_failed` in a sandbox, because the client rejects the owner of the state folder's ancestors.
The post-build scenarios for A6, A9 and H8 (a stop before the spawn and a reconnect of the same run) and for A12, H5, H7 and H8 (a lost Welcome) need that paired run. They remain unchecked here.
I also did not run the whole-tree gate.

## Mutations that a test rejected

| Mutation | Test that failed |
|---|---|
| Deadline `<` in place of `<=` | `TestAgentStartDeadline/ControlledBoundary` at `sweep_test.go:53` |
| Sweep failing the lead without the hold | `ControlledBoundary` at `sweep_test.go:53` |
| Cancellation notes in swapped order at cutoff | `TestAgentHistoryCutoff/OrderedEffectsAndRestart` at `history_test.go:68` |
| Cutoff effects applied with the cutoff flag false | `CoveredStartAndRepairReasons` at `history_test.go:129` |
| Cutoff Done start not reported as history restored | `CoveredStartAndRepairReasons` at `history_test.go:129` |
| `retireStopCommand` ignoring the command identifier | `TestAgentCommandOutcomeMatrix/Stop/*` at `settlement_test.go:99` |
| Exact-turn guard removed | `CorrelationAndAppliedReports` at `settlement_test.go:164` |
| Note de-duplication removed | `OrderedEffectsAndRestart` at `history_test.go:68` |
| Deferred rows kept after the cutoff | `OrderedEffectsAndRestart` at `history_test.go:62` and `:70` |
| Deferral ignored | `OrderedEffectsAndRestart` at `history_test.go:36` to `:42` |
| Deferred rows ordered by command identifier first | `OrdinaryPromptFailureBeforeCancellation` at `history_test.go:184` |
| Prompt timed out settled as another reason | `Prompt/timed_out` at `settlement_test.go:64` |
| Removed outcome applied to the stop intent | `Stop/removed` at `settlement_test.go:105` |
| Sweep ignoring held presence | `TestAgentStopReplacement/SameRun` at `sweep_test.go:289` to `:306` |
| Admission acted on before the stream is ready | `SameRun` at `sweep_test.go:294` and `:306` |
| Sweep without the scan of intents that have no command | `SameRun` at `sweep_test.go:340` |
| Sweep without the approval check | `WaitingApproval` at `sweep_test.go:206` |

The builder's own seven mutations in `.foundry/go-rewrite/results/s5-agents-5-build.md` overlap these and also failed.

## Findings

### post-item-5 1 — MINOR — the immediate stop after a settlement is not covered by any test

- Statement: `failSettledLead` queues a stop at once when the lead is held, the intent has no command, the machine is approved and its presence is held, and no test fails when that whole step is removed.
- Evidence: `src/server/internal/agents/settlement.go:122` to `:138`. With the condition at line 122 changed to `!held || true`, every selected test passed (`ok ... 4.933s`). With the presence check at line 135 removed, every selected test passed as well (`ok ... 45.317s`).
- Failure scenario: a later edit breaks the direct path, for example by queueing a stop for an unapproved or absent machine. The sweep and the admission hook hide the break, so the first stop leaves late, up to one sweep interval of 30 seconds, or it is queued while no stream holds the machine.
- Tie: check A7 and the row "starting, command settled with another outcome than done" of `docs/specs/2026-11-27-running-an-agent-design.md`.
- Fix: add a case to `TestAgentCommandOutcomeMatrix` that settles a held start as expired on an approved and connected machine and requires one outstanding stop command for the exact intent in the same write. Add the same case with the machine absent and with the machine not approved, and require no command.

### post-item-5 2 — MINOR — the turn written on the prompt-failure note is not told apart from turn 1

- Statement: the note "message not delivered" takes its turn from the settled command, and no test fails when that turn is replaced by the constant 1.
- Evidence: `src/server/internal/agents/settlement.go:85` to `:86`. With `target.turn` replaced by `1` there, `TestAgentCommandOutcomeMatrix` and `TestAgentHistoryCutoff` passed. The only checks of this note are `settlement_test.go:21` and `history_test.go:185`, and both use a lead whose active turn is 1.
- Failure scenario: a message in the second turn fails to reach the client, and the note is saved under turn 1, so the thread shows it beside the wrong answer. The tests accept this.
- Tie: the row "working, Prompt settled as failed, expired or unsupported" of the states table, and check A3.
- Fix: give the fixture of the prompt cases a lead whose active turn is above 1, and require the exact turn on the note.

### post-item-5 3 — MINOR — the request time of a stop intent comes from the server process, while the deadline comes from the database

- Statement: `failHeldLead` writes the intent with `time.Now()`, whereas the sweep reads `clock_timestamp()` from PostgreSQL after taking the lock.
- Evidence: `src/server/internal/agents/settlement.go:146` and `src/server/internal/agents/sweep.go` (the read of `clock_timestamp()` in `sweepMachine`).
- Failure scenario: the process and the database run on different hosts whose clocks differ. The `requested_at` of an intent then lies before or after the creation time of the agent that it concerns, and anything that later orders by that column reads a wrong order. Nothing reads it for a decision today, so no behaviour breaks.
- Tie: `plan`, item 5 text on the production clock.
- Fix: write `requested_at` from `transaction_timestamp()` or pass the same clock reading that the sweep took, and say in one sentence in the code which clock owns the column.

### post-item-5 4 — MINOR — the paired cases of the item were not run by this review

- Statement: the paired H8 and H13 cases and the real-client scenarios for A6, A9, A12 and H8 were not run, so the lost-Welcome and the stop-before-spawn behaviours are unconfirmed outside the isolated Agents tests.
- Evidence: the builder reported `state_open_failed` for these cases in its sandbox (`.foundry/go-rewrite/results/s5-agents-5-build.md`, section "Joined verification"), and this review could not run them either.
- Failure scenario: the Agents tests pass, but a real stream with a pending `SetState` leaves a stop unqueued after reconnect, and nothing here would show it.
- Tie: seam 9 and decision 36 of `.plans/plans/go-s5-server-agents/decisions.md`.
- Fix: the orchestrator runs the command given under "What I could not run" on the host and records its output with the item.

## Items checked and found correct

- The settlement table of the plan (lines 229 to 236) matches `settlement.go` for every outcome of Start, Prompt, Cancel and Stop, including that a removed machine does nothing and that a non-deferred history restored is a no-op.
- The deferred effects are saved with the exact target and original outcome, applied in the order start, prompt, cancel, and consumed in the same write.
- The eight-minute rule uses `created_at <= now - 8 minutes` and is independent of the command expiry of 5 minutes.
- The stop pointer is cleared only by its own command, the intent stays until cleanup, and the owner attribution is kept by the first owner request.
- No secret reaches a log or an error. `errAgentSweep` is a fixed diagnostic, and the stop error text is fixed.
- No file or folder is created by this code.

## Grade

7 out of 10.

The code is correct on every path that the tests reach, and the tests catch nineteen of the twenty-three mutations I tried. The four survivors are one cluster of untested direct-stop behaviour and one fixture that cannot tell a turn from the constant 1.
