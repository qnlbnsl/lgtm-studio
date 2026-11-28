# Evidence for the Sprint 5 server-link plan

On 2026-11-28, `git rev-parse --short sprint-0` returned `756ad5e0`. The code anchors below come from that branch. The earlier server, client and website history builds named in the assignment were verified by their commit subjects. The working tree also had unrelated work in progress.

## Planning sources

| Source | Relevant evidence |
|---|---|
| [Bounded assignment](../../../.foundry/go-rewrite/tasks/plan-go-s5-server-link.md), [common planner rules](../../../.foundry/go-rewrite/common-planner.md), and [repository instructions](../../../AGENTS.md). | The plan and result are the authorized files. The build owns only Link and Server Test. The orchestrator owns sibling plan reconciliation, the review round and landing. |
| [Foundation design](../../../docs/specs/2026-11-25-go-rewrite-foundation-design.md), read in full. | The numbered decisions and rules establish the parts, machine proof, transaction boundaries, feed, module and test database. The later designs supersede the earlier history and compatibility statements. |
| [Running-agent design](../../../docs/specs/2026-11-27-running-an-agent-design.md), read in full. | The shared rules establish the four identifiers, clocks, ordering and size budgets. The Sprint 5 section gives the action and report tables, held-start cutoff, sender obligations, pending owner choices and A1–A22. |
| [History design](../../../docs/specs/2026-11-28-server-authority-on-history-design.md), read in full. | Admission compares ranges in the machine write. Both history repairs preserve known results. A reset fails lost handed-over work once. H1–H13 include the retained prefix, lost Welcome and the first frame. |
| [Sprint 5 contract plan](../go-s5-contract/plan.md) and [fold result](../../../.foundry/go-rewrite/results/fold-go-s5-contract-r1.md), read in full. | The names tables and Server Link requests fix the scope and wire names. The fold distinguishes the ledger outcome from the effects of missing start and turn evidence. The generated revision 3 code follows the contract build. |
| [Rewrite epic](../../epics/go-rewrite/epic.md) and [build loop](../../../docs/specs/2026-11-05-build-loop-design.md). | Epic row 23 assigns the plan and remains planned in this checkout. Phase 4 requires assertion-red tests, frozen fixtures, one writer per file set and failing temporary mutations. |
| [Issue list](../../../docs/issues.md), issues 1632–1635, 1701, 1702 point 1, 1714 and 1718, and [floorplan](../../../floorplan/plan.json) at the Link and service nodes. | The fixture packages bridge the internal import boundaries. The contract enforces both outer sizes. History and checkout hardening are already recorded. |
| [Sprint 4 server-link plan](../go-s4-server-link/plan.md), [history server plan](../go-hist-server/plan.md) and [history review register](../go-hist-server/attack/round-1-findings.md). | Keep independent run readiness, the sticky handoff and shared send budget, the combined raise and reset case, and the waiting folder result. Preserve the current regressions. |
| [Round 3 logic review](../../designs/running-an-agent/round-3-logic.md) and [round 3 fit review](../../designs/running-an-agent/round-3-fit.md), at For the plans. | The server owes occupied-permit replay, exact bytes, and a clear registration and fixture boundary. The paired, client, project and website checks have named owners in the plan. |
| World-class-plan skill, canonical template and self-check reference, and work-area sheet lines 86–115. | Tier M uses the full template with observed completion criteria, traceability, scope and sizing. The specific assignment stages the handoff before the review. |

## Code and fixture anchors

