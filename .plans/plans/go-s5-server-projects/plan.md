---
topic: go-s5-server-projects
status: done
tier: M
created: 2026-11-28
updated: 2026-11-28
epic: go-rewrite
---

# The server creates projects and holds their checkouts

## Overview

Sprint 5 lets the owner make a repository by name and start a lead in a saved checkout. The server stores the project, goal and start together. A retry after a lost reply recovers the same identifiers.

Projects reserves the checkout while a lead might still run. Machine removal frees the checkout and keeps the project, repository and conversation history.

A later report can settle an uncertain creation. After a restore, uncertainty appears in the repository dialog. The bell keeps scan and restart. (seam 11)

## Key decisions

Projects uses the lowest saved checkout identifier for the selected machine and repository. A held or unusable selection is refused.

A hold ends on confirmed cleanup or machine removal. A failed lead may still hold its checkout.

The original creation key can recover late evidence. Manual attachment and a later success use the same saved identities.

Full log → [decisions.md](decisions.md)

## Workstreams

### A project starts in one saved checkout

Check request replay, exact checkout selection and rollback of the project and lead.

### A repository can be made by name

Use the current reported root and keep the creation operation available after disconnect.

### The workspace follows projects and keeps their history

Publish saved projects and their reported branches. Removal preserves project history and ends live repository watches for replacement.

## Rollout order

Land the Contract declarations separately with the previous live peers. Hold all active revision changes for one joint candidate including Stack 1 and 2, Runner 9, Link 1–9 and the required Projects and Agents composition. Only that candidate can pass and publish the revision 3 gate. Before Stack dispatch, add `src/linktest/**` to its launch scope. Website item 1 edits `src/frontend/` only and observes the existing standalone sample; if it needs a producer change, assign a separate explicit scope first. (seam 11)

1. Build from the separately landed declarations. Install the Projects tables through the normal server startup on a clean database. Freeze the app migration assertions with item 1. (seam 11)
2. Exercise items 2–4 and the initial item 8 watch against PostgreSQL. Finish the hook publication in items 3 and 5 once Link 4 stages `UseFeedRefresh`. Build item 6 on Link’s defer field, then item 7 and item 8’s removal assertion. Prove the writes and their rollback before exposing the routes. (seam 7) (seam 11)
3. Integrate the protected routes, hooks and watches through Agents 9 in the joint candidate. Exercise lost reply, reconnect, removal and Link 7’s assembled feed proof. Run `deploy/test/with-postgres.sh -- bash scripts/check-go.sh` with the landed history base and `deploy/test/checks-s5.sh --cutover <candidate-commit>` on the same candidate before publication. (seam 7) (seam 11)
4. Run the paired checks with the scripted agent and the browser checks on the private integrated stack. The owner runs the deployed A22 journey. Client Runner specifies the separate adapter preflight.

---
<!-- ⛔ implementation details and gate evidence below; owner overview is complete -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

**Workstream 1. A project starts in one saved checkout**

The server stores the goal and the start together so a second call cannot start a second lead for the same intent. Projects owns the checkout hold. Agents owns the lead and its thread.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 1 | Project identities survive folder removal and the schema stores first-commit evidence per checkout and can represent an open, deferred, unknown or finished creation operation. | `TestSprintFiveProjectSchema`. |
| 2 | One request writes one project, hold, lead, goal and start. A retry returns the same identifiers and a fault before commit publishes nothing. | `TestCreateProjectAtomicReplay`, `TestCreateProjectRollbackAfterLead` and `TestCreateProjectUnconfirmedCommit`. |
| 2 | The first saved folder is chosen, and readiness, eligibility, reservation, capacity and choice failures return the exact refusals in item 2. The start carries the selected checkout’s own commit evidence. | `TestCreateProjectPreconditions`, `TestCreateProjectMachineLock` and `TestCreateProjectCheckoutEvidence`. |
| 3 | A matching current start records the branch. A matching cleanup frees the hold and can save the first commit. A stale report leaves a successor's hold intact. | `TestProjectLeadBranch`, `TestReleaseLeadFolderFirstCommit` and `TestReleaseLeadFolderFence`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 1 | Add the schema for projects, holds and creation evidence. | New `src/server/internal/projects/migrations/0002_sprint_five.sql` follows `migrations/0001_projects.sql` at `repository_folders` and `folder_operations`. The existing `migrate.go` exposes `Migrations`. |
| 2 | Create the project and its start under the machine lock. | New `src/server/internal/projects/create_project.go` follows `operations.go` at `runFolderOperation` and `startFolderOperation`. `src/server/internal/store/receipts.go` provides `WriteOnce`. |
| 3 | Record a branch and release a checkout in the report write. | New `src/server/internal/projects/lead_lifecycle.go` follows `reports.go` at `ApplyFolderSeen` and `repositories.go` at `loadRepository`. |

**Item 1. Project and folder schema.** Medium backend, scope `server/backend`. It extends the existing numbered schema and folder insert. It has no prerequisite. Item 5 follows it in `reports.go`. It covers foundation R1, R3, R4, R7 and A10–A12, A17, A19 and A21.

Create `src/server/internal/projects/migrations/0002_sprint_five.sql` and `sprint_five_schema_test.go`. Update `migrate_test.go` from ledger version 1 to 2. In `reports.go`, write the optional first commit on new folder inserts in `attachRepository`. Preserve path reuse and the repository projection. (architect-r1 01, critic-r1 1, logic-r1 01) Composition changes the two version assertions in `src/server/internal/app/projects_test.go`, in `TestProjectStartupAndFixedRefusals` and `(*projectApp).requireMigration`, with this merge. Keep the startup proof that tables exist before readiness. (architect-r1 02)

| Record | Storage contract |
|---|---|
| `projects` | Text `id` primary key, `repository_id` referencing `repositories.id` with restricted deletion, text `folder_id`, text `machine_id`, unique text `lead_agent_id`, text `name`, text `goal` and nullable text `branch`. The machine, folder and lead identifiers are durable historical references. Index `repository_id` for the orphan check. |
| `repository_folders` | Add nullable `held_by_agent_id` with a unique partial index for non-null values. Add nullable text `first_commit` for this checkout’s observed first commit. Projects writes it on new attachment in item 1 through the helper reused in item 5 and on verified release in item 3. Projects reads it to compose the start in item 2. Keep the repository-level field for matching and projection. (architect-r1 01, critic-r1 1, logic-r1 01) Keep the machine and exact canonical resolved-path lookup. Add a selection index on machine, repository and folder identifier in ascending byte order. |
| `folder_operations` | Extend `kind` with `create` and `state` with `unknown`. Persist `requested_name`, `expected_root` and nullable `deferred_outcome`. Only creation rows carry these fields. A creation has no target repository. Open operations have no reply, failure or retention time. Unknown creations have the unknown failure, no reply and a retention time. Pending deferred effects belong to open creations only. Succeeded and failed creations have a retention time. Keep existing inspect and add constraints and their terminal stamping behavior. Scope the removal lookup to this machine's open and unknown rows. |

Write `TestSprintFiveProjectSchema` first. Apply the manifest twice to an empty database. Observe the ledger version, distinct or absent commits per folder and rejection of a duplicate holder. Reject a create without its name or root, an unknown without retention and a deferred marker on a closed row. Delete a held folder and retain the project identifiers. Attempt to delete its repository and require a foreign-key refusal. This item is risky because it protects durable identities. Remove the hold uniqueness or deletion restriction and require the associated test to fail.

**Item 2. Keyed project write.** Medium backend, scope `server/backend`. One Store write joins the machine lock, Agents and outbox. Needs item 1 and the generated contract. Build beside items 3 and 4 with fixtures. Covers foundation R2–R8 and A1, A10–A13 and A19.

