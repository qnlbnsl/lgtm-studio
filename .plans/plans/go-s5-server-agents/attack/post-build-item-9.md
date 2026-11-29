# REVISE

The full application gate passes when startup skips the Link registration seal, leaving the required refusal for an incomplete owner set unproved at the application boundary.

### post-item-9 1. MAJOR. The application gate accepts startup without the seal

The revision 3 application must fail closed on incomplete parts before it opens a listener. Confirmed live, removing only the seal call left all 131 test and subtest results passing, with zero skips. Removing a required route with the seal present or reversing the registrations with the seal present both failed the mounted-services test. The test's duplicate-route case returns from registration before reaching the seal, so its expected refusal also survives removing the seal. The Link package's own registration test calls the seal directly. [Plan and seam 11](../plan.md#L328) · [Application startup](../../../../src/server/internal/app/start.go#L259) · [Duplicate-route case](../../../../src/server/internal/app/agents_test.go#L131) · [Link seal case](../../../../src/server/internal/link/sprint_five_registration_test.go#L125)

If startup skips or moves the seal after readiness and a required report callback is omitted, a peer can connect to a server that cannot apply that report. Add a negative case through the normal application entry point that lets registration succeed with a required owner callback absent. Require the incomplete-owner diagnostic, a closed listener and no readiness line. Require the case to fail when the seal call is removed.

### post-item-9 2. MAJOR. Startup accepts an absent machine-removal callback

The plan requires Agents and Projects removal callbacks and says that missing hooks prevent readiness. By reading, the seal checks the two inventory participants, the single cleanup provider and the command and report maps. The lifecycle fields for removal, ready admission and run change are outside those predicates. Confirmed live, omitting only the Agents removal callback still let the app start and pass registration and the two Projects startup and repository-watch groups, for 28 passing test and subtest results. [Plan](../plan.md#L286) · [Required lifecycle wiring](../plan.md#L328) · [Agents hooks](../../../../src/server/internal/app/agents_hooks.go#L69) · [Seal predicates](../../../../src/server/internal/link/parts.go#L185)

If an owner removes a machine whose working lead has no pending command, Link dispatches the installed Projects callback and deletes the machine's Link record. Without the Agents callback, the saved lead can stay working and retain its active turn and projected hold. Enforce the required lifecycle callbacks in the startup validation and prove through the application that removing a working lead's machine records the failed lead, closes its turn and clears its hold while preserving the project and thread. [A21](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L786) · [Link removal write](../../../../src/server/internal/link/presence.go#L340) · [Projects removal](../../../../src/server/internal/projects/removal.go#L13) · [Agents removal](../../../../src/server/internal/agents/removal.go#L28)

### post-item-9 3. MINOR. The shutdown test allows the shared follower to close early

The plan requires joining the sweep and draining watches before closing the follower and Store. Confirmed live, moving only the worker join below the follower close let the shutdown test pass. The test observes the watch's stopping response, keeps the worker held and reads the Store. By reading, the held-worker assertion has no observation of the follower's lifetime. [Plan](../plan.md#L328) · [Shutdown order](../../../../src/server/internal/app/start.go#L381) · [Shutdown test](../../../../src/server/internal/app/agents_test.go#L194)

During shutdown, the mutated release closes the shared follower while the sweep worker is still held. Extend the test to observe that the follower stays open during that interval and closes after the worker is released.

## Order in the reviewed code

I reviewed commit `a25046f4`. The archive used four revision-only changes to the server and its signed test peer, and all six frozen test checksums matched. The experiments used Go source overlays in the scratch copy.

By reading, startup supplies the Agents migration manifest after the Projects manifest in the call to the Store. The Store applies part migrations in its existing sorted order. Startup constructs both services with the agreed lifecycle and Link dependencies, registers Agents then Projects, and seals before starting Link maintenance or listening. The callbacks forward the hook context and transaction, and the Projects settlements receive the full settlement. The sweep runs in the application worker group. On shutdown the application joins active handlers before releasing resources, joins workers before closing the follower, and closes the Store afterwards. [Startup migration](../../../../src/server/internal/app/start.go#L182) · [Store migration order](../../../../src/server/internal/store/migrate.go#L124) · [Service construction and registration](../../../../src/server/internal/app/start.go#L252) · [Projects callbacks](../../../../src/server/internal/app/projects_hooks.go#L14) · [Shutdown](../../../../src/server/internal/app/start.go#L361)

## Scenarios from the unreviewed composition split

The item uses the label **UNREVIEWED MECHANISM** for the split between focused tests and the joined sprint gate. The round-one register records that split under critic-r1 7. These were the available parts of the plan's post-build scenarios. [Register](round-1-findings.md#L20) · [Plan scenarios](../plan.md#L353)

| Scenario | Observed in the sandbox |
| --- | --- |
| A6, A9 and H8, with a same-run reconnect before a sweep. | The Link and Agents boundary test queued one stop per exact intent on ready admission before the next sweep and recorded one outbox wake. A real runner's group exit and durable refusal remain paired checks. |
| A8 and A20, with ordered thread changes, a lost acknowledgement and a replacement watch. | The ordered thread revision test passed, as did both replacement-watch cases and the session-revocation case in the global refresh test. The paired lost acknowledgement and browser terminal barrier remain joined checks. |
| A12, A19, H5, H7 and H8, with restored history and an aborted release. | The app deferred a restored repository settlement until fresh inventory. The release fault witnessed both projection writers before rollback, preserved the mark and both holds, then committed one release and one lead save on replay. The Agents cutoff test preserved the active turn for a completed prompt with no terminal report. Both restore directions, the lost Welcome and a later accepted project after the replay remain joined checks. |
| A19 and A21, with at least 254 memberships. | The 256- and 257-membership application cases passed. Each observed one repository refresh reference and a replacement watch snapshot with the remaining repository. The combined five-reference bound with a live lead and the unaffected project watch remain joined checks. |
| A3 and A17, with protected request sizes. | The assembled CreateProject handler passed the exact goal limit and both refusals in binary Protocol Buffers and browser JavaScript Object Notation (JSON). The Agents action test accepted an exact-size SendMessage in browser JSON, and the router tests exercised both encodings with handler doubles. Both encodings through the joined SendMessage path remain a Stack check. |

## Commands and results

The compile check `go test ./src/server/... -run '^$'`, the server build, vet for the application and command packages, and application formatting and diff checks passed.

```text
deploy/test/with-postgres.sh -- go test -count=1 -json ./src/server/internal/app/... ./src/server/cmd/lgtm-server/...
pass lgtm-server 84.867s
pass app 302.012s
131 passing test and subtest results, 0 failures, 0 skips
```

The gate included all sixteen originally red tests. It passed the mounted services and duplicate-route cases, shutdown, command migration failure, post-enqueue bind rollback, goal size and protected decoding, both repository report cases, and release rollback. The focused race run passed registration, shutdown, release rollback and command migration failure with six passing test and subtest results and zero skips.

```sh
deploy/test/with-postgres.sh -- go test -race -count=1 -v ./src/server/internal/app ./src/server/cmd/lgtm-server -run '^(TestAgentAppRegistration|TestAgentAppShutdown|TestAgentAppReleaseRollback|TestAgentMigrationFailureFromCommand)$'
deploy/test/with-postgres.sh -- go test ./src/server/internal/agents ./src/server/internal/watch ./src/server/internal/machines ./src/server/internal/api ./src/server/internal/app ./src/server/cmd/lgtm-server -run 'Test(Agent|MachineRepositoryRoot|WatchGlobalRefresh|ProjectRouter)' -count=1 -v
```

The broader plan command exited zero with 288 passing test and subtest results and zero skips. It printed `ok` for `agents` (163.890s), `watch` (13.168s), `machines` (4.941s), `api` (21.338s), `app` (17.661s) and `lgtm-server` (4.800s).

| Isolated mutation | Observed result |
| --- | --- |
| Omit the ThreadOutput registration. | `TestAgentAppRegistration/MountedServices` failed at `agents_test.go:82` because startup refused. |
| Clear the Projects MakeRepository settlement defer flag. | `TestCreateRepositoryIntegratedReport/HistoryDefersUntilFreshInventory` failed at `projects_test.go:1701` because the deferred outcome was absent. |
| Omit the Agents migration. | `TestAgentMigrationFailureFromCommand` failed at `main_test.go:398` and `main_test.go:405` because the command opened its listener and exited successfully after cancellation. |
| Detach the sweep. | `TestAgentAppShutdown` failed at `agents_test.go:233` because the server closed while the sweep worker was held. |
| Ignore the bind error. | `TestCreateProjectIntegratedAtomicity` failed at `projects_test.go:1471` because the protected call returned the wrong error code. |
| Reverse registration while keeping the seal. | `TestAgentAppRegistration/MountedServices` failed at `agents_test.go:82` because startup refused. |
| Omit the seal while keeping both registrations. | The full two-package gate passed all 131 test and subtest results with zero skips. |
| Omit the Agents removal callback. | `TestAgentAppRegistration`, `TestProjectStartupAndFixedRefusals` and `TestProjectStartupRepositoryWatch` passed all 28 test and subtest results. |
| Close the follower before the worker join. | `TestAgentAppShutdown` passed. |

## Checks for the joint candidate

The pinned archive leaves the real client on revision 2. The whole-tree script also requires the exact joined candidate and its Git freeze history. These commands remain for the orchestrator to run on the joint candidate with the revision 3 client, the paired fixture and the browser present. [Integrated verification](../plan.md#L349) · [Stack test selectors](../../go-s5-stack-checks/plan.md#L235)

```sh
deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$LGTM_LINK_BASE" bash scripts/check-go.sh
bash deploy/test/checks-s5.sh --cutover "$candidate"
deploy/test/with-postgres.sh -- go test -v -race -count=2 -timeout 40m ./src/linktest/...
pnpm exec playwright test --config src/frontend/playwright.config.ts agent-views.spec.ts
```

## Grade

8 out of 10.