| Anchor | What the source shows |
|---|---|
| [Handshake](../../../src/server/internal/link/handshake.go:24), `LinkRevision`, `errLinkRevision`, `ServerProofText`, `MachineProofText` and the assignment of `Handle.reset`. | Revision 2 is current there. A signed Challenge precedes the mismatch response. A successful Proof precedes admission and Welcome. |
| [Admission tests](../../../src/server/internal/link/admission_v2_test.go:31), `TestRevisionTwoProofAndRunAdmission`, and [handshake tests](../../../src/server/internal/link/handshake_test.go:647), `TestHandshakeDecisionOrder`. | A literal fixture revision and the expected refusal sentence must move. The existing matrix pins malformed Proof precedence and the signed range rules. |
| [Presence](../../../src/server/internal/link/presence.go:59), `State.BecomeCurrent`, `checkCurrentStream`, `State.Disconnect`, `State.Forget` and [Handle](../../../src/server/internal/link/hub.go:28). | One admitting write replaces the current connection and resets the Facts and harness flags. The existing reset decision survives only on its stream handle. Removal settles pending work in the deleting write. |
| [Existing manifest](../../../src/server/internal/link/migrations/0003_link_revision_two.sql), `link_commands_action`, `link_commands_stage`, `link_connections` in migration 0001, and [loader](../../../src/server/internal/link/migrate.go:14), `Migrations`. | Numbered files are embedded by glob. Migration 0003 admits the four earlier actions and declares the current ledger checks. |
| [Historical migration test](../../../src/server/internal/link/migration_v2_test.go:23), `TestLinkRevisionTwoMigration` and `linkMigrationManifestThrough`, and [current presence test](../../../src/server/internal/link/presence_test.go:150), `TestBecomeCurrent`. | The historical test currently uses the full manifest for a version 3 expectation. The active test needs the new manifest version. The historical version 2 fixture can stay at the original files. |
| [Outbox](../../../src/server/internal/link/outbox.go:33), `State.EnqueueCommand`, `commandAction`, `commandWithinBudget`, `CommandGrace` and `CommandRetention`. | A caller-locked write validates an action, generates its identifier and expiry, stores the payload and records a coalesced wake. Only scan and restart dismiss earlier notices. |
| [Part routes](../../../src/server/internal/link/parts.go:29), `CommandKind`, `ReportKind`, `Settlement`, `PartHooks`, `RegisterPart` and `dispatchReport`. | One registration loads unique action and report keys and ordered lifecycle hooks. The supplied transaction can hold both Link and owner effects. |
| [Inbox](../../../src/server/internal/link/inbox.go:35), `State.applyEvent`, `State.applyReport`, `State.settleCoveredResults`, `validFolderFacts` and `validReportText`. | Current stream and mark are checked before dispatch. An eligible contiguous invalid report can be consumed. The same write updates the mark, settles covered results and promotes the run. |
| [Run boundary](../../../src/server/internal/link/admission.go:70), `classifyRun`, `runReady`, `State.promoteRun` and [history repair](../../../src/server/internal/link/history_admission.go:11), `State.reconcileHistory`. | Promotion covers the prefix. History raises first, checks the stage and predecessor, and resets only when needed. Reset selects the durable marker separately from the current dispatch bit. |
| [Result ledger](../../../src/server/internal/link/outbox_result.go:19), `State.AcceptResult`, `State.finishCommand`, `readCommandsToSettle` and [sweep](../../../src/server/internal/link/outbox_sweep.go:50), `State.SweepCommands`. | The first eligible result may stage. Its terminal hook sees the payload and outcome under lock. Sweep skips staged commands and keeps its own outcome. |
| [Claim cursor](../../../src/server/internal/link/outbox_claim.go:41), `commandCursor`, `State.claimNext`, `assignCommand`, and [send fence](../../../src/server/internal/link/outbox_send.go:136), `State.sendClaimed`. | Claim order is durable and assignments reset the dispatch bit. Send checks the stream under the machine lock. A possible handoff commits before the write to transport. |
| [Writer and reader](../../../src/server/internal/link/stream.go:28), `Service.serve`, `Service.dispatch` and `streamControls`, and [shared permits](../../../src/server/internal/link/outbox_send.go:18), `commandSlotLimit`. | One writer handles inbound work without a shared send permit during replay. It acknowledges committed marks. The transport and command claims have separate observable phases. |
| [Transport](../../../src/server/internal/transport/link_stream.go:23), `WithLinkStream`, [application route](../../../src/server/internal/api/server.go:37), `linkReadLimit`, and [raw Event decoder](../../../src/server/internal/api/link_decode.go), `linkOpenProto.Unmarshal` and `openEventWireSize`. | The current transport limits the wire body and the handler limits the decoded body. The application decoder tracks actual inner field lengths through a merge. |
| [Scripted machine](../../../src/server/internal/link/machinetest/machine.go:95), `linkRevision`, `errWelcome`, `Machine.Connect`, `Machine.handshake` and `wireProof`. | The test peer does its own signed check and leaves event numbers under caller control. |
| [Server fixture](../../../src/server/servertest/server.go:76), `Start`, `Server.Link`, `Server.Restart` and `Options.LinkSeams`, and [wiring fixture](../../../src/server/servertest/link_v2_test.go:56), `testFixtureLinkPoolRestart` and `testFixtureLinkEvents`. | The assembled server can restart on the same PostgreSQL. An observer and fixture seams expose phase boundaries. The active schema assertion in the wiring fixture is 3. |
| [Project composition](../../../src/server/internal/app/projects_hooks.go:12), `registerProjectHooks`, and [project operations](../../../src/server/internal/projects/operations.go:163), `startFolderOperation` and `EnqueueCommand`. | The existing folder route is already transactional and records the returned command identity with its operation. |
| [Machines registry](../../../src/server/internal/machines/store.go:245), `Registry.Lock`, `Registry.ApplyFacts`, `Registry.ApplyHarnesses` and `Registry.Touch`. | The lock is the serialization boundary. The current Facts writer rebuilds declared fields and needs the new root field from its owner. The inventory writer can run before the Agents scan callback. |
| [Store feed](../../../src/server/internal/store/feed.go:14), `MaxWriteChanges`, `Tx.RecordOnce` and `Store.Write`, and [receipt store](../../../src/server/internal/store/receipts.go:45), `Store.WriteOnce`. | A write has 256 available feed references. A hook can coalesce its wake. A matching receipt replay never runs the new writes. |
| [Disposable PostgreSQL fixture](../../../src/server/internal/store/storetest/postgres.go:24), `NewDatabase`, and [host wrapper](../../../deploy/test/with-postgres.sh). | Database probes skip when `LGTM_TEST_POSTGRES` is absent. The host wrapper provisions an isolated container and hands its setting to the command. |

