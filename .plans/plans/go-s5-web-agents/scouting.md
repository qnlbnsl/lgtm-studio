# Scouting for the first real lead on the website

## Sources read for this assignment

| Source | What it established |
|---|---|
| [Assignment](../../../.foundry/go-rewrite/tasks/plan-go-s5-web-agents.md), [common planner rules](../../../.foundry/go-rewrite/common-planner.md) and `AGENTS.md`. | These set the four-file write boundary, the single-vendor review, the style and the sandbox limits. The contract is an input and the other Sprint 5 plans are being written independently. |
| [Foundation design](../../../docs/specs/2026-11-25-go-rewrite-foundation-design.md), [running-agent design](../../../docs/specs/2026-11-27-running-an-agent-design.md) and [history design](../../../docs/specs/2026-11-28-server-authority-on-history-design.md). | The sprint builds the first lead in a real checkout. The latest history rules take precedence. The first-agent design supplies the five approved changes, A1–A22 and the local restore placements. The history design supplies H1–H13. |
| [Contract plan](../go-s5-contract/plan.md) and [contract fold](../../../.foundry/go-rewrite/results/fold-go-s5-contract-r1.md). | The fold supplies the exact website procedures, shapes, revisions, refusal sentences and downstream requests. The final plan status is done. The generated files for the agent service have yet to arrive at the branch head. |
| [Go rewrite epic](../../epics/go-rewrite/epic.md), [build loop phase 4](../../../docs/specs/2026-11-05-build-loop-design.md#4-build), [issues 1632–1635](../../../docs/issues.md#1632-what-the-design-of-the-go-rewrite-leaves-open) and `floorplan/plan.json`. | These give work areas, scope ownership, tests-first and mutation requirements, test entry points, branch sequencing and source paths. Issue 1632's browser-session constraint is relevant to the existing credentialed transport. Issue 1633's link encryption is a host boundary. Issue 1634 places paired tests in `src/linktest/`. Issue 1635 sizes work without points. |
| [Sprint 4 Website plan](../go-s4-web-repositories/plan.md), [History Website plan](../go-hist-web/plan.md) and the other Sprint 4 and History plan summaries. | The preceding plans establish scope `website/frontend`, replaced snapshots, stale-response guards, the real folder flow and retained history coverage. Current source was checked before reusing each pattern. |
| [Third logic review](../../designs/running-an-agent/round-3-logic.md#for-the-plans) and [third fit review](../../designs/running-an-agent/round-3-fit.md#for-the-plans). | These require attention to stale replies, replacement snapshots, both stops, answer growth, view inventory and the older-items flag. The real process and buffer checks go to the host. |
| The planning skill, template, self-check and work-area sheet. | The plan uses tier M, the five folds and the `mobile-ui` work area for each browser item. The bounded assignment assigns attack review, epic linkage and scope materialization elsewhere. |

## Existing source anchors

The application findings are by reading branch `sprint-0` at `756ad5e0`. The planning session used the branch object to avoid treating concurrent working-tree edits as the baseline.

| File and symbol | Observation |
|---|---|
| `src/frontend/src/server/api.ts:16` at `Api` and `openServer`. | Revision 1 is enforced. The two Connect paths use the dynamic sample engine or a credentialed fetch. Add a generated typed client through this boundary. |
| `src/frontend/src/server/sync.ts:60` at `SessionScope`, `captureSession`, `stopWatching`, `clearRepositorySession` and `expireSession`. | The existing session owns a signal and an identity check. The real repository path clears record arrays and leaves the next session its own empty state. |
| `src/frontend/src/server/sync.ts:170` at `updateWatchConnection`, `followWatch`, `startRepositoryWatch`, `watch` and `connect`. | Startup waits for two feeds in ProjectService mode. Each reopened feed has an independent initial snapshot and retry. This is the boundary for two further workspace feeds and the additional choices feed. |
| `src/frontend/src/server/repositories.ts:4` at `toRepo` and `applyRepositoryChange`. | The repository projection sorts folder identifiers and uses the first per machine. The complete snapshot replaces the array. Server-selected checkout identity stays authoritative. |
| `src/frontend/src/types.ts:77` at `Project`, `Agent`, `ThreadItem` and `ServerState`. | Existing display records mix real and sample fields. The plan keeps exact thread numbers and unprojected agent state at the new data boundary. |
| `src/frontend/src/app.tsx:446` at `ProjectView`, `App`, `ProjectTree`, `mount`, `sampleWorkspace`, `emptyWorkspace` and `toggleTerminal`. | The hash dispatcher supplies the route inventory. ProjectService discovery already stops simulation and starts empty. The workspace gate reads `server.synced`. Terminal has an existing unavailable path for a real repository. |
| `src/frontend/src/screens/service.tsx:308` at `Machines`, `machineAgents`, `AddRepository`, `WatchedAddRepository` and `FolderSave`. | The agent count now reads projected project data. Add repository tracks independently mounted dialog identity and currently uses a 23-hour local replay window. Its successful watch join returns the exact repository identifier to the opening dialog. |
| `src/frontend/src/server/folders.ts:38` at `folderFailure`, `folderIntent`, `callFolder` and `defaultFolderMachine`. | The existing keyed helper sends one action key, preserves the current scope and allows 30 seconds for a folder response. The existing feedback admits fixed error-code and sentence pairs. |
| `src/frontend/src/dialogs.tsx:170` at `NewProject` and `Switcher`. `src/frontend/src/project-lead.tsx:22` at `useProjectLead`. | The dialog already holds the goal and has a new-name field. It currently refuses a project in repository mode. The old picker reads its lead defaults from `s.settings.projectLead` or the old engine setup. The new real path consumes watched choices and falls back to automatic review if no saved real preference is present. |
| `src/frontend/src/screens/mission.tsx:254` at `Conversation`, `EndResult`, `EndResultView`, `TalkToggle` and `ProjectShell`. `src/frontend/src/css/mission.css:40` at `.mc-talk` and `.mc-thread`. | The lead uses a bare composer. The shell mounts the visible conversation, pairs it with the document on a wide screen and toggles panes on a phone. Scrolling currently follows item count. A growing saved item can leave that count unchanged. |
| `src/frontend/src/ui.tsx:94` at `Rich`, `Composer`, `ContextPicker`, `Menu`, `canMessage` and `NotConnected`. `src/frontend/src/actions.ts:41` at `NOT_CONNECTED`. | The rich renderer only offers a terminal action when given a callback. The composer has the stopped and failed variants and the older attachment refusal has a fixed sentence. The shared empty-body component accepts a view label. |
| `src/frontend/src/screens/repo.tsx:62` at `RepoView` and `isWatchedRepositoryPage`. `src/frontend/src/screens/center.tsx:447` at `RepoCenter`. `src/frontend/src/screens/questions.tsx` at `QuestionsTab`. | Real repository views already guard folderless records and unsupported views. The command center can show real checkout facts. Questions has its true empty state. |
| `src/frontend/src/drafts.ts` at `composerDrafts` and `clearComposerDrafts`. `src/frontend/src/data.ts` at `base`, `emptyState` and `projectOf`. | Sample and embedded engine composer storage is already distinct from the memory-only real workspace. Preserve that property and avoid seed settings as model or effort choices. |
| `src/mock-server/src/engine.ts:160` at `createEngine` and `getServer`. `src/mock-server/src/serve.ts` at its `createEngine` call. | The same revision-1 sample discovery writes the in-page and standalone replies. Neither advertises AgentService. |
| `src/frontend/e2e/support/repository-server.ts:43` at `observeBrowserCalls`, `serveRepositorySession`, `controlledWatch`, `startStandaloneMock` and `observeWebsite`. `src/frontend/e2e/repository-discovery.spec.ts:230` at the sample cases. | The fixture can observe an in-page Connect result, and can also replace one for a separate negative test. The sample assertion must record and inspect the actual result before any test overrides. The existing session fixture can stage frames on a local transport. |
| `src/frontend/playwright.config.ts` at `projects`. `src/frontend/e2e/machine-status.spec.ts` and `failed-machine-requests.spec.ts` at their named browser cases. | Both widths use Chromium. Existing tests cover ordinary machine states and the two kinds of failed-request entries. |
| `src/contracts/package.json` at `exports`. `src/contracts/proto/lgtm/v1/clients.proto` at `Client.agent_limit` and `failed_requests`. | The package wildcard exposes new generated service modules. The existing machine projection already receives the capacity denominator and failed requests. |
| `src/client/internal/harness/registry_test.go` at the registered harness names. `src/linktest/sprint_four_history_test.go` at `TestSprintFourCorruptRequiredHistoryStops`. `deploy/test/with-postgres.sh`. | The current client calls Claude Code `claude`. The link suite retains the history-damage negative control. The database wrapper is a host command. |

## New file targets and reference patterns

| Target | Neighboring pattern |
|---|---|
| `src/frontend/src/server/agent-records.ts`. | `src/frontend/src/server/repositories.ts` at `applyRepositoryChange` and `src/frontend/src/server/sync.ts` at `applyClientChange`. |
| `src/frontend/src/server/agent-actions.ts` and `src/frontend/src/server/agent-copy.ts`. | `src/frontend/src/server/folders.ts` at `folderIntent`, `callFolder` and `folderFailure`. |
| `src/frontend/src/server/agent-thread.ts`. | `src/frontend/src/server/sync.ts` at `followWatch` and `src/frontend/src/server/repositories.ts` at `applyRepositoryChange`. |
| `src/frontend/e2e/support/agent-server.ts`. | `src/frontend/e2e/support/repository-server.ts` at `serveRepositorySession` and `controlledWatch`. |
| `src/frontend/e2e/agent-discovery.spec.ts` and `src/frontend/e2e/agent-workspace.spec.ts`. | `src/frontend/e2e/repository-discovery.spec.ts`, `repository-watch.spec.ts` and `repository-session.spec.ts`. |
| `src/frontend/e2e/agent-create.spec.ts`. | `src/frontend/e2e/add-repository.spec.ts` and `folder-calls.spec.ts`. |
| `src/frontend/e2e/agent-thread.spec.ts`, `agent-composer.spec.ts` and `agent-views.spec.ts`. | `src/frontend/e2e/repository-watch.spec.ts` for delayed streams and `repository-routes.spec.ts` for the two-width route fixture. The existing lead behavior is in `src/frontend/src/screens/mission.tsx` at `Conversation` and `ProjectShell`. |

## Probes run during planning

- Confirmed live, `git rev-parse --short sprint-0` returned `756ad5e0`. Used `git show sprint-0:<path>` and `git grep` for application anchors. Read the contract and design files directly.
- Confirmed live, Node.js and the package manager reported versions 26.13.0 and 12.16.1. Playwright `--list` selected 58 existing cases in the discovery, machine status and failed-request specs at both widths. The Sprint 5 browser specs and build commands are future implementation gates.
- Confirmed live, the planning checkout's `scope.py check . website/frontend` reported no scope file. The epic row is planned. The task reserves scope materialization and epic edits to the orchestrator. The compiler and test writer use the exact generated bindings when the contract lands.
- The working tree had concurrent changes outside this task's plan folder. The planner treated those changes as read-only. No live browser tests, PostgreSQL, real client or installed agent were needed to author this plan.

## Tier M planner self-check

| Gate | Observation |
|---|---|
| 1. Decisions. | Checked the dated rows. Each is closed or has an explicit assumption. Scope rows cite the dated source and the five visible approvals are distinguished from the remaining proposals. |
| 2. Acceptance. | Checked each workstream criterion against a named test or a defined host observation. Six items name a first failing assertion and independent mutations. |
| 3. Design artifacts. | Checked the links to the existing website and restore sections and the written inventory of visible changes and copy. The source text exists. |
| 4. Traceability. | Checked the named universe against the matrix. The browser and host coverage together map all 22 Sprint 5 and 13 History checks. |
| 5. Risks. | Checked that all three workstreams state risk, severity and mitigation. |
| 6. Verification. | Checked one rollout order and a verification paragraph for each workstream. Every test command has an executor. The workstream fixture does not need a client state root or PostgreSQL. |
| 7. Adversarial review handoff. | Checked the attack fold and handoff. Actual review and finding dispositions are pending with the orchestrator as the task directs. |
| 8. Anchors. | Checked the task-table symbols on the inspected branch. The new files have neighboring patterns. |
| 9. Guardrails. | Checked the plan against the repository rules, the test freeze and the bounded write set. |
| 10. Sizing and dispatch handoff. | Checked six allowed units, one work area per unit, reasons and the single-vendor seat estimate. Materializing and validating the absent Website scope and reading the vendor allowance remain dispatch tasks. |
| Format and epic linkage. | Checked the frontmatter, owner overview, five folds, section order and existing Sprint 5 epic row. The row still needs to move from planned to linked during orchestrator integration. |

The mandated privacy script checks tracked files. The planned files were also read for full sentences, relative paths, dated decision sources and public interface strings.

The tracked-file privacy check exited zero with the pinned Node.js. The same predicates exited zero against the three new documents and the result content before the result was written. The structural probe passed for the frontmatter, folds, local links, item files, test descriptions, mutations, check matrix, copied contract text, source anchors and sizing. The test listing is a fixture discovery check only.

## Round 1 fold evidence

The fold compared the frozen plan and three reports with both designs, the reviewed contract names, and the Requests to other plans sections from all six first results. The findings register records the Website's reply to each external plan. The source reads below were refreshed during the fold.

| Source and symbol | Evidence |
|---|---|
| Running-agent design lines 452, 487, 540, 648, 657–725 and 768–790. History design lines 86–100 and 114–130. | The thread revision orders the displayed state. The owner can stop a nonfinal lead while the machine is away. Unknown creation retains the form, the design specifies the fallback permission, and restoring an older database is in scope. The bell keeps scan and restart. |
| `src/server/internal/store/receipts.go:98` at the matching receipt branch and `src/server/internal/store/receipts.go:122` at the fresh write. Contract fold lines 165–176. | By reading, the receipt branch returns before the fresh write. The exact decoded body with optional presence is part of the identity. |
| `src/frontend/src/dialogs.tsx:170` at `NewProject`, `src/frontend/src/actions.ts:53` at `openDialog`, and `src/frontend/src/screens/service.tsx:650` at `WatchedAddRepository` reconciliation. | By reading, the watched Add to branch requires a known repository. A dialog switch replaces the active form. The saved folder and repository IDs are already checked during attachment. |
| `src/frontend/src/project-lead.tsx:22` at `useProjectLead`, `src/frontend/src/app.tsx:790` at `emptyWorkspace`, and `src/frontend/src/data.ts:440` at `emptyState`. | By reading, the embedded path reads its own saved setup state. The standalone workspace rebuilds settings with Automatic review and no setup payload. |
| `src/frontend/src/screens/service.tsx:176` at `MachineDetail`, `src/frontend/src/screens/service.tsx:308` at `Machines`, and `src/frontend/src/screens/center.tsx:317` and `:447` at `Projects` and `RepoCenter`. | By reading, the expanded machine row can count sample worktrees. The real repository widget passes empty project rows. The plan inventories both readers. |
| `src/frontend/src/screens/auth.tsx:73` at the Login and disconnect feedback and `src/frontend/src/ui.tsx:71` and `:1037` at `Rich` and `Composer`. | By reading, reused login, disconnect and drop text would bring imperatives onto the real path. Rich reference parsing can add a route link even without a terminal callback. |
| `src/frontend/src/server/sync.ts:170` at `followWatch`, `src/frontend/src/lib.tsx:46` at `store` and `update`, and `src/frontend/e2e/support/repository-server.ts` at `observeBrowserCalls`, `buildWebsite`, `serveWebsite` and `controlledWatch`. | By reading, the sequential transport loop cannot prove a retired application callback on its own. The fixture can serve small Vite browser entries. The production store notifies after a synchronous update. The new focused entries drive the same modules as the application. |
| `src/frontend/e2e/support/agent-records.probe.ts`, `agent-choices.probe.ts`, `agent-thread.probe.ts` and `agent-actions.probe.ts`. | New browser-entry targets. Use the existing Vite fixture and per-page probe pattern. Item 1 owns the common fixture. |
| `src/frontend/e2e/agent-records.test.ts`, `agent-choices.test.ts`, `agent-thread.test.ts`, `agent-actions.test.ts` and `agent-transcript.spec.ts`. | New test targets. Follow `repository-watch.spec.ts` for controlled frames, `folder-calls.spec.ts` for held replies and `repository-routes.spec.ts` for both widths. The updated plan supersedes the original `agent-thread.spec.ts` and `agent-composer.spec.ts` targets. |

### Tier M probes for the fold

| Gate | Fold observation |
|---|---|
| 1. Decisions | Decisions 1–19 remain in order. Decisions 20–28 record the updated scope, permission, actions, rollback and assumptions. The owner approval and the two authorized kinds of bell entry are tied to the dated designs and rulings. |
| 2. Acceptance | Eight independent item gates name the files and expected observations. Mutations target the same assertions. Item 4 proves the address before the shell exists. Item 7 proves its rendered goal and controls. |
| 3. Design artifacts | The running-agent and history text briefs exist. The real view inventory and fixed copy remain in the plan. |
| 4. Traceability | The matrix covers A1–A22 and H1–H13 under the named source universe. Website and Stack proofs are explicit. |
| 5. Risks | Each workstream has its risk, severity and mitigation. The lead stop's gate is independent of displayed thread state. |
| 6. Verification | One rollout order covers the separate merge gates, the integrated browser gate and both host roles. The installed adapter preflight and deployed A22 are separate steps. |
| 7. Adversarial review | Three reports contain 29 numbered findings. The register records all 29 outcomes and computes 39 points from 17 distinct groups. |
| 8. Anchors | Source and proposed-path anchors above were inspected. Existing discovery, machine, alert and attachment specs listed 156 cases at both widths. The listing is a discovery probe. |
| 9. Guardrails | The proposed build writes under `src/frontend/` only. The mock handler and contract are read-only inputs. The plan preserves the signed earlier-revision refusal and the existing two sample paths. |
| 10. Sizing | Eight medium items name the Website scope and their prerequisites. The orchestrator still owns the scope check and vendor allowance before dispatch. The scope tool reports the Website scope file is absent. |
| Format and linkage | The plan retains the frontmatter, five folds and `attack` status. The epic's Website row is still planned. The bounded task assigns the link edit to the orchestrator. |

## Sprint 5 alignment self-check (seam 11)

The [seam report](../../epics/go-rewrite/sprint-5-seams.md#disagreements-that-block-a-build) separates the declarations from the joint revision 3 candidate. The [assignment](../../../.foundry/go-rewrite/tasks/align-go-s5-web-agents.md) limits the edit to this plan. The [orchestrator's contract rulings](../../../.foundry/go-rewrite/tasks/s5-seam-check.md#rulings-of-the-orchestrator-on-the-asks-of-the-contract) leave the Website's generated names intact.

By reading, `src/frontend/src/server/api.ts:47` uses the mock engine via the in-page transport, and `src/mock-server/src/serve.ts:53` mounts the same engine with the standalone transport. The engine's `getServer` at `src/mock-server/src/engine.ts:179` omits the repeated service field. Confirmed live, an in-process Connect call to each engine configuration decoded `contract=1`, `sample=true` and `services=[]`. The standalone browser transport remains a build check.

| Gate | Alignment observation |
|---|---|
| 1. Decisions | Decisions 1–28 are preserved. Closed decision 29 records the seam, its dated source and the Website write boundary. The open design choices retain their assumptions. |
| 2. Acceptance | The three workstreams retain named observations. Item 2 explicitly requires the bell entry to remain after advancing the browser clock, then disappear on the projected update. |
| 3. Design artifacts | Each workstream still links to its existing design section. The restore placements remain linked from the transcript workstream. |
| 4. Traceability | The seam report and decision 29 are in the source universe and mapping. All 22 Sprint 5 and 13 History checks remain assigned. |
| 5. Risks | The three workstreams retain risk, severity and mitigation. |
| 6. Verification | The single rollout places the frozen declarations before the joint runtime candidate. Host 2 uses that candidate. The named Website proofs align the answer barrier and machine History checks. |
| 7. Adversarial review | The existing register accounts for 29 findings. The accepted creation with a missing joined pair retains the design's waiting behavior. The bounded read-only alternative remains an owner choice. |
| 8. Anchors | The existing task anchors and neighboring patterns remain in scouting. `openServer`, `followWatch` and `observeBrowserCalls` were found in the current sources. Playwright listed 156 existing tests across five files and two widths. |
| 9. Guardrails | All Item 1 write paths start with `src/frontend/`. Both sample checks observe existing producers. The Stack launch scope now lists `src/linktest/**`. |
| 10. Sizing | Eight medium `mobile-ui` items retain their scope, dependency and rationale. The orchestrator owns the allowance and materialization of the Website launch scope. |
| Format and linkage | The frontmatter, owner overview, five folds and existing section order remain. The epic already lists the Website row as linked. |