Create `src/server/internal/projects/create_project.go` and `create_project_test.go`. In `service.go`, add the Agents dependency, set once by composition before serving. Keep the existing `CommandLink` and `NewService` signatures. The two create methods require their respective Link read on the supplied command dependency and fail closed if it is missing.

Construct Projects with Link as its command dependency. Construct Agents with Projects as its `agents.ProjectLifecycle`. Call `projectsService.SetAgentLifecycle(agentsService)` once before publishing either service. Projects reads readiness through its command dependency's `AllowAgentStart(ctx context.Context, tx *store.Tx, machineID string) (bool, error)`. The same dependency supplies `CurrentRepositoryRoot(ctx context.Context, tx *store.Tx, machineID string) (string, error)`. (seam 1)

```go
type AgentLifecycle interface {
    CountHeldLeads(ctx context.Context, tx *store.Tx, machineID string) (uint32, error)
    CreateLead(ctx context.Context, tx *store.Tx, lead *webv1.Agent, goal string) error
    BindLeadStart(ctx context.Context, tx *store.Tx, agentID, startID string) error
}

func (s *Service) SetAgentLifecycle(lifecycle AgentLifecycle)
func (s *Service) CreateProject(ctx context.Context, req *connect.Request[webv1.CreateProjectRequest]) (*connect.Response[webv1.CreateProjectResponse], error)
```

`webv1` and `linkv1` are the generated website and machine packages. `(*link.State).AllowAgentStart(ctx context.Context, tx *store.Tx, machineID string) (bool, error)` checks accepted current inventory and the Agents provider. Enqueue checks the same predicates and returns `link.ErrAgentStartsNotReady` if closed. Already queued starts retain Link’s delivery gate.

The router authenticates before decoding. Validate canonical version 7 universally unique identifiers (UUIDs) for machine and repository and a nonblank goal of at most 32,768 decoded bytes. Require valid Unicode Transformation Format in eight-bit units (UTF-8) and no zero bytes in the goal, nonempty harness (32 bytes maximum), or supplied nonempty model and effort (128 bytes each). Accept the five levels or omission. Default omission to automatic review after fingerprinting. Reject explicit unspecified and unknown levels.

Require exactly one valid `Lgtm-Request-Key` of 1–256 bytes. Set `store.Request.Key` to that value, `ReceiptSafe: true`, `Caller: "owner"`, `Procedure: lgtmv1connect.ProjectServiceCreateProjectProcedure`, `FingerprintVersion: 1` and `Fingerprints` to the version 1 map. Length-prefix decoded fields and keep optional presence. Exclude credentials, headers and unknown fields. Store only the two identifiers in the encoded `CreateProjectResponse`. Use `WriteOnce` for cross-procedure conflict and replay. (architect-r1 07, critic-r1 5)

On a fresh write after the receipt lock, call `Registry.Lock` before other domain locks. Resolve the repository before checking approved connectivity, then check readiness. Select the folder from the machine and repository by `ORDER BY id COLLATE "C" LIMIT 1`. Require an absolute canonical path within 8,192 bytes and a valid optional `repository_folders.first_commit` within 128 bytes from the same row. Refuse a held or unusable selection. (architect-r1 01, critic-r1 1, logic-r1 01) Compare `CountHeldLeads` with the applied limit capped at 64. Missing or zero supplies zero slots. Then check supported harness `claude` and call `CreateLead` to validate the usable signed-in description. Effort alone names an effort of the default model. Projects declares `ErrLeadChoiceUnavailable` with `store.NewDomainError("The selected agent choice is not available on this machine.")`. Agents returns it for an unavailable choice.

Allocate both identifiers with `store.NewID`. Name the project from the first six whitespace-delimited goal words joined by spaces, capped at 128 bytes on a character boundary. Save the verbatim goal, conditionally reserve the selected folder and pass Agents a starting, held project lead named Project lead with the normalized permission and exact requested choices. Agents stores user item 1 for turn 1. The public active turn and started time appear on matching start. Agents owns the eight-minute deadline from `agents.created_at` in the creation write, which also supplies the first item time.

Enqueue `StartAgent` for five minutes with the lead, goal, harness, resolved path, optional commit and choices, and the same-named link permission. Pass the command identifier to `BindLeadStart`. Write the global project reference, Agents references and receipt in the same transaction. A matching receipt bypasses mutable checks. Map enqueue’s readiness sentinel to the same preflight refusal and roll back. Reuse the existing Projects mappings for unconfirmed commit, retryable rollback and database unavailability. An unconfirmed commit returns `unavailable` with The database did not confirm whether the write committed. Retry the same key. (logic-r1 06)

| Refusal | Connect code and fixed sentence |
|---|---|
| A malformed identifier or harness, model, effort or permission value. | `invalid_argument` The identifier, turn, or agent choice is invalid. |
| A blank, malformed or oversized goal. | `invalid_argument` The goal or message is invalid. |
| A missing machine or repository. | `not_found` The machine was not found. Or The repository was not found. |
| An offline or unapproved machine. | `unavailable` The machine is not connected. |
| A closed start gate. | `unavailable` The machine is checking its running agents. |
| A missing or unusable selected folder. | `failed_precondition` The repository has no usable folder on this machine. |
| A held selected folder. | `already_exists` A lead already holds this folder. |
| The machine is at capacity. | `resource_exhausted` The machine has reached its agent limit. |
| An unsupported harness. | `failed_precondition` This harness cannot start a lead yet. |
| An unavailable harness, model or effort. | `failed_precondition` The selected agent choice is not available on this machine. |
| A missing or invalid key, or conflicting use. | `invalid_argument` The request key is invalid. Or `already_exists` That request key was already used for a different request. |

Write these tests first against real PostgreSQL using a signed scripted peer or Agents fixtures that write through the supplied transaction.

| Test | Initial red assertion and required observation |
|---|---|
| `TestCreateProjectAtomicReplay` | A fresh call must return two nonempty identifiers. Lose the success after commit and reopen the store, then retry after the connection and choices change. Compare both identifiers, goal bytes, lead, first item, hold, one five-minute command and its bound identifier, and one keyed receipt. Include a six-word and multibyte name case and explicit choices with exact command values and presence. Replay a request with omitted permission using the same key and identical inputs except for explicitly supplied `PERMISSION_LEVEL_AUTOMATIC_REVIEW`. Require `already_exists` with That request key was already used for a different request. Require no second command. A different procedure or goal under that key also conflicts. (critic-r1 5) |
| `TestCreateProjectRollbackAfterLead` | Run the isolated post-lead outbox-insert fault after lead and goal insertion. A disposable `BEFORE INSERT` trigger on `link_commands` rejects the `start_agent` action. Observe the specific injected fault and use an independent database observer to compare the project, lead, item, hold, outbox, receipt and feed against their pre-call values. Remove the trigger and retry with the same key to commit one of each. Composition separately faults the post-enqueue bind. (seam 1) |
| `TestCreateProjectPreconditions` | Put two folders on the same machine for one repository. Insert them opposite identifier order. Verify the start uses the lower identifier's path and saved commit. Seed the first as held or unusable and leave the second usable. Require the exact refusal without falling through. Include a control on another machine, malformed and missing references, offline, stale or missing inventory, unknown-start cleanup pending, at-limit, a final lead with a hold, a final lead after release, and rejected harness choices. Combine adjacent refusal conditions to pin precedence. Return `link.ErrAgentStartsNotReady` from enqueue alone and require the preflight sentence and rollback of all writes. (logic-r1 06) |
| `TestCreateProjectMachineLock` | Pause the first create inside its write and run a differently keyed competing create. Use `storetest.WaitOnRow` with the known waiting and blocking backend process identifiers. Require one start for the same folder. Repeat with different keys and different repository rows on one machine with one slot left. Observe the second blocked on the machine row and then refused for capacity. (architect-r1 06) |
| `TestCreateProjectCheckoutEvidence` | Attach folders with the same origin and distinct first commits, and a third with an absent observation. Select each checkout on its own machine. Require its exact saved path and corresponding optional first commit in the command. (architect-r1 01, critic-r1 1, logic-r1 01) |
| `TestCreateProjectUnconfirmedCommit` | Follow Store’s `TestWriteOnceAfterLostCommitReply` fixture to lose the database commit acknowledgement after an independent connection sees the committed rows. Require the exact unconfirmed-commit refusal. Reopen the Store and retry the same key. Observe one project, lead, goal, hold, command and receipt with the original identifiers. (logic-r1 06) |

