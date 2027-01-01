# Evidence for the repository import refactor

The refactor starts at `4c98ad6e9` on 2027-01-01. The original investigation used `6ff0f5518`. Pull request 264 changed the editor and issue files. No files under `src/` changed between these revisions.

## The installed editor and the merged code

**Confirmed live on 2027-01-01.** The main checkout advanced to the merge commit. The editor was healthy on the same image used for isolated verification. The packaged copies of `drawings.mjs`, `ui-open.mjs`, `ui-open-verify.mjs`, `ui-import.mjs`, `ui-pages.mjs` and `ui-records.mjs` matched the checkout byte for byte. The isolated editor passed `--verify`, including the binding on an unloaded canvas in `deploy/openpencil-tools/ui-open-verify.mjs:35–40,53–54`.

**Confirmed live in the separate refactor checkout.** With Node.js 26.13.0, `pnpm test:tools` passed 90 tests and skipped 15 requiring additional setup. All 15 passed separately on a copy with local OpenPencil build dependencies, the optional drawing measurement enabled and the session worker rebuilt from the merged Studio sources. The unbundled session lacks the declarative renderer. An older local bundle failed the shared editing test. Use `deploy/openpencil-tools/build-session.sh` and its matching worker for a meaningful baseline.

**Confirmed live on private copies.** In a disposable container for each file, open the drawing with `openPages`. Pick a frame from each of the two smallest canvases with frames by stored record count. Call `loadRoots` for the first frame, the second frame and then both again in the same order. Compare each repeated identifier, snapshot, proof and set of dependent roots with its first result. Both copies passed. Studio loaded 2 of 9 canvases. The sample repository loaded 5 of 24 canvases, including linked destinations. The files remained byte-identical. This probe did not edit either drawing or measure a shared component redraw.

**By reading the merged code.** The following paths start in `deploy/openpencil-tools/`.

- `ui-pages.mjs:38–55,62–98` selects canvases before drawing and constructs the copy for checks. `ui-check.mjs:10–29` runs on that copy. A nested dependency must be available at both stages.
- `drawings.mjs:96–112` discards the editing process and reopens the saved file. `ui-open.mjs:80–106,121–135` handles an unexpected full rewrite and confirms changes against the saved version.
- `ui-records.mjs:59–65` and `ui-spec.mjs:859–890` both withhold the unchanged status from definitions containing instances. The full proof in `ui-spec.mjs:896–921` already follows nested definitions. Keep all three paths consistent when adding reuse.
- `../editor.Dockerfile:65–74` lists the runtime files explicitly. Preserve the packaged verification and test the runner distribution separately.

**Reported in the deployment handoff.** A widely used component took 129 to 142 seconds and about 9 gigabytes to redraw on the large file. Reproduce this case before judging the effect of increased reuse. Issue 2962 covers independent screen lists sharing a drawing turn. Issue 2963 covers missed component placements.

## The open drawing and its comparison test

**Confirmed live on an isolated copy of 1a4fa8c61.** The other worktree had no difference from that commit when first inspected. A later change to `ui-pages.mjs` was outside the experiment.

