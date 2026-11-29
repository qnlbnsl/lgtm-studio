# REVISE

Cancelling Add to can silently replace a submitted draft’s repository and send its original goal to a different checkout.

## Findings

### post-item-4r3 1. MAJOR. Back from Add to can change the repository.

Confirmed live at both widths. After a capacity refusal, I removed the selected repository’s folder from the machine, opened Add to, then replaced the repository snapshot while the attachment dialog was open. Back remounted New project. The handoff carried the selected identifiers and draft fields, but the remount initialized `kept` to false and the fallback selected the first watched repository. The next click sent the original goal and explicit choices to that replacement under a fresh key. Carry the submitted selection state across a cancelled handoff and block fresh creation until the retained repository returns or the person selects another. [Plan](../plan.md#L181) [Handoff](../../../../src/frontend/src/dialogs.tsx#L474) [Back action](../../../../src/frontend/src/screens/service.tsx#L601) [Retention initialization](../../../../src/frontend/src/dialogs.tsx#L229) [Fallback](../../../../src/frontend/src/dialogs.tsx#L404)

### post-item-4r3 2. MINOR. A wall-clock jump can leave Create project enabled after replay expires.

Confirmed live at both widths. With the machine absent after a folder wait, advancing wall time alone past 23 hours left Create project enabled through five further seconds of elapsed time. The click sent zero requests and disabled the button. The original timer still waits for the delay computed before the clock change. Recheck the two-clock deadline periodically and when the tab resumes, and keep the submit-time check. Extend the test to cover a wall-only jump and the submit-time render when the timer has yet to run. [Plan](../plan.md#L179) [Timer](../../../../src/frontend/src/dialogs.tsx#L396) [Submit](../../../../src/frontend/src/dialogs.tsx#L373) [Frozen expiry case](../../../../src/frontend/e2e/agent-create.spec.ts#L794)

## Grade

7 out of 10.

## Verification on `34038aa6`

- Both prior findings passed in the original scenarios at both widths. Restoring the selector reset failed four runs. Disabling the expiry timer failed two. The plan’s six mutations also failed their assertions at both widths. Removing the submit-time refresh still passed all 202 active item runs. The new wall-clock probe caught that mutation at both widths because the button stayed enabled after the click. [Previous review](post-build-item-4r2.md) [Plan mutations](../plan.md#L192)
- By reading, `create` sets `kept` before either sender runs. The repository continuation reaches the same project sender, which sets the project stage and progress. Those conditions are redundant within one mount. Confirmed live at both widths, closing and reopening ignored the held reply and used a fresh key. Clearing a submitted name stopped chaining, kept the absent machine selected and used a fresh key after the name and machine were restored. [Submit](../../../../src/frontend/src/dialogs.tsx#L373) [Senders](../../../../src/frontend/src/dialogs.tsx#L318) [Name edit](../../../../src/frontend/src/dialogs.tsx#L242)
- The item command `pnpm exec playwright test --config src/frontend/playwright.config.ts --reporter=dot agent-create.spec.ts add-repository.spec.ts add-repository-review.spec.ts` printed `202 passed (2.2m)` and `2 skipped`. Both frozen digests, the frontend type check and the scoped whitespace check passed. [Item gate](../plan.md#L347)
- The unreviewed second-tab recovery passed at both widths over Hypertext Transfer Protocol version 2 (HTTP/2). The original draft sent the manually attached repository identifier and made only one CreateRepository call overall. The plain loopback gate skips those two instances under issue 1766. The controlled browser peer also replayed both lost receipts under their original keys and navigated once. [Review register](round-1-findings.md#L12) [Issue 1766](../../../../docs/issues.md#L8675) [Replay case](../../../../src/frontend/e2e/agent-create.spec.ts#L423)
- The real-client and PostgreSQL commands assigned to the orchestrator are `deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 25m -v ./src/linktest/...` and `deploy/test/with-postgres.sh -- bash scripts/check-go.sh`. The private stack uses `deploy/test/checks-s5.sh --cutover <candidate-commit>`. These checks remain pending for this review. [Host gates](../plan.md#L353) [Joint cutover](../../../epics/go-rewrite/sprint-5-seams.md#L173)