This item is risky because concurrent leads could write the same files. Remove the machine lock, fall through to the second folder, bypass the receipt or write the goal outside the transaction. Each must fail its frozen assertion.

**Item 3. Branch and release callbacks.** Medium backend, scope `server/backend`. Two callbacks reuse the report, lock and feed patterns. Needs item 1 and can start beside items 2 and 4. Finish refresh publication after the staged Link 4 declaration. Covers foundation R3, R4, R7 and A5, A6, A9, A11, A12 and A19. (seam 7)

Create `src/server/internal/projects/lead_lifecycle.go` and `src/server/internal/projects/lead_lifecycle_test.go`. Agents defines the following consumer interface. Projects provides it through the matching `*Service` methods.

```go
type ProjectLifecycle interface {
    RecordLeadBranch(ctx context.Context, tx *store.Tx, agentID string, branch *string) error
    ReleaseLeadFolder(ctx context.Context, tx *store.Tx, agentID string, firstCommit *string) error
}
```

The first matching current start records the optional reported branch on its project and publishes a save on change. An absent branch denotes a detached checkout. A historical start can bind producer evidence in Agents and leaves the project branch alone.

After correlating the authenticated machine, lead, exact start and producer or authorized later cleanup, Agents calls release on `AgentStartFailed` or `AgentEnded`. Projects locks the repository and clears only the original machine and folder row still held by that lead. Removal, a missing holder or repeated cleanup yields no change. Agents updates the hold projection and stop intent in that write. Unknown-start cleanup belongs to Agents.

On verified release from an initially unborn checkout, validate the optional commit as nonempty UTF-8 without zero bytes and at most 128 bytes. If absent or in conflict with the saved folder commit, keep existing evidence and release the hold. Otherwise fill absent `repository_folders.first_commit` and `repositories.first_commit` together. Preserve a conflicting existing repository value. Publish a repository save only if its projected value changes. The next lead reads the folder value. (architect-r1 01, critic-r1 1, logic-r1 01)

For a Link hook with `link.UseFeedRefresh(ctx)`, pass that context through every nested lifecycle call. Persist all changes and thread revisions, and record once per affected topic with `Tx.RecordOnce`. Agents uses the global saved key `!refresh` for `agents`, `agent_thread` and `harness_choices`. Projects uses the global saved key `refresh` for `projects` and `repositories`. Each owning watch sets `watch.Source.RefreshKey` to its key. A refresh terminates the watch with the existing aborted response, so a replacement reads the committed snapshot. Keep the separate five-reference removal bound. A deferred creation outcome by itself records no feed reference. Keep ordinary per-record saves when Link does not select refresh. Share the Projects owner rule with items 5–8. (seam 7)

| Test written first | Initial red assertion and required observation |
|---|---|
| `TestProjectLeadBranch` | A stored project must pick up the optional branch within the report write. Inspect the row and one saved reference, repeat the value and check for no duplicate, then verify a separate detached checkout keeps an absent branch. Agents' assembled test proves finality and stale-start fencing. |
| `TestReleaseLeadFolderFirstCommit` | A matching cleanup clears the hold and fills absent commits on both rows in one write. Require one save when the projected commit changes. Include absent, equal and conflicting evidence, and a repository with a distinct existing commit and an unborn-at-start folder. Require the folder’s newly saved commit for the paired successor test. Inject a failure on the repository update, assert that both evidence and hold remain as before, and retry. |
| `TestReleaseLeadFolderFence` | A matching report releases the first lead. Assign a new lead to the same row, then apply duplicate cleanup and evidence for the old lead, and send cleanup for an unknown lead. The successor hold and saved commit stay intact. Check two different machines with the same resolved path. |

Link item 7’s `TestServerLinkRevisionThreeFeedBudget` in `src/server/servertest/link_v3_test.go` witnesses at least 257 potential references. Require all effects and revisions, one mark and readiness commit, at most seven feed references and affected owner watches reopening on the committed snapshots. Require the global saved `refresh` for each affected Projects topic and no per-record reference for that topic in the same write. Link’s itemized-publication mutation must fail the commit assertion. (seam 7)

This item is risky because stale cleanup can free a live checkout. Remove the matching-holder condition, write the commit before checking the holder or record the default branch. Each mutation must fail.

**Design artifact.** The project contract, reservation and data sections govern the server behavior. Website owns the screens.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A retry or a second request starts an extra process. | High | The keyed transaction covers the project, goal, hold and outbox. The machine lock orders concurrent writes. |
| A final lead or a report for an earlier start frees the wrong checkout. | High | Agents correlates the report and Projects compares the exact holder inside the same write. |
| The first commit changes outside a confirmed release. | Medium | Update an absent commit only in the guarded release, and cover a conflicting later report. |

**Verify.** After contract generation, the orchestrator runs `deploy/test/with-postgres.sh -- go test -json -count=1 ./src/server/internal/projects -run '^Test(SprintFiveProjectSchema|CreateProject(AtomicReplay|RollbackAfterLead|Preconditions|MachineLock|CheckoutEvidence|UnconfirmedCommit)|ProjectLeadBranch|ReleaseLeadFolder(FirstCommit|Fence))$'`. Require an individual pass for every listed case, no skips and exit zero. A worker can run the Go command with reachable `LGTM_TEST_POSTGRES`. Without it the fixtures may skip and provide no database evidence. The paired process confirmation runs on the host. (critic-r1 7)

**Workstream 2. A repository can be made by name**

A matching report can settle the retained operation after the original wait ends.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 4 | A fresh request saves the expected root and queues one command. An expired wait and a retry leave its identity intact. | `TestCreateRepositoryAdmission` and `TestCreateRepositoryReplay`. |
| 5 | A correlated creation report publishes a repository and folder once. A manual attachment and a delayed success keep the same folder identity and any later hold. | `TestRepositoryMadeEvidence` and `TestRepositoryMadeSharesAttachment`. |
| 6 | History repair defers the domain result to the fresh inventory cutoff. Eligible late evidence repairs unknown before retention expires, and retirement removes the held pair together. | `TestMakeRepositoryDeferredHistory` and `TestRepositoryMadeRetention`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 4 | Add a keyed creation request and capture the current stream's reported root. | New `src/server/internal/projects/create_repository.go` follows `operations.go` at `runFolderOperation`, `folderRequest.receipt` and `waitFolderOperation`. |
| 5 | Apply creation evidence and ordinary settlement. | New `src/server/internal/projects/repository_reports.go` and `repository_settlement.go` follow `reports.go` at `Service.ApplyFolderSeen`, `Service.SettleCommand` and `Service.attachRepository`. |
| 6 | Apply the fresh inventory cutoff and verify retention. | New `src/server/internal/projects/repository_history.go` follows item 5’s settlement file. `retire.go` provides `retireOperation` and `stampTerminalOperations`. |

**Item 4. Keyed repository creation.** Medium backend, scope `server/backend`. It reuses the retained receipt and short-write operation. Needs item 1 and the generated contract. Build beside items 2 and 3. Covers foundation R2–R4, R6–R8 and A17 admission.

Create `src/server/internal/projects/create_repository.go` and `create_repository_test.go`. Share receipt, wait and result decoding in `operations.go` and `errors.go`. Preserve the older folder calls’ fingerprints, limits and order.