## Neighboring patterns for new files

Paths in the first column are relative to `src/server/`.

| Target | Existing file and symbol |
|---|---|
| `internal/link/migrations/0004_link_revision_three.sql`, `internal/link/migration_v3_test.go`. | `internal/link/migrations/0003_link_revision_two.sql` at `link_commands_action`, and `migration_v2_test.go` at `linkMigrationManifestThrough`. |
| `internal/link/agent_actions.go`, `internal/link/sprint_five_actions_test.go`. | `internal/link/outbox.go` at `commandAction`, and `parts_test.go` at `TestPartEnqueueIsAtomicAndOrdered`. |
| `internal/link/agent_reports.go`, `internal/link/sprint_five_reports_test.go`. | `internal/link/inbox.go` at `State.applyReport`, `inbox_test.go` at `TestEffectAndMarkCommitTogether` and `folders_v2_test.go` at `TestFolderReportPrecedesSettlement`. |
| `internal/link/sprint_five_history_test.go`. | `internal/link/history_admission_test.go` at `TestAdmissionRaisesHistoryMark`, `history_handoff_test.go` at `TestCommandHandoffSurvivesReassignment`, and `settlement_joined_v2_test.go` at `TestStagedResultsSettleInReplayOrder`. |
| `internal/link/agent_readiness.go`, `internal/link/sprint_five_inventory_test.go`. | `internal/link/admission.go` at `runReady`, `presence.go` at `checkCurrentStream`, and `run_gate_test.go` at `TestReadyRunNoticeIsTransactional`. |
| `internal/link/sprint_five_delivery_test.go`. | `internal/link/run_gate_test.go` at `TestRunBarrierDoesNotUseCommandPermit`, `outbox_send_test.go` at `TestCommandSendRechecksBeforeWrite`, and `recovery_v2_test.go` at `TestResetWaitsForFirstClientFrame`. |
| `servertest/link_v3_test.go`. | `servertest/link_stream_test.go` at `TestLinkSeamsReachTheService`, `link_v2_test.go` at `testFixtureLinkPoolRestart`, and `internal/link/folders_v2_test.go` at `TestRevisionTwoEventBudgetsAndAcks`. |

