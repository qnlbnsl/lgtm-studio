# REVISE

An unrecognized project address can throw before the real workspace renders the missing-page body.

Reviewed `4e29114a` for task `postbuild-go-s5-web-agents-item-7r`, nonce `25b6f5`. The frozen browser specification matches its recorded digest and was committed in `44e8a85e`, before the repair.

## Findings

### post-item-7r 1 — MAJOR — An unknown project address can fail to render

**Plan, item 7. Confirmed live.** A fresh bookmark to `/p/view-project/constructor` raised an uncaught exception at both widths after the fixture joined the project. The project tabs and the missing-page body were both absent. `REAL_VIEWS` is a plain object, so an inherited property can pass the truthiness check before `realView` calls `.some` on its absent `subs` member. Restrict lookup to the table's own entries and add a browser case that requires the missing-page body on a fresh bookmark. [Route lookup](../../../../src/frontend/src/app.tsx#L467), [missing-page branch](../../../../src/frontend/src/app.tsx#L557), [plan](../plan.md#L287).

### post-item-7r 2 — MINOR — The route table rejects Overview and General addresses that the sample serves

**Plan, item 7. Confirmed live.** At both widths the sample kept `/p/console/status/overview` and `/p/console/settings/general` and displayed the selected Overview and General views. The corresponding addresses of the joined real project kept their paths and displayed “This page does not exist.” Both suffixes are missing from the table. The frozen route sweep already visits them, but its body assertion covers Files alone. Recognize both suffixes, show the existing unavailable body, and assert the body at each retained address. [Route table](../../../../src/frontend/src/app.tsx#L452), [sample Overview](../../../../src/frontend/src/screens/workflow.tsx#L952), [sample General](../../../../src/frontend/src/app.tsx#L594), [frozen sweep](../../../../src/frontend/e2e/agent-views.spec.ts#L325), [plan inventory](../plan.md#L509).

## Rechecks and test results

- **Confirmed live.** Finding 2 is closed. A protected-watch expiry shows the reason as a Login status. Finding 3 is closed. Mock controls open in the sample and are absent from the real sidebar. Finding 6 is closed. The desktop separator retains its accessible name and has no instructional title on the real lead. The sample retains the title, and the phone has no separator. The two original examples from finding 4 pass. Command center is unavailable and `status/bogus` is missing, with both addresses retained. The two findings above keep finding 4 open. [Repair cases](../../../../src/frontend/e2e/agent-views.spec.ts#L500).
- **Confirmed live.** The unreviewed Projects widget showed the unavailable body inside its own region at both widths. Checkout facts and New project remained visible, and the tree link opened End result. In separate desktop mutation runs, raw Agent state, a mounted hidden thread, thread-gated Stop agent, and an empty Projects widget each produced `1 failed` at the corresponding assertion. [Register](round-1-findings.md#L23), [widget case](../../../../src/frontend/e2e/agent-views.spec.ts#L353), [plan mutations](../plan.md#L299).
- `pnpm exec playwright test --config src/frontend/playwright.config.ts --reporter=line --workers=1 agent-views.spec.ts` printed `16 passed (48.2s)`. The two actual sample transports printed `4 passed (12.3s)` in `repository-discovery.spec.ts`. The frontend and mock server type checks each printed `$ tsc --noEmit`. The frontend build passed with a large-chunk warning. The frozen digest, whitespace checks and `node scripts/check-private.mjs` passed.
- The integrated browser run was outside the item gate. The host gates remain `deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 25m -v ./src/linktest/...`, `deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$LGTM_LINK_BASE" bash scripts/check-go.sh`, and `bash deploy/test/checks-s5.sh --cutover <candidate-commit>`. The real-client deployment check remains the owner's step. [Plan gates](../plan.md#L350).

**Grade. 7 out of 10.**
