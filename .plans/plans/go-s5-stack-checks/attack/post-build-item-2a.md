REVISE

The relay records agent report identities before the hold and records only numbers at send time, so a paired assertion can accept an upstream start and output sequence that the relay never sent.

## Findings

### post-item-2a 1 — MAJOR — Plan and A1

By reading, the observer records report kinds and identities at relay receipt. The send trace records only the event number and the start of a send attempt. In the cancellation control, all four reports appear in the old leg's receipt trace even though no report was sent on that leg. An assertion that combines receipt metadata and send numbers could also accept an output frame forwarded ahead of `AgentStarted` when the two payloads change places and the numbers stay fixed. I confirmed in the sandbox that this swap fails at the independent upstream peer comparison. The two traces used on their own lack the kind of each frame at the forwarding boundary. Capture the correlated report metadata from the actual frame at forwarding, mark the stage of each observation, and require an independent peer receipt or acknowledgement wherever the paired test claims arrival or application. [Plan](../plan.md#L166) · [Hold and receipt](../../../../src/linktest/relay_test.go#L335) · [Send trace](../../../../src/linktest/relay_test.go#L411) · [Cancellation control and receipt assertion](../../../../src/linktest/sprint_five_fixture_test.go#L525) · [Start and output order](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L558)

### post-item-2a 2 — MAJOR — Decision of 2026-11-28 on held starts

