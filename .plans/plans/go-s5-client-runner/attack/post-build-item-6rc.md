# REVISE

The repair closes the five earlier findings, but its new byte accounting and tool-slot limit make the runner tear down an agent for ordinary traffic that the earlier build accepted: any tool-call or permission frame whose raw record is over 8,192 bytes, and the ninth tool call in flight.

Reviewed at the head `08210cc7`, which contains the repair `e992a708`, on Linux with Go 1.26.0 in a scratch copy made from `git archive`. The three frozen test files matched `.foundry/go-rewrite/frozen-s5-runner-6.sha256`.

## post-item-6rc 1 (MAJOR, A16 and plan)

Every record frame larger than 8,192 bytes is now rejected as an invalid frame and ends the agent with reason OTHER, where the build before the repair accepted records up to 32 KiB. By reading, the repair charges each record `2 * len(record)` bytes on top of the decoder's own record buffer, and a record over 8,192 bytes sits in a 32,768-byte buffer, so the sum can never fit in the 65,536-byte budget beside the workspace and the reader reservation. [Record charge](../../../../src/client/internal/runner/output.go#L352) · [Immediate rejection](../../../../src/client/internal/runner/output.go#L357) · [Record growth to 32 KiB](../../../../src/client/internal/runner/acp_decode.go#L145)

Confirmed live in the scratch copy with a valid `tool_call` update carrying a `rawOutput` string of increasing size. With a 4,096-byte reader and with an 8,192-byte reader, sizes of 1,000, 4,000 and 7,000 bytes produced one numbered row. Sizes of 8,300, 12,000, 20,000 and 30,000 bytes returned `The agent returned an invalid protocol frame.` and produced no row. The same fixture at the pre-repair commit `921e278d` accepted every size up to 30,000 with a 4,096-byte reader. A tool call that carries a command output, a diff or a file body of more than 8 KiB is routine, and only the title, status and identifier of it are ever used. All the frozen tests pass because none of them sends a tool or permission record between 8 KiB and 32 KiB. This ties to the plan's rule that only a frame that cannot be classified within the budget tears down, and to A16.

What must hold: a frame whose method, session and update kind are known, and whose only large part is an ignored field, is classified without a second large charge. Skip the fields of a tool update other than the identifier, the title and the status without recording them, in the way ignored fields of a text update are already skipped, or decode those three fields in a streaming way and charge once. Add a frozen case for a tool record of 12,000 and 30,000 bytes, and for a permission request of the same size, with both reader sizes.

## post-item-6rc 2 (MAJOR, plan)

A ninth tool call that is still in flight, or an update for a tool call whose slot was already reused, ends the agent as an invalid frame. By reading, the repair keeps eight slots, evicts only the oldest terminal slot, and for any other case calls `rejectVisible`, which answers the decoder with the invalid-frame error and so triggers confirmed teardown with OTHER. The builder's result file states this choice, and the plan does not give it: the plan asks only for bounded tool state. [Slot limit](../../../../src/client/internal/runner/output.go#L29) · [Reject on update without a slot](../../../../src/client/internal/runner/output.go#L748) · [Reject with no terminal slot](../../../../src/client/internal/runner/output.go#L763)

Confirmed live. Eight tool calls in progress, then eight completed updates, gave 16 rows and no error. Nine and twelve calls in progress gave eight rows and `The agent returned an invalid protocol frame.`. Ten completed calls followed by an update of the first one gave ten rows and the same error. Parallel tool calls beyond eight are normal for a coding agent, and a late update after completion is legal for the protocol. The earlier build did not end the agent in any of these cases.

What must hold: a well-formed tool frame never ends the agent because the table is full. When no slot is free, omit that one report with the fixed diagnostic that the build already uses for an unknown status, and keep reading. Evict the oldest terminal slot first as now, and let an update for an evicted call be dropped with the same diagnostic. Cover this with a frozen case of nine and twelve calls in flight.

## post-item-6rc 3 (MINOR, A16)

