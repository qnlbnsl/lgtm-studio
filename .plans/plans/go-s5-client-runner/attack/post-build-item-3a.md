# REVISE

The frozen fixture tests accept streamed text with the protocol version after the payload, which makes the production decoder reject the first update before delivering any text.

Task `postbuild-go-s5-client-runner-item-3a`, nonce `dc7891`. The review covers the three assigned paths in `1997a03fd6f42c246832703ca8d81d057e2fdd3b..3d49c6150c4d96b11de387aa04c629df8cee6430` on `sprint-0`. The decoder came from the same endpoint. The reviewer did not write the implementation or its tests.

## post-item-3a 1 — MAJOR — A16 and plan

The fixture tests fail to enforce the full streaming header order. By reading, the frozen assertion checks the method, session identifier, update kind and content type. The production Agent Client Protocol (ACP) decoder also requires the `jsonrpc` version before `content.text`. The built fixture preserves the scenario's field order when it compacts a frame. [Frozen assertion](../../../../src/client/clienttest/testdata/scripted-agent/main_test.go#L316) · [Production decoder condition](../../../../src/client/internal/runner/acp_decode.go#L375) · [Fixture writer](../../../../src/client/clienttest/testdata/scripted-agent/main.go#L180) · [Streamable profile](../plan.md#L224) · [Acceptance check A16](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L781)

Confirmed live, a scratch mutation moved only `jsonrpc` to the end of outgoing `session/update` objects. All six frozen subtests passed. The production decoder rejected the first streamed update with `The agent returned an invalid protocol frame.` and delivered zero text bytes. That serializer regression would pass the fixture gate and break the positive streaming scenarios that depend on it. Decode the fixture executable's emitted bytes with `readACPFrame` in a runner-package test, assert the exact streamed text, and require this ordering mutation to fail.

## post-item-3a 2 — MINOR — A13 and plan

