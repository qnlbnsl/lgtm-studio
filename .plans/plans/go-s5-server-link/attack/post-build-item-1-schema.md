# SHIP

The frozen schema tests miss a constraint that would reject a valid staged `Prompt` result.

## post-item-1-schema 1 (MINOR, plan)

By reading, the schema test inserts each new action and uses only `scan_harnesses` and `set_state` to probe command constraints. It never attempts to stage a valid result for one of the six new actions. The plan requires a result to wait durably when its last event number is ahead of the server’s mark. [Action inserts](../../../../src/server/internal/link/migration_v3_test.go#L61) · [Constraint probes](../../../../src/server/internal/link/migration_v3_test.go#L84) · [Result ordering](../plan.md#L136)

Confirmed live, all six focused tests passed when a scratch migration added a check allowing staged results only for the four revision 2 actions. In a separate PostgreSQL transaction, a dispatched `prompt` with an assigned stream tried to stage `done` while waiting for event 42. The added check rejected the update with PostgreSQL error code `23514`. Migration 0004 as reviewed stored `prompt | done | 42`. If that restriction entered the schema, the server could store and send a prompt but could not durably hold its early result for settlement after replay. [Staging rule](../../../../src/server/internal/link/migrations/0003_link_revision_two.sql#L28) · [Reviewed migration](../../../../src/server/internal/link/migrations/0004_link_revision_three.sql#L9)

Add a positive case that stages a result with a future event number for each new action and reads back the outcome and event number. Keep the missing-watermark case as the negative control.

## Schema scope and post-build checks

By reading, item 1 and the latest findings register contain no unreviewed fix for this schema slice. The item 1 patch in the register concerns signed refusal. The ruling of November 28, 2026 assigns the active revision change and its admission tests to wave 9. The five post-build scenarios require runtime behavior from later items. The current revision 2 `TestResetWaitsForFirstClientFrame` passed as a control for the lost-Welcome scenario. [Findings register](round-1-findings.md#L63) · [Wave ruling](../../../../.foundry/go-rewrite/run-log.md#L1037) · [Post-build scenarios](../plan.md#L394) · [Revision 2 control](../../../../src/server/internal/link/recovery_v2_test.go#L269)

By reading, the migration declares the required nonnegative signed 64-bit cutoff with default zero and all three required Boolean flags with default false. The ten action labels match the frozen contract. Migration 0004 replaces the action check and preserves the other command checks and migration files 0001 through 0003. The Store applies the statements and records the version under one startup transaction lock. The historical test pins its manifest through 0003. These declarations supply the schema named in the seam report for fresh inventory and the pending first-frame wait under H8. [Item 1](../plan.md#L96) · [Migration](../../../../src/server/internal/link/migrations/0004_link_revision_three.sql#L1) · [Action contract](../../../../src/contracts/proto/lgtm/link/v1/commands.proto#L93) · [Store transaction](../../../../src/server/internal/store/migrate.go#L36) · [Historical fixture](../../../../src/server/internal/link/migration_v2_test.go#L37) · [Schema seam](../../../epics/go-rewrite/sprint-5-seams.md#L67) · [History design](../../../../docs/specs/2026-11-28-server-authority-on-history-design.md#L165)

## Test output on the schema commit

Confirmed live on an archive of `8099d04e6608f7bb5f2196421b9f2a8f15bf2534` with Go 1.26.0 and disposable PostgreSQL 17.12 inside the sandbox. All six frozen test digests matched.

| Command | Result |
|---|---|
| `go test ./src/server/internal/link/... ./src/server/servertest -run '^$'` | Exit 0. Link and the server fixture compiled and printed `[no tests to run]`. |
| `go test ./src/server/internal/link ./src/server/servertest -count=1 -v -run 'TestSprintFive'` | Exit 0. `TestSprintFiveLinkSchema` passed with PostgreSQL. All ten labels, the unknown-label refusal, the cutoff bounds, the defaults and the five constraint cases ran. |
| `go test -count=1 -v ./src/server/internal/link ./src/server/servertest ./src/server/internal/app -run '^(TestSprintFiveLinkSchema\|TestLinkRevisionTwoMigration\|TestBecomeCurrent\|TestServerLinkRevisionTwoWiring\|TestServerCommandSweepLifecycle\|TestServerRestartsAfterInterruptedCommandMigration)$'` | Exit 0 with all six tests passing. The active assertions saw version 4 and the historical fixture saw version 3. |
| `go test ./src/server/internal/link ./src/server/servertest -count=1 -v -run 'TestResetWaitsForFirstClientFrame'` | Exit 0. The revision 2 history control passed. |
| `go test -race -count=2 -v ./src/server/internal/link/... ./src/server/servertest` | The Link package printed `ok` after 270.449 seconds. The first fixture run rejected the empty password file from my Unix socket setup. The same race command on `./src/server/servertest` with an authenticated loopback connection exited 0 and printed `ok` after 127.427 seconds. |
| `go test ./src/server/internal/link -count=1 -run '^TestSprintFiveLink.*Shape$'` | The package printed `[no tests to run]`. The action and report shape tests belong to items 2 and 3. |

Removing migration 0004 in scratch made `TestSprintFiveLinkSchema` exit 1. It reported the missing embedded file, schema version 3, missing columns and rejection of the six new labels. Omitting only `make_repository` made `TestSprintFiveLinkSchema/PostgreSQL/ActionLabels/make_repository` exit 1 at line 74 with `The fresh schema did not store the allowed action "make_repository".` Restoring the migration made that subtest pass. A broader optional run of the staging mutation hit a transient heartbeat failure. The affected folder settlement case passed three times each with the original migration and with the staging mutation. [Manifest assertion](../../../../src/server/internal/link/migration_v3_test.go#L14) · [Action assertion](../../../../src/server/internal/link/migration_v3_test.go#L69) · [Heartbeat assertion](../../../../src/server/internal/link/folders_v2_test.go#L276)

The real-client paired command `go test -race -count=1 -timeout 20m ./src/linktest/...` exited 1 with `state_open_failed`. The clean schema run without the race detector failed at the same point. Confirmed live, `TestOpenCreatesPrivateFolders` independently rejected the sandbox root as an unsafe parent. The sandbox reports its root owner as user identifier 65534, and the client accepts ancestors owned by its own user or by user identifier 0. The paired host command is `deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 20m ./src/linktest/...`. The whole-tree command `deploy/test/with-postgres.sh -- bash scripts/check-go.sh` and the private stack command `deploy/test/checks-s5.sh --cutover <candidate-commit>` belong to the wave 9 candidate. [Enrollment failure](../../../../src/client/internal/app/client.go#L50) · [Parent ownership rule](../../../../src/client/internal/state/folder.go#L154) · [Joint gate](../plan.md#L63)

## Grade

9 out of 10.
