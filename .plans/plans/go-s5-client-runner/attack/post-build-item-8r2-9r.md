REVISE.

# Post-build review of the repository lifetime and approved inventory repairs

Task identifier: `postbuild-go-s5-client-runner-item-8r2-9r`. Nonce: `5e3f7e`. The interface did not expose which model the requested alias `gpt-daybreak-blue-latest` resolved to. The requested effort was high. I did not build this code or write its tests.

The top finding is that repeated requested scans can overtake every approved inventory capture, so the current stream can withhold `AgentStarts` and remain unready without a bound.

## Findings

### post-item-8r2-9r 1 — MAJOR — H1 and plan item 9

The approved inventory has no finite path to `AgentStarts` when newer scans keep committing.

Evidence: `publishApprovedReports` retries its HarnessesFound capture without a count or scheduling boundary whenever `errInventoryOvertaken` is returned at `src/client/internal/link/sprint5_inventory.go:37`. `tryApprovedReport` returns that error when the capture's order is no newer than the reporter queue at `src/client/internal/link/sprint5_inventory.go:115`. A requested `ScanHarnesses` starts whenever no other scan is active at `src/client/internal/link/commands.go:222`, `src/client/internal/link/commands.go:269` and `src/client/internal/link/commands.go:303`. The one-active-scan check serializes scans, but it does not limit how many distinct requests can run in sequence. A scratch probe let three requested scans commit one after another between approved captures. The approved worker began a fourth capture, but no `AgentStarts` had been numbered.

There is no periodic harness scan in the production timers. The ten-second outage timer captures Facts at `src/client/internal/link/session.go:440`, and the live timer sends heartbeats at `src/client/internal/link/session.go:817`. The other automatic harness capture is the one fresh approved sequence started by a Welcome or later approval at `src/client/internal/link/session.go:781`. Starvation therefore needs repeated requested scans, not an internal timer. It is unlikely at ordinary human request rates, but it has no enforced bound when a probe is slow or requests are automated.

Failure scenario: a slow approved probe begins, and a requested scan commits before it. Each recapture is overtaken by another requested scan. Facts has already been sent, but HarnessesFound and AgentStarts of the fresh sequence never finish. The server must not offer starts before AgentStarts is applied, by `docs/specs/2026-11-27-running-an-agent-design.md:401`, so the machine stays unready on a usable approved stream.

Fix: `publishApprovedReports` and the reporter's harness queue must give an approved generation a finite scheduling guarantee after an overtake. A later scan must still be prevented from committing an older observation, but an unbounded sequence of later scans must not postpone the fresh HarnessesFound and AgentStarts pair forever. A permanent test must force several consecutive overtakes and require the fresh sequence to finish within the chosen bound.

### post-item-8r2-9r 2 — MAJOR — plan items 2 and 8

No test protects the required time bound on staging and Git initialization before publication.

Evidence: the implementation derives the preparation context at `src/client/internal/folders/make_repository.go:56`, uses it for staging and `InitGit` at `src/client/internal/folders/make_repository.go:92` and `src/client/internal/folders/make_repository.go:104`, and switches back to the session context only after publication at `src/client/internal/folders/make_repository.go:139`. The link supplies the budget at `src/client/internal/link/runner_commands.go:222` and `src/client/internal/link/runner_commands.go:307`. The frozen expiry test injects an initializer that returns immediately at `src/client/internal/link/sprint5_dispatch_test.go:232`; it holds only the prepublication and postpublication checkpoints at `src/client/internal/link/sprint5_dispatch_test.go:224`.

I changed the scratch copy to pass a zero `PrepareTimeout`. `TestSprint5RepositoryCreationExpiry` still passed, and the complete revision 3 client gate, `go test -race ./src/client/...`, passed in every package. This wrong implementation removes the new prepublication bound while satisfying every current client test.

