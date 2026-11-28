# REVISE

H3 passes with a server that keeps the failed request on the bell until the retry succeeds, although ruling 12 requires it to disappear when the retry is stored.

## Findings

### post-paired 1 · MAJOR · H3

**Confirmed live.** H3 requests the later scan on the signed-in page client and waits for an empty saved watch update while the client is free to run the scan and return its result. Moving the removal from enqueue to successful settlement of a newer scan still gave H3 exit zero and `PASS`. The built server removes the entry during enqueue. The separate server watch test checks the enqueue transaction. [H3 watch and retry](../../../../src/linktest/sprint_four_history_commands_test.go#L270) · [Built enqueue](../../../../src/server/internal/link/outbox.go#L66) · [Server watch test](../../../../src/server/internal/link/failed_requests_test.go#L340) · [Ruling 12](../../../../.foundry/go-rewrite/extra-hist.md#L29)

If a retry is queued behind other work or never completes, that wrong implementation leaves an already retried command actionable. Hold the later scan at a keyed relay or probe gate, require the saved frame to remove the failure while the retry row is still pending, and then release the scan and require normal completion.

### post-paired 2 · MINOR · H5 and H13

**Confirmed live.** The paired cases stage only `done`. Both history test families passed after a scratch mutation replaced every staged outcome with `done` during reset. The built code copies the recorded outcome, and the separate server admission test covers a staged `interrupted` result. [Shared staging fixture](../../../../src/linktest/sprint_four_history_commands_test.go#L328) · [H5 terminal check](../../../../src/linktest/sprint_four_history_commands_test.go#L413) · [H13 terminal check](../../../../src/linktest/sprint_four_history_commands_test.go#L712) · [Built settlement](../../../../src/server/internal/link/inbox.go#L94) · [Server admission test](../../../../src/server/internal/link/history_admission_test.go#L256)

If the stored result is interrupted, the mutated server records success when history resets. Add a keyed staged result with a non-success outcome above the mark and require it to settle to that exact value before the held report can reach the server.

### post-paired 3 · MINOR · H8 and H13

**Confirmed live.** Both H13 cases passed when settlement still ran and the server disabled the first-frame fence only for equal-mark restores. H13 restores at equality and has no eligible queued ordinary command to exercise the fence. H8 has eligible queued work and restores from below the mark. The built writer uses the reset decision for the fence. [H13 waiting-result setup](../../../../src/linktest/sprint_four_history_commands_test.go#L700) · [H13 pending-run setup](../../../../src/linktest/sprint_four_history_commands_test.go#L733) · [H13 equality check](../../../../src/linktest/sprint_four_history_commands_test.go#L783) · [H8 queued scan](../../../../src/linktest/sprint_four_history_commands_test.go#L522) · [Built stream fence](../../../../src/server/internal/link/stream.go#L28)

If a pending run triggers reset while the client and server marks agree, that wrong implementation can send untouched queued work before a client frame. Keep a second scan queued in the pending-run subcase and use the upstream trace and a writer turn to prove it stays unsent while the first Welcome is held. Require the same scan to complete after a client frame.

### post-paired 4 · MINOR · H8

**Confirmed live.** The pending SetState observer makes an unconditional send to a channel of capacity 16 before the relay can select on cancellation. In a scratch run that repeated the standing response, the test reported that the lost leg's upstream reader would not stop. The 25-second test watchdog then found the observer blocked on its send and cleanup waiting on the relay worker. [Observer send](../../../../src/linktest/sprint_four_history_commands_test.go#L515) · [Fixture drain](../../../../src/linktest/sprint_four_history_commands_test.go#L652) · [Relay callback](../../../../src/linktest/relay_test.go#L249) · [Cleanup join](../../../../src/linktest/relay_test.go#L60)

A burst of repeated standing responses can keep the test process alive after the stream has been cancelled. Use the relay's existing per-leg command trace for the standing assertion and remove the extra channel and drain.

## Post-build scenarios and rollout receipts

- **Confirmed live.** I repeated H4 and H5 twice with the Go race detector. H4 proved durable handoff of the original restart, its real exit code 75, a cut and joined original leg before file restoration, and no restart on the replacement leg. H5 proved keyed handoff of the first folder command, the early stored no-answer response to its original waiting Add, and completion of the unhanded folder command with its original identifiers. Both repetitions exited zero and printed `PASS`. [Scenario requested by the plan](../plan.md#L271) · [H4 checks](../../../../src/linktest/sprint_four_history_commands_test.go#L300) · [H5 checks](../../../../src/linktest/sprint_four_history_commands_test.go#L381)
- **Confirmed live.** H8 with pending SetState also passed twice with the race detector in that repeat run. The lost leg had no downstream Welcome or ordinary upstream command. Its standing offer proved the writer had a turn. The retried leg kept the queued scan unhanded through the adoption checkpoint, and the trace put the first client frame before upstream receipt and downstream delivery of that scan. SetState finished under its original identifier, and the scan failure kept its original timestamp and sole watch entry. [Scenario requested by the plan](../plan.md#L272) · [Ledger and trace checks](../../../../src/linktest/sprint_four_history_commands_test.go#L568)
- **By reading.** The orchestrator records an exit-zero paired run after retirement and an exit-zero paired run at the reviewed change with 23 top-level passes and zero skips. The full-tree boundary receipt series for rollout steps 2, 4, 6 and 7 is a separate check. I did not execute `deploy/test/with-postgres.sh -- env LGTM_LINK_BASE=<base> bash scripts/check-go.sh` inside the sandbox. [Retirement receipt](../../../../.foundry/go-rewrite/run-log.md#L888) · [Paired host receipt](../../../../.foundry/go-rewrite/run-log.md#L971) · [Rollout commands](../plan.md#L251)

## Paired test results and mutations

**Confirmed live.** I reviewed the specified diff through `e08b754e`. The pair runs the client from `e04a96a6` and the server from `dd60a256`. I built the Go race-test binary with `go test -race -c` and ran it against disposable PostgreSQL 17 inside the sandbox. A private mount namespace and restrictive file-creation mask gave the unchanged client the trusted directory chain it requires. The Docker-backed command `deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 25m ./src/linktest/...` and its verbose history-only variant remain host runs. The native run exercised the same test package and selectors. [Paired commands](../plan.md#L203) · [Client parent checks](../../../../src/client/internal/state/folder.go#L157)

**Confirmed live.** Both focused families ran with `-test.run '^TestServerAuthorityOnHistory'`, exited zero, printed `PASS`, and passed all eleven leaf cases with zero skips. The unfiltered run included the revision 1 refusal, receipt replay, pending-run, waiting-replay and required-payload corruption checks. It exited zero and printed `PASS` after 23 top-level passes and 64 passing subtests, with zero failures, skips or race warnings. `go vet ./src/linktest/...` and the requested diff's whitespace check exited zero. [Acceptance rows](../plan.md#L147)

All ten writer-named mutations below built as race-test binaries in the same scratch tree. Each targeted run exited one. The results distinguish the staged-result and pending-run refusals.

| Check | What the unchanged test observes | What the writer's mutation printed |
|---|---|---|
| H1 | The stopped file has the exact adopted next number and an empty retained suffix before an append. A second restore sends acknowledged fresh Facts and HarnessesFound from the next number on the same Online machine. | Keeping adoption in memory failed at the stopped-file check with “The stopped history did not durably adopt the mark before its first append.” |
| H2 | Deleting only the history file preserves both enrollment files. Hello has zero bounds, Welcome keeps the prior mark, and the client creates a new acknowledged history and returns Online. | Requiring an existing store timed out waiting for the client without the file to connect. |
| H3 | The first handed scan is settled as `history_restored` and goes undelivered on the observed later streams. The unhanded scan retains its identity, sequence and first attempt and finishes. The watch closure timing has the gap above. | Excluding scans from settlement timed out waiting for the original terminal row. |
| H4 | The original restart is handed and result-free on the server after the keyed drop. It fails once, stays off the recovery leg, and a separate scan finishes before a clean stop. | Excluding restarts from settlement timed out waiting for the original terminal row. The recovered client exited 75 where zero was required. |
| H5 | The staged scan settles as `done`. The first keyed folder operation fails and its caller returns early. The original queued folder operation is the only one to save a repository. | Removing `history_restored` from Projects settlement failed at “The first Add did not return before its ordinary wait limit.” |
| H6 | With retained reports 11 through 13 and Welcome at 11, only 12 and 13 cross upstream before release. The keyed database audit sees the effects in order. | Starting from the retained last number timed out waiting for acknowledgment through 13. |
| H7 | The client announces its retained floor minus one as the acknowledged number. Welcome and the committed database match it before any report crosses upstream. Both fresh report kinds then bring the machine Online. | Keeping the older mark failed the pre-report admission check. |
| H8 | Reset and the single watch entry are observed before cutting Welcome. The queued scan waits for the first frame, and the retry preserves the failure and its timestamp. Both ordinary and pending SetState variants run. | Removing the fence failed both variants at the durable handoff check while the first Welcome was withheld. |
| H13, WaitingResult | A staged result is the only earlier number above the mark. Both admissions succeed and the original staged outcome settles with an empty failure list. | Restoring the staged-watermark refusal closed the first restored leg without a Welcome. |
| H13, PendingRun | The earlier pending replay boundary is the only earlier number above the mark. The restored run is ready at its own boundary, and the handed scan fails without redelivery. | Restoring the pending-boundary refusal closed the first restored leg without a Welcome. |

**Confirmed live.** Additional mutations also exited one. Suppressing fresh reports after adoption failed H1. Marking the unhanded scan or folder look timed out during reset failed H3 and H5 when the expected original command never arrived. Deferring settlement to redial, duplicating the failed watch entry, and changing its terminal timestamp each failed H8 with pending SetState. [Mutation requirements](../plan.md#L190)

**Grade.** 8 out of 10.
