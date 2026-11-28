---
topic: go-s5-web-agents
status: attack
tier: M
created: 2026-11-28
updated: 2026-11-28
epic: go-rewrite
---

# Start and talk to a real project lead from the website

## Overview

Sprint 5 lets the owner start a real project lead from New project. The dialog uses the choices available on the selected machine and can create a repository by name first. It opens End result when the server's project and lead arrive. End result shows the goal, and the lead's column shows its answer as it grows.

The owner can send another message while the lead is idle, cancel an active reply and stop the lead even while its machine is offline. When the website gets the lead's state before its last words, the column waits for those words before it shows the lead as idle. After a reload, the thread comes back from the server. Both existing sample transports still work from the same website build.

A lost creation reply can leave real work behind, so a retry carries the same request key and inputs. If a machine's history is restored, the website reads the known outcome at the lead, in its thread or in the repository dialog. The owner review below lists the proposed copy and the presentation choices beyond the five approved changes.

## Key decisions

One advertised mode enables real agent work. The website waits for the real project and lead records before it opens the project.

The server remains the source of project, agent and thread state. The browser holds the pending form and message only for its current session. The browser tests exercise lost replies, late watch frames and the lead's controls at both widths. The host runs the real client and database checks.

The owner's five approved changes and the open presentation choices are listed under For the owner. The [decision log](decisions.md) records the technical assumptions.

## Workstreams

### Follow the real workspace and keep both samples working

The website discovers whether the server offers real agents. It waits for the first four collections, then follows their changes. It keeps the historical project readable after its machine is removed.

### Start a lead from New project

The existing dialog uses the machine's choices. Separate saved request identities protect repository and project creation when either reply is lost.

### Read, reply and stop in the lead column

The lead column follows the visible thread. It shows the end of an answer before it changes the state, and it sends each stop action to its intended lead or turn.

## Rollout order

1. Finish contract generation and dispatch preparation. The orchestrator links the epic row, checks the Website scope and allowance, and runs the plan review. Bring the extra visible choices and the copy to the owner as recorded below.
2. Build discovery and the collections as items 1 and 2. Item 4 can build its reducer beside the collection item once the generated client is available.
3. Build the creation form in item 3. Connect the shell in item 6 and the lead controls in item 5 using the agreed interfaces. Run the website build and browser checks together at the integration point.
4. Once the integrated server advertises both services, run the paired and deployed checks on the host. The owner completes the installed-agent run.

---

<!-- ⛔ Implementation details and gate evidence follow. -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

**Workstream 1. Follow the real workspace and keep both samples working**

Discovery chooses the mode. Machines, repositories, projects and agents supply the first workspace. The browser retains a project after its machine goes away if the repository and lead still exist.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 1 | The three discovery paths select the right mode. The two actual sample replies keep revision 1, the sample flag and the existing advertised services. Sample sign-in, repository actions, project creation and simulation still run. | `discovery opens agents only with both real services` and the augmented sample cases in `repository-discovery.spec.ts`. |
| 2 | A direct project address waits for initial data. Later replacement snapshots drop omitted records. A retained project remains readable after its machine and folder disappear. The machine's agent count includes a final lead that still holds its folder. | `workspace waits for the four snapshots and joins exact records`, `workspace refresh replaces collections and keeps historical projects` and `machine slots count unreleased leads`. |
| 2 | Signing out, expiry and changing servers abort the new streams. A late old frame cannot cross those boundaries. The existing machine status and bell behavior pass in the full real-agent mode. | `workspace drops old sessions and late collection frames`, `real agents keep the history bell limited to machine requests`, `machine-status.spec.ts` and `failed-machine-requests.spec.ts`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 1 | Select real-agent mode and record actual discovery at both sample transports. | `src/frontend/src/server/api.ts` at `Api` and `openServer`. `src/frontend/src/server/sync.ts` at `connect`. `src/mock-server/src/engine.ts` at `getServer`. `src/frontend/e2e/support/repository-server.ts` at `observeBrowserCalls`, `serveRepositorySession` and `controlledWatch`. |
| 2 | Own the collections, readiness, replacement and session clearing. | `src/frontend/src/server/sync.ts` at `followWatch`, `updateWatchConnection` and `clearRepositorySession`. New `src/frontend/src/server/agent-records.ts` follows `src/frontend/src/server/repositories.ts` at `applyRepositoryChange`. `src/frontend/src/screens/service.tsx` at `Machines`. |

**Item 1. Extend discovery and build the browser fixture**

This medium item starts after the generated website contract. Item 4's isolated reducer can start beside it. It owns `website/frontend`. The item covers Sprint 5 discovery, the website portion of A20 and A22, Sprint 4 R13 and History H11–H12.

Change `src/frontend/src/server/api.ts`, `src/frontend/src/server/sync.ts`, `src/frontend/src/types.ts`, `src/mock-server/src/engine.ts`, `src/frontend/e2e/support/repository-server.ts` and `src/frontend/e2e/repository-discovery.spec.ts`. Create `src/frontend/e2e/support/agent-server.ts` and `src/frontend/e2e/agent-discovery.spec.ts`. Reuse the generated `AgentService` via `@lgtm/api/agents`. Add `Api.agents` and a separate `State.server.agentMode` capability. An optional browser state field can use false when absent so existing fixtures and the legacy embed entry point still select their current behavior. Require exact `lgtm.v1.ProjectService` and `lgtm.v1.AgentService` in `GetServerResponse.services` with `sample=false`. Keep the common Connect cookie transport and the existing revision check. Leave the mock's routes as they are. Clarify beside `getServer` that both mock transports share its revision-1 discovery and omit AgentService.

The fixture owns a real loopback Connect transport and typed request and response shapes. It exposes a per-procedure call log with request body and `Lgtm-Request-Key`, deferred snapshots, independently deferred action replies, abort observations and controls for old callbacks already past transport delivery. Use the existing per-call controls and per-test cleanup. An action receipt fixture responds from the logged original key and body when a lost reply is retried. It does not model process behavior or database semantics.

| Test written first | Initial red and required assertions |
|---|---|
| `discovery opens agents only with both real services` in `agent-discovery.spec.ts` | The capability stays false or absent for the full real case. Check a non-sample response with both full names, unknown extras, ProjectService alone, AgentService alone, an incorrect case and a sample flag even with both names. Only the full real case sets the new capability. Item 2 tests that the new streams open after sign-in. Assert the ProjectService-only repository view remains available and older discovery adds no new calls. |
| The two actual sample cases in `repository-discovery.spec.ts` | Extend `in-page sample keeps sign-in, sample work and simulation` and `standalone mock keeps sign-in, sample work and simulation`. Record the actual returned in-page message before any test rewrite and record the actual standalone discovery body. Assert `contract=1`, `sample=true` and absence of `lgtm.v1.AgentService`. Keep the older-server case and all its existing assertions. Extend both sample cases to create a sample project and observe a simulated reply while the new procedures have zero calls. The retained discovery values are baseline-green. The focused new real-mode assertion above starts red. |

This item is risky because discovery controls what is read after sign-in. Independently allow AgentService alone and ignore the sample flag. The discovery matrix must fail in the corresponding case. Advertise AgentService in the common sample discovery handler in a separate trial. Both actual sample assertions must fail.

**Item 2. Read and join projects, agents and choices**

This medium item follows item 1. It can run beside item 4 once the service clients are available because item 4 owns the thread reducer. It owns `website/frontend`. It covers the Sprint 5 website readiness, agent, removal and choice sections, A18–A21 and History H11–H12.

