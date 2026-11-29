# SHIP

The frozen tests pass when Link ignores an error from a covered settlement after applying fresh inventory.

## Findings

### post-item-5 1 · MINOR · plan

The tests cover an inventory hook failure and an abort at the before-commit seam. Both errors occur before the mark advances. The covered-result case exercises a successful settlement only. Confirmed live, adding `&& !fresh` to the settlement error check left all five frozen tests green. A temporary probe made the covered settlement return a domain error after observing the open bit and the new mark. The reviewed commit rolled back the hooks, bit, mark and wake, preserved the staged result and committed on retry. The mutation reported `Mark:1 Applied:true` and returned no error. [Rollback cases](../../../../src/server/internal/link/sprint_five_inventory_test.go#L378) · [Covered-result control](../../../../src/server/internal/link/sprint_five_inventory_test.go#L244) · [Error return](../../../../src/server/internal/link/inbox.go#L100) · [November 28 decision 14](../decisions.md#L18)

A staged prompt could be marked terminal and the inventory acknowledged even though the owner rejected the settlement. Add a covered settlement that fails once after both hooks. Require the mark, bit, owner effects and wake to roll back, the command to stay staged and the retry to apply the same event once.

### post-item-5 2 · MINOR · plan

The positive inventory fixture generates agent and start identifiers in the same order. Confirmed live, an extra requirement for ascending agent identifiers passed all five frozen tests. A temporary probe reversed only the agent identifiers of a valid two-entry inventory. The reviewed commit applied it, and the mutation consumed it with zero callbacks and the bit closed. [Fixture identifiers](../../../../src/server/internal/link/sprint_five_inventory_test.go#L30) · [Validation](../../../../src/server/internal/link/agent_readiness.go#L75) · [Inventory contract](../../../../src/contracts/proto/lgtm/link/v1/agents.proto#L30)

A client can send a valid snapshot with ascending start identifiers and descending agent identifiers. Such a client would stay unable to store starts under the mutation. Add a positive fixture whose two identifier orders differ and require both hooks to receive the original order.

## Grade

9 out of 10 for item 5 at `a9220195` on `sprint-0`. Task `postbuild-go-s5-server-link-item-5`, nonce `57bf2d`.

## The feed bound and its post-build checks

By reading, “Publication bound in a machine write” is the applicable unreviewed mechanism. The register records the decision to select refresh before owner effects. Item 5 adds fresh inventory to that selection. The same context reaches both inventory hooks and the normal settlements covered by the event. [Register](round-1-findings.md#L12) · [Plan](../plan.md#L358) · [Seam 7](../../../epics/go-rewrite/sprint-5-seams.md#L21) · [Selection and propagation](../../../../src/server/internal/link/inbox.go#L78)

Confirmed live, the focused PostgreSQL run passed both feed cases. The fixture observed all 64 unknown holds, 64 missing leads and ten deferred effects, with 257 staged results in the backlog case. The assertions require five global owner refreshes, one Machines reference, one outbox wake and a single mark advance after retry. [Fixture and assertions](../../../../src/server/internal/link/sprint_five_inventory_test.go#L871)

| Independent mutation | Confirmed live result |
|---|---|
| Change the inbox condition to `if len(commands) >= 2 \|\| promotion.RunID != ""` and leave the fresh inventory route in place. | Exit 1. `TestSprintFiveInventoryFeedBudget/InventoryAlone` failed at line 922 with “The combined inventory write did not commit within the feed budget.” `CoveredBacklog` passed because it still selected refresh through its result count. The package printed `FAIL` at 11.218 seconds. |
| Force the inventory owner fixture to use itemized publication by replacing `if UseFeedRefresh(ctx)` with `if false` in `recordInventoryBudgetEffect`. | Exit 1. Both `InventoryAlone` and `CoveredBacklog` failed at line 922. They also failed at line 905 because publication exhausted the budget before the deliberate abort. The package printed `FAIL` at 27.581 seconds. |

The composed case with an unknown hold, a missing live lead, deferred creation, reopened watches and the known-done control remains for the joint candidate. The archive has the owner methods, but startup registers the revision 2 Projects routes without either inventory participant. A test listing found no paired snapshot, held-start or history-effects test in the archive. The item 7 composed feed and wiring cases also yielded no tests. [Post-build checks](../plan.md#L394) · [Item 7](../plan.md#L180) · [Startup registration](../../../../src/server/internal/app/start.go#L232) · [Registered Projects routes](../../../../src/server/internal/app/projects_hooks.go#L12)

The sandbox ran local lost-Welcome, replacement and exact-cleanup cases. The real-client H8 lost-Welcome control stopped at enrollment with `state_open_failed`. The sandbox root belongs to user 65534 and the client runs as user 1000. Its state-folder check accepts only ancestors owned by the client user or user 0. The joint host run still needs the stage-only reset and restart, both keyed creation commit orders, and paused teardown with the real owners. [Paired enrollment](../../../../src/linktest/sprint_four_history_commands_test.go#L573) · [Client state-folder check](../../../../src/client/internal/state/folder.go#L154) · [Stack cases](../../../plans/go-s5-stack-checks/plan.md#L259)

## The builder's six choices

| Choice | Judgment and evidence |
|---|---|
| Open the bit after Agents and Projects. | Accept. Both hooks finish before Link sets the bit and records the wake in their transaction. The Projects hook sees it closed. The fault seam runs after inventory handling and before the mark update. A covered settlement sees the open bit and new mark inside the transaction. The isolated probe confirmed that its error rolls back the entire write. [Inventory write](../../../../src/server/internal/link/agent_readiness.go#L97) · [Mark and settlement](../../../../src/server/internal/link/inbox.go#L83) |
| Advance the mark after the hooks. | Accept. Inventory callbacks see the previous mark. Covered normal results see the new mark and settle after the report effects. This matches the report-before-result rule and the frozen callback journal. [Ordering test](../../../../src/server/internal/link/sprint_five_inventory_test.go#L231) · [November 28 decision 14](../decisions.md#L18) |
| Promote the run before fresh hooks when due. | Accept. A valid Hello places the run boundary at or below its last event, which is at or below the saved cutoff. Normal admitted replay therefore promotes by the cutoff. The safeguard orders any selected promotion before inventory and clears its local value to avoid calling it twice. The ordering test observed promotion at the cutoff and both hooks on the following event. [Hello validation](../../../../src/server/internal/link/admission.go#L30) · [Promotion](../../../../src/server/internal/link/inbox.go#L83) |
| Return `ErrUnknownMachine` for an absent machine. | Accept. The result matches the existing outbox error. Projects locks the machine before asking for readiness. [Readiness](../../../../src/server/internal/link/agent_readiness.go#L24) · [Outbox check](../../../../src/server/internal/link/outbox.go#L46) · [Projects lock](../../../../src/server/internal/projects/create_project.go#L133) |
| Move the readiness sentinel and remove its compile stub. | Accept. The exported sentinel and its fixed text match the base. The package and its callers compiled. [Sentinel](../../../../src/server/internal/link/agent_readiness.go#L15) |
| Use the existing registrations through two private helpers. | Accept. Dispatch preserves registration order and propagates errors. Registration already rejects a second cleanup provider. Item 9 owns requiring both participants and sealing the complete revision 3 registration. [Registration](../../../../src/server/internal/link/parts.go#L100) · [Helpers](../../../../src/server/internal/link/parts.go#L178) · [Item 9](../plan.md#L196) |

By reading, admission records the larger of the Hello and Welcome numbers, and replacement clears both flags. The insert gets the closed defaults from the schema. The inbox checks current stream, contiguity, approval, size, canonical identifiers, uniqueness and start order. The locked enqueue rechecks approval, the bit on the exact live welcomed handle and the cleanup provider before allocating a command identifier. These paths match the item 5 rows for storage and owned reconciliation. [Admission](../../../../src/server/internal/link/presence.go#L101) · [Schema](../../../../src/server/internal/link/migrations/0004_link_revision_three.sql#L1) · [Inbox](../../../../src/server/internal/link/inbox.go#L37) · [Readiness](../../../../src/server/internal/link/agent_readiness.go#L24) · [Outbox](../../../../src/server/internal/link/outbox.go#L52) · [Done when](../plan.md#L220)

## Test commands and observed output

The commands ran with disposable PostgreSQL, a writable Go cache and `GOFLAGS=-buildvcs=false` in one archive of the reviewed commit. Go overlays supplied independent scratch mutations and probes. The frozen digest matched the base, the candidate and the frozen manifest.

```sh
item5='^TestSprintFive(InventoryCommit|DisconnectedReadiness|DeferredEffectsAtFreshInventory|RestoredServerStartGate|InventoryFeedBudget)$'
deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 25m -v ./src/server/internal/link -run "$item5"
deploy/test/with-postgres.sh -- go test ./src/server/internal/link ./src/server/servertest -count=1 -v -run 'TestSprintFive|TestServerLinkRevisionThree|TestRevisionThreeProofAndRunAdmission|TestResetWaitsForFirstClientFrame'
deploy/test/with-postgres.sh -- go test -race -count=2 -v ./src/server/internal/link/... ./src/server/servertest
watch='^TestWatchClientsDismissesRestoredRequestsOnRetryAndRemoval$/^signed_retry_and_removal$'
deploy/test/with-postgres.sh -- go test -race -count=8 -timeout 5m -v ./src/server/internal/link -run "$watch"
deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 20m -v ./src/linktest -run '^TestServerAuthorityOnHistoryCommands$/^H8$/^LostWelcome$'
```

- The focused race run exited 0. All five groups and their subtests passed. The Link package printed `ok` at 20.603 seconds. Restoring the six base file changes through an overlay made all five groups fail on assertions at 19.380 seconds.
- The combined plan selectors exited 0. Link printed `ok` at 84.070 seconds, including the existing `TestResetWaitsForFirstClientFrame` control. The server fixture printed `[no tests to run]` for those selectors.
- The two-pass regression exited 1. All 136 Link tests reported a result in the first pass. The older restored-request watch case recorded one unexpected feed reference in each pass at lines 355 and 318. Go then hit its ten-minute package limit during the second pass. The server fixture passed both counts and printed `ok` at 145.071 seconds. The isolated watch rerun passed eight of eight on the candidate. The same command with the base overlay reproduced both assertions and failed three of eight. [Watch assertions](../../../../src/server/internal/link/failed_requests_test.go#L318)
- The paired H8 control exited 1 at enrollment after 5.077 seconds. The plan's full paired command `deploy/test/with-postgres.sh -- go test -race -count=2 -v ./src/linktest` remains a host run. The host also owns `deploy/test/with-postgres.sh -- bash scripts/check-go.sh` with the landed `LGTM_LINK_BASE` and `deploy/test/checks-s5.sh --cutover <candidate-commit>`. The composed fixture command is `deploy/test/with-postgres.sh -- go test -count=1 -v ./src/server/servertest -run '^TestServerLinkRevisionThree(Wiring|FeedBudget)$'`. [Joint gate](../plan.md#L57)
- The compile selectors, two shape tests and `go vet ./src/server/internal/link` passed. The formatting, diff whitespace and pinned Node.js 26.13.0 privacy checks printed no diagnostics.

### The six named readiness mutations

Each mutation used the focused race command with its own Go overlay and the listed test or subtest. Each exited 1 on the recorded assertion.

| Mutation | Confirmed live failure in the frozen inventory test |
|---|---|
| Accept the Hello cutoff using `>=`. | `InventoryCommit/HelloCutoffAndOrdering` called Agents and Projects on retained inventory at line 240. |
| Save Hello alone as the cutoff. | `InventoryCommit/WelcomeCutoff` read 1 instead of 3 at line 282. |
| Keep the previous inventory bit on replacement. | `DisconnectedReadiness` read a true bit on the successor at line 548. |
| Open the bit in a separate transaction before the hooks. | `InventoryCommit/HookRollback` found it open inside Projects at line 412 and from the observer at line 419. |
| Omit the exact live-handle check. | `DisconnectedReadiness` found the locked gate open after the handle ended at line 544. |
| Bypass the cleanup provider. | `RestoredServerStartGate/Done` found the gate open with unresolved cleanup at line 797 and observed the forbidden enqueue at line 799. |
