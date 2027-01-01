---
topic: runner-import-composition
status: in-progress
tier: L
created: 2027-01-01
updated: 2027-01-01
---

# Run repository imports on the runner and review the complete result in parallel

See [the implementation checkpoint](implementation.md) for working code, measurements and remaining work.

## What the owner will see

An owner chooses a repository, approves the work and follows one import through to delivery. Studio inspects the repository, builds the selected outputs and checks its own work. A straightforward import uses agents for one parallel review of the complete result. Several agents inspect different parts at the same time and can fix what they find. The runner combines their findings into one verdict. An ambiguous case adds a focused assignment. Other work continues while the assignment is open.

A restyled button remains an instance of its original component. A button inside a sidebar remains editable through that component. A drawing that looks identical but loses the link fails verification. Every reviewer can inspect the same saved drawing, repository guide, test evidence and other selected outputs.

A laptop with 16 gigabytes of memory should have room for the owner’s work during an import. Studio should build only the requested screen and the layers it depends on. The [memory experiments](memory.md) reduced one Studio read from 3,516 to 377 mebibytes in an isolated process. The main remaining risk is a save that updates the component but misses some of its uses. Verify each affected instance after reopening the file.

This plan builds on `4c98ad6e9`. The open drawing change merged and was installed on 2027-01-01. The [evidence](scouting.md) records the deployment and checks on private copies. Keep new imports on hold until component reuse is installed as well.

## Decisions that shape the refactor

On 2027-01-01 the owner chose the full repository import, including discovery, planning, execution, testing, interface capture, review, delivery and refresh. The broader server audit belongs to a separate effort. The [decision log](decisions.md) records the scope and release decisions.

| Part | Responsibility |
|---|---|
| Client | Collect choices, display progress and evidence, and let people inspect and edit the drawing using the same component rules as the runner. |
| Runner responsible for the import | Pin the source revision, plan work, resolve dependencies, assemble the candidate, evaluate checks and prepare delivery. |
| Other authorized runners | Inspect assigned inputs, capture previews, run checks and return results tied to the requested revision. |
| Server | Authenticate participants, enforce permissions, coordinate ownership, route requests, track progress and synchronize state. It can reject a stale or unauthorized write without interpreting a component, a test command or a screenshot. |
| Agent handling ambiguity | Resolve a specific question using the conflicting evidence. The runner validates and reuses the answer wherever its scope holds. |
| Independent review agents | Start from the same frozen candidate. Check assigned areas in parallel, propose fixes in isolation and verify each other’s changes. No agent can approve its own work. |

### What happens on different installations

Use the same rules in the [four deployment modes](../../../docs/modes.md). A local single runner captures and composes in its checkout. With several local runners, each preview is captured where it runs. The runner responsible for the shared drawing alone applies changes. A remote server coordinates the same operations for one or several runners. It can relay bounded data between authorized machines. It needs no editor or checkout to interpret the payload.

A disconnect pauses work requiring the missing runner. Independent work may proceed. A replacement must recover the exact checkout, saved version and uncommitted operation records before it can take ownership. The previous owner's authority expires before the replacement can save. The same rules protect a person editing the file from the client.

## Workstreams

### 1. Define one import and who may change it

Start from the agreed source revision, product selection, permissions and intended destination. Represent the work as a set of operations with explicit prerequisites. The server can schedule ready operations by identifier, enforce capacity and cancel stale work. The runner decides what each operation means. Use the existing authorization model for scopes, preview permissions, package installation, test execution, edits and publication.

A duplicate message must retrieve the same answer. A late reply must never complete a newer operation. Show the owner the missing dependency or permission when work is waiting.

### 2. Discover the repository and prepare the selected work

Run the existing checkout and architecture probes before allocating agents. Derive products, dependency commands, interface entry points, tests and guide facts from the pinned source. Record the source of each fact. Preserve the owner's choices to run work now, defer it or skip it. Preserve preconfigured test settings outside the selected scope. Generate the guide from verified facts and identify unresolved statements explicitly.

Do not require an agent to open the import or split two known screens into separate tasks. Represent unsupported environments, unavailable machines and missing permissions as actionable states. Ask an agent only when additional judgment could resolve the question. The owner remains responsible for permission decisions.

### 3. Build linked components and screens

Capture a complete inventory of visible occurrences before reducing a parent into an instance. Use the source definition, scoped style rules and explicit mappings to establish identity. A repeated shape or similar name alone is insufficient. A framework adapter may provide source bindings. A less informative input can supply candidates without claiming certainty. Start with the existing managed browser and design format. The shared representation must separate observation from matching so another reader can supply the same facts.

Build definitions in dependency order. Resolve an icon before its button and a button before its sidebar. Treat the same element used with a different label, color or size as a linked variation when identity is established. Save only differences and preserve inherited properties. Split a demonstration grid into individually usable entries when the source identifies them. Keep the grid as a demonstration. Report cyclic dependencies and unsupported differences explicitly. Never silently detach a known instance.

