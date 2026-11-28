# Sources and verification for the sprint 5 Projects plan

## Assignment and designs read

The bounded assignment supplies the scope, nonce and output paths. The common planner file supplies the order of work, test-first requirements and plan format. The sprint 5 server plans are being drawn up concurrently. This plan takes their interfaces from the folded contract and records its requests in the result.

| Source | Evidence used |
|---|---|
| [Repository instructions](../../../AGENTS.md) and [rewrite epic](../../epics/go-rewrite/epic.md) | Projects belongs to the Go server. The epic row for this plan is `planned`. Changing it to `linked` belongs to the orchestrator. |
| [Foundation design](../../../docs/specs/2026-11-25-go-rewrite-foundation-design.md) and [issues 1632–1635](../../../docs/issues.md#1632-what-the-design-of-the-go-rewrite-leaves-open) | Read the foundation design in full. The shared store, watch, command, ownership and test rules apply. The link trust boundary and paired test layouts stay with their respective parts. Use low and medium sizes. |
| [Running-agent design](../../../docs/specs/2026-11-27-running-an-agent-design.md) | Read the shared rules, Sprint 4 precedent and Sprint 5 in full. The 2026-11-28 additions pin durable cleanup, the fresh inventory report and local history-failure placement. The approved checks are A1–A22. |
| [History design](../../../docs/specs/2026-11-28-server-authority-on-history-design.md) | Read in full. The admitted mark and known stored outcome govern recovery, and H1–H13 specify the paired and website proofs. |
| [Contract plan](../go-s5-contract/plan.md) and [fold result](../../../.foundry/go-rewrite/results/fold-go-s5-contract-r1.md) | Read both in full. The plan is `done`. The fold fixes the checkout choice, fixed replies, Go seams, read cap, operation cutoff, first-commit evidence and removal refresh. |
| [Build phase 4](../../../docs/specs/2026-11-05-build-loop-design.md#4-build) and [floorplan](../../../floorplan/plan.json) | Tests get a red assertion before implementation and are frozen for the build. The floorplan identifies Projects as a server part. Existing files on the branch are the implementation anchors. |
| [Sprint 4 Projects plan](../go-s4-server-projects/plan.md), [its review](../go-s4-server-projects/attack/round-1-findings.md), [Sprint 4 Link review](../go-s4-server-link/attack/round-1-findings.md) and [History Server plan and review](../go-hist-server/plan.md) | The review precedents require the real routed hooks, bounded feed references, stored receipt pairing and the actual outcome on a staged command. The older unanswered checkout choice is resolved in the folded sprint 5 contract. |
| [Running-agent logic review](../../designs/running-an-agent/round-3-logic.md#for-the-plans) and [fit review](../../designs/running-an-agent/round-3-fit.md#for-the-plans) | The final implementation handoffs call for lost create reply, rollback after the lead and goal, a real unborn checkout, authenticated route registration and byte-boundary fixtures. Final A numbers come from the approved design. |

## Code read on sprint-0

`git rev-parse --short sprint-0` returned `756ad5e0`. Source reads used that branch. The worktree already contained unrelated edits, and sibling workers added their own files during the assignment.

| Existing path and symbol | What it establishes by reading |
|---|---|
| `src/server/internal/projects/migrate.go`, `Migrations`, and `src/server/internal/projects/migrations/0001_projects.sql`, `repositories`, `repository_folders` and `folder_operations`. | The package embeds its numbered source migrations. Machine and canonical path lookup is protected by the existing machine lock. The full path can exceed a PostgreSQL index entry, so the new selection index uses identifiers only. The existing first commit lives in the repository row. The fold adds a checkout baseline. |
| `src/server/internal/projects/service.go`, `Service`, `NewService` and `CommandLink`, and `operations.go`, `runFolderOperation`, `folderRequest.receipt`, `startFolderOperation`, `waitFolderOperation`. | Existing construction can stay usable. The folder operation records a receipt pointer and command in one write. The 20-second expiry, 25-second wait and outside-transaction reads can be reused. |
| `src/server/internal/projects/reports.go`, `ApplyFolderSeen`, `SettleCommand`, `attachRepository` and `translateFolderFacts`, and `repositories.go`, `loadRepository` and `repositoryRefreshKey`. | The report validates before attaching. The actual attachment queries by machine and resolved path. The old settlement has a History no-answer mapping. An already saved path returns the saved identities. |
| `src/server/internal/projects/retire.go`, `stampTerminalOperations`, `retireOperation`, and `src/server/internal/store/receipts.go`, `WriteOnce`, `WriteOnceRetained`, `RetireReceipt` and `validReceiptKey`. | An ordinary receipt bypasses the callback. A held receipt replays and retires with the operation under the receipt lock. An empty ordinary key bypasses the receipt. Creation needs immediate first-terminal retention to make the late-report boundary precise. |
| `src/server/internal/projects/removal.go`, `Service.RemoveMachine` and `deleteOrphanRepositories`. | Removal already sorts repository locks and deletes orphan memberships. Its current orphan query has no project to check. The repository refresh key currently appears above the per-write reference threshold. |
| `src/server/internal/projects/watch.go`, `Service.WatchRepositories` and `watchError`, and `src/server/internal/watch/watch.go`, `Source` and `Serve`. | The snapshot, saved loader, session check, stream deadlines and lag mapping give the project watch its implementation pattern. The shared source’s explicit refresh property is a composition prerequisite. It replaces the special case in `loadRepository`. |
| `src/server/internal/link/parts.go`, `PartHooks`, `Settlement` and `State.RegisterPart`, and `src/server/internal/link/outbox.go`, `State.EnqueueCommand`. | The app registers typed routed callbacks. Each receives the transaction of the locked machine. The command call returns the stored identifier. |
| `src/server/internal/link/inbox.go`, `State.ApplyEvent`, `State.applyReport` and `settleCoveredResults`, and `src/server/internal/link/presence.go`, `State.BecomeCurrent`, `State.Presence` and `State.Forget`. | Applying a report, acknowledging the mark and settling covered commands share a write. Admission clears connection facts flags. A replayed valid Facts can set the existing generic flag. Removal invokes callbacks after settling pending commands. |
| `src/server/internal/machines/store.go`, `Registry.Lock`, `Registry.ApplyFacts` and `Machine.Facts`, and `src/server/internal/machines/link.go`, `Presence`. | Machines already stores the applied facts payload. Its explicit projection needs to preserve the new root field. The current presence signal combines recorded stream state and held liveness. |
| `src/server/internal/api/server.go`, `NewHandler`, `webProcedures` and `projectReadMaxBytes`, and `src/server/internal/api/session_check.go`, `SessionVerifier` and `router.sessionGate`. | The current route guard authenticates before Connect reads the body. The existing Projects group uses a shared lower read cap. Composition needs a procedure-specific override and the established malformed-stream redaction. |
| `src/server/internal/app/projects_hooks.go`, `registerProjectHooks`, and `src/server/internal/app/projects_test.go`, `testProjectAppAttachmentAndRemoval` and `testProjectAppQueuedSave`. | Existing app code wires the folder report, settlement and cleanup. Two app tests expect individual small-removal references. Their end-state assertions can move to replacement snapshots while preserving queued-save behavior. |
| `src/client/internal/config/config.go`, `LoadSettings`, and `src/frontend/src/actions.ts`, the sample project creation's lead record. | Client settings accept an agent limit from 1 to 64. The sample calls its lead Project lead. These are evidence for the assumptions, and the build edits neither file. |

## New file anchors and test fixtures

| New target in `src/server/internal/projects/` | Neighboring pattern |
|---|---|
| `migrations/0002_sprint_five.sql` and `sprint_five_schema_test.go`. | `migrations/0001_projects.sql` at `repository_folders` and `folder_operations`. `migrate_test.go` at `TestProjectMigration` and `TestProjectStorageConstraints`. |
| `create_project.go` and `create_project_test.go`. | `operations.go` at `runFolderOperation` and `startFolderOperation`. `operations_test.go` at `newOperationFixture`, `TestProjectOperationAtomicStart` and `TestProjectOperationReplayAfterRestart`. `src/server/internal/store/storetest/observe.go` provides `WaitOnRow`. `src/server/internal/store/receipts_test.go` at `TestWriteOnceAfterLostCommitReply` supplies the commit acknowledgement fixture pattern. |
| `lead_lifecycle.go` and `lead_lifecycle_test.go`. | `reports.go` at `ApplyFolderSeen` and `repositories.go` at `loadRepository`. `reports_test.go` at `TestProjectReportRollback`. |
| `create_repository.go` and `create_repository_test.go`. | `operations.go` at `folderRequest.receipt`, `runFolderOperation` and `waitFolderOperation`. `operations_test.go` at `TestProjectOperationDeadlineAndDisconnect`. |
| `repository_reports.go`, `repository_settlement.go` and `repository_reports_test.go`. | `reports.go` at `Service.ApplyFolderSeen`, `Service.SettleCommand` and `Service.attachRepository`. `reports_test.go` at `newReportFixture` and `TestProjectFolderSettlement`. |
| `repository_history.go` and `repository_history_test.go`. | The item 5 settlement file supplies the callback. `retire.go` has `stampTerminalOperations` and `retireOperation`. `retire_test.go` has `TestProjectReplayRetirementRace`. |
| `sprint_five_removal_test.go`. | `removal_test.go` at `TestProjectMachineRemoval`, `TestProjectConcurrentOrphanRemoval` and `TestProjectAttachAgainstRemoval`. `removal_review_test.go` covers cleanup without pending commands. |
| `project_watch.go` and `project_watch_test.go`. | `watch.go` at `Service.WatchRepositories` and `watchError`. `watch_test.go` at `TestProjectWatchSnapshotAndChanges` and `TestProjectWatchSessionExpiry`. `watch_changes_test.go` at `TestProjectWatchExplicitRefresh`. |

The relevant fixture is a real PostgreSQL schema created through `src/server/internal/store/storetest/postgres.go` and its `NewDatabase`. A scripted signed peer uses `src/server/internal/link/machinetest/machine.go`. The owner-assigned sandbox cannot start a real client under its shared filesystem root, so the paired package and installed checks run on the host. The fold specifies the scripted host tests. The owner’s deployed journey remains separate.

## Code and handoffs checked for the round 1 fold

The fold checked the four review reports against the frozen plan, the two governing Sprint 5 designs and source read at commit `703c282e`. It read the requests in the six first-round planner results and the folded contract result. The [register](attack/round-1-findings.md) gives disposition evidence and the answer to each incoming Projects request.

| Source | Fold evidence |
|---|---|
| `src/server/internal/projects/repositories.go`, `repositoryMatchesFolder` and `loadRepository`, and `repositories_test.go`, the equal-origin attachment case. | Origin matching can attach another checkout with a different first commit. The old repository loader recognizes `refresh` before its query. Move that recognition to shared Watch with a live-stream test. |
| `src/server/internal/projects/reports.go`, `attachRepository`, `ApplyFolderSeen` and `SettleCommand`. | The existing attachment reuses a matching machine and path. The older report can write a refusal before its operation-kind switch, and settlement currently lacks that filter. |
| `src/server/internal/projects/retire.go`, `stampTerminalOperations`, `retirementCandidates` and `retireOperation`. | The sweep already covers all terminal states. The report samples its own eligibility after locking. The sweep retires the held receipt with the operation. |
| `src/server/internal/projects/removal.go`, `Service.RemoveMachine` and `deleteOrphanRepositories`. | The existing removal only closes open operations and conditionally emits individual references. The fold tests late evidence against the revised machine removal. |
| `src/server/internal/app/projects_test.go`, `TestProjectStartupAndFixedRefusals`, `(*projectApp).requireMigration`, `testProjectAppAttachmentAndRemoval` and `testProjectAppQueuedSave`. | Composition owns the two ledger assertions and the two normal-startup watch expectations. Keep the queued save before the abort. |
| `src/server/internal/app/start.go`, `Start` and `StartWithLinkSeams`, `src/server/servertest/server.go`, `Start`, and `src/server/internal/link/migrations/0002_link_commands.sql`, `link_commands.id`. | Startup constructs Projects internally. The disposable trigger checks `agents.start_id` and `thread_items` from the Agents plan and the existing outbox identifier without a production injection interface. |
| `src/server/internal/api/session_decode.go`, `redactingProjectService`, and `src/server/internal/watch/watch.go`, `readChange`. | Composition must add the new stream to protected malformed decoding. The fold places shared refresh after authorization and before record loading. |
| `src/server/internal/machines/store.go`, `Registry.Lock`, and `src/server/internal/store/storetest/observe.go`, `WaitOnRow`. | The machine lock is a row lock. The test fixture can compare the waiting and blocking backend process identifiers. |

## Tier M self-check on 2026-11-28

| Probe | Observation |
|---|---|
| 1. Decisions. | All 24 rows have rationale and date, and each unanswered row names its assumption. The scope comes from the dated designs and the bounded assignment. Decision 20 lists the two release cases and their exclusions. |
| 2. Acceptance. | The workstream criteria identify tests. Each of eight items names the files, red assertions, expected observations and a mutation. Composition has separately named tests on normal startup. |
| 3. Design artifact. | The package adds server behavior and gives its governing sections. The Website plan owns screen changes. |
| 4. Traceability. | The source universe names both review handoffs, the fold rulings and design sources. The three workstreams map every A and H check to local or full proof. |
| 5. Risk register. | Each workstream records a risk, severity and mitigation. The ordering and authorization changes have named mutations. |
| 6. Verification story. | One rollout leads into four named database gates and the scripted host checks. Every database gate asks for an individual pass, no skips and exit zero. The adapter preflight and deployed owner check are separate. |
| 7. Adversarial review. | The register matches all 28 identifiers from the four reports and scores 17 groups. Decisions 16–24 record the changes and owner follow-up. This bounded fold leaves status `attack`. |
| 8. Anchors. | The new files have neighboring patterns. Live source checks found `attachRepository`, `WaitOnRow`, `TestWriteOnceAfterLostCommitReply`, `ProjectService` routing and the app migration and watch fixtures. |
| 9. Guardrails. | The guardrail table cites the repository rules, the foundation, the build loop, the assignment and the compatibility decision. Only the plan, decision log, scouting record, findings register and result are in the write scope. |
| 10. Execution sizing. | Eight medium backend items use one scope. The scope check returned `ok: server/backend`. The budget is 23 launches from one vendor with 17 remaining. Actual allowance is an orchestrator dispatch input. |
| Format and linkage. | The frontmatter, divider and folds retain the template order. A and H rows total 35. The epic is active and row 24 is still planned. The task reserves the linkage edit for the orchestrator. |

The private-data check and diff whitespace check apply to this documentation fold. The shell syntax check covers the two named gate scripts. The Go tests remain build acceptance work.

## Cross-plan alignment on 2026-11-28

| Source | Evidence |
|---|---|
| [Seam report](../../epics/go-rewrite/sprint-5-seams.md), disagreements 1, 7 and 11 and the shared build order. | The plan keeps the existing constructor and adds one lifecycle setter. Both Projects watches replace their snapshots on bounded publication. The normal startup proofs travel with the joint cutover. |
| `src/server/internal/projects/service.go`, `CommandLink` and `NewService`, and `src/server/internal/app/projects_hooks.go`, `link.CommandLookAtFolder`. | The command dependency already exists. The Look registration currently adapts the Link settlement to `SettleCommand`. The combined planned handler keeps that dispatch in Projects. |
| `src/server/internal/projects/reports.go`, `attachRepository`, and `src/server/internal/store/feed.go`, `Tx.RecordOnce`. | Attachment records the ordinary repository save here. Store already deduplicates identical feed references within a write. The planned Link context read selects the shared marker without changing the attachment. |
| `src/server/internal/watch/watch.go`, `Source` and `readChange`, and [Link item 7](../go-s5-server-link/plan.md). | The shared reader supplies the existing lag path. The planned `watch.Source.RefreshKey` uses it for both Projects topics. `TestServerLinkRevisionThreeFeedBudget` in the planned `src/server/servertest/link_v3_test.go` supplies the assembled threshold. |
| `src/server/internal/app/projects_test.go`, `TestProjectStartupAndFixedRefusals` and `(*projectApp).requireMigration`, and `src/server/internal/store/storetest/observe.go`, `WaitOnRow`. | The startup assertions and lock witness are available for the existing plan gates. Composition owns the application changes. |
| [Epic](../../epics/go-rewrite/epic.md), Plans row 24, and [Stack scope](../../scopes/stack/infra/scope.json). | Confirmed live in this checkout, the plan row is linked and the Stack launch scope already includes `src/linktest/**`. Both scope checks pass. |

The tier M self-check covers the 27 decisions, eight medium items, three workstreams and 35 design checks. The earlier review dispositions remain in the findings register. The private-data check, diff whitespace check and syntax checks of the two existing gate scripts pass. The planned `checks-s5.sh` and the PostgreSQL, scripted and owner observations belong to the build.