```go
func (s *Service) CreateRepository(ctx context.Context, req *connect.Request[webv1.CreateRepositoryRequest]) (*connect.Response[webv1.CreateRepositoryResponse], error)
```

Validate the machine identifier and one request key as in item 2. A name is 1–128 American Standard Code for Information Interchange (ASCII) bytes from letters, digits, dots, dashes and underscores. Refuse `.` and `..`. Use the fixed invalid-identifier, invalid-name and invalid-key refusals. Fingerprint the exact machine and name with `lgtmv1connect.ProjectServiceCreateRepositoryProcedure` and retain `ReceiptSafe: true` in `folderRequest.receipt`. `WriteOnceRetained` stores the operation identifier and replays it before mutable checks. (architect-r1 07)

Lock the machine before checking approved connectivity. Read `(*link.State).CurrentRepositoryRoot(ctx context.Context, tx *store.Tx, machineID string) (string, error)`. Empty means no usable current root. Link owns accepted fresh Facts and Machines owns the stored root. Validate a canonical absolute slash path and direct child within 8,192 bytes with `path`. Missing, stale or unusable root or path returns `failed_precondition` with The folder path cannot be used. Store the captured name and root and enqueue `MakeRepository` for 20 seconds in that write. Save the assigned command identifier.

Wait outside the write for at most 25 seconds or the caller deadline. Timeout while open returns `deadline_exceeded` with The machine did not answer the folder request. Unknown returns its fixed reply immediately. Replay waits on the same operation and queues no new command.

| Test written first | Initial red assertion and required observation |
|---|---|
| `TestCreateRepositoryAdmission` | An approved connected machine with fresh facts accepts creation and commits the operation, receipt and one 20-second command with the root snapshot. Try missing and unsafe roots. Distinguish replayed root, fresh replacement root and fresh absent root. Cover the exact joined path limit and one byte over, valid 128-byte and invalid 129-byte names, illegal names and missing machine or connection. Try duplicate, empty and zero-byte-bearing keys. Roll back the receipt and command if insertion fails. |
| `TestCreateRepositoryReplay` | Use the existing operation wait fixture to expire the first wait while the operation stays open. Close and reopen the store. Change root or presence and replay the original key. It reaches the original operation and creates no additional command. Accept a later stored success under that key and reject a different valid name or procedure. Check the 25-second server limit and a shorter caller deadline without requiring 25 seconds in each case. |

This item is risky because replay could repeat a disk change. Move connectivity or root checks before receipt replay, omit the captured root or queue on replay. Each mutation must fail.

**Item 5. Creation evidence and ordinary settlement.** Medium backend, scope `server/backend`. It reuses the attachment and operation write. Needs items 1 and 4, Link callback types and the staged Link 4 refresh declaration. Build beside items 2 and 3. Covers foundation R3, R4, R6–R10 and A17. (architect-r1 05, critic-r1 4, threat-r1 2) (seam 7)

Create `src/server/internal/projects/repository_reports.go`, `repository_settlement.go` and `repository_reports_test.go`. Update `src/server/internal/projects/reports.go`. Link calls the callbacks with the authenticated machine and its write transaction.

Register the existing Look action and `link.CommandMakeRepository` with `(*projects.Service).SettleRepositoryCommand(ctx context.Context, tx *store.Tx, settlement link.Settlement) error`. Keep the Look report handler and route `link.ReportRepositoryMade` to `(*projects.Service).ApplyRepositoryMade`. Projects dispatches `link.CommandLookAtFolder` through the existing `SettleCommand` with the same context and original outcome. (seam 2)

```go
func (s *Service) ApplyRepositoryMade(ctx context.Context, tx *store.Tx, machineID string, made *linkv1.RepositoryMade) error
func (s *Service) SettleRepositoryCommand(ctx context.Context, tx *store.Tx, settlement link.Settlement) error
```

| Evidence | Operation transition |
|---|---|
| Wrong machine, operation, command or kind. | Consume without a Projects write. The new route matches only `create`. The old `ApplyFolderSeen` matches only `inspect` and `add` before either result arm. The old `SettleCommand` matches only those same two kinds before its update. (logic-r1 04, threat-r1 6) |
| Eligible success. | Require the exact direct-child path and name from the captured root and name, `main` for both branches, clean true, no origin or first commit, and remote omitted false. Attach with no target repository. Store the saved repository and folder in `CreateRepositoryResponse`. |
| Correlated success with contradictory creation facts. | Close with the fixed unusable-path refusal. Leave repository rows intact. Link routes the decodable report with intact correlation. |
| Eligible fixed refusal. | `NAME_EXISTS` gives `already_exists` with That repository name already exists on the machine. `PATH_NOT_USABLE` gives `failed_precondition` with The folder path cannot be used. `NOT_READABLE` gives `failed_precondition` with The folder cannot be read. `INITIALIZATION_FAILED` gives `failed_precondition` with The machine could not initialize the repository. An unspecified or unsupported refusal supplies no evidence. |
| Ordinary expired or unsupported without a report. | End an open creation as failed with `deadline_exceeded` and The machine did not take the folder command. |
| Ordinary done, failed, interrupted, timed out or `history_restored` without a report. | End an open creation as unknown with `deadline_exceeded` and The outcome of the folder request is unknown. |

Both report paths use `attachRepository`. A new folder saves its own optional first commit and publishes one repository save. Path reuse keeps saved identifiers, current facts and hold. The report, reply, membership, feed and Link mark commit together. (architect-r1 01, critic-r1 1, logic-r1 01)

For a Link hook with `link.UseFeedRefresh(ctx)`, pass that context through every nested lifecycle call. In both report paths pass it through `attachRepository` and replace per-repository references with one global saved `repositories` reference at `refresh` via `Tx.RecordOnce`. The attachment and receipt still commit and replay as before. (seam 7)

Lock the matched operation row before checking eligibility. An open row is eligible. An unknown row is eligible only when `clock_timestamp()`, sampled after acquiring the row lock and before changing repository records, is strictly before its first terminal timestamp plus 24 hours. Stamp retention at the first terminal creation write with the database clock. Preserve it on a late resolution. Resolved, removed and retired operations cannot be reopened. Keep the Link ledger outcome and the request-key association. (logic-r1 05, threat-r1 2)

| Test written first | Initial red assertion and required observation |
|---|---|
| `TestRepositoryMadeEvidence` | Cover valid success against captured rather than current root, contradictory facts, each fixed refusal, each ordinary outcome and each correlation mismatch. Apply both numbered `FolderSeen` arms through `State.ApplyEvent` on a seeded current stream. The mark advances and the correct creation report can still succeed. Test both real action kinds through `SettleRepositoryCommand`, including the fixed Look reply and both wrong-kind settlements. Use the reverse report case. Seed a removed row and prove it stays closed. Force a write failure and require mark, reply, folder and feed rollback. (logic-r1 04, threat-r1 6) (seam 2) |
| `TestRepositoryMadeSharesAttachment` | Run manual attachment and delayed creation report in both orders with no target supplied to `AddRepository`. Require the same identities, one membership save and preserved later facts and hold. In the creation-first order, supply an explicit different existing repository as a control. Require `already_exists` with The folder is already saved for another repository. Verify the saved identities and hold. (critic-r1 6) |

This item is risky because an unrelated or expired report could claim a folder. Independently remove a correlation predicate, replace the captured root with current Facts, or replace already saved evidence on reuse. Freeze the red assertion for each. The expiry-clock mutation runs with item 6.

**Item 6. Deferred cutoff and retention.** Medium backend, scope `server/backend`. It adds one repair branch and uses paired retirement. Needs item 5. Build beside items 2, 3 and 8’s watch work. Covers foundation R3, R4, R6–R10, A17 and the Sprint 5 extension of H5–H8 and H13. (architect-r1 05, critic-r1 4, threat-r1 2)

