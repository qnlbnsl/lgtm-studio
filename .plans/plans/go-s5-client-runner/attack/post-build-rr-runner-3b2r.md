# Short review of the repair of the folder proof (decision 42)

Task identifier: rr-runner-3b2r. Nonce: cf7937. I am a worker of Anthropic (Claude), model claude-sonnet-5-5 at high effort. I did not build this repair and did not write its tests. It was built by a worker of OpenAI (Codex).

## Verdict

SHIP.

The repair closes the finding that decision 42 assigned to it, and its tests fail for the stated reason against the code before the repair. I found no broken outcome, no swallowed error, no race and no new screen text. Three small points remain, all MINOR, and none blocks the merge.

## What I ran

- `bash scripts/go-test-pool.sh -p 4 -race ./src/client/internal/runner/... ./src/client/clienttest/...` on the working tree prints 36 tests, one failed, in 44 seconds. The one failure is `TestGuardStartupLimitSetting/a_short_limit_fails_a_start_that_never_reports` in the untracked file `src/client/internal/runner/limits_test.go`. That file is the red test of another, unfinished item: the working tree adds the field `Options.GuardStartupLimit` as a stub that nothing reads yet (`git diff src/client/internal/runner/runner.go`). It is not part of the repair. Every test that belongs to the repair, and every other test of the two packages, passed.
- In a scratch copy of the commit `92ece1eb` (the tests of the repair on the code before the repair) and a scratch copy of `d19aaa74` (the repair), I ran `TestSprint5FolderProof`, `TestSprint5StartProof` and `TestSprint5CleanSession` under `-race`. I built the fixture with the version control stamp turned off, because the scratch copy has no repository.
- The test of the scripted agent (`src/client/clienttest/testdata/scripted-agent`) passes in the scratch copy of the repair. `gofmt -l src/client` and `go vet` of the runner and clienttest packages print nothing.

## Check 1: does the repair close each finding assigned to it

- Finding 1 of the first review, an error reply or an adapter exit before the report was labelled FOLDER_CHANGED: closed.
  - `src/client/internal/runner/acp_wire.go:406-409` now sends only a result without an error code (`control.reply.code == 0`) to `failTurnProof` with `acpFolderChanged`. An error reply continues at lines 410-433, ends the turn with its own outcome, and names `acpSignedOut` when the outcome is SIGNED_OUT and `acpSetupFailed` otherwise.
  - `src/client/internal/runner/acp.go:585-600` no longer sets `s.turnErr` to folder changed when the output ends. It reports `acpProcessEnded` for `io.EOF` and `acpSetupFailed` for any other read error.
  - The three cases that keep FOLDER_CHANGED are unchanged: a result with no report (`acp_wire.go:408`), an update or tool call before the report (`acp_wire.go:115`, `acp_wire.go:140`), and a report for another session or folder (`acp_wire.go:442`).
  - The consumers agree. `runner.go:622` labels an adapter exit with the reason process ended only when `turnFailure()` is nil, which is now true for this path. `turn.go:201` ends a later turn with the reason other only when `turnFailure()` is not nil, so an exit is no longer forced to that reason there.
  - The server and the client replay filter accept SIGNED_OUT, PROCESS_ENDED and OTHER as start failure reasons (`src/server/internal/link/inbox.go:283-300`, `src/client/internal/link/replay.go:365-390`), so no new screen text and no new link frame is needed.
- Finding 3 (no test for an exit or an error reply before the report): closed by the cases `ending_before_report` in `acp_test.go` (from line 1175) and the eight cases in `runner_test.go` (from line 288), each on a first and a later turn.
- Finding 4 (the wire answer to a permission request before the proof is not pinned): closed in the sense of the decision. `acp_test.go:1118` now requires the reply with the outcome `cancelled`. See the third finding below for how much that pin proves.
- Finding 5 (plugins and skills are compared by name): closed. The comment at `src/client/internal/runner/adapter_pins.go:19-22` records the conditions under which the name-only comparison is sound.
- Finding 2 (the test of issue 1816) is outside this repair. It is closed by `3f87a68c`, and the clienttest package passed in my run.

## Check 2: do the new tests fail for the reason of the finding

In the scratch copy at `92ece1eb`, `TestSprint5FolderProof` and `TestSprint5StartProof` fail in all 16 new cases. Each failure names the finding. Examples:

- `first_turn: a signed-out reply ...`: "the start failed with AGENT_REPORT_REASON_FOLDER_CHANGED, want AGENT_REPORT_REASON_SIGNED_OUT".
- `later_turn: a signed-out reply ...`: "the agent ended with AGENT_REPORT_REASON_OTHER before its later turn ended with TURN_OUTCOME_SIGNED_OUT".
- `ending_before_report/first_turn/adapter_exit`: "the session named AGENT_REPORT_REASON_FOLDER_CHANGED ... want none or AGENT_REPORT_REASON_PROCESS_ENDED".

