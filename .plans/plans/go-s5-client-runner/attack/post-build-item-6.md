# REVISE

Stopping an agent while the output buffer is full can discard text the runner has already decoded, then number the end report as if all the read text had drained.

## post-item-6 1 (MAJOR, A16)

By reading, the decoder fills a text chunk before calling `Text`. The sender can park that call while it waits for credit. Stop cancels the parked call and clears it before signalling the process group, so the decoded chunk is lost. The frozen stop case measures the raw read barrier, then compares the delivered text only with the sender's accepted-byte counter. That counter excludes the parked chunk. [Decoder delivery](../../../../src/client/internal/runner/acp_decode.go#L394) · [Stop and parked requests](../../../../src/client/internal/runner/output.go#L303) · [Acceptance accounting](../../../../src/client/internal/runner/output.go#L334) · [Frozen assertion](../../../../src/client/internal/runner/output_test.go#L368)

Confirmed live with an ASCII response, a full fake sink and an exact stop. The pipe reader had read 48,272 bytes, including a 164-byte frame header. The sender delivered 48,092 text bytes before its end report. Another 16 text bytes had already been read and decoded when the sender parked. The Sprint 5 design requires the already-read text to drain before `AgentEnded`. [Sprint 5 output guarantee](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L593)

Reserve space for the decoded chunk before consuming its input, or retain the parked chunk inside the decoder's existing reservation for the ordered drain. Keep the local stop signal independent. Test the drain against decoded bytes observed at the reader boundary as well as the sender's accepted counter.

## post-item-6 2 (MAJOR, plan and A16)