Create `src/server/internal/projects/repository_history.go` and `repository_history_test.go`. Update `repository_settlement.go` after item 5 to dispatch `link.Settlement.DeferForAgentStarts` before ordinary settlement. Keep the existing `retire.go` candidate scan and atomic `RetireReceipt` deletion. Its terminal scan already selects every state other than open. Keep the Sprint 4 look’s original no-answer mapping.

```go
func (s *Service) AgentStartsApplied(ctx context.Context, tx *store.Tx, machineID string, starts *linkv1.AgentStarts) error
```

Link writes the actual ledger outcome and the defer flag. Projects stores the outcome in `folder_operations.deferred_outcome` as a marker only for a still-open creation. An applied report clears it and wins. Composition registers the Projects callback with `link.PartHooks.AgentStartsApplied` after Agents. Link invokes it in the fresh inventory write after retained replay, run promotion and Agents reconciliation, before settling newly covered normal results and committing readiness. Projects uses the authenticated machine identifier and ignores the inventory payload. Marked open creations without a report become unknown, clear the marker and get their first terminal timestamp. This includes a deferred known expired or unsupported outcome. Link and Stack Checks prove ledger preservation and that a lost Welcome or obsolete inventory cannot dispatch the cutoff. The Projects fixture proves the effect of dispatch. (critic-r1 4) (seam 7)

For a Link hook with `link.UseFeedRefresh(ctx)`, pass that context through every nested lifecycle call. A deferred creation outcome by itself records no feed reference. Assert that neither saving the marker nor applying the unknown cutoff emits a feed reference. (seam 7)

| Test written first | Initial red assertion and required observation |
|---|---|
| `TestMakeRepositoryDeferredHistory` | On real PostgreSQL inject the real defer-marked `link.Settlement` for creations with known and missing results. Verify open rows and durable markers after reopening the same Store. Apply a matching report to one before delivering the cutoff. Require that result to win, the other marked rows for this machine to become unknown once, and an unmarked open row and another machine’s marker to stay unchanged. Contrast ordinary versus deferred expired and unsupported. Deliver the cutoff twice and preserve the first terminal timestamp. (critic-r1 4) |
| `TestRepositoryMadeRetention` | Accept a matched late success and refusal before expiry with the timestamp and key unchanged. Reject repair at and after expiry with the sweep paused. Hold the operation row lock until after the cutoff and start the report before the cutoff. Observe its wait and then require the consumed report to leave the operation and folders unchanged. Race report and retirement on real PostgreSQL and prove both orderings leave one valid retained or retired pair and no duplicate membership. The removal race belongs to item 7. (architect-r1 05, logic-r1 05, threat-r1 2) |

This item is risky because stale evidence could attach after expiry or a repair could close work early. Apply the effect on admission or use transaction-start time for the late check. Each mutation must fail the corresponding assertion.

**Design artifact.** The folder-operation and restore-placement sections govern the result. Website owns the dialog.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| Loss of a reply creates a second checkout for one intent. | High | Hold the receipt through the operation and converge both attachment paths on the saved identity. |
| History repair reports uncertainty before replay can provide evidence. | High | Preserve the ledger result and defer the domain change to the accepted fresh report. |
| An expired or contradictory report mutates saved repositories. | Medium | Lock the eligible row, use its saved root and retain the first terminal timestamp. |

**Verify.** After contract generation, the orchestrator runs `deploy/test/with-postgres.sh -- go test -json -count=1 ./src/server/internal/projects -run '^Test(CreateRepository(Admission|Replay)|RepositoryMade(Evidence|SharesAttachment|Retention)|MakeRepositoryDeferredHistory|ProjectFolderSettlement|ProjectReceiptRetention|ProjectReplayRetirementRace)$'`. Require an individual pass for every listed case, no skips and exit zero. A worker can run the Go command with reachable `LGTM_TEST_POSTGRES`. The host runs the paired creation and restore cases with the scripted agent. (critic-r1 7)

**Workstream 3. The workspace follows projects and keeps their history**

One refresh keeps removal bounded and tells the repository watch to replace its collection.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 7 | Removal drops folders and holds, closes open and unknown operations, and keeps project references and repositories with one bounded repository refresh. | `TestSprintFiveProjectRemoval`, `TestProjectMachineRemoval` and `TestProjectConcurrentOrphanRemoval`. |
| 8 | A signed-in project stream sees its snapshot and committed saves and ends on session expiry. The live repository watch aborts on removal before replacement. | `TestWatchProjectsSnapshotAndChanges`, `TestWatchProjectsSession` and `TestRepositoryWatchRemovalRefresh`. |
| Composition | The protected router accepts 32,768 decoded goal bytes and rejects 32,769 in binary and browser JavaScript Object Notation (JSON). An authenticated malformed project watch ends with the fixed refusal before a snapshot. | `TestCreateProjectProtectedReadLimit` and `TestWatchProjectsProtectedDecode`. |
| Composition | The real startup preserves keyed project identities after a lost reply and rolls back a bind fault after the lead, goal and outbox write. A protected creation command and numbered report complete one keyed repository operation. | `TestCreateProjectIntegratedAtomicity` and `TestCreateRepositoryIntegratedReport`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 7 | Close operations and retain any repository with a project when removing a machine. | `src/server/internal/projects/removal.go` at `Service.RemoveMachine` and `deleteOrphanRepositories`. `removal_test.go` provides `TestProjectMachineRemoval` and `TestProjectAttachAgainstRemoval`. |
| 8 | Serve the project watch and move repository refresh recognition to shared Watch. | New `src/server/internal/projects/project_watch.go` follows `watch.go` at `Service.WatchRepositories` and `watchError`. `repositories.go` contains `loadRepository`. |

**Item 7. Machine removal and repository refresh.** Medium backend, scope `server/backend`. It extends existing cleanup with one feed reference. Needs items 5 and 6 for its race. Build beside items 2 and 3 once ready. Covers foundation R3–R5, R7 and A21. (architect-r1 05)

Change `src/server/internal/projects/removal.go` and `removal_test.go`. Create `sprint_five_removal_test.go`. Keep `func (s *Service) RemoveMachine(ctx context.Context, tx *store.Tx, machineID string) error` in the Machines removal write. Close this machine’s open or unknown creations as `machine_removed`, including deferred rows and settled commands. Preserve resolved replies and first terminal times, and stamp an absent time on a closed creation.

Lock affected repositories in ascending order. Delete the machine’s folders and holds. Keep repositories with a surviving folder or project, and retain project records and identifiers. Replace the per-repository feed loop and orphan-identifier collection with one global `repositories` save at `refresh` via `Tx.RecordOnce` when membership changes. For a Link hook with `link.UseFeedRefresh(ctx)`, pass that context through every nested lifecycle call. Keep the separate five-reference removal bound. Machines contributes one reference and Agents up to three. The entire write rolls back together. (seam 7)

Write `TestSprintFiveProjectRemoval` first. Cover a held project folder, a true orphan, a repository with a surviving folder and open, unknown, deferred and resolved operations. Require one refresh for one folder and at least 254 memberships. Race removal and the report on a settled unknown creation. Removal first returns machine removed on the original key. Report first preserves the resolved reply. Preserve an earlier refusal and each existing terminal timestamp. Roll back the removal on a fault. (architect-r1 05) Update only the three superseded removal deltas. Land both assembled removal-test changes with this producer. (architect-r1 03)

This item is risky because an orphan check can remove a live project's repository, and an oversized cleanup can fail the write. Remove the project guard or restore per-repository removal references. Each mutation must fail the history or bounded-feed assertions.

**Item 8. Project watch and repository refresh consumer.** Medium backend, scope `server/backend`. It reuses shared Watch. Needs item 1 and `watch.Source.RefreshKey`. Build beside items 2–6 with seeded rows. The removal assertion follows item 7. Covers foundation R2, R4, R5, R8 and A1, A21, A22. (architect-r1 04, critic-r1 2, logic-r1 03, threat-r1 3)