Against the repair all of them pass. The older cases of the folder proof stay green, so the three reasons that keep FOLDER_CHANGED are still pinned.

I also mutated the repaired code in the scratch copy, one change at a time:

| Mutation of the repair | A test fails? |
| --- | --- |
| Name `acpSetupFailed` instead of `acpSignedOut` for a signed-out reply | Yes: the first-turn signed-out case. |
| Name `acpSetupFailed` instead of `acpProcessEnded` at the end of the output | Yes: the first-turn adapter exit and the closed output. |
| Remove `unproved` from the line `cancelled := !active \|\| unproved \|\| pending.cancelled` at `acp_wire.go:738` | **No test fails.** See finding 3. |

## Check 3: did the repair break or weaken anything near it

- A changed outcome on a later turn is intended. A later turn that gets an error reply before the report now ends with its own outcome, and the agent keeps running. Before the repair the turn closed with no outcome and the agent ended with the reason other. Decision 42 asks for exactly this, and the later-turn tests pin it.
- A swallowed error: none. `pending.output.discard()` replaces `finish` for an unproved turn, so no output of an unproved turn is passed on, and the tests require no thread output and no turn end on a first turn.
- A race: none found. The proof is sent at most once for a pending turn, because `clearPending` in `handleReply` and the `s.pending = nil` in `read()` both run on the reader goroutine, and `runnerTurn.proof` and the `turn` channel are buffered with capacity one. On a first turn nobody reads `pending.turn` after a start failure, and the buffered send cannot block.
- A text on screen that is not in the decision: none. The three reasons are fixed values that the server and the replay filter already accept.

## Findings

### rr-runner-3b2r 1 — MINOR — a result that carries an error severity before the report still takes FOLDER_CHANGED

Statement: Decision 42 keeps an "error reply" and "a turn that ends normally with no report" apart, but the code separates them only by the JSON-RPC error code. A result with `code == 0` whose payload says severity error (including the no-usage-left case) or whose stop reason is `cancelled` or `refusal` is treated as a normal end and shown as a changed folder.

Evidence: `acp_wire.go:406` tests only `control.reply.code == 0`. `acpReply.outcome()` at `acp_wire.go:542-564` maps the same result to FAILED, NO_USAGE_LEFT, CANCELLED or REFUSED when the turn is proved.

Failure scenario: An adapter that has no usage left ends the first prompt with a result of severity error and category limit, and does so before it sends the start report. The owner sees a changed folder instead of the usage limit. I could not tell from the repository whether the adapter sends its report before such a result, so this is a risk and not a proven defect.

Fix: Decide in decision 42 whether a result with severity error, or a stop reason other than `end_turn`, before the report keeps its own outcome. If it does, widen the condition at `acp_wire.go:406` and add a case. If it does not, say so in the decision.

### rr-runner-3b2r 2 — MINOR — the output of the adapter's end is labelled by one read error, not by the cause

Statement: At `acp.go:593-596` only `io.EOF` gives the reason process ended. Any other read error of the reader, for example a read of the pipe that fails because the guard closed it, gives the reason other.

Evidence: `acp.go:581-600`. The tests close the output with a real end of file, so they cover only the `io.EOF` branch.

Failure scenario: The adapter dies in a way that makes the pipe read fail with an error other than end of file. A first turn before its report then shows the reason other instead of process ended. I could not make this happen with the scripted agent, so it is unproved.

Fix: Add a case whose read fails with an error other than end of file, or state in the decision that only an end of file means that the process ended.

### rr-runner-3b2r 3 — MINOR — the new pin of the permission answer passes on both sides of the repair and cannot catch the mutation it names

Statement: The test that requires the answer `cancelled` to a permission request before the proof does not fail when `unproved` is removed from the expression at `acp_wire.go:738`.

Evidence: I instrumented the line in the scratch copy. For a request before the proof, `request.option` is empty, because the proof path does not read the options of the request, so the answer is `cancelled` whether or not `unproved` is in the expression. The tests at `92ece1eb` pass on the code before the repair for the same reason. The commit message of the tests names them "red by intent", and this one is not red. The earlier review listed this exact mutation as surviving, and it still survives.

Failure scenario: A later change makes the proof path read the options and also drops `unproved` from the line. The reply then selects the refusing option before the proof, and the test stays green. Today that cannot happen, so the harm is only that the pin is weaker than it looks.

Fix: Make the scripted request reach the code with an option that the code reads before the proof, or record in the plan that the pin guards the wire answer only while the proof path ignores options.

## Grade

8 out of 10. The finding is closed in code and in tests, the new tests fail for the right reason before the repair and pass after it, and nothing near it broke. The grade is not higher, because the permission pin is not red against the mutation it names, and two edges of the repaired condition are not decided in the plan.

## Cleanup

I removed the scratch folder that I made, by its exact path.