Group repeated unknowns across teams. An exact match of a previously resolved source binding can be applied automatically. Route competing bindings and undecidable repeated structures to one investigation per distinct question. Record the evidence, answer and source revision. Invalidate a decision when that evidence changes. Start the review with agents independent of those investigations and of the original production work.

### 4. Keep the drawing open without sacrificing correctness

Adapt the merged worker to run where the file lives. Serialize by checkout and logical path, including edits from the client. Validate cached content against the actual file digest. Use the whole-file record index for unloaded canvases. Compute changes outside the file lock where possible. Revalidate authority and the base version before committing. Discard uncertain state after errors, cancellation or external edits.

Before drawing, identify the specific layers, enclosing layout, references and nested components each operation needs. Keep sibling positions as metadata. Opening a screen must never bring in every unrelated frame that shares its canvas. Expand the dependency list for copied checks to include their component definitions, overrides and interaction targets. Perform measurement and rendering in a separate process on those copies. After a save, discard the editing process. Reopen the saved bytes in a new process and answer from that version. Retain that confirmed process for subsequent jobs when safe.

A cache miss must give the same result as a cache hit. Keep one compact index for the file and release expanded layers as each group finishes. Bound the combined memory of the drawing processes on the machine. If an edit changes unexpected records, discard the attempt and resolve the missing dependencies. Retry only within the memory and five-minute job limits. Preserve the original if safe completion is impossible. Remove the automatic whole-file retry from the import path.

A shared component edit can affect every canvas. Avoid rewriting a definition when its inputs and saved state are unchanged. Collect changes for the same definition before saving and invalidate each affected dependent once. A local style override must stay local. A shared icon change must reach every affected button, sidebar and screen. Measure this operation separately from a read or a change to one screen.

### 5. Review and fix the saved files in parallel

Check the reopened drawing against the occurrence inventory collected independently of the placement list. Verify source identity, nested instance paths, local differences, inherited properties, click destinations, text, visual results and untouched areas. Ensure a component change invalidates dependent components and screens through every level. Preserve independent evidence. Keep genuine failures visible, including baseline tests that ran and failed.

Assemble the final setup files and commit before review. Build a manifest of the candidate commit, selected scope, drawing digest, guide, assets, test results, omissions and supporting evidence. Give every reviewer access to originals and send only the evidence needed for its assignment.

**One review covers the complete import.** The runner divides the selected work among several agents by risk and dependency. Start independent assignments concurrently within the available capacity. For example, one agent can check component links and styling, another can check interactions and test results, and another can check the guide and delivery contents against the source. Assign checks that cross these boundaries explicitly. Adjust the split to the selected outputs. A single machine can host several agents. Show one review in the client with progress, findings and fixes for each assignment.

**Reviewers can fix findings.** Each reviewer works on an isolated copy and returns findings and proposed edits tied to the frozen version. Only the owning runner integrates approved types of changes within existing permissions. It groups duplicate findings and applies compatible edits in a stable order. For a drawing, it applies operations through the single writer. If two reviewers change the same button differently, keep both proposals and route one conflict for resolution. An unresolved conflict blocks delivery.

**One verdict covers the combined result.** After fixes, freeze the new files, rerun affected automated checks and assign changed areas and their dependents to reviewers who did not author the changes. For example, a button fix requires another agent to inspect affected sidebars and screens. Carry forward a finding or approval only when all relevant inputs and dependencies are proven unchanged. Broaden the review when the impact is unknown. If all available reviewers edited an area, assign another independent agent. Keep this work inside the same review. The runner checks complete coverage against the final manifest and records one verdict without a separate lead agent. Missing results, unresolved findings and stale approvals cannot pass. An unchanged delivery retry reuses the verdict.

### 6. Deliver, recover and refresh

Preserve the existing local, retained branch and GitHub delivery choices. Bind permission to the repository, destination and candidate. Deliver exactly the reviewed tip. If the original checkout or destination changed, stop safely and reassess. A merge that changes the delivered content requires new evidence. Recover an interrupted operation by checking its saved receipt before retrying. Avoid duplicate commits, reviews, publications and progress entries.

For imports produced by this release, refresh only the affected outputs and their dependents. A change to shared source, styles, fonts, links, test settings or a reviewer requirement can invalidate earlier evidence. Fall back to a broader check when the dependency information is incomplete. Leave old drawings alone. Do not add an automatic repair process or a migration for historical imports.

## How Claude will review the completed refactor

On 2027-01-01 the owner selected Claude for the engineering review once all six workstreams are built and integrated. Run automated tests during development. Reserve the agent reviews for the complete build. Studio's review of each imported repository remains a separate product behavior.

1. **Many Claude agents check narrow scopes in parallel.** Give each agent one specific responsibility on the same integrated revision. Separate assignments can cover authorization, stale messages, component identity, nested overrides, save integrity, review independence, delivery retries and refresh invalidation. Ask each agent for evidence, a reproduction and the missing test for any defect.
2. **A few Claude agents trace complete flows.** After the focused reviews, give each agent a user outcome to follow across the client, server, runner and saved files. Include a fresh import through delivery, a shared icon change through nested components and refresh, and a disconnected runner resuming while an owner edits the drawing. Check what the user sees against what was saved and delivered.

