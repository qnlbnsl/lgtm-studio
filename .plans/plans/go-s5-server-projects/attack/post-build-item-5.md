# REVISE

The frozen tests allow a creation command settlement to close the wrong operation if any one of its machine, operation or command checks is removed.

## post-item-5 1 · MINOR

**Plan and check A17.** By reading, the implementation checks the three identifiers together before locking and settling the open creation. The frozen correlation cases vary all three on the report path. The ordinary settlement cases always use matching identifiers, and the settlement mismatch cases vary only the action kind. [Plan requirements](../plan.md#L240) · [Check A17](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L782) · [Settlement query](../../../../src/server/internal/projects/repository_settlement.go#L33) · [Report correlation cases](../../../../src/server/internal/projects/repository_reports_test.go#L358) · [Settlement cases](../../../../src/server/internal/projects/repository_reports_test.go#L329) · [Settlement kind cases](../../../../src/server/internal/projects/repository_reports_test.go#L447)

Confirmed live, both frozen tests passed with each of the three settlement predicates removed independently in a scratch overlay. With two open creations, removing the operation check let an expired settlement carrying the first command and the second operation close the first creation. With the command check removed, a settlement carrying the first operation and the second command closed the first creation. With the machine check removed, a settlement passed with another enrolled machine closed the original creation. A scratch probe rejected all three mismatches on the reviewed code and failed on an unexpected row rewrite with each corresponding mutation.

Add ordinary settlement cases that swap the operation, command and authenticated machine independently. Require all candidate rows to stay unchanged, then settle the correctly matched command and check its original keyed refusal.

## Grade

9/10.

## Creation evidence and post-build checks

I reviewed the five files at commit `656e6276`. The item and the round-one register contain zero entries marked `UNREVIEWED FIX` for item 5. The builder recorded why the two new fixed refusals use the existing stored-reply decoder in `errors.go`. [Review register](round-1-findings.md#L54) · [Builder result](../../../../.foundry/go-rewrite/results/s5-projects-5-build.md#L7) · [Fixed refusals](../../../../src/server/internal/projects/errors.go#L69)

- **A17 and H5–H8.** Confirmed live in Projects, a matching creation report used the captured root after the machine reported a replacement. Contradictory facts got the fixed path refusal. Ordinary settlement produced the required fixed replies, and a report followed by command settlement kept the original successful keyed reply. Both attachment orders preserved identities, saved evidence and the later hold with one membership save. In an additional scratch probe, an actual numbered `RepositoryMade` through the Link route repaired an ordinary interrupted creation within retention. The expired control advanced the mark and left the unknown reply and membership unchanged. Both kept the interrupted ledger outcome and first terminal timestamp. [Post-build scenario](../plan.md#L376) · [Preserved attachment assertions](../../../../src/server/internal/projects/repository_reports_test.go#L629) · [Numbered route](../../../../src/server/internal/link/inbox.go#L182)
- **Seam 7 and atomicity.** Confirmed live, the injected feed failure occurred with the new reply, folder and mark visible inside the write. All rolled back, and retrying the same event number succeeded. A scratch overlay that supplied the staged refresh marker yielded one global save for two attachments, and the itemized publication mutation failed. [Rollback fixture](../../../../src/server/internal/projects/repository_reports_test.go#L545) · [Refresh fixture](../../../../src/server/internal/projects/repository_reports_test.go#L588) · [Seam 7](../../../epics/go-rewrite/sprint-5-seams.md#L21)
- **A15 and A21.** By reading, the new result paths use fixed refusal text and the shared Store error handling. Confirmed live, the seeded removed operation stayed closed for both creation report arms. The paired credential and actual removal-race observations need the assembled candidate. [Error mapping](../../../../src/server/internal/projects/errors.go#L69) · [Store error handling](../../../../src/server/internal/store/feed.go#L52) · [Removed case](../../../../src/server/internal/projects/repository_reports_test.go#L488)

## Test and mutation results

I used the plan's direct `LGTM_TEST_POSTGRES` option with a disposable PostgreSQL 17.12 instance in the sandbox. The frozen test digest matched. Each package test run printed `PASS` and `ok` for `src/server/internal/projects` and exited 0 with zero skips. [Workstream command](../plan.md#L291) · [Item test commands](../../../../.foundry/go-rewrite/results/s5-projects-5-build.md#L18)

| Run | Passing results, including subtests | Package time |
|---|---:|---:|
| Focused item 5 tests | 48 | 3.932 seconds |
| Focused item 5 tests with the race detector | 48 | 6.195 seconds |
| Existing Projects tests | 408 across 43 top-level tests | 75.012 seconds |
| Plan's workstream selector | 118 across seven top-level tests | 12.502 seconds |

The workstream selector matched every case present at the pinned commit. `TestRepositoryMadeRetention` and `TestMakeRepositoryDeferredHistory` belong to item 6 and were absent. The server build and Projects vet check exited 0 with no output.

Each row below is an independent scratch mutation that exited 1 at a frozen test assertion. The expiry-clock mutation is assigned to item 6. [Mutation requirement](../plan.md#L260) · [Expiry and lock-wait proof](../plan.md#L277)

| Mutation | First failing observation |
|---|---|
| Drop operation, command, machine or kind correlation on the report path. | The report rewrote an operation at lines 374, 373 or 383 respectively. Without the kind fence the numbered report failed to commit at line 396. |
| Use the current machine Facts root. | A contradictory success failed to store the fixed refusal at line 292. |
| Overwrite the checkout's saved first commit on path reuse. | The saved first-commit and hold assertion failed at line 696. |
| Drop either legacy Look kind fence. | The report failed to advance the mark at line 438, or the settlement failed to commit at line 471. |
| Publish individual repository saves under a marked hook. | An unexpected feed reference appeared at line 622. |
| Use the transaction-start time for the terminal stamp, or omit the report row lock. | The stamp preceded the observed lock wait at line 542, or attachment began before the lock was available at line 532. |

All mutation assertion lines refer to [the frozen Projects test file](../../../../src/server/internal/projects/repository_reports_test.go).

## Checks for the assembled candidate

The pinned tree lacks the application composition and paired creation cases. The orchestrator owns the real client checkout and restore, the fresh inventory cutoff, the live refresh selector, and the whole-tree run with the reviewed `LGTM_LINK_BASE`. The following commands remain unrun in this sandbox. [Composition and host gates](../plan.md#L365) · [Paired gate](../../go-s5-stack-checks/plan.md#L312)

```sh
deploy/test/with-postgres.sh -- go test -json -count=1 ./src/server/internal/app -run '^TestCreateRepositoryIntegratedReport$'
deploy/test/with-postgres.sh -- go test -race -count=2 -timeout 40m ./src/linktest -run '^(TestSprintFive(SnapshotControl|HeldStarts|HistoryEffects|Repository|HarnessChoices)|TestServerAuthorityOnHistory.*|TestSprintFour.*)$'
deploy/test/with-postgres.sh -- go test -race -count=1 ./src/server/internal/projects ./src/server/internal/api ./src/server/internal/app ./src/linktest
deploy/test/with-postgres.sh -- bash scripts/check-go.sh
```
