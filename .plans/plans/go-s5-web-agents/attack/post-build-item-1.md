# REVISE

The browser fixture can give an overlapping retry a second successful reply even after it records the first reply as committed and lost.

## Findings

### post-item-1 1 — MAJOR — An overlapping replay can be treated as a new write

**A3 and the plan.** The fixture checks for a saved reply when a call first arrives. Each call then waits on its own reply control. Recording a lost reply does not notify or recheck callers that are already waiting. The production store serializes callers on the request key before it checks the receipt. Evidence is in `src/frontend/e2e/support/agent-server.ts:184`, `src/frontend/e2e/support/agent-server.ts:192`, `src/frontend/e2e/support/agent-server.ts:205` and `src/server/internal/store/receipts.go:92`.

**Confirmed live.** I sent two `SendMessage` calls with the same key and decoded body and waited for both to reach the fixture. I recorded turn 2 as the first call's lost reply. The fixture still allowed the second call to return turn 3 with `replayed=false`. A browser test using this fixture can therefore observe a second acceptance where the server would return the original turn.

**Fix.** Serialize calls for the same key through settlement. Recheck the saved reply when a waiting call reaches the head of the queue. Assert that the overlapping retry gets turn 2 and cannot be released as a fresh write.

### post-item-1 2 — MINOR — A different procedure can reuse the key of a lost reply

**Plan.** Each unary control owns a separate receipt map. The server instead looks up the caller and request key and includes the procedure in the fingerprint it compares. Evidence is in `src/frontend/e2e/support/agent-server.ts:182`, `src/server/internal/store/receipts.go:98`, `src/server/internal/store/receipts.go:107` and `src/server/internal/store/receipts_test.go:153`.

**Confirmed live.** After the fixture committed a `SendMessage` reply and dropped the connection, I used the same key on `CancelReply`. Its control accepted a fresh release, and the request returned HTTP 200. The production receipt rule rejects the changed procedure. This difference can hide a reused key when testing two-stage creation or two different lead actions.

**Fix.** Share the receipt map across the keyed procedures of one fixture server. Keep the procedure with the stored body, and return the fixture's existing conflict response when either differs.

### post-item-1 3 — MINOR — The frozen gate does not observe credentials on an agent request

**Plan.** The built agent client correctly uses the shared cookie transport. The discovery matrix reads the capability flag before sign-in. Its two signed-in controls expect only existing procedures. Evidence is in `src/frontend/src/server/api.ts:52`, `src/frontend/src/server/api.ts:60` and `src/frontend/e2e/agent-discovery.spec.ts:52`.

**Confirmed live.** I gave only the real agent client a separate transport with `credentials: 'omit'` in the scratch copy. All 52 frozen tests still passed. The first authenticated agent watch or write would lose the browser's session cookie under that implementation.

**Fix.** In the first signed-in agent watch test in item 2, require the fixture to receive the session cookie before it sends the initial snapshot.

## Grade

8 out of 10.

## Scope and verification

- The register and plan mark unreviewed mechanisms in items 4 and 7. Item 1 has no marked mechanism. I ran the item 1 portion of the sample and private-stack post-build scenario. Both actual sample transports returned Website contract revision 1, `sample=true` and an empty decoded service list. Both signed in, created a project and showed a simulated reply with zero calls to the nine added procedures.
- The item diff ends at `5aee6f4f`. The frozen tests landed earlier in `622d81ae`, so I checked those files at the candidate as well. The frozen digest check printed `OK` for all three paths. The scoped whitespace check exited zero.
- By reading `src/frontend/src/server/sync.ts:249` and `src/frontend/src/server/sync.ts:262`, the capability uses the exact generated service names, stays off for sample addresses and replies, and clears when selecting a different server. The existing product and revision checks remain in `src/frontend/src/server/api.ts:62`. The browser gate confirmed that ProjectService-only discovery still opens the repository view and older discovery opens only the machines watch after sign-in.
- The plan command `pnpm exec playwright test --config src/frontend/playwright.config.ts agent-discovery.spec.ts repository-discovery.spec.ts` exited zero on the candidate and printed `52 passed (29.0s)`. The proof ran on desktop and phone. Both package type checks exited zero. The frontend build exited zero with Vite's chunk-size warning and the generated JavaScript contained none of the checked probe markers.
- Independent loopback probes confirmed that watch attempts recorded distinct keys and frames, and that aborting one left the other open. The unary control observed cancellation and refused a late release. A sequential retry returned the first recorded reply and rejected a changed body. The probe also confirmed the request-key preflight and preserved escaped and multibyte text with its surrounding whitespace.

### Planned mutations

| Scratch mutation | Frozen result |
|---|---|
| Allow AgentService alone. | Exit 1. Four failed and 16 passed. AgentService-only and wrong-case ProjectService failed at both widths. |
| Ignore the sample flag. | Exit 1. Two failed and 18 passed. The sample advertising both names failed at both widths. |
| Advertise AgentService from the sample producer. | Exit 1. Four failed and 28 passed. Both actual sample reply assertions failed at both widths. |
| Advertise an unrelated service from the sample producer. | Exit 1. Four failed and 28 passed. Both actual sample reply assertions failed at both widths. |

### Host and integrated checks

The real-agent comparison, including the byte-boundary refusal and unchanged draft, remains with the orchestrator's joint candidate. I did not run the paired PostgreSQL suite `deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 25m -v ./src/linktest/...`, the private-stack command `bash deploy/test/checks-s5.sh <candidate-commit>`, or the whole-tree gate `deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$LGTM_LINK_BASE" bash scripts/check-go.sh`. The full Website Playwright run and privacy check belong to the integrated Website gate. Deployed A22 belongs to the owner.