Track findings against the reviewed revision. After fixes, rerun affected tests and recheck the affected scopes and flows on the combined build.

## How to start implementation

Start with the contract and a disposable test that follows a minimal repository to local delivery. Once the envelope exists, work on screen capture and bounded reads independently. Prove the nested geometry and sibling ordering checks before enabling any partial write. Connect the complete workflow after those checks pass.

The [execution order](#execution-order-and-acceptance-tests) names the dependencies, edit scope and acceptance test for each task. All development uses disposable repositories or private drawing copies. The hold on real imports remains in effect.

## Rollout order

1. The open drawing prerequisite was met on 2027-01-01. Pull request 264 merged into `dev` at `4c98ad6e9`. The editor was deployed. The main checkout advanced to that revision and remains on `dev`. The refactor has its own worktree based on `origin/dev`.
2. Build the replacement on an isolated branch. Establish the runner contract and candidate identity first. Exercise a minimal repository from discovery through one review and delivery in a disposable checkout. Add the other stages and remove the replaced import paths and callers. Run both rounds of Claude review on the integrated build.
3. Rehearse the complete switch on disposable installations. Cover a fresh import, an incremental update, a failed review, a disconnected runner, a concurrent owner edit and a delivery retry. Compare time, peak memory, bytes transferred, model calls and the reasons for those calls with the preceding release.
4. Stop admitting new imports on the old installation while allowing existing imports to finish. Check paused and queued work, saves, reviews, pending publication and merge receipts. A stopped worker alone does not establish completion. Recheck under the admission lock or a quiesced installation. If active work remains, stay on the old release.
5. Start with isolated, empty import state and a clean source checkout. Identify disposable prior work by verified origin. Keep source repositories, original Git history, personal edits, credentials, unrelated projects and unclassified files intact. Never clear shared folders based on path alone. Retain a restorable snapshot through the cutover rehearsal. Any destructive cleanup needs an exact inventory before execution.
6. Switch the participating runners, server and clients together after approval. Check capabilities before accepting new jobs. Run a disposable import through final review before admitting real work. If this fails, restore the previous installation and snapshot before accepting new work. Once new writes exist, stop and reconcile them before restoration. Keep one active implementation.

---
<!-- ⛔ implementation details and gate evidence below -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

## Execution order and acceptance tests

The work starts with a small repository containing a guide and one test. It exercises the entire path through a frozen candidate, independent review and local delivery. Use scripted agent responses and temporary destinations in tests. The second fixture adds an icon inside a button inside a sidebar, two responsive layouts, an unrelated lookalike control and a button with local styles. A third fixture deliberately leaves an ambiguous binding across teams.

Each task below belongs to one edit scope. Numbers in the first column identify the workstream in this plan and its smaller tasks. Prerequisites define the order. Run independent tasks concurrently when their files do not overlap. Use one writer per file. All test names starting with `TestPlanned` and new test scenarios are proposed. Add each failing case before the corresponding product change.

### Establish the runner contract and deliver a small import

Paths beginning with `link/` are relative to `src/contracts/proto/lgtm/`. Runner and server package paths are relative to their respective `internal/` directories. The scope names in these tables refer to the full identifiers in the execution sizing section.

| Task and prerequisites | Scope and complexity | Implementation anchor and reason | Observable result |
|---|---|---|---|
| 1a. Contract first | imports/contracts, medium | Extend the work exchange beside `link/v1/serve.proto:PrepareDesign` and `CommitDesign`. Define versioned commands, receipts and progress for long-running imports. | Regenerate bindings. Run the contract check. Reject incompatible versions, a missing assignment and an oversized artifact. |
| 1b. After 1a | imports-server/backend, medium | Use `projects/direct_import.go:StartImport` and `board/import_continue.go:ContinueImport` to grant one expiring assignment at a time. Keep authentication, permission checks, state transitions and synchronization on the server. | `TestPlannedImportLeaseReplay` replays, revokes and reassigns the lease. The first writer cannot commit after reassignment. |
| 1c. After 1a | imports-runner/backend, medium | Add a coordinator in `src/runner/internal/repositoryimport/` beside `checkout/studio_import.go:SetupAt`. Journal progress before acknowledging completion and resume from verified receipts. | `TestPlannedImportRestart` kills the coordinator before and after a save. Each restart produces one durable result. |
| 2a. After 1c | imports-runner/backend, medium | Use `checkout/studio_import.go:scanRepository` and `architecture/jobs.go:Probe` for discovery. Derive products, entry points, guide facts and tests with their source locations. | `TestPlannedDeterministicDiscovery` produces an identical ordered plan under shuffled discovery. Known inputs require no agent. Conflicting inputs yield one shared question. |
| 2b. After 2a | imports-runner/backend, medium | Use `checkout/studio_import.go:ImportTestDefinition`, `testrun/tools_scan.go:ScanTools` and `checkout/import_memory.go:verifyMemory`. Execute only approved tests in isolated checkouts. | `TestImportUsesCommittedTestDefinition` remains green. A missing tool waits, a skipped suite launches nothing and a failed baseline remains visible. |
| 5a. After 2b | imports-runner/backend, medium | Build final setup via `checkout/studio_import.go:CommitSetup`. Bind every selected output and omission to one immutable manifest. | `TestPlannedWholeCandidateReview` rejects substitution of the guide, setup commit, selected scope or evidence. |
| 5b. After 1b and 5a | imports-runner/backend, medium | Add parallel assignments to the coordinator beside 5a. Exclude producers, collect findings in stable order and require independent verification after any fix. | `TestPlannedParallelImportReview` exercises concurrent reviews, conflicting changes, reviewer loss, a duplicate result and self-approval. |
| 6a. After 5b | imports-runner/backend, medium | Use `checkout/local_import.go:advanceLocalImport` and `publish/import.go:pushVerifiedImport`. Persist a delivery receipt tied to the manifest and destination. | `TestLocalImportDelivery` and `TestLocalImportRedeliveryAfterAnotherBaseChange` cover local delivery and a changed base. A disposable remote must receive exactly the reviewed tip once. |
| 1d. After 6a | imports-server/backend, medium | Drive the minimal path in `app/import_whole_test.go:TestWholeImport`. Relay signed-in assignments and progress by the new contract. | A guide and test reach a local checkout with one parallel review, zero planning agents and zero worker or team review rounds. |

The envelope identifies the project, authorized runner, source commit, selected scope revision, checkout generation, operation, lease generation, prerequisite receipts and attempt. The operation identity remains stable across retries. An attempt identifies one execution. Check the current grant before returning a receipt. Reuse a completed receipt only for the exact original inputs. Reject a reused key with different inputs. A lease covers a single writer, including client edits. Revalidate both the generation and file digest at the moment of replacement.

Keep typed domain payloads in the shared contract. Pass large bytes separately using the existing transfer pattern in `link/v1/serve.proto:HttpExchange`. Validate size, digest and authorized recipient before use. A machine may fetch only its assigned artifacts. The owner controls preview execution, checkout access, installation, test execution and publication. A missing permission goes to the owner. An unavailable runner waits or transfers ownership after its lease expires.

### Build the component inventory and memory-bounded drawing worker

Tool module names below refer to `deploy/openpencil-tools/`. Run the [read and write experiments](memory.md) first. Keep the experiments isolated from the shipping worker.

| Task and prerequisites | Scope and complexity | Implementation anchor and reason | Observable result |
|---|---|---|---|
| 3a. After 1a | imports/contracts, medium | Replace manual placement enumeration in `link/v1/serve.proto:UiPageScript` and `link/v1/tools.proto:CaptureUiPageRequest`. Separate observation, binding, override and conflict records. | A nested observation with varying text, an inline vector and ambiguous source candidates survives both generated bindings. Unknown required fields stop execution. |
| 3b. After 3a | imports-capture/backend, medium | Change `tools/ui-capture/studio.mjs:capture` and `lib/capture.js:walkOne,apart` to collect occurrences before parent reduction or vector conversion. | Chromium captures every visible nested occurrence and records clipping and interaction paths. Varying selector order produces the same inventory. |
| 3c. After 2a and 3b | imports-runner/backend, medium | Add the resolver to `repositoryimport/` beside `serve/ui_capture.go:uiExchange.Exchange`. Group unknowns and detect dependency cycles across teams. | `TestPlannedComponentBindings` asserts zero missed known controls, zero false joins and one assignment for one ambiguous family on 200 screens. |
| 4a. After 1a | imports-drawing/backend, medium | Replace duplicate indexes at `ui-records.mjs:readRecords` and `ui-pages.mjs:openPages` with one bounded record directory. Record references in both directions, byte offsets and ordering. | Repeated requests reuse the index for one digest. An external change rebuilds it. Corrupt lengths, duplicate identifiers and dangling required references fail without edits. |
| 4b. After 4a | imports-drawing/backend, medium | Replace page-wide loading in `ui-pages.mjs:loadJobs,partOf`. Select the requested roots and dependencies for both the worker and its copied checks. | On both private copies, compare expanded fields to the full reference. Reject unrelated sibling expansion. Repeat after unrelated work and under memory pressure. |
| 4c. After 4b | imports-drawing/backend, medium | Extend `ui-spec.mjs:checkProofs,checkedRoots` and `ui-records.mjs:knownRoots` to cover effective child values and transitive references. | The synthetic width change must reject the stale result of 15, 20 and 20. Verify cyclic and missing references cannot receive a pass. |
| 4d. After 4c | imports-drawing/backend, medium | In `ui-import.mjs:save` and the pinned export integration in `deploy/editor/install.mjs`, stage record edits and stream preserved bytes. Reserve sibling ordering keys and new identifiers from the entire index. | Reopen a partially loaded section after insertion, deletion and reparenting. All siblings retain order and unique positions. Compare untouched record and asset bytes. |
| 4e. After 4d | imports-drawing/backend, medium | In `ui-open.mjs:changedPages,confirm`, replace expansion of all user canvases with bounded dependent updates. Keep one atomic commit across every group. | Change a common style, then structurally redraw a nested icon. Verify affected users on reopening and unchanged unrelated scopes. Kill the writer after the first group. The original digest must still match. |
| 3d. After 3c and 4e | imports-drawing/backend, medium | In `ui-spec.mjs:renderSpec,instances,placementProblem` and `ui-import.mjs:edit`, create definitions in dependency order, apply only local differences and verify the reopened occurrence paths. | A styled instance inherits an unrelated master edit. A pixel-identical detached replacement fails. A nested button retains its own click destination. |
| 4f. After 4b | imports-runner/backend, medium | Adapt `designsession/manager.go:Manager.Call` and `install.go:Open` for isolated import jobs. Enforce one aggregate allowance with the owning runner as the only file writer. | Two competing imports and an owner save never overcommit the proposed allowance. Eviction, cancellation and unsupported capabilities preserve the last saved version. |
| 4g. After 4f and 3d | imports/infra, medium | Build and verify the drawing runtime alongside `deploy/editor.Dockerfile` and `build-session.sh`. Bundle all dependencies for the runner. | The packaged worker passes the same fixtures on supported runner platforms, including a machine without the server editor. A missing module produces an actionable error. |
| 3e. After 4g | imports-runner/backend, medium | Replace manual orchestration in `agents/tools.go` and route automatic captures and focused agent hints through the same resolver. | A deterministic import and an agent-requested capture of the same state yield identical component links, overrides and evidence. |

A source binding includes the repository revision, adapter and source definition or explicit mapping. Separate family identity from the state key and the occurrence path. Normalize paths relative to the checkout. Use stable source or capture order to break presentation ties. Never choose a family by order when evidence conflicts. A content hash can group similar candidates but cannot establish their identity. A style variation becomes an override only when the target property can be represented faithfully. Otherwise hold the affected occurrence for a variant decision. Record unsupported observations and their cause.

A browser adapter can supply source and interaction evidence. A design adapter can supply existing component identifiers. Image-only input can establish geometry and appearance but may lack a source binding. Feed each through the same inventory and verifier. Test the representation with one strongly identified control and one ambiguous observation. The first implementation uses the existing browser capture and drawing format. It must expose ambiguity explicitly when a modality lacks sufficient evidence.

### Retire the old decisions and finish the full import

| Task and prerequisites | Scope and complexity | Implementation anchor and reason | Observable result |
|---|---|---|---|
| 2c. After 1d and 3e | imports-server/backend, medium | Remove domain planning in `teams/roles/discovery_prompt.go:DiscoveryParts`, `board/import_execution.go:checkImportStage`, `testruns/import_suites.go:SelectedSuites` and the shipped import workflow. | Discovery, testing and interface work run from evidence. Refused previews stay blocked. General team workflows retain their prior behavior. |
| 3f. After 2c | imports-server/backend, medium | Remove the import-specific component checks, naming, drawing queue and rendering in `mockups/ui_drawing.go:validUIScript,uiPlan` and `ui_group.go:renderGroup`. Keep generic synchronization and authorization. | A nested import passes through an authorized relay. A stale or unauthorized write fails. The server needs no editor binary or component inventory to route it. |
| 5c. After 3f | imports-server/backend, medium | Replace `board/import_review.go:prepareImportReview`, `board/import_freshness.go:staleImport` and post-review setup in `mockups/import.go:CheckImport` with generic state and receipt handling. | All selected files exist before the review. No hidden setup commit appears afterward. A changed drawing requires a new verdict. |
| 6b. After 5c | imports-runner/backend, medium | Move impact analysis from `architecture/import_components.go:unaffectedUI` to the runner coordinator. Invalidate only evidence whose dependency set intersects the edit. | Editing an icon invalidates its buttons, sidebars, screens and links. Guide evidence survives. Missing dependency data broadens the check without expanding the whole drawing. |
| 6c. After 5c | imports-center/mobile-ui, medium | Update `src/client/ui/src/screens/import-center/plan.tsx:Plan,Review` and `progress.tsx` using the brief below. | Extend `import-progress.spec.ts` and `import-center-connected.spec.ts`. Check keyboard navigation, reconnection, multiple reviewers and a narrow viewport. |
| 6d. After 6b and 6c | imports-server/backend, medium | Adapt `projects/import.go:PublishImport`, `board/import_status.go:FinishImport` and `board/import_recovery.go:ImportWorkerRecovery`. Remove superseded import routes, tests, tool contracts and fixtures in their owning scopes before integration. | Run the whole-import and three-team scenarios with a disconnected runner and a replayed receipt. Verify one delivery, matching status on two clients and no orphan jobs. |
| 6e. After 6d | imports/infra, medium | Rehearse the switch in disposable installations following the deployment modes and the release procedure below. | Verify refusal while work is active, an empty queue under quiescence, a clean start, recovery from a failed smoke test and no change to unrelated files. |

The tasks share one integration branch. Changes to contracts and their generated callers must land together. Use the early vertical test as an internal harness while building. Keep the replacement unreachable from real imports until the complete route is ready. The final change removes the superseded entry points. Preserve every unrelated workflow.

### What the Import center shows

Keep the existing progress screen. Each deliverable moves through built, checked, reviewed and delivered. Show the count of linked occurrences, local overrides and unresolved families under the drawing. Opening a family shows its source evidence, affected screens and the reason it needs judgment. An owner should see a request for permission only for an operation the owner can authorize.

Show one independent review with parallel assignments underneath. Each row names the area, progress and unresolved findings. A repair reopens affected areas and shows which earlier evidence still applies. A disconnected runner, a request waiting for memory and a missing permission have distinct messages. A paused or deferred result never appears complete. On a narrow screen preserve the same order, labels and available actions. Keep focus on the active decision when progress updates arrive.

### Verification and risks by workstream

| Workstream | Severity and failure | Mitigation and test environment |
|---|---|---|
| 1. Ownership | Critical. Duplicate or unauthorized writes. | Race two runners, revoke the first lease mid-save and replay its accepted operation against both server storage configurations. |
| 2. Discovery | High. Unexpected execution or excessive agent calls. | Run pinned local fixtures with missing permissions, failed tests and conflicting products. Assert the process and agent launch log. |
| 3. Reuse | High. Wrong family, detached controls or lost interaction. | Capture the browser fixture in both layouts and reopen it with the packaged worker. Verify every expected instance path, override and click. |
| 4. Memory | Critical. Lost data or a laptop that becomes unusable. | Test bounded reads, nested writes, order preservation, cancellation, pressure and eviction with private copies on a 16 gigabyte laptop. |
| 5. Review | Critical. Self-approval or review of stale bytes. | Exercise parallel reviews on one and several runners. Replace the file during a review and confirm that the old result cannot authorize delivery. |
| 6. Delivery | Critical. Wrong revision delivered or active work lost. | Run disposable destinations in all four deployment modes. Fail before and after publication and check the receipt on retry. |

**Discovery baseline.** The linked [source and experiment record](scouting.md) gives file and symbol locations. The following test names beginning with `TestPlanned` are proposed. The remaining names identify existing checks to preserve or relocate. The tests will use isolated fixtures and temporary repositories. These are planning targets, not claims of passing behavior.

**WS-1. Define one import and who may change it**

Define versioned Protocol Buffers messages under `src/contracts/proto/lgtm/`. Follow the staged write pattern in `link/v1/serve.proto:PrepareDesign,CommitDesign`. Separate the generic work request and result from import-specific evidence. Carry the repository, source revision, scope revision, assignment, operation key, lease generation, prerequisite identifiers, artifact references and bounded progress. Stream large captures using the existing byte transport. Keep the server responsible for authorization, limits, idempotent transitions, lease expiry and synchronization. Reject incompatible runner capabilities before creating work. Keep the original runner's local authorization and checkout containment checks.

Verify with `pnpm --dir src/contracts check`, `TestPlannedImportLeaseReplay` and an owner revocation while two runners contend for one write. A replay yields one receipt and the expired lease cannot save. The high risk is a duplicate or unauthorized operation. Bind receipt lookup and final permission checks to the same generation.

**WS-2. Discover the repository and prepare the selected work**

Introduce the import coordinator under `src/runner/internal/` alongside `checkout/studio_import.go:scanRepository` and `architecture/jobs.go:Probe`. Inventory decisions in `teams/roles/discovery_prompt.go:DiscoveryParts`, `board/import_execution.go:checkImportStage` and `testruns/import_suites.go:SelectedSuites`. Replace fixed worker requirements with operations justified by evidence. Separate source parsing, action selection and execution permission. Use the existing tests for a private, pinned baseline and refused previews.

Verify `TestPlannedDeterministicDiscovery` with a known repository and a repository with conflicting package markers. Expect zero discovery agent calls in the first case and a single deduplicated question in the second. Run `TestImportBaselineIsPrivateAndPinned` and `TestImportEndsWithRefusedPreviews`. Inspect that skipped cells did not start a process. The high risk is broadening execution rights. Check both plan scope and execution authority on the runner.

**WS-3. Build linked components and screens**

Replace manual placement enumeration in `link/v1/serve.proto:UiPageScript`, the tool descriptions, the shipped import workflow and capture library together. Preserve explicit agent hints as validated evidence. Give each source family a stable identity and each occurrence a distinct path. Keep the expected occurrence list separate from the generated nodes. Bind by drawing identifier. Handle visibility, inline vectors, identical names, nested overrides and dependency cycles in the capture and composition tests.

Verify `TestPlannedComponentBindings` and a Chromium fixture with two unrelated identical buttons, two variants of one button, a nested icon, a clipped child and one unrecognized family repeated on 200 screens. Assert zero missed known placements after save, zero cross-family links and one ambiguous assignment. Change a shared radius and verify inheritance while a local color remains. The high risk is false reuse. Scope mappings by source and invalidate them on conflicting evidence.

**WS-4. Keep the drawing open without sacrificing correctness**

Compare the merged `keepDrawings` worker with `src/runner/internal/designsession/manager.go:Manager.Call`. Reuse lifecycle and ownership controls where compatible. First prove a packaged runtime on each supported runner platform. The merged worker uses Bun, Linux memory information and package-relative imports. The existing runner helper uses restricted Node.js and small tool messages. Avoid granting general filesystem access to the worker. Provide one isolated import worker interface and a clear missing-capability result. Remove server import rendering and the server fallback for this operation.

Verify `TestWarmEditorFollowsCheckoutBytes`, `TestCancellationIsLimitedToTheActiveCall`, `TestCaptureOverLiveEdit`, the open drawing fixture and a nested multi-canvas fixture. Run the same input fresh and after reordered unrelated jobs. Compare identifiers, snapshots, proof values, checks and preserved records. Compare changed roots against an independent expected set with identical proof inputs. Record page loads, elapsed time and memory on both copied drawings. The high risk is loss of unloaded data. Refuse the replacement if unrelated records, outlines or images disappear. Retain the tests for untouched variable bindings and duplicate names. Replace the whole-file retry expectation with a bounded recovery test that preserves the original when safe streaming is unavailable. Include new runtime modules in `deploy/editor.Dockerfile` while that image ships them and test the final runner package.

Update the following paths together.

- In `ui-pages.mjs:loadJobs`, resolve the transitive read and write sets before editing. Use `ui-records.mjs` to find dependents across unloaded canvases. Give `partOf` the additional roots needed by `ui-check.mjs`. A missing prerequisite must trigger loading or an explicit incomplete check.
- In `ui-records.mjs:knownRoots` and `ui-spec.mjs:checkedRoots`, apply the same eligibility rules to nested definitions and their users. Derive dependency order from identifiers. Include inherited changes and per-instance differences. Missing or cyclic references cannot count as unchanged. Compare both shortcuts with independent expected identifiers and a full check on synthetic fixtures.
- In `ui-open.mjs:changedPages`, consider the dependencies before and after the edit, including a replaced inner component. Preserve the fresh-process confirmation in `drawings.mjs`. Compare the same job after unrelated jobs and from a cold start.

The deployment handoff reported 129 to 142 seconds and about 9 gigabytes for a widely used component redraw. Use the [bounded experiments](memory.md) as the initial reference. Run a structural redraw on a copy under identical limits for both versions. Report any enforced stop as a failed budget check. Record peak memory, wall time, queue delay, retries and canvas counts for an unchanged capture, a local override and a shared edit. Check the five-minute limit and compare the affected screens against the expected set. Record how a second drawing fares during the expensive edit.

**WS-5. Review and fix the saved files in parallel**

Move domain decisions from `mockups/ui_check.go:decideUI`, `mockups/ui_links.go:uiInteractions`, `board/import_observations.go:requiresClick` and `board/import_freshness.go:scopeLeadComponents` to runner checks. Move setup assembly from `mockups/import.go:CheckImport` before candidate freeze. Replace import-specific task and team review dispatch with one review record containing parallel assignments. Keep the general review workflow intact. Track assignment scope, reviewer identity, authorship, input versions, dependencies, findings and repair proposals. Reassign a lost assignment without duplicating accepted work. Check the verdict against the exact final candidate on acceptance.

Verify `TestPlannedWholeCandidateReview` by changing just the setup file, just the drawing, the agreed scope and then a test input. Each invalidates the previous verdict. Replaying the same request produces one accepted verdict. Replace one known instance with a pixel-identical frame and require a structural failure. Run `TestImportVerdictRejectsMissingEvidence` with the new contract. The high risk is reviewing the wrong tip or letting an agent approve its own output. Test both explicitly on separate machines.

Use a barrier in `TestPlannedParallelImportReview` to prove that two agents inspect the same version concurrently. Reverse their completion order and require the same combined result. Exercise compatible fixes, duplicate findings, overlapping button edits, an unavailable reviewer, a late response during repair and a contributor attempting self-approval. A fix to an icon must invalidate the affected screen checks and preserve unrelated guide evidence. Require independent verification of the repaired result, one final verdict and zero task or team review rounds. Repeat on one runner and across runners.

**WS-6. Deliver, recover and refresh**

Keep server checks for project, owner choice and delivery authorization. Reuse `checkout/local_import.go:advanceLocalImport` and `publish/import.go:pushVerifiedImport`. Replace server-side interpretation of the drawing and setup in `board/import.go:checkDelivery` and `architecture/import_components.go:unaffectedUI` with version-bound runner results. Compute transitive invalidation for source, component and link dependencies. Preserve synchronization of cancellation and recovery. Extend the existing client progress presentation in `src/client/ui/src/screens/import-center/plan.tsx:Plan` to distinguish automatic work, an unresolved question, independent review and delivery. The client must never show a deferred item as passed.

Verify `TestWholeImport`, `TestImportWithThreeInterfaceTeams`, `TestImportEndsBeforeItsWork`, `TestDirectImportDeliveryAutomatic` and `TestPlannedImportCutover`. Use disposable Git destinations. Exercise interrupted publication, unchanged retries and a refresh of a deeply nested icon. Check all four deployment modes with both supported server storage configurations where applicable. The high risk is publishing a different revision or losing unfinished work. Require a matching candidate and a demonstrated empty queue before switching.

</details>

<details><summary><b>Traceability (gate 4)</b></summary>

The source universe for this discovery draft is decisions 1–18, the handoffs, the four deployment modes, [issue 2963](../../../docs/issues.md#2963-an-imported-screen-can-redraw-a-known-component-and-still-pass-its-placement-check) and the import rules identified in the [evidence record](scouting.md). The [memory investigation](memory.md) adds issues 2964 and 2965. The merged drawing queue issue is 2962. Component reuse is tracked separately as 2963.

| Input | Workstreams | Coverage |
|---|---|---|
| Decisions 1–3 and 9 | 1–6 | Entire import and ownership boundaries |
| Decisions 4–5, issue 2963 and the component handoff | 2–5 | Deterministic recognition, exceptions, composition and verification |
| Decisions 6–8 and the open drawing handoff | 1, 4, 6 | Release order, process isolation, file integrity and operational limits |
| Decisions 10, 12 and 13 | 6 | Drain, fresh start and no repair feature |
| Decisions 11, 14 and 15 | 1, 4–6 | Parallel review and repairs, independent verification and one verdict per complete candidate |
| Decision 16 | 1–6 | Claude reviews the integrated implementation in narrow scopes and then across full flows |
| Decision 17 and the deployment handoff | 3–6 | Partial saves, nested checks, shared redraw costs and the hold on new imports |
| Decision 18 and issues 2964–2965 | 3–5 | Screen-level reads, bounded updates, sibling order and independent verification of expanded instances |
| Deployment modes and server audit | 1–6 | Local and remote execution, multiple runners and removal of import-specific server decisions |

</details>

<details><summary><b>Guardrails triggered (gate 9)</b></summary>

| Repository rule | How the work satisfies it |
|---|---|
| Start exchanges in Protocol Buffers. | Tasks 1a and 3a define and regenerate the contract before changes to each set of callers. |
| Remove the replaced path. | Task 6d verifies the old import workflow, routes, contracts and unused fixtures are removed together. Other workflows keep their behavior. |
| Record problems and protect private details. | Issues 2963–2965 contain public reproductions. Keep originals and private outputs outside the repository. Run `node scripts/check-private.mjs` on the staged change. |
| Credit copied code. | The diagnostic scripts call the packaged library. Place any copied third-party source, license and attribution under the repository’s required locations before shipping. |
| Cover the deployment modes. | Repeat the recovery and delivery checks on one and several runners with local and remote servers. |
| Reach the base through a pull request. | Keep the refactor on its isolated branch until the post-build reviews finish. Merging and installing require the owner’s approval. |

</details>

<details><summary><b>Execution sizing (gate 10)</b></summary>

The task tables give every unit a scope and complexity. The seven scope files under `.plans/scopes/` use `AGENTS.md` directly and retain all repository rules. The website scope uses the instruction catalog’s screen category. Its edit paths cover the responsive website. No native application changes are planned.

The implementation tasks describe changes and test boundaries. They require zero additional agent launches by default. The investigator used one authorized parallel slot during planning. No Claude reviews start during development. After integration, size the focused Claude assignments against the actual changed areas and available capacity. Follow those with a smaller group tracing whole flows. Check remaining limits at dispatch. Do not reserve an agent for every table row.

</details>

<details><summary><b>Attack log (gate 7 — M/L only)</b></summary>

The owner scheduled Claude reviews after the complete build. No independent plan review was run. The following adversarial experiments tested the design assumptions during investigation.

| Observation | Change to the plan |
|---|---|
| Dropping two nested users left stale widths with matching proofs. | Task 4c adds an independent check of expanded values. Task 4e verifies every transitive user on reopen. |
| Appending with incomplete siblings duplicated an ordering key. | Task 4d reserves positions against all sibling headers and verifies their saved order. |
| A shared edit still triggered a broad load inside the exporter. | Task 4e changes the export path as well as the reader. Task 4f checks aggregate memory. |

The later Claude reviews should also attempt candidate substitution, recovery after interruption and unintended agent dispatch. Record the revision, evidence and disposition of each finding.

</details>
