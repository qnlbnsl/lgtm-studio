# REVISE

The client can accept a start against stale first-commit evidence when the repository's Git metadata changes during verification and the held working directory stays in place.

## post-item-1 1 (MAJOR, A1 and plan)

The start and release checks verify the directory identity but can accept facts from a Git directory that the checkout no longer uses. By reading, discovery checks for a `.git` entry on the held descriptor, resolves its target by path and then drops that entry from the evidence. The final check verifies sources under the resolved target and the identity of the held working directory. It never rechecks the link between them. [Discovery](../../../../src/client/internal/folders/checkout.go#L211) · [Git directory resolution](../../../../src/client/internal/folders/checkout.go#L247) · [Source recheck](../../../../src/client/internal/folders/checkout.go#L766) · [Final reservation check](../../../../src/client/internal/folders/reserved.go#L116)

Confirmed live in a Linux scratch copy with a checkpoint after the Git facts read. The fixture changed a checkout with a separate Git directory to metadata with a different first commit while keeping the working directory in place. `OpenReserved` returned a held directory and reason 0 for the old commit. A fresh open with the old expected commit returned `FOLDER_CHANGED`. The corresponding release case returned the old first commit from the detached metadata, which could be saved as repository identity during release. The unchanged controls succeeded. [Release evidence](../../../../src/client/internal/folders/reserved.go#L52) · [Contract for start and release](../../../../src/contracts/proto/lgtm/link/v1/agents.proto#L9) · [Item 1](../plan.md#L72)

Resolve checkout metadata from the held directory and include the identity of the `.git` entry and its resolved Git directories in the final verification. If the association changed, refuse the start with `FOLDER_CHANGED` or omit the optional release evidence. Add a timed substitution case with distinct first commits and an unchanged control.

## post-item-1 2 (MINOR, plan)

The frozen claim suite accepts an implementation that retires the claim when an append returns zero with no error. By reading, the suite covers a failed append returning `(0, error)` and a successful append returning `(17, nil)`. Confirmed live, removing the zero-number check let all three claim subtests pass. A regression that treats `(0, nil)` as a durable release would let another start claim the same folder before any cleanup report had a number. Add a `(0, nil)` case that requires an error and checks that the claim stays held until a later positive number. The reviewed implementation already retains the claim in this case. [Claim implementation](../../../../src/client/internal/runner/claims.go#L41) · [Frozen claim assertions](../../../../src/client/internal/runner/claims_test.go#L75) · [Numbering requirement](../plan.md#L80)

## Post-build checks and test output

By reading, the plan and the latest findings register contain no `UNREVIEWED FIX` entry for item 1. The register ties the launch-time substitution to items 1 and 5, with the native proof assigned to item 9. Confirmed live, the local descriptor kept the original directory after a same-commit clone took its saved name. The same-commit symlink failed with `FOLDER_CHANGED`, and the unchanged checkout opened. [Findings register](round-1-findings.md#L16) · [Local substitution and redirect cases](../../../../src/client/internal/folders/reserved_test.go#L86) · [Native proof](../plan.md#L370)

Confirmed live on Linux at `5d69eff1`, using Git 2.47.3 and Go 1.26.0. Both frozen test digests matched. The plan's command ran all 17 reservation subtests and all 3 claim subtests, with exit 0. The two repository creation tests belong to item 2 and were absent at this revision. [Plan command](../plan.md#L115)

```sh
go test -race ./src/client/internal/folders ./src/client/internal/runner -run '^TestSprint5(ReservedCheckout|CheckoutClaim|MakeRepository|MakeRepositoryAmbiguity)$' -count=1 -v
```

```text
PASS
ok   github.com/qnlbnsl/lgtm-studio/src/client/internal/folders   1.708s
PASS
ok   github.com/qnlbnsl/lgtm-studio/src/client/internal/runner    1.031s
```

| Planned mutation, tried independently | Observed output |
|---|---|
| Remove the physical identity comparison. | Exit 1. `physical_alias` failed at `claims_test.go:17` because a conflicting start was accepted before cleanup. |
| Remove the saved path comparison. | Exit 1. `replacement_at_held_path` failed at `claims_test.go:42` because a conflicting start was accepted before cleanup. |
| Retire the claim before the cleanup append. | Exit 1. `same_path` failed at `claims_test.go:31` because group exit without a numbered release let the next start claim the directory. |

After restoring the scratch sources, `go test -race -count=1 ./src/client/internal/folders ./src/client/internal/runner` exited 0 and printed `ok` for both packages.

The native launch and recovery selector, `go test -race ./src/client/internal/link -run '^TestSprint5(OpenedDirectoryLaunch|NativeRecoveryBeforeDial)$' -count=1 -v`, printed `testing: warning: no tests to run`. Those scenarios require the later guard, session and link integration. Native macOS verification, the paired PostgreSQL command `deploy/test/with-postgres.sh -- go test -race ./src/linktest -count=2 -v` and the whole-tree gate `deploy/test/with-postgres.sh -- bash scripts/check-go.sh` remain host checks for the integrated candidate. The deployed adapter check remains with the owner. [Integrated verification](../plan.md#L384)

## Grade

7 out of 10.