By reading, the shared observer keeps only the kind and number of `AgentStarts`. The frozen peer receives a populated inventory, while the observer check expects only `agent_starts` at number 11. An empty inventory, an inventory naming an old run, and an inventory naming a living process all produce the same observation at that number. In the later server-behind paired case, the test needs to prove that a particular living start reached the server before it judges the cleanup attributed to that start. Record the agent, start, producing run and liveness for each received and forwarded entry. Assert the populated inventory and a different inventory independently of the application result. [Held-start decision](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L396) · [Inventory fields](../../../../src/contracts/proto/lgtm/link/v1/agents.proto#L55) · [Observer](../../../../src/linktest/sprint_five_fixture_test.go#L337) · [Frozen assertion](../../../../src/linktest/sprint_five_fixture_test.go#L559) · [Server-behind case](../plan.md#L264)

### post-item-2a 3 — MINOR — A4

Confirmed live in the scratch copy, adding one to every observed `CancelTurn` number left every runnable test in `./src/linktest/...` green. By reading, the frozen relay control sends and checks only a `StartAgent` command. A later assertion could misattribute a stale cancellation to its successor or report the wrong turn when the client and server behaved correctly. Exercise a prompt and cancellations for two distinct turns, then compare the observed command identifiers, attempts and turns with the peer's actual commands. [Command observer](../../../../src/linktest/sprint_five_fixture_test.go#L356) · [Frozen command assertion](../../../../src/linktest/sprint_five_fixture_test.go#L567) · [Exact-turn check](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L769)

### post-item-2a 4 — MINOR — A1

Confirmed live in the scratch copy, changing only the session identifier returned by `session/new` left every runnable test in `./src/linktest/...` green. By reading, the script driver sends the expected session identifier from literals and checks only the reply identifier and the presence of a result after session creation. A real runner takes the returned session identifier and uses it in its next configuration request. The mutated script would refuse that request after the standalone control passed. Decode and assert the returned session and offered configuration, then use the returned session in the subsequent requests. [Scenario reply](../../../../src/linktest/sprint_five_fixture_test.go#L42) · [Direct driver](../../../../src/linktest/sprint_five_fixture_test.go#L176) · [Runner session reply](../../../../src/client/internal/runner/acp.go#L124) · [Runner configuration request](../../../../src/client/internal/runner/acp.go#L243)

Grade 6/10.

## Post-build scenarios and revision 2 forwarding

By reading, the round 1 register contains no “Not reviewed before the build” section, and item 2 contains no `UNREVIEWED FIX` marker. The private joint cutover is the post-build scenario that uses this observer. It needs the signed refusal, revision 3 Welcome, fresh held-start report, live certificate outcomes and whole-tree gate on the same candidate. I ran the isolated Welcome and held-report controls. The signed admission, real inventory application and certificate scenario remain on the joint candidate. The paired conversation, its shared fixture, the permission test and their application-side mutations belong to the paired writer's slice. [Round 1 register](round-1-findings.md) · [Post-build checks](../plan.md#L494) · [Paired writer handoff](../../../../.foundry/go-rewrite/results/s5-stack-2a-tests.md#L62)

By reading the two-file diff, the revision 2 path keeps the same receive loops, channel sizes, hold points, send calls and mutex acquisitions. The observer runs a frame-type check inside each existing receipt hook and stores one scalar on Welcome. It performs no channel operation, callback or extra mutex acquisition on that path, and ordinary revision 2 traffic does not append to the new slices. The hooks do add work inside the existing critical sections. Confirmed live, both counts of the runnable legacy tests matched the pre-change relay in the same source tree. The database-backed `DisconnectBeforeDelivery` case skipped twice, so the real client's order and the test's 25-second deadline were unmeasured here. [Relay request hook](../../../../src/linktest/relay_test.go#L373) · [Relay reply hook](../../../../src/linktest/relay_test.go#L443) · [Deadline assertion](../../../../src/linktest/sprint_four_settlement_test.go#L85)

## Sandbox test receipts

The checks used an archive of `57700431197fc9f3d9406bffc00a98bdcaaceeca`. The comparison used the prior relay from `ed1a666e1fe9cd82f48e7779b25af0eb1cb5bd24` with the new fixture removed from the same scratch tree. All mutations were restored there before the final item selector.

| Command or scratch change | Confirmed live result |
|---|---|
| `go test ./src/client/clienttest/testdata/scripted-agent -count=1` | Exit 0. The scripted-agent package printed `ok` in 0.632 seconds. |
| `go test ./src/linktest -run '^$'` | Exit 0. The paired package printed `ok` in 0.007 seconds with `[no tests to run]`. |
| `go test -race -count=2 -timeout 4m -v ./src/linktest -run '^TestSprintFiveFixtureControl$'` | Exit 0. `Script`, `RelayRelease` and `RelayCancel` passed in both counts. The package printed `PASS` and `ok` in 2.967 seconds. |
| Swap start and output report payloads at held-frame release while retaining their event numbers. Select `^TestSprintFiveFixtureControl$/RelayRelease$` with `-v -race -count=1 -timeout 20m`. | Exit 1. Line 540 printed `The upstream relay sent the wrong report or order at event 8.` The package printed `FAIL` in 0.086 seconds. This is the local form of the plan's early-output mutation. |
| Record the next cancellation turn or return a different session identifier in separate copies of the same test run, `go test -v -race -count=1 -timeout 20m ./src/linktest/...`. | Both runs exited 0. The fixture's three subtests passed in each run. The package printed `ok` in 2.104 and 2.059 seconds respectively. |
| `go vet ./src/linktest` and the two-file `git diff --check` for the assigned range. | Both exited 0 with no output. |
| `go test -race -count=2 -timeout 40m ./src/linktest -run '^TestSprintFive(FixtureControl\|Conversation\|Permission\|Termination\|ClientRestart\|Output\|OutputFilter)$'` without the database wrapper. | Exit 0 after restoration. The package printed `ok` in 3.046 seconds. The fixture control was the only matching top-level test present. |
| `go test -v -race -count=2 -timeout 4m ./src/linktest/...` with the new fixture excluded from the candidate and absent from the pre-change comparison. | Three existing top-level tests passed and 20 database tests skipped in each count on each version. The candidate printed `ok` in 1.375 seconds and the comparison in 1.310 seconds. `TestRelaySprintFourControls` passed with all of its subcases. |
| `go test -v -race -count=2 -timeout 40m ./src/linktest -run '^TestSprintFourFolderSettlement$/R7$/DisconnectBeforeDelivery$'` without the database wrapper. | The parent skipped both times with `Set LGTM_TEST_POSTGRES through deploy/test/with-postgres.sh to run this combined link test.` The package printed `PASS` and `ok` in 1.029 seconds. The subcase did not execute. |

## Host commands pending

The sandbox had no disposable PostgreSQL instance or local server executable. The assignment leaves the container-backed commands and private cutover to the orchestrator. The real-client paired run and current-candidate admission and whole-tree checks remain pending. [Paired regression command](../plan.md#L109) · [Whole-tree command](../plan.md#L128) · [Item 2 selector](../plan.md#L235)

```bash
deploy/test/with-postgres.sh -- go test -v -race -count=2 -timeout 40m ./src/linktest/...
deploy/test/with-postgres.sh -- go test -race -count=2 -timeout 40m ./src/linktest -run '^TestSprintFive(FixtureControl|Conversation|Permission|Termination|ClientRestart|Output|OutputFilter)$'
deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$LGTM_LINK_BASE" bash scripts/check-go.sh
bash deploy/test/checks-s5.sh --cutover "$candidate"
```