- `deploy/openpencil-tools/editor.mjs:14–15,51–53` creates the pool and runs the fixture.
- `drawings.mjs:11–32,64–116` starts a Bun process and measures free memory through Linux. The pool keeps idle processes by file digest. It reopens a saved candidate to confirm actual file contents. A process with spent font state is discarded.
- `drawings.test.mjs:89–98` permits two separate workers for the same input bytes. The pool does not serialize a logical file. Preserve the exclusion currently provided by `src/server/internal/mockups/ui_drawing.go:lockUI:736` when moving ownership to the runner.
- `ui-pages.mjs:openPages,loadJobs,partOf` loads selected canvases and prepares check copies. `ui-records.mjs:readRecords,changedRecords,knownRoots` indexes the whole file. The shortcut at lines 59–64 omits nested component definitions and their users. The saved records can identify uses of a known component across canvases. They cannot establish the source identity of loose layers.
- `ui-open.mjs:prepareChecks,confirm,changedPages` determines the layers to load and the pages that may have changed. `ui-check.mjs:10–29` uses a disposable copy. `ui-spec.mjs:renderSpec:186` binds by identifier. `checkedRoots:859–875` uses the job list to select a detailed comparison. `checkProofs` walks dependencies for the full check.
- Running `node drawings.test.mjs`, `node ui-spec.test.mjs` and `node ui-layout.test.mjs` separately on the extracted commit produced 16, 35 and 9 passing tests respectively.
- The synthetic `verifyOpenDrawing` fixture called `keepDrawings.run` directly using local OpenPencil packages built from a modified checkout based on `67542b8ea` and Bun 1.5.0. The sandbox stalled even a small child message test. An authorized run outside the sandbox reached the assertion. This was a local diagnostic, not a verification of the shipping image.
- At `ui-open-verify.mjs:41–42,55`, changing the second button from green to blue produced two unchanged roots. The full-file expectation counted five. The test omitted the job list. Two earlier comparisons each agreed on four.
- In a disposable copy, substituting `checkedRoots(after,jobs)` and `checkedRoots(before,jobs)` at line 41 made the intact assertion and the remaining checks pass. Both comparisons then reported two. No production module changed. Verify again against the eventual merged image. Also assert the changed button and its two users directly by identifier, so the two implementations cannot agree on a shared mistake.

**Confirmed live on an isolated copy of dcc9e9f85.** The updated fixture in `ui-open-verify.mjs:38–45,59–69` uses a copy of the planned jobs and tests a whole-file rewrite. The worker in `ui-open.mjs:80–85,97–100` requests a retry with every canvas loaded if the output changes an unloaded canvas or the library rewrites the assets. The pool in `drawings.mjs:92–102` restarts that attempt from the original input. The unmodified fixture passed through the local harness. The pool suite passed 17 tests. Two jobs can still run against the same bytes in separate processes at `drawings.test.mjs:100–109`. Protect the logical file on the runner even during parallel review. Count repeated whole-file retries in the packaged performance test. The test does not prove that the production drawings fit within the job limit.

## The test drawings after the imports were paused

On 2027-01-01 the owner supplied two read-only snapshots for testing. Use a new private copy of each snapshot for each write test. Compare the copy with its original before testing. Keep the drawings outside the repository. Tests must work after the original import worktrees are removed.

**Confirmed live on separate copies.** Both snapshots differed from the earlier investigation files. The record reader from `dcc9e9f85` identified the following stored records across all canvases. The counts exclude any layers generated by expanding an instance for display.

| Snapshot | Canvases | Component definitions | Definitions referenced directly | Stored instances | Instances inside definitions |
|---|---:|---:|---:|---:|---:|
| Studio (`large.fig`) | 9 | 1,376 | 176 | 2,785 | 0 |
| The sample repository (`small.fig`) | 24 | 132 | 71 | 305 | 0 |

Every stored instance referred to a definition in its file. Neither snapshot contained an instance record under another instance. The Studio snapshot still had zero direct references to the 42 “Btn” and 32 “Icon btn” definitions. The counts establish a baseline for file integrity and reuse. They cannot tell us how many loose controls should have been instances. Use controlled source fixtures to test that decision.

## Why a matching picture is insufficient

**Confirmed live.** In a synthetic Chromium capture a marked button was emitted alone. Marking the sidebar too suppressed the button. A marked inline vector icon remained a vector. See `tools/ui-capture/studio.mjs:384–391` and `tools/ui-capture/lib/capture.js:walkOne:1442–1468,apart:2136`. Two copied drawings had zero instances inside definitions. The Studio copy had 42 Btn and 32 Icon btn definitions with zero references to those families. Visible names and visual similarity cannot prove shared source identity.

**Confirmed live in source.** Paths in the next table start at `src/server/internal/`.

