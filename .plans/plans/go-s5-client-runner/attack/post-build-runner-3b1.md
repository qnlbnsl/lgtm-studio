SHIP.

Requested reviewer model: `gpt-daybreak-blue-latest`, high effort. This interface did not expose the model to which that alias resolved. I did not build the code or write its tests.

The top finding is that the production wiring is correct, but every frozen assigned test accepts a normal client whose Describe path never installs the adapter cache.

## Finding

### post-runner-3b1 1 — MINOR — A14 and plan

Statement: The frozen tests prove installation through a directly constructed describer and prove that a normal Start reaches the empty cache, but they do not prove that a normal Describe installs into that cache.

Evidence: By reading, the normal runner gives its resolver to the describer at [sprint5_fixture_launch.go](../../../../src/client/internal/runner/sprint5_fixture_launch.go#L55). The cache test bypasses that wiring and gives `f.cache.resolve` directly to a `describer` at [adapter_test.go](../../../../src/client/internal/runner/adapter_test.go#L313). The application wiring test calls only Start, and requires installation and fetching to stay disabled, at [sprint5_adapter_wiring_test.go](../../../../src/client/internal/app/sprint5_adapter_wiring_test.go#L73). Confirmed live, changing the normal Describe branch so that it never assigned `r.adapter` left both `TestSprint5AdapterPin` and `TestSprint5NormalStartUsesAdapterCache` green. The two packages printed `ok` in 5.926 seconds and 1.053 seconds.

Failure scenario: A future edit drops the normal Describe-to-cache branch. A harness scan then reports adapter missing without installing the pinned release. Every later real Start also reports adapter missing, while both assigned tests pass. This recreates issue 1793 on the installation half of the normal path.

Fix: Extend the normal-client wiring test to call Describe through the configured runner with a local pinned archive. Require one resolution with installation enabled and one fetch. Then call Start through the same runner and require a resolution with installation disabled, no second fetch, and execution through the installed entry.

## The pre-build review place and its post-build scenario pass locally

By reading, the final plan contains no `UNREVIEWED FIX` marker. The newest findings register has one place for this slice under “post-build check”: `threat-r1 9`, which requires the changed closure check for the selected runtime, companion and cache boundary. The plan's matching scenario runs the offline host selector with a changed companion or selected runtime and requires the execution marker to stay absent. [Findings register](round-1-findings.md#L47) · [Post-build scenario](../plan.md#L397)

Confirmed live on Linux, every unchanged changed-closure case passed: adapter bytes, companion bytes, selected-runtime bytes and same-byte cache identity. The focused selector printed `PASS` and `ok` for `src/client/internal/runner` in 14.656 seconds. The selected-runtime case left no marker.

Confirmed live, the plan's named mutation was effective. I bypassed the guard's digest comparison in the disposable copy and ran only `runtime_bytes_at_launch`. The test exited 1 at `adapter_test.go:186`, reported that the changed closure was not refused, and reported that the rejected adapter left its marker. I restored the source before later checks.

I did not repeat the selector on a native macOS host or under the installed Linux and macOS services. The orchestrator runs `go test -race -count=1 ./src/client/internal/runner -run '^TestSprint5AdapterPin$' -v` on both native hosts and owns the installed-service preflight. Decision 36 excludes the clean-session and folder-proof work from this review.

## The code matches the plan and the binding designs

By reading, all six platform rows reproduce the plan's asset names, archive digests, member digests and byte sizes. Linux selection prefers the GNU C Library when both recorded loaders are present, and an unsupported target resolves to adapter missing without a fetch. [adapter_pins.go](../../../../src/client/internal/runner/adapter_pins.go#L40) · [Platform selection](../../../../src/client/internal/runner/adapter_pins.go#L68)

By reading, Describe is the only normal path that enables installation. Start resolves with installation disabled. The normal application places the cache under the private client state folder. These are the two sides of issue 1793 and the adapter rules of A14. [Describe wiring](../../../../src/client/internal/runner/sprint5_fixture_launch.go#L50) · [Start wiring](../../../../src/client/internal/runner/runner.go#L431) · [Application wiring](../../../../src/client/internal/app/client.go#L203) · [A14](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L779)

By reading, installation limits the archive transfer to 256 mebibytes and five minutes. It verifies the archive digest, exact two regular member names, sizes and digests before publishing one private entry by rename. A cached resolution rechecks directory ownership and permissions, the exact names, single-link regular files, byte sizes and digests. [Transfer and installation](../../../../src/client/internal/runner/adapter.go#L218) · [Extraction](../../../../src/client/internal/runner/adapter.go#L307) · [Cached verification](../../../../src/client/internal/runner/adapter.go#L91)

By reading, the guard reopens and hashes every launch member. It compares the cache members' device and file numbers with the identities recorded during cache resolution, and it rechecks the named paths immediately before process start. The builder's extra `Identities` field explains the only difference from the plan's five-field launch description and supplies the plan's cache-identity check. [Launch record](../../../../src/client/internal/runner/adapter.go#L22) · [Guard verification](../../../../src/client/internal/runner/guard.go#L506) · [Final path check](../../../../src/client/internal/runner/guard.go#L544)

The history checks H1 to H13 do not govern this cache and launch slice. The running-agent design's A14 check and plan item 3 are the applicable design ties. The native service observation remains the complete proof owner for A14.

## No production defect was found in the bounded slice

By reading, every opened archive, download file, staging file, directory descriptor and guard launch member has a close or cleanup path. Installation failures remove the owned download and staging names. Errors crossing the runner boundary use the fixed adapter-missing classification, and no archive response, path, digest, adapter diagnostic or secret is copied into a log or returned error.

I found no race, swallowed product error, descriptor leak, permission exposure or new secret path in the reviewed production diff. The remaining same-user substitution boundary is the already recorded security issue 783 and does not become a second finding here.

## Test and tool output

Confirmed live in one disposable export of commit `1a18c9eb`, using Go 1.26.0 with module downloads disabled:

| Command | Observation |
|---|---|
| `go test -race -count=1 ./src/client/internal/runner -run '^TestSprint5AdapterPin$' -v` | Exit 0. All six target cases, both transfer cases and all nineteen cache cases passed. The package printed `PASS` and `ok` in 14.656 seconds. |
| `go test -race -count=1 ./src/client/internal/app -run '^TestSprint5NormalStartUsesAdapterCache$' -v` | Exit 0. The test passed and the package printed `PASS` and `ok` in 1.067 seconds. |
| `go test -race -count=1 ./src/client/internal/runner ./src/client/internal/app ./src/client/clienttest/...` | The runner package passed in 49.461 seconds. The application and client-test packages reached only their known sandbox state-folder refusal because the sandbox's root ancestor is writable by another identity. This was not a product assertion or a finding against this slice. |
| `go vet ./src/client/internal/runner ./src/client/internal/app` | Exit 0 with no output. |
| `gofmt -l src/client/internal/runner src/client/internal/app` | Exit 0 with no output. |
| `git diff --check` on the assigned range and paths | Exit 0 with no output. |

I did not run `go test -race ./src/client/... -count=1 -v` on both native hosts, `deploy/test/with-postgres.sh -- go test -race ./src/linktest -count=2 -v`, `deploy/test/with-postgres.sh -- bash scripts/check-go.sh`, or `deploy/test/checks-s5.sh --cutover <candidate-commit>`. Those are the orchestrator's native, paired, whole-tree and joint-candidate gates.

## Grade

9 out of 10. The production cache, pins, normal Start wiring and launch-time provenance checks match the bounded plan and catch the named risky mutation. The missing normal Describe installation assertion leaves one core wiring regression unpinned.
