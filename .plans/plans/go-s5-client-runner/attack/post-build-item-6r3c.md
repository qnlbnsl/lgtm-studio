# Review of the second repair of item 6, `go-s5-client-runner`

Task identifier: postbuild-go-s5-client-runner-item-6r3c. Nonce: fa6708. Role: reviewer of built code. Reviewed range: `951383645a..72566bc290` on the branch `sprint-0`.

## Verdict

REVISE.

The top finding, in one sentence: a tool title or permission title longer than about 8 KiB still ends the agent with the invalid-frame diagnostic, although the plan caps titles at 512 bytes, and the real Claude Code adapter uses the whole shell command as the title of a Bash tool call.

The five findings of the earlier review `post-build-item-6rc.md` are closed, apart from the title case of finding 1, which is reopened in a narrower form. Large tool results, many tool calls at once, late updates and long text no longer end the agent.

## What I ran

All runs were in a scratch copy made from `git archive` of the reviewed commit, with its own Go build cache.

- `go test -race -count=1 ./src/client/internal/runner -skip TestSprint5Guard` printed `ok`. `go vet` was clean on `runner` and `link`.
- The frozen test files `output_test.go` and `sprint5_filter_test.go` match the hash in `.foundry/go-rewrite/frozen-s5-runner-6.sha256`.
- `filter.go` has no change in the range, although the task lists it. The stale-screening check at its line 375 is unchanged and is exercised through the new link tests.
- A probe test that I wrote in the scratch copy fed about thirty frame shapes through `RunOutput` with reader sizes 4,096 and 8,192. The results are in the findings below.
- Mutation 1, removing the fingerprint guard at `output.go:531`: the runner package still passed, and only `TestSprint5ReplacementCollisionDoesNotRetryRejectedCandidate` in the link package failed.
- Mutation 2, switching off the `outputOnly` skipping in `ignoresField` (`acp_decode.go:407`): `TestSprint5LargeVisibleRecords` failed in all eight cases.
- Not run, because they need the host: the whole `link` and `app` packages, `deploy/test/with-postgres.sh -- go test -race ./src/linktest -count=2 -v`, `deploy/test/with-postgres.sh -- bash scripts/check-go.sh`, and the native Linux and macOS client runs.

## Closure of the five earlier findings

| Earlier finding | State | Evidence |
|---|---|---|
| 1. Tool and permission records over 8 KiB end the agent | Closed for large ignored fields, reopened for the title (finding 1 below) | Probe: 40 KB `rawOutput`, `content`, `_meta` and `rawInput` after `sessionUpdate` all pass at both reader sizes. |
| 2. The ninth tool call ends the agent | Closed | Probe: 12 and 30 calls in flight end with no error. See finding 3 for what is shown. |
| 3. Bytes already buffered are lost at a stop | Closed | `TestSprint5StopDrainsBufferedPipeBytes` and `TestSprint5StopWhileFillingDecodedChunk` pass; `output.go:107` reads until `Buffered()` is zero. |
| 4. Weak tests | Partly closed | Mutation 2 is caught. Mutation 1 is caught by one link test only (finding 4). |
| 5. An identical rederived candidate blocks the sender | Closed | `output.go:531` returns `errOutputSend`, which tears down with reason OTHER and sends `AgentEnded`. |

## Findings

### post-item-6r3c 1 — MAJOR — A title over about 8 KiB ends the agent

Tied to: `plan` (item 6: "Cap titles at 512 bytes with an ellipsis") and check A16.

Statement: the decoder keeps `toolCall.title`, `title` and the permission title as raw record bytes, so the title is not bounded before it is recorded. The record buffer plus the doubled charge (`output.go:357`, `2 * len(request.bytes)`) cannot fit the 65,536-byte budget once the recorded bytes pass about 8 KiB, so the sender answers `errACPFrame` (`output.go:363`).

Evidence: in the probe, a tool title of 9,000, 30,000 and 40,000 bytes and a permission title of 9,000 bytes each gave `The agent returned an invalid protocol frame.` with the group stopped, at reader sizes 4,096 and 8,192. A title of 5,000 bytes worked. The new frozen test `TestSprint5LargeVisibleRecords` puts the large part in `rawOutput` after the title, so it does not reach this case. In the installed adapter `claude-agent-acp@0.99.1`, `tool-calls/reporters/bash.js` sets the title to the command when there is one.

