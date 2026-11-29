# REVISE

Opening a real project whose lead failed throws in the browser and leaves End result blank.

## Findings

### post-item-2 1 — MAJOR — The failed-lead link opens a blank project

**A21 and the plan.** Item 2 retains the failed lead and exposes its links. The display projection supplies `state: 'failed'` without a display failure record. The existing composer follows its sample failure path and reads the name of a fallback machine that the real workspace does not contain. The plan assigns the real route and composer to item 7. [Agent projection](../../../../src/frontend/src/server/agent-records.ts#L60) [Machines lead link](../../../../src/frontend/src/screens/service.tsx#L289) [All projects link](../../../../src/frontend/src/screens/home.tsx#L225) [Composer machine lookup](../../../../src/frontend/src/ui.tsx#L1079) [Removal retention](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L718) [Item 7](../plan.md#L287)

**Confirmed live.** I delivered a lead with a recorded start time and a subsequent process-ended failure. At both browser widths, following its project link reached the End result address, threw `Cannot read properties of undefined (reading 'name')`, and rendered no project view. Delivering the same failure while the project was already open also threw at both widths. The frozen link assertion stops at the address and uses a working lead. [Frozen link assertion](../../../../src/frontend/e2e/agent-workspace.spec.ts#L329)

**Fix.** In the real route and composer, use the watched failure phase and make the machine lookup optional. Verify a post-start failure arriving on an open project and a fresh visit to the retained project after machine removal. Assert that the view renders and no page error occurs.

### post-item-2 2 — MINOR — Machines and All projects misstate when a lead failed

**Plan.** The expanded Machines row now exposes final leads. It passes the projected lead to the sample status helper, which calls every failure “Failed start.” The same label appears in the All projects lead cell. The projection omits the distinction between failure before and after an applied start, which the server record carries. The plan names “Failed” among the real status labels. [Agent projection](../../../../src/frontend/src/server/agent-records.ts#L60) [Machines status](../../../../src/frontend/src/screens/service.tsx#L289) [Project lead cell](../../../../src/frontend/src/screens/home.tsx#L234) [Status helper](../../../../src/frontend/src/data.ts#L580) [Failure phase on the wire](../../../../src/contracts/proto/lgtm/v1/agents.proto#L148) [Status labels](../plan.md#L606)

**Confirmed live.** At both browser widths, the Machines detail and All projects showed “Failed start” for the same lead after a process-ended failure with an applied start.

**Fix.** Use the plan's real failure label in both views. Carry the reported phase into any presentation that distinguishes the time of failure.

### post-item-2 3 — MINOR — An empty assignment displays an approval badge

**Plan and decision 14 of 2026-11-28.** The new joined project supplies an empty assignment. When the existing project link opens the current shell, the Settings tab interprets the empty state as waiting for approval. The plan calls for suppressing badges backed by no assignment record. [Project projection](../../../../src/frontend/src/server/agent-records.ts#L83) [Settings badge](../../../../src/frontend/src/app.tsx#L507) [Approved baseline for visible details](../plan.md#L488) [Decision 14](../decisions.md#L18)

**Confirmed live.** A joined project with a working lead showed the Settings badge with the accessible label “The model assignment waits for your approval” at both browser widths.

**Fix.** Keep the empty assignment in the projection. Add an item 7 assertion that real projects with no assignment record render the Settings tab without the badge.

### post-item-2 4 — MAJOR — The gate accepts a stale machine as current

**Plan.** The production reader correctly requires an initialized current machine watch. The frozen test checks that the workspace is reconnecting before the replacement snapshot and checks the machine only after that snapshot. The tests accept a reader that returns the retained Online record during the gap. A later consumer could enable a fresh Send, Cancel, or Create action while current machine evidence is missing. [Reader](../../../../src/frontend/src/server/agent-records.ts#L186) [Frozen replacement assertions](../../../../src/frontend/e2e/agent-workspace.spec.ts#L254) [Current-machine requirement](../plan.md#L107)

**Confirmed live.** I removed the machine-attempt check from the reader in the scratch copy. The entire four-file gate still exited zero with `48 passed (49.2s)`.

**Fix.** Hold the replacement machine snapshot after a known Online record and assert that the reader reports no current machine throughout the gap. Then deliver the replacement and assert the new state.

### post-item-2 5 — MINOR — The gate accepts retention of retired raw records

**Plan.** The production teardown clears the binding and its raw collections. The browser probes read display projections and use scope-checked readers. Retiring the scope makes those readers report absence even if the private binding still holds the raw records. A signed-out page could therefore retain the previous records in memory until another real workspace replaces the binding. [Session teardown](../../../../src/frontend/src/server/sync.ts#L103) [Record cleanup](../../../../src/frontend/src/server/agent-records.ts#L140) [Browser probe](../../../../src/frontend/e2e/support/agent-records.probe.ts#L165) [Teardown requirement](../plan.md#L97)

**Confirmed live.** With the raw teardown removed and the normal session abort and display clearing in place, the entire four-file gate still exited zero with `48 passed (51.8s)`.

**Fix.** Add a focused observation that the retired binding releases its raw Project, Agent, Harness Choice, and Client records on expiry. Keep the existing browser checks for visible clearing and stream closure.

## Grade

7 out of 10.

## Post-build scenario and browser gate

- The plan and its round-one register mark unreviewed mechanisms in items 4 and 7. I ran the item 2 portion of the collection-replacement post-build scenario at both widths. Each of the five feeds reopened independently and accepted an empty replacement. The workspace shell stayed open. Delayed project data and agent expiry from the previous server left the replacement workspace, route, and draft intact. Each of the three new feeds independently expired the current session and returned it to Login. The retained project stayed in the tree after its machine and folder disappeared, and the watched lead held the machine-removal reason. The thread and protected action replies belong to later items. [Post-build scenario](../plan.md#L357) [Round-one register](round-1-findings.md#L9) [Historical project](../../../../src/frontend/e2e/agent-workspace.spec.ts#L312) [Session boundaries](../../../../src/frontend/e2e/agent-workspace.spec.ts#L396)
- The browser counted four occupied slots and then three on the Agent update that released the final lead's folder. The expanded row omitted the sample worktree tally. The removal dialog showed the next-connection consequence and omitted the pairing instruction in visible and accessible text. Machines showed ordinary status under H11. Under H12, the bell listed scan and restart, sent the existing scan request, and kept the restart through browser clock advancement until a watched server update removed it. [Slots and removal case](../../../../src/frontend/e2e/agent-workspace.spec.ts#L329) [Bell case](../../../../src/frontend/e2e/agent-workspace.spec.ts#L483) [History checks](../../../../docs/specs/2026-11-28-server-authority-on-history-design.md#L168)
- The item gate `pnpm exec playwright test --config src/frontend/playwright.config.ts agent-records.test.ts agent-workspace.spec.ts machine-status.spec.ts failed-machine-requests.spec.ts` exited zero and printed `48 passed (48.7s)` for commit `53d4e9dc`. I used a scratch output directory and the line reporter. The standalone mock initially failed because the package manager refused a symbolic link for its task state. Using a real scratch directory recovered both variants. The frontend type check exited zero, the three frozen digests printed `OK`, and the seven-file whitespace check exited zero. [Plan gate](../plan.md#L336)
- Issue 1729 has browser evidence. The fixture validates the actual session cookie before opening either Agent service stream. In a scratch control with credentials omitted only from that service, both Agent service requests were classified as missing and the frozen test failed at the first-watch assertion. [Fixture authorization](../../../../src/frontend/e2e/agent-workspace.spec.ts#L36) [First-watch assertion](../../../../src/frontend/e2e/agent-workspace.spec.ts#L162)

### Planned mutation results

| Independent change in the scratch copy | Result from the frozen test |
|---|---|
| Ignore only the Agent snapshot in startup readiness. | One test failed with exit 1. Startup reported synced before the Agent snapshot. [Assertion](../../../../src/frontend/e2e/agent-workspace.spec.ts#L202) |
| Append the replacement Project snapshot to the previous collection. | One test failed with exit 1. The empty replacement left the old project ready. [Assertion](../../../../src/frontend/e2e/agent-workspace.spec.ts#L280) |
| Accept the decoded callback from a superseded attempt. | One test failed with exit 1. The retired callback returned true and overwrote the replacement marker. [Assertion](../../../../src/frontend/e2e/agent-records.test.ts#L169) |
| Count all final leads as free. | One test failed with exit 1. The expected four occupied slots became three. [Assertion](../../../../src/frontend/e2e/agent-workspace.spec.ts#L345) |
| Keep the projected Agent collection on expiry. | One test failed with exit 1. Login appeared while the lead remained in the display store. [Assertion](../../../../src/frontend/e2e/agent-workspace.spec.ts#L408) |

### Host and integrated gates

The paired PostgreSQL command `deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 25m -v ./src/linktest/...`, private-stack command `bash deploy/test/checks-s5.sh <candidate-commit>`, and whole-tree command `deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$LGTM_LINK_BASE" bash scripts/check-go.sh` remain for the orchestrator on the assembled candidate. The integrated Website gate requires the later item files. Deployed A22 remains the owner's live check. [Website verification commands](../plan.md#L336) [Stack commands](../../go-s5-stack-checks/plan.md#L130)