## Fixture and integration notes

The active Link revision literals are in `handshake.go`, `machinetest/machine.go` and `admission_v2_test.go`. `TestHandshakeDecisionOrder` selects a dynamic unsupported revision. `TestBecomeCurrent` and `testFixtureLinkPoolRestart` read the active schema version. The historical migration and transport fixtures need their fixed revision or explicit manifest. Application stream and sweep tests outside the Link scope also pin revision or manifest numbers. The result assigns them to composition. The paired fixtures on the other side of the import boundary remain a Stack request.

The branch's `projects_hooks.go` registers a single folder report and settlement route. The plan keeps that path and asks composition to add the agent routing and repository creation routing before the first service worker. The branch has an existing `BeforeEventCommit` seam, so the plan needs no additional public fixture control.

## Tier M self-check

| Probe | Evidence |
|---|---|
| 1. Decisions and authority. | All fourteen decisions are closed or carry a stated unanswered assumption and rationale. Scope decisions use source and date under the repository's rule on owner quotations. The action and settlement tables enumerate the sets in scope. |
| 2. Observable acceptance. | Each done row has a test identifier. Each of the seven items defines first tests, a red assertion or missing observable behavior and independent mutations. Existing tests characterize the earlier rules. |
| 3. Design artifacts. | The workstreams change no screen or hierarchy. Their artifacts are the assigned designs and contract fold. |
| 4. Traceability. | The source universe is listed before its mapping. A1–A22 and H1–H13 each have a row, with the local proof and Stack boundary recorded. Both closing review lists and each Server Link request are mapped. |
| 5. Risks. | Each of the three workstreams has the risk, severity and mitigation cells. |
| 6. Execution evidence. | Each workstream names its gating environment. The plan has one rollout section and a command table that distinguishes workers, host fallback and real-client runs. |
| 7. Review boundary. | The Attack fold is prepared for the orchestrator. The assignment ends before review dispatch and findings. The pending row records this boundary. |
| 8. Anchors. | The tables above give every task's existing file and symbol, or a new target and a neighboring pattern. The source probes checked `State.applyEvent`, `State.reconcileHistory`, `State.claimNext`, `State.sendClaimed`, `State.RegisterPart` and the fixture symbols on `sprint-0`. |
| 9. Guardrails. | The guardrail table cites repository and design rules and shows where the bounded implementation must satisfy them. |
| 10. Sizing. | Seven backend units use low or medium sizing, one scope and one dated staffing exception. The scoping script's check returned `ok: server/backend`. The rendered worker instructions import `AGENTS.md`. Sizing records the remaining seat count and the live allowance check assigned to the orchestrator. |
| Format, epic and privacy. | The plan uses the canonical section order, frontmatter, divider and five folds. The epic contains the corresponding planned row. The orchestrator owns linking it after the bounded handoff. The pinned Node privacy command exited 0 against tracked files. The same scanner exited 0 on the three new files when given their paths explicitly. A manual review checked plain dated prose and the writing rules. |

These are planning probes. The proposed runtime tests require the generated revision 3 contract and the implementation. No runtime pass is claimed here.

## Round 1 fold evidence

On 2026-11-28 the fold compared the four independent reports to the frozen plan, the history and Sprint 5 designs, the reviewed contract material and the five sibling handoffs. The source probes below used the planning checkout with head `d54f0363`. The [register](attack/round-1-findings.md) records the dispositions and inbound requests.