| Behavior | Source anchors |
|---|---|
| Infer symbols and routes from files | `mockups/ui_inventory.go:uiSourceMatches,recordUIInventory` |
| Choose drawing names and master identities | `mockups/ui_names.go:nameDrawing`, `mockups/ui_drawing.go:validUIScript,uiPlan,sharedUIPath` |
| Order only direct screen dependencies | `mockups/ui_list_schedule.go:chooseProjectList` |
| Run single and batched editor calls | `mockups/ui_drawing.go:prepareUI`, `mockups/ui_group.go:renderGroup`, `mockups/openpencil.go:runOpenPencil` |
| Decide redraw, interaction and discrepancy outcomes | `mockups/ui_redraw.go:screenRedraw`, `mockups/ui_links.go:linkDestination,uiInteractions`, `mockups/ui_check.go:flaggedByAll,decideUI` |
| Treat associations as component coverage | `acceptance/components.go:ComponentCoverage`, `mockups/import_links.go:importLinks` |
| Determine which changes invalidate checks | `mockups/ui_drawing.go:invalidateDependents`, `board/import_freshness.go:scopeLeadComponents`, `architecture/import_components.go:independentCapture,unaffectedUI` |
| Divide work and infer required evidence | `board/import_execution.go:checkImportStage`, `board/import_observations.go:requiresClick`, `mockups/review_observations.go:previewOutcome`, `workflow/shipped/repository-import.json:182,198,206` |
| Keep permissions and publish progress | `mockups/ui_inventory.go:uiScope`, `mockups/ui_drawing.go:uiPlan:323–388`, `mockups/ui_progress.go:DrawingProgress` |

## Shared contract, runner and client

**Confirmed live in source.** The link contract at `src/contracts/proto/lgtm/link/v1/serve.proto:HttpExchange,UiPageScript,PrepareDesign,CommitDesign,JoinDesignRoom` has existing examples of byte transfers, staged writes and synchronization. The capture entry points are in `tools.proto:UiItem,CaptureUiPageRequest,UiInstanceNode` in the same directory. Use `src/contracts/package.json` for generation and checks.

The runner's `src/runner/internal/designsession/manager.go:Manager.Call` serializes calls on a checkout file and discards stale processes. Its argument limit and requirement for a nonempty file preclude blindly routing imports through that operation. `install.go:Open` uses a restricted Node.js worker. `src/runner/internal/serve/design.go:designProposals.stage` holds proposals. `src/runner/internal/serve/ui_capture.go:uiExchange.Exchange` handles preview capture and pixel comparison. `src/runner/internal/agents/tools.go:1285,1395–1403` exposes selector lists and manual orchestration. `src/client/ui/src/screens/import-center/plan.tsx:Plan,Review,workOf` presents existing work and reviews.

## Discovery and preparation scout

**Confirmed live at `6ff0f5518`**

| Runner operation | Runner | Source anchors |
|---|---|---|
| Repository discovery and architecture analysis | Yes | `src/runner/internal/checkout/studio_import.go:scanRepository:438`, `src/runner/internal/architecture/jobs.go:Probe:137` |
| Discovery assignments and product scope | No | `src/server/internal/teams/roles/discovery_prompt.go:DiscoveryParts:10`, `src/server/internal/teams/discovery.go:prepareDiscovery:24`, `src/server/internal/requests/import_inventory.go:readExtrasCells:84` |
| Read test definitions and execute tests | Yes | `src/runner/internal/checkout/studio_import.go:ImportTestDefinition:103`, `src/runner/internal/link/commands.go:runTestCommand:814` |
| Select suites and promote settings | No | `src/server/internal/testruns/import_suites.go:SelectedSuites:17`, `src/server/internal/testruns/import_candidate.go:StageImport:20,CheckImportSettings:80,mergeImportSuites:130,PromoteImport:197` |
| Generate repository guide deterministically | No | `src/server/internal/teams/roles/discovery_prompt.go:DiscoveryPrompt:27` |
| Verify guide and commit setup | Yes | `src/runner/internal/checkout/import_memory.go:verifyMemory:73`, `src/runner/internal/checkout/studio_import.go:CommitSetup:186` |
| Choose setup contents and delivery readiness | No | `src/server/internal/mockups/import.go:CheckImport:23`, `src/server/internal/projects/import.go:PublishImport:39` |
| Apply local delivery and push branch | Yes | `src/runner/internal/checkout/local_import.go:advanceLocalImport:14`, `src/runner/internal/link/commands.go:pushBranch:477` |

