# REVISE

New project discards unresolved creation keys when a replacement watch snapshot omits the selected machine or repository, so a later submit can start a new operation instead of recovering the original receipt.

## Findings

### post-item-4 1. MAJOR. New project replaces the selection and loses its replay key on an empty snapshot.

Confirmed live at both widths. After a lost repository reply, an empty machine snapshot cleared Run on. When the same machine returned, the same name went out under a new key. In the separate project case, an empty repository snapshot switched the Repository field to New repository…. Selecting the original repository after it returned sent the same project body under a new key. The watch handler invokes the same `edit` path that discards keys on a deliberate edit. Preserve the frozen intent and its selected identifiers across watch replacement. Gate fresh writes on current records and let an explicit retry recover the original operation. [Plan](../plan.md#L179) [Intent invalidation](../../../../src/frontend/src/dialogs.tsx#L232) [Selection fallback](../../../../src/frontend/src/dialogs.tsx#L374)

### post-item-4 2. MAJOR. New project enables fresh creation using a repository from a retired watch.

Confirmed live at both widths. I ended the repository watch and withheld the replacement snapshot. Create project remained enabled and sent a fresh request for the retained repository row. The old row can name a checkout whose attachment disappeared from the current server state. Require a current repository snapshot for a fresh request against a watched repository. Keep the plan's explicit exception for a repository just confirmed by the first stage, and keep retained replay independent of this check. [Plan](../plan.md#L175) [Fresh request](../../../../src/frontend/src/dialogs.tsx#L258) [Current snapshot accessor](../../../../src/frontend/src/server/sync.ts#L97)

### post-item-4 3. MAJOR. New project retries a terminal repository refusal under the same key.

Confirmed live at both widths. After “The machine did not take the folder command.”, another click sent the original key. By reading, ordinary expired and unsupported settlements store a terminal failure and the server replays that stored failure. A person who retries after the machine is ready keeps getting the same outcome until the intent changes or ages out. Treat this code and sentence as definitive. Keep the original key for an open wait, transport uncertainty and the distinct unknown outcome, which can still be resolved by a late report. [A17](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L782) [Plan](../plan.md#L179) [Browser classification](../../../../src/frontend/src/server/agent-copy.ts#L49) [Server settlement](../../../../src/server/internal/projects/repository_settlement.go#L30) [Operation replay](../../../../src/server/internal/projects/operations.go#L93)

### post-item-4 4. MAJOR. New project stays on Creating… when the project transport stays silent.

Confirmed live at both widths. I left `CreateProject` unanswered and advanced the browser clock by two minutes. The attempt remained open and the button stayed busy. The project call sets no transport deadline, so a silent connection gives the person no way to replay from the same dialog. Give the outstanding call a transport deadline and retain its key when that deadline expires. Keep the separate post-receipt wait for the matching watched records. [Plan](../plan.md#L177) [Project transport](../../../../src/frontend/src/server/agent-actions.ts#L75) [Pending submit guard](../../../../src/frontend/src/dialogs.tsx#L356)

### post-item-4 5. MINOR. The browser gate accepts replay after a definitive capacity refusal.

Confirmed live at both widths. I changed the classifier to retain the refused project request after “The machine has reached its agent limit.” All 170 active instances in the three-file gate still passed. The refusal test checks the second body and the repository call count. A person whose model is then withdrawn could still send the refused body with its old key under this mutation, bypassing fresh eligibility. Assert a new project key once creation is eligible again and zero project writes while the selected model is withdrawn. [A19](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L784) [Plan](../plan.md#L179) [Refusal test](../../../../src/frontend/e2e/agent-create.spec.ts#L474)

### post-item-4 6. MINOR. The Goal field on New project still shows an instruction.

Confirmed live at both widths. An empty Goal field shows “Make a mock for the LGTM Studio phone app”. The ruling applies to text in placeholders. Remove the placeholder and keep the Goal label. The frozen blank-input test currently checks only two specific footer strings. [Ruling 9 of 2026-11-28](../../../../.foundry/go-rewrite/extra-s5-plans.md#L18) [Goal field](../../../../src/frontend/src/dialogs.tsx#L408) [Blank-input test](../../../../src/frontend/e2e/agent-create.spec.ts#L735)

### post-item-4 7. MINOR. The Subscription control on New project hides the described sign-in when it is unavailable.

Confirmed live at both widths. When the watch changed Claude Code to signed out, the control showed only “Subscription”. A18 calls for an unavailable entry when a harness cannot be described, and the website design also calls for a named machine-and-harness entry when signed out. The picker removes both records before it renders the field. Keep the derived entry visible with the harness name and disable selection until the description supports it. [A18](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L783) [Website design](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L678) [Choice filter](../../../../src/frontend/src/project-lead.tsx#L25) [Subscription control](../../../../src/frontend/src/dialogs.tsx#L448)

### post-item-4 8. MINOR. New project omits its fixed sign-in sentence while the choice snapshot is absent.

Confirmed live at both widths. When the signed-out choice watch reopened, the disabled form lost “No signed-in subscription is available for the project lead.” while the replacement snapshot was withheld. The design includes cases where no description exists yet. Display the plan's sentence while the online machine lacks a current usable description. [Website design](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L679) [Fixed sentence](../plan.md#L598) [Footer condition](../../../../src/frontend/src/dialogs.tsx#L385)

### post-item-4 9. MINOR. The Model control on New project keeps the old label after a watched rename.

Confirmed live at both widths. When the watch changed a selected model's label and kept its identifier, the displayed selection kept the old name while its menu showed the new name. The plan calls for the server's listed labels. Resolve the displayed label from the current watched model when its identifier still exists. [Plan](../plan.md#L493) [Model control](../../../../src/frontend/src/dialogs.tsx#L449)

### post-item-4 10. MINOR. The Effort control on New project keeps the old label after a watched rename.

Confirmed live at both widths. When the watch changed a selected effort's label and kept its identifier, the displayed selection kept the old name while its menu showed the new name. Resolve the displayed label from the current effort list for the selected model or the harness default. [Plan](../plan.md#L493) [Effort control](../../../../src/frontend/src/dialogs.tsx#L453)

## Grade

6 out of 10.

## Post-build checks and test results

I reviewed build `1ea84668` and ran the item gate on the archived `d3593c95` tree, which includes the test repair. `pnpm exec playwright test --config src/frontend/playwright.config.ts --reporter=line agent-create.spec.ts add-repository.spec.ts add-repository-review.spec.ts` exited zero with `170 passed (1.7m)` and `2 skipped`. The package manager could not acquire its dependency store lock on the read-only filesystem and ran with the installed dependencies. The frontend type check and the scoped whitespace check both exited zero. [Item gate](../plan.md#L335) [Builder's result](../../../../.foundry/go-rewrite/results/s5-web-4-build.md#L1)

The unreviewed second-tab recovery ran at both widths in the scratch copy. I enabled the parked case and put the unchanged website and fixture server behind a temporary loopback Hypertext Transfer Protocol version 2 proxy. It printed `2 passed (6.4s)`. The first dialog kept the original goal, name, model and effort. After attachment from the other tab, selecting the watched repository sent its exact identifier without a second `CreateRepository`. The ordinary fixture still parks the two cases on issue 1766. [Review register](round-1-findings.md#L12) [Parked test](../../../../src/frontend/e2e/agent-create.spec.ts#L651)

The regular gate recovered both lost replies under their original keys after connectivity and choice changes. It also passed the two orders of receipt and watch delivery, the exact receipt join through a replacement that omitted the pair, and all eight held-reply cases across a server change. The running-agent design and the history design leave folder outcomes local to the requesting dialog. The regular gate passed the unknown outcome, late matching success under the original key, known-repository attachment, current expiry, and the decoded goal byte boundary. [Post-build scenarios](../plan.md#L357) [History design](../../../../docs/specs/2026-11-28-server-authority-on-history-design.md#L130) [Seam 11 browser regressions](../../../epics/go-rewrite/sprint-5-seams.md#L110)

Each planned scratch mutation failed on desktop and phone with `2 failed` and exit one. A fresh repository key on replay failed the key check. Applying fresh eligibility to replay disabled the submit control. Chaining after a goal edit violated the no-new-call check. Using the repository name failed the decoded attachment identity check. Navigating at receipt time violated the wait check. Trimming the goal failed the verbatim goal check. The additional capacity-refusal mutation exited zero with `170 passed (1.6m)` and `2 skipped`. I restored and compared the scratch production sources with the reviewed revision. [Planned mutations](../plan.md#L192)

The host commands remain with the orchestrator. I did not run `deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 25m -v ./src/linktest/...`, `deploy/test/with-postgres.sh -- bash scripts/check-go.sh`, or `deploy/test/checks-s5.sh --cutover <candidate-commit>` in this browser review. The deployed check A22 remains an owner observation. [Website verification gates](../plan.md#L353) [Joint cutover gates](../../../epics/go-rewrite/sprint-5-seams.md#L173)
