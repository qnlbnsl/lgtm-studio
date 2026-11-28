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
| `src/server/internal/projects/migrate.go`, `Migrations`, and `src/server/internal/projects/migrations/0001_projects.sql`, `repositories`, `repository_folders` and `folder_operations`. | The package embeds its numbered source migrations. Machine and canonical path lookup is protected by the existing machine lock. The full path can exceed a PostgreSQL index entry, so the new selection index uses identifiers only. The current first commit lives in the repository row. |
| `src/server/internal/projects/service.go`, `Service`, `NewService` and `CommandLink`, and `operations.go`, `runFolderOperation`, `folderRequest.receipt`, `startFolderOperation`, `waitFolderOperation`. | Existing construction can stay usable. The folder operation records a receipt pointer and command in one write. The 20-second expiry, 25-second wait and outside-transaction reads can be reused. |
| `src/server/internal/projects/reports.go`, `ApplyFolderSeen`, `SettleCommand`, `attachRepository` and `translateFolderFacts`, and `repositories.go`, `loadRepository` and `repositoryRefreshKey`. | The report validates before attaching. The actual attachment queries by machine and resolved path. The old settlement has a History no-answer mapping. An already saved path returns the saved identities. |
| `src/server/internal/projects/retire.go`, `stampTerminalOperations`, `retireOperation`, and `src/server/internal/store/receipts.go`, `WriteOnce`, `WriteOnceRetained`, `RetireReceipt` and `validReceiptKey`. | An ordinary receipt bypasses the callback. A held receipt replays and retires with the operation under the receipt lock. An empty ordinary key bypasses the receipt. Creation needs immediate first-terminal retention to make the late-report boundary precise. |
| `src/server/internal/projects/removal.go`, `Service.RemoveMachine` and `deleteOrphanRepositories`. | Removal already sorts repository locks and deletes orphan memberships. Its current orphan query has no project to check. The repository refresh key currently appears above the per-write reference threshold. |
| `src/server/internal/projects/watch.go`, `Service.WatchRepositories` and `watchError`, and `src/server/internal/watch/watch.go`, `Source` and `Serve`. | The snapshot, saved loader, session check, stream deadlines and lag mapping give the project watch its implementation pattern. The shared source's explicit refresh property is a composition prerequisite. |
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
| `create_project.go` and `create_project_test.go`. | `operations.go` at `runFolderOperation` and `startFolderOperation`. `operations_test.go` at `newOperationFixture`, `TestProjectOperationAtomicStart` and `TestProjectOperationReplayAfterRestart`. `src/server/internal/store/storetest/gate.go` provides `WaitForBlock`. |
| `lead_lifecycle.go` and `lead_lifecycle_test.go`. | `reports.go` at `ApplyFolderSeen` and `repositories.go` at `loadRepository`. `reports_test.go` at `TestProjectReportRollback`. |
| `create_repository.go` and `create_repository_test.go`. | `operations.go` at `folderRequest.receipt`, `runFolderOperation` and `waitFolderOperation`. `operations_test.go` at `TestProjectOperationDeadlineAndDisconnect`. |
| `repository_reports.go` and `repository_reports_test.go`. | `reports.go` at `Service.ApplyFolderSeen`, `Service.SettleCommand` and `Service.attachRepository`. `reports_test.go` at `newReportFixture` and `TestProjectFolderSettlement`. `retire.go` at `retireOperation`. `retire_test.go` at `TestProjectReplayRetirementRace`. |
| `sprint_five_removal_test.go`. | `removal_test.go` at `TestProjectMachineRemoval`, `TestProjectConcurrentOrphanRemoval` and `TestProjectAttachAgainstRemoval`. `removal_review_test.go` covers cleanup without pending commands. |
| `project_watch.go`, `project_watch_test.go` and `create_project_http_test.go`. | `watch.go` at `Service.WatchRepositories` and `watchError`. `watch_test.go` at `TestProjectWatchSnapshotAndChanges` and `TestProjectWatchSessionExpiry`. `src/server/internal/api/projects_test.go` at `TestProjectRouterReadLimit`. `src/server/servertest/server.go` at `Start`. |

The relevant fixture is a real PostgreSQL schema created through `src/server/internal/store/storetest/postgres.go` and its `NewDatabase`. A scripted signed peer can use `src/server/internal/link/machinetest/machine.go`. The owner-assigned sandbox cannot start a real client under its shared filesystem root, so the paired package and installed checks run on the host. The current task writes the tests' specifications. Implementation and runtime evidence follow in the build.

## Tier M self-check on 2026-11-28

| Probe | Observation |
|---|---|
| 1. Decisions. | The fifteen rows have a date, rationale and one chosen option. Each unanswered row records an assumption. Scope rows name the approved design or the bounded assignment. The two authorized release cases and their exclusions are explicit. |
| 2. Acceptance. | Each Done when row names one or more tests. Each of the seven units names its initial assertion and at least one mutation for the build. |
| 3. Design artifact. | The package changes server behavior. Every workstream links its behavior to the design and leaves screens to the Website plan. |
| 4. Traceability. | The named universe maps the assigned design sections, both review handoffs, the foundation rules, the frozen contract and all 35 A and H checks. The matrix names the stack proof for each row. |
| 5. Risk register. | Each of the three workstreams has severity and mitigation entries. The risky work items name independently verifiable mutations. |
| 6. Verification story. | The plan has one rollout sequence. Its three Verify blocks name PostgreSQL tests, where they run and which proofs require a real client or device. |
| 7. Adversarial review. | The Attack log has a pending round. The bounded assignment gives this round and the findings register to the orchestrator. The planner self-check ends at status `attack`. |
| 8. Anchors. | Each task row resolves to a source symbol or new target and neighboring pattern above. `git grep` on `sprint-0` confirmed, among others, `runFolderOperation`, `attachRepository`, `deleteOrphanRepositories` and `TestProjectRouterReadLimit`. |
| 9. Guardrails. | The guardrail table names the actual repository and foundation rules, the epic boundary and the build loop. |
| 10. Execution sizing. | All seven units are medium backend units with a reason and one scope. The scope check returned `ok: server/backend`. The load is twenty launches from one vendor, with nineteen still to be scheduled. The current allowance is an orchestrator dispatch input. |
| Format and linkage. | The shape probe tracked fifteen decisions, seven units, three workstreams and 35 check rows. The frontmatter and owner-first folds match the template. All local references in the three planning files resolve. The existing epic row is `planned` and the epic is `active`. The bounded task assigns its linkage update to the orchestrator. |

The repository private-data checker exited zero on tracked files. The same checker was also run with the three untracked planning files supplied to its file-list input. It exited zero without staging them. A separate review checked repository-relative paths, acronym expansions, dated decisions, headings and punctuation.
