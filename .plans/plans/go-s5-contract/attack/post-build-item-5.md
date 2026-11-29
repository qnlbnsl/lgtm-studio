# SHIP

The contract states the intended opt-in rule and both sample replies matched it, but the discovery test accepts a source comment that reverses the rule.

## post-item-5 1 (MINOR)

The documentation assertion can accept the opposite of the required condition. The test looks for the two exact names, a non-sample qualifier, an agent-mode phrase, and a requirement word anywhere in one sentence. It accepts either polarity of the action. The plan requires the test to establish that these conditions enable real-agent mode. [Test evidence](../../../../src/contracts/service_discovery_test.go#L198) [Plan](../plan.md#L331)

Confirmed live in a scratch copy of `23a4df34`. Changing `enables real-agent mode only` to `disables real-agent mode only` in the Protocol Buffers source comment left `go test ./src/contracts -count=1` green (`ok`, 6.195 seconds). A reader of the source would then be told to disable real agents on the one reply that should enable them. The frozen test writer can pin the affirmative enabling clause as a unit and require the reversed wording to fail. [Source comment](../../../../src/contracts/proto/lgtm/v1/session.proto#L34)

**Grade.** 9 out of 10.

## Discovery and design evidence

- By reading, the plan and the round-one findings register contain zero entries marked as unreviewed before the build. The applicable post-build scenario calls for both actual sample replies. [Register](round-1-findings.md#L77) [Post-build scenario](../plan.md#L366)
- By reading, the source and contract guide require both exact, case-sensitive service names on a non-sample reply for real-agent mode. The service list remains a repeated string at tag 6. The existing ProjectService-only fixture and unknown-entry assertion remain in the discovery suite. The production diff consists of source and generated comments. This matches the Sprint 5 discovery contract and seam 11's separate rollout for declarations and runtime. [Source](../../../../src/contracts/proto/lgtm/v1/session.proto#L23) [Guide](../../../../src/contracts/README.md#L30) [Existing tests](../../../../src/contracts/service_discovery_test.go#L148) [Sprint 5 design](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L343) [Seam 11](../../../epics/go-rewrite/sprint-5-seams.md#L29)
- Confirmed live in fresh browser contexts through the website's `openServer` path. The in-page router and the standalone mock each returned `{"contract":1,"sample":true,"services":[]}` after decoding. The standalone JavaScript Object Notation response also omitted the `services` property before decoding. The probe used the actual replies from both transports. The existing browser cases observe the user flows and procedure calls. The builder's handoff assigns permanent assertions on the returned discovery fields and the real-agent mode matrix to Website item 1. [Website transport](../../../../src/frontend/src/server/api.ts#L42) [Standalone transport](../../../../src/mock-server/src/serve.ts#L53) [Existing browser assertions](../../../../src/frontend/e2e/repository-discovery.spec.ts#L274) [Builder handoff](../../../../.foundry/go-rewrite/results/s5-contract-5-build.md#L64) [Website proof](../../go-s5-web-agents/plan.md#L84)
- Confirmed live that the field 19 reservation and scan and restart projection controls pass. These preserve the contract requirements behind History checks H11 and H12. The website owns the browser observations for those checks and A20. The owner owns deployed check A22. [Reservation test](../../../../src/contracts/client_history_reservation_test.go#L9) [Projection test](../../../../src/contracts/service_discovery_test.go#L284) [History design](../../../../docs/specs/2026-11-28-server-authority-on-history-design.md#L168) [Sprint 5 checks](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L785)

## Verification of commit `23a4df34`

The frozen discovery test digest matched the orchestrator's record. The plan's wrong-case mutation changed the source comment to `lgtm.v1.agentService`. The focused test exited 1 at `service_discovery_test.go:218`, with only the source-comment subtest failing. The discovery, reservation, and projection controls passed after restoration (`ok`, 0.015 seconds). [Mutation requirement](../plan.md#L333) [Assertion](../../../../src/contracts/service_discovery_test.go#L218)

| Command | Observed result |
|---|---|
| `go test ./src/contracts -run 'Test(SprintFive\|ThreadWindow\|EveryWatch\|ClientFailedRequests\|GetServerServiceDiscovery)'` | Exit 0. The contract package printed `ok` in 0.227 seconds. |
| `pnpm --filter @lgtm/frontend typecheck` | Exit 0. The compiler printed `$ tsc --noEmit`. |
| `pnpm --filter @lgtm/frontend build` | Exit 0. Vite printed `✓ built in 881ms` and a chunk-size warning. |
| `pnpm --filter @lgtm/mock-server typecheck` | Exit 0. The compiler printed `$ tsc --noEmit`. |
| `pnpm --filter @lgtm/frontend exec playwright test e2e/repository-discovery.spec.ts -g '(in-page sample\|standalone mock) keeps sign-in, sample work and simulation'` | Exit 0. Playwright printed `4 passed (6.6s)`, covering both transports on desktop and phone. |
| Supplemental browser controls for the ProjectService-only, unknown-name, lookalike-name, and sample-priority cases. | Exit 0. Playwright printed `8 passed (4.6s)`. |
| `pnpm --config.verify-deps-before-run=false --filter @lgtm/api check` | Exit 0. Lint and generation succeeded, the contract package printed `ok` in 5.343 seconds, and regeneration produced zero changed or untracked paths. |
| `go build ./...` | Exit 0. Go reported a read-only module metadata cache during the build. |
| `node scripts/check-private.mjs` | Exit 0 with no output. |

The package manager reported a read-only dependency-store lock during preliminary verification. The TypeScript and browser commands completed with the installed dependencies.

The whole-tree gate `deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$prior_base" bash scripts/check-go.sh` was unrun in this sandbox. The fixture starts PostgreSQL through the host container service. The later `deploy/test/checks-s5.sh --cutover <candidate-commit>` needs the assembled runtime candidate and belongs to the separate cutover. [Gate and cutover](../plan.md#L349)
