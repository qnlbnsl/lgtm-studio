SHIP

The frozen binary decode tests accept a regression that discards unrelated unknown fields when a valid request also carries the reserved decode marker.

### post-item-8 1 (MINOR)

The binary marker test checks that the marker disappears and that the typed handler runs. Its second case adds a separate unknown field, but the assertion never checks that the second field survives. The built decoder preserves it. This finding concerns the unreviewed normalization in decision 30 of 2026-11-28. [Decision 30](../decisions.md#L34) [Frozen assertion](../../../../src/server/internal/api/agents_test.go#L262) [Decoder](../../../../src/server/internal/api/session_decode.go#L177)

A valid request with a marker and unrelated unknown data would silently lose the unrelated fields if a later implementation cleared the whole unknown-field buffer on a match. Confirmed live, all three frozen item suites passed under that isolated mutation. A separate byte-for-byte preservation probe failed under the same mutation. The fix is to assert that the handler receives exactly the original unrelated unknown fields, including a field that contains marker-shaped bytes as ordinary payload. [Dispatch fixture](../../../../src/server/internal/api/agents_test.go#L234)

**Grade.** 9/10.

### Results on the pinned commit

The review used commit `78d3538db73b059231f705d9746705e69fdd78cc`. Both frozen test files matched their recorded digests. A disposable PostgreSQL 17.12 instance on a private Unix socket ran in the same sandbox invocation as the tests.

- **Binary marker normalization, the pre-build review gap.** Confirmed live, all five unary routes and four watches accepted valid Protocol Buffers requests carrying the reserved field and returned the fixed invalid-body response for failed binary and JavaScript Object Notation (JSON) decoding. Origin and session refusals took precedence. The separate codec probe confirmed that normalization removes repeated top-level markers while preserving unrelated fields and marker-shaped bytes inside a field or group. [Item 8](../plan.md#L312) [Register entry](round-1-findings.md#L22) [Codec](../../../../src/server/internal/api/session_decode.go#L166)
- **Routes, discovery and limits.** Confirmed live, all nine preflights and generated handler dispatches passed, as did revision 1 discovery with each service mounted alone, both mounted, and neither mounted. The watch tests observed write deadlines being installed and cleared. The route doubles received the exact 32,768-byte and 32,769-byte text in binary, plain JSON and worst-escaped JSON. Compressed requests at the decoded transport cap reached the handler, and one byte over was refused. The two large routes used 262,144 bytes, and the other additions and existing folder routes used 32,768. [Route wiring](../../../../src/server/internal/api/server.go#L173) [Discovery](../../../../src/server/internal/api/server.go#L370) [Tests](../../../../src/server/internal/api/agents_test.go#L282)
- **Watch refresh, checks A8, A20 and seam 7.** Confirmed live, both global save keys ended matching scoped watches with the lag error. Unaffected watches kept delivering changes, and a replacement snapshot read the committed record. Revocation before the refresh returned the session-ended error through the bounded authorization read. The marker reached neither the record loader nor the sender. [Watch delivery](../../../../src/server/internal/watch/watch.go#L121) [Refresh tests](../../../../src/server/internal/watch/watch_test.go#L666)
- **Received description, check A18 and seam 5.** Confirmed live in an isolated codec probe, 32,768 received bytes including `cut` kept the description. At 32,769 bytes, including when the decoded value was smaller or the wire data was split across repeated arms, the codec retained event number 7 and cleared the report. Recognized alternate arms reset the corresponding merge group. The independent 49,152-byte Event boundary also passed. The existing revision 2 link regression passed its outer frame controls. [Codec](../../../../src/server/internal/api/link_decode.go#L31) [Seam 5](../../../epics/go-rewrite/sprint-5-seams.md#L17)

### Test output and isolated mutations

- `go test ./src/server/... -run '^$'` exited zero and compiled all server packages present in the pinned tree.
- `go test -count=1 -v ./src/server/internal/api ./src/server/internal/watch -run 'Test(Agent|WatchGlobalRefresh|ProjectRouter)'` printed `PASS` for all nine selected top-level tests. The two packages reported `ok` in 5.643 seconds and 0.345 seconds. The database cases executed without skips.
- `go test -race -count=1 -v ./src/server/internal/api ./src/server/internal/watch` reported `ok` in 94.714 seconds and 8.113 seconds. It reported 27 top-level passes and zero skips.
- `go test -race -count=1 -timeout 25m ./src/server/internal/link -run '^TestRevisionTwoEventBudgetsAndAcks$'` reported `ok` in 3.492 seconds.
- Removing the `WatchAgents` mount made discovery fail in `AgentsOnly` and `Both`. Reducing the large-body cap to 131,072 bytes made `TestAgentRouterBodies` fail for both escaped text requests and both exact-limit compressed requests. Returning the refresh error before the authorization read failed `RevocationBeforeRefresh`.
- Removing only the nested received-size check left the frozen item suites green. The isolated codec probe failed five cases because the oversized reports remained present. The planned assembled mutation also needs a live choice callback and an observed durable mark.
- After restoration, all three frozen item suites passed again.

### Checks for the joined candidate

The local `TestSprintFiveLinkFrameBudgets` command printed `testing: warning: no tests to run`. The pinned commit lacks that fixture and the composed Agents service. The orchestrator owns the matched choice save and durable mark observations, the assembled mutation, real handler text refusals, interleaved thread delivery with session revocation, and bounded removal with retained identities. The following commands remain for the joined candidate. [Item 8 verification and post-build scenarios](../plan.md#L349) [Link fixture and mutation](../../go-s5-server-link/plan.md#L190)

```sh
deploy/test/with-postgres.sh -- go test -count=1 -timeout 25m -v ./src/server/servertest -run '^TestSprintFiveLinkFrameBudgets$'
deploy/test/with-postgres.sh -- go test ./src/server/internal/agents ./src/server/internal/watch ./src/server/internal/machines ./src/server/internal/api ./src/server/internal/app ./src/server/cmd/lgtm-server -run 'Test(Agent|MachineRepositoryRoot|WatchGlobalRefresh|ProjectRouter)' -count=1 -v
deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 20m ./src/linktest/...
deploy/test/with-postgres.sh -- bash scripts/check-go.sh
deploy/test/checks-s5.sh --cutover <candidate-commit>
bash deploy/test/checks-s5.sh <candidate-commit>
pnpm --filter @lgtm/frontend exec playwright test
```

The whole-tree command uses the reviewed freeze commit as `LGTM_LINK_BASE`.