Change `src/frontend/src/server/sync.ts` and `src/frontend/src/screens/service.tsx`. Create `src/frontend/src/server/agent-records.ts` and `src/frontend/e2e/agent-workspace.spec.ts`. Consume `ProjectService.WatchProjects`, `AgentService.WatchAgents` and `AgentService.WatchHarnessChoices`. Use `WatchProjectsRequest` → `WatchProjectsResponse`, `WatchAgentsRequest` → `WatchAgentsResponse` and `WatchHarnessChoicesRequest` → `WatchHarnessChoicesResponse`. Use the generated `change` variants `all`, `saved` and `removedId`, the generated list properties `projects`, `agents` and `choices`, and each record's stable identifier. Mark readiness only after a real initial `all` from each of `WatchClients`, `WatchRepositories`, `WatchProjects` and `WatchAgents`. Choices can arrive later and gate only the relevant inputs. Keep startup on the requested project address while the four are pending.

Keep raw collections session-scoped. On each accepted frame, update the affected raw collection and re-evaluate the project join in the same browser store update. Keep only projects whose repository exists and whose watched lead matches `Project.lead_agent_id` and points back to that project as `AgentRole.PROJECT_LEAD`. A historical project can refer to a machine and folder absent from their current collections. Its repository and lead are still required. Export the session-owned query `projectReady(projectId: string, leadAgentId: string): boolean` for item 3. It checks the matched joined pair and usable current snapshots. Export `projectAwaitingJoin(projectId: string): boolean` for item 6. A requested project already in the raw project snapshot keeps the existing loading state while its repository or matching lead arrives. Show the existing missing-project body only after initialization when that project is absent from the authoritative collection. Store the server name and goal as received, stage Define, optional branch as reported and an empty assignment. Give the existing End result Goal block the verbatim goal and the existing Not written state. Track authoritative Agent state separately from the state published in the lead column. Item 4 orders that publication against the thread.

Replace the entire collection on every current `all`, including an empty one. Process later deltas only after that attempt initializes. Use the existing watch retry and current session fences, plus per-attempt identity for collections. Recompute the join when a repository frame arrives as well as when a project or agent frame arrives. A current `aborted` reopens and consumes a fresh snapshot. A current `unauthenticated` clears watched records, projections, subscriptions, thread state, local action drafts and pending responses. Sign-out, server change and unmount end the same watch lifetimes. Retain no real action draft or receipt key in browser storage. Keep the existing shell during transient reconnect and suspend creation completion until the relevant current attempts initialize. A first load shows the existing loading state until the initial snapshots have arrived.

Project a derived subscription for each described machine and harness. Match records by `HarnessChoice.id` when applying deletions. Use a collision-free encoding of the machine and harness pair as the local subscription identity, including when building a lead's current subscription before its description arrives. Only a signed-in usable Claude Code description offers a start. A signed-out description, a failure, a missing description and an unsupported harness are unselectable. Match model labels and default-model or model-specific effort labels by identifier and preserve the server's option order. A cut list stays usable when the description is usable. Keep the cut flag as data.

Count Machines slots from raw `Agent.client_id`, `Agent.state` and `Agent.holds_folder`. Count a lead except when it is final and its folder is free. Use `Client.agent_limit` as the denominator. Keep the machine's connection state from its own watch. Stage the removal dialog sentence in the copy table for owner review. The browser waits for watched loss of folders, failed leads and thread notes. The bell continues to consume only the existing scan and restart values of `Client.failed_requests`.

| Tests written first in `agent-workspace.spec.ts` | Initial red and required assertions |
|---|---|
| `workspace waits for the four snapshots and joins exact records` | The current website opens after only two lists. Open a project deep link, release the four snapshots in different orders, and check no premature workspace or missing-project page. Send an unrelated lead and then the matching lead with reciprocal identities. Require the real project in tree, search, list and the requested route. Include an unreported branch. Only the matched lead makes it visible. |
| `workspace refresh replaces collections and keeps historical projects` | The current workspace cannot show a real project. After all are live, end each new collection stream with `aborted`. Release replacement snapshots that omit one old record and that retain another project and lead across a removed machine and folder. Drop the omitted choice and agent and keep the retained project. Inject a late prior-attempt delta and assert its record stays absent. |
| `machine slots count unreleased leads` | The watched slots show no real leads. Emit starting, working, idle and final-held records and a final-free control. Count the first four. Clear the final hold and require the count to fall without a machine update. In the approved copy case, open the real Remove machine confirmation and assert that it places process exit at the next connection. |
| `workspace drops old sessions and late collection frames` | The new streams are absent. For each new collection force one current expiry and assert return to login, closure of the remaining streams and empty projections. Separately sign out, switch to a second server with overlapping identifiers, and release delayed old snapshots and errors. Only the second scope's records may appear. |
| `real agents keep the history bell limited to machine requests` | The real lead fixture cannot yet render. Emit a final lead and known scan and restart failure records alongside an unrelated kind. Machines shows ordinary states and the bell contains exactly the two known kinds. Choose the scan action and observe its existing procedure, then remove it by a watched update. Expire a separate entry on a watched update after ten minutes. |

This item is risky because readiness and clearing order affect protected records. Independently remove the lead from the readiness predicate, append a reopened snapshot, accept a superseded frame and count all final leads as free. Demand a failure from each corresponding test. Skip clearing the agent collections on expiry in a separate trial and require the session test to fail.

**Design artifact.** The approved design's [website section](../../../docs/specs/2026-11-27-running-an-agent-design.md#the-website-in-sprint-5) specifies the discovery and existing shell. The views and text proposed for that shell are in the For the owner section below.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A partial refresh opens the wrong project or drops a project whose machine was removed. | High | Join exact identifiers, replace only the scope that refreshed and test both facts on a direct address. |
| An old signed-in watch writes into a new session. | High | Abort scoped streams and check session and attempt after each yield, including deliveries staged beyond abort. |
| New bindings accidentally change sample discovery. | Medium | Observe the actual in-page and external discovery responses on the same built website. |

**Verify.** A website worker runs commands W1 and W2 below with the generated package and a local Chromium browser. The orchestrator runs the installed discovery comparison in Host 2 below. A physical device is unnecessary for this workstream.

**Workstream 2. Start a lead from New project**

The existing dialog sends the goal and the choices for the selected machine. A new repository is created first. The project opens after the website has proof of both records named in the create response.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 3 | The dialog sends the exact goal, advertised selections and a valid permission. A default model sends no model identifier. A removed or unusable choice cannot be sent. | `new project uses only current machine choices and preserves optional fields` and `create sends the decoded goal boundary unchanged`. |
| 3 | A new name uses one repository intent. A known repository uses none. Failures preserve the fields. Replaying lost replies uses both original keys with their original bodies, and a late result cannot close a different dialog. | `new repository and project retry their own receipts`, `unknown creation keeps the name and permits the existing Add repository flow` and `obsolete create replies cannot navigate`. |
| 3 | The dialog stays Creating… until the matching project, repository and lead arrive. Then it opens End result exactly once. | `create waits for the returned project and lead on both watches`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 3 | Send both creation calls from the existing dialog and select choices from the watched data. | `src/frontend/src/dialogs.tsx` at `NewProject`, `src/frontend/src/project-lead.tsx` at `useProjectLead`, and `src/frontend/src/screens/service.tsx` at `AddRepository`. New `src/frontend/src/server/agent-actions.ts` follows `src/frontend/src/server/folders.ts` at `folderIntent` and `callFolder`. |

**Item 3. Connect the New project dialog**

This medium item follows item 2. It can run beside items 4 and 6, subject to the shared page dependency below. It owns `website/frontend`. It covers Sprint 5's website, creation and choice rules, its size budget, the repository and start restore effects, and the browser portions of A1, A13, A17–A19 and A22.

