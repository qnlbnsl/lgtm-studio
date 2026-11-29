# REVISE

The server sent all six revision 3 commands to an approved revision 2 test peer, despite the requirement to hold their delivery until the joint cutover.

## post-item-2 1 (MAJOR, seam 11)

Confirmed live, `TestSprintFiveLinkCommandRoutes/Delivery` passed against PostgreSQL on the reviewed commit. The fixture signs in using `LinkRevision`, which is 2, then compares the six received frames to the ledger rows. By reading, the enqueue accepts the six actions and the normal claim and send paths can hand them over without checking the revision. The build assignment explicitly requires that revision 2 peers receive none of them. [Build assignment](../../../../.foundry/go-rewrite/tasks/s5-link-2-build.md#L21) · [Revision constant](../../../../src/server/internal/link/handshake.go#L24) · [Peer proof](../../../../src/server/internal/link/handshake_test.go#L855) · [Delivery assertion](../../../../src/server/internal/link/sprint_five_actions_test.go#L509) · [Claim](../../../../src/server/internal/link/outbox_claim.go#L77) · [Send](../../../../src/server/internal/link/outbox_send.go#L169)

The builder correctly identifies the fixture conflict. The current application leaves the new start writer inactive because Projects requires a readiness method absent from this Link state. A caller that successfully queues a new action still reaches the old peer. The passing fixture demonstrates that path with real storage and transport. [Builder handoff](../../../../.foundry/go-rewrite/results/s5-link-2-build.md#L23) · [Projects readiness check](../../../../src/server/internal/projects/create_project.go#L155) · [Cutover rule](../../../epics/go-rewrite/sprint-5-seams.md#L29)

Fence the six labels before claim and handoff while revision 2 is active. Assert that a revision 2 peer can receive an ordinary revision 2 command while the six new rows remain unclaimed. Keep the positive wire and callback assertions on the revision 3 candidate.

## post-item-2 2 (MINOR, plan)

The frozen tests accept a registration that discards the cleanup provider's behavior. By reading, the registration case checks the duplicate error and confirms the rejected registration left its command route free. The delivery fixture supplies a provider that returns true, but item 2 deliberately does not call it on the delivery path. Confirmed live, the complete item suite passed against PostgreSQL after I temporarily stored a function that always returned false in place of the registered function, while retaining duplicate detection. [Registration test](../../../../src/server/internal/link/sprint_five_actions_test.go#L362) · [Fixture registration](../../../../src/server/internal/link/sprint_five_actions_test.go#L398) · [Provider storage](../../../../src/server/internal/link/parts.go#L88) · [Item 2 boundary](../plan.md#L108)

With that wrong implementation, the future readiness check would refuse a new project even after the machine's cleanup was clear. Have the registration test invoke the stored provider using a sentinel result or error from the supplied callback. Keep the duplicate registration control.

**Grade 8 out of 10.**

## Post-build scenarios and item boundary

By reading, item 2 and the latest findings register contain no `UNREVIEWED FIX` for this slice. The register's item 2 patch specifies the action field rules and boundaries. The post-build race between keyed creation, inventory, stream replacement and exact cleanup depends on the later inventory gate and the real domain owners. I ran the local storage and frame portion with the frozen stubs. The complete race still needs both commit orders on the composed candidate. The other post-build scenarios require the later report, history, reconciliation or filtering paths. [Findings register](round-1-findings.md#L63) · [Post-build scenarios](../plan.md#L394) · [Wave 9 gate](../../../epics/go-rewrite/sprint-5-seams.md#L173)

By reading, the normalizer copies the declared fields, preserves optional presence, and enforces the identifier, text, path, turn, permission and name rules. Link supplies the durable identifier, budgets the complete command with the widest attempt, and records the row and wake in the caller's transaction. Existing settlement reconstructs the command from the ledger and calls its owner in the terminal write. Confirmed live, the fixture observed the six rows and frames in order with matching identifiers, fields, attempts and expiry, plus the named owner, outcome and watermark. The rollback left no row or wake. The duplicate, timeout and removal assertions also passed. [Item criteria](../plan.md#L72) · [Normalizer](../../../../src/server/internal/link/agent_actions.go#L16) · [Transactional enqueue](../../../../src/server/internal/link/outbox.go#L31) · [Complete command budget](../../../../src/server/internal/link/outbox.go#L144) · [Settlement](../../../../src/server/internal/link/outbox_result.go#L92) · [Delivery and rollback tests](../../../../src/server/internal/link/sprint_five_actions_test.go#L468)

## Commands and observed output

Confirmed live on an archive of `6efe62ae5513a36981db203df572c6be9958d732` with Go 1.26.0 and disposable PostgreSQL 17.12 inside the sandbox. The frozen test digest matched. The frozen test was already present at the lower end of the requested diff, in test commit `315672aa`.

| Command or control | Result |
|---|---|
| `go test ./src/server/internal/link/... ./src/server/servertest -run '^$'` | Exit 0. Both packages compiled. |
| `go test ./src/server/internal/link -count=1 -run '^TestSprintFiveLink.*Shape$'` | Exit 0. The action shape test ran. The report shape test belongs to item 3. |
| `go test ./src/server/internal/link ./src/server/servertest -count=1 -v -run TestSprintFive` | Exit 0. Link printed `PASS` for the schema, action shape and command routes tests. The server fixture package printed `[no tests to run]`. |
| `go test -timeout 25m -count=1 -v ./src/server/internal/link -run '^(TestSprintFiveLinkActionShape\|TestSprintFiveLinkCommandRoutes)$'` | Exit 0 on the reviewed code. All five route subtests ran and passed. With enqueue and registration reverted to the lower commit, both tests failed. The first action was refused and the second cleanup provider was accepted. |
| `go test ./src/server/internal/link ./src/server/servertest -count=1 -v -run TestResetWaitsForFirstClientFrame` | Exit 0. Link printed `PASS` for the revision 2 control. |
| `go test -race -count=2 -v ./src/server/internal/link/... ./src/server/servertest` | Exit 1. Both item tests passed on both repetitions. The server fixture package printed `ok` after 125.014 seconds. The Link package printed `FAIL` after 370.689 seconds because two existing folder subtests each reported `Open did not answer the heartbeat.` |
| `go test -race -count=1 -timeout 20m ./src/linktest/...` | Exit 1. The paired suite reported `state_open_failed` before enrollment, so this run could not verify paired behavior. |

The two folder subtests were `TestFolderReportPrecedesSettlement/SettledAndMismatchedReports` and `TestLookAtFolderCommandBudgets/OfferCutoff`. Confirmed live, eight isolated race-enabled repetitions of each subtest reproduced both heartbeat failures with enqueue and registration reverted to the lower commit. The reviewed version reproduced the cutoff failure in the isolated run. [Report heartbeat](../../../../src/server/internal/link/folders_v2_test.go#L276) · [Cutoff heartbeat](../../../../src/server/internal/link/folders_v2_test.go#L934)

Confirmed live, `go test -count=1 -v ./src/client/internal/state -run '^TestOpenCreatesPrivateFolders$'` reproduced the paired fixture blocker with `state: a parent folder can be changed by others: /`. The sandbox reports a root-directory owner outside the set the client accepts. The orchestrator can rerun the paired regression on the host with the disposable PostgreSQL wrapper. [Paired client fixture](../../../../src/linktest/fixture_test.go#L125) · [Ancestor check](../../../../src/client/internal/state/folder.go#L154)


The two revision 3 selectors, `go test ./src/server/internal/link ./src/server/servertest -count=1 -v -run TestServerLinkRevisionThree` and the same command with `-run TestRevisionThreeProofAndRunAdmission`, have no named tests in this commit. The composed revision 3 candidate is required for those tests, the post-build race, and the integrated commands below. [Plan commands](../plan.md#L57) · [Wave 9 gate](../../../epics/go-rewrite/sprint-5-seams.md#L173)

```sh
deploy/test/with-postgres.sh -- bash scripts/check-go.sh
deploy/test/with-postgres.sh -- go test -race -count=2 -v ./src/linktest
deploy/test/checks-s5.sh --cutover <candidate-commit>
```

## Independent scratch mutations

Each mutation ran against the frozen tests with PostgreSQL. I restored the reviewed source before the next mutation.

| Mutation | Observed output |
|---|---|
| Remove the start goal's byte cap while keeping the other checks. | Exit 1. The ASCII and multibyte over-limit cases both reported `StartAgent did not refuse an invalid field.` at line 188. |
| Swap the stored start and repository creation labels. | Exit 1. Delivery reported both wrong row labels at line 504 and both wrong callback owner and route combinations at line 531. |
| Change only the outgoing start identifier after the handoff fence. | Exit 1. Delivery reported `The start_agent frame did not match the stored identifier, expiry, attempt and fields at position 1.` at line 514. |
| Omit the enqueue wake. | Exit 1. Delivery reported `The caller writes committed 0 matching outbox wakes and 0 total references. Want 1 of each.` at line 500. |
| Retain duplicate detection while substituting a cleanup provider that always refuses. | Exit 0. Both item tests passed, including the four database cases and the registration case. This is the coverage gap in finding 2. |