## Release and recovery scout

**Confirmed live at `6ff0f5518`.** Installation-wide import admission pause — **No**. Atomic installation-wide drain check — **No**. Per-repository checks — **Yes**.

| Lifecycle | Source anchors |
|---|---|
| Active, complete, partial, needs refresh | `src/contracts/proto/lgtm/v1/projects.proto:ImportStatus:847` |
| Admission and resumable imports | `projects/direct_import.go:StartImport:25`, `checkouts/import.go:repositorySetup:148`, `board/import_status.go:ResumeImport:199,AcceptImportStart:247` |
| Queued and paused | `workflow/shipped/repository-import.json:161,210`, `mockups/ui_list.go:UIListPending:26,ContinueUILists:242` |
| Publish, merge and local delivery | `projects/import.go:PublishImport:39`, `board/import_status.go:inspectImportEnd:109–132`, `board/import.go:ImportMergeFetched:386` |
| Recovery | `board/import_recovery.go:ImportWorkerRecovery:95`, `board/import_continue.go:ContinueImport:53` |
| Stop and completion | `board/import_end.go:EndImport:21,FinishPendingImport:117`, `board/import_status.go:FinishImport:74,saveSession:186` |

Server anchors relative to `src/server/internal/`.

**Tests** — `app/import_whole_test.go:TestImportEndsBeforeItsWork:430`, `projects/merge_delivery_test.go:TestDirectImportDeliveryAutomatic:34`, `agents/import_instructions_test.go:TestImportWorkerStartsAndResumes:116`.

## Review scout

**Confirmed live at `6ff0f5518`** — anchors relative to `src/server/internal/`.

| Existing behavior | Answer | Anchors |
|---|---|---|
| Per-task reviews | Yes | `board/reviews.go:addReviewTask:159`, `board/task_runs.go:namesReviewedCommit:40` |
| Independent review per team deliverable | Yes | `board/import_review.go:prepareImportReview:37,ImportReview.Bind:329,ApplyImportReview:343`, `reviews/import.go:RecordImportRound:18` |
| Single independent review of the whole import | No | `board/import_freshness.go:staleImport:477`, `board/import_continue.go:ContinueImport:120` |
| Verify recorded test evidence | Yes | `board/import_evidence.go:validateImportRecords:234–252`, `testruns/import_candidate.go:CheckImportSettings:80` |
| Reuse unchanged browser evidence | Yes | `board/import_reuse.go:savePreviewPass:80,previousPreviewPass:185` |
| Invalidate changed review scope | Yes | `board/import_review.go:ApplyImportReview:393`, `board/import_freshness.go:snapshotWithEvidence:64,reopenImportReview:558` |
| Bind shared drawing bytes to the team review digest | No | `board/import_freshness.go:snapshotWithEvidence:97–111,staleImport:537` |

**Tests** — `TestSQLiteImportTaskReviewsThroughVerification`, `TestImportNeedsIndependentReviewAndDelivery`, `TestImportVerdictRejectsMissingEvidence`, `TestImportReviewAndPermissionSelectSameSubmission`, `TestRefreshOfLeadComponentKeepsIndependentReview`, `TestImportBaselineIsPrivateAndPinned`.

## Existing drawing scout

**Confirmed live at `6ff0f5518`.** Fresh and targeted imports are distinct — **yes**. A saved setup blocks a fresh direct import. Existing drawing layers can be replaced on recapture — **yes**. Protection without a recorded node or pending snapshot — **no**.

- `src/server/internal/checkouts/entry.go:directSetup:55–73`
- `src/server/internal/board/import_refresh.go:releaseInterface:30`
- `src/server/internal/mockups/ui_drawing.go:sharedUIPath:193–217`
- `src/server/internal/mockups/ui_inventory.go:saveUIItems:717–733`
- `deploy/openpencil-tools/ui-spec.mjs:importedRoot:219–229`
- `deploy/openpencil-tools/ui-import.mjs:edit:331–343,446–471`

