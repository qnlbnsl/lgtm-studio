# REVISE

With all five workspace watches and the visible lead watch open over plain Hypertext Transfer Protocol (HTTP), one tab cannot deliver Send while the lead stays visible.

Reviewed `f0621687` on `sprint-0` against `1e379db5`. The task was `postbuild-go-s5-web-agents-item-7`, nonce `66391f`. The frozen test entered the branch in `68b5e8d2`, before the requested implementation diff, and its recorded digest matched the copy I ran. I was independent of the build and test authors.

## Findings

### post-item-7 1 — MAJOR — A visible lead uses the last browser connection

**Checks A3 and A22, and the item 7 Done when row.** Five workspace streams stay open. The visible column adds `WatchThread` on the same server origin. The plain loopback stack still serves browser requests over HTTP. The existing issue 1766 describes the second-tab limit. This build reaches the limit in one tab. The frozen action fixture ends the harness choice stream to free a connection. [Workspace watches](../../../../src/frontend/src/server/sync.ts#L277), [agent record watches](../../../../src/frontend/src/server/agent-records.ts#L132), [thread watch](../../../../src/frontend/src/screens/mission.tsx#L382), [stack listener](../../../../deploy/Caddyfile#L42), [issue 1766](../../../../docs/issues.md#L8675), [fixture workaround](../../../../src/frontend/e2e/agent-views.spec.ts#L77).

**Failure scenario, confirmed live.** At each width I kept all five workspace streams open, delivered the lead snapshot, typed a message and clicked the enabled Send button. Chromium registered the request, and the peer received zero Send calls during the observation window. Immediately after I hid the lead and its watch closed, the peer received the queued Send and returned its receipt.

**Fix.** Preserve capacity for action calls with a visible lead and live choices on the supported loopback stack. Add a one-tab gate that receives Send, Stop this reply and Stop agent at the peer while all watches stay open.

### post-item-7 2 — MAJOR — Login loses the reason for a session ending

**Plan, item 7.** Expiry sets the session to `expired` and clears the workspace, but real Login suppresses the entire expiry callout. Item 7 asks to retain declarative outcome statuses and omit the instruction. The first sentence of the existing callout already states the outcome. The frozen test checks the transition and forbidden phrases. [Expiry boundary](../../../../src/frontend/src/server/sync.ts#L149), [Login callout](../../../../src/frontend/src/screens/auth.tsx#L82), [plan](../plan.md#L291), [frozen expiry assertions](../../../../src/frontend/e2e/agent-views.spec.ts#L434).

**Failure scenario, confirmed live.** When a protected watch expires, the project disappears and the browser shows Password, Sign in and Service reachable. The visible and accessible screen gives no reason why the signed-in workspace disappeared.

**Fix.** Keep the existing expiry sentence as a status and omit the follow-up instruction. Assert that a current watch expiry shows the reason on Login.

### post-item-7 3 — MAJOR — The real workspace exposes controls that fabricate connection and sign-in states

**Plan, item 7 navigation and sample-action checks.** The inherited sidebar mounts Mock controls whenever the embedded engine is inactive, which includes a standalone real connection. The menu sets connection and session status locally. The frozen route helper checks only `.view-body`, so the common sidebar is outside its sweep. [Mock menu](../../../../src/frontend/src/app.tsx#L148), [sidebar mount](../../../../src/frontend/src/app.tsx#L292), [route sweep helper](../../../../src/frontend/e2e/agent-views.spec.ts#L221), [plan](../plan.md#L293).

**Failure scenario, confirmed live.** From a joined real project, I chose “Connection: offline” under Mock controls. The top bar reported Offline at both widths while the fixture stayed reachable and its workspace watches remained open. By reading, the same menu can fabricate a rejected or expired login.

**Fix.** Gate Mock controls to the sample workspace and cover the common navigation in the real-route browser assertions.

### post-item-7 4 — MINOR — Project routing misclassifies known and unknown addresses

**Plan, item 7.** The real branch bypasses redirects and recognizes unavailable pages by their first view segment. The existing project Command center is omitted from the lookup. The lookup also treats any child of a recognized view as recognized. [Real route lookup](../../../../src/frontend/src/app.tsx#L447), [existing Command center dispatch](../../../../src/frontend/src/app.tsx#L555), [plan](../plan.md#L287).

**Failure scenario, confirmed live.** `/p/<id>/center` reports “This page does not exist” for a joined project. `/p/<id>/status/bogus` reports that Status is unavailable even though the sub-address is unknown.

**Fix.** Match recognized route patterns and their valid sub-addresses while keeping the requested address. Send the known Command center to the existing unavailable body and unknown paths to the missing-page body.

### post-item-7 5 — MINOR — Empty sign-in submission has no stated outcome

**Plan, item 7 invalid-form coverage.** A blank submission marks Password invalid. In real mode the field still refers to `login-note`, whose content is empty during ordinary input. [Submit handler](../../../../src/frontend/src/screens/auth.tsx#L58), [input and note](../../../../src/frontend/src/screens/auth.tsx#L104), [plan](../plan.md#L291).

**Failure scenario, confirmed live.** Pressing Sign in with a blank password changes the field's styling and invalid state. The accessibility snapshot contains no reason for the invalid field, and the form has no feedback sentence.

**Fix.** Have the owner review a declarative validation outcome, such as “The password is empty.” Associate that outcome with the field and assert it after the attempt.

### post-item-7 6 — MINOR — The conversation resize tooltip still gives instructions

**Plan and orchestrator ruling 9 of 2026-11-28.** The desktop shell mounts the shared separator, whose title contains two imperative sentences, “Drag to resize. Double-click to reset.” [Lead separator](../../../../src/frontend/src/screens/mission.tsx#L663), [shared tooltip](../../../../src/frontend/src/ui.tsx#L386), [ruling](../../../../.foundry/go-rewrite/extra-s5-plans.md#L18).

**Failure scenario, confirmed live.** The separator in the wide real lead column has those two sentences as its native tooltip. The phone layout has no conversation separator.

**Fix.** Keep the existing accessible name “Resize the conversation” and omit the instructional title on the real lead path.

### post-item-7 7 — MINOR — The frozen test accepts an empty Projects widget

**Plan, item 7 unreviewed mechanism.** The test checks that “No projects” is absent and looks for unavailable copy anywhere in `.view-body`. The neighboring widgets supply the same string. I replaced the joined Projects widget body with `null` in the scratch copy. All six frozen cases passed. [Assertions](../../../../src/frontend/e2e/agent-views.spec.ts#L353), [Projects body](../../../../src/frontend/src/screens/center.tsx#L317), [neighboring widgets](../../../../src/frontend/src/screens/center.tsx#L448), [plan](../plan.md#L289).

**Failure scenario.** A repository with joined projects can display an empty Projects widget with only its heading and New project button, and the frozen test still passes.

**Fix.** Scope the unavailable-state assertion to the Projects region. Keep the separate tree assertion and follow its project link to End result.

## Review of the listed visible differences

| Builder's listed difference | Authority and result |
|---|---|
| Lead head, name, icon, state word and Stop agent. | Item 7 and the 2026-11-28 approval call for the head action. The design specifies independent Stop eligibility, Stopping and a disabled stop entry during stopping. The plan uses “Failed” and gates the displayed state on the thread. The name, icon and menu label implement the existing head pattern. [Plan](../plan.md#L285), [design](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L684). |
| Plain user and agent rows, the speaker line and the loading and empty labels. | Item 7 explicitly calls for plain watched text in the existing column. Speaker and empty labels reuse that layout. Tool rows and notes belong to item 8. [Plan](../plan.md#L291). |
| Message, Send, Stop this reply, attachment feedback and the final composers. | Item 7 calls for the shared item 6 binding. The design gives the message and exact-turn controls, attachment refusal, final composer branches and unavailable outcomes for Resume and Sign in on. The absent Define dock and reply target follow from the real project having no Define record or statements. [Plan](../plan.md#L253), [design](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L673). |
| Goal, Not written and No statements. | The design specifies Goal and Not written. The plan gives the existing empty Statements state. [Design](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L673), [plan](../plan.md#L509). |
| Settings and Actions dots and the list toggle leave the tab row. | The plan explicitly suppresses the assignment badge. The failed-run dot and list toggle depend on unsupported data or an unavailable list. Their removal follows the plan's minimal shell and unavailable-view rule. The plan gives them no separate visible approval. [Plan](../plan.md#L498), [view inventory](../plan.md#L507). |
| Existing addresses, unavailable and missing bodies, Files and Terminal labels. | Item 7 asks for known real routes before sample redirects, the existing unavailable and missing bodies, and all project tabs. The 2026-11-28 decision approves the existing unavailable body. The per-view inventory is provisional. The recognized-address mismatch is finding 4. The real terminal controls are absent and the existing shortcut can still show its unavailable response. [Plan](../plan.md#L285), [view inventory](../plan.md#L509), [design decision](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L703). |
| Loading while a bookmarked project waits for the join. | The design and plan explicitly require this. The missing-project body is for a confirmed absent project. [Design](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L664), [plan](../plan.md#L105). |
| Repository Projects widget, New project and tree links. | The item explicitly calls for the unavailable widget body with joined projects until the linked list is approved. Both widths displayed the body inside Projects itself and kept New project and the working End result link in the tree. [Plan](../plan.md#L289), [register](round-1-findings.md#L23). |
| Login subtitle and password hint leave. Caps Lock stays. | The plan calls for existing labels and removal of inherited directions. The subtitle gives a sign-in direction. The environment-variable hint describes credential setup. Removing that hint is a minimal choice of the builder, without an explicit copy decision. Caps Lock remains a declarative state. [Plan](../plan.md#L506), [Login](../../../../src/frontend/src/screens/auth.tsx#L73). |
| Login expiry callout leaves. | The plan asks to omit “Sign in again and you return to where you were.” The preceding declarative expiry sentence is covered by finding 2. [Plan](../plan.md#L291), [Login](../../../../src/frontend/src/screens/auth.tsx#L82). |
| Empty submit removes “Enter the password.” | The plan asks to remove that instruction and cover the invalid form. The remaining feedback gap is finding 5. [Plan](../plan.md#L291), [Login](../../../../src/frontend/src/screens/auth.tsx#L70). |
| Unreachable, insecure and unconfirmed-logout callouts lose their instruction sentences. | The plan asks to remove the inherited commands to start the service, open or forward an address, and sign in and retry logout. The descriptive failure and connection sentences remain in each branch by reading. [Plan](../plan.md#L506), [Login](../../../../src/frontend/src/screens/auth.tsx#L75). |

The sidebar avatar still reflects the raw Agent state by reading. It can disagree with the column during ordered delivery. Check A20 and the plan apply the presentation barrier to the column. The newer history design and the seam rulings keep the machine bell at two kinds and put the lead failure in its local composer. The route case proved the retained project, thread and fixed reason after machine removal. I found no additional history-specific change in the four-file diff. [Sidebar](../../../../src/frontend/src/app.tsx#L101), [check A20](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L785), [history presentation](../../../../docs/specs/2026-11-28-server-authority-on-history-design.md#L116), [restore ruling](../../../../.foundry/go-rewrite/extra-s5-plans.md#L7), [removal case](../../../../src/frontend/e2e/agent-views.spec.ts#L390).

## Browser and build evidence

- The marked mechanism in scope is the Projects widget. Its exact region displayed the unavailable body at both widths while checkout facts and New project stayed present. The frozen route case followed the tree link to End result. The frozen tests also held ending delivery, restored a lower browser snapshot in both arrival orders, checked scroll-independent state publication, sent boundary-sized text, replayed a lost Send receipt, cancelled the displayed turn and checked both online and offline Stop with the thread withheld. Each case used one tab with the controlled peer. [Post-build scenarios](../plan.md#L357), [frozen cases](../../../../src/frontend/e2e/agent-views.spec.ts#L266).
- `pnpm exec playwright test --config src/frontend/playwright.config.ts --reporter=line --workers=1 agent-views.spec.ts` exited zero with `6 passed (40.3s)`. The raw-Agent mutation failed at “The visible lead stays Working after raw Idle arrives.” The hidden-but-mounted thread mutation failed at “Hiding the lead closes its thread stream.” The thread-gated head stop mutation failed at “The head stop is enabled without the thread snapshot.” Each was a separate desktop trial and printed `1 failed`.
- At 1,440 and 390 pixels, the in-page sample project and embedded Home matched the prior source pixel for pixel with the same clock and conversation scroll position. I masked the embedded fixture's changing server address. The sample and embedded controls made zero added contract calls. The actual in-page and standalone sample cases in `repository-discovery.spec.ts` separately printed `4 passed (12.4s)`, including revision, service list, sign-in and simulated work.
- Both package typechecks exited zero and printed `$ tsc --noEmit`. `pnpm --filter @lgtm/frontend build` exited zero with the Vite large-chunk warning. The digest check, `git diff --check 1e379db5..f0621687 -- src/frontend`, and `node scripts/check-private.mjs` passed. The last command read the shared checkout's tracked files. All browser runs and the build wrote outputs in the scratch copy or the fixtures' temporary directories.
- The integrated browser command `pnpm exec playwright test --config src/frontend/playwright.config.ts` was outside this item-only run. The six intentionally red creation cases were outside the assignment. Host checks remain `deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 25m -v ./src/linktest/...`, `deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$LGTM_LINK_BASE" bash scripts/check-go.sh`, and the private-stack cutover `bash deploy/test/checks-s5.sh --cutover <candidate-commit>`. The real-client and deployed A22 steps remain on their assigned stack and owner paths. [Website gates](../plan.md#L342), [stack gates](../../../plans/go-s5-stack-checks/plan.md#L109).

**Grade. 6 out of 10.**