The fixture can mark a malformed permission reply as accepted. By reading, the fixture decodes JavaScript Object Notation Remote Procedure Call (JSON-RPC) input into a Go struct whose field matching accepts case variants. The response check compares the decoded method to an empty string, so an explicit null method is indistinguishable from an absent method. The production decoder uses an exact member lookup for `jsonrpc`. [Fixture frame and input decoder](../../../../src/client/clienttest/testdata/scripted-agent/main.go#L30) · [Input validation](../../../../src/client/clienttest/testdata/scripted-agent/main.go#L150) · [Response assertion](../../../../src/client/clienttest/testdata/scripted-agent/main.go#L122) · [Production version lookup](../../../../src/client/internal/runner/acp_decode.go#L266) · [Acceptance check A13](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L778)

Confirmed live, the same permission-refusal scenario exited zero and wrote its acceptance marker for a canonical reply, a reply using `JSONRPC` in place of `jsonrpc`, and a reply with an explicit `"method":null`. The control using version `1.0` exited one before the marker. A client wire regression of either accepted shape can therefore pass the scripted permission assertion. Read the envelope's version and response fields by exact name, require a result response without a method or an error, and add rejection cases that hold the identifier and result constant.

## post-item-3a 3 — MINOR — A5, A6 and plan

The child subtest leaves the adapter-exit case unprotected. By reading, the fixture deliberately keeps its passive child alive after adapter exit, so the caller has to stop the whole group. The frozen child subtest signals the child before releasing the adapter and observes the child's group only while the adapter is alive. Its deferred cleanup also returns as soon as the adapter has been reaped. [Fixture child contract](../../../../src/client/clienttest/testdata/scripted-agent/main.go#L232) · [Frozen child subtest](../../../../src/client/clienttest/testdata/scripted-agent/main_test.go#L135) · [Test cleanup](../../../../src/client/clienttest/testdata/scripted-agent/main_test.go#L201) · [Group-exit acceptance checks](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L770)

Confirmed live, a scratch mutation killed and reaped the child on explicit adapter exit and all six frozen subtests still passed. An independent process probe found the child already gone after adapter exit under the mutation. With the built fixture, the child was still live in its original group and the identity marker had mode `0600`. A fixture regression could otherwise let a downstream adapter-exit test pass without a remaining descendant for the guard to stop. Release and reap the adapter first, observe that the distinct child remains live in its original group, and register bounded cleanup for the owned child before the assertion.

## Grade

8 out of 10.

## Post-build scenarios and plan comparison

By reading, the plan and its findings register have no `UNREVIEWED FIX` entry for this fixture. The register's applicable framing decision was checked directly against the production decoder. The post-build row about changed adapter companion or runtime bytes belongs to the upstream pin half of item 3. The client-death, acknowledgement pressure and retained-output rows require the paired runner or stack observations. I ran the local child, streaming and planted-value portions. [Findings register](round-1-findings.md#L19) · [Post-build checks](../plan.md#L388) · [Seam for the scripted agent](../../../epics/go-rewrite/sprint-5-seams.md#L178)

Confirmed live, the executable's wire output passed the pinned production decoder in a conversation with initialization, session creation, a permission refusal, cancellation and a second prompt in the same session. The decoder produced five records with the expected identifiers and 148,513 exact text bytes across 618 callbacks. The planted prompt value was absent from the fixed mismatch diagnostic. By reading, the fixture uses the standard library and its only subprocess is the passive copy of itself. The plan names no mutation for the scripted half. Its hash and fetch mutations apply to the unbuilt adapter pin. The two extra fixture mutations are recorded above. [Item 3 and named mutations](../plan.md#L166) · [Builder result](../../../../.foundry/go-rewrite/results/s5-runner-3a-build.md)

By reading, the running-agent design requires this stand-in for the offline checks, and the history design assigns history outcomes to the client and server around it. The report therefore addresses the wire and process behavior that the fixture supplies to later tests. The 2026-11-28 rulings leave the installed, signed-in adapter preflight with the designated operator. [Running-agent design](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L758) · [History acceptance checks](../../../../docs/specs/2026-11-28-server-authority-on-history-design.md#L152) · [Preflight ruling](../../../../.foundry/go-rewrite/extra-s5-plans.md#L15)

## Commands and results

Confirmed live in one archive of the reviewed commit, using Go 1.26.11 on Linux with module downloads disabled.

| Command | Observed result |
|---|---|
| `go build -o "$SCRIPTED_AGENT" ./src/client/clienttest/testdata/scripted-agent` | Exit zero with no output. |
| `go vet ./src/client/clienttest/testdata/scripted-agent` | Exit zero with no output. |
| `go test -race ./src/client/clienttest/testdata/scripted-agent -count=1 -v` | All six subtests passed. The package printed `PASS` and `ok` in 1.702 seconds. |
| `go test -race ./src/client/internal/runner ./src/client/clienttest/testdata/scripted-agent -run '^TestSprint5(AdapterPin\|ScriptedAgent\|GuardNative\|Description\|SessionSetup\|PermissionRefusal\|FullBuffer\|FastStart\|TurnCancellation\|StopBeforeSpawn\|UnbornRelease)$' -count=1 -v` | Both packages printed `PASS` and `ok`. The names present at this commit were `TestSprint5GuardNative`, `TestSprint5FullBuffer` and `TestSprint5ScriptedAgent`. |
| `GOFLAGS='-buildvcs=false -race' go test -race ./src/client/clienttest/testdata/scripted-agent -run '^TestSprint5ScriptedAgent$' -count=1 -v` | This also instruments the fixture binary built by the test. All six subtests passed. The package printed `PASS` and `ok` in 3.956 seconds. |
| `GOOS=darwin GOARCH=arm64 go build -o "$SCRIPTED_AGENT" ./src/client/clienttest/testdata/scripted-agent` | Exit zero. The output was a 64-bit arm64 Mach-O executable. This was a Linux cross-build. |
| `bash -n scripts/check-go.sh` and the recursive and exact `go list` selectors | The shell parsed successfully. The recursive selector omitted the fixture and the exact selector listed it. The Go gate explicitly vets and tests the package. |
| `sha256sum -c .foundry/go-rewrite/frozen-s5-runner-3a.sha256` | The frozen test printed `OK`. |

The orchestrator owns the native macOS execution of the scripted test, `go test -race ./src/client/... -count=1 -v` on both native hosts, `deploy/test/with-postgres.sh -- go test -race ./src/linktest -count=2 -v`, `deploy/test/with-postgres.sh -- bash scripts/check-go.sh`, and `deploy/test/checks-s5.sh --cutover <candidate-commit>`. Those commands require the assigned host environment or the joint candidate. The pinned adapter's `TestSprint5AdapterPin` and installed-service preflight were outside this assignment. [Host gates](../plan.md#L382) · [Native preflight](../plan.md#L147) · [Explicit fixture gate](../../../../scripts/check-go.sh#L19)

## Optional journal entry

Optional draft for starting the LGTM Studio project journal. On 2026-11-28, the offline agent streamed 148,513 bytes through the production decoder, and two deliberate regressions showed that its six frozen checks missed an incompatible frame order and premature child exit.
