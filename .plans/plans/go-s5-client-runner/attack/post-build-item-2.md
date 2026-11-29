# REVISE

The client refuses a valid 6,005-byte repository path even though the filesystem can create the requested child, because Git resolves the held working directory back to a long absolute path.

## Findings

### post-item-2 1 — MAJOR

The real initializer and the filesystem accept different sets of paths below the 8,192-byte limit. Confirmed live on Linux, a directory-descriptor-relative probe created and removed the requested child at 6,005 bytes. The unchanged initializer returned `REPOSITORY_REFUSAL_INITIALIZATION_FAILED` at that path and succeeded at a short path. Git 2.47.3 reproduced the long-path error directly with `fatal: Cannot access work tree`. A second root at 6,100 bytes with 409 components also passed the child probe, but `os.Getwd` failed there before Git ran. By reading, the helper converts its held working directory to an absolute path and passes explicit workspace settings that Git resolves again. The exact-limit test substitutes an initializer that always fails and checks only that it was called. Keep initialization anchored to the held directory through the Git invocation and test real initialization, publication, and inspection at a long path the native filesystem can create. Tie this to acceptance check A17 and the plan's path limit. [Helper setup](../../../../src/client/internal/folders/make_repository.go#L247) · [Git invocation](../../../../src/client/internal/folders/make_repository.go#L268) · [Boundary test](../../../../src/client/internal/folders/make_repository_test.go#L218) · [Item 2 plan](../plan.md#L93) · [Acceptance check A17](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L782)

### post-item-2 2 — MINOR

