# REVISE

I am a worker of Anthropic (Claude). I reviewed the client item on 2026-11-30: commit `e710df74` in `src/client/internal/runner/`, and the fixture pin hunk of `adapter.go` in commit `4a1babba`. The rest of `4a1babba` belongs to another reviewer. Nonce `rv-c2x9`.

The reply budget of issue 1802 holds on every path that I traced, and the fixture pin of issue 1814 cannot reach a production start. The admission by bytes of issue 1743 has one real defect: once the tool table is full, a permission request with a long title ends the agent. The tests of the tool table's accounting also leave the new ledger unproved on the ordinary path of a call that starts and later finishes.

## rv-client-item 1 — MAJOR — At a full tool table, a permission request with a long title ends the agent

By reading, a tool start is admitted only while the room of a permission request stays free: the start's charge plus `acpPermissionRoom` (9,216 bytes) must fit. [Admission check](../../../../src/client/internal/runner/output.go#L821) · [Permission room](../../../../src/client/internal/runner/acp.go#L24)

The permission path needs more than that room. `readPermission` acquires the room and releases it only in a deferred call. It returns `answerPermission`, which records the permission note while the room is still held. The note's record is charged at twice its length, so a title of 1,024 bytes asks for about 2,400 bytes beyond the room. A request that does not fit the free credit is refused at once with the invalid-frame error, not held back. [Room acquired and deferred](../../../../src/client/internal/runner/acp_wire.go#L757) · [Answer inside the room](../../../../src/client/internal/runner/acp_wire.go#L766) · [Note recorded](../../../../src/client/internal/runner/acp_wire.go#L808) · [Refusal of an oversized request](../../../../src/client/internal/runner/output.go#L408)

Confirmed live in a scratch copy. A scratch test built the production turn sender with `newACPTurnOutput`, released the proof room as `handleStartReport` does, fed 200 tool starts through `decodeACPFrame`, and then made the two calls of the permission path. With 48 or 49 calls admitted and the rest refused, a note with a title of 400 bytes was recorded. A note with a title of 700 or 1,024 bytes returned "The agent returned an invalid protocol frame." The same note was recorded without error with 0 or 40 calls in flight.