Create `src/server/internal/projects/project_watch.go` and `project_watch_test.go`. Update `src/server/internal/projects/watch.go`, `repositories.go` and `watch_changes_test.go`. Each owning watch sets `watch.Source.RefreshKey` to its key. Projects sets it to `refresh` for both `projects` and `repositories`. Shared Watch reads it after authorization and before loading a record. A refresh terminates the watch with the existing aborted response, so a replacement reads the committed snapshot. Remove the old special case in `loadRepository` in the same candidate. Keep ordinary repository record loading and fixed lag and session-ended error mapping. (architect-r1 08, critic-r1 3, logic-r1 02, threat-r1 5) (seam 7)

```go
func (s *Service) WatchProjects(ctx context.Context, req *connect.Request[webv1.WatchProjectsRequest], stream *connect.ServerStream[webv1.WatchProjectsResponse]) error
```

Serve global topic `projects` through `watch.Serve`. Read the snapshot ordered by project identifier and its feed position in one store read. Load a whole current project for a save. Use the generated `all`, `saved`, `removed_id` and `position`, including an empty `ProjectList`. Sprint 5 has no project deletion producer. Use the established watch deadlines, shutdown and per-delivery authorization.

| Test written first | Initial red assertion and required observation |
|---|---|
| `TestWatchProjectsSnapshotAndChanges` | Require an empty snapshot and its position, then a seeded snapshot in order. On the open watch commit a create and a branch report. Require increasing positions and whole projects with the four historical join identifiers and exact goal. Save a project change and a global `projects` refresh in one write. Require the fixed `aborted` response on the current stream and the committed change in the replacement snapshot. (seam 7) |
| `TestWatchProjectsSession` | Reject an unauthenticated watch. End a session after its snapshot and commit a change. Require the fixed ended-session response and no further project data. Exceed the shared lag bound using bounded transactions and require the fixed `aborted` response. |
| `TestRepositoryWatchRemovalRefresh` | Open both watches before removing the machine. In the single-folder and large cases the existing repository stream must end with `aborted` and The watch fell behind and must be reopened. It sends no row for the refresh key. Open a replacement only after that result. Require the retained project repository without the departing membership. On the same open project stream observe a subsequent project save with the original join identifiers. Keep the seeded refresh and ordinary repository assertions in `watch_changes_test.go`. (architect-r1 08, critic-r1 3, logic-r1 02, threat-r1 5) |

This item is risky because a watch can leak history or leave a stale record visible. Remove session reauthorization or clear either owner watch’s refresh configuration independently. Each mutation must fail its corresponding test. (seam 7)

**Composition gate for rollout step 3.** Agents and composition own the tests in `src/server/internal/app/projects_test.go`. Use the normal `app.Start` path through the existing signed-peer fixture, real sessions and PostgreSQL. Install the three protected Projects procedures and the malformed-body wrapper for `WatchProjects` after authentication. Advertise `lgtm.v1.ProjectService` and `lgtm.v1.AgentService` only when registered. Set the decoded body cap for `CreateProject` to 262,144 bytes and preserve the existing folder caps. The folded valid binary maximum is 33,146 bytes. The escaped one-byte-over semantic case fits within 198,670 bytes. (architect-r1 04, critic-r1 2, logic-r1 03, threat-r1 3, threat-r1 4)

Composition calls `RegisterPart(hooks link.PartHooks) error` in Agents-then-Projects order, then `SealSprintFiveParts() error` before serving. The joint candidate carries the app migration and removal assertions with Projects items 1 and 7 respectively. (seam 11)

| Composition test | Required observation |
|---|---|
| `TestCreateProjectProtectedReadLimit` | Use independent ready checkouts and keys. Send 32,768 and 32,769 decoded goal bytes in Protocol Buffers binary, plain JSON and JSON with six-character escapes. Require acceptance at the limit, the fixed semantic `invalid_argument` one byte over, and the transport refusal above 262,144 decoded body bytes. Check authentication before decoding and no additional command on refusal. |
| `TestWatchProjectsProtectedDecode` | An authenticated malformed JSON request gets `invalid_argument` with The request body is invalid. before a snapshot. An encoded empty request opens the watch. Missing authentication wins over the malformed body. |
| `TestCreateProjectIntegratedAtomicity` | Lose the successful response after commit and repeat the same key after a mutable precondition changes. Observe both identifiers and one lead, goal, hold and start. In a separate disposable database install a test-only PostgreSQL `BEFORE UPDATE OF start_id` trigger on Agents’ `agents` table. On the real bind, identify the same lead’s user item 1 in `thread_items` and the outbox command in `link_commands.id` named by the new start identifier inside that transaction. Raise a test-specific fault only when both are present. Capture the fault through the test database query observer, and require the public reply to use fixed text. Require no committed project, lead, item, hold, command, receipt or feed change. Remove the trigger and retry with the original key. Agents owns the tables and composition installs the trigger and reads them only in this test. |
| `TestCreateRepositoryIntegratedReport` | Submit the protected call with a real session and a fresh root from a signed scripted machine. Observe `MakeRepository`. Through the signed peer, send both wrong-kind `FolderSeen` arms and check the advancing mark without closure. Apply matching `RepositoryMade` through Link and verify the returned identities, repository watch and same-key replay. Disable the route and the callback separately when testing the rejection of missing registration. Link’s startup failure for the missing callback is an acceptable earlier observation. |
| `testProjectAppAttachmentAndRemoval` and `testProjectAppQueuedSave` | Land these updates with item 7. Keep the queued save at its original feed position. Both cases must then observe the already open repository stream return the fixed `aborted` response before opening a replacement snapshot. Verify the remaining repository collection there. (architect-r1 03) |

Freeze the composition tests before installing the routes and hooks. Mutate away the protected registration, restore the lower route cap, or omit the bind error return independently. The matching observation must fail. Keep the Projects 2 outbox-insert fault as the isolated proof. In `TestCreateProjectIntegratedAtomicity` use the disposable post-enqueue bind fault, verify no rows or feed commit, then retry with the same key. (seam 1)

**Design artifact.** The Sprint 5 website section governs project joins. Website owns presentation.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| High-cardinality removal loses project history or fails to commit. | High | Preserve historical identities and use one repository refresh. |
| A signed-out page receives a project update. | High | Reuse the shared watch authorization and verify after ending a session. |
| Browser escaping hits a lower cap before validation. | Medium | Exercise the actual protected handler with escaped JSON and binary. |

**Verify.** After contract generation, the orchestrator runs `deploy/test/with-postgres.sh -- go test -json -count=1 ./src/server/internal/projects -run '^Test(SprintFiveProjectRemoval|ProjectMachineRemoval|ProjectConcurrentOrphanRemoval|ProjectAttachAgainstRemoval|WatchProjects(SnapshotAndChanges|Session)|RepositoryWatchRemovalRefresh|ProjectWatch(Attachment|ExplicitRefresh))$'`. For composition run `deploy/test/with-postgres.sh -- go test -json -count=1 ./src/server/internal/app -run '^Test(ProjectStartupAndFixedRefusals|ProjectStartupRepositoryWatch|CreateProject(ProtectedReadLimit|IntegratedAtomicity)|WatchProjectsProtectedDecode|CreateRepositoryIntegratedReport)$'`. Require an individual pass for each selected test and both removal subcases, no skips and exit zero. A worker can run the Go commands with reachable `LGTM_TEST_POSTGRES`. The paired, browser and process checks run on the host against the scripted agent. (critic-r1 7)

