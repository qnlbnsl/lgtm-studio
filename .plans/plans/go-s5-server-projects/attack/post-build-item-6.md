# REVISE

The frozen tests stay green if deferred settlement stops checking the stored command identifier.

## post-item-6 1 · MINOR

**Plan and check A17.** By reading, the deferred write matches the operation, command and authenticated machine before saving a marker. The frozen fixture supplies the matching command every time it defers a settlement. It checks machine isolation at the inventory cutoff, after the markers have been saved. [Settlement correlation](../../../../src/server/internal/projects/repository_settlement.go#L22) · [Frozen settlement input](../../../../src/server/internal/projects/repository_history_test.go#L222) · [Cutoff isolation assertion](../../../../src/server/internal/projects/repository_history_test.go#L87) · [Plan transition rules](../plan.md#L240) · [Check A17](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L782)

Confirmed live, the plan's nine tests and 120 subtests passed with the command comparison removed from the deferred write. The full Projects package also passed all 47 tests and 420 subtests with that mutation and zero skips. In a scratch probe, two open creations on one machine supplied one operation identifier and the other creation's command identifier. The reviewed code left both unmarked. The mutation marked the wrong operation and failed the probe's unmarked-row assertion. The next inventory cutoff would close that operation as unknown. [Cutoff update](../../../../src/server/internal/projects/repository_history.go#L12)

Add a mismatched-command case to the deferred settlement test. Require both operations to remain open and unmarked through the cutoff, then settle the correctly matched command and require only its operation to receive a marker.

## Grade

9/10.

## Cutoff and retention evidence

I reviewed commit `94456f86` against `79f677c6`. The diff changes the two implementation files. The frozen test file predates that diff and matches its recorded SHA-256 (Secure Hash Algorithm 256-bit) digest. The plan and latest review register identify zero `UNREVIEWED FIX` entries for item 6. [Builder result](../../../../.foundry/go-rewrite/results/s5-projects-6-build.md#L9) · [Review register](round-1-findings.md#L57) · [Item 6 completion criterion](../plan.md#L198)

- **A17, H5–H8 and H13.** Confirmed live in Projects, markers retained their known or missing outcome through a Store reopen. A matching numbered report applied before the directly invoked cutoff and kept its keyed success. The cutoff returned the fixed unknown reply for the other marked operations on that machine, including deferred expired and unsupported outcomes. Ordinary expired and unsupported settlements returned the fixed command-not-taken reply. The original Look mapping passed. The repeated cutoff preserved the first terminal timestamp, the unmarked operation and the other machine's marker. [Cutoff fixture](../../../../src/server/internal/projects/repository_history_test.go#L18) · [Post-build scenario](../plan.md#L376)
- **A17 and the 24-hour boundary.** Confirmed live, late success reused the manually attached repository and folder. A late refusal after the fresh cutoff updated the original keyed reply. Both kept the first terminal timestamp. Reports at and after expiry left the operation and folders unchanged. A numbered report blocked on the operation lock across expiry, then advanced the mark with zero new memberships. Both report-versus-retirement orderings deleted the held pair together, with one membership when the report won and zero when retirement won. [Late evidence tests](../../../../src/server/internal/projects/repository_history_test.go#L122) · [Lock-wait and retirement tests](../../../../src/server/internal/projects/repository_history_test.go#L323)
- **Seam 7 and the write boundary.** Confirmed live, saving the markers and applying the cutoff recorded zero feed references in the Projects fixture. By reading, both changes use the supplied Store transaction and return its write errors. The report samples the database clock after locking the operation. Retirement deletes the operation and held receipt in one transaction under the receipt lock. The keyed reply uses the existing fixed failure text. [Marker write](../../../../src/server/internal/projects/repository_settlement.go#L22) · [Cutoff write](../../../../src/server/internal/projects/repository_history.go#L12) · [Post-lock clock](../../../../src/server/internal/projects/repository_reports.go#L44) · [Paired deletion](../../../../src/server/internal/store/receipts.go#L157) · [Keyed unknown reply](../../../../src/server/internal/projects/errors.go#L89) · [Seam 7](../../../epics/go-rewrite/sprint-5-seams.md#L21)

## PostgreSQL runs and planned mutations

Both baseline runs used the repository's disposable PostgreSQL launcher in the sandbox. Each printed `PASS` and `ok` for `src/server/internal/projects` and exited zero with zero skips. [Workstream command](../plan.md#L291) · [Mutation requirements](../plan.md#L279)

| Run | Named passes | Package time |
|---|---:|---:|
| The plan's Workstream 2 selector. | 9 tests and 120 subtests. | 60.308 seconds. |
| `TestMakeRepositoryDeferredHistory` and `TestRepositoryMadeRetention` with the race detector. | 2 tests and 9 subtests. | 18.148 seconds. |

Both planned mutations ran independently in the scratch copy and exited 1 at frozen assertions. Ordinary settlement during admission failed the open-marker assertion in `SettlementThroughCutoff`. Sampling transaction-start time failed `WaitsAcrossExpiry` by rewriting the operation and creating one repository and one folder. [Open-marker assertion](../../../../src/server/internal/projects/repository_history_test.go#L45) · [Post-expiry assertions](../../../../src/server/internal/projects/repository_history_test.go#L345)

## Paired and whole-tree checks pending on the assembled candidate

By reading, the pinned application still registers the legacy Look hooks, and the pinned Link defer field is staged. The Projects fixture calls the cutoff under a machine lock. The assembled revision 3 candidate is required to observe the authenticated stream's fresh inventory, the ledger outcome across restore, retained replay ordering, lost Welcome and obsolete inventory exclusion, and the feed references under Link's marked context. Link and Stack Checks own those observations. The orchestrator runs these pending commands on the assembled candidate. [Pinned composition entry point](../../../../src/server/internal/app/projects_hooks.go#L12) · [Builder's assembly boundary](../../../../.foundry/go-rewrite/results/s5-projects-6-build.md#L80) · [Projects host gates](../plan.md#L365) · [Paired gate](../../go-s5-stack-checks/plan.md#L312)

```sh
deploy/test/with-postgres.sh -- go test -json -count=1 ./src/server/internal/app -run '^TestCreateRepositoryIntegratedReport$'
deploy/test/with-postgres.sh -- go test ./src/server/internal/link ./src/server/servertest -count=1 -v -run TestServerLinkRevisionThree
deploy/test/with-postgres.sh -- go test -race -count=2 -timeout 40m ./src/linktest -run '^(TestSprintFive(SnapshotControl|HeldStarts|HistoryEffects|Repository|HarnessChoices)|TestServerAuthorityOnHistory.*|TestSprintFour.*)$'
deploy/test/with-postgres.sh -- go test -race -count=1 ./src/server/internal/projects ./src/server/internal/api ./src/server/internal/app ./src/linktest
deploy/test/with-postgres.sh -- bash scripts/check-go.sh
```

The whole-tree command uses the reviewed `LGTM_LINK_BASE`.
