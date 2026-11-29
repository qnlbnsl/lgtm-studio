# SHIP

The frozen tests accept a connectivity check that would reject a retry while the original creation is still open and its machine is offline.

I reviewed the three assigned files on `sprint-0` at `feba0b62`, against `81a3b408`. The task identifier is `postbuild-go-s5-server-projects-item-4` and the nonce is `ad21bf`. The reviewed test matched the frozen checksum. [Assignment](../../../../.foundry/go-rewrite/tasks/postbuild-go-s5-server-projects-item-4.md) · [Builder result](../../../../.foundry/go-rewrite/results/s5-projects-4-build.md)

## Findings

### post-item-4 1, MINOR. The replay test leaves the machine connected while the operation is open.

The plan and check A17 require the original key to recover its operation after disconnect, including while the operation is open. By reading, the current implementation looks up the saved result and waits on it without checking presence. The frozen test checks open replay with a connected machine and a stale root. It disconnects the machine after saving success, so its offline replay exercises only the terminal result. [Plan](../plan.md#L196) · [Reconnect requirement](../plan.md#L219) · [Replay implementation](../../../../src/server/internal/projects/operations.go#L93) · [Open replay](../../../../src/server/internal/projects/create_repository_test.go#L411) · [Offline success replay](../../../../src/server/internal/projects/create_repository_test.go#L442) · [A17](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L782)

Confirmed live, a scratch mutation requiring live presence only for an already saved open creation passed all 70 cases and subtests selected by the workstream command with the race detector. In a scratch copy of the replay test, I disconnected the signed peer after the first call timed out and before reopening the store. The reviewed code passed. The mutation returned before the read-only wait and failed the assertion at scratch line 419. With that mutation, a caller retrying after a disconnect would receive the fresh-request connectivity refusal instead of waiting for the original outcome. Add an offline open replay case that witnesses the read-only wait on the original operation and verifies that the operation, command, held receipt and outbox wake counts stay at one. [Wait and count assertions](../../../../src/server/internal/projects/create_repository_test.go#L392) · [Connectivity refusal](../../../../src/server/internal/projects/errors.go#L48)

## Grade

9/10.

## Retained root, admission and replay checks

By reading, the final plan and the latest plan-review register have no `UNREVIEWED FIX` entry for item 4. The register identifies the current-root read and safe receipt as the item 4 patches. [Review register](round-1-findings.md#L57) · [Post-build scenarios](../plan.md#L369)

- **A17 and seam 1, retained Facts after reconnect.** Confirmed live at the Projects boundary, the root reader double withheld the retained root and the fresh request returned the fixed path refusal with zero writes. A fresh replacement root was stored on the operation and in its queued command. Fresh absence refused a different key and added zero writes. The pinned server uses Link revision 2 and has no production `CurrentRepositoryRoot` method. The live root, fresh absence and replaced-stream checks require Link items 7 and 8 on the assembled candidate. [Root scenario](../plan.md#L377) · [Root double](../../../../src/server/internal/projects/create_repository_test.go#L36) · [Root assertions](../../../../src/server/internal/projects/create_repository_test.go#L247) · [Pinned revision](../../../../src/server/internal/link/handshake.go#L24) · [Root seam](../../../epics/go-rewrite/sprint-5-seams.md#L9) · [Link proof](../../go-s5-server-link/plan.md#L261)
- **A17 and item 4, fresh admission.** Confirmed live, Projects held the machine row before checking presence and committed the exact name and canonical root, one 20-second command, the receipt and one outbox wake. Name, key and path boundary cases passed, including an 8,192-byte joined path. A forced operation insert failure rolled back all four records, and the same key succeeded after removing the fault. By reading, the shared path keeps the earlier inspection and attachment fingerprints and validation order. The existing folder operation race tests passed. [Admission rules](../plan.md#L216) · [Machine lock and write](../../../../src/server/internal/projects/operations.go#L156) · [Path validation](../../../../src/server/internal/projects/create_repository.go#L40) · [Fault fixture](../../../../src/server/internal/projects/create_repository_test.go#L341)
- **A17 and H5–H8, retained result.** Confirmed live, the three-second caller deadline left the operation open. Reopening the store kept the operation and command identifiers. The replay began a read-only wait with a 25-second deadline. A seeded unknown returned the fixed unknown reply. A seeded later success replayed the same saved bytes after root replacement and disconnect. Different valid names, machines and procedures conflicted on the same key. By reading, a matching receipt skips the machine and root checks, and the wait releases its timer and ticker on return. Actual result settlement, replay ordering through restore and the fresh inventory cutoff remain Projects items 5 and 6 and the paired checks. [Replay fixture](../../../../src/server/internal/projects/create_repository_test.go#L373) · [Receipt lookup](../../../../src/server/internal/store/receipts.go#L90) · [Wait cleanup](../../../../src/server/internal/projects/operations.go#L214) · [Restore scenario](../plan.md#L376)
- **A15, fixed errors and receipt contents.** Confirmed live, the insertion fault returned the fixed database refusal. The held receipt contained only the operation identifier and its fingerprint used the owner, procedure, exact machine and name. A changed synthetic cookie and an unknown Protocol Buffers field left replay unchanged. The paired credential and log checks remain with Stack Checks. [Receipt assertions](../../../../src/server/internal/projects/create_repository_test.go#L144) · [Error mapping](../../../../src/server/internal/projects/errors.go#L57) · [Credential scenario](../plan.md#L380)

## PostgreSQL results

I ran the pinned archive with the plan's `LGTM_TEST_POSTGRES` option and a disposable PostgreSQL 17.12 instance inside the sandbox. The two item 4 tests each passed, with zero skips. [Workstream command](../plan.md#L291) · [Focused command](../../../../.foundry/go-rewrite/results/s5-projects-4-build.md#L93)

| Run | Output |
|---|---|
| Focused `TestCreateRepository(Admission\|Replay)` with the race detector. | `ok` for the Projects package in `6.000s`. Exit 0, with 39 passing cases and subtests. |
| Exact workstream Go command using the direct database option. | `PASS` and `ok` for the Projects package in `8.597s`. Exit 0, with 70 passing cases and subtests. The pinned tree supplied both item 4 tests and the three existing settlement and retirement tests. The four item 5 and 6 names were absent from the pinned tree. |
| Existing folder operations `TestProjectOperation(AtomicStart\|ReplayAfterRestart\|DeadlineAndDisconnect)` with the race detector. | `ok` for the Projects package in `33.883s`. Exit 0. |
| Supplemental offline open replay with the race detector. | `ok` for the Projects package in `4.551s`. Exit 0. The open-only connectivity mutation printed `FAIL` in `3.158s` and exited 1. |

## Planned mutations

Each independent scratch mutation printed `FAIL` and exited 1 at a behavior assertion. The three reviewed files were restored byte for byte afterward. [Plan](../plan.md#L227)

| Mutation | First failing assertion |
|---|---|
| Require live presence before looking up the retained receipt. | The offline replay failed to return the stored reply. [Test line 452](../../../../src/server/internal/projects/create_repository_test.go#L452) |
| Require a current root before looking up the retained receipt. | The replay returned before waiting on the open operation while the root was stale. [Test line 418](../../../../src/server/internal/projects/create_repository_test.go#L418) |
| Omit the stored root while keeping it in the command. | The open operation failed the exact name, current root and machine assertion. [Test line 93](../../../../src/server/internal/projects/create_repository_test.go#L93) |
| Enqueue another command when an open operation replays. | One operation and receipt remained, with two commands and two wakes. [Test line 429](../../../../src/server/internal/projects/create_repository_test.go#L429) |

## Commands for the assembled candidate

The orchestrator owns the pinned PostgreSQL wrapper, the real client and server pair with the scripted agent, and the whole-tree gate. The root and composition selectors require the revision 3 provider, callbacks and tests that follow this pinned item. The paired run covers actual checkout creation, retained and replacement streams, lost and late reports, restore, and the cutoff. The whole-tree gate uses the reviewed `LGTM_LINK_BASE`. [Composition gate](../plan.md#L365) · [Assembled root test](../../go-s5-server-link/plan.md#L188) · [Paired suite](../../go-s5-stack-checks/plan.md#L312) · [Rollout gate](../plan.md#L50)

```sh
deploy/test/with-postgres.sh -- go test -json -race -count=1 -timeout 5m ./src/server/internal/projects -run '^TestCreateRepository(Admission|Replay)$'
deploy/test/with-postgres.sh -- go test -json -count=1 ./src/server/internal/projects -run '^Test(CreateRepository(Admission|Replay)|RepositoryMade(Evidence|SharesAttachment|Retention)|MakeRepositoryDeferredHistory|ProjectFolderSettlement|ProjectReceiptRetention|ProjectReplayRetirementRace)$'
deploy/test/with-postgres.sh -- go test -race -count=1 ./src/server/internal/link ./src/server/servertest -run '^(TestSprintFiveCurrentRepositoryRoot|TestServerLinkRevisionThreeRepositoryRoot)$'
deploy/test/with-postgres.sh -- go test -json -count=1 ./src/server/internal/app -run '^TestCreateRepositoryIntegratedReport$'
deploy/test/with-postgres.sh -- go test -race -count=2 -timeout 40m ./src/linktest -run '^(TestSprintFive(SnapshotControl|HeldStarts|HistoryEffects|Repository|HarnessChoices)|TestServerAuthorityOnHistory.*|TestSprintFour.*)$'
deploy/test/with-postgres.sh -- go test -race -count=1 ./src/server/internal/projects ./src/server/internal/api ./src/server/internal/app ./src/linktest
deploy/test/with-postgres.sh -- bash scripts/check-go.sh
deploy/test/checks-s5.sh --cutover <candidate-commit>
```
