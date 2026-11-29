# SHIP

The frozen tests accept a holder index that lets one lead hold two checkouts with saved first commits.

I reviewed Projects item 1 on `sprint-0` at `9daa828c`, against `8099d04e`. The task identifier is `postbuild-go-s5-server-projects-item-1` and the nonce is `6e8ea9`. The three test files matched the frozen checksums. [Assignment](../../../../.foundry/go-rewrite/tasks/postbuild-go-s5-server-projects-item-1.md#L3) · [Builder result](../../../../.foundry/go-rewrite/results/s5-projects-1-build.md)

## Findings

### post-item-1 1, MINOR. The holder test covers only checkouts with absent first commits.

The plan requires uniqueness for every non-null holder. By reading, the reviewed index meets that rule. The duplicate-holder fixture leaves `first_commit` absent on every row, and the index test accepts any predicate on an otherwise valid holder index. [Plan](../plan.md#L86) · [Migration](../../../../src/server/internal/projects/migrations/0002_sprint_five.sql#L18) · [Holder fixture](../../../../src/server/internal/projects/sprint_five_schema_test.go#L34) · [Index assertion](../../../../src/server/internal/projects/sprint_five_schema_test.go#L180)

Confirmed live, adding `AND first_commit IS NULL` to the holder predicate kept every item 1 test and the entire Projects race suite green. A direct PostgreSQL probe then inserted two checkouts with distinct saved commits and the same lead identifier. Both inserts succeeded. Add a duplicate-holder case for checkouts with saved commits and a case pairing a saved commit with an absent one. Require PostgreSQL error `23505` for both.

### post-item-1 2, MINOR. The documented holder mutation command omits the migration setup.

The plan requires the mutation to fail the duplicate-holder assertion. By reading, the schema is installed inside the `Manifest` subtest. The handoff selects `UniqueHolder` alone, so Go omits `Manifest`. Confirmed live, the handoff selector fails on the unmodified candidate at the missing-column assertion. Selecting `HistoricalReferences` alone has the same setup dependency. A reviewer could remove the index and mistake the setup failure for proof that the duplicate-holder assertion caught the mutation. [Plan](../plan.md#L89) · [Setup and assertions](../../../../src/server/internal/projects/sprint_five_schema_test.go#L17) · [Handoff command](../../../../.foundry/go-rewrite/results/s5-projects-1-build.md#L46)

Apply the manifest in the parent fixture and retain the repeat-application check in `Manifest`. Until setup moves, select `Manifest` alongside the assertion under mutation.

## Grade

8/10.

## Schema and startup checks

By reading, the final plan and its latest findings register contain no `UNREVIEWED FIX` entry for item 1. The checkout-evidence and removal scenarios still have item 1 storage checks. [Plan post-build checks](../plan.md#L369) · [Latest findings register](round-1-findings.md)

- **A1 and A17, decision 17 of November 28, 2026.** Confirmed live through the signed folder-report fixture, three checkouts with the same origin kept two distinct first commits and one absent commit. Reattaching the same paths preserved each saved observation and the repository projection. By reading, the insert binds the checkout's observation in the existing transaction under the reporting machine lock and propagates errors. [Decision](../decisions.md#L25) · [Attachment write](../../../../src/server/internal/projects/reports.go#L160) · [Signed report test](../../../../src/server/internal/projects/sprint_five_schema_test.go#L231)
- **A21 and seam 11.** Confirmed live, a held folder could be deleted while the project kept its project, folder, machine, repository and lead identifiers. Deleting its repository was refused with `23503`. Applying the manifest twice recorded version 2, and the normal application startup test observed version 2 and the Projects tables when ready. [Historical references](../../../../src/server/internal/projects/sprint_five_schema_test.go#L47) · [Application migration](../../../../src/server/internal/app/start.go#L181) · [Startup assertion](../../../../src/server/internal/app/projects_test.go#L289)
- **A17 and the storage prerequisite for H5–H8.** Confirmed live, PostgreSQL accepted open, deferred, unknown, succeeded and failed creations, and refused invalid combinations of captured inputs, replies, failures, deferred outcomes and retention times. The index tests confirmed ascending byte order for checkout selection and machine lookup across open and unknown operations. The existing inspect and add storage and settlement cases passed. [State constraints](../../../../src/server/internal/projects/migrations/0002_sprint_five.sql#L23) · [Creation fixtures](../../../../src/server/internal/projects/sprint_five_schema_test.go#L106) · [Index checks](../../../../src/server/internal/projects/sprint_five_schema_test.go#L177)

## PostgreSQL test results

I ran the Go commands in the sandbox against disposable PostgreSQL 17.12 through the plan's `LGTM_TEST_POSTGRES` option. Each unmodified run below exited zero with zero skips. The workstream selector at plan line 186 ran `TestSprintFiveProjectSchema` and all its subtests. Its other nine names belong to items 2 and 3. [Workstream test command](../plan.md#L186) · [Item 1 handoff commands](../../../../.foundry/go-rewrite/results/s5-projects-1-build.md#L37)

| Selection | Observed package output |
|---|---|
| Workstream selector, with all six schema subtests including `AttachmentEvidence`. | `ok` for Projects in `1.646s`. |
| The five schema subtests selected by the item 1 handoff command. | `ok` for Projects in `0.151s`. |
| `TestProjectStartupAndFixedRefusals/Migration`. | `ok` for the application in `1.728s`. |
| `TestSprintFiveProjectSchema`, `TestProjectMigration` and `TestProjectStorageConstraints`. | `ok` for Projects in `3.124s`. |
| `go test -race -json -count=1 ./src/server/internal/projects ./src/server/internal/app`. | `ok` for Projects in `106.994s` and the application in `251.983s`. |

With `Manifest` selected, the clean candidate passed both mutation controls. Removing the unique index made `UniqueHolder` fail at line 45 because the duplicate insert succeeded and the test expected `23505`. Removing the repository foreign key made `HistoricalReferences` fail at line 63 on insertion with a missing repository. Replacing `ON DELETE RESTRICT` with `ON DELETE CASCADE` made that test fail at line 78 on deletion, where it expected `23503`. All three mutations exited 1. [Holder assertion](../../../../src/server/internal/projects/sprint_five_schema_test.go#L45) · [Foreign-key assertion](../../../../src/server/internal/projects/sprint_five_schema_test.go#L63) · [Deletion assertion](../../../../src/server/internal/projects/sprint_five_schema_test.go#L78)

The orchestrator owns the pinned PostgreSQL wrapper runs and the assembled paired check, `deploy/test/with-postgres.sh -- go test -race -count=1 ./src/server/internal/projects ./src/server/internal/api ./src/server/internal/app ./src/linktest`. The whole-tree command `deploy/test/with-postgres.sh -- bash scripts/check-go.sh` and private-stack command `deploy/test/checks-s5.sh --cutover <candidate-commit>` require the joint revision 3 candidate. The paired checkout release after restore, lost report recovery, live machine removal and owner journey remain unverified by this item review. [Host gates and post-build scenarios](../plan.md#L367)