Change `src/frontend/src/dialogs.tsx` and `src/frontend/src/project-lead.tsx`. Create `src/frontend/src/server/agent-actions.ts`, `src/frontend/src/server/agent-copy.ts` and `src/frontend/e2e/agent-create.spec.ts`. Keep a distinct real dialog path so the existing sample, ProjectService-only and embedded engine paths retain their current actions. The real form starts with the registered opener, otherwise the first online machine, otherwise an empty value. Keep the repository selector by machine and repository, and keep the existing Add to entry for a missing folder. If Add repository returns an identity, use that identity and its saved folder when the existing flow rejoins the watch. Keep the goal through the round trip. The server selects the physical folder. The browser sends no folder identifier and offers no fallback checkout.

Use the current machine's usable subscription and default-model efforts when no explicit model is selected. For an explicit model use only that model's current efforts. Changing the machine or selected choice invalidates dependent choices that no longer belong to it. Clear an effort when its selected model changes. Preserve an unselectable description as data. Read the saved lead permission through the browser settings object used by `useProjectLead`. Map the existing labels Read only, Ask before every change, Edit files without asking, Automatic review and Full access to `READ_ONLY`, `ASK_BEFORE_EVERY_CHANGE`, `EDIT_WITHOUT_ASKING`, `AUTOMATIC_REVIEW` and `FULL_ACCESS` respectively. Recognize the existing stored value where the current browser settings already supply it. If no valid saved choice is available to this workspace, send `PermissionLevel.AUTOMATIC_REVIEW`. Do not add a settings write path. The form adds no permission control. Use trim only to check whether the goal is blank. Send the original goal, including whitespace. Let the protected handler return the fixed validation refusal for invalid bytes. Preserve the existing fields.

Send `CreateRepositoryRequest` with `client_id` and `name` only when the existing new-repository option is selected. The contract accepts 1–128 bytes of letters, digits, dots, dashes and underscores, excluding `.` and `..`. Use the server’s fixed refusal for an invalid name. Follow the folder helper's 30-second transport wait for the server's 25-second call window. Use the returned `CreateRepositoryResponse.repository.id` and confirm the response includes the corresponding `folder` for the chosen machine. The returned identifier is enough to call `CreateProject` before the repository watch delivers it. Keep it as the selection for the second call across retries. Do not add an optimistic repository to the store.

Send `CreateProjectRequest` with `client_id`, `repository_id`, `goal`, `harness`, `permission_level` and optional `model_id` and `effort_id`. A default is absent on the wire. Capture `CreateProjectResponse.project_id` and `lead_agent_id` and wait on `projectReady(projectId, leadAgentId)`. Use the button's existing Creating… state through the complete wait. Observe the store, not a timer or matching names. A known success never resubmits while the browser waits for the records. Join the current snapshots and navigate once to `/p/<project-id>/end-result`. A close, replacement or superseded form ends its interest in the response. The durable effect can still arrive through the watch.

The shared local action boundary exports `requestKey(): string` and `actionOptions(scope: SessionScope, key: string, signal: AbortSignal): CallOptions` from `agent-actions.ts` for item 5. Options use the original session and caller signal. Each attempt checks the captured session, mounted dialog and frozen intent before applying either success or failure. Same-intent retries send one nonempty `Lgtm-Request-Key` and the exact same body, including optional presence. Use the existing folder intent's conservative 23-hour local replay window for each stage. Track wall and elapsed clocks from its first attempt. After the window, an unresolved intent requires a fresh deliberate action. The repository identity is the machine and submitted name. The project identity is its entire semantic input. An explicit goal or choice edit after repository success changes the project key but keeps the returned repository. An explicit edit of machine or new repository name replaces the repository intent. Keep both keys separate. A call refused after a lost response or a History unknown outcome preserves the original repository name and the original key for a deliberate same-intent retry during retention. Never automatically issue a fresh create. A machine loss while an intent is pending must not silently retarget the intent to a newly available machine. Separate editing a fresh intent from continuing an unresolved one. Reopening a discarded dialog starts a new deliberate action.

Use the fixed code-and-sentence pairs in the copy table, except that session failures call `expireSession` and watch lag reopens the watch. Send transport failures to existing error feedback. The control uses its existing outcome label. Use declarative labels or reasons for missing input and unavailable choices, including accessible feedback. Reuse the existing outcomes such as Creating… and Create project. The owner table records the recommendation for the signed-in requirement and the copy that the design leaves open. For an unknown creation, keep the form open and show the fixed unknown sentence. The existing Add repository and Add to flows are how a folder confirmed by the owner can be attached. Keep a reply from an earlier inspect or save out of any newer form.

| Tests written first in `agent-create.spec.ts` | Initial red and required assertions |
|---|---|
| `new project uses only current machine choices and preserves optional fields` | The existing real dialog cannot submit a real lead. Send a cut usable list, a signed-out list, a failure, no description and a subsequent withdrawal from a replacement snapshot. Check the options and absence of a static catalog model, the changed machine's effort lists, a saved level and automatic review without it. Submit one default model with an explicit default-model effort and one explicit model with its effort. Decode and compare the exact fields. |
| `create sends the decoded goal boundary unchanged` | No CreateProject request reaches the fixture. Use distinct nonblank goal bodies containing escapable characters and multibyte characters, at 32,768 and 32,769 decoded bytes. Include leading and trailing whitespace. Assert exact round-tripped text and the fixed over-limit refusal with the input preserved. The fixture returns the refusal. Server tests prove real body validation. |
| `new repository and project retry their own receipts` | The first unary request is absent. Lose a CreateRepository reply, return its recorded identity on a deliberate retry, then lose CreateProject's reply. Return its original identities on replay even if the watch has already added the project. Check distinct keys across procedures, one key and identical body across each retry, one repository operation and one project projection. Advance the browser clock beyond the local replay window for a separate unresolved action and check no fresh unilateral request. Return the fixed capacity and inventory-readiness refusals in separate attempts and assert that the fields remain intact. Prove a later project retry after a definitive refusal does not call CreateRepository again once it returned. |
| `unknown creation keeps the name and permits the existing Add repository flow` | The real form shows the older unavailable view. Return the fixed unknown outcome, inspect the same name, goal, machine and choices, and require no automatic second write. Exercise attaching an existing folder using the current Add repository entry. Separately use the existing Add to round trip for a known repository, with the goal and returned identifier. Also allow the original request key to retrieve a matching late success while retained, using a separate scenario. |
| `obsolete create replies cannot navigate` | A real request cannot be staged. Hold one reply from each create call past dialog close and replacement. In separate cases expire the session or switch servers, release the old reply and assert no chained create, changed fields or navigation. Include an old reply after a user's machine change and reuse an identifier on the new server. |
| `create waits for the returned project and lead on both watches` | No joined create reaches End result. Deliver the unary reply first, then the project, wrong lead, correct lead and repository, each under a separate release. Only the complete pair opens the project. Reverse the order and ensure the unary success is still required. Assert the exact End result goal, Not written and the URL. |

This item is risky because reordered responses can create duplicate work or open the wrong project. Independently replace the request key on retry, reconstruct the repository from its name, proceed on an obsolete repository response, and navigate immediately on the unary success. Each must fail its corresponding test. Send trimmed text in a separate trial and require the decoded body assertion to fail.