Failure scenario: Git initialization or another preparation step stops responding. The creation keeps the single creation slot, sends no result, and can remain alive until the whole client session ends. Later repository creations are refused as occupied even after the command's expiry and grace.

Fix: a frozen test must hold the injected initializer until the preparation context ends, then require the creation worker to return, leave no final name or report, and release the creation slot. The production helper boundary must also remain covered by a cancellation test that observes its process group ending. The postpublication test must continue to prove that the same deadline no longer cancels verification or reporting after rename.

## Checks without another finding

The reviewed changes are commit `4047e2b3` in `src/client/internal/folders/make_repository.go` and `src/client/internal/link/runner_commands.go`, and commit `cf6ff70a` in `src/client/internal/link/sprint5_inventory.go`. I read each commit separately and read the combined range from `0997df1a` through `cf6ff70a`. The two frozen test hashes match their manifests.

Neither the plan nor the newest pre-build findings register marks an applicable place `UNREVIEWED FIX`. The applicable post-build creation scenario is represented by the moved-root and publication-boundary tests. The inventory repair adds no separate unreviewed place.

The repository lifetime boundary is otherwise correct. The preparation timeout covers root opening, staging, Git initialization, the root recheck and the final clock check. `CanPublish` still refuses expiry before the exclusive rename. A successful rename changes the local context back to the session context before the postpublication checkpoint, flushes and verification. Cancellation of the session still ends a held postpublication checkpoint. The production initializer uses the preparation context to end its process group.

The inventory lock order has no inversion in the reviewed paths. `reporter.publish` and `reporter.flush` take the reporter lock before calling the append function at `src/client/internal/link/report.go:212`, `src/client/internal/link/report.go:233` and `src/client/internal/link/report.go:262`. That append is `clientRun.appendEvent`, registered at `src/client/internal/link/session.go:132`, and it takes the numbering gate. `tryApprovedReport` takes the same reporter-lock-then-numbering-gate order at `src/client/internal/link/sprint5_inventory.go:105`. `appendEvent` never takes the reporter lock.

The fresh sequence remains Facts, HarnessesFound and AgentStarts. Inventory priority begins only after HarnessesFound commits, and it is cleared after AgentStarts, withdrawal or retirement. The existing priority, withdrawal and retirement tests remained green.

## Commands and observed results

All commands ran in one `mktemp -d` archive with link revision 3. The sandbox represents the owners of `/` and `/tmp` as user 65534, so the scratch copy alone treated that owner as root for the existing state-folder safety check. The archive has no version-control metadata, so the full gate used `GOFLAGS=-buildvcs=false`.

- `go test -race -count=5 -timeout 5m -v ./src/client/internal/link -run '^(TestSprint5RepositoryCreationExpiry|TestSprint5RequestedScanOrder)$'` passed all five runs of all five subtests.
- `go test -race ./src/client/...` passed every client package after the scratch-only sandbox adjustment.
- `GOOS=darwin go build ./src/client/...` printed nothing and exited zero.
- Restoring the timeout around the whole creation made `published_before_expiry` fail with `command expiry cancelled the checkpoint after publication`; both guards passed.
- Removing the approved inventory's overtake check and committed-order update made `held_scan_is_overtaken` return `COMMAND_OUTCOME_DONE` instead of `COMMAND_OUTCOME_FAILED`; `later_scan_commits` passed.
- The scratch liveness probe confirmed three consecutive requested-scan overtakes and a fourth approved capture with no AgentStarts.

I did not run the PostgreSQL-backed paired commands `LGTM_S5_JOINT_CANDIDATE=1 deploy/test/with-postgres.sh -- go test -count=1 -v -run 'TestSprintFiveRepository/LateReport' ./src/linktest/` or `deploy/test/with-postgres.sh -- go test -count=1 -v -run 'TestLinkCommandAttemptsAcrossReconnect' ./src/linktest/`. They require the orchestrator's host run. I also did not execute the native macOS tests; the cross-build is not a native filesystem or process proof.

## Grade

7 out of 10.