The final root check maps read failures and cancellation to the fixed path-unusable refusal reserved for a proven mismatch. Confirmed live, removing the client's read access to the same directory at the prepublication checkpoint returned `REPOSITORY_REFUSAL_PATH_NOT_USABLE`. Canceling the context at that checkpoint returned the same refusal. Both runs retired staging and left no final entry. By reading, `repositoryRootMatches` collapses open and stat errors into `false`, and the explicit cancellation check runs later. Preserve the recheck outcome so lost read access returns `REPOSITORY_REFUSAL_NOT_READABLE`, a proven identity mismatch returns `REPOSITORY_REFUSAL_PATH_NOT_USABLE`, and cancellation follows the error path. Tie this to the plan's refusal and prepublication rules. [Root check and cancellation](../../../../src/client/internal/folders/make_repository.go#L88) · [Boolean recheck](../../../../src/client/internal/folders/make_repository.go#L145) · [Refusal rules](../plan.md#L91)

### post-item-2 3 — MINOR

The staging setup can leave a directory behind when creation succeeds and opening or validating it fails. Confirmed live under a process file creation mask of `0700`, the client returned `REPOSITORY_REFUSAL_INITIALIZATION_FAILED` and left one mode-`0000` directory under the root. By reading, cleanup is installed only after the staging function returns an open descriptor. Cover partial staging setup with ownership-safe rollback and preserve any entry whose identity cannot be established. Tie this to the plan's rule for retiring owned staging contents. [Cleanup registration](../../../../src/client/internal/folders/make_repository.go#L73) · [Staging open and validation](../../../../src/client/internal/folders/make_repository.go#L166) · [Retirement rule](../plan.md#L95)

### post-item-2 4 — MINOR

The frozen tests accept a version that omits both required directory flushes. Confirmed live, removing `stage.Sync()` and `root.Sync()` from the postpublication condition kept both item 2 suites green with the same filesystem skip. In that version a client can report success after the rename without waiting for either flush. A machine power loss after the report can then leave the saved folder without its directory entry. Add a test that observes both successful flushes before facts return and exercises a flush failure as unknown with the published folder preserved. Tie this to the plan's publication verification rule. [Flush and verification](../../../../src/client/internal/folders/make_repository.go#L114) · [Postpublication assertions](../../../../src/client/internal/folders/make_repository_test.go#L400) · [Publication rule](../plan.md#L95)

## Grade

7 out of 10.

## Post-build scenarios and scope

By reading, the item text and latest findings register contain no entry marked `UNREVIEWED FIX` for item 2. The post-build table still calls for moving the root during staging and losing the client after publication. Confirmed live, a scratch probe moved the root after staging was opened and before it ran the real Git helper. Git initialized successfully in the held directory. The operation returned the fixed path refusal and neither root contained a final or staging entry. A separate scratch process reached the postpublication checkpoint with Git `HEAD` visible and was then killed with signal 9. It returned no result. Ordinary folder inspection reopened the retained child and reported clean `main` with no first commit in the fixture's Git repository. The frozen callback test separately returned unknown with neither facts nor a fixed refusal. The actual client's result and server-side attachment require the paired candidate. [Findings register](round-1-findings.md#L45) · [Post-build checks](../plan.md#L388) · [Checkpoint seam 4](../../../epics/go-rewrite/sprint-5-seams.md#L15) · [Frozen callback test](../../../../src/client/internal/folders/make_repository_test.go#L400)

By reading, the two native rename implementations use their exclusive flags. The successful report fields match item 2. The name and canonical joined path pass the supplied filter before staging, and raw helper diagnostics are discarded. These are the relevant local parts of A15 and A17. The server authority rules and the Sprint 5 restore ruling govern the receipt and attachment outside these files. The builder's handoff explains the known check-to-rename window and the native path fixture limit. [Linux publication](../../../../src/client/internal/folders/publish_linux.go#L5) · [macOS publication](../../../../src/client/internal/folders/publish_darwin.go#L5) · [Screening](../../../../src/client/internal/folders/make_repository.go#L43) · [Success fields](../../../../src/client/internal/folders/make_repository.go#L122) · [Diagnostic handling](../../../../src/client/internal/folders/make_repository.go#L278) · [History design](../../../../docs/specs/2026-11-28-server-authority-on-history-design.md#L145) · [Builder handoff](../../../../.foundry/go-rewrite/results/s5-runner-2-build.md)

## Native tests and mutations

Confirmed live from an archive of `41b1bc116557b5550e9d1a1075a6f9c53bbecb1d`, using Go 1.26.0 and Git 2.47.3 on Linux. Native `git init --initial-branch=main` succeeded and `git symbolic-ref --short HEAD` printed `main`.

```sh
go test -race ./src/client/internal/folders ./src/client/internal/runner -run '^TestSprint5(ReservedCheckout|CheckoutClaim|MakeRepository|MakeRepositoryAmbiguity)$' -count=1 -v
```

`TestSprint5MakeRepository` printed `PASS` in 4.20 seconds and `TestSprint5MakeRepositoryAmbiguity` printed `PASS` in 8.44 seconds. Together they had 34 passing leaves and one skip. The 8,193-byte case passed. The 8,192-byte case printed `the filesystem cannot hold a checkout at the resolved-path byte boundary`. A separate directory-descriptor-relative creation at exactly that length returned `ENAMETOOLONG`. `TestSprint5CheckoutClaim` passed. The combined command exited 1 because `TestSprint5ReservedCheckout` failed outside the four-file review scope. The runner package printed `ok` in 1.027 seconds. [Native selector](../plan.md#L115)

The three planned mutations each exited 1 in the targeted race-enabled test. Replacing exclusive rename with ordinary rename printed `publication replaced the competing directory`. Removing the expected-root comparison printed `creation reached initialization before refusing the input`. Substituting a fixed initialization refusal after the postpublication callback printed `expected unknown without facts or a fixed refusal`. The separate flush-removal mutation exited 0 in both item 2 suites. The four reviewed files in the scratch copy matched the pinned commit after restoration. [Mutation rules](../plan.md#L104) · [Competing creator assertion](../../../../src/client/internal/folders/make_repository_test.go#L390) · [Root mismatch assertion](../../../../src/client/internal/folders/make_repository_test.go#L149) · [Unknown outcome assertion](../../../../src/client/internal/folders/make_repository_test.go#L400)

## Host observations still due

The macOS Arm64 test binary cross-compiled. Native macOS execution of the same selector and Git rollout probe, and the exact-limit case on a filesystem that admits it, remain due. The pinned source lacks `TestSprint5UnbornRelease`, the actual client helper dispatch, and `TestSprintFiveRepository`. The item 7 release selector, the paired repository check with PostgreSQL, and the whole-tree gate remain due on the composed candidate. The scratch process probe covered the local filesystem effect of process death. The paired check must still observe the original keyed unknown outcome and subsequent attachment. [Item 2 done criteria](../plan.md#L63) · [Native rollout](../plan.md#L117) · [Paired checks](../../go-s5-stack-checks/plan.md#L291) · [Whole-tree gate](../plan.md#L386)

```sh
go test -race ./src/client/internal/runner -run '^TestSprint5UnbornRelease$' -count=1 -v
deploy/test/with-postgres.sh -- go test -race -count=2 -timeout 40m ./src/linktest -run '^TestSprintFiveRepository$' -v
deploy/test/with-postgres.sh -- bash scripts/check-go.sh
```


Optional draft to start the project journal. On 2026-11-28, the repository creation review at `41b1bc11` found that Git refused a 6,005-byte path the filesystem could create. A process-death probe recovered the just-published repository through ordinary inspection.