**Design artifact.** The existing New project layout is specified by the approved [website design](../../../docs/specs/2026-11-27-running-an-agent-design.md#the-website-in-sprint-5). The For the owner tables name the proposed details, feedback and outcomes of each control.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A lost reply produces a second repository or lead. | High | Retain immutable request identities across same-intent retries and join the two returned identifiers. |
| A removed choice or changed machine still supplies an optional value. | Medium | Resolve the latest watched machine and choice before freezing the action. Test exact payload and absence. |
| A successful retry replaces a newer form. | High | Capture session, dialog and intent identity before every request and recheck before showing feedback or navigating. |

**Verify.** A website worker runs W1 and W3 with generated messages and the controlled browser peer, at desktop and phone widths. The orchestrator runs Host 1 and Host 2 for actual creation, held folders, operation recovery and request-body validation. A22 needs the owner on the deployed stack.

**Workstream 3. Read, reply and stop in the lead column**

The existing lead column reads the selected lead's thread. It applies a state after the matching thread revision arrives. The controls address that lead and, for cancellation, the exact turn shown. Other project views use the same shell.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 4 | Ending a turn cannot advance the displayed lead before its last output or note. A replacement thread snapshot drops old rows. Repeated items replace whole content and stale streams contribute nothing. | `lead stays working until the delivered thread revision catches up`, `thread reopening replaces the window and fences late frames` and `an empty snapshot carries its own revision`. |
| 5 | A real lead accepts a message while idle, preserves refused text and copies the exact visible turn into a cancellation. Stopping works when the machine is offline and remains pending until the server's watched confirmation. | `send keeps rejected drafts and retries only the same message`, `stop this reply sends the exact visible turn`, `stop agent records intent for an offline machine` and `old lead actions cannot edit the current composer`. |
| 6 | At both widths the lead column reaches the two controls, scrolls on growth when already at the end, shows local history effects and uses the view inventory. The real End result reads the goal. | `lead column follows growth without moving a reader who scrolled back`, `project views use the reviewed bodies and keep the lead reachable` and `restore effects stay with their action`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 4 | Follow the visible lead's thread and publish eligible state. | New `src/frontend/src/server/agent-thread.ts` follows `src/frontend/src/server/repositories.ts` at `applyRepositoryChange` and `src/frontend/src/server/sync.ts` at `followWatch`. `src/frontend/src/screens/mission.tsx` at `Conversation` and `ProjectShell` is the consumer. |
| 5 | Send, cancel and stop through generated clients and preserve message drafts. | `src/frontend/src/ui.tsx` at `Composer`, `ContextPicker`, `Menu` and `canMessage`. `src/frontend/src/server/folders.ts` at `callFolder` is the keyed-call precedent. |
| 6 | Route the real views and connect the thread to the shell. | `src/frontend/src/app.tsx` at `ProjectView` and `toggleTerminal`. `src/frontend/src/screens/mission.tsx` at `Conversation`, `EndResult` and `ProjectShell`. `src/frontend/src/screens/repo.tsx` at `RepoView` and `isWatchedRepositoryPage`. `src/frontend/src/css/mission.css` at `.mc-talk` and `.mc-thread`. |

**Item 4. Apply the thread revision barrier**

This medium item can start its reducer after item 1 beside items 2 and 3. Run its browser proofs after item 6 connects the shell. It owns `website/frontend`. It covers the Sprint 5 thread shape and revision rules, the browser portion of A1–A2, A8, A16, A20–A22 and the local placement rules after a restore.

Create `src/frontend/src/server/agent-thread.ts` and `src/frontend/e2e/agent-thread.spec.ts`. Expose `followLeadThread(scope: SessionScope, agentId: string): () => void` for item 6. The returned function ends that visible subscription. Consume `WatchThreadResponse` from `AgentService.WatchThread`. Keep the pure thread state transition and the active subscription in this file. The store projection reads only state eligible for the current selected lead. The selection starts one `WatchThreadRequest` with its `agent_id` when the column is mounted and visible. Closing or replacing the column aborts the watch and invalidates its attempt. Reopening starts a fresh watch for that agent. In shared app work the thread module is the reusable boundary. Avoid a second thread watch in a sidebar, global list or background view.

On each stream, accept no delta before `all`. Replace the window, cut flag and revision on each `ThreadItemList` snapshot, even when the list is empty. Key by `ThreadItem.number`, sort by that numeric value and retain `ThreadItem.turn` for rendering restore notes. Keep `uint64` values as TypeScript `bigint` end to end. A `saved` replaces one whole item, with its delivery revision from the frame. Advance the observed revision using `ThreadItem.thread_revision` or the snapshot's `thread_revision`. Ignore late lower-revision frames and stale attempts. Keep the shared `removed_id` case reserved for the contract and treat any unexpected individual removal as a reason to reread the current snapshot. Sprint 5 never sends a thread removal. The browser never pages. Keep `has_older_items` available for the proposed marker.

Publish the selected column's state, failure phase, active turn and stopping flag together only after the thread is initialized and its observed revision is at least `Agent.thread_revision`. Keep a newer authoritative Agent pending while an older eligible presentation is visible. Consume Agent updates in watch order, including different states with the same revision. A snapshot can jump the observed revision. A coalesced save can advance to its assigned ordered delivery revision only. The server handles intervening changes. Item number, feed position and text length are irrelevant to the barrier. Before the first eligible state, use the existing pending presentation. During reopen, keep the previous display until the new snapshot replaces the content and reestablishes eligibility. Keep actions disabled while current thread evidence is incomplete. Apply content and any newly eligible presentation in one store transaction in the browser. If note-before-state and state-before-note arrive in reverse orders, both end with the same presentation. Handle authentication through the captured `expireSession`.

| Tests written first in `agent-thread.spec.ts` | Initial red and required assertions |
|---|---|
| `lead stays working until the delivered thread revision catches up` | The fixture's real thread has no matching UI. Deliver a working lead, hold answer changes and deliver a future idle Agent, with a high feed position and a newer-looking text reread. Deliver an update for one item stamped with the earlier delivery revision, then an intervening item and the actual barrier. Require working throughout the wait and idle in the render with all the text. Also reverse stream order and run a fast complete first turn. |
| `thread reopening replaces the window and fences late frames` | No scoped thread opens. Feed a capped snapshot, duplicate whole-item saves and interleaved tools and notes. Force `aborted`, then release a smaller replacement snapshot and a late older-attempt callback. Require one copy per item, numeric order, the new cut flag and no omitted item. Hide the column and switch projects while a frame is delayed. Require one current watch, no foreign thread and the exact restored content on reload. |
| `an empty snapshot carries its own revision` | No browser path reads the snapshot. Start a thread with no retained rows at a known nonzero revision, including a high value beyond JavaScript's safe Number range. Match a state barrier at that revision, then compare a later revision differing by one. Only delivery at the later revision can unlock the new state. |

This item is risky because state and thread come from separate watches. In independent trials apply Agent immediately, use feed position for the barrier, coerce the high revision to Number, and append a reopened snapshot. Require the corresponding test to fail. Drop the selected-attempt check and require a held old callback to fail the isolation assertion.

**Item 5. Connect the lead's actions**

This medium item follows items 3 and 4 for the action boundary and the eligible state. It can build beside item 6 on the agreed interface. It owns `website/frontend`. It covers Sprint 5's send, cancel, stop, attachment and composer rules, local cancellation and stop after restore, and the browser portions of A3–A7, A20 and A22.

Change `src/frontend/src/ui.tsx` and `src/frontend/src/server/agent-actions.ts`. Create `src/frontend/e2e/agent-composer.spec.ts`. Extend the existing `Composer` for the real lead and provide `LeadActions` for the head of the column. The shell supplies the selected lead, eligible Agent record and the current thread readiness. Expose one `useRealLeadActions` binding from `ui.tsx` so header and composer use the same pending action ownership. Keep real message text in the browser store for the session. Use existing failed and stopped composers with their respective `before_start` cases. Keep a real lead's draft visible through a refusal. Use a simple accessible message label for the real textarea. Dispatch no mock actions from the real path.

Send and Enter, excluding text composition and Shift plus Enter, call `AgentService.SendMessage` with `agent_id` and the original `text`. Enable for idle, online, current and ready, with nonblank input. Use the response's `turn` only as a receipt. The watch inserts the user item. Clear only the draft that matches the accepted frozen message in the captured session and lead. A lost reply preserves the same intent and key for same-text retry during retention. Use `SendMessageRequest` and `SendMessageResponse`. Do not automatically submit another message when the thread comes back or the lead reaches idle. If the reader edits the draft after the attempt, its content stays available. Keep the original key attached only to the original immutable body. Use the same 23-hour local replay window as item 3 for an unresolved lead action. Once it closes, require a fresh deliberate intent.

Show Stop this reply for the displayed positive `active_turn`. Make it available for a connected machine with current evidence, including after an unconfirmed cancellation when the turn remains active. Send `CancelReplyRequest` with `agent_id` and the exact `turn` captured at the click. Retry of that intent keeps its key and turn. If the control now refers to a successor, a new click is a new intent. Do not take the latest turn from a delayed callback. The empty `CancelReplyResponse` confirms the call, with turn state and notes coming from the watch. Let a later deliberate cancellation of that same still-active turn after a settled attempt make its own call.

Show Stop agent in the lead's head menu in starting, working and idle states. Call `StopAgentRequest` with `agent_id`, including when the machine is offline and the website session can reach the server. Publish Stopping from `Agent.stopping` only after the barrier. Disable the menu entry for a pending or watched unconfirmed stop. The empty `StopAgentResponse` acknowledges intent. Finality and release come from server records. During an acknowledged gap before a watched stop intent, suppress duplicate submissions for that agent. Do not remove the lead on success or tie an explicit stop to the active turn. Restore uncertainty in a watched reply leaves its exact cancellation available when connected and current. Recovery never resends a send or cancel on its own.

Show current subscription, model and effort as one no-op entry each, use a dash for context percentage, and leave the existing Context picker empty of tasks. Attachment button, paste and drop use the old engine's existing refusal effect before accepting a file. Reuse the existing `NOT_CONNECTED` feedback through the real action path. It is declared in `src/frontend/src/actions.ts`. Resume and Sign in on use the existing unavailable feedback. Remove the stopped composer's resume promise in real-agent mode. Keep the sample counters out of the real lead's column. Capture server, session, lead and attempt for all action results. Map safe fixed pairs and reuse the existing action feedback. End or ignore obsolete actions on a change of lead or session.

| Tests written first in `agent-composer.spec.ts` | Initial red and required assertions |
|---|---|
| `send keeps rejected drafts and retries only the same message` | No real send is captured. Click and use Enter in separate idle turns, preserve an accepted exact payload including whitespace, observe one user item only when the watch delivers it, and hold or refuse a third request after a state race. Check the draft and copy. Lose a reply and retry on the same key and exact body. Exercise the escaped 32,768-byte body and one-byte-over fixed refusal. Shift plus Enter, text composition and a watched working state send nothing. |
| `stop this reply sends the exact visible turn` | The bare lead composer has no real cancel control. Use a turn above Number's safe range. Delay the first cancellation reply until a successor arrives. Assert exact decoded identity, a stable key on a retry, no action against the successor from the old response and separate identity for a new click. Verify the cancelled note and later idle are server-driven. Repeat with an unconfirmed note on an active turn. |
| `stop agent records intent for an offline machine` | An idle lead has no head-menu stop. Send from idle while that machine is offline, then confirm the acknowledgement leaves the lead present. Release the thread barrier and watched Stopping, then the watched stopped record with a stop note. Test starting and working menu states separately. Keep the entry disabled through the pending gap and unavailable in final states. |
| `old lead actions cannot edit the current composer` | No real action reply can be staged. Delay success and a fixed refusal, switch to another lead or end the session, and release them after the new draft is entered. Assert the draft, toast, route and watched states stay in the current scope. Use an expired current request as a control and require Login. |
| `the real composer keeps future controls read-only` | The existing sample controls expose simulated actions. Click all three choice menu entries, use Context and the at sign, and exercise attachment, drop and paste. Check one current entry each, an empty picker, no accepted attachment, the existing refusal and no unsupported request. Trigger Resume and Sign in on in their final composers and assert the existing unavailable feedback. |

This item is risky because request order and session identity can change which turn or agent receives a control. In independent trials infer the turn when the old reply arrives, round the turn through Number, require the machine online for Stop agent, clear the draft before acceptance and apply an obsolete response. Each corresponding test must fail.

**Item 6. Mount the real project views and render the history effects**

This medium item follows item 2. The shell can build against item 4 and 5 interface stubs while they are in progress. Item 3 can build beside it. Run the browser tests after all three interfaces land. It owns `website/frontend`. It covers the five approved changes, the project and repository view inventory, restoration and A1–A8, A16, A20–A22 at the browser.

Change `src/frontend/src/app.tsx`, `src/frontend/src/screens/mission.tsx`, `src/frontend/src/screens/repo.tsx` and `src/frontend/src/css/mission.css`. Create `src/frontend/e2e/agent-views.spec.ts`. Commit the five approved changes through the real-agent path. Use the view inventory and copy table for the agreed Sprint 5 data surfaces. Apply choices marked as recommendations only after the orchestrator records the owner decision. The design explicitly calls for the provisional local restore placements while their final placement awaits review. A machine-removal confirmation test observes the proposed sentence once the copy is recorded.

Use `ProjectShell` and `TalkToggle` for the wide dock and narrow one-pane view. Use `projectAwaitingJoin` at the direct project route before choosing the existing missing-project body. The default real project address opens End result. Use the shell's existing lead-first behavior on a narrow initial End result and the same toggle to reach the document. Call the thread binding only for the visible selected lead. Mount the head menu and the separate reply control without duplicating the composer. Keep an absent approved record from producing a fabricated team, review, task, approval or result. Use the existing `NotConnected` for unavailable views.

Use stable `number` keys in the conversation. Render user and agent text, tools with title and watched status, and notes with fixed copy and an optional masked subject. Render the subject as text. Omit an unrecognized note kind and use the fixed generic lead failure for an absent reason. Display the recognized pending, in-progress, completed and failed tool statuses from the generated enum. Unexpected tool state cannot make a control available. Format fenced shell commands as text with no actionable paste button. Apply the same text boundary for any agent-sourced string. Prefer ordinary text styling and the existing safe rich text component without command behavior. When the displayed revision changes because a rendered item grows, scroll only if the reader was already near the end. Keep a reader who scrolled back at their reading position. Existing tool details and older pages remain outside the sprint. Retain the earlier-items boolean in state and make the proposed display reviewable.

| Effect after a restore | Browser reads | Expected local effect |
|---|---|---|
| Start | `Agent.failure.reason` as `AGENT_FAILURE_REASON_HISTORY_RESTORED`, with `before_start`, and `THREAD_NOTE_KIND_AGENT_FAILED`. The other liveness fault is `AGENT_FAILURE_REASON_PROCESS_NOT_REPORTED`. | The appropriate failed composer and reason appear. The project remains available to read. |
| Prompt | `THREAD_NOTE_KIND_HISTORY_RESTORED` with the affected `ThreadItem.turn`. | Show uncertainty beside the user item for that turn. Do not recreate the send. |
| Cancel | `THREAD_NOTE_KIND_CANCELLATION_UNCONFIRMED` with the affected `ThreadItem.turn`. | Show uncertainty on that reply. Stop this reply remains available while the same turn stays active and connected. |
| Stop | `Agent.stopping` and the later confirmed final state. | The line stays Stopping across the restore. The lead's final state comes from the watch. |
| New repository | `CreateRepository` returns `deadline_exceeded` with the fixed unknown outcome. | Preserve the name in the dialog as item 3 specifies. |
| Scan and restart | `Client.failed_requests` in the machine watch. | The top-bar bell retains the existing two actions and expiry. |

A note's turn also works when its user message or reply is outside the newest suffix. Keep the note within the ordered window in that case. Use the note item once by its own number in either placement. Later cleanup or output does not revive a final lead. End result and Questions read the retained goal and truthful empty state. The owner table records the remaining view and control decisions.

| Tests written first in `agent-views.spec.ts` | Initial red and required assertions |
|---|---|
| `lead column follows growth without moving a reader who scrolled back` | The real thread cannot render. Use an answer longer than the viewport and grow its last item without adding an item. At each width observe the scroll position when at the end and after scrolling up. Include a tool update and long unbroken text. Check that no part of the page extends horizontally beyond the viewport. |
| `project views use the reviewed bodies and keep the lead reachable` | A real End result cannot open. Visit each view class from the inventory and use the visible wide column or narrow toggle. Assert Goal, Not written, truthful empty or unavailable body, no sample controls, and access to both stops in the correct states. Try a direct terminal or chat address. A repository with and without folders gets its expected body. Lead thread rows contain neither a terminal paste action nor sample counters. |
| `restore effects stay with their action` | The real thread cannot render restore records. Deliver both failure phases, start timeout with retained hold, the missing-liveness reason, late text after finality, a permission refusal with a masked subject, prompt and cancel notes in distinct turns, and a stop that stays unconfirmed across replacement snapshots. Assert exact sentences, note-to-turn placement, no duplicate note, retained historical content and no new bell item. Return the unknown repository reply and assert its local display through item 3's test. |

This item is risky because scroll follows updates and historical notes must stay with their own turn. In independent trials follow item count only, match notes to the latest turn, pass a terminal action through to real text and hide the phone lead toggle. Require the matching browser assertions to fail.

**Design artifact.** The design's [website section](../../../docs/specs/2026-11-27-running-an-agent-design.md#the-website-in-sprint-5) and [restore placement](../../../docs/specs/2026-11-27-running-an-agent-design.md#what-a-failed-command-of-sprint-5-shows-after-a-restore) are the text brief. The For the owner section inventories the affected real screens before build.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| The composer or header sends the wrong turn or publishes early idle. | High | Gate both controls and the displayed state on delivered thread evidence. Use the captured turn and check exact decoded values. |
| A reader loses their place on phone or at the end of a long answer. | Medium | Use the existing toggle, stable row identities and a scroll-on-growth test at both widths. |
| A restored command loses its history or is offered again automatically. | High | Anchor each note to its watched turn and keep uncertain writes explicit. Preserve only the established bell entries. |

**Verify.** A website worker runs W1 and W4 using both Chromium widths, with no real client or database. The orchestrator runs Host 1 and Host 2 for the paired and deployed result. The owner performs A22 against the installed agent.

**Verification commands and environments**

Use the repository's pinned Node.js and package manager. The website worker may run each W command, including its controlled loopback browser server. The worker's sandbox cannot run a real client because the client refuses a state folder under a filesystem root owned by a different user. The worker may also lack PostgreSQL access. Use host-run checks for the real runtime. A browser fixture is a transport and ordering test, and has no database or process lifecycle to stand in for PostgreSQL or the client.

| Check | Executor | Command or observation |
|---|---|---|
| W1 | Website worker. | Run `pnpm --filter @lgtm/frontend typecheck`, `pnpm --filter @lgtm/mock-server typecheck` and `pnpm --filter @lgtm/frontend build`. Require exit 0 for each. |
| W2 | Website worker. | Run `pnpm exec playwright test --config src/frontend/playwright.config.ts agent-discovery.spec.ts agent-workspace.spec.ts repository-discovery.spec.ts machine-status.spec.ts failed-machine-requests.spec.ts`. Require each named observation in both configured Chromium widths. |
| W3 | Website worker. | Run `pnpm exec playwright test --config src/frontend/playwright.config.ts agent-create.spec.ts add-repository.spec.ts add-repository-review.spec.ts`. Require all named create and attachment observations in both widths. |
| W4 | Website worker. | Run `pnpm exec playwright test --config src/frontend/playwright.config.ts agent-thread.spec.ts agent-composer.spec.ts agent-views.spec.ts`. Require all named cases at both widths, including the scroll and revision mutations. |
| W5 | Website worker. | Run `pnpm exec playwright test --config src/frontend/playwright.config.ts` and `node scripts/check-private.mjs` on the integrated candidate. Require exit 0, zero skipped Sprint 5 cases and the original sample and repository regressions. |
| Host 1 | Orchestrator. | Run `deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 25m -v ./src/linktest/...` from the exact runtime candidate. Require the named Sprint 5 cases and retained History cases, zero skips and exit 0. Use the Stack plan's reviewed selectors to map every required case. |
| Host 2 | Orchestrator, with owner for A22. | On the deployed stack run the Stack plan's acceptance scenarios at the exact integrated revision. From the same website build open both samples and the real server, compare actual discovery and confirm both samples still work. Use a real approved machine and controlled adapter for the integrated browser checks. The owner uses real Claude Code for A22 and observes a growing answer, a second accepted message, cancellation, reload of the same address, and stop of the idle lead. |

**Rollout detail**

The test writer uses generated message fixtures and writes assertion-first tests. Stub a missing browser entry with its final inputs and an empty result so each new proof first fails at its expected observation. For items 4 and 5, a shell stub can mount the selected lead column and render the existing pending presentation. An import error, missing generated package or a failed fixture is not the red result. Freeze each item's cases and fixtures before its builder changes source. Run each named mutation separately against the frozen case and record the failing assertion, clean passing commit and fixture version.

The order below the rollout heading puts adjacent shared edits to `server/sync.ts` and `agent-actions.ts` in dependency order. Item 1's fixture owns shared control setup and the dependent test files own only the cases. Item 4 can use the frozen shell interface while item 6 connects the app. Run W5 after the whole website build and Host 1–2 after the linked runtime delivers the discovery capability. The orchestrator handles pull request integration and the owner review. A copy decision updates the expected fixture before its freeze or through the build loop's approved test change.

**Open design questions**

| Question | Disposition |
|---|---|
| Does the standalone adapter work under the installed service? | Leave the preflight to Client Runner and require its deployed evidence for A22. The website consumes the resulting choice descriptions. |
| What happens to a waiting result whose event vanished? | The History design and contract fold resolve the rule. This plan answers the website presentation. Link, Agents and Projects own settlement and local record writes. |
| How does a send steer a running turn? | Leave it to Sprint 6. The current composer submits only while idle. |
| Does Claude Code apply its sandbox under the Agent Client Protocol? | Leave it to the tool-secrets design and the existing security issue. The website treats received text as display data. |
| Where should a restored action appear? | Use the authorized provisional local placement. Leave a second bell placement, its copy and replay behavior for the owner. |
| What replaces the fixed copy, and how are unavailable views presented? | Leave the additional visible decisions and complete copy table below for owner review. The transport and existing component reuse are specified here. |
| Can the runner detect an identical first commit in a replaced checkout at the same path? | Leave the identity extension to issue 1718. No path selection or reservation inference moves into the website. |

</details>

<details><summary><b>Traceability (gate 4)</b></summary>

The source universe is the [foundation design](../../../docs/specs/2026-11-25-go-rewrite-foundation-design.md) decisions D1–D23, rules R1–R11 and checks C1–C13, the [running-agent design](../../../docs/specs/2026-11-27-running-an-agent-design.md) cross-sprint rules and Sprint 5 sections with A1–A22, the [history design](../../../docs/specs/2026-11-28-server-authority-on-history-design.md) and H1–H13, the [contract fold](../../../.foundry/go-rewrite/results/fold-go-s5-contract-r1.md) names and Website requests, the round-3 fit and logic handoffs, and decisions 1–19 in [decisions.md](decisions.md). Foundation numbers follow the source order. Every A and H check is assigned below.

| Source item | Workstream | Status |
|---|---|---|
| Foundation D1, D5, D11, D13–D14, R1–R5, R7–R8, C1–C4. | 1 and 2 | Use reviewed service names and protected generated callers. Shared server watch, durable storage and session issuance are server responsibilities. |
| Foundation D2–D4, D6–D10, D12, D15–D23, R6, R9–R11 and C5–C13. | 1, 2 and 3 | The website preserves scope and renders text as data. Program, deployment, database, vault, preview routing, permission and later-wave choices stay with their owners. Reuse repository code and respect copying credit. |
| Running-agent rules for identifiers, link interface, evidence, clocks, prior-run replay, budgets and one filter. | 1, 2 and 3 | Use exact identifiers and revisions. Preserve goal and message bytes. Consume filtered display records. Link and runner own event filters, replay, outcome evidence and clocks. |
| Sprint 5 link, parts, reservation, current inventory and removal rules. | 1 and 2 | Consume readiness refusal, held-folder count and retained project history. Stack tests actual ownership, cleanup and admission. |
| Sprint 5 website contract, records, state table, thread items, choices, size, refusal, owner surfaces and open questions. | 1, 2 and 3 | Implement items 1–6, with the approval table below. |
| Sprint 5 commands and events, runner order, output, permission levels, adapter and process rules. | 2 and 3 | Preserve the five permissions, exact turns, plain text and status. Client and server prove the process and storage semantics. |
| History decisions, reset, replay, client stop, contract, left-out behavior and website rules. | 1 and 3 | Preserve revised discovery and machine alerts. Use the Sprint 5 local restore projections. Host proves command and history behavior. |
| Fold Website requests. | 1, 2 and 3 | Items 1–2 pin exact watches, replaced snapshots, no sample AgentService, both actual revision-1 replies and session clearing. Item 3 pins both receipt identities, retained inputs and project/lead readiness. Items 4–6 pin the exact barrier, local effects, both stops, obsolete replies, two widths and growth scroll. |
| Round-3 fit and logic handoffs. | 1, 2 and 3 | Carry returned repository identity, obsolete replies, growth scroll, both stops, the view inventory, earlier-items flag and the browser byte fixtures. Server registration, service-user setup and real release, replay and buffer fixtures stay downstream. The send-permit saturation test is a Link and Stack request. |
| Sprint 4 R13 and the preceding History website work. | 1 | Use the existing discovery, status and bell tests and extend them to the full advertised mode. |
| Decisions 1–19. | 1, 2 and 3 | Technical assumptions, owner decisions and approval boundaries are logged. |

**Sprint checks and proof owners**

| Check | Website proof using the scripted transfer | Proof kept by `go-s5-stack-checks` |
|---|---|---|
| A1 | Items 3, 4 and 6 prove the choices and verbatim goal leave the browser, the lead opens and two changes grow one answer before idle. | The real start reaches the correct checkout, mode, model and effort once. |
| A2 | Item 4 proves an immediate complete answer and late arrival relative to agent state. | The real stand-in can end the first turn immediately without losing text. |
| A3 | Item 5 proves idle-only submission, retained refused input and stable replay identity. | Exactly two accepted prompts reach one real session and are stored once. |
| A4 | Items 4–5 prove exact visible turn, cancellation note and isolation from a successor. | The same real session handles the next turn, an old cancel leaves it intact and a held prompt is withheld. |
| A5 | Items 5–6 render failed-after-start with the watched reason and released state. | The timeout, child exit and release order are measured on real processes. |
| A6 | Item 5 exercises menu stop from idle, working, starting and offline. It keeps watched Stopping distinct from the final state. | Both processes exit before stopped. Start interruption and offline delivery take effect. |
| A7 | Item 5 can keep Stopping through repeated watched observations. | The real server sends a fresh stop after expiry and sees matching cleanup. |
| A8 | Item 4 proves a replacement snapshot and identical ordered text after reopening. | The real server restart, missed acknowledgement and retained event replay keep the same live session and text. |
| A9 | None. | Kill the client at all three points and observe confirmed teardown and later failure. |
| A10 | None. | A queued start crosses restart and runs once under the same reservation. |
| A11 | Item 6 renders failure and does not infer release. | Eight-minute failure, second creation refusal and release after confirmed reconnect occur in order. |
| A12 | Item 6 retains finality and accepts late watched output. | A late real start cannot revive the failed lead or release its hold prematurely. |
| A13 | Items 3 and 6 prove default and saved permission fields and a masked refusal subject in the thread. | The mode precedes the real goal and permission requests get refusal or cancellation. |
| A14 | None. | Prove adapter integrity and start under the installed service. |
| A15 | Item 6 keeps received text inert. | Observe the upstream filter's guarantees across buffers, stored items and diagnostics, without hazardous material in the browser fixture. |
| A16 | Items 4 and 6 check whole-item ordering, growth and the stop note. | The real buffer preserves all accepted output in order under pressure and stop. |
| A17 | Item 3 proves body, kept name, late success on the same key and the existing Add repository flow. | Actual creation, unborn main, invalid or existing names, and unknown outcome followed by attachment. |
| A18 | Items 2–3 prove a signed-in cut list can be selected and a failed description cannot. | The real description budget, truncation and replacement behavior are proven upstream. |
| A19 | Items 2–3 prove the count, held-final inclusion and a fixed capacity refusal preserving fields. | The real server refuses at capacity and accepts after confirmed release. |
| A20 | Item 4 directly proves the stated browser observation with independently controlled watches. | Repeat with the real stream, using ordered revisions and a deferred answer. |
| A21 | Items 2 and 6 prove the removed machine's historical project, thread and failed lead stay readable after replacement. | The removal commit and confirmed client process exit. |
| A22 | Items 1–6 prove the browser steps with scripted responses at both widths. | The owner performs the full flow with deployed real Claude Code. |
| H1–H4 | No paired proof. Item 2 supplies the existing scan and restart projection regression for H3–H4. | Older or missing history, handed-over scan and restart rejection, and no repeat. |
| H5 | Item 3 preserves old folder feedback and tests the new creation effect. | The retained result keeps its outcome and a reportless look fails in the real server. |
| H6–H10 | No paired proof. Item 2 preserves the browser's single-entry projection from H8. | Replay, raised mark, lost Welcome, invalid numbers and unchanged damaged-history stop. |
| H11 | Item 2 and the machine-status regression directly prove the browser observation. | Retain the deployed smoke check with admitted restored machines. |
| H12 | Item 2 and the bell regression directly prove the browser count, retry and removal with watched records. | Reproduce H3 and the true ten-minute expiry with the real server. |
| H13 | None. | Admit and reset both real pending-boundary cases. |

</details>

<details><summary><b>Guardrails triggered (gate 9)</b></summary>

| Repository rule | How this plan satisfies it |
|---|---|
| `AGENTS.md` names the static website and shared Protocol Buffers contract. | TypeScript and Preact consume the generated website clients. Other changes are requests to their owning plans. |
| `AGENTS.md` makes the old packages, mock designs and plugins references. | New website design and implementation are planned in `src/frontend/`. The bounded assignment also allows the sample contract note in `src/mock-server/`. |
| `AGENTS.md` requires credit for copying code. | Reuse project components and helpers. The plan requires no copied third-party code. |
| `AGENTS.md` records problems in the issues list. | The bounded planner hands off findings and security points in the result. The orchestrator owns any issue edit. |
| `AGENTS.md` uses pull requests and protects the reference repository. | The orchestrator owns landing. The planner makes no Git write. |
| `AGENTS.md` sets the writing and privacy rules. | Use relative paths, dated decisions and no private details. Run the privacy scan against the candidate. |
| Foundation R2, R5, R8, R9 and R10 and the build loop's phase 4. | Wait for reviewed generated bindings. Keep authenticated, shared watch calls and fixed feedback. Render agent text as data. Freeze tests with red and mutation evidence. Paired tests use real PostgreSQL on the host. |

</details>

<details><summary><b>Execution sizing (gate 10)</b></summary>

| Unit | Work area | Scope | Complexity | Why this complexity | Attack pass | Depends on |
|---|---|---|---|---|---|---|
| 1 | mobile-ui | `website/frontend` | medium | Discovery and both sample wrappers share an existing pattern, with new controllable browser fixtures. | Yes | Generated website contract. |
| 2 | mobile-ui | `website/frontend` | medium | Three existing watch shapes need a bounded join and session projection. | Yes | 1. It can run beside 4. |
| 3 | mobile-ui | `website/frontend` | medium | The existing form gets two keyed calls and a watch-confirmed address. | Yes | 2. It can run beside 4 and 6. |
| 4 | mobile-ui | `website/frontend` | medium | One visible thread needs a small, independent revision reducer. | Yes | 1 for the client. Browser integration uses 2 and 6. |
| 5 | mobile-ui | `website/frontend` | medium | Existing composers wire three bounded actions to watched evidence. | Yes | 3 and 4. It can run beside 6. |
| 6 | mobile-ui | `website/frontend` | medium | Existing route and pane components need a real-record path and view checks. | Yes | 2. Items 4–5 supply agreed interfaces and are required for integrated browser tests. |

Load. One vendor supplies one planner, four plan reviewers, six test writers, six builders and one post-build reviewer. That is eighteen launches, with seventeen estimated after this plan. The planner, test writers, builders and reviewers are workers of one vendor by the owner's decision of 2026-11-26. The cross-vendor rule is unmet. The orchestrator checks the remaining allowance before dispatch. Schedule later if the remaining allowance is below the required launches.

The prior Website plan used `website/frontend`. The planning check found that its scope file is absent. The orchestrator owns materialization and a passing scope check before dispatch. Its file allowlist needs both folders stated in this assignment.

</details>

<details><summary><b>Attack log (gate 7, tier M)</b></summary>

| Round | New findings | Outcome |
|---|---|---|
| Pending orchestrator review | The bounded planning phase ends at `attack`. | The orchestrator runs the tier M round and folds its findings. This plan records the planner self-check in [scouting.md](scouting.md). |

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

The following recommendations are open. The five local restore placements are the provisional behavior called for by the design of 2026-11-28. Their final placement and copy remain open.

| Visible detail beyond the five approved changes | Recommendation |
|---|---|
| New project begins real work and waits for confirmation. | Keep the form and its existing selections and controls. Keep Creating… on the button while the browser waits for the matching records. Open End result once those records arrive. Keep the existing name field for a new repository. Use no extra progress panel. |
| The picker uses machine choices and reports unavailable selections. | Keep the four existing fields. Use the machine and harness sign-in as the subscription. Keep Harness default as the omitted value and show the server's listed labels. Show declarative feedback for an unavailable sign-in. Leave the permission control absent. Keep a valid cut list selectable and add no extra badge for it. |
| The dialog shows refusal, transport and restore outcomes. | Use its existing action feedback and the fixed sentences below. Keep the entered values. When creation is unknown, prefer the existing Add repository and Add to paths for a folder verified later. An in-dialog shortcut would be a new control and waits for a decision. |
| Real project names, stages and branch data appear in existing views. | Use the server's name and available branch. Show Define, Goal and Not written. Keep existing tree and search positions. Suppress assignment-approval badges backed by no record. |
| The lead shows real messages, tool status and notes. | Keep chronological rows and the existing column. Use titles and status for tools. Keep the bounded transcript's older-items indicator as one informational line. Keep paging and tool details for Sprint 6. |
| Stop this reply and the live states appear in the bare lead composer. | Put the cancellation beside the active reply controls. Keep Stopping in the status line. Use the existing failed composer before start and stopped composer after start. Keep status words, with the fixed reason in the appropriate composer. |
| The context percentage, future menus and empty Context picker reflect real data. | Show a dash for context percentage. Keep the current Subscription, Model and Effort as single entries. Use the empty picker. Use the existing unavailable feedback for attachments. Preserve the current control placement. |
| The sample's turn and token counts disappear for a real lead. | Leave both out. The server supplies no such figures in Sprint 5. |
| The lead column behaves on a narrow screen. | Keep the existing Lead toggle and one pane at a time. Keep the lead accessible beside other project routes. Follow output growth only when the reader is already at the end. |
| Machines shows real capacity and different removal feedback. | Count held leads in the existing Agents cell, including a failed lead until confirmed release. Use a sentence that places process exit at the next connection, without a pairing instruction. |
| A failed action after a restore appears where it happened. | Keep start failure on the lead, sent-message uncertainty beside the sent message, cancellation uncertainty on that reply, Stopping on the lead and an unknown repository result in the dialog. Keep the bell to scan and restart. Decide separately whether the bell needs another shortcut. |
| Existing navigation points at Sprint 5 data only. | Apply the proposed inventory below. Preserve the project tabs, real repository navigation, and the existing unavailable terminal shortcut. Keep sample and embedded engine screens on their current routes. |

| View or entry point | Recommended body or behavior for a real project or repository |
|---|---|
| Project root and End result. | Show the existing Goal block and Not written. Statements stay in their existing empty state. No assignment approval is due. |
| Project Questions. | Reuse No questions. |
| Project Status and its review or message subviews. | Show the existing unavailable body. Its sample workflow, review and message data are unavailable. |
| Project Actions. | Show the existing unavailable body. There is no real action history. |
| Project Design, including Screens, Design file, Browser and Architecture. | Keep the tab and show the existing unavailable body for each subview. |
| Project Files. | Show the existing Files unavailable body. |
| Project Git. | Show the existing unavailable body. |
| Project Settings, including General, Agents, Workflow and Previews. | Show the existing unavailable body. Show no assignment or settings write controls. |
| Secondary project addresses for board, sprint, task, team, agents, conversation, Chat, message board and terminal. | Keep the existing missing-page body for an unknown address. A recognized unsupported address gets the existing unavailable body with the real lead still reachable. Offer no Chat tab. |
| Repository Command center with a saved folder. | Use the watched repository's checkout facts and project list. Keep the existing empty open-requests row and unavailable widgets. |
| Repository Board, Design and its subviews, Files, Git and Terminal. | Use the existing unavailable bodies. Keep the existing repository view navigation where it already appears. |
| Repository with a project and no remaining folder. | Keep the address and show the existing unavailable body. Set up and Stop tracking do not appear. |
| Terminal shortcut, including the keyboard shortcut where available. | Use the existing unavailable response. Leave the lead's fenced terminal text available in the thread. |
| Wide and collapsed project shell. | Use the existing lead column beside the selected view, and the existing Lead toggle on a phone. Narrow End result opens to the conversation with the same toggle to reach the goal. |

The copy table collects the new refusals, reasons and notes. It also shows the existing lines reused on a new surface. A sentence attributed to the contract keeps its exact wording for integration. A browser-only proposal waits for copy review. Two existing protected sign-in sentences and the watch-lag sentence are recorded here because the transport receives them. The screen uses the existing sign-in or reopen behavior for those replies.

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
| Existing labels for the real controls and states used here. | New project, Create project, Creating…, Add to, Harness default, Goal, Define, Not written, Stop this reply, Stop agent, Starting, Working, Idle, Stopping, Stopped, Failed and the context dash. |
