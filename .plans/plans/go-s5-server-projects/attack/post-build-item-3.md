# SHIP

The frozen tests accept a release callback that overwrites the checkout's saved first commit when a conflicting report matches the repository's projected commit.

I reviewed the ordinary branch and release callbacks at `d0df9c16` on `sprint-0` against `c536fa12`. The task identifier is `postbuild-go-s5-server-projects-item-3` and the nonce is `0b82be`. The frozen test checksum matched. This verdict applies to the pinned callback slice. Projects finishes bounded publication after Link item 4 stages its context marker. [Assignment](../../../../.foundry/go-rewrite/tasks/postbuild-go-s5-server-projects-item-3.md) · [Rollout order](../plan.md#L49) · [Builder handoff](../../../../.foundry/go-rewrite/results/s5-projects-3-build.md#L74)

## Findings

### post-item-3 1, MINOR. The test for conflicting first commits leaves the repository projection empty.

The plan and decision 17 of 2026-11-28 require release to preserve the checkout's saved first commit when a report disagrees with it. By reading, the implementation preserves both saved values. The frozen tests cover conflicting evidence when the repository projection is absent, and a distinct repository projection when the checkout has no saved evidence. [Release rule](../plan.md#L162) · [Decision 17](../decisions.md#L23) · [Guarded update](../../../../src/server/internal/projects/lead_lifecycle.go#L51) · [Frozen cases](../../../../src/server/internal/projects/lead_lifecycle_test.go#L196)

Confirmed live, all 24 frozen item 3 cases passed after a scratch mutation that lets a report matching the repository projection overwrite an already populated checkout value. A separate scratch case seeded distinct nonempty commits in the two rows and reported the repository's value. The reviewed code cleared the hold, preserved both commits and emitted zero feed references. The mutant failed the checkout-commit assertion inside the write and again after commit. A successor would receive the wrong expected commit for its checkout and could receive the folder-changed refusal. Add this input combination to the release cases and require the cleared hold, both original values and zero references. [State assertions](../../../../src/server/internal/projects/lead_lifecycle_test.go#L141) · [Successor's checkout read](../../../../src/server/internal/projects/create_project.go#L195)

## Grade

9/10 for the pinned callback slice.

## Plan and design checks

By reading, the final plan and its latest plan-review register contain no `UNREVIEWED FIX` entry for item 3. Two post-build scenarios still exercise the callbacks across a client and server. [Review register](round-1-findings.md) · [Post-build scenarios](../plan.md#L369)

- **A1 and A17, checkout evidence.** Confirmed live, a matching release filled both absent commits, preserved a distinct repository projection and rejected unusable optional evidence while freeing the hold. An injected projection update failure rolled back the hold, both commit values and publication. Retrying committed them together. By reading, the successor's start takes the saved value from the selected folder. The paired proof still needs to exercise that start and the folder-changed refusal when a server restore loses the release evidence. [Release cases](../../../../src/server/internal/projects/lead_lifecycle_test.go#L181) · [Rollback case](../../../../src/server/internal/projects/lead_lifecycle_test.go#L243) · [Checkout post-build scenario](../plan.md#L374)
- **A5, A6, A9, A11, A12, A19 and H7, exact release.** Confirmed live, the callback held the repository lock even when no projection changed. Duplicate or stale cleanup preserved the successor's hold, and cleanup for an unknown lead or removed folder produced no change. A folder with the same path on a second machine kept its hold. By reading, Agents owns report correlation, finality, the hold projection and the stop intent. The paired cases still need to show that real process exit precedes release across both restore directions and a lost Welcome, and that the unoffered start runs once. [Repository lock case](../../../../src/server/internal/projects/lead_lifecycle_test.go#L220) · [Fencing cases](../../../../src/server/internal/projects/lead_lifecycle_test.go#L272) · [Reservation design](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L377) · [H7](../../../../docs/specs/2026-11-28-server-authority-on-history-design.md#L164) · [Restore post-build scenario](../plan.md#L375)
- **Branch evidence.** Confirmed live, a reported branch was visible inside the caller's write and after commit, with one project save. A repeat and an omitted branch produced zero references. The builder records that omission can also mean the client withheld an unsafe or unavailable branch. Agents' assembled test owns the historical-start check. By reading, the callback uses parameterized database operations and the Store's fixed error text. [Branch cases](../../../../src/server/internal/projects/lead_lifecycle_test.go#L103) · [Builder explanation](../../../../.foundry/go-rewrite/results/s5-projects-3-build.md#L13) · [Store error handling](../../../../src/server/internal/store/pool.go#L99)
- **Seam 7, bounded publication.** Confirmed live by source search, the pinned revision lacks `link.UseFeedRefresh` and the assembled feed-budget test. By reading, both callbacks publish ordinary per-record saves. The staged handoff calls for one global saved `refresh` per affected Projects topic on marked writes and for replacement watches to open on the committed snapshot. [Callbacks](../../../../src/server/internal/projects/lead_lifecycle.go#L12) · [Seam 7](../../../epics/go-rewrite/sprint-5-seams.md#L21) · [Publication gate](../plan.md#L164)

## PostgreSQL results

I ran the plan's Go selectors on a pinned archive against disposable PostgreSQL 17.12 using the plan's `LGTM_TEST_POSTGRES` option.

| Command | Observed result |
|---|---|
| `go test -json -count=1 ./src/server/internal/projects -run '^Test(ProjectLeadBranch\|ReleaseLeadFolder(FirstCommit\|Fence))$'` | Exit zero. All three named tests and their 21 subtests passed with zero skips. The package printed `ok` in `0.442s`. |
| The combined workstream selector at [plan line 186](../plan.md#L186). | All 24 item 3 cases passed. The combined command printed `FAIL` in `3.964s` and exited 1 on cases outside item 3. |
| `go test -race -count=1 ./src/server/internal/projects` with the focused selector. | Exit zero. The package printed `ok` in `1.394s`. |
| `go test -count=1 ./src/server/internal/projects -skip '^TestCreateProject\|^TestProjectLeadBranch$\|^TestReleaseLeadFolder(FirstCommit\|Fence)$'` | Exit zero. The package printed `ok` in `60.868s`. |
| `go build ./src/server/...` | Exit zero with no diagnostics. |

Each planned mutation ran independently in the scratch copy and exited 1 at a behavior assertion. [Plan mutations](../plan.md#L174)

| Mutation | Confirmed failure |
|---|---|
| Remove the matching-holder predicate. | `DuplicateCleanup` reported that the reservation differed from the expected holder. [Assertion](../../../../src/server/internal/projects/lead_lifecycle_test.go#L302) |
| Save the repository's first commit before checking the holder. | `StaleEvidence` reported that the repository first commit differed from the expected projection. [Assertion](../../../../src/server/internal/projects/lead_lifecycle_test.go#L302) |
| Record the repository's default branch when the report omits it. | `Detached` reported that the checkout acquired a branch and that the write produced one unexpected reference. [Assertions](../../../../src/server/internal/projects/lead_lifecycle_test.go#L131) |

## Checks for the assembled candidate

The sandbox run used the direct database option. The orchestrator owns the exact `deploy/test/with-postgres.sh --` runs for the focused and combined selectors, which use the plan's pinned PostgreSQL image. [Exact commands](../../../../.foundry/go-rewrite/results/s5-projects-3-build.md#L78)

The following commands remain for the orchestrator. The pinned slice lacks the assembled revision 3 routes and fixtures for the real-client scenarios and the feed-budget test.

- Run `deploy/test/with-postgres.sh -- go test -race -count=1 ./src/server/internal/projects ./src/server/internal/api ./src/server/internal/app ./src/linktest`. The Stack plan also gives the precise paired selectors for termination, restart, held starts and repository creation. [Projects host gate](../plan.md#L367) · [Paired process cases](../../go-s5-stack-checks/plan.md#L235) · [Paired restore and repository cases](../../go-s5-stack-checks/plan.md#L312)
- Run `deploy/test/with-postgres.sh -- go test -count=1 ./src/server/servertest -run '^TestServerLinkRevisionThreeFeedBudget$'` when the assembled test exists. Verify the committed mark and readiness, the bound of seven references, the saved refresh keys and the replacement snapshots. The itemized-publication mutation must fail the commit assertion. [Combined proof](../plan.md#L172)
- Run `deploy/test/with-postgres.sh -- bash scripts/check-go.sh` with the reviewed `LGTM_LINK_BASE`, and `deploy/test/checks-s5.sh --cutover <candidate-commit>` on the joint candidate. [Rollout gate](../plan.md#L50)