On a stop under a full buffer, bytes that the runner already read from the pipe but had not yet decoded are dropped, so the guarantee that text the runner had read is sent before `AgentEnded` still has a hole. By reading, stop cancels the read context and the decoder checks it before every byte, including bytes that are already in the buffered reader. The frozen stop case uses a one-byte reader, which leaves nothing in the buffer and so hides this part. [Design guarantee](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L596) · [Context check per byte](../../../../src/client/internal/runner/acp_decode.go#L117) · [Frozen one-byte input](../../../../src/client/internal/runner/output_test.go#L45)

Confirmed live with a 4,096-byte reader, a payload of 128,000 characters supplied by an ordinary reader, a full sink, a stop, and then room. The source had been read for 36,700 text bytes at the stop, and 35,789 were delivered before `AgentEnded`, so 911 bytes read from the pipe were lost. The earlier finding 1 asked for decoded bytes observed at the reader boundary. With a normal reader the reader boundary is the buffered reader, not the decoder.

What must hold: after the stop signal, the decoder continues over the bytes that are already buffered, up to `reader.Buffered()`, within the reservation that it already holds, and then stops. Add a frozen case that uses a multi-byte reader.

## post-item-6rc 4 (MINOR, plan)

Three of the repaired behaviours have no test that would fail without them. I ran each mutation alone in the scratch copy and ran the focused selectors.

| Mutation | Result |
|---|---|
| Send the decoded text chunk under the read context again, as before the repair. | `TestSprint5StopDrainsDecodedText` and `TestSprint5FullBuffer` passed 40 times in a row with the race detector. |
| Disable the no-progress rejection of a parked request at `output.go:490`. | `TestSprint5IgnoredFieldSharesOutputCredit` passed. |
| Disable the fingerprint guard at `output.go:530`. | `TestSprint5OutputLimits`, `TestSprint5OutgoingSecrets`, `TestSprint5StaleScreeningRetriesAtFinalAppend` and `TestSprint5CredentialRefresh` passed. |

The first mutation can lose up to 255 decoded bytes when a stop lands while the decoder is not parked, because the send then races with the cancelled context. The third mutation removes the guard that keeps a rederived identical candidate from being sent again and again without waiting, which would spin the sender. The tests that pass with the removed rederive loop guard are the ones the plan names for this item. Also, the version mutation (remove the version test from the text gate) fails `TestSprint5TextRequiresJSONRPCVersion` on two subcases, so finding 5 of the earlier review is pinned. Add one case for a stop that arrives while the decoder is filling a chunk, one for a parked parser request with no sendable text, and one for a registered value that the filter cannot mask in the rederived candidate.

## post-item-6rc 5 (MINOR, plan)

A rederived candidate that equals the rejected one leaves the sender silent forever, with no diagnostic and no end. By reading, when the fingerprint matches, `sendText` returns no progress and no wait, the timer sets the flush flag again, and the same result follows on every tick. At the end of the stream the sender cannot reach its final state because the raw buffer never empties, so `RunOutput` does not return and `AgentEnded` is not sent. The cause named in the code comment, a registered value inside the replacement marker, is an edge case, so this is a hardening point. [Fingerprint guard](../../../../src/client/internal/runner/output.go#L529) · [End condition](../../../../src/client/internal/runner/output.go#L255)

What must hold: when the same candidate is derived twice in a row after a stale answer, the sender takes the confirmed teardown with the fixed output-send error, or masks the whole piece, instead of waiting without end.

## Closure of the five earlier findings

| Earlier finding | Status | Evidence |
|---|---|---|
| post-item-6 1, drain after stop | Closed for decoded bytes, open for buffered bytes (see finding 3) | `TestSprint5StopDrainsDecodedText` passes. The decoder reserves a chunk before it reads, so the decoded text reaches the drain. |
| post-item-6 2, allocated capacity and tool state | Closed | `TestSprint5OutputAllocatedBudget` passes. Replacement arrays are reserved before the copy and the old one is released after. Tool state is bounded, with the side effect in finding 2. |
| post-item-6 3, stale screening | Closed | `TestSprint5StaleScreeningRetriesAtFinalAppend` passes. The filter and the sender share `runner.ErrStaleOutputScreening`. The import of `runner` by `link` creates no cycle. |
| post-item-6 4, ignored field | Closed for ignored values, with an equal teardown for an oversized key | `TestSprint5IgnoredFieldSharesOutputCredit` passes. An ignored value is skipped without a copy. A long unknown key is still recorded and now ends in the invalid-frame teardown instead of a park. This follows the plan's rule for an unclassifiable frame. |
| post-item-6 5, version before delivery | Closed | `TestSprint5TextRequiresJSONRPCVersion` passes. A frame that puts `jsonrpc` after the text now ends the agent. Key order is not significant in JSON, so this is stricter than the protocol, but the earlier review asked for it. |

## Post-build scenarios and verification

No place that belongs to these items is marked `UNREVIEWED FIX` in the plan, and the findings register has no section "Not reviewed before the build" for item 6. The post-build rows that apply are the full-buffer and stop row and the credential row. Their fixtures run in the focused tests below. The wire trace, stored items and the already-numbered row that becomes unsafe at handoff belong to item 8 and Stack Checks, and I did not run them.

Commands run in the scratch copy, with `GOFLAGS=-buildvcs=false`, `GOPROXY=off` and a cache inside the copy:

```sh
go test -race -count=1 ./src/client/internal/{runner,link,app} -run '^TestSprint5(OutputLimits|OutgoingSecrets|CredentialRefresh|FullBuffer|StopDrainsDecodedText|OutputAllocatedBudget|StaleScreeningRetriesAtFinalAppend|IgnoredFieldSharesOutputCredit|TextRequiresJSONRPCVersion)$' -v
go test -race -count=1 ./src/client/internal/runner -skip TestSprint5Guard
go vet ./src/client/internal/{runner,link,app}
```

All nine focused tests printed `PASS` and the three packages printed `ok`. The whole runner package printed `ok` with the guard tests skipped. Vet exited 0 with empty output. I did not run the whole link and app packages, which the builder reports fail on protected-state parent ownership in this kind of sandbox, nor the paired database command `deploy/test/with-postgres.sh -- go test -race ./src/linktest -count=2 -v`, nor the whole-tree gate `deploy/test/with-postgres.sh -- bash scripts/check-go.sh`, nor native Linux and macOS client runs. The orchestrator runs those on the host.

Not found: a secret in a log or an error text, an unclosed file, or a data race in the focused runs.

## Grade

5 out of 10.