| Anchor read during the fold | What it establishes |
|---|---|
| `src/server/internal/link/parts.go:65`, `RegisterPart`, `dispatchSettlement`, `dispatchReport`, and `src/server/internal/link/outbox_result.go:93`, `State.finishCommand`. | Routing currently permits absent owners. The settlement path has its own early return. Item 9 must guard that path as well as dispatch. Its new test file follows `parts_test.go` at `TestLinkPartRegistration`. |
| `src/server/internal/app/start.go:252`, `startWithLinkSeams`, and `src/server/internal/app/projects_hooks.go:12`, `registerProjectHooks`. | The app composes the existing Projects routes before the listener. It has a place to seal the full owner set before Link workers start. |
| `src/server/internal/link/handshake.go:91`, the deferred teardown in `Service.open`, and `src/server/internal/link/hub.go:195`, `Hub.Holds`. | Teardown unregisters before queued row deletion. The existing exact handle predicate also checks cancellation and completed Welcome. |
| `src/server/internal/link/presence.go:266`, `State.Presence`, `src/server/internal/machines/link.go:13`, `Presence`, and `src/server/internal/machines/store.go:245`, `Registry.ApplyFacts`. | Facts presence and the saved Facts blob are distinct. The writer reconstructs the blob. Item 8's new `sprint_five_repository_root_test.go` follows `inbox_test.go` for report fixtures and `presence_test.go` for the transactional reads. |
| `src/server/internal/link/inbox.go:57`, `State.applyEvent`, and `:94`, `State.settleCoveredResults`, and `src/server/internal/store/feed.go:71`, `Tx.Record`. | Duplicate numbers short-circuit. The contiguous applying write can cover arbitrarily many stages. A 257th reference aborts the transaction. |
| `src/server/internal/link/admission.go:80`, `State.promoteRun`, `src/server/internal/link/presence.go:309`, `State.Forget`, and `src/server/internal/link/outbox_sweep.go:124`, `State.sweepCommandBatch`. | Promotion, removal and timeout settlement also enter owner hooks under the lock. Machine removal already has its own bounded publication agreement. |
| `src/server/internal/link/stream.go:98`, `Service.serve`, `:139`, `Service.dispatch`, and `src/server/internal/link/outbox_send.go:136`, `State.sendClaimed`. | Successful dispatch can ignore a frame. Claim-to-handoff and handoff-to-transport are independent observation points. |
| `src/server/internal/api/link_decode.go:30`, `linkOpenProto.Unmarshal`, and `src/server/internal/link/folders_v2_test.go:417`, `folderWireCodec`. | The current decoder counts merged Event bytes and discards oversize reports. The existing raw codec is private to Link tests, so item 7 puts its analogue in Server Test. |
| `src/server/servertest/link_v2_test.go:81`, `testFixtureLinkPoolRestart`, `src/server/internal/app/commands_test.go:272`, and `src/server/internal/app/review_commands_test.go:233`. | Active manifest assertions belong in the coordinated revision 3 promotion. |
| `src/server/internal/link/handshake.go:196`, `Service.handshake`, `:408`, `linkRefusal`, and `src/linktest/outbox_test.go:440`. | The signed handshake can refuse a revision before checking Proof. Connect error metadata reaches the paired peer in the trailer. |

### Fold self-check

| Probe | Fold evidence |
|---|---|
| 1. Decisions and scope | The 21 rows have closed decisions or explicit assumptions. Rows 15–21 record the fold's assumptions, unchanged work boundary and exact machine-lock set. Row 20 records the repository's exception to quoting a person. |
| 2. Acceptance | Each done row points to an observed test or a named joint proof. Nine items have first tests and scoped mutation assertions. |
| 3. Design artifact | The plans change no screen. The two designs and reviewed contract still define the visible effects. |
| 4. Traceability | The source table covers the original design universe, the fold rulings and the register. The plan preserves 22 Sprint checks and 13 history checks. |
| 5. Risks | The three workstreams each name severity and an observable mitigation. |
| 6. Verification | The command table, three Verify paragraphs and one rollout section name worker, host and owner environments and distinguish local tests from promotion. |
| 7. Attack | The single round has four reports and the register accounts for all 28 findings. The plan stays at attack for the orchestrator's seam check. |
| 8. Anchors | The source and neighboring-pattern tables identify the existing routes, fixture and Store functions and the new files' patterns. |
| 9. Guardrails | The fold stays in the bounded assignment, preserves the Go contract and cites the repo rules governing privacy, implementation and landing. |
| 10. Sizing | Nine backend items are medium and scoped to `server/backend`. The scope probe exited 0. The planning workspace provides no live vendor allowance, so the sizing table leaves that dispatch probe pending. |
| Format and linkage | The plan preserves its frontmatter, owner sections, divider and five folds. The epic's matching row is still planned. The orchestrator owns its linkage. |

