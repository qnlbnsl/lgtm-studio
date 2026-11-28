---
topic: go-s5-web-agents
status: done
tier: M
created: 2026-11-28
updated: 2026-11-28
epic: go-rewrite
---

# Start and talk to a real project lead from the website

## Overview

Sprint 5 lets the owner start a real project lead from New project. The dialog uses the choices available on the selected machine and can create a repository by name first. It opens End result when the server's project and lead arrive. End result shows the goal, and the lead's column shows its answer as it grows.

The owner can send another message while the lead is idle, cancel an active reply and stop the lead even while its machine is offline. When the website gets the lead's state before its last words, the column waits for those words before it shows the lead as idle. After a reload, the thread comes back from the server. The same website still runs both samples.

A retry carries the original key and inputs. Restored commands show their known outcome at the lead, in its thread or in the repository dialog. The owner review lists added copy and controls.

## Key decisions

One advertised mode enables real agent work. The website waits for the real project and lead records before it opens the project.

The server owns the records. The browser keeps pending input for its session. Stack tests exercise the real client and database.

The [decision log](decisions.md) records the technical assumptions.

## Workstreams

### Follow the real workspace and keep both samples working

Four watched collections open the workspace. Historical projects stay readable after machine removal.

### Start a lead from New project

The dialog uses the machine's choices and two separate request keys.

### Read, reply and stop in the lead column

The column shows the end of an answer before idle and sends each stop to its lead or turn.

## Rollout order

1. Land the Contract declarations separately with the previous live peers. Hold all active revision changes for one joint candidate including Stack 1 and 2, Runner 9, Link 1–9 and the required Projects and Agents composition. Only that candidate can pass and publish the revision 3 gate. Before Stack dispatch, add `src/linktest/**` to its launch scope. Website item 1 edits `src/frontend/` only and observes the existing standalone sample; if it needs a producer change, assign a separate explicit scope first. (seam 11)
2. Land discovery, collections and the choices boundary as items 1–3. After item 2, item 5 can proceed beside items 3 and 4. Items 4 and 6 write the shared action file in that order.
3. Land the real route and lead shell after the independent thread and action gates pass. Land transcript rendering last. The table under Verification commands gives the positive gate for each item.
4. Run the integrated Website gate and the orchestrator's private-stack checks on the joint runtime candidate. The orchestrator verifies the Website scope and vendor allowance before dispatch. Record owner choices before freezing cases that assert them. The installed adapter preflight and the owner's deployed check are separate from the build. (seam 11)

---

<!-- ⛔ Implementation details and gate evidence follow. -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

**Workstream 1. Follow the real workspace and keep both samples working**

Four initial collections establish the workspace. A historical project keeps its repository and lead after machine removal.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 1 | Only both exact service names on a non-sample reply enable real agents. Both actual samples return revision 1, their sample flag and an empty list. Each sample signs in, creates a project and shows a simulated reply. | `discovery opens agents only with both real services` and the augmented sample cases in `repository-discovery.spec.ts`. |
| 2 | The workspace waits for initial data. Replacement snapshots drop omitted records. A historical project stays joined after its machine and folder disappear. The machine's agent count includes a final lead that still holds its folder. | `workspace waits for the four snapshots and joins exact records`, `workspace refresh replaces collections and keeps historical projects` and `machine slots count unreleased leads`. |
| 2 | Signing out, expiry and changing servers abort the new streams. A late old frame cannot cross those boundaries. The bell still shows scan and restart with their existing retry and expiry behavior. | `workspace drops old sessions and late collection frames`, `real agents keep the history bell limited to machine requests`, `machine-status.spec.ts` and `failed-machine-requests.spec.ts`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 1 | Select real-agent mode and record actual discovery at both sample transports. (seam 11) | `src/frontend/src/server/api.ts` at `Api` and `openServer`. `src/frontend/src/server/sync.ts` at `connect`. `src/frontend/e2e/support/repository-server.ts` at `observeBrowserCalls`, `serveRepositorySession` and `controlledWatch`. |
| 2 | Own the collections, readiness, replacement and session clearing. | `src/frontend/src/server/sync.ts` at `followWatch`, `updateWatchConnection` and `clearRepositorySession`. New `src/frontend/src/server/agent-records.ts` follows `src/frontend/src/server/repositories.ts` at `applyRepositoryChange`. `src/frontend/src/screens/service.tsx` at `Machines`. |

**Item 1. Extend discovery and build the browser fixture**

This medium item starts after the generated website contract. It owns `website/frontend`. The item covers Sprint 5 discovery, the website portion of A20 and A22, Sprint 4 R13 and History H11–H12.

Change `src/frontend/src/server/api.ts`, `src/frontend/src/server/sync.ts`, `src/frontend/src/types.ts`, `src/frontend/e2e/support/repository-server.ts` and `src/frontend/e2e/repository-discovery.spec.ts`. Create `src/frontend/e2e/support/agent-server.ts` and `src/frontend/e2e/agent-discovery.spec.ts`. Reuse the generated `AgentService` via `@lgtm/api/agents`. Add `Api.agents` and a separate `State.server.agentMode` capability. An optional browser state field can use false when absent so existing fixtures and the legacy embed entry point still select their current behavior. Require exact `lgtm.v1.ProjectService` and `lgtm.v1.AgentService` in `GetServerResponse.services` with `sample=false`. Keep the common Connect cookie transport and the existing revision check. (critic-r1 8)

Website item 1 edits `src/frontend/` only and observes the existing standalone sample; if it needs a producer change, assign a separate explicit scope first. `repository-discovery.spec.ts` observes both actual sample responses and Project-only control. (seam 11)

The loopback fixture logs bodies and `Lgtm-Request-Key`, controls watches and unary replies, and observes aborts. A lost-reply fixture returns the recorded reply only on exact replay. It provides a test-only `holdDelivery<T>(deliver: (frame: T) => boolean, frame: T): { release(): boolean }` in `agent-server.ts`. The fixture captures the attempt-bound application callback, initializes a replacement independently, then releases the old callback with a unique marker and checks its false result and unchanged application state. The item 2 and 5 tests pass their production callbacks and overlap the session and record identifiers. Item 1 also writes `serveAgentProbe(entry: string): Promise<{ origin: string; stop(): Promise<void> }>` in the fixture for items 2, 3, 5 and 6. It builds the test-owned browser entry with Vite and serves it on loopback, following the existing website fixture. No test page ships in the website. (logic-r1 9)

| Test written first | Initial red and required assertions |
|---|---|
| `discovery opens agents only with both real services` in `agent-discovery.spec.ts` | The capability stays false or absent for the full real case. Check a non-sample response with both full names, unknown extras, ProjectService alone, AgentService alone, an incorrect case and a sample flag even with both names. Only the full real case sets the new capability. Item 2 tests that the new streams open after sign-in. Assert the ProjectService-only repository view remains available and older discovery adds no new calls. |
| The two actual sample cases in `repository-discovery.spec.ts` | Extend `in-page sample keeps sign-in, sample work and simulation` and `standalone mock keeps sign-in, sample work and simulation`. Record the actual returned in-page message before any test rewrite and record the actual standalone discovery body. Assert `contract=1`, `sample=true` and the complete decoded `services=[]` list. (architect-r1 9, critic-r1 9) Keep the older-server case and all its existing assertions. Extend both sample cases to create a sample project and observe a simulated reply while the new procedures have zero calls. The retained discovery values are baseline-green. The focused new real-mode assertion above starts red. |

This item is risky because discovery controls what is read after sign-in. Independently allow AgentService alone and ignore the sample flag. The discovery matrix must fail in the corresponding case. In two independent fixture trials, return AgentService or an unrelated service in the decoded sample reply after measuring the true baseline. Both sample assertions must fail for either nonempty list. All added procedures have zero calls in both sample cases.

**Item 2. Read and join projects, agents and choices**

This medium item follows item 1. Items 3 and 5 consume its interfaces. It owns `website/frontend`. It covers the Sprint 5 website readiness, agent, removal and choice sections, A18–A21 and History H11–H12.

Change `src/frontend/src/server/sync.ts` and `src/frontend/src/screens/service.tsx`. Create `src/frontend/src/server/agent-records.ts`, `src/frontend/e2e/agent-records.test.ts`, `src/frontend/e2e/agent-workspace.spec.ts` and `src/frontend/e2e/support/agent-records.probe.ts`. Consume the folded `WatchProjects`, `WatchAgents` and `WatchHarnessChoices` calls, using their generated `all`, `saved` and `removedId` changes. Mark readiness only after a real initial `all` from each of `WatchClients`, `WatchRepositories`, `WatchProjects` and `WatchAgents`. Choices can arrive later and gate only the relevant inputs. Keep startup on the requested project address while the four are pending.

Keep raw collections in the signed-in store. Each attempt accepts its own initial `all`, including an empty one, as a full replacement. Deltas require an initialized current attempt. Current `aborted` reopens the affected watch. Current `unauthenticated`, sign-out, server change and unmount retire the session and its watches, records, threads, drafts and receipt intents. Keep the shell during a transient reopen and treat a feed as current again only after its new snapshot.

On repository, project or agent change, recompute the joined project projection atomically. A joined project requires its repository and reciprocal project and lead identifiers with the project-lead role. A missing machine or folder still allows a historical join. Item 2 writes the server name, verbatim goal, optional branch, Define stage, empty assignment and a subscription identity derived from the lead's machine and harness. Items 3–4 and 7 read that projection. Item 7 uses it for the route and Goal block. (architect-r1 5, critic-r1 3, logic-r1 7)

