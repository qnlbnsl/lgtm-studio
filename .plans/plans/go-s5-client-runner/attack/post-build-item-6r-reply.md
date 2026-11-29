# REVISE — The interface identifies the reviewer as Generative Pre-trained Transformer 5 (GPT-5), but it does not expose how the requested `gpt-daybreak-blue-latest` alias resolved.

The control path can hold more than 65,536 bytes for one agent because it excludes the reader and lookahead from its ledger, then releases the reply record's credit while that record is still live.

## post-item-6r-reply 1 — MAJOR

**Statement.** The control reader must charge its 4,096-byte reader buffer and its 1,024-byte reserved lookahead in the same 65,536-byte per-agent ledger as the record buffers.

**Evidence.** Plan item 6 says that charged buffers and reserved lookahead together stay at or below 65,536 bytes in `.plans/plans/go-s5-client-runner/plan.md:224`. The production session creates a default buffered reader in `src/client/internal/runner/acp.go:518`. The output path charges `reader.Size() + acpLookahead` in `src/client/internal/runner/acp_decode.go:38-46`. The control path instead creates a fresh zero-valued `acpControlCredit` in `src/client/internal/runner/acp_wire.go:171-174`. Its final growth holds the old 4,096-byte record and the new 61,440-byte record together in `src/client/internal/runner/acp_decode.go:168-183`. The local ledger therefore reaches exactly 65,536 bytes while the reader adds another 4,096 bytes and the required lookahead adds another 1,024 bytes. The combined amount is 70,656 bytes. A scratch mutation that began the control ledger with the reader and lookahead made `TestSprint5ControlReplyBudget/fitting_reply_credit` fail at `output_test.go:80`. The frozen positive case therefore encodes the builder's narrower ledger instead of the plan's total.

**Failure scenario.** An untrusted agent returns one matching control result of about 60,236 bytes through the normal 4,096-byte buffered reader. The decoder reaches the 4,096-to-61,440 growth step while the reader and lookahead remain outside the ledger.

**Fix.** Use one per-agent credit owner for the reader, lookahead and control record. Change the control record limit or decode the control result incrementally so that old record, new record, reader and lookahead fit together. Change the frozen positive fixture if it cannot fit under that total.

## post-item-6r-reply 2 — MAJOR

**Statement.** A successful control reply must remain charged until its last reader has finished with its backing array.

**Evidence.** `readACPControl` stores a slice of the decoder record in `control.reply.result` at `src/client/internal/runner/acp_wire.go:235-239`. The deferred cleanup in `acpReadValue` immediately clears the decoder's reference and releases the full record credit at `src/client/internal/runner/acp_wire.go:341-350`. The slice in the reply still keeps the backing array live. The reader sends that reply through a buffered channel at `src/client/internal/runner/acp_wire.go:362-371`, and the session read loop immediately reads the next frame at `src/client/internal/runner/acp.go:518-522`. Each next control frame receives a fresh zero-valued ledger. The removal of `bytes.Clone` therefore avoids a second copy, but it does not make the retained record cease to occupy memory.

**Failure scenario.** An untrusted agent writes two consecutive replies for the same pending request. Each reply has a result near 60,000 bytes. The first 61,440-byte backing array can remain queued or be under JavaScript Object Notation decoding while the reader allocates the second reply's 4,096-byte old record and 61,440-byte new record. The live control storage then exceeds twice the per-agent budget before the duplicate reply is dropped.

**Fix.** Give the returned reply ownership of session-wide control credit, and release that credit only after the caller finishes decoding or discards the reply. Reject a duplicate matching reply before retaining its result where possible. A session-wide ledger must cover consecutive frames rather than creating one independent ledger per call to `readACPControl`.

## post-item-6r-reply 3 — MAJOR

**Statement.** The tests must fail if `readACPFrame` loses the flag that keeps output records on the 32,768-byte path.

**Evidence.** `readACPFrame` is the only production constructor that sets `frameRecord: true` at `src/client/internal/runner/acp_decode.go:51`. The flag selects the separate output and control caps at `src/client/internal/runner/acp_decode.go:157-173`. In a scratch mutation, deleting only `frameRecord: true` left `go test -race -count=1 ./src/client/internal/runner/` green in 45.826 seconds. This is a concrete wrong implementation that every runner-package test accepts.

**Failure scenario.** A `session/update` tool record places between 32,769 and 61,440 bytes of classification-relevant nested content before its update discriminator. Without the flag, that output record takes the control growth path instead of the 32,768-byte output path.

**Fix.** Add a focused output-decoder case whose record crosses 32,768 bytes before the update discriminator and stays below 61,440 bytes. Require the bounded output-path outcome, and require the same test to fail when the `frameRecord` assignment is removed.

## The remaining bounded checks held

The new field has no unexpected production caller. `acpSession.readFrame` sends a `session/update` to `readACPFrame` at `src/client/internal/runner/acp_wire.go:102-116`, while replies and other control frames go to `readACPControl` at `src/client/internal/runner/acp_wire.go:121-129`. A permission request intentionally uses the control parser, but its selected visible fields remain separately bounded.

The record growth itself charges the new capacity before `make`, keeps the old capacity charged during the copy, and releases the old capacity only after the copy. Those steps are at `src/client/internal/runner/acp_decode.go:175-183`.

A refused growth releases the decoder's local record credit through the deferred `acpReadValue` cleanup. No local-ledger leak was found on refusal.

The result alias is not a Go use-after-release. The returned slice keeps its backing array alive, and the code does not pool, reuse or overwrite that array. Finding 2 is an accounting and concurrency defect rather than memory unsafety.

The text path of `session/update` keeps its prior preflight order and 32,768-byte record behavior because `readACPFrame` sets `frameRecord`. No text-decoding branch changed in this repair.

The plan and `attack/round-1-findings.md` contain no `UNREVIEWED FIX` place or “Not reviewed before the build” entry for this repair. There was no extra post-build scenario of that kind to run. Acceptance check A18 is the applicable design check. The history checks H1 to H13 are not touched by these two files.

No race, secret exposure, log exposure or file leak was found in the changed lines.

## Tests and mutations

- `go test -race -count=1 ./src/client/internal/runner/` passed with `ok github.com/qnlbnsl/lgtm-studio/src/client/internal/runner 56.268s`.
- `go test -race -count=1 -v ./src/client/internal/runner -run '^TestSprint5ControlReplyBudget$|^TestSprint5Description$'` passed all control-budget and description cases with `ok github.com/qnlbnsl/lgtm-studio/src/client/internal/runner 14.653s`.
- Changing the control jump from 4,096 bytes to 8,192 bytes made `TestSprint5ControlReplyBudget/fitting_reply_credit` fail at `output_test.go:73`. The above-budget case remained green.
- Removing `frameRecord: true` left the full race-enabled runner package green. This is finding 3.
- Charging the control reader and lookahead made the frozen fitting case fail at `output_test.go:80`. This confirms the conflict in finding 1.
- The paired PostgreSQL suite and the whole-tree gate were not run because this bounded assignment requires only the runner package and forbids an outside-sandbox run.

## Grade

4 out of 10. The repair reaches the large-description outcome and implements its stated growth steps, but the two live-buffer accounting defects break the defensive invariant that motivated the repair, and the output/control discriminator has no regression test.
