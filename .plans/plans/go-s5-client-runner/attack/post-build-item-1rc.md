# SHIP

Cross-vendor note: the tests were written by a Codex worker and the builder was a Claude worker. Two reviewers of the other vendor could not complete this review, so I, a Claude reviewer, did it, and the cross-vendor rule is not met. I was the harder for it.

The repair closes the finding of `post-build-item-1.md`: facts read from Git metadata that the checkout no longer uses are refused at start and omitted at release. The top finding is that the frozen tests accept an implementation that compares only the resolved paths, because the source recheck already catches every swap the tests make.

## post-item-1rc 1 (MINOR, plan)

The frozen substitution test cannot tell the new identity comparison from a path comparison.

Evidence: the frozen case moves a `.git` file that points to a different metadata folder, so the resolved Git folder path differs (`reserved_test.go:303`). I replaced `sameAssociation` in a scratch copy with a comparison of the resolved paths only, and the whole `TestSprint5ReservedCheckout` selector passed, as did my own probes. I also removed the final re-check of the `.git` entry inside `checkoutAssociationAt` (`checkout.go`, the block marked "The entry must still be the one whose target was resolved"), and every frozen case passed again. Each layer is real, since my probe that moves another repository's metadata folder onto the same path failed only when the identity comparison and the source recheck were both removed. The frozen tests exercise neither layer alone.

Failure scenario: a later change drops the inode comparison of the Git folder or the second `.git` stat, and nothing turns red. The same-path swap, an in-tree `.git` folder swap and a swap between two linked worktrees stay refused only through the other layer.

Fix: add a frozen case that moves a different metadata folder onto the same path, as the builder's own probe did. Do the same for an in-tree `.git` folder and for a linked worktree. The builder's result file already names this gap.

## post-item-1rc 2 (MINOR, A1 and plan)

The association is compared only inside one observation. It is not carried from the start to the release.

Evidence: `Reserved` holds `Dir`, `Path`, `Branch` and `Unborn` (`reserved.go`, top), and `FirstCommitAtRelease` resolves a fresh association with no comparison to the start. In a scratch probe I opened an unborn checkout with a separate Git folder. I then rewrote its `.git` file to name another repository's metadata, which has a different first commit, and called `FirstCommitAtRelease` with no race. It returned the other repository's first commit.

Failure scenario: something between the start and the release repoints the checkout's `.git` entry. The release then reports a commit that does not belong to the checkout the owner reserved, and the server could save it as the repository identity. The plan says the release rechecks "the same checkout", and the spec's evidence rule for a reserved folder is a first commit that matches the one the start verified (A1, line 555 of the design).

Fix: this is hardening, not a race. At open, keep the identity of the `.git` entry and of the Git and common folders in `Reserved`. At release, require that the resolved association matches it. Allow a release that finds the same folders with new commits, because a commit in place keeps the folder identities.

## What I checked

1. Check 1 (places no reviewer read). The plan has no `UNREVIEWED FIX` marker, and the registers in `attack/` have no section "Not reviewed before the build" for item 1 or this repair. The plan's post-build rows for item 1 are covered by the frozen cases `same commit symlink redirect` and `descriptor survives same commit replacement`, which pass. The native launch and recovery rows belong to later items.
2. Check 2 (code against plan). The start refuses with FOLDER_CHANGED when the association differs. The release omits the optional first commit. The checkpoint stays where the test writer put it. No production caller sets `reservedCheckoutBeforeVerifyKey`. I found no difference from "Done when" or the builder's result file.
3. Check 3 (tests and mutations). Dropping the association comparison from the final verification fails both frozen cases: `reserved_test.go:108` and `:129` (builder's lines, which I reproduced on the start case: "changed Git metadata must refuse the start, got reason 0 and checkout present true"). The path-only mutation and the missing second `.git` stat pass, which is finding 1. The plan's three claim mutations belong to the earlier build of `claims.go` and were reviewed in `post-build-item-1.md`.
4. Check 4 (defects). I read every new descriptor path in `checkoutAssociationAt`, `openFolderDirectoryAt`, `linkedWorktree` and `reservedCheckoutAssociation` for leaks. Each opened file is closed by `readOpenedFile` or a defer, and the duplicated descriptor of the held directory is consumed by the discovery that receives it. No secret reaches an error text. Git is still run only through `runFolderGit`, which clears inherited Git variables. A `.git` file replaced with a same-content file during verification is refused, which is a safe false refusal. A relative linked-worktree back-reference resolves as before: the relative probe opens on both `8a5e6674` and `14b59fc9`.
5. Check 5 (design). I tied findings to A1 and to the plan. The repair raises no point against H1 to H13 and asks for no upgrade path.

## Probes in a scratch copy

All in a scratch copy of `HEAD`, removed afterwards. Substitution at the checkpoint:

| Probe | Result |
|---|---|
| In-tree `.git` folder swapped for another repository's | Control opens. Swap gives FOLDER_CHANGED (reason 6). |
| Separate metadata folder swapped at the same path | Control opens. Swap gives FOLDER_CHANGED. |
| Linked worktree `.git` file pointed at a sibling worktree | Control opens. Swap gives FOLDER_CHANGED. |
| Relative `gitdir:` pointer, and a relative linked-worktree back-reference | Open, as on the old revision. |

## Test output

Run in a scratch copy of `fdb2a5c6` with `GOFLAGS=-buildvcs=false`, Go 1.26.0, Git 2.47.3, Linux:

```text
go test -race -count=1 ./src/client/internal/folders/...        ok  27.6s
go test -race -count=1 ./src/client/internal/runner -run TestSprint5CheckoutClaim    ok
go vet ./src/client/internal/folders/                            clean
gofmt -l src/client/internal/folders                             empty
```

All 17 subtests of `TestSprint5ReservedCheckout` passed, including the four of `Git metadata during verification`. The frozen digests of `reserved_test.go` and `claims_test.go` still match. I could not run macOS, the paired suite or the whole-tree gate, so the orchestrator runs those on the host.

## Grade

8 out of 10.