Failure scenario: a lead has about 50 tool calls in flight, for example many subagent tasks, and one of them asks permission for a long shell command. The permission reply has already gone to the agent. The note's error then ends the session's reader in `read()`, the turn's sender sees a read error, and the agent's group stops with the reason other. Before this change the table held at most eight calls, so the room was never this tight. The comment at the admission check promises room for permission requests, so this is a regression of the change. [Session reader ends](../../../../src/client/internal/runner/acp.go#L616) · [Turn finishes with the error](../../../../src/client/internal/runner/acp.go#L634)

Fix: release the permission room before the note is recorded, since the title is already a copied string by then. Alternatively, admit a start only while the room and the largest note record both stay free. Add a test that fills the table, sends a permission request with a title of 1,024 bytes, and requires the note and no stop.

## rv-client-item 2 — MAJOR — No test proves the ledger for a call that starts live and later finishes

The new ledger charges a full entry when the table grows, charges 512 bytes when a start reuses a slot, and releases 512 bytes when a finished call is trimmed. [Start charge](../../../../src/client/internal/runner/output.go#L872) · [Trim release](../../../../src/client/internal/runner/output.go#L898)

No test runs that cycle. `TestSprint5TitleCreditReleased` sends starts that are already completed, so they take the eviction path and are never charged. The 1743 tests send starts without completions, or twelve calls that never pass the eighth slot's reuse. Their budget check fails only when the reported credit passes 65,536 bytes, so a ledger that drifts down passes them. [Title credit test](../../../../src/client/internal/runner/output_test.go#L1289) · [Budget check of the tool tests](../../../../src/client/internal/runner/output_test.go#L1020) · [Many in flight](../../../../src/client/internal/runner/output_tools_test.go#L69)

Confirmed live by mutation. Each of two opposite one-line changes passed `TestSprint5EveryToolCallShown`, `TestSprint5FullToolTableDiagnostic`, `TestSprint5ToolSlotPressure` and `TestSprint5TitleCreditReleased`:

- A reused slot charged 0 bytes instead of 512 (`output.go:881`). A scratch test of 300 calls, each started in progress and then completed, ended with the ledger at −126,800 bytes. A negative ledger switches the per-agent bound off, so an agent could then hold far more than 65,536 bytes.
- The trim did not release its 512 bytes (`output.go:905`). The same scratch test ended 26,784 bytes above the expected charge. In bursts of 40 calls, it refused 428 of 640 reports with the full-table diagnostic.

The present code is right. The same scratch test ended exactly 160 bytes above the workspace and the tool storage for each slot beyond eight: 160, 1,440 and 6,400 bytes for bursts of 1, 9 and 40 calls.

Failure scenario: a later edit of the start charge or the trim passes the whole suite and silently disables or exhausts the bound. Issue 1802 and the per-agent budget are on the security list.

Fix: add a test that runs at least 300 calls as start in progress then completed, in bursts that pass eight. It should require the charge left before the sender's reset to be exactly the workspace, the tool storage and 160 bytes for each slot beyond eight. It should also fail when the reported credit ever falls below the workspace.

## rv-client-item 3 — MINOR — The release of a reply queued before a cancellation is untested

A `call` whose context ends after the reader has queued its reply drains the channel in its deferred function and releases the reply's charge. [Deferred drain](../../../../src/client/internal/runner/acp.go#L251)

Confirmed live by mutation: removing that drain left the whole runner package green under the race detector, 100.7 seconds.

Failure scenario: if the drain is lost, one cancelled call whose reply was already queued keeps up to 60,288 bytes charged on the session's count for the rest of the session. Every later control reply longer than 128 bytes is then refused, and the next setup call of that agent fails.

Fix: add a subtest to `TestSprint5AgentReplyBudget` that cancels a call after the reply is queued and before the call reads it. It should require the count to return to 5,120 bytes and the next call to receive its own reply.

## rv-client-item 4 — MINOR — The frozen control reply test now proves a wrapper that production no longer calls

`readACPControl` keeps its four-argument signature for the frozen test, but production now calls `readACPControlWithCredit` with the session's count or the turn's sender. The wrapper's reservation also differs from production: in the proof case it adds the sender's workspace, which no production path charges on that count. The builder's account does not mention that the frozen proof moved off the production path. [Wrapper](../../../../src/client/internal/runner/acp_wire.go#L180) · [Frozen caller](../../../../src/client/internal/runner/output_test.go#L56)

The new `TestSprint5AgentReplyBudget` proves the production path for the positive case of 60,236 bytes and for the refusal at 61,000 bytes, so no case is lost today.

Failure scenario: a later change to the session's reservation, for example in `read()` or in `readFrame`'s proof room, cannot be caught by the frozen test, which keeps passing on its own wrapper.

Fix: record in the plan that the frozen test covers the decoder's growth only. Alternatively, when the frozen list is next regenerated, point its reply case at a session-level reader.

## Answers to the three key questions

- **Can a hostile agent still grow the client's memory past the reply budget?** Not on the paths I traced. Outside a turn, one count per session holds the reader and the lookahead (5,120 bytes), and a reply's buffer takes at most the rest of the budget. The buffer moves with its charge to the caller, and the caller releases it after unmarshalling. A second result for an answered request is skipped without being recorded. During a turn, every control read is charged to the turn's sender, which holds the reader statically. Only one request is pending at a time, so a held reply and a turn never overlap. The mutations of the moved charge, the second reply and the reader's charge each failed `TestSprint5AgentReplyBudget`. The only exposure is the untested accounting of finding 2.
- **Can admission by bytes starve or drop a call's later updates?** No for an admitted call: its updates need no new charge. Confirmed live with tool identifiers of up to 2,600 bytes at a full table, the completion of an admitted call was delivered and the group was never stopped. A refused start's later updates get the unknown-status diagnostic, as intended. The exception is a permission request, in finding 1. As an observation only: with 48 calls in flight, 20,000 bytes of text took 900 milliseconds of the sender's clock instead of none, because the text buffer shrinks to the remaining room.
- **Can the fixture pin reach a production start?** No. The context key type is unexported, and `WithAdapterFixturePin` is its only setter. No non-test file calls it, and the client executable does not depend on `clienttest`. Removing the pin's use in `newAdapterResolver` made `TestSprint5NormalDescribeInstallsAdapter` fail.

## Verification

- I worked in one scratch copy made from `HEAD`, with at most two processors. I measured the map memory of the tool table in a second short-lived folder, which I removed. Both are removed.
- Confirmed live, the whole `src/client/...` suite passed under the race detector: 12 packages. The new tests of the item passed 20 times in a row under the race detector. `TestSprint5EveryToolCallReachesLink` and both 1814 tests passed on this machine. The builder's sandbox could not run them.
- Mutations that the tests caught: the reply's charge not moved to the caller, the second-reply check removed, the reader's charge removed, the permission headroom removed, the `frameRecord` flag cleared, and the fixture pin ignored. Mutations that survived are in findings 2 and 3.
- The sums of `frozen-client-item.sha256` and `frozen-s5-runner-6.sha256` match. The change to `output_test.go` touches only the allowed tests and the constant of a diagnostic that only the removed subtests used. `TestSprint5TitleCreditReleased` and the subtest `late update after eviction` are unchanged and pass.
- I did not run `src/linktest/`, because it needs a database container and the host is under load.

## Grade

6 out of 10.
