# REVISE

Changing only Run on can switch a refused project draft to a different repository and send the next request to that checkout.

## Findings

### post-item-4r2 1. MAJOR. Changing either selector can replace the other selection.

Confirmed live at both widths. I removed the submitted machine and repository from their snapshots, returned a project capacity refusal, and selected a different machine. The dialog selected the first available repository on its own. The next Create project click sent the original goal with the replacement repository identifier under a fresh key. Choosing a repository while both selections were absent also switched Run on. Both edits clear the same retention flag, which lets the layout effect replace either missing value. Track retention separately for each selector and require an explicit choice to replace an absent selection. [Selection edit](../../../../src/frontend/src/dialogs.tsx#L234) [Fallback](../../../../src/frontend/src/dialogs.tsx#L382) [Plan](../plan.md#L175)

### post-item-4r2 2. MINOR. Create project stays enabled after a replay expires while its machine is absent.

Confirmed live at both widths. After “The machine did not answer the folder request,” I kept the machine absent and advanced the browser clock past 23 hours without changing the form or sending a watch update. Create project stayed enabled before and after a click. Click and Enter both sent zero requests. The click prunes the expired intent and returns without updating the rendered button. Recompute availability at the replay deadline and when a submit discards an expired intent, while keeping the draft and selection. [Submit handler](../../../../src/frontend/src/dialogs.tsx#L361) [Button state](../../../../src/frontend/src/dialogs.tsx#L399) [Plan](../plan.md#L179)

### post-item-4r2 3. MINOR. The frozen gate accepts releasing the selected machine on a goal edit.

Confirmed live in scratch. Clearing the retention flag on a Goal edit left all 196 active item tests green. At both widths, my added probe changed only Goal after a terminal refusal and observed Run on silently switch to the other machine under that mutation. Add that edit to the terminal-refusal case and assert that no request is sent until the machine returns or the user selects another. [Frozen case](../../../../src/frontend/e2e/agent-create.spec.ts#L736) [Plan](../plan.md#L148)

## Grade

7 out of 10.

## Verification on `89392a62`

- Both prior findings closed at both widths. The terminal refusal and draft survived the machine's absence, and the next click after its return used the original machine and a fresh key. The open Subscription menu kept a disabled Claude Code entry after sign-out. Both cases failed at both widths when their repairs were independently removed. [Terminal refusal](../../../../src/frontend/e2e/agent-create.spec.ts#L736) [Subscription](../../../../src/frontend/e2e/agent-create.spec.ts#L837) [Design check A18](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L783)
- The non-terminal refusal replayed the original repository body and key after a Goal edit while the machine was absent. No project chained during the absence. Changing only Goal after a terminal refusal kept the absent machine selected and blocked fresh creation until an explicit replacement. Applying the fresh machine gate to retained repository replay failed at both widths. The restored focused run printed `6 passed (8.7s)`. [Replay case](../../../../src/frontend/e2e/agent-create.spec.ts#L590)
- The unreviewed second-tab attachment passed at both widths through a loopback proxy using Hypertext Transfer Protocol version 2 (HTTP/2). The first tab kept its draft, selected the manually attached repository by identifier, and used only one CreateRepository call. The plain HTTP gate parks those two instances under issue 1766. [Plan](../plan.md#L181) [Issue](../../../../docs/issues.md#L8675)
- The item command `pnpm exec playwright test --config src/frontend/playwright.config.ts --reporter=line agent-create.spec.ts add-repository.spec.ts add-repository-review.spec.ts` printed `196 passed (2.1m)` and `2 skipped`. Both frozen digests, the frontend type check and the scoped whitespace check passed. [Item gate](../plan.md#L348)
- The real-client paired suite and whole-tree PostgreSQL gate remain with the orchestrator. The commands are `deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 25m -v ./src/linktest/...` and `deploy/test/with-postgres.sh -- bash scripts/check-go.sh`. The private-stack check uses `deploy/test/checks-s5.sh --cutover <candidate-commit>`. [Host checks](../plan.md#L353) [Joint cutover](../../../epics/go-rewrite/sprint-5-seams.md#L173)
