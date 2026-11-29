# SHIP

The machine removal does what item 7 says, but no database test could run in my sandbox, so every behavioral claim below comes from reading and from the build, not from a live pass.

## post-item-7 1, MINOR. The plan's sentence about the two application assertions is met by the code, and is not yet met as a landing.

The plan says the two removal assertions in `src/server/internal/app/projects_test.go` land with this producer, and that both cases then see the already open repository stream return the fixed `aborted` response before a replacement snapshot. By reading, the code produces that behavior. Removal records exactly one global saved `repositories` reference at `refresh` and no per-repository reference. Shared Watch treats a global saved row whose key equals `RefreshKey` as a refresh, and the repository watch sets that key. The old assertions in `testProjectAppAttachmentAndRemoval` expect a saved frame for the surviving repository and then a removed frame, and `testProjectAppQueuedSave` expects a second removed frame. Those frames no longer exist, so both cases are red, which is the known state. The case `QueuedSaveAfterRemoval` still receives its removed frame at the queued position, because the queued save loads a repository that is already deleted, and then the refresh row aborts the stream. That matches the plan's "keep the queued save at its original feed position". [Plan](../plan.md#L351) · [Removal](../../../../src/server/internal/projects/removal.go#L47) · [Refresh recognition](../../../../src/server/internal/watch/watch.go#L126) · [Old assertions](../../../../src/server/internal/app/projects_test.go#L854)

Failure scenario: the commit message says the two assertions follow in their own change, while the plan says they land with item 7. Until the test writer's change lands, the base branch has two red application cases. Nothing is wrong in the code. Fix: land the amended assertions before the joint candidate runs the composition selector, and make them require `aborted` and then the replacement snapshot with the surviving collection.

## post-item-7 2, MINOR. Two properties of the removal write are not pinned by any frozen assertion.

The first property is that the refresh goes through `RecordOnce`. Every frozen test also passes with `Record`, because no other hook of the same write records `repositories` at `refresh`. A later Projects hook that publishes the same global reference in the same write would then double-count or fail on the feed bound without a test saying so. The second property is that a closed non-creation operation (`inspect` or `add`) is left unstamped. The `CASE` stamps only `create`, as the plan asks, but a mutation that stamps every kind passes all tests. Both are harmless today. Tie: seam 7, `plan` item 7. Fix: add one case where a second hook in the same Link write records the same reference, and either assert that unstamped state for `inspect` and `add` rows or accept it explicitly in the plan.

## Grade

9/10 for `src/server/internal/projects/removal.go` at `8bf00b93`, on `sprint-0`. The task is `postbuild-go-s5-server-projects-item-7`, nonce `e14c10`. [Assignment](../../../../.foundry/go-rewrite/tasks/postbuild-go-s5-server-projects-item-7.md)

## Post-build scenarios

- By reading, the plan and the pre-build findings register mark nothing `UNREVIEWED FIX` for item 7. The only post-build scenario that belongs to this item is A21, open watches and an outstanding creation during removal. The assembled composition and Stack Checks halves of that row belong to other owners.
- A21 server half, by reading: removal closes this machine's `open` and `unknown` operations as `failed` with `machine_removed`, clears the deferred marker, and uses `COALESCE(retention_started_at, clock_timestamp())` for creations, so an earlier first terminal time is preserved and an absent one is stamped from the database clock. Resolved and refused rows are untouched by the `state IN ('open','unknown')` filter. Repository rows are locked in ascending order before the folders are deleted. The orphan delete skips any repository with a surviving folder or a project, and the `ON DELETE RESTRICT` key on `projects.repository_id` would turn a missing guard into a refused removal rather than a lost project. One `RecordOnce` follows, so the write holds the Projects share of the five-reference bound. The test fixture's `clock_timestamp()` override is found through the search path, so a mutation to `now()` would fail the exact-stamp assertions.
- The task's note about the commit range: `14ca4e6e` also contained unfinished Agents and Link files, which `8bf00b93` removed. I reviewed `removal.go` alone, as the orchestrator's correction says, and read nothing else for findings.

## PostgreSQL and build results

No PostgreSQL server exists in this sandbox. `/usr/lib/postgresql` holds client tools only, `LGTM_TEST_POSTGRES` is unset, and I did not start Docker because that runs outside the sandbox. So I could not run any of the following. The orchestrator runs them on the host:

```sh
deploy/test/with-postgres.sh -- go test -json -count=1 ./src/server/internal/projects -run '^Test(SprintFiveProjectRemoval|ProjectMachineRemoval|ProjectConcurrentOrphanRemoval|ProjectAttachAgainstRemoval|RepositoryWatchRemovalRefresh|ProjectWatchExplicitRefresh)$'
deploy/test/with-postgres.sh -- go test -race -count=1 ./src/server/internal/projects ./src/server/internal/api ./src/server/internal/app ./src/linktest
```

| Command | Observed result |
|---|---|
| `go build ./src/server/...` | Exit zero with no output. |
| `go vet ./src/server/internal/projects/` | No output. |
| The removal selector without a database | The test binary compiles, and every case is reported as `SKIP`, so it gives no database evidence. |

## Mutations

I could not run the mutations that the plan names, because every removal test needs the database. By reading, each fails:

- Removing the project guard makes the repository delete violate the restricting key, so removal returns an error and `HeldProject` fails at `requireRemovalSuccess`.
- Restoring the per-repository references gives 254 plus the Machines and Agents references, over the 256 bound, so `LargeMembership` and `FeedBudget254` fail.
- Dropping the ascending order is caught by `AscendingRepositoryLocks`.
- Using `now()` for the stamp is caught by the exact-stamp assertions of `CreationOperations`.

## Other notes

- Early in the review I ran `git checkout --detach 8bf00b93` in the shared checkout to look at the corrected commit. That was outside my read-only brief. The branch already pointed at that commit, so only the head detached. I ran `git checkout sprint-0` at once and confirmed that the branch, the commit and the working tree are as they were. I made no scratch folders, so there is nothing to remove.