Freeze these store readers with the generated record types. An undefined attempt means the current snapshot is missing.

| Item 2 writes | Reader and use |
|---|---|
| `projectReady(projectId: string, leadAgentId: string): boolean` and `projectAwaitingJoin(projectId: string): boolean`. | Item 4 waits on an exact current joined pair. Item 7 keeps loading while a project is present but unmatched or an essential feed lacks its initial snapshot. It uses the existing missing-project body for a confirmed absent project. |
| `currentLead(scope: SessionScope, agentId: string): { attempt: object; agent: Agent \| undefined } \| undefined`. | Items 5–7 read the authoritative Agent and opaque attempt identity. An initialized snapshot that omits the lead returns an absent Agent. An attempt object has stable identity through its deltas. |
| `currentMachine(scope: SessionScope, clientId: string): Client \| undefined` and `currentChoices(scope: SessionScope): readonly HarnessChoice[] \| undefined`. | Items 3–4 use both for fresh creation. Item 6 uses the current machine for fresh Send and Cancel. A known offline record and a missing current record both close those two gates. |
| `refreshAgents(scope: SessionScope): void` in `sync.ts`. | Item 5 calls it once on a lower thread snapshot when no newer current Agent snapshot is available. It aborts the old Agent attempt and opens the replacement with the existing watch lifecycle. |
| `startAgentRecords(scope: SessionScope, deliver?: WatchDelivery): () => void` in `agent-records.ts`. | Item 2's `sync.ts` starts the three feeds and calls the return value on teardown. The standalone record test calls the same entry with a fixture scope and store, without a project shell. |
| `WatchDelivery = <T>(apply: (frame: T) => boolean, frame: T) => void` in `agent-records.ts`. | Items 2 and 5 pass the attempt-bound callback and decoded frame at delivery. Production invokes it immediately. The focused test can queue it without blocking iteration and release it after reopen. The callback owns the final attempt check. |

Count slots from `Agent.client_id`, `Agent.state`, `Agent.holds_folder` and `Client.agent_limit`. A final lead still counts until its folder is free. Keep the expanded row's existing project links and real lead links where backed by records. Suppress the sample worktree tally for real projects. Any redesigned detail row awaits the owner. The real confirmation shows the next-connection consequence of machine removal in place of the pairing instruction. The bell reads only scan and restart from `Client.failed_requests`. (architect-r1 6–7, critic-r1 5, logic-r1 10)

| Tests written first in `agent-workspace.spec.ts` | Initial red and required assertions |
|---|---|
| `workspace waits for the four snapshots and joins exact records` | The current website opens after only two lists. Release the four snapshots out of order and assert the workspace waits. In `agent-records.test.ts`, run `record watches join only reciprocal leads` against unrelated and reciprocal leads. The correct pair makes the project available in the tree, search and list. The direct route is tested in item 7. |
| `workspace refresh replaces collections and keeps historical projects` | The current workspace cannot show a real project. After initialization, reopen each of the five feeds separately. Use an empty replacement in each case to prove scope replacement. In a separate removal case retain the project, repository and lead across a removed machine and folder. In `record watches fence retired attempts`, release a marked old callback after replacement and assert false and no old record. |
| `machine slots count unreleased leads` | The watched slots show no real leads. Emit starting, working, idle and final-held records and a final-free control. Count the first four. Clear the final hold and require the count to fall without a machine update. Expand the row and follow a real project link. Require the count and absence of invented worktrees. Open Remove machine and check the single consequence line places exit at the next connection. Check visible and accessible text for the replaced pairing instruction. |
| `workspace drops old sessions and late collection frames` | The new streams are absent. For each new collection force one current expiry and assert return to login, closure of the remaining streams and empty projections. Separately sign out, switch to a second server with overlapping identifiers, and release delayed old snapshots and errors. Only the second scope's records may appear. |
| `real agents keep the history bell limited to machine requests` | The real lead fixture cannot yet render. Emit a final lead and known scan and restart failure records alongside an unrelated kind. Machines shows ordinary states and omits the retired Out of sync status and its reason. The bell contains exactly the two known kinds. Choose the scan action and observe its existing procedure, then remove it by a watched update. Advance the browser clock past a separate entry's ten-minute deadline and confirm the entry stays visible. Deliver the projected server update and confirm it disappears. (seam 11) |

`machine-status.spec.ts` and `failed-machine-requests.spec.ts` retain absence of Out of sync and its reason. `agent-workspace.spec.ts` proves real-agent mode still uses the existing two-kind bell, retry and expiry on the server update. (seam 11)

This item is risky because readiness and clearing order affect protected records. Independently remove the lead from the readiness predicate, append a reopened snapshot, accept a superseded frame and count all final leads as free. Demand a failure from each corresponding test. Skip clearing the agent collections on expiry in a separate trial and require the session test to fail.

