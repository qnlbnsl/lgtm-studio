# SHIP

The deferred settlement, the feed refresh marker and the history reset do what the plan's item 4 says, and every mutation the plan names, plus about twenty more, was caught by the frozen tests, with one exception that is a test gap and not a defect.

Top finding: no test fixes the settlement order of covered results by watermark and then sequence, so a query ordered by sequence alone passes every test (post-item-4 1).

## Findings

### post-item-4 1 · MINOR · plan

The order of covered results is promised as "watermark, then sequence" but no test tells the two orders apart. The plan says "Read the covered result set once under the machine lock and keep its original order", and `readCoveredResults` orders by `staged_event_number, seq` at [inbox.go:109](../../../../src/server/internal/link/inbox.go#L109). Confirmed live in a scratch copy of commit 4f3d8406: changing that clause to `ORDER BY seq` left all five item 4 tests and `TestCommandHandoffSurvivesReassignment` green, while reversing the clause or the handed-over order failed `TestSprintFiveCoveredResultsFeedBudget` and `TestSprintFiveHistoryResetSettlements`. The raised-mark case creates the later command first, but its covered results apparently share one watermark or follow their sequence, so the watermark term never decides the order. Failure scenario: a raise that covers a prompt staged at event 7 and a cancellation of the same turn staged at event 5, enqueued in the opposite order, would reach the owner as prompt then cancellation, and the owner would apply the cancellation to the wrong turn state. Fix: in `TestSprintFiveHistoryRaisedMark`, stage two covered results with watermarks in the opposite order of their sequence, and require the effect log to follow the watermark. [Order clause](../../../../src/server/internal/link/inbox.go#L109) [Raised-mark order assertion](../../../../src/server/internal/link/sprint_five_history_test.go#L329)

### post-item-4 2 · MINOR · plan

The publication bound is proved only with database doubles, and the composed proof does not exist yet. The plan marks the "Publication bound in a machine write" paragraph `UNREVIEWED MECHANISM` and its post-build check asks for the real application with a held start, a stored lead absent from inventory and a deferred creation. `TestServerLinkRevisionThreeFeedBudget` is named in the plan's "Done when" row but exists in no file, as `grep FeedBudget` shows only the Link fixtures, one projects removal test and the item 5 inventory test. The real owners already read the marker ([agents/reports.go:86](../../../../src/server/internal/agents/reports.go#L86), [projects/reports.go:215](../../../../src/server/internal/projects/reports.go#L215)) and both settlement owners read the defer flag ([agents/settlement.go:51](../../../../src/server/internal/agents/settlement.go#L51), [projects/repository_settlement.go:22](../../../../src/server/internal/projects/repository_settlement.go#L22)), so the composed test can be written now. Failure scenario: one covered result plus a report in the same event stays itemized (the marker needs two covered results or a promotion), and with the real owners that event could exceed the five-reference ordinary budget in a way the doubles cannot show. Fix: item 7 writes the composed test with both real owners, including one covered result and a report in one event, and asserts at most five owner references. [Plan text](../plan.md#L358) [Selection](../../../../src/server/internal/link/inbox.go#L76)

### post-item-4 3 · MINOR · plan

Item 4 selects the marker for admission, removal, timeout batches, a promotion and two covered results, but not for a fresh inventory, which the plan's paragraph lists among the inbox cases. The builder's result file says item 5 owns recognizing accepted fresh inventory and will use this same marker ([s5-link-4-build.md](../../../../.foundry/go-rewrite/results/s5-link-4-build.md)), so this is not a difference of item 4. It is recorded so that item 5 and its review check it: nothing in item 4's tests fails if the inventory event is left itemized. `TestSprintFiveInventoryFeedBudget` (item 5, in an untracked file at the time of this review) is the test that must fail on that mutation. [Plan text](../plan.md#L358) [Inbox selection](../../../../src/server/internal/link/inbox.go#L76)

## Grade

**Grade 9 out of 10.**

## Plan and post-build checks

By reading, the one place of item 4 that the plan marks `UNREVIEWED` is the publication bound. The scenario "real application with an unknown held start, a stored lead absent from inventory and deferred creation" cannot run now: it needs the composed server fixture of item 7 and the inventory path of item 5, which are not in the commit. I did not run it, and finding 2 says what must exist before the orchestrator can. The other post-build scenarios belong to items 3, 5 and 6.

By reading, the code does what the "Done when" rows say. A raise settles `staged_event_number <= mark` with the stage's own outcome and watermark and the repair cause ([history_admission.go:14](../../../../src/server/internal/link/history_admission.go#L14)). A reset first settles the remaining stages and then fails only handed-over ordinary commands as `history_restored` with a nil watermark, leaving never-handed-over commands and `set_state` pending ([history_admission.go:34](../../../../src/server/internal/link/history_admission.go#L34)). The flag is true only for the four named kinds and only under the repair cause ([outbox_result.go:103](../../../../src/server/internal/link/outbox_result.go#L103)); `StopAgent`, `DescribeHarness`, normal results, replay, timeouts and removal pass false. The marker is a private context value, selected in `BecomeCurrent`, `Forget`, the timeout batch and the inbox, and passed to the report, settlement and promotion callbacks alike. No log line, error text or file permission changed, and no secret path is touched.

## Tests and mutations

All mutations were applied one at a time to a scratch copy of the files at commit 4f3d8406, run against disposable PostgreSQL through `deploy/test/with-postgres.sh`, and the scratch folders were removed afterwards. The frozen test file is unchanged.

| Mutation | Result |
|---|---|
| Add `StopAgent` to the deferred kinds | Caught by `TestSprintFiveHistoryRaisedMark` and `TestSprintFiveSettlementDeferMatrix`. |
| Set the flag on every settlement; on the ordinary result path; on the ordinary inbox settlement | Each caught by the matrix and the raised-mark test. |
| Omit the flag in the reset of unknown commands, in the raise, in the reset of stages, or in both | Each caught by the reset or raised-mark test and the matrix. |
| Raise settles all stages instead of the covered ones | Caught by `TestSprintFiveHistoryRaisedMark`. |
| A staged outcome overwritten at settlement | Caught by `TestSprintFiveHistoryResetSettlements`. |
| Never select the marker in the inbox; leave out promotion; threshold three instead of two | Caught by the matrix and `TestSprintFiveCoveredResultsFeedBudget` (the three cases). |
| Drop the marker in the sweep, in removal or in admission | Each caught by the matrix or the reset test. |
| Marker always on in the inbox, in `AcceptResult`, or `UseFeedRefresh` always true | Each caught (ordinary events must stay itemized). |
| Report or promotion callbacks do not receive the marker | Each caught by the feed budget test. |
| Reverse the covered order; reverse the handed-over order | Both caught. |
| Order covered results by sequence only | **Survived**, finding 1. |
| Plan's named mutation: reset the handoff marker on reassignment in `outbox_claim.go` | `TestCommandHandoffSurvivesReassignment/StickyAcrossReplacement` failed at `history_handoff_test.go:88`. |

## Commands and observed output

All ran on commit 4f3d8406 files with Go and disposable PostgreSQL 16.16 from the repository wrapper.

| Command | Observed output |
|---|---|
| `go build ./...` and `go vet ./internal/link/` in `src/server` | No output, exit 0. |
| `go test ./internal/link -count=1 -v -run 'TestSprintFiveHistory\|TestSprintFiveSettlementDeferMatrix\|TestSprintFiveCoveredResultsFeedBudget\|TestCommandHandoffSurvivesReassignment'` | `PASS`, `ok ... 17.356s`, all matrix subtests and all four feed-budget cases passing, including the 257-result backlog. |
| `go test ./internal/link/... -count=1 -timeout 25m` | `ok github.com/qnlbnsl/lgtm-studio/src/server/internal/link 372.318s`. |
| `go test ./internal/link -count=3 -run TestWatchClientsDismissesRestoredRequestsOnRetryAndRemoval` | `ok ... 8.165s`. The builder reported two failures in three runs of this test at lines 355 and 318 on the original archive; it passed here every time, so it looks intermittent and I did not find it caused by item 4. |

I did not run the paired real-client suite (`./src/linktest/...`), which the builder reports fails at enrollment in its sandbox, nor the whole-tree gate. The orchestrator runs those on the host. During the review another team added an untracked `sprint_five_inventory_test.go` and changed `agent_starts_not_ready_stub.go` in the shared folder; I excluded both from my copies, and they are not part of this report.