On the host run `deploy/test/with-postgres.sh -- go test -race -count=1 ./src/server/internal/projects ./src/server/internal/api ./src/server/internal/app ./src/linktest`. The paired programs require a state root the worker sandbox cannot provide. A worker can run `go build ./src/server/...` without PostgreSQL. After revision 3 cutover the orchestrator runs `deploy/test/with-postgres.sh -- bash scripts/check-go.sh` with the reviewed `LGTM_LINK_BASE` and records the private stack and owner A22 observations separately.

**Post-build checks.**

| Scenario | Expected observation and proof owner |
|---|---|
| A1 and A19, a lost response, bind fault and one-slot race. | Composition runs the registered tests above. During the race on different repositories observe the second request blocked on the machine row. After commit observe one start and one capacity refusal. Fault and replay variants leave one committed set after a same-key retry. |
| A1 and A17, exact checkout evidence. | Stack Checks proves correct checkout and goal under different same-origin commits and successful reuse after a verified first-commit release. Restore the server before that release after the report was retired. Exact cleanup permits hold release. If verified evidence is gone, the saved baseline stays absent and the changed checkout gets the existing `FOLDER_CHANGED` refusal. (threat-r1 1) |
| A5, A6, A9, A11, A12 and H7, held checkout across restore. | Stack Checks exercises both restores, a lost Welcome, a remaining child and an unoffered start. Only matching confirmation after group exit frees the hold and permits a new start. The unoffered start runs once. Check exact cleanup on an empty client, isolation of another machine’s folder and protection of a successor’s hold. |
| A17 and H5–H8, lost report and retained replay. | Link and Stack Checks observe the actual ledger outcome, no cutoff for lost Welcome or obsolete inventory, and replay winning before fresh cutoff. Without a report the fixed unknown reply appears. A matching report before expiry recovers the same keyed identities after attachment. Expiry leaves no late membership. |
| A17, retained Facts after reconnect. | Link and Stack Checks apply retained root A, then fresh root B or a fresh absent root. No request stores a command using A while freshness is pending. After accepted fresh Facts the command uses B or returns the fixed path refusal. Replace the stream before fresh Facts and repeat. Runner verifies confinement to the opened configured root. |
| A21, open watches and outstanding creation during removal. | Composition and Stack Checks require the live abort, replacement, at most five references, retained project and lead history and a stable keyed result in either report order. The client ends the process on contact. |
| A13 and A22, route boundary and session lifetime. | Composition runs the normal-router body tests above and checks a disallowed origin carrying a valid session. It receives no Projects data. A session ended after a snapshot receives no later project record. The owner’s deployed journey is a separate observation. |
| A15, the credential boundary. | The paired scripted fixture keeps the planted value out of stored data, watches and both logs when it crosses output pieces, appears in a title or makes a reported folder unsafe. Composition uses a fixed diagnostic for a database constraint failure without goal, path or request key. |

**Frozen tests.** Write and freeze the test files before the build. Compile-only stubs may expose a runnable red assertion. Run the same tests on the candidate and on each independent mutation. Record the failed assertion and discard mutations. Preserve Sprint 4 coverage except for the superseded ledger and refresh expectations.

</details>

<details><summary><b>Traceability (gate 4)</b></summary>