**Design artifact.** The [website design](../../../docs/specs/2026-11-27-running-an-agent-design.md#the-website-in-sprint-5) specifies the shell. The owner tables inventory its proposed views and copy.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A partial refresh opens the wrong project or drops a project whose machine was removed. | High | Join exact identifiers, replace only the scope that refreshed and test both facts on a direct address. |
| An old signed-in watch writes into a new session. | High | Abort scoped streams and check session and attempt after each yield, including deliveries staged beyond abort. |
| New bindings accidentally change sample discovery. | Medium | Observe the actual in-page and external discovery responses on the same built website. |

**Verify.** A website worker runs item gates 1–2 and the integrated gate below with the generated package and a local Chromium browser. The orchestrator runs the discovery comparison in Host 2 on the private stack. A physical device is unnecessary for this workstream.

**Workstream 2. Start a lead from New project**

The dialog takes the machine's choices and opens only the project and lead named in the receipt.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 3 | The current machine determines the selectable model and effort. Default model stays absent on the wire. A normally initialized standalone workspace supplies Automatic review. | `real choices keep option presence and the standalone permission`. |
| 4 | Separate keys protect both stages, including deliberate replay after a lost reply. Changed inputs cannot silently start a project. | `new repository and project replay their own receipts`, `chained creation rechecks the frozen submission`. |
| 4 | The exact receipt joins and opens once. Refusals and unknown creation keep the form, and manual attachment can finish without a second repository creation. | `create joins the exact receipt`, `unknown creation recovers through Add repository`, `obsolete create replies cannot navigate`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 3 | Resolve watched choices for the existing dialog. | `src/frontend/src/project-lead.tsx` at `useProjectLead`. `src/frontend/src/data.ts` at `emptyState` and `src/frontend/src/app.tsx` at `emptyWorkspace`. |
| 4 | Submit both keyed writes, support manual attachment and wait for the receipt's exact records. | `src/frontend/src/dialogs.tsx` at `NewProject`. `src/frontend/src/screens/service.tsx` at `WatchedAddRepository`. New `agent-actions.ts` follows `src/frontend/src/server/folders.ts` at `folderIntent` and `callFolder`. |

**Item 3. Resolve watched choices and the standalone permission**

This medium item follows 2 and can run beside 5. It owns `website/frontend` and covers A13 and A18. Change `src/frontend/src/project-lead.tsx`. Create `src/frontend/e2e/agent-choices.test.ts` and `src/frontend/e2e/support/agent-choices.probe.ts`. Item 3 writes `resolveRealLeadChoice(scope: SessionScope, machineId: string, selection: { harness: string; modelId?: string; effortId?: string }): { harness: string; modelId?: string; effortId?: string; permissionLevel: PermissionLevel } | undefined`. Item 4 reads it before a fresh stage. It also writes `realLeadChoiceOptions(scope: SessionScope, machineId: string): readonly HarnessChoice[]` for item 4's picker, using stable record identifiers and server order. The picker derives its subscription identity from the machine and harness pair.

Only a usable signed-in Claude Code description is selectable, including when its list is cut. A default model omits the model identifier and can carry an explicit default-model effort. Explicit models use only their listed efforts. Keep an explicitly withdrawn selection unavailable until the person selects another value. An explicit model change clears its dependent effort. Scope missing descriptions and watch gaps to the relevant inputs. (logic-r1 3)

Standalone startup creates fresh settings and clears the embedded setup payload. It has no saved lead-level reader or writer. Send `PermissionLevel.AUTOMATIC_REVIEW` from that path. Preserve the embedded engine's existing preference path. A new standalone preference source requires an owner decision because it determines the lead's permission. (architect-r1 8, logic-r1 6)

| Test written first | Initial red and required assertions |
|---|---|
| `real choices keep option presence and the standalone permission` in `agent-choices.test.ts` | The live resolver cannot select a watched choice. Test omitted model, explicit default-model effort, explicit model effort, machine switch, withdrawn selection, cut list, signed-out and failed descriptions, and missing current snapshot. Initialize the normal standalone workspace data and assert Automatic review without injecting a saved setting. Item 4 repeats the result through the dialog and checks the decoded request. |

This item is risky because the chosen level determines the harness mode. Mutate the standalone value to Full access and allow a withdrawn selection in separate trials. The choice test fails in each trial.

**Item 4. Connect the two keyed creation stages**

This medium item follows 3 and can run beside 5. It owns `website/frontend` and covers A1, A17–A19, A22 and the local unknown repository outcome. Change `src/frontend/src/dialogs.tsx` and `src/frontend/src/screens/service.tsx`. Create `src/frontend/src/server/agent-actions.ts`, `src/frontend/src/server/agent-copy.ts` and `src/frontend/e2e/agent-create.spec.ts`. Item 4 writes `requestKey(): string` and `actionOptions(scope: SessionScope, key: string, signal: AbortSignal): CallOptions` for item 6. It writes `agentActionFailure(error: unknown): string` in `agent-copy.ts` for items 4 and 6. The latter uses the fixed code-and-sentence pairs and existing generic fallback. Handle session expiry before selecting feedback.

Keep the registered opener as the initial machine, or use the first online machine. Freeze the goal, selections, machine and repository intent at the click. Send `CreateRepositoryRequest(client_id, name)` only for a new name. Use the existing folder helper's 30-second transport wait for the 25-second server window. Confirm the reply's repository and corresponding machine folder. Keep that identity for a fresh second stage even if the watch has yet to show it. Recheck the same submission and the current eligibility of its frozen project fields before chaining. A goal edit or choice withdrawal stops the chain and keeps a confirmed repository whose machine and name still match. A machine or name edit discards that stage for the active form. Only another deliberate submission can start a project after an interrupted chain. (logic-r1 3)

`CreateProjectRequest` carries the original goal and the exact resolved selections with optional presence. Trim only for the nonblank check. After a successful receipt, wait on `projectReady` for its exact project, repository and lead. Keep Creating… and the existing close action while waiting. Watch replacements that omit the pair leave the receipt pending. Later matching records open `/p/<project-id>/end-result` once. The response never triggers another write. A bounded unresolved outcome awaits the owner. (logic-r1 5)

Classify an explicit submit before checking current choices or connectivity. An unresolved exact request in the same session and dialog replays its frozen procedure, key and body, even if a machine goes offline or a choice is withdrawn. A fresh request uses current choices, machine and repository eligibility. Use separate keys and the existing conservative 23-hour window measured by wall and elapsed time. A semantic edit replaces only the affected intent. Known success finishes that stage. Keep unknown creation replayable during retention. On each response recheck the captured session, dialog and applicable stage intent. An obsolete reply neither changes the form nor chains a call. (architect-r1 1, critic-r1 1, logic-r1 1)

Keep the name and goal in the unknown dialog and show its fixed outcome. The existing Add repository action in a second tab on the same server can attach a verified folder with no known repository. Keep the first tab's original dialog open. Its current repository watch supplies the saved identity and machine folder. Deliberately selecting that saved repository in the first tab abandons the new-name stage and leaves the goal and valid choices intact. A same-tab Add to shortcut with automatic identity hand-back awaits the owner. UNREVIEWED MECHANISM. Using a second tab preserves the form without introducing an unapproved dialog shortcut. Continue the existing same-tab Add to round trip for a known repository lacking a folder. A cancelled handoff preserves the form. Omit missing-goal, missing-name and folder-path instructions on these real branches. (architect-r1 4 and 6, critic-r1 2 and 5, logic-r1 10)

| Tests written first in `agent-create.spec.ts` | Initial red and required assertions |
|---|---|
| `create sends the decoded goal boundary unchanged` | Capture no request on the old path. Assert the exact nonblank 32,768-byte decoded multibyte and escaped goal, including whitespace, current choices and standalone permission. Use a one-byte-over fixed refusal and keep the input. |
| `new repository and project replay their own receipts` | Lose each reply in turn. Replay while the relevant machine is offline for one case and after an explicit model is withdrawn for another. Delay the repository continuation until the fresh project inputs are eligible. Require the original body and key, distinct stage keys, one effect per stage and one navigation. Include expiry, capacity and inventory refusal cases with retained fields. |
| `chained creation rechecks the frozen submission` | Hold repository success through a goal edit, model withdrawal or machine edit in separate runs. Assert zero chained creates, and keep the repository only if the stage identity still matches. An explicit subsequent click on valid inputs sends their exact body. |
| `unknown creation recovers through Add repository` | Return the fixed unknown reply with no watched repository. Keep the original form open, attach the verified folder through existing Add repository in a second tab, then select the saved watched repository in the original form. Assert the same goal and choices, exact saved identifier and zero extra CreateRepository calls. Separately prove retrieval of eligible late success under the original key and the known-repository Add to path. |
| `obsolete create replies cannot navigate` | Hold each reply past dialog replacement, expiry and server change. Release success and refusal with overlapping identifiers. Require no changed form, toast, new call or navigation. |
| `create joins the exact receipt` | Deliver the success and its matching project, correct lead and repository in both orders, with an unrelated lead control. A current replacement that omits the pair leaves the original receipt pending and issues no write. Deliver the exact pair later and observe one navigation. Item 7 checks the rendered goal. |

This item is risky because replay and chained writes can create duplicate work. Mutate the key on retry, apply the fresh gate to replay, chain after an edit, use the repository name as identity and navigate on receipt alone. The named tests independently fail. Trim the goal and require the boundary test to fail.

Retain modified repository attachment and keyed replay in `add-repository.spec.ts` and `add-repository-review.spec.ts`. (seam 11)

**Design artifact.** The [website design](../../../docs/specs/2026-11-27-running-an-agent-design.md#the-website-in-sprint-5) specifies New project. The owner tables give the proposed copy and control outcomes.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A lost reply produces a second repository or lead. | High | Retain immutable request identities across same-intent retries and join the two returned identifiers. |
| A removed choice or changed machine still supplies an optional value. | Medium | Resolve the latest watched machine and choice before freezing the action. Test exact payload and absence. |
| A successful retry replaces a newer form. | High | Capture session, dialog and intent identity before every request and recheck before showing feedback or navigating. |

**Verify.** A website worker runs item gates 3–4 with generated messages and the controlled browser peer, at desktop and phone widths. The orchestrator runs Host 1–2 for real creation, holds, recovery and byte limits. The deployed A22 observation belongs to the owner.

**Workstream 3. Read, reply and stop in the lead column**

The column applies lead state after the thread reaches its revision. The same shell owns the lead controls across project views.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 5 | Exact delivery revision gates presentation. Replacement snapshots drop omitted content and revalidate state, including on rollback. | `thread projects ordered evidence`, `thread replaces and fences attempts`, `thread rollback retires the old presentation`. |
| 6 | The same bindings serve the composer and head. Fresh actions use current evidence and retained retries preserve identity. | `lead actions use independent readiness`, `lead actions replay the original requests`, `reply handling preserves newer drafts`. |
| 7 | Both widths open the exact project and expose one visible watch, the two stops and the revision barrier through the production shell. | `real routes join and mount one visible lead`, `lead stays working until the answer is shown`, `lead controls send the displayed turn and stop without the thread`. |
| 8 | Growth follows the reader's position. Watched history effects appear once at their local action. | `lead follows growth at the end`, `restore effects stay with their action`, `real thread text has no application actions`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 5 | Own the selected thread and eligible Agent projection. | New `src/frontend/src/server/agent-thread.ts` follows `src/frontend/src/server/sync.ts` at `followWatch` and `src/frontend/src/server/repositories.ts` at `applyRepositoryChange`. |
| 6 | Bind the lead controls to the keyed calls and scoped draft. | `src/frontend/src/ui.tsx` at `Composer`, `Menu` and `canMessage`. `src/frontend/src/server/folders.ts` at `callFolder`. |
| 7 | Mount the route, shell and controls once. | `src/frontend/src/app.tsx` at `ProjectView` and `toggleTerminal`. `src/frontend/src/screens/mission.tsx` at `ProjectShell` and `TalkToggle`. `src/frontend/src/screens/repo.tsx` at `RepoView`. `src/frontend/src/screens/center.tsx` at `RepoCenter` and `Projects`. |
| 8 | Render the conversation and local history with the current reader position. | `src/frontend/src/screens/mission.tsx` at `Conversation`. `src/frontend/src/css/mission.css` at `.mc-talk` and `.mc-thread`. `src/frontend/src/ui.tsx` at `Rich` is the existing formatting pattern. |

**Item 5. Apply the thread revision barrier**

This medium item follows 2 and can run beside 3–4. It owns `website/frontend` and covers the browser state boundary of A1–A2, A8, A16 and A20–A22. Create `src/frontend/src/server/agent-thread.ts`, `src/frontend/e2e/agent-thread.test.ts` and `src/frontend/e2e/support/agent-thread.probe.ts`. Freeze these interfaces before implementation. (architect-r1 5, critic-r1 3, logic-r1 7)

| Item 5 writes | Reader and use |
|---|---|
| `followLeadThread(scope: SessionScope, agentId: string, deliver?: WatchDelivery): { read(): LeadThreadView; close(): void }`. | Item 7 reads the view on existing store notifications. It closes the handle on hide, replacement or teardown. The standalone test uses the same entry. |
| `LeadThreadView` with `items: readonly ThreadItem[]`, `revision: bigint`, `hasOlderItems: boolean`, `eligibleAgent: Agent \| undefined` and `ready: boolean`. | Items 6–8 read the same scope's store projection. Item 6 requires `ready` for exact-turn controls. Items 7–8 present only `eligibleAgent` and its thread. |

Read item 2's `currentLead` whenever either source changes. For the selected lead's `WatchThread`, replace the complete window, cut flag and exact revision on each attempt's first `all`, including when empty. Apply only initialized current deltas. Use whole items ordered by their exact `bigint` number. A saved item's own delivery revision advances the thread. Ignore lower deltas and callbacks from retired attempts. A thread removal is reserved and receives a replacement snapshot if unexpectedly observed. Paging stays outside Sprint 5.

Publish the state, active turn, stopping and failure phase together when initialized thread evidence reaches the candidate Agent revision. Process Agent changes at the same revision in watch order. A candidate ahead of the thread can leave the prior eligible Agent visible, with `ready=false`. Readiness requires the current initial snapshots and the latest current Agent to be backed by the thread. On reopen the old transcript and state can stay visible while awaiting the snapshot, with `ready=false`. Accept even a lower replacement snapshot, then replace items and revoke unsupported state in one update, using the existing pending presentation. A lower snapshot retires the Agent attempt that backed the old window. If a later Agent attempt has already initialized, its qualifying snapshot supplies the replacement. Otherwise request one Agent refresh and await its snapshot. Compare with the old window's attempt even if Agent arrives first. While a new lower Agent revision is observed ahead of the replacement thread, hold it pending so it cannot publish against a view of the older history. (architect-r1 2, logic-r1 2)

| Tests written first in `agent-thread.test.ts` | Initial red and required assertions |
|---|---|
| `thread projects ordered evidence` | The real handle publishes no eligible lead. Feed future idle with a high feed position before two interleaved items and their delivery barrier. Show Working until all evidence is applied. Reverse delivery, include a fast complete first turn and two distinct Agent states at the same revision. Use an empty snapshot above the safe JavaScript Number range and distinguish its revision from its successor. |
| `thread replaces and fences attempts` | Feed a capped snapshot, a whole-item replacement and an empty new window. Check numeric order and the new cut flag. Release the held prior-attempt callback through the fixture bridge. Assert callback arrival, rejection and no marked item. Close the handle, release an old callback and assert no foreign projection. |
| `thread rollback retires the old presentation` | Start Idle on a completed answer. Replace the window at a lower revision, with the newer Agent attempt arriving before or after it. In the replacement update, the old Idle and exact-turn readiness disappear. A delayed obsolete callback changes nothing. Fresh eligible Working at the replacement revision may publish. |

This item is risky because the watches can reorder. Mutate the barrier to use feed position, coerce the revision to Number, append a replacement and accept a retired attempt independently. Require each corresponding assertion to fail.

**Item 6. Bind the lead actions**

This medium item follows 4–5 and owns `website/frontend`. It covers A3–A7, A20 and A22. Change `src/frontend/src/ui.tsx` and `src/frontend/src/server/agent-actions.ts`. Create `src/frontend/e2e/agent-actions.test.ts` and `src/frontend/e2e/support/agent-actions.probe.ts`. Freeze the following boundaries. Item 6 writes them, the focused test calls the production binding and item 7 consumes it once for both the head and composer. (architect-r1 5, critic-r1 3, logic-r1 7)

| Item 6 writes | Reader and use |
|---|---|
| `bindRealLeadActions(scope: SessionScope, agentId: string, thread: () => LeadThreadView, isVisible: () => boolean): () => LeadActions` in `agent-actions.ts`. | Item 6's hook and focused test use this same state and action boundary. The binding owns the visible lifetime and reads session-owned drafts and intents. |
| `useRealLeadActions(scope: SessionScope, agentId: string, thread: LeadThreadView): LeadActions` in `ui.tsx`. | Item 7 creates a binding per mounted lead. The hook supplies the latest view to the action boundary and invalidates visible effects on unmount. |
| `LeadActions` with `draft: string`, `setDraft(text: string): void`, `canSend: boolean`, `cancelTurn: bigint \| undefined`, `canCancel: boolean`, `showStop: boolean`, `canStop: boolean`, `send(): void`, `cancel(turn: bigint): void`, `stop(): void`, `canReplay(kind: 'send' \| 'cancel' \| 'stop'): boolean` and `replay(kind: 'send' \| 'cancel' \| 'stop'): void`. | Item 7 passes `leadActions?: LeadActions` to the existing `Composer` and binds the same object to the head menu. The focused test exercises the returned methods without the project shell. |

Use one policy for both controls. Record a pending write synchronously before awaiting transport. Recheck the current action inputs on dispatch. The browser learns user items, state, stopping and terminality from watches.

| Action | Fresh eligibility |
|---|---|
| Send or Enter | Nonblank draft, current Agent and thread, current online machine, eligible idle with no active turn, no watched or local pending stop, and no pending send. Keep the single-flight latch through acknowledgement until the watch shows the accepted turn. Use the returned turn only to correlate watched evidence. |
| Stop this reply | Positive active turn in the eligible Agent, current Agent and thread, current online machine and no in-flight cancellation of that turn. Capture the displayed turn at the click, including after an uncertainty note on that same connected active turn. |
| Stop agent | Current session, selected lead and current authoritative nonfinal Agent, including when the machine is offline or the thread is withheld. Disable during an unresolved transport attempt, acknowledged local stop or watched stopping. Keep the acknowledgement latch until the watch shows stopping or finality. |

A fresh message submits the original text, and fresh cancellation and lead-wide stop address the captured target. Shift plus Enter and text composition do not submit. The lead-wide stop uses the authoritative record for readiness only. The header state and any terminal composer still obey the revision barrier. (architect-r1 3, critic-r1 4, logic-r1 4)

A deliberate replay invokes the frozen procedure, body and key under the current owning session within the 23-hour window. It does not consult fresh eligibility. Apply this even when an accepted send has made the lead busy, a turn has been superseded or a stop has made it final. An existing on-screen control may recover its own unresolved intent when it still represents that action. Send can recover an unchanged draft while it is working. A click on Stop this reply for a successor uses a new intent and its own displayed turn. Preserve the original turn for explicit replay of its intent. A control dedicated to retrieving a receipt when the original control has gone awaits the owner. No automatic resubmit occurs. (architect-r1 1, critic-r1 1, logic-r1 1)

Carry session-owned action bookkeeping independently of the mounted composer. Increment the draft generation on each edit. An accepted send may clear the draft only if its captured generation and composer lifetime still match. A remount with the same lead or an A-to-B-to-A edit invalidates visible effects from the earlier attempt. A current authentication error still ends the session. Discard other obsolete feedback. (logic-r1 8)

Reuse the existing final composers and unavailable feedback for Resume and Sign in on. Remove the resume promise. Label the textarea Message. Refuse attachments before acceptance and omit the instructional drop overlay. The inactive menus, context dash and empty picker presentation await owner review. Keep the existing controls that have a real action, with no simulated calls or invented figures. (architect-r1 6, critic-r1 5, logic-r1 10)

| Tests written first in `agent-actions.test.ts` | Initial red and required assertions |
|---|---|
| `lead actions use independent readiness` | The production action boundary sends nothing. Show valid idle Send and exact-turn Cancel as positive controls. Reopen Agent, thread and machine independently and assert zero fresh Send or Cancel during their respective gaps. Hold the thread throughout Stop agent in both online and offline cases. Require the exact lead, no local finality, and no duplicate stop. While the stop reply is pending, acknowledged or watched as idle-and-stopping, require zero fresh sends. Double-submit a valid send and require one call. |
| `lead actions replay the original requests` | Lose all three committed action replies in separate cases and move the watches past each fresh gate. Call the deliberate replay entry and compare decoded body, key, original receipt and one effect. Use a turn beyond the safe Number range and prove a fresh successor cancel uses its own turn and key. Send a 32,768-byte escaped and multibyte payload and preserve the one-byte-over draft on a fixed refusal. |
| `reply handling preserves newer drafts` | Hold success across an A-to-B-to-A edit and hold refusal across a same-lead remount. Repeat across lead, session and server changes. Require unchanged new draft and no stale toast or navigation. A current expired action returns to Login through the same expiry boundary. |

This item is risky because it combines ordering with protected requests. Mutate the online test into the lead-wide stop, read turn at response time, bypass the pending latch, replace a retry key, and clear by string equality in separate trials. Require the matching assertions to fail.

**Item 7. Mount the real routes and the lead shell**

This medium item follows 4–6 and owns `website/frontend`. It covers the five approved changes and browser integration for A1, A3–A6 and A20–A22. Change `src/frontend/src/app.tsx`, `src/frontend/src/screens/auth.tsx`, `src/frontend/src/screens/mission.tsx`, `src/frontend/src/screens/repo.tsx` and `src/frontend/src/screens/center.tsx`. Create `src/frontend/e2e/agent-views.spec.ts`. Keep the existing project tabs, Goal block, truthful empty states and Lead toggle. Before owner review of the individual view recommendations, reuse the existing unavailable body when records cannot support a view. Leave unknown addresses on the existing missing-page body. Ensure the visible lead starts the one watch. Use the existing one-pane shell at narrow widths. Its initial pane preference awaits review. Route known real project and repository addresses before any sample redirect or actions.

In `RepoCenter`, keep the existing new-project entry and checkout facts. A real repository whose joined project list is nonempty must not show No projects. UNREVIEWED MECHANISM. Until the owner approves the linked widget, use the existing unavailable body for its data and keep the working links in the tree. After approval, render only joined project names linking to their End result, filtered by repository identifier. Item 2 writes the joined projection and item 7's `RepoCenter` reads it. (critic-r1 6)

Use the same action binding for the head and composer. Item 7 renders the watched text rows as plain text to prove the production barrier on its own commit. Item 8 extends the renderer. In real mode use the existing Login outcome controls and declarative statuses. Omit inherited Login and disconnect instructions from the reached real paths. Approval-dependent copy and body cases enter the frozen tests only after the owner decision. Cover visible and accessible labels, including invalid forms, drag and Remove machine. (architect-r1 5–6, critic-r1 3 and 5, logic-r1 7 and 10)

| Tests written first in `agent-views.spec.ts` | Initial red and required assertions |
|---|---|
| `real routes join and mount one visible lead` | No joined project route opens. Test direct `/p/<id>/end-result`, project root, Questions, a supported unavailable project tab, an unknown address, a repository with and without a folder, and an ordinary login expiry. Check Goal and Not written, one watch while visible, none while hidden, and a retained historical route after removal. Visit the other existing route patterns in the owner inventory for absence of sample actions. Add exact proposed body assertions only after approval. The approved repository list case checks its joined link and follows it to End result. |
| `lead stays working until the answer is shown` | Withhold the ending delivery and send idle first. Show Working until the final text is rendered in that same update. Reopen to a lower revision and retire old Idle and its controls in the replacement render. Repeat at both widths. |
| `lead controls send the displayed turn and stop without the thread` | Use Send and Enter on idle, confirm refusal keeps text and replay while working. Send an exact-turn cancellation. Withhold the thread and use the head menu to stop online and offline leads. Verify watched Stopping and finality, unavailable Resume and Sign in on, and the absence of the resume promise and attachment instructions from visible and accessible text. |

This item is risky because a second state or action source could bypass the data and action bindings. Mutate the shell to read raw status, mount a hidden thread and gate the head stop on thread readiness in separate trials. Each test fails at its matching observation.

**Item 8. Render the transcript and local history**

This medium item follows 7 and owns `website/frontend`. It covers the read path of A1–A2, A5, A8, A11–A13, A15–A16 and A20–A22, and the local restore effects. Change `src/frontend/src/screens/mission.tsx` and `src/frontend/src/css/mission.css`. Create `src/frontend/e2e/agent-transcript.spec.ts`. Use stable item numbers. Render user and agent text, fenced text, tool titles and watched statuses, and notes with fixed copy and optional masked subject. Keep references, links and tool text inert. Use plain text for inline reference syntax and no action under fenced shell text. Preserve the cut flag in the projection. Its optional on-screen marker awaits approval. Follow growth only for a reader already at the end and preserve a reader's position otherwise. (critic-r1 7)

| Effect after a restore | Browser reads | Expected local effect |
|---|---|---|
| Start | `Agent.failure.reason` as `AGENT_FAILURE_REASON_HISTORY_RESTORED`, with `before_start`, and `THREAD_NOTE_KIND_AGENT_FAILED`. The other liveness fault is `AGENT_FAILURE_REASON_PROCESS_NOT_REPORTED`. | The appropriate failed composer and reason appear. The project stays readable. |
| Prompt | `THREAD_NOTE_KIND_HISTORY_RESTORED` with the affected `ThreadItem.turn`. | Show uncertainty beside the user item for that turn. Do not recreate the send. |
| Cancel | `THREAD_NOTE_KIND_CANCELLATION_UNCONFIRMED` with the affected `ThreadItem.turn`. | Show uncertainty on that reply. Stop this reply remains available while the same turn stays active and connected. |
| Stop | `Agent.stopping` and the later confirmed final state. | The line stays Stopping across the restore. The lead's final state comes from the watch. |
| New repository | `CreateRepository` returns `deadline_exceeded` with the fixed unknown outcome. | Preserve the name in the dialog as item 4 specifies. |
| Scan and restart | `Client.failed_requests` in the machine watch. | The bell retains two kinds and expiry. |

When the affected turn is outside the window, use the note's chronological position. Render its item once. A late item never revives a final lead. Use the five provisional placements from the design of 2026-11-28. An additional bell placement and changes to the fixed copy await the owner. (architect-r1 6, critic-r1 5, logic-r1 10)

| Tests written first in `agent-transcript.spec.ts` | Initial red and required assertions |
|---|---|
| `lead follows growth at the end` | Grow the last item without appending one, before and after scrolling away, at both widths. Include long unbroken text and a tool update. Check the scroll position and horizontal bounds. |
| `restore effects stay with their action` | Deliver the two failure phases, missing liveness, a masked refusal subject, late output after finality, separate prompt and cancel notes and a watched stop held through replacement. Verify the note sentences and placement, including a note whose turn is outside the window, and no new bell kind. The unknown repository case is in item 4. |
| `real thread text has no application actions` | Deliver a reference-shaped string and a fenced shell block. The text is visible without links or Paste in terminal. |

This item is risky because restoration and growth can change the visible reading position. Mutate the renderer to place a note on the newest turn, scroll only on row count, and add a reference link or terminal action in separate trials. Each matching test fails.

**Design artifact.** The [website design](../../../docs/specs/2026-11-27-running-an-agent-design.md#the-website-in-sprint-5) and [restore placement](../../../docs/specs/2026-11-27-running-an-agent-design.md#what-a-failed-command-of-sprint-5-shows-after-a-restore) give the text brief.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| The composer or header sends the wrong turn or publishes early idle. | High | Gate displayed state and exact-turn actions on current thread evidence. Gate the lead-wide stop on the current authoritative Agent. Check exact decoded targets. |
| A reader loses their place on phone or at the end of a long answer. | Medium | Use the existing toggle, stable row identities and a scroll-on-growth test at both widths. |
| A restored command loses its history or is offered again automatically. | High | Anchor each note to its watched turn and keep uncertain writes explicit. Preserve only the established bell entries. |

**Verify.** A website worker runs item gates 5–8 with the controlled peer, including both widths for the production shell. The orchestrator runs Host 1–2. The owner runs deployed A22.

**Verification commands and environments**

Website workers use pinned Node.js, the package manager and the loopback fixture. The orchestrator runs the paired and private-stack checks because the worker cannot run a real client and may lack PostgreSQL.

The worker runs `pnpm exec playwright test --config src/frontend/playwright.config.ts` with the files in the corresponding item row. Require exit zero on the exact item commit. Freeze the inputs and expected assertion failures first. The builder runs the named mutations against those frozen assertions. Items 2, 3, 5 and 6 supply browser probe entries to item 1's fixture. Each entry imports the real item interfaces and drives them in the browser.

| Check | Executor | Files or observation |
|---|---|---|
| 1. Discovery | Website worker. | `agent-discovery.spec.ts repository-discovery.spec.ts`. The full-name matrix and both actual sample paths pass. |
| 2. Workspace | Website worker. | `agent-records.test.ts agent-workspace.spec.ts machine-status.spec.ts failed-machine-requests.spec.ts`. Current collections, slots, session clearing and both bell kinds pass without a project shell. |
| 3. Choices | Website worker. | `agent-choices.test.ts`. The production resolver reads current watch records and default permission. |
| 4. Creation | Website worker. | `agent-create.spec.ts add-repository.spec.ts add-repository-review.spec.ts`. Both stage receipts join and navigate once without requiring the rendered target. Attachment and refusal cases pass. |
| 5. Thread | Website worker. | `agent-thread.test.ts`. The production handle shows the ordered projection and survives replacement before item 7. |
| 6. Actions | Website worker. | `agent-actions.test.ts`. The production binding dispatches through its own transport and passes without item 7. |
| 7. Routes and shell | Website worker. | `agent-views.spec.ts`. Direct routes, the rendered barrier and lead controls pass at both configured widths. |
| 8. Transcript | Website worker. | `agent-transcript.spec.ts`. Thread content, scrolling and restore placement pass at both widths. |
| Integrated Website | Website worker. | Run the full Playwright command with no selector. Run `pnpm --filter @lgtm/frontend typecheck`, `pnpm --filter @lgtm/mock-server typecheck`, `pnpm --filter @lgtm/frontend build` and `node scripts/check-private.mjs`. Require exit zero and no skips in the frozen Sprint 5 cases. |
| Host 1 | Orchestrator. | Run `deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 25m -v ./src/linktest/...` on the runtime candidate with the Stack plan's required checks. Require exit zero and no skips for those checks. |
| Host 2 | Orchestrator. | Prove the joint revision 3 candidate from the rollout order on the host's private stack with the scripted agent. Compare both actual sample replies and the real server from the same website build. Use the Stack plan's isolated project name, state folder, image tag and loopback port. (seam 11) |
| Deployed A22 | Owner step. | On the deployed stack, start a lead and observe a growing reply, a sent message, a cancellation, the restored view after reload and a stop of the idle lead. The deployed check and separate installed adapter preflight gate no Website item. |

**Post-build checks**

| Scenario | Expected result |
|---|---|
| Lose each protected reply after a real commit and then change machine presence, choice, current turn or finality. | A deliberate retained replay returns the original reply from the same key and body and produces one effect. Use the original control when still present and the production binding for a missing control. Show a manual attachment after unknown creation, with the original goal and no second repository creation. |
| Withhold the ordered ending delivery, then restore an earlier database while the column stays open. Exercise both orders of replacement delivery. | The integrated browser shows Working until the full answer arrives. A lower snapshot retires old Idle and exact-turn controls in the replacement render. Stop agent can record the exact lead while its machine is offline or its thread is withheld. |
| Replace each collection with an empty snapshot. Later change servers while holding old success and refusal replies and use overlapping identifiers. | Only current data, draft and route remain. A current expiry returns to Login. After separate machine removal, read the retained project, failure and thread. The bell still offers only its two kinds. |
| Exercise the actual sample transports and the private-stack real agent using the same website build. Send escaped and multibyte text at and one byte beyond the boundary. | Samples sign in and simulate locally with empty service lists and zero new calls. The real path sends the exact legal text and optional presence. The fixed over-limit refusal leaves the draft. |
| At both widths present long growing text with fenced commands, reference-shaped strings and a restore note for an earlier turn outside the window. | The note is shown once. Agent text supplies no application action. Growth follows a reader at the end and preserves the reader's position above it. |

**Open design questions**

| Question | Disposition |
|---|---|
| Does the standalone adapter work under the installed service? | Leave the separate adapter preflight to Client Runner and the deployed A22 run to the owner. The website consumes the resulting choice descriptions. |
| What happens to a waiting result whose event vanished? | The History design and contract fold resolve the rule. This plan answers the website presentation. Link, Agents and Projects own settlement and local record writes. |
| How does a send steer a running turn? | Leave it to Sprint 6. The current composer submits only while idle. |
| Does Claude Code apply its sandbox under the Agent Client Protocol? | Leave it to the tool-secrets design and the existing security issue. The website treats received text as display data. |
| Where should a restored action appear? | Use the authorized provisional local placement. Leave a second bell placement, its copy and replay behavior for the owner. |
| What replaces the fixed copy, and how are unavailable views presented? | Leave the additional visible decisions and complete copy table below for owner review. The transport and existing component reuse are specified here. |
| Can the runner detect an identical first commit in a replaced checkout at the same path? | Leave the identity extension to issue 1718. No path selection or reservation inference moves into the website. |

</details>

<details><summary><b>Traceability (gate 4)</b></summary>

The source universe is the [foundation design](../../../docs/specs/2026-11-25-go-rewrite-foundation-design.md) decisions D1–D23, rules R1–R11 and checks C1–C13, the [running-agent design](../../../docs/specs/2026-11-27-running-an-agent-design.md) cross-sprint rules and Sprint 5 sections with A1–A22, the [history design](../../../docs/specs/2026-11-28-server-authority-on-history-design.md) and H1–H13, the [contract fold](../../../.foundry/go-rewrite/results/fold-go-s5-contract-r1.md) names and Website requests, the round-3 fit and logic handoffs, the [Sprint 5 seam report](../../epics/go-rewrite/sprint-5-seams.md) and decisions 1–29 in [decisions.md](decisions.md). Foundation numbers follow the source order. Every A and H check is assigned below. (seam 11)

| Source item | Workstream | Status |
|---|---|---|
| Foundation D1, D5, D11, D13–D14, R1–R5, R7–R8, C1–C4. | 1 and 2 | Use reviewed service names and protected generated callers. Shared server watch, durable storage and session issuance are server responsibilities. |
| Foundation D2–D4, D6–D10, D12, D15–D23, R6, R9–R11 and C5–C13. | 1, 2 and 3 | The website preserves scope and renders text as data. Program, deployment, database, vault, preview routing, permission and later-wave choices stay with their owners. Reuse repository code and respect copying credit. |
| Running-agent rules for identifiers, link interface, evidence, clocks, prior-run replay, budgets and one filter. | 1, 2 and 3 | Use exact identifiers and revisions. Preserve goal and message bytes. Consume filtered display records. Link and runner own event filters, replay, outcome evidence and clocks. |
| Sprint 5 link, parts, reservation, current inventory and removal rules. | 1 and 2 | Consume readiness refusal, held-folder count and retained project history. Stack tests actual ownership, cleanup and admission. |
| Sprint 5 website contract, records, state table, thread items, choices, size, refusal, owner surfaces and open questions. | 1, 2 and 3 | Implement items 1–8, with the approval table below. |
| Sprint 5 commands and events, runner order, output, permission levels, adapter and process rules. | 2 and 3 | Preserve the five permissions, exact turns, plain text and status. Client and server prove the process and storage semantics. |
| History decisions, reset, replay, client stop, contract, left-out behavior and website rules. | 1 and 3 | Preserve revised discovery and machine alerts. Use the Sprint 5 local restore projections. Host proves command and history behavior. |
| Fold Website requests. | 1, 2 and 3 | Items 1–2 pin exact watches, replaced snapshots, no sample AgentService, both actual revision-1 replies and session clearing. Items 3–4 pin choices, receipts, retained inputs and readiness. Items 5–8 pin the exact barrier, local effects, both stops, obsolete replies, two widths and growth scroll. |
| Round-3 fit and logic handoffs. | 1, 2 and 3 | Carry returned repository identity, obsolete replies, growth scroll, both stops, the view inventory, earlier-items flag and the browser byte fixtures. Server registration, service-user setup and real release, replay and buffer fixtures stay downstream. The send-permit saturation test is a Link and Stack request. |
| Sprint 4 R13 and the preceding History website work. | 1 | Use the existing discovery, status and bell tests and extend them to the full advertised mode. |
| Sprint 5 seam report. | 1, 2 and 3 | Separate declaration landing from the joint cutover. Keep Item 1 within the Website scope and carry forward the existing browser proofs. (seam 11) |
| Decisions 1–29. | 1, 2 and 3 | Technical assumptions, owner decisions and approval boundaries are logged. (seam 11) |

**Sprint checks and proof owners**

| Check | Website proof using the scripted transfer | Proof kept by `go-s5-stack-checks` |
|---|---|---|
| A1 | Items 3–5 and 7–8 prove choices, verbatim goal, joined lead and two growth updates before Idle. | The real start reaches the correct checkout, mode, model and effort once. |
| A2 | Items 5 and 7 prove immediate completion and display after thread evidence. | The real stand-in can end the first turn immediately without losing text. |
| A3 | Items 6–7 prove fresh idle submission, retained refused text and exact replay after the gate changes. | Exactly two accepted prompts reach one real session and are stored once. |
| A4 | Items 5–8 prove exact visible turn, cancellation note and isolation from a successor. | The same real session handles the next turn, an old cancel leaves it intact and a held prompt is withheld. |
| A5 | Items 7–8 render failed-after-start with the watched reason. | The timeout, child exit and release order are measured on real processes. |
| A6 | Items 6–7 exercise starting, working, idle and offline stop, independent of thread readiness. | Both processes exit before stopped. Start interruption and offline delivery take effect. |
| A7 | Items 6–8 keep Stopping through repeated watched observations. | The real server sends a fresh stop after expiry and sees matching cleanup. |
| A8 | Items 5 and 7–8 prove replaced snapshots and identical ordered text. | The real server restart, missed acknowledgement and retained event replay keep the same live session and text. |
| A9 | None. | Kill the client at all three points and observe confirmed teardown and later failure. |
| A10 | None. | A queued start crosses restart and runs once under the same reservation. |
| A11 | Item 8 renders failure. Item 2 keeps the watched folder hold. | Eight-minute failure, second creation refusal and release after confirmed reconnect occur in order. |
| A12 | Item 8 retains finality and accepts late watched output. | A late real start cannot revive the failed lead or release its hold prematurely. |
| A13 | Items 3–4 prove the standalone Automatic review field. Item 8 renders the masked refusal subject. | The mode precedes the real goal and permission requests get refusal or cancellation. |
| A14 | None. | Prove adapter integrity and start under the installed service. |
| A15 | Item 8 renders agent content as inert text. | Observe the upstream filter's guarantees across buffers, stored items and diagnostics, without hazardous material in the browser fixture. |
| A16 | Items 5 and 8 check whole-item ordering, growth and the stop note. | The real buffer preserves all accepted output in order under pressure and stop. |
| A17 | Item 4 proves the body, retained fields, original-key late success and manual attachment. | Actual creation, unborn main, invalid or existing names, and unknown outcome followed by attachment. |
| A18 | Items 2–4 prove usable cut choices and exclude failed descriptions. | The real description budget, truncation and replacement behavior are proven upstream. |
| A19 | Items 2 and 4 prove held-final counts and fixed refusal with retained fields. | The real server refuses at capacity and accepts after confirmed release. |
| A20 | Website 7, `lead stays working until the answer is shown` in `agent-views.spec.ts`. Both widths, lower replacement and ordered final thread evidence. Website 2 and 5–8 supply the supporting browser checks. Agents 3 provides the ordered-delivery premise and verifies empty snapshot and reread. (seam 11) | Stack consumes this browser case. |
| A21 | Items 2 and 7–8 prove retained project, failed lead and thread through replacement after removal. | The removal commit and confirmed client process exit. |
| A22 | Items 1–8 prove browser steps with scripted responses. The integrated shell runs at both widths. | The owner performs the full flow with deployed real Claude Code. |
| H1–H4 | No paired proof. Item 2 supplies the existing scan and restart projection regression for H3–H4. | Older or missing history, handed-over scan and restart rejection, and no repeat. |
| H5 | Item 4 preserves old folder feedback and tests the new creation effect. | The retained result keeps its outcome and a reportless look fails in the real server. |
| H6–H10 | No paired proof. Item 2 preserves the browser's single-entry projection from H8. | Replay, raised mark, lost Welcome, invalid numbers and unchanged damaged-history stop. |
| H11 | Website 2, `failed-machine-requests.spec.ts` and machine-status regression. No Out of sync or reason line in current machine views. (seam 11) | Retain the deployed smoke check with admitted restored machines. |
| H12 | Website 2, `real agents keep the history bell limited to machine requests` in `agent-workspace.spec.ts`. Keep browser time advancement a negative control, then deliver the real projected update in the combined evidence. (seam 11) | H3 supplies the real restored scan. `TestWatchClientsExpiresRestoredRequestsWhileIdle` supplies server-clock expiry. Use `TestWatchClientsDismissesRestoredRequestsOnRetryAndRemoval` for server retry supersession. |
| H13 | None. | Admit and reset both real pending-boundary cases. |

</details>

<details><summary><b>Guardrails triggered (gate 9)</b></summary>

| Repository rule | How this plan satisfies it |
|---|---|
| `AGENTS.md` names the static website and shared Protocol Buffers contract. | TypeScript and Preact consume the generated website clients. Other changes are requests to their owning plans. |
| `AGENTS.md` makes the old packages, mock designs and plugins references. | New website design and implementation are planned in `src/frontend/`. The engine in `src/mock-server/` is a read-only reference. |
| `AGENTS.md` requires credit for copying code. | Reuse project components and helpers. The plan requires no copied third-party code. |
| `AGENTS.md` records problems in the issues list. | The bounded planner hands off findings and security points in the result. The orchestrator owns any issue edit. |
| `AGENTS.md` uses pull requests and protects the reference repository. | The orchestrator owns landing. The planner makes no Git write. |
| `AGENTS.md` sets the writing and privacy rules. | Use relative paths, dated decisions and no private details. Run the privacy scan against the candidate. |
| Foundation R2, R5, R8, R9 and R10 and the build loop's phase 4. | Wait for reviewed generated bindings. Keep authenticated, shared watch calls and fixed feedback. Render agent text as data. Freeze tests with red and mutation evidence. Paired tests use real PostgreSQL on the host. |

</details>

<details><summary><b>Execution sizing (gate 10)</b></summary>

| Unit | Work area | Scope | Complexity | Why this complexity | Attack pass | Depends on |
|---|---|---|---|---|---|---|
| 1 | mobile-ui | `website/frontend` | medium | Discovery and two sample observations share one controlled transport fixture. | Round 1 folded | Generated Website contract. |
| 2 | mobile-ui | `website/frontend` | medium | Three feeds reuse existing watch shapes, with one project join and machine projection. | Round 1 folded | 1. |
| 3 | mobile-ui | `website/frontend` | medium | One resolver applies the current description to the existing picker fields. | Round 1 folded | 2. Beside 5. |
| 4 | mobile-ui | `website/frontend` | medium | One form retains two keyed stages and uses existing attachment and project paths. | Round 1 folded | 3. Beside 5. |
| 5 | mobile-ui | `website/frontend` | medium | One selected thread and two evidence sources determine the eligible presentation. | Round 1 folded | 2. Beside 3–4. |
| 6 | mobile-ui | `website/frontend` | medium | One scoped binding serves three actions and a versioned draft. | Round 1 folded | 4–5. |
| 7 | mobile-ui | `website/frontend` | medium | The real route and existing shell consume frozen data and action seams. | Round 1 folded | 4–6. |
| 8 | mobile-ui | `website/frontend` | medium | One transcript renders existing record kinds and applies local restore placement and scrolling. | Round 1 folded | 7. |

Load. One vendor supplies two planners including the fold, three plan reviewers, eight test writers, eight builders and one post-build reviewer. That is twenty-two launches, with seventeen planned after this fold. The owner chose one vendor on 2026-11-26. Cross-vendor review is unmet. The orchestrator checks allowance.

The orchestrator materializes and validates the `website/frontend` scope against the linked epic row. The scope writes `src/frontend/` and reads the contract and mock implementation. (seam 11)

</details>

<details><summary><b>Attack log (gate 7, tier M)</b></summary>

| Round | New findings | Outcome |
|---|---|---|
| 1 | Three reviews. | The [findings register](attack/round-1-findings.md) records the dispositions. The [scouting record](scouting.md) records the fold probes and the alignment self-check. (seam 11) |

</details>

## For the owner

The running-agent design records five approved changes on 2026-11-28.

| Approved change | Where it appears |
|---|---|
| The lead's head menu adds Stop agent. | The existing lead column reaches it even from idle. |
| Resume and Sign in on show existing unavailable feedback. | The stopped and failed composers keep those actions for the later sprints. |
| The stopped composer loses its promise that Resume continues the last turn. | The real stopped composer keeps the honest status and draft feedback. |
| Paste in terminal leaves an answer's shell block. | Shell text stays readable and copyable as text. |
| Real views can show the existing unavailable body. | The individual bodies proposed below need a view-by-view review. |

The following recommendations are open. Items 2–8 use existing controls, outcome labels, truthful empty states and the approved unavailable body until a choice is recorded. The five local restore placements are provisional and are built as the design of 2026-11-28 directs. Show the fixed copy for review before the build. Open copy is excluded from frozen cases until approved. (architect-r1 6, critic-r1 5, logic-r1 10)

| Visible detail beyond the five approved changes | Recommendation |
|---|---|
| New project begins real work and waits for confirmation. | Keep the form and its existing selections and controls. Keep Creating… on the button while the browser waits for the matching records. Open End result once those records arrive. Keep the existing name field for a new repository. Use no extra progress panel. |
| The picker uses machine choices and reports unavailable selections. | Keep the four existing fields. Use the machine and harness sign-in as the subscription. Keep Harness default as the omitted value and show the server's listed labels. Show declarative feedback for an unavailable sign-in. Leave the permission control absent. Keep a valid cut list selectable and add no extra badge for it. |
| The dialog shows refusal, transport and restore outcomes. | Keep the fields and fixed unknown outcome. Use the existing Add repository dialog in a second tab and keep the first form open. Recommend an Add to shortcut in the unknown dialog that returns the exact saved identity to the original form. It avoids a tab switch and needs a same-tab draft handoff. |
| Accepted creation whose joined pair is absent after a restore. | Recommend a bounded, read-only recheck with declarative feedback in a later change. It needs a timeout or other positive evidence of loss and does not submit again. Keep Creating… and its existing close action. |
| The original cancel or stop control disappears after an ambiguous reply. | Recommend scoped receipt recovery from existing action feedback. It needs an added control for the original target. The current binding can recover the receipt when its control remains. |
| Saved lead permission in standalone mode. | Use the existing Automatic review fallback. Adding a persisted standalone setting would let the owner select a narrower or wider level and requires a decision on its storage and server scope. |
| Real project names, stages and branch data appear in existing views. | Use the server's name and available branch. Show Define, Goal and Not written. Keep existing tree and search positions. Suppress assignment-approval badges backed by no record. |
| The lead shows real messages, tool status and notes. | Keep chronological rows and the existing column. Use titles and status for tools. Keep the bounded transcript's older-items indicator as one informational line. Keep paging and tool details for Sprint 6. |
| Stop this reply and the live states appear in the bare lead composer. | Put the cancellation beside the active reply controls. Keep Stopping in the status line. Use the existing failed composer before start and stopped composer after start. Keep status words, with the fixed reason in the appropriate composer. |
| The context percentage, future menus and empty Context picker reflect real data. | Show a dash for context percentage. Keep the current Subscription, Model and Effort as single entries. Use the empty picker. Use the existing unavailable feedback for attachments. Preserve the current control placement. |
| The sample's turn and token counts disappear for a real lead. | Leave both out. The server supplies no such figures in Sprint 5. |
| The lead column behaves on a narrow screen. | Keep the existing Lead toggle and one pane at a time. Recommend opening End result lead-first. Keep the lead accessible beside other project routes. Follow output growth for a reader already at the end. |
| Machines shows real capacity and different removal feedback. | Count held leads in the existing Agents cell until release. Keep watched project and lead links in expanded rows, omit the sample worktree count and review any added checkout detail. Replace the pairing instruction with the next-connection consequence. |
| A failed action after a restore appears where it happened. | Keep start failure on the lead, sent-message uncertainty beside the sent message, cancellation uncertainty on that reply, Stopping on the lead and an unknown repository result in the dialog. Keep the bell to scan and restart. Decide separately whether the bell needs another shortcut. |
| Inherited input and authentication instructions. | Use the existing labels and outcome buttons. Omit the instructions for missing goal, name or folder path, the attachment drop cue, Login expiry, disconnect and re-pairing. Keep transport sign-in and watch errors out of rendered feedback. Review any further declarative copy. |
| Existing navigation points at Sprint 5 data only. | Apply the proposed inventory below. Preserve the project tabs, real repository navigation, and the existing unavailable terminal shortcut. Keep sample and embedded engine screens on their current routes. |

| View or entry point | Recommended body or behavior for a real project or repository |
|---|---|
| Project root and End result. | Show Goal, Not written and the existing empty Statements state. |
| Project Questions. | Reuse No questions. |
| Project Status and its review or message subviews. | Show the existing unavailable body. Its sample workflow, review and message data are unavailable. |
| Project Actions. | Use the existing unavailable body. |
| Project Design, including Screens, Design file, Browser and Architecture. | Use the existing unavailable body at each subview. |
| Project Files. | Show the existing Files unavailable body. |
| Project Git. | Show the existing unavailable body. |
| Project Settings, including General, Agents, Workflow and Previews. | Show the existing unavailable body. Show no assignment or settings write controls. |
| Secondary project addresses for board, sprint, task, team, agents, conversation, Chat, message board and terminal. | Use unavailable for recognized addresses and missing page for unknown addresses. Keep Lead reachable. |
| Repository Command center with a saved folder. | Keep the watched checkout facts and New project. Recommend a list of joined project names linking to their End result. Until approved, the widget uses the unavailable body when it has joined records. The workspace tree carries the working links. |
| Repository Board, Design and its subviews, Files, Git and Terminal. | Use the existing unavailable bodies. Keep the existing repository view navigation where it already appears. |
| Repository with a project and no remaining folder. | Keep the address and show the existing unavailable body. Set up and Stop tracking do not appear. |
| Terminal shortcut, including the keyboard shortcut where available. | Use the existing unavailable response. |
| Wide and collapsed project shell. | Use the existing lead column beside the selected view, and the existing Lead toggle on a phone. Narrow End result opens to the conversation with the same toggle to reach the goal. |

The table includes fixed refusals, reasons, notes and proposed browser copy. Contract strings stay exact. Sign-in and watch-lag replies trigger existing transitions instead of screen text.

| Source and placement | Fixed text for review |
|---|---|
| Contract  Fixed text for `AgentFailureReason.HISTORY_RESTORED`. | The machine's history was restored before the start could be confirmed. |
| Contract  Fixed text for `AgentFailureReason.PROCESS_NOT_REPORTED`. | The machine no longer reports this agent running. |
| Contract  Fixed text for `ThreadNoteKind.HISTORY_RESTORED`. | The machine's history was restored. This message may not have reached the agent. |
| Contract  Fixed text for `ThreadNoteKind.CANCELLATION_UNCONFIRMED`. | The machine's history was restored before cancellation could be confirmed. |
| Contract  Fixed text for `ThreadNoteKind.AGENT_FAILED`. | The agent failed before this turn could finish. |
| Contract  Fixed text for `ThreadNoteKind.AGENT_STOPPED`. | The agent stopped. Some output may be missing. |
| Contract  Fixed text for `ThreadNoteKind.OUTPUT_MISSING`. | Some output of the agent is missing here. |
| Contract `unauthenticated`. The session is missing or ended. | Sign in to continue. |
| Contract `unauthenticated`. The session ends during a watch. | Sign in again to reopen this watch. |
| Contract `aborted`. A watch falls behind the shared limit. | The watch fell behind and must be reopened. |
| Contract `invalid_argument`. A protected body is malformed. | The request body is invalid. |
| Contract `unavailable`. The machine is offline for a fresh CreateRepository, CreateProject, SendMessage or CancelReply. | The machine is not connected. |
| Contract `unavailable`. The machine is connected but checking held starts or awaiting unknown-start cleanup for CreateProject. | The machine is checking its running agents. |
| Contract `not_found`. A well-formed cancellation turn does not exist on the lead. | The turn was not found. |
| Contract `failed_precondition`. The saved path is no longer a folder. | The path is not a folder. |
| Contract `failed_precondition`. The saved folder is no longer a Git repository. | The folder is not a Git repository. |
| Contract `failed_precondition`. The folder does not match the selected repository. | The folder does not belong to the selected repository. |
| Contract `failed_precondition`. A repository lacks a usable saved folder on the chosen machine. | The repository has no usable folder on this machine. |
| Contract `failed_precondition`. The new repository folder cannot be read. | The folder cannot be read. |
| Contract `failed_precondition`. The new repository path is unusable or could not be safely reported. | The folder path cannot be used. |
| Contract `failed_precondition`. Git initialization failed. | The machine could not initialize the repository. |
| Contract `already_exists`. The folder belongs to another repository. | The folder is already saved for another repository. |
| Contract `already_exists`. The folder holds a lead. | A lead already holds this folder. |
| Contract `already_exists`. The new repository name exists. | That repository name already exists on the machine. |
| Contract `invalid_argument`. A name breaks the repository name rules. | The repository name is invalid. |
| Contract `invalid_argument`. A typed folder path breaks its existing rules. | The machine, repository, or folder path is invalid. |
| Contract `invalid_argument`. A goal or message is blank, contains a zero byte, or exceeds its byte limit. | The goal or message is invalid. |
| Contract `invalid_argument`. An identifier, turn, or supplied choice value is malformed. | The identifier, turn, or agent choice is invalid. |
| Contract `failed_precondition`. A harness is unsupported for the lead. | This harness cannot start a lead yet. |
| Contract `failed_precondition`. The selected harness is unavailable or a selected model or effort is absent from a current usable description. | The selected agent choice is not available on this machine. |
| Contract `invalid_argument`. The request key is invalid or missing. | The request key is invalid. |
| Contract `already_exists`. The same caller's key names a different request. | That request key was already used for a different request. |
| Contract `failed_precondition`. A turn is active when SendMessage arrives. | The agent is already answering. |
| Contract `failed_precondition`. The agent is starting when SendMessage arrives. | The agent is starting. |
| Contract `failed_precondition`. The agent is stopping when SendMessage arrives. | The agent is stopping. |
| Contract `failed_precondition`. The agent is final for a new SendMessage or StopAgent. | The agent has ended. |
| Contract `resource_exhausted`. The machine reached its agent limit. | The machine has reached its agent limit. |
| Contract `deadline_exceeded`. The repository call timed out waiting and its operation remains open. | The machine did not answer the folder request. |
| Contract `deadline_exceeded`. The repository command was expired or unsupported with no report. | The machine did not take the folder command. |
| Contract `deadline_exceeded`. The creation operation ended without proof of success, refusal or non-delivery. | The outcome of the folder request is unknown. |
| Contract `not_found`. The machine was removed while the repository operation was open or unknown. | The machine was removed. |
| Contract `not_found`, unknown machine. | The machine was not found. |
| Contract `not_found`, unknown agent. | The agent was not found. |
| Contract `not_found`, unknown project. | The project was not found. |
| Contract `not_found`, unknown repository. | The repository was not found. |
| Lead failure `AGENT_FAILURE_REASON_ADAPTER_MISSING`. | The machine has no adapter for the agent. |
| Lead failure `AGENT_FAILURE_REASON_SIGNED_OUT`. | Claude Code is signed out on this machine. |
| Lead failure `AGENT_FAILURE_REASON_CHOICE_REFUSED`. | Claude Code refused the selected agent choice. |
| Lead failure `AGENT_FAILURE_REASON_START_TIMED_OUT`. | The agent did not start in time. |
| Lead failure `AGENT_FAILURE_REASON_START_NOT_DELIVERED`. | The machine did not take the start command. |
| Lead failure `AGENT_FAILURE_REASON_START_INTERRUPTED`. | The agent's start was interrupted. |
| Lead failure `AGENT_FAILURE_REASON_FOLDER_MISSING`. | The repository folder is missing. |
| Lead failure `AGENT_FAILURE_REASON_FOLDER_CHANGED`. | The repository folder changed before the agent could start. |
| Lead failure `AGENT_FAILURE_REASON_PROCESS_ENDED`. | The agent's process ended. |
| Lead failure `AGENT_FAILURE_REASON_CANCEL_IGNORED`. | The agent ended after the reply could not be cancelled. |
| Lead failure `AGENT_FAILURE_REASON_CLIENT_RESTARTED`. | The client restarted. |
| Lead failure `AGENT_FAILURE_REASON_MACHINE_DID_NOT_ANSWER`. | The machine did not answer. |
| Lead failure `AGENT_FAILURE_REASON_MACHINE_REMOVED`. | The machine was removed. |
| Lead failure `AGENT_FAILURE_REASON_OTHER` or absent reason. | The agent failed. |
| Thread note `THREAD_NOTE_KIND_CANCELLED`. | The reply was cancelled. |
| Thread note `THREAD_NOTE_KIND_REFUSED`. | The agent refused this message. |
| Thread note `THREAD_NOTE_KIND_NO_USAGE_LEFT`. | The agent has no usage left. |
| Thread note `THREAD_NOTE_KIND_SIGNED_OUT`. | Claude Code is signed out on this machine. |
| Thread note `THREAD_NOTE_KIND_TURN_FAILED`. | The reply failed. |
| Thread note `THREAD_NOTE_KIND_PERMISSION_REFUSED`. Show its optional masked subject as data. | The agent's permission request was refused. |
| Thread note `THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED`. | This message did not reach the agent. |
| Thread note `THREAD_NOTE_KIND_CANCELLATION_NOT_DELIVERED`. | The cancellation did not reach the agent. |
| Thread note `THREAD_NOTE_KIND_CLIENT_RESTARTED`. | The client restarted. |
| New project with no usable sign-in. | No signed-in subscription is available for the project lead. |
| Transcript with an older suffix omitted. | Earlier messages are outside this view. |
| Machines removal consequence. | Agents on this machine end when it next reaches the server. |
| Existing fallback for an unexpected refusal or transport failure. | The server refused the request. The server did not answer. |
| Existing real-action reuse for attachment, Resume, Sign in on and unavailable terminal shortcuts. | This is not connected to the service yet. Nothing was changed. |
| Existing unavailable view prose. | `<View name>` is not connected yet. The service does not send this to the website yet. |
| Existing failed and stopped composer lines. | `<Agent name>` failed to start. `<Agent name>` is stopped. Your draft is kept. |
| Existing project and thread empty text used here. | No questions. No statements. No messages. |
| Existing and proposed labels for the real controls and states used here. | Message, New project, Create project, Creating…, Add to, Harness default, Goal, Define, Not written, Stop this reply, Stop agent, Starting, Working, Idle, Stopping, Stopped, Failed and the context dash. |
