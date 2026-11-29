# SHIP

The frozen replay tests accept a request fingerprint that ignores the machine, repository, harness and model.

This verdict covers the four assigned files on `sprint-0` in the range `0efacde3..ac3d83fd`. The task identifier is `postbuild-go-s5-server-projects-item-2` and the nonce is `35aac4`. Link item 5 owns the live readiness gate. The sentinel in the pinned tree supplies the error identity to the package tests. [Assignment](../../../../.foundry/go-rewrite/tasks/postbuild-go-s5-server-projects-item-2.md) · [Link sentinel](../../../../src/server/internal/link/agent_starts_not_ready_stub.go#L5)

## Findings

### post-item-2 1, MINOR. The receipt replay tests leave four request fields unverified.

The plan requires the receipt to fingerprint the full validated semantic request. By reading, the pinned implementation includes all four fields. The replay test changes the model and effort together, so the effort change can satisfy that assertion even if the model is ignored. The replay table has no cases that change the machine, repository or harness by itself. [Plan](../plan.md#L112) · [Receipt fingerprint](../../../../src/server/internal/projects/create_project.go#L114) · [Frozen replay cases](../../../../src/server/internal/projects/create_project_test.go#L398)

Confirmed live, dropping all four fields from the fingerprint kept all 75 frozen test nodes passing. A scratch probe changed each field independently while reusing a committed key. The pinned code returned `already_exists` with unchanged row counts in all four cases. The mutant returned a successful replay, so a caller changing the target checkout or lead choice would receive the previous project's identifiers. Add one same-key conflict case per field and verify that none creates a second start.

### post-item-2 2, MINOR. The readiness fixture ignores which machine was checked.

Seam 1 requires Projects to check readiness for the machine selected for the start. By reading, the pinned call passes the locked machine's identifier, and the test double discards that argument. Confirmed live, passing the repository identifier to the readiness read kept all 75 frozen test nodes passing. A scratch probe whose readiness double opened only for the chosen machine accepted the pinned code and refused the mutant. With the live readiness provider in place, the wrong identifier can leave a ready machine's request stuck on the readiness refusal. Make the frozen double check the machine identifier, including in the checkout evidence cases that switch machines. [Seam 1](../../../epics/go-rewrite/sprint-5-seams.md#L9) · [Readiness call](../../../../src/server/internal/projects/create_project.go#L156) · [Frozen double](../../../../src/server/internal/projects/create_project_test.go#L149)

## Grade

8/10 for the pinned item.

## Plan and design checks

By reading, the plan and latest plan-review register contain no `UNREVIEWED FIX` entry for item 2. The isolated runs covered the item 2 portions of the post-build scenarios below. [Review register](round-1-findings.md) · [Post-build scenarios](../plan.md#L369)

- **A1 and A19, atomic create, lost reply, fault and capacity race.** Confirmed live, a matching key returned the original identifiers after reopening the store while the machine was offline. Dropping the database commit acknowledgement returned the fixed refusal, and retried creation recovered the committed identifiers. Both injected outbox faults rolled back the project, hold, lead, initial item, start, receipt and feed, and the same-key retry committed one set. In both race cases the second transaction waited on the machine row. It then received the held-folder refusal or the one-slot capacity refusal as appropriate. A final lead counted until its hold was released. The fixed unconfirmed-commit sentence and same-key retry follow the seam's display table and the builder's explanation. [Replay](../../../../src/server/internal/projects/create_project_test.go#L345) · [Outbox fault](../../../../src/server/internal/projects/create_project_test.go#L415) · [Machine race](../../../../src/server/internal/projects/create_project_test.go#L746) · [Commit acknowledgement](../../../../src/server/internal/projects/create_project_test.go#L883) · [Fixed reply](../../../epics/go-rewrite/sprint-5-seams.md#L289) · [Builder explanation](../../../../.foundry/go-rewrite/results/s5-projects-2-build.md)
- **A1, A13 and A17, checkout, goal and lead choices.** Confirmed live, the selection test used the lowest saved folder identifier and refused an unusable or held first folder. Three signed folder reports attached to the same repository with two distinct commits and an absent commit. Each start carried its checkout's saved path and commit presence. The test observer verified the verbatim goal in the project, first thread item and start, the five-minute expiry, the start binding, and the five explicit permission levels and default automatic review. [Selection](../../../../src/server/internal/projects/create_project_test.go#L591) · [Checkout evidence](../../../../src/server/internal/projects/create_project_test.go#L826) · [Committed payload assertions](../../../../src/server/internal/projects/create_project_test.go#L279) · [Permission boundaries](../../../../src/server/internal/projects/create_project_test.go#L696)
- **A10–A12 and H7–H8, current inventory and the hold.** Confirmed live at the Projects boundary, the fixtures refused closed preflight and pending cleanup, and a readiness refusal at enqueue after open preflight rolled back all writes. By reading, Projects checks readiness inside the machine write and binds the queued identifier there. The repaired frozen file matches its recorded digest. The two test changes give the extra machines unique names and supply the enqueue sentinel through the designated double. [Admission cases](../../../../src/server/internal/projects/create_project_test.go#L565) · [Enqueue and bind](../../../../src/server/internal/projects/create_project.go#L265) · [Test repair](../../../../.foundry/go-rewrite/results/s5-projects-2r-tests.md) · [Restore check](../plan.md#L375)
- **A15, fixed diagnostics.** Confirmed live, both injected database errors returned fixed public text. By reading, the implementation uses bound parameters and the Store's sanitized database errors. The paired output and path filtering and the composition log assertion remain joint checks. [Fault assertions](../../../../src/server/internal/projects/create_project_test.go#L449) · [Store sanitization](../../../../src/server/internal/store/pool.go#L99) · [Credential check](../plan.md#L380)

## PostgreSQL test results

I ran the Go commands from the pinned archive in the sandbox using the plan's `LGTM_TEST_POSTGRES` option and disposable PostgreSQL 17.12. All baseline runs exited zero with zero skips. Counts include parent tests and subtests.

| Command | Observed result |
|---|---|
| `go test -json -count=1 ./src/server/internal/projects -run '^Test(SprintFiveProjectSchema\|CreateProject(AtomicReplay\|RollbackAfterLead\|Preconditions\|MachineLock\|CheckoutEvidence\|UnconfirmedCommit)\|ProjectLeadBranch\|ReleaseLeadFolder(FirstCommit\|Fence))$'` | All ten named tests passed, with 133 passing test nodes. The package printed `PASS` and `ok` in 3.994 seconds. |
| `go test -json -race -count=1 -timeout 5m -run '^TestCreateProject' ./src/server/internal/projects` | All six item 2 tests passed, with 75 passing test nodes. The package printed `PASS` and `ok` in 3.692 seconds. |
| `go test -json -race -count=1 -timeout 5m -skip '^TestCreateProject' ./src/server/internal/projects` | The existing Projects suite printed `PASS` and `ok` in 108.852 seconds, with 283 passing test nodes. |
| `go test -race -count=1 -timeout 5m -run '^TestCreateProject' ./src/server/internal/projects` after restoring the scratch implementation | The package printed `ok` in 4.162 seconds. |

The server build and vet for Projects and Link exited zero without diagnostics. The frozen test checksum matched.

## Mutation results

I applied each change independently in the scratch archive. Each planned mutation exited 1 at a behavior assertion. [Planned mutations](../plan.md#L145)

| Scratch change | Observed failure |
|---|---|
| Read the machine without taking its row lock. | Both `TestCreateProjectMachineLock` cases failed at line 810 because the competing lock probe succeeded when it should have reported a busy row. |
| Skip the relative first folder and use the second. | `TestCreateProjectPreconditions/SelectionAndAdmission/RelativeFirstFolder` failed at line 610 because the required `failed_precondition` refusal was missing. |
| Clear the key before the Store write. | `TestCreateProjectAtomicReplay` failed at line 360 because the observer could not read the receipt. |
| Commit the lead and goal in a separate write. | `TestCreateProjectRollbackAfterLead` failed at line 465 because the independent snapshot changed after the refusal. |
| Read first-commit evidence from the repository baseline. | The supplemental checkout mutation failed at line 861 in the `Different` and `Absent` cases because the start carried the wrong checkout evidence. |

## Assembled verification

The sandbox run used the direct database option. The pinned PostgreSQL wrapper and the commands below remain with the orchestrator. The pinned tree lacks the registered project creation acceptance tests and the live start readiness implementation. The composed route cap and bind fault, actual launch and release across restore, paired credential filtering and deployed A22 are unverified by this review. [Composition tests](../plan.md#L345) · [Host gates](../plan.md#L365) · [Joint cutover](../../../epics/go-rewrite/sprint-5-seams.md#L173)

```sh
deploy/test/with-postgres.sh -- go test -json -count=1 ./src/server/internal/projects -run '^Test(SprintFiveProjectSchema|CreateProject(AtomicReplay|RollbackAfterLead|Preconditions|MachineLock|CheckoutEvidence|UnconfirmedCommit)|ProjectLeadBranch|ReleaseLeadFolder(FirstCommit|Fence))$'
deploy/test/with-postgres.sh -- go test -json -count=1 ./src/server/internal/app -run '^Test(ProjectStartupAndFixedRefusals|ProjectStartupRepositoryWatch|CreateProject(ProtectedReadLimit|IntegratedAtomicity)|WatchProjectsProtectedDecode|CreateRepositoryIntegratedReport)$'
deploy/test/with-postgres.sh -- go test -race -count=1 ./src/server/internal/projects ./src/server/internal/api ./src/server/internal/app ./src/linktest
deploy/test/with-postgres.sh -- bash scripts/check-go.sh
deploy/test/checks-s5.sh --cutover <candidate-commit>
```