**Tests**

- `src/server/internal/mockups/ui_room_test.go:TestCaptureOverLiveEdit:98`
- `src/server/internal/mockups/ui_names_test.go:TestSQLiteDrawingNamesSurviveRecapture:63`
- `deploy/openpencil-tools/ui-verify.mjs:verifyImport:209–212,463–500`

## Reset scout

**Confirmed live at `6ff0f5518`.**

- Project-scoped retirement — **yes**. `src/server/internal/projects/project_settings.go:archiveProject:200,deleteProject:541,releaseImport:804`
- Complete reset isolated from user files and unrelated projects — **no**. `src/server/internal/projects/migrations/0025_repository_imports.sql:repository_imports:1`, `src/server/internal/mockups/migrations/0002_ui_import.sql:ui_items:3`, `src/server/internal/mockups/migrations/0001_mockups.sql:mockup_revisions:1,design_file_revisions:57`
- Import output paths prove exclusive ownership — **no**. `src/contracts/importpaths/delivery.go:DefaultDrawing:9,Setup:10,deliveryFolders:14,deliveryFiles:15,Deliverable:18`
- Fresh import over saved setup — **no**. `src/server/internal/checkouts/entry.go:directSetup:55–73`
- Branch protection — **yes**. `src/runner/internal/checkout/local_import.go:advanceLocalImport:14,ImportHistory:68`, `src/runner/internal/checkout/local_import_test.go:TestLocalImportChecksTheEntireHistory:89,TestLocalImportRedeliveryAfterAnotherBaseChange:130`, `src/runner/internal/checkout/import_result_test.go:TestReadVerifiedImportWithoutSwitchingBranches:138`

## Candidate scout

**Confirmed live.** Exact integrated candidate reviewed before delivery — **no**. `src/server/internal/board/import.go:checkDelivery:433–444`

Implicit setup commit after review — **yes**. `src/server/internal/mockups/import.go:CheckImport:158–221`, `src/runner/internal/checkout/studio_import.go:CommitSetup:186–365`

Asset comparison and verified tip — **yes**. `src/server/internal/mockups/import.go:checkImportObjects:292,CheckImport:234–269`

Automatic local and GitHub delivery — **yes**. `src/server/internal/board/import.go:checkDelivery:455–488,498–524`

Destination and commit guards — **yes**. `src/server/internal/projects/merge_delivery.go:verifiedImport:134,matchesImport:147`, `src/runner/internal/checkout/local_import.go:advanceLocalImport:14`, `src/runner/internal/publish/import.go:pushVerifiedImport:17`

## The selective drawing investigation

The [measurements and reproduction instructions](memory.md) cover the installed editor, a read-only prototype and the investigator’s isolated writes. The read and synthetic write experiments were rerun with the packaged editor. The proposed implementation starts from `4c98ad6e9` with the planning commit `d629bf943`.

Additional anchors checked on 2027-01-01 include `src/runner/internal/checkout/studio_import.go:SetupAt,ImportTestDefinition`, `src/runner/internal/testrun/tools_scan.go:ScanTools` and `src/runner/internal/checkout/local_import_test.go:TestLocalImportDelivery,TestLocalImportRedeliveryAfterAnotherBaseChange`. The capture entry is `tools/ui-capture/studio.mjs:capture`. The existing Import center uses `src/client/ui/src/screens/import-center/plan.tsx:Plan,Review` and `progress.tsx`. Extend the existing `src/client/ui/e2e/import-progress.spec.ts` and `import-center-connected.spec.ts` checks.

The investigation identified two separate sources of canvas expansion. Studio selects component user canvases in `deploy/openpencil-tools/ui-pages.mjs:45–51`. The pinned exporter also loads user canvases before encoding derived properties. The [source anchors and failure tests](memory.md) describe why changing just the first path would be insufficient.