Failure scenario: the agent runs a Bash call with a long heredoc, for example a script of 10 KiB written with `cat <<EOF`. The adapter sends a `tool_call` whose title is that whole command, and the client ends the agent.

Fix: stream the title into a bounded buffer of 512 bytes plus the ellipsis, the way text is streamed, and keep it out of the recorded JSON. Add a frozen case with a title of 9,000 and 40,000 bytes for `tool_call`, `tool_call_update` and the permission request.

### post-item-6r3c 2 — MINOR — Ordinary frames still depend on the order of their keys

Tied to: A16 and `plan` (preflight, line 31, which only promises that the discriminators come before the text).

Statement: a large `content` array placed before `sessionUpdate` is recorded, because `content` is only ignored once the update kind is known (`acp_decode.go` `field`). The real adapter sends `_meta, toolCallId, sessionUpdate, …, content`, so this order does not occur there.

Evidence: in the probe, a `content` of 20,000 bytes or more before `sessionUpdate` ended the agent.

Failure scenario: a different adapter, or a later adapter version, that reorders keys ends the agent on a large tool result.

Fix: what must hold is that no field the display does not need is recorded, whatever the key order. Either record only the needed keys and discard the rest by key, or reject only when a needed key is oversized.

### post-item-6r3c 3 — MINOR — A burst of tool calls is dropped from the thread, and the diagnostic is wrong

Tied to: `plan` (item 6) and A16.

Statement: with eight tool slots, a ninth live call and its updates are omitted (`output.go:804-814`) and the diagnostic says "The agent returned an unknown tool status.", which is not the cause.

Evidence: the probe with 30 parallel calls then 30 completions gave 16 rows, that is eight calls, and 44 diagnostics. Twelve in flight then late updates gave 17 rows and 9 diagnostics. No run ended the agent, so the main concern of the task holds.

Failure scenario: a lead that starts a dozen sub-tasks at once shows eight of them on the website, and the client log blames an unknown status.

Fix: use a separate fixed diagnostic for a full tool table. The owner should decide whether more than eight live calls is acceptable for wave 1; the plan does not say.

### post-item-6r3c 4 — MINOR — The tests accept a wrong implementation of the identical-candidate guard

Tied to: `plan` (Post-build checks for item 6).

Statement: with the fingerprint guard removed (`output.go:531`), every test of the runner package still passes. Only `TestSprint5ReplacementCollisionDoesNotRetryRejectedCandidate` in the link package fails. `TestSprint5ReplacementCollisionFinishes` accepts both a teardown and a numbered replacement, so it cannot tell the guard from its absence.

Failure scenario: a later edit that drops the guard is caught only if the link package is run.

Fix: a runner-package test that feeds a stream whose derived candidate equals the rejected one and requires the fixed output-send error, the stop and reason OTHER.

### post-item-6r3c 5 — MINOR — Frames other than session updates are bounded the same way

Tied to: A16, unconfirmed.

Statement: in `outputOnly` mode a response frame with a result of 100,000 bytes, or a notification of an unknown method with params over about 8 KiB, ends the agent. A notification of 5,000 bytes passes.

Evidence: probe, "unknown ext notification 9000" gave the invalid-frame error. `RunOutput` has no caller outside tests yet, and item 5's dispatcher uses another sink, so I cannot say whether this path carries such frames in production.

Fix: when the dispatcher is wired, confirm that responses never reach this decoder, or skip unknown methods without recording them.

### post-item-6r3c 6 — MINOR — Any failed append now ends the agent

Tied to: A8 and the decisions table of 2026-11-28 (server authority).

Statement: any error from `TryEmit`, not only the stale-screening case, now goes through `errOutputSend`, stops the group with reason OTHER and sends `AgentEnded` (`output.go` `run`, lines 212-306). This is a builder choice that the plan does not state.

Failure scenario: a transient local error of the event buffer ends a healthy agent.

Fix: state the rule in the plan, or end the agent only for the stale case and the identical-candidate case.

## What was checked and found sound

- No race, leak, swallowed error, secret in a log or error text, or open file was found in the five files.
- Credit accounting holds for the large-record cases that I fed, and a stop drains bytes already read.
- A security hardening point: none beyond finding 1, whose bound also limits memory per agent.

## Grade

7 out of 10. The repair closes what it set out to close and the tests catch the main mutation, but ordinary traffic still has one reachable way to end the agent: the long title.