**Source universe.** The [running-agent design](../../../docs/specs/2026-11-27-running-an-agent-design.md) supplies its six shared rules sections and Sprint 5. The [history design](../../../docs/specs/2026-11-28-server-authority-on-history-design.md) supplies admission, settlement and H1–H13. The [foundation design](../../../docs/specs/2026-11-25-go-rewrite-foundation-design.md) supplies R1–R11. The [folded contract](../../../.foundry/go-rewrite/results/fold-go-s5-contract-r1.md) supplies the exact names and Projects requests. The [bounded assignment](../../../.foundry/go-rewrite/tasks/plan-go-s5-server-projects.md) supplies the package boundary and acceptance. The [phase 4 build design](../../../docs/specs/2026-11-05-build-loop-design.md#4-build) supplies the frozen test sequence. The [logic review closing list](../../designs/running-an-agent/round-3-logic.md#for-the-plans) and [fit review closing list](../../designs/running-an-agent/round-3-fit.md#for-the-plans) pass verification requirements to the build. The [review-fold task](../../../.foundry/go-rewrite/tasks/fold-go-s5-server-projects-r1.md) supplies the 2026-11-28 orchestrator rulings. The [cross-plan review](../../epics/go-rewrite/sprint-5-seams.md) supplies the shared build requirements. The [decision log](decisions.md) records implementation choices. (critic-r1 8) (seam 1) (seam 7) (seam 11)

The table abbreviates workstream as WS.

| Source item | Workstream | Coverage |
|---|---|---|
| Shared identifiers, Link interface, settlement clocks and replay readiness. | WS-1 and WS-2 | Project and operation identities, machine-lock order, stored commands, settlement and cutoff. Link owns delivery and replay. |
| Shared byte budgets and client filter. | WS-1, WS-2 and WS-3 | Bound goal, path, name, commit and choices and use fixed sentences. Client Runner owns filtering. Link owns encoded envelope validation. |
| Sprint 5 part, website contract, reservation, inventory, states, commands, events and history failure placement. | WS-1, WS-2 and WS-3 | Implement project creation, repository creation, hold, report handling, local operation result and project watch. Agents owns the lead state machine and the thread. |
| Sprint 5 removal, data table, refusals, and folded Projects requests. | WS-1, WS-2 and WS-3 | Items 1–8 cover the owned tables, correlation, rollback, late attachment, repository retention, generated methods and read limit. Composition owns the router. |
| Sprint 5 owner flow, thread items, output, adapter, website and approvals. | WS-3 | The project fields and joins are verified here. Runner, Agents, Website and Stack Checks prove the remaining behavior. |
| History rules, precedence and amendments. | WS-1 and WS-2 | Keep holds during uncertainty. Keep the Sprint 4 folder look behavior. Apply deferred creation results after eligible replay and fresh reconciliation. Preserve the link mismatch refusal in Link. |
| Foundation R1–R8. | WS-1, WS-2 and WS-3 | One package owns its tables. Go interfaces, store writes, shared watch, outbox, durable state and fixed errors follow the reviewed contract. |
| Foundation R9–R11. | WS-1, WS-2 and WS-3 | Keep fixed diagnostics, real PostgreSQL gates and source ownership. Stack Checks owns paired proof. The work uses the repository's own patterns. |
| Both running-agent round-three closing lists. | WS-1, WS-2 and WS-3 | Projects covers atomicity, byte limits and refresh. Paired and browser proofs stay with their owning plans. |
| Bounded assignment, fold rulings and phase 4. | WS-1, WS-2 and WS-3 | Eight sized units with named files, frozen red tests, mutations and separate worker and host gates. Composition owns the registered proof and the orchestrator owns the private-stack cutover. |
| [Cross-plan review](../../epics/go-rewrite/sprint-5-seams.md), assigned disagreements 1, 7 and 11. | WS-1, WS-2 and WS-3 | The setter and command dependency, bounded writes and watch replacement, and the joint candidate have named owners and proofs. (seam 1) (seam 7) (seam 11) |
| Decision log rows 1–27. | WS-1, WS-2 and WS-3 | Scope, implementation choices and explicit deferrals are used below. (seam 1) (seam 7) (seam 11) |

Stack Checks owns the full proofs below. The Projects tests cover the named server subcases.

| Check | Projects test evidence | Full proof for Stack Checks |
|---|---|---|
| A1 | WS-1 and WS-3. Atomic goal, lead, start fields and project watch. | Observe the exact goal once in the chosen directory and mode, output growth and eventual idle. |
| A2 | No direct Projects assertion. | Exercise an immediate answer and end. |
| A3 | No direct Projects assertion. | Exercise accepted messages, active-turn refusal and receipt replay. |
| A4 | No direct Projects assertion. | Exercise exact cancellation, stale turn and withheld prompt. |
| A5 | WS-1. A guarded release needs matching cleanup. | Observe ignored cancellation and child exit before the folder frees. |
| A6 | WS-1. A guarded release needs matching cleanup. | Observe child exit, stopping during start and an offline stop on return. |
| A7 | No direct Projects assertion. | Observe resending an expired stop and process exit. |
| A8 | No direct Projects assertion. | Observe exact-once text after a lost acknowledgement and server restart. |
| A9 | WS-1. Late and duplicate cleanup leaves a successor intact. | Kill the real client in the three windows and observe process-group exit and hold release. |
| A10 | WS-1. The original queued start and hold survive a lost reply. | Kill before send and observe the next process start it once. |
| A11 | WS-1. Failed-held lead still blocks the chosen folder and counts at capacity. | Prove the eight-minute failure, expiry decline, confirmation and release. |
| A12 | WS-1. Only a matching cleanup clears the hold. | Apply a late start against finality and prove the process ends before release. |
| A13 | WS-1. Omission chooses automatic review and an explicit level stays exact. | Observe the mode before the goal and permission-refusal notes. |
| A14 | No direct Projects assertion. | Prove pinned adapter execution under the installed service. |
| A15 | No direct Projects assertion. | Prove filtered output and a withheld unsafe folder. |
| A16 | No direct Projects assertion. | Exercise full-buffer output and the stop note. |
| A17 | WS-2. Name, operation, root, evidence, unknown and manual attachment. | Inspect the real unborn `main` checkout and the outcome after client death. |
| A18 | No direct Projects assertion. | Prove bounded harness descriptions and choice usability. |
| A19 | WS-1. Capacity refusal, including final-held leads, and capacity after release. | Stop the real lead and create another. |
| A20 | No direct Projects assertion. | Exercise the browser's thread revision barrier. |
| A21 | WS-3. Atomic server cleanup, retained project and bounded repository refresh. | Observe final lead, notes, all refreshes and process exit on client contact. |
| A22 | WS-1 and WS-3. The guarded create and project watch expose real identities. | Run the deployed browser and real harness with the owner. |

| Check | Projects test evidence | Full proof for Stack Checks |
|---|---|---|
| H1 | No direct Projects assertion. | Rerun the older-history client reset and fresh reports. |
| H2 | No direct Projects assertion. | Rerun the missing-history-file startup. |
| H3 | No direct Projects assertion. | Rerun the handed versus unhanded scan ledger and wire proof. |
| H4 | No direct Projects assertion. | Rerun the restart command non-repeat proof. |
| H5 | WS-2. Existing missing-look mapping and deferred creation with a known waiting result. | Rerun the real waiting look and extend to the real creation report cutoff. |
| H6 | WS-2. A retained matching creation report wins over the deferred effect. | Rerun actual retained replay, including the creation case. |
| H7 | WS-2. A deferred creation waits for fresh inventory after the ledger outcome. | Raise the old server mark and exercise an unknown held start and its teardown gate. |
| H8 | WS-2. A pending effect survives reopening the same Store. | Confirm first-frame and fresh-inventory gating on redial and no duplicate History failure. |
| H9 | No direct Projects assertion. | Rerun the invalid counter refusals. |
| H10 | No direct Projects assertion. | Rerun the damaged-file stop. |
| H11 | No direct Projects assertion. | Rerun the absence of the obsolete machine warning in the browser. |
| H12 | WS-2. Creation failure stays in the keyed operation reply. | Rerun bell count, retry and expiry, with no new bell kind. |
| H13 | WS-2. A known outcome remains recorded while its creation effect waits. | Exercise both higher thresholds with a real reset and the fresh cutoff. |

**Open questions.** The running-agent design leaves adapter preflight to Client Runner, steering to Sprint 6 and tool sandboxing to the tool-secrets design. The history design settles waiting results. Build the dialog placement and keep the two existing bell kinds. The owner may review the proposed fixed copy. Explicit checkout reverification after a first commit outside confirmed release and identical same-path replacement stay with the orchestrator. (threat-r1 1) (seam 11)

</details>

<details><summary><b>Guardrails triggered (gate 9)</b></summary>

| Repository rule | How this plan satisfies it |
|---|---|
| `AGENTS.md` places the rewritten server in Go and exchange definitions in `src/contracts/`. | Build only in `src/server/internal/projects/`, against the reviewed generated contract. |
| `AGENTS.md` keeps the old engine as a reference and credits copied code. | Reuse existing Projects, Link, Store and Watch patterns. The plan has no copied third-party implementation. |
| `AGENTS.md` records issues and decisions by date and sends finished work through a pull request. | Record planning choices here and route follow-up issues and integration to the orchestrator. The planner writes only its four assigned files. |
| Foundation R3, R4, R5 and R6 govern part boundaries and persistence. | Call Machines, Agents and Link through Go interfaces. Write through Store, serve watches through Watch and send commands through Link. |
| Foundation R8, R9 and R10 govern fixed errors, data and proofs. | Filter at the client boundary, use fixed server sentences and run the database and paired tests in their declared environments. |
| Phase 4 and the epic require frozen tests and team folders. | Hand each builder named Projects files and red assertions. Route composition, client and browser changes to their owners. |
| The owner's 2026-11-28 compatibility decision governs this build. | Start from the normal current migration manifest on a clean database. Revision mismatch uses the existing refusal. |

</details>

<details><summary><b>Execution sizing (gate 10)</b></summary>

| Unit | Work area | Scope | Complexity | Why this complexity | Attack pass | Depends on |
|---|---|---|---|---|---|---|
| 1 | backend | `server/backend` | medium | It extends the schema and existing folder insert to carry checkout evidence. | Yes | None. Land with the composition version assertions. |
| 2 | backend | `server/backend` | medium | It uses the keyed write and machine lock for a single transaction with defined calls. | Yes | 1 and generated contract. Build beside 3 and 4 with fixtures. |
| 3 | backend | `server/backend` | medium | Two callbacks use existing report, repository lock and feed patterns. | Yes | 1. Start beside 2 and 4. Finish the refresh branch after Link 4 stages the context read. (seam 7) |
| 4 | backend | `server/backend` | medium | One new operation reuses the existing write and wait pattern. | Yes | 1 and generated contract. Build beside 2 and 3. |
| 5 | backend | `server/backend` | medium | Correlated creation evidence and ordinary settlement reuse the existing operation write. | Yes | 1, 4, the Link callback types and the staged Link refresh declaration. Build beside 2 and 3. (seam 7) |
| 6 | backend | `server/backend` | medium | One repair cutoff extends settlement and uses the existing paired retirement. | Yes | 5. Build beside 2, 3 and 8’s watch work. |
| 7 | backend | `server/backend` | medium | Existing machine and repository cleanup gets one orphan guard and bounded publication. | Yes | 5 and 6. Land with composition’s removal assertions. |
| 8 | backend | `server/backend` | medium | One typed watch and two source settings reuse the same shared Watch refresh consumer. | Yes | 1 and shared Watch. Start alongside items 2–6. Prove the real removal after 7. (seam 7) |

**Load.** One vendor supplies three planning launches, four plan reviews, eight test writers, eight builders and one post-build reviewer. The 2026-11-26 staffing decision leaves the cross-vendor rule unmet. The orchestrator checks the seventeen remaining launches against the available allowance at dispatch. The assignment supplies no current allowance. (seam 11)

</details>

<details><summary><b>Attack log (gate 7, tier M)</b></summary>

| Round | New findings | Outcome |
|---|---|---|
| 1 | 28 findings before grouping. | The [findings register](attack/round-1-findings.md) records every outcome and reviewer verdict. |
| Cross-plan | Three assigned disagreements. | The [seam report](../../epics/go-rewrite/sprint-5-seams.md) supplies the settlements. Decisions 25–27 record the Projects changes. (seam 1) (seam 7) (seam 11) |

</details>
