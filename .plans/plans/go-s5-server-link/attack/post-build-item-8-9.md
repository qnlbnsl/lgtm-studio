**REVISE.**

An unsealed Link accepts fresh inventory and opens start storage when an unrelated callback takes the missing Projects participant's place.

## Findings

### post-item-8-9 1. MAJOR. The unsealed inventory guard counts callbacks without checking their owners

Item 9 requires inventory to fail before any mark or gate commits when a required owner is missing, including in an unsealed fixture. `dispatchAgentStarts` counts every registered inventory callback and calls them in registration order when the count is two. The production seal checks which registration owns each callback. [Item 9](../plan.md#L200) [November 28, 2026 ruling](../../../../.foundry/go-rewrite/extra-s5-plans.md#L10) [Write-path guard](../../../../src/server/internal/link/parts.go#L275) [Startup seal](../../../../src/server/internal/link/parts.go#L185)

Confirmed live in a disposable PostgreSQL fixture. Agents kept its inventory callback and cleanup provider. Projects kept its routes and omitted its inventory callback. An unrelated registration supplied the second callback. The same owner set failed the seal. The unsealed write called the unrelated callback, advanced the mark to 1, returned no missing-owner error, and opened start storage. Under this registration, a pending repository operation can miss its fresh-inventory reconciliation while the stream proceeds. [Inventory commit](../../../../src/server/internal/link/agent_readiness.go#L98) [Storage gate](../../../../src/server/internal/link/agent_readiness.go#L24)

Give each inventory registration an explicit Agents or Projects role. Require those roles in order before the first callback, including for unsealed fixtures. Keep the production seal's route and cleanup-provider checks. Add a PostgreSQL case that replaces a missing participant with an unrelated registration and asserts no callback, acknowledgement, mark, readiness or outbox wake.

### post-item-8-9 2. MINOR. The rollback tests allow repository creation to lose both write-path owner guards

The startup test independently omits each required route. The write-path omission cases use only `ThreadOutput` and `Prompt`. Confirmed live, all three frozen tests passed after I exempted `RepositoryMade` and `MakeRepository` from the write-path guards while leaving the seal intact. [Plan item 9](../plan.md#L200) [Report omission](../../../../src/server/internal/link/sprint_five_registration_test.go#L231) [Settlement omissions](../../../../src/server/internal/link/sprint_five_registration_test.go#L247) [Guard lists](../../../../src/server/internal/link/parts.go#L123)

That regression would let an unsealed Link acknowledge a valid `RepositoryMade` without applying the Projects effect, or settle a `MakeRepository` without notifying Projects. Add omission cases for the repository report and the immediately and newly covered creation result. Assert that the fixed error leaves the mark, ledger and wake unchanged where applicable. This protects the owner boundary used by repository creation check A17. [A17](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L782)

### post-item-8-9 3. MINOR. The root lookup test accepts a regression to trusting any stored path

The root tests reject invalid path text on input and observe the clearing of both the stored root and the flag. The independent lookup controls seed valid or absent roots. Confirmed live, all three frozen tests still passed when I changed only the lookup to accept any nonnil stored path. [Item 8](../plan.md#L265) [Lookup validation](../../../../src/server/internal/link/presence.go#L398) [Lookup controls](../../../../src/server/internal/link/sprint_five_repository_root_test.go#L166)

With a live approved stream, a set flag and an invalid stored value, that regression would return the invalid value from the Link accessor. A healthy Facts write already prevents that combination. Add a lookup case that seeds an invalid path while keeping the flag and the exact live handle, then requires an empty result. [Input screening](../../../../src/server/internal/link/inbox.go#L186)

## Grade

**8 out of 10.**

## Commit and review boundary

This is task `postbuild-go-s5-server-link-item-8-9`, nonce `4c5314`, reviewed on November 29, 2026. I reviewed `a0f76def` on `sprint-0` against `a6db47cb`. The scope is items 8 and 9, their two fixture adjustments, and the handoff seam relocation in their diff. The later composition and test commits are outside this review. Both frozen test files matched the supplied digests at the reviewed commit. [Assignment](../../../../.foundry/go-rewrite/tasks/postbuild-go-s5-server-link-item-8-9.md) [Frozen test digests](../../../../.foundry/go-rewrite/frozen-s5-link-8-9.sha256)

## Pre-build review markers and post-build scenarios

The latest register and the plan have no unreviewed fix for items 8 and 9. The marked unreviewed publication mechanism belongs to item 4. The local tests below cover the Link portions of the post-build scenarios. The composed parts of those scenarios need the joint revision 3 candidate. [Findings register](round-1-findings.md#L58) [Marked mechanism](../plan.md#L358) [Post-build scenarios](../plan.md#L394) [Seam 11 cutover](../../../epics/go-rewrite/sprint-5-seams.md#L173)

## Implementation and the builder's five choices

Item 8 applies ordinary Facts and the connection flag in the same machine-locked write. The root is withheld from waiting and retained Facts. The lookup requires approval, the flag for the stream identified in the row, and a matching live welcomed handle. The root and start readiness remain independent. Both the restored-history decision that fresh state brings the server to the present and A17's repository creation path use this boundary. [Facts write](../../../../src/server/internal/link/inbox.go#L152) [Lookup](../../../../src/server/internal/link/presence.go#L375) [November 28, 2026 decisions 11 and 16](../decisions.md#L15) [History checks H1, H6 and H7](../../../../docs/specs/2026-11-28-server-authority-on-history-design.md#L158)

Item 9's seal checks the two owner blocks in order, each required route, the sole cleanup provider, and the existing folder look and scan routes. Registration installs the route maps only after duplicate checks. The report and settlement guards return errors in the applying write, and the store rolls back those writes. The isolated scan observer stays optional. I found no additional race, resource leak or path exposure in the scoped diff. [Registration and seal](../../../../src/server/internal/link/parts.go#L147) [Report guard](../../../../src/server/internal/link/parts.go#L230) [Settlement guard](../../../../src/server/internal/link/outbox_result.go#L135) [Transaction rollback](../../../../src/server/internal/store/pool.go#L320) [Stream diagnostics](../../../../src/server/internal/link/stream.go#L161)

1. Returning `ErrUnknownMachine` follows the existing locked start-read convention. Projects already looks up and locks the machine before it reads the root. An existing machine without eligible root evidence receives an empty string. [Root lookup](../../../../src/server/internal/link/presence.go#L375) [Start read](../../../../src/server/internal/link/agent_readiness.go#L24) [Projects call path](../../../../src/server/internal/projects/operations.go#L155)
2. Clearing the flag on waiting and retained Facts is consistent with the stream cutoff. Admission clears the flag, and the contiguous mark and fixed cutoff keep a retained number from following a fresh one on the same stream. [Admission reset](../../../../src/server/internal/link/presence.go#L105) [Inbox sequence](../../../../src/server/internal/link/inbox.go#L57)
3. Counting two inventory callbacks is sufficient for detecting a simple omission. An unrelated callback can fill the missing slot before a seal, as the reproduction in finding 1 shows. [Write-path check](../../../../src/server/internal/link/parts.go#L275)
4. Refusing the second seal call is consistent with freezing startup registration. The plan leaves repeated calls unspecified. [Seal entry](../../../../src/server/internal/link/parts.go#L185) [Item 9](../plan.md#L198)
5. Refusing machine removal when an unsealed fixture lacks a required settlement owner keeps the terminal settlement and its effect atomic. The plan gives removal an ordinary settlement with its actual outcome. Both changed fixture cases passed with their explicit owners. [Removal](../../../../src/server/internal/link/presence.go#L340) [Settlement matrix](../plan.md#L355) [Projects fixture](../../../../src/server/internal/projects/reports_test.go#L110) [Agents fixture](../../../../src/server/internal/agents/history_test.go#L235)

## Mutation results

Each mutation ran independently against the archived commit with the unmodified frozen tests. Each original file was restored before the next mutation. These are the eight changes listed by the builder. [Builder results](../../../../.foundry/go-rewrite/results/s5-link-8-9-build.md)

| Mutation | Observed failure |
|---|---|
| Drop the root cutoff check. | The current-root test failed at lines 83, 158 and 159. It accepted a retained root. |
| Drop the live-handle check in the root lookup. | The current-root test failed at lines 252, 263 and 288. It accepted an unfinished, mismatched or ended handle. |
| Drop the provider assignment check in the seal. | The registration test failed at line 110 for the missing provider and the Projects provider. |
| Drop the per-block route checks in the seal. | The registration test failed at lines 67 and 83 on missing settlements and reports. |
| Drop the registration freeze. | The registration test failed at lines 150 and 153. It registered a hook after sealing. |
| Drop the ordinary report guard. | The rollback test failed at lines 240 and 242. The event was acknowledged and advanced the mark. |
| Drop the terminal settlement guard. | The rollback test failed at lines 260 and 290. Both immediate and covered settlement could commit without an owner. |
| Drop the inventory callback count guard. | The rollback test failed at lines 371 and 376 when either inventory callback was absent. |

## Verification at the reviewed commit

The local database commands ran through `deploy/test/with-postgres.sh --` against disposable PostgreSQL databases. The scripted peer required no external service.

| Command | Result |
|---|---|
| `go test ./src/server/internal/link/... ./src/server/servertest -run '^$'` | Both test packages compiled. |
| `go test ./src/server/internal/link -count=1 -run '^TestSprintFiveLink.*Shape$'` | Both shape checks passed. Link printed `ok` at 0.047 seconds. |
| `go test -count=1 -timeout 25m -v -run '^TestSprintFive(PartRegistration\|MissingOwnerRollsBack\|CurrentRepositoryRoot)$' ./src/server/internal/link/...` | All three frozen tests passed at 26.839 seconds. |
| `go test ./src/server/internal/link ./src/server/servertest -count=1 -v -run 'TestSprintFive'` | Twenty Link tests passed at 145.534 seconds. The server test fixture package matched no tests. |
| Same command with `-run 'TestResetWaitsForFirstClientFrame'`. | The Link history control passed at 0.934 seconds. |
| Same command with `-run TestServerLinkRevisionThree` and `-run TestRevisionThreeProofAndRunAdmission` separately. | Both selectors printed `[no tests to run]` in both packages. The archived server still speaks revision 2. |
| `go test ./src/server/internal/projects ./src/server/internal/agents -count=1 -v -run '^Test(RepositoryMadeSharesAttachment\|AgentHistoryFanout)$'` | Both passed. The Projects case `ManualThenCreation` passed. |
| `go vet ./src/server/internal/link/... ./src/server/servertest`, scoped `gofmt -l` and `git diff --check` for the reviewed diff. | All exited zero with empty output. |
| `go test -race -count=2 -timeout 25m -v ./src/server/internal/link/... ./src/server/servertest` | All three scoped tests passed twice. The server fixture package printed `ok` at 152.148 seconds. Link exited 1 at 1103.152 seconds because of one restored-request watch assertion. The run printed no race report. |

In the full server race run, `failed_requests_test.go:318` saw an extra feed reference in the second repetition of `TestWatchClientsDismissesRestoredRequestsOnRetryAndRemoval`. The first repetition passed. The isolated rerun, `go test -race -count=3 -timeout 5m -v -run '^TestWatchClientsDismissesRestoredRequestsOnRetryAndRemoval$' ./src/server/internal/link`, passed all three repetitions at 28.983 seconds. [Watch assertion](../../../../src/server/internal/link/failed_requests_test.go#L314)

The paired command `deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 20m ./src/linktest/...` exited 1 at 327.412 seconds in this sandbox. It printed `state_open_failed` at real-client enrollment. A separate `go test -count=1 -run '^TestOpenCreatesPrivateFolders$' ./src/client/internal/state` confirmed that the sandbox root fails the client's ancestor ownership check, before enrollment can reach Link. A separate scripted-agent build in the archive passed after disabling version-control stamping. The orchestrator reports a green paired race run on the host for the reviewed commit. [Client ancestor check](../../../../src/client/internal/state/folder.go#L154)

Node.js 26.13.0 ran `scripts/check-private.mjs` against the archived file list and this report. It exited zero.

## Post-build evidence that still needs the joint candidate

- The local lost-Welcome tests passed, including the newly covered inventory gate. The private-stack restart and command handoff scenario belongs to the joint gate. [Post-build check](../plan.md#L396) [Local lost-Welcome control](../../../../src/server/internal/link/sprint_five_delivery_test.go#L709)
- The local disconnected-readiness, restored-server gate and current-root cases passed. The keyed creation race against stream replacement and exact cleanup in both commit orders, including actual child teardown, needs the composed owners and their runner. [Post-build check](../plan.md#L397) [Local disconnection control](../../../../src/server/internal/link/sprint_five_inventory_test.go#L513)
- The local report-route controls passed for loss of acknowledgement and replay. The real restart and reopened thread and repository watches need the composed owners. The local inventory tests also passed for deferred effects and bounded publication with callback stand-ins. Actual unknown-start cleanup, the absent lead and deferred creation still need the composed application. [Post-build checks](../plan.md#L398) [Local report controls](../../../../src/server/internal/link/sprint_five_reports_test.go#L413) [Local deferred-effect control](../../../../src/server/internal/link/sprint_five_inventory_test.go#L582)
- The local invalid and absent root cases passed. The planted-value checks for output, title, identity and configured path are Runner and Stack checks under A15. [Post-build check](../plan.md#L400) [A15](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L780)

The whole-tree and private-stack cutover commands belong to the orchestrator on the exact joint candidate. The plan calls for `LGTM_LINK_BASE=<landed-freeze> deploy/test/with-postgres.sh -- bash scripts/check-go.sh`, `deploy/test/with-postgres.sh -- go test -race -count=2 -v ./src/linktest`, and `deploy/test/checks-s5.sh --cutover <candidate-commit>`. The A17 proof that a fresh root reaches `MakeRepository.expected_root`, and that a later missing or invalid root refuses a fresh key while the prior key replays, also belongs to that candidate. [Plan commands](../plan.md#L63) [A17 assembled root proof](../plan.md#L267) [Seam 11 cutover](../../../epics/go-rewrite/sprint-5-seams.md#L173)
