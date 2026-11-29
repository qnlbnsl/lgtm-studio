# SHIP

The frozen project-watch tests pass when a save returns the newest project instead of the project named by the feed.

## post-item-8 1, MINOR. The tests miss saves to older projects.

Item 8 requires each save to carry the complete current record for its feed key. By reading, the delivered loader uses that key in its query. The ordered-snapshot fixture seeds two older projects, then exercises live saves only for the project it just created. The concurrent-snapshot fixture has one project. [Plan](../plan.md#L331) · [Project loader](../../../../src/server/internal/projects/project_watch.go#L57) · [Live saves](../../../../src/server/internal/projects/project_watch_test.go#L156) · [Concurrent snapshot](../../../../src/server/internal/projects/project_watch_test.go#L195)

Confirmed live, an independent scratch mutation made the loader return the greatest project identifier for every nonempty feed key. All 13 focused tests and subtests still passed. With that implementation, a branch report for an older project would send the newer project's record at the older project's feed position and leave the older branch stale in the browser. Extend the ordered-snapshot case to save one of the earlier projects after the new project has appeared. Require the complete older project and the position of its committed save. [Position and record assertion](../../../../src/server/internal/projects/project_watch_test.go#L76)

## Grade

9/10 for the five files at `fae73248` in the assigned range from `3d49c615`. The task is `postbuild-go-s5-server-projects-item-8`, nonce `e9102e`. [Assignment](../../../../.foundry/go-rewrite/tasks/postbuild-go-s5-server-projects-item-8.md)

## Post-build scenarios

- By reading, the plan and its latest pre-build findings register contain zero entries marked `UNREVIEWED FIX` for item 8. The builder records the live machine-removal assertion as deferred to item 7. [Pre-build findings register](round-1-findings.md#L59) · [Builder handoff](../../../../.foundry/go-rewrite/results/s5-projects-8-build.md#L74)
- Confirmed live, project snapshots sent an explicit empty list at the current position, retained the original goal and historical identifiers, and reflected the same database view as the feed position during a competing commit. The open stream then sent the complete created project and its reported branch at their committed positions. [Plan criteria](../plan.md#L323) · [Project watch tests](../../../../src/server/internal/projects/project_watch_test.go#L112)
- Confirmed live for seam 7 and the item 8 consumer portion of A21, each seeded refresh ended the original stream with `aborted` and “The watch fell behind and must be reopened.” Each replacement stream saw the state committed with its refresh. Ordinary repository attachment and reuse still loaded the complete repository. The pinned tree leaves the machine-removal refresh producer and the combined two-watch assertion to item 7. [Seam 7](../../../epics/go-rewrite/sprint-5-seams.md#L21) · [Repository refresh and reuse](../../../../src/server/internal/projects/watch_changes_test.go#L115) · [Removal proof](../plan.md#L337)
- Confirmed live, opening without a verifier returned the fixed sign-in refusal. Expiry after a snapshot took precedence over a later save or refresh, and lag canceled a held send and produced the fixed abort. By reading, shared Watch closes its subscription and joins its authorization goroutine. The project snapshot collector closes its rows, and the service maps database failures to fixed public text. The normal-router project request and origin proofs belong to composition. The real client and deployed browser portions of A1, A15, A21 and A22 remain with the paired stack and owner. [Session tests](../../../../src/server/internal/projects/project_watch_test.go#L276) · [Shared watch cleanup](../../../../src/server/internal/watch/watch.go#L72) · [Snapshot reader](../../../../src/server/internal/projects/project_watch.go#L47) · [Error mapping](../../../../src/server/internal/projects/watch.go#L137) · [Post-build plan](../plan.md#L369)

## PostgreSQL and build results

I ran the Go commands against the pinned archive using the plan's `LGTM_TEST_POSTGRES` option and PostgreSQL 17.12 on a private Unix socket inside the sandbox. The two frozen test checksums matched before and after the experiments.

| Command | Observed result |
|---|---|
| `go build ./src/server/...` | Exit zero with no output. |
| Projects workstream selector at [plan line 365](../plan.md#L365) | `ok` for `src/server/internal/projects` in `9.681s`. All 26 available cases passed with zero skips. The later `TestSprintFiveProjectRemoval` and `TestRepositoryWatchRemovalRefresh` were absent at the pinned commit. |
| Focused selector `^Test(WatchProjects(SnapshotAndChanges\|Session)\|ProjectWatch(Attachment\|ExplicitRefresh))$` | `ok` for `src/server/internal/projects` in `7.072s`. All 13 cases passed with zero skips. |
| The same focused selector with `-race` after restoring the files | `ok` for `src/server/internal/projects` in `34.664s`. All 13 cases passed with zero skips. |
| Existing repository snapshot, session, lag and seeded removal cases | `ok` for `src/server/internal/projects` in `6.118s`. All 16 cases passed with zero skips. |
| Composition selector at [plan line 365](../plan.md#L365) | `ok` for `src/server/internal/app` in `52.661s`. The 25 available startup and repository-watch cases passed with zero skips. The four new composition tests, including `TestWatchProjectsProtectedDecode`, were absent at the pinned commit. |

## Independent mutations

Each mutation ran against the same frozen tests in the scratch copy. The three mutations required by the plan each exited 1. The files were restored between runs. [Mutation requirement](../plan.md#L339)

| Change | Result |
|---|---|
| Clear only the project refresh key. | `TestWatchProjectsSnapshotAndChanges/Refresh` saw a data frame instead of an abort. The package printed `FAIL` in `0.706s`. [Assertion](../../../../src/server/internal/projects/project_watch_test.go#L270) |
| Clear only the repository refresh key. | `TestProjectWatchExplicitRefresh` saw a data frame instead of an abort. The package printed `FAIL` in `0.730s`. [Assertion](../../../../src/server/internal/projects/watch_changes_test.go#L128) |
| Remove shared Watch's per-change authorization. | `ExpiredBeforeSave` saw a data frame after expiry. `ExpiredBeforeRefresh` got `aborted` where it required `unauthenticated`. The package printed `FAIL` in `1.355s`. [Assertions](../../../../src/server/internal/projects/project_watch_test.go#L308) |
| Return the newest project for every keyed project save. | The focused gate printed `ok` in `7.039s`. All 13 cases passed with zero skips. |

## Host verification

The plan assigns these commands to the orchestrator. The first uses the paired program state root. The second waits for revision 3 cutover and the reviewed `LGTM_LINK_BASE`. I ran the sandbox checks above. [Host commands](../plan.md#L367)

```sh
deploy/test/with-postgres.sh -- go test -race -count=1 ./src/server/internal/projects ./src/server/internal/api ./src/server/internal/app ./src/linktest
deploy/test/with-postgres.sh -- bash scripts/check-go.sh
```