The pending byte ledger charges text length while the buffer retains its allocated capacity. By reading, the sender grows the raw slice with `append` after a length charge and releases the consumed length after each commit. It keeps the backing allocation. The visible tool cache also keeps a title and identifier for each distinct call for the life of the sender, with no bound. [Text allocation](../../../../src/client/internal/runner/output.go#L350) · [Text credit release](../../../../src/client/internal/runner/output.go#L431) · [Tool cache](../../../../src/client/internal/runner/output.go#L624) · [Shared budget](../plan.md#L224)

Confirmed live with 256-byte text chunks and a 4,096-byte reader reservation. The ledger showed 65,296 bytes while the raw slice held 43,776 bytes in a backing allocation of 57,344 bytes. The backing allocation and the existing workspace and reader reservations together occupied 78,864 bytes of the 65,536-byte budget. Separately, all four frozen item tests passed with a mutant that preallocated a 131,072-byte raw buffer and continued to charge only its populated length. Charge buffer capacity and overlapping copies, or use fixed storage carved from the shared budget. Bound the retained tool state and verify the allocated capacity independently of the sender's credit counter. [Frozen high-water assertion](../../../../src/client/internal/runner/output_test.go#L314)

## post-item-6 3 (MAJOR, plan and A16)

A credential registration between preparing a piece and trying to number it can end the sender with the pending text still in memory. By reading, the filter's final append check returns a stale-screening error. The sender's append callback has a boolean for lack of space and an error result. When the callback returns the stale-screening error and refresh succeeds, the sender treats it as a terminal save failure. The builder handoff expects the later append adapter to use the error to trigger rederivation, but the sender boundary has no explicit retry result for that case. [Final screening check](../../../../src/client/internal/link/filter.go#L360) · [Append callback](../../../../src/client/internal/runner/output.go#L62) · [Sender error path](../../../../src/client/internal/runner/output.go#L500) · [Builder handoff](../../../../.foundry/go-rewrite/results/s5-runner-6-build.md#integration-and-shared-work)

Confirmed live with the real screening check behind the append callback. The check rejected the prepared piece after registration, the sender attempted one append, zero rows were saved, and the sender returned `The agent output could not be saved.` The frozen retry case registers the new value after an ordinary full-queue result and sends a space wake, so it never exercises rejection of a prepared candidate. Give the sender a retry result for stale screening and rederive from the same raw bytes and committed offset without waiting for a queue acknowledgement. Exercise registration at the final append seam. [Frozen retry case](../../../../src/client/internal/link/sprint5_filter_test.go#L224) · [Item 6 retry requirement](../plan.md#L222)

## post-item-6 4 (MAJOR, plan and A16)

A valid text frame with a large ignored field can park the decoder on memory that cannot become available. By reading, the entry point accepts an 8,192-byte buffered reader. The decoder then grows its raw record from 8,192 bytes to 32,768 bytes and reserves the replacement before it releases the old buffer. With the standing reader, lookahead and sender workspace reservations, that request would bring the total to 66,576 bytes. The sender's check for no progress on a parked request runs only when text or a pending replacement is present. [Entry point](../../../../src/client/internal/runner/output.go#L80) · [Record growth](../../../../src/client/internal/runner/acp_decode.go#L114) · [Parked progress check](../../../../src/client/internal/runner/output.go#L375)

Confirmed live with a valid frame containing a 10,000-byte ignored field ahead of text. The decoder parked for four virtual timer ticks with zero output rows and needed context cancellation to return. No acknowledgement can free any output credit at that point. Skip ignored fields without accumulating a raw copy when the frame permits it. Reject allocations that can never fit against standing reservations so an unclassifiable frame follows the confirmed teardown path. Test with the sender and decoder sharing credit, in addition to the decoder's small-reader fake sink. [Item 6 classification and teardown rules](../plan.md#L224) · [Frozen decoder fixture](../../../../src/client/internal/runner/output_test.go#L174)

## post-item-6 5 (MINOR, plan)

The decoder can publish visible text before it knows the frame uses JavaScript Object Notation Remote Procedure Call (JSON-RPC) version 2.0. By reading, the streaming gate allows a missing version. The end-of-frame check later requires version 2.0. The sender drains the accepted text after that check fails. Confirmed live, a fixture with no version field produced one numbered text row before the sender returned the fixed invalid-frame error. Require version 2.0 before handing payload bytes to the text sink. Keep the valid-header control that drains a screened prefix after a malformed ending. [Streaming gate](../../../../src/client/internal/runner/acp_decode.go#L347) · [End-of-frame check](../../../../src/client/internal/runner/acp_decode.go#L49) · [Frozen valid-header control](../../../../src/client/internal/runner/output_test.go#L197) · [Item 6 framing rule](../plan.md#L224)

## Post-build scenarios and verification

By reading, the item text and latest findings register contain no entry marked `UNREVIEWED FIX` for item 6. The applicable post-build rows cover acknowledgement pressure and credential refresh. Confirmed live at `08915fcfafc6031e8bca974703681185ff61a2b0` on Linux with Go 1.26.0, the full-buffer fixture confirmed local stop while the fake sink was full and disconnected, followed by the expected accepted Unicode text and release after room was restored. The credential fixtures covered split values through the timer, screened titles, an unavailable sign-in file through stop, recovery before release and an unchanged numbered-row control. The already-numbered row that becomes unsafe at replay handoff, the wire trace and the applied records remain item 8 and Stack Checks work. [Findings register](round-1-findings.md#L19) · [Post-build scenarios](../plan.md#L388) · [Retained handoff owner](../plan.md#L322)

The three frozen test digests matched the current manifest. The reviewed range includes the fixture synchronization follow-up at `08915fcf`, which resolved the race the builder reported. The plan's direct selector exited 0. `TestSprint5OutputLimits`, `TestSprint5OutgoingSecrets` and `TestSprint5CredentialRefresh` printed `PASS`, and runner, link and app printed `ok`. `TestSprint5GuardJournal` belongs to item 4 and was absent at this commit. [Plan selectors](../plan.md#L282) · [Fixture lock](../../../../src/client/internal/runner/output_test.go#L429)

```sh
go test -race ./src/client/internal/{runner,link,app} -run '^TestSprint5(GuardJournal|OutputLimits|OutgoingSecrets|CredentialRefresh)$' -count=1 -v
go test -race ./src/client/internal/runner ./src/client/clienttest/testdata/scripted-agent -run '^TestSprint5(AdapterPin|ScriptedAgent|GuardNative|Description|SessionSetup|PermissionRefusal|FullBuffer|FastStart|TurnCancellation|StopBeforeSpawn|UnbornRelease)$' -count=1 -v
```

The second command printed `PASS` for `TestSprint5FullBuffer` and both of its subtests. Runner printed `ok`. The command exited 1 because the scripted-agent directory was absent from the pinned commit. After restoring the scratch sources, the combined selector for the four item 6 tests ran all four and exited 0. `go vet ./src/client/internal/{runner,link,app}` exited 0 with empty output.

| Planned mutation applied in scratch | Focused result |
|---|---|
| Flush a held credential suffix on the timer. | Exit 1. The first tick failed the safe-prefix assertion in `sprint5_filter_test.go:54`. |
| Advance text position by the unfiltered byte count. | Exit 1. The second piece failed the exact offset assertion in `output_test.go:247`. |
| Request 65,537 bytes of decoder credit. | Exit 1. The decoder credit assertion observed a peak of 65,537 in `output_test.go:188`. |
| Publish an unknown tool status as pending. | Exit 1. The tool report and diagnostic assertion failed in `output_test.go:151`. |
| Wait for durable space before acting on stop. | Exit 1. The independent shutdown assertion failed in `output_test.go:333`. |

A sandbox run of `go test -race -count=1 -timeout=60s -json ./src/client/... -skip '^TestReview'` printed passing results for all four item 6 tests. The recursive command exited 1 and recorded protected-state parent-ownership errors. The later Link selector at plan line 384 printed `[no tests to run]` at the pinned commit. Native client integration on Linux and macOS, the paired database command `deploy/test/with-postgres.sh -- go test -race ./src/linktest -count=2 -v`, and the whole-tree command `deploy/test/with-postgres.sh -- bash scripts/check-go.sh` remain for the orchestrator on the integrated candidate. The live adapter preflight also remains outside this sandbox. [Integrated client verification](../plan.md#L384) · [Whole-tree gate](../../../epics/go-rewrite/sprint-5-seams.md#L173) · [Adapter preflight](../plan.md#L147)

## Grade

5 out of 10.
