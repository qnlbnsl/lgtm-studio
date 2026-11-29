# REVISE

Interrupting the long-path Git helper after it creates its private temporary repository leaves that directory behind.

## Findings

### post-item-2-repair 1 — MINOR

The long-path initializer puts its temporary Git worktree outside the staging tree that the caller retires. By reading, `initLongRepository` relies on a deferred removal in the helper process, and `RunRepositoryInit` kills that process group on cancellation. Confirmed live, a scratch probe supplied a private temporary directory to the real helper and killed its process group once the fallback created its worktree. One `lgtm-git-init-*` directory survived. A timeout during long-path initialization can therefore leave a directory that the caller's staging cleanup cannot reach. Give the caller ownership of the fallback scratch directory so it can retire it after the helper exits or is killed. This is a plan finding under the requirement to retire owned staging contents. [Scratch lifetime](../../../../src/client/internal/folders/make_repository.go#L356) · [Cancellation](../../../../src/client/internal/folders/make_repository.go#L404) · [Staging retirement](../plan.md#L95)

### post-item-2-repair 2 — MINOR

The tests accept a production default that skips both directory flushes. By reading, the implementation uses `(*os.File).Sync` when the option is unset, and the flush regression tests replace that default with an injected implementation. Confirmed live, replacing only the default with a function that returns success without flushing left all six item 2 suites passing, with the same exact-limit skip. In that version the normal call can report facts before the directory entries are durable. Add a native assertion that observes both directory flushes with the option unset. This is a plan finding under the requirement to flush the new directory and the parent before success. [Default and flush calls](../../../../src/client/internal/folders/make_repository.go#L131) · [Injected flush](../../../../src/client/internal/folders/make_repository_test.go#L782) · [Publication rule](../plan.md#L95)

## Grade

8 out of 10.

Task `postbuild-go-s5-client-runner-item-2-repair` has nonce `bbf315`.

## Disposition of the four earlier findings

| Earlier finding | Repair verification |
|---|---|
| 1. Git refuses a valid long path. | Confirmed live, the real helper created one direct child at 6,005 bytes with the expected unborn `main` facts. The held root showed only the published child, and the checkout metadata reader found `main` and no origin or first commit. Ordinary inspection and attachment at this length remain open, as described below. [Long-path test](../../../../src/client/internal/folders/make_repository_test.go#L591) |
| 2. The final root check collapses read failure, mismatch, and cancellation. | Closed at the tested checkpoint. Confirmed live, loss of read access yielded `REPOSITORY_REFUSAL_NOT_READABLE`, replacement yielded `REPOSITORY_REFUSAL_PATH_NOT_USABLE`, and cancellation yielded unknown. The cases left no staging or final entry. [Recheck cases](../../../../src/client/internal/folders/make_repository_test.go#L663) |
| 3. Failed staging setup retains the newly created directory. | Closed for the reported case. Confirmed live, the original `0700` file creation mask left the root empty. The frozen cases also retired the owned entries after open and validation failure and preserved the replacement when ownership was unproved. [Staging cases](../../../../src/client/internal/folders/make_repository_test.go#L727) |
| 4. The tests accept removal of both directory flushes. | The repair catches removal of both flush calls. Confirmed live, the success case observed both directory identities, and a failure at either flush yielded unknown while ordinary inspection could still read the published child. Removing both calls failed the three new assertions. Finding 2 records the remaining gap in coverage of the default path. [Flush cases](../../../../src/client/internal/folders/make_repository_test.go#L782) |

## Post-build scenarios and design checks

By reading, the plan and the latest findings register contain no `UNREVIEWED FIX` entry for item 2. Confirmed live, moving the root after acquiring staging let the real helper initialize in the held directory. The operation returned the fixed path refusal, and neither root retained a staging or final entry. In a separate process, the publication checkpoint observed Git's `HEAD` before signal 9 ended the creator without a result. Ordinary inspection recovered the retained short-path folder as clean unborn `main`. Those probes cover the local filesystem effects. The paired case must still prove the keyed unknown result and attachment on the server. [Findings register](round-1-findings.md) · [Post-build checks](../plan.md#L388) · [Seam 4](../../../epics/go-rewrite/sprint-5-seams.md#L15) · [Acceptance check A17](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L782)

Confirmed live, an interrupted publication at 6,005 bytes also retained `HEAD` and yielded unknown. Public `Inspect` then returned `FOLDER_REFUSAL_NOT_READABLE` on the home-relative input, even though the checkout metadata reader found `main`. The builder disclosed the status limitation. The status code is outside the two reviewed files. The fallback's short Git worktree also differs from the plan's held-worktree initialization, as documented by the builder. [Fallback implementation](../../../../src/client/internal/folders/make_repository.go#L325) · [Builder handoff](../../../../.foundry/go-rewrite/results/s5-runner-2r2-build.md#L20) · [Public inspection](../../../../src/client/internal/folders/inspect.go#L10) · [Status command](../../../../src/client/internal/folders/status.go#L103)

By reading, the two reviewed files retain the local acceptance check A15 controls: name and path screening precede staging, and the helper reduces Git diagnostics to an exit status. Item 2 retains its local part of acceptance check A17: an existing name survives, a proven root move refuses, and the operation can return unknown without a fixed refusal after publication. The history design and the Sprint 5 rulings place restoration and keyed settlement at the client link and server boundary. [Screening and preflight](../../../../src/client/internal/folders/make_repository.go#L45) · [Git diagnostic handling](../../../../src/client/internal/folders/make_repository.go#L335) · [History design](../../../../docs/specs/2026-11-28-server-authority-on-history-design.md#L145) · [Restore ruling](../../../../.foundry/go-rewrite/tasks/s5-seam-check.md#L31)

## Native tests and mutations

Confirmed live in one scratch archive of `75c06be4f77ae45a8c5db76ce070bebc2028b91d` on `sprint-0`, with Go 1.26.0 and Git 2.47.3 on Linux. The native rollout probe initialized a fresh repository and printed `main`. [Plan's native commands](../plan.md#L115)

```sh
go test -race ./src/client/internal/folders ./src/client/internal/runner -run '^TestSprint5(ReservedCheckout|CheckoutClaim|MakeRepository|MakeRepositoryAmbiguity)$' -count=1 -v
go test -race -count=1 -v ./src/client/internal/folders -run '^TestSprint5MakeRepository(LongPath|RootRecheck|StageSetup|FlushesPublication)$'
```

The first command exited 1 because the reserved-checkout test failed outside the two-file scope. `TestSprint5MakeRepository` passed in 4.23 seconds, `TestSprint5MakeRepositoryAmbiguity` passed in 8.44 seconds, and `TestSprint5CheckoutClaim` passed. The 8,193-byte refusal passed. The 8,192-byte case printed `the filesystem cannot hold a checkout at the resolved-path byte boundary` and skipped. The second command printed `PASS` and the folders package reported `ok` in 8.525 seconds. All four repair suites ran and passed. [Boundary case](../../../../src/client/internal/folders/make_repository_test.go#L209) · [Repair tests](../../../../src/client/internal/folders/make_repository_test.go#L591)

| Scratch mutation | Confirmed result |
|---|---|
| Replace exclusive rename with ordinary rename. | Exit 1. `publication replaced the competing directory`. |
| Accept a mismatched expected root. | Exit 1. `creation reached initialization before refusing the input`. |
| Return a fixed initialization refusal after interrupted publication. | Exit 1. `expected unknown without facts or a fixed refusal`. |
| Omit rollback after staging setup fails. | Exit 1. `unexpected number of entries in the fixture directory`. |
| Remove both postpublication flush calls. | Exit 1. `creation returned before flushing both published directories`. |
| Make only the default flush return success without flushing. | Exit 0. All six creation suites passed and the folders package reported `ok` in 21.328 seconds. |

The three plan mutations ran independently and hit their intended assertions. The scratch sources were restored after each trial and the two reviewed files matched the pinned sources. [Plan mutations](../plan.md#L104)

## Checks that still need the composed candidate or native host

The folders test binary cross-compiled for macOS Arm64. Native macOS must run the first selector and the Git rollout commands. The exact-limit case needs a filesystem that admits the fixture. The release command below compiled but printed `[no tests to run]`. The pinned source lacks the paired test and the actual client dispatch for `folder-init`. The PostgreSQL paired case and full gate below remain unrun here and belong to the composed candidate. [Release criterion](../plan.md#L63) · [Native rollout](../plan.md#L115) · [Paired repository check](../../go-s5-stack-checks/plan.md#L291) · [Whole-tree gate](../plan.md#L386)

```sh
go test -race ./src/client/internal/runner -run '^TestSprint5UnbornRelease$' -count=1 -v
deploy/test/with-postgres.sh -- go test -race -count=2 -timeout 40m ./src/linktest -run '^TestSprintFiveRepository$' -v
deploy/test/with-postgres.sh -- bash scripts/check-go.sh
```