The tracked privacy scan and scoped diff check exited 0. The fold also checked the register count, duplicate-group scores, patch markers, scoped anchors and Markdown tables. The baseline Link and Server Test packages also compiled with `go test ./src/server/internal/link/... ./src/server/servertest -run '^$'` after assigning a writable temporary Go build cache. The default cache was read-only in this sandbox. Runtime acceptance and temporary fault probes belong to the build and the coordinated host gate.

## Sprint 5 seam alignment on 2026-11-28

The [seam report](../../epics/go-rewrite/sprint-5-seams.md), the [orchestrator's contract rulings](../../../.foundry/go-rewrite/tasks/s5-seam-check.md) and the [fold rulings](../../../.foundry/go-rewrite/extra-s5-plans.md) determine decisions 22–24. The retained code anchors below were checked during the alignment.

| Anchor | What it establishes |
|---|---|
| [Application decoder](../../../src/server/internal/api/link_decode.go:30) at `linkOpenProto.Unmarshal` and `openEventWireSize`, and the planned `src/server/servertest/link_v3_test.go` following the `folderWireCodec` pattern in `folders_v2_test.go`. | Composition owns the received-byte check. Item 7 owns its assembled regression and mutation. (seam 5) |
| [Store feed](../../../src/server/internal/store/feed.go:92) at `Tx.RecordOnce`, [Agents item 8](../go-s5-server-agents/plan.md) at the `RefreshKey` declaration and [Projects item 8](../go-s5-server-projects/plan.md) at the watch consumer. | Item 4 preserves the up-front context. Item 7 observes the existing aborted response, committed snapshots and latest thread revision above the reference threshold. (seam 7) |
| [Server fixture](../../../src/server/servertest/server.go:76) at `Start`, `Server.Link`, `Server.Restart` and `LinkSeams`, and [Machines store](../../../src/server/internal/machines/store.go:245) at `Registry.ApplyFacts`. | Existing fixture signatures stay public. The planned Machines `Machine.RepositoryRoot` accessor comes from Agents item 7. The assembled test joins both produced and consumed root values. (seam 11) |
| [Signed handshake](../../../src/server/internal/link/handshake.go:196) at `Service.handshake`, and [decision-order test](../../../src/server/internal/link/handshake_test.go:666) at `TestHandshakeDecisionOrder`. | The signed server Challenge precedes revision refusal. The existing mismatch precedes machine Proof verification. A valid machine Proof still precedes admission and its history writes. (seam 11) |
| [Failed requests](../../../src/server/internal/link/failed_requests_test.go:274) at `TestWatchClientsDismissesRestoredRequestsOnRetryAndRemoval` and `TestWatchClientsExpiresRestoredRequestsWhileIdle`. | The two existing tests supply server retry, removal and idle expiry to the H12 proof. (seam 11) |

The tier M check found 24 closed decisions or explicit unanswered assumptions, 35 mapped Sprint 5 and history checks, nine medium backend items, three workstreams with observable acceptance and risks, and the folded review register with 28 dispositions. The amendment keeps the document structure and cites the same design and repository guardrails. The scope probe passed for `server/backend` and `stack/infra`. The current epic row 23 is linked and the Stack scope includes `src/linktest/**`. The orchestrator owns the live allowance and the exact joint candidate's execution. These are planning checks. Runtime and mutation evidence belongs to the build. (seam 5) (seam 7) (seam 11)
