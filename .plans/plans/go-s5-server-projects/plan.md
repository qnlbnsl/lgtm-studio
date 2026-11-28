---
topic: go-s5-server-projects
status: attack
tier: M
created: 2026-11-28
updated: 2026-11-28
epic: go-rewrite
---

# The server creates projects and holds their checkouts

## Overview

Sprint 5 lets the owner make a repository by name and start a project lead in a saved checkout. The server stores the goal, the lead and the request to start it together. After a lost reply, the same request can recover the same project.

Two leads in one checkout could write the same files. The server holds the selected checkout while the machine might still be running the lead. If the machine is removed, the project remains in the workspace with its repository and conversation history.

If repository creation may have succeeded, the owner can keep the dialog open or attach the folder after finding it on the machine. A later matching report can settle the original request. The dialog is the proposed place to show that uncertainty after a restore.

## Key decisions

The project uses the saved checkout with the lowest folder identifier on the chosen machine for that repository. The server refuses the request if that checkout is held or unusable. This keeps the existing machine and repository picker sufficient even when the machine has two copies of the repository.

A lead can fail while its process still runs. The checkout remains held until the machine confirms that the process is gone and the start cannot run again, or until the owner removes the machine.

A repository creation request can lose its reply after the folder is made. The original request can recover a later report. If the owner has already attached the folder, both paths return the same saved identities.

Full log → [decisions.md](decisions.md)

## Workstreams

### A project starts in one saved checkout

One database write creates the project, holds the checkout, records the lead and its goal, and queues the start. A retry after a lost reply returns the same project and lead. The build checks that a fault after writing the lead leaves no partial project.

### A repository can be made by name

The server asks the selected machine to create an empty repository directly inside its reported repositories folder. The request can recover a reply after a disconnect or a server restart. The build checks that a delayed reply and a manual attachment converge on one saved folder.

### The workspace follows projects and keeps their history

The project watch shows new projects and their reported branches. Removing a machine frees its checkouts and keeps the projects and the repositories they refer to. A reopened repository watch shows the remaining folders and repositories.

## Rollout order

1. Build against the reviewed revision 3 contract and settle the local Go interfaces with Link and Agents. Install the Projects tables through the normal server startup on a clean database.
2. Exercise project creation, cleanup and repository operations against PostgreSQL. Prove the writes and their rollback before exposing the new routes.
3. Integrate the protected routes, hooks and watches with the other server parts. Exercise the lost-reply, reconnect and removal cases through the assembled server.
4. Run the paired checks with the new client and the browser checks on the integrated stack. The deployed confirmation uses a real machine and its installed Claude Code.

---
<!-- ⛔ implementation details and gate evidence below; owner overview is complete -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

**WS-1: A project starts in one saved checkout**

The server stores the goal and the start together so a second call cannot start a second lead for the same intent. Projects owns the checkout hold. Agents owns the lead and its thread.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 1 | Project identities survive folder removal and the schema can represent an open, deferred, unknown or finished creation operation. | `TestSprintFiveProjectSchema`. |
| 2 | One request writes one project, hold, lead, goal and start. A retry returns the same identifiers and a fault before commit publishes nothing. | `TestCreateProjectAtomicReplay` and `TestCreateProjectRollbackAfterLead`. |
| 2 | The first saved folder is chosen, and readiness, eligibility, reservation, capacity and choice refusals follow the contract. | `TestCreateProjectPreconditions` and `TestCreateProjectMachineLock`. |
| 3 | A matching current start records the branch. A matching cleanup frees the hold and can save the first commit. A stale report leaves a successor's hold intact. | `TestProjectLeadBranch`, `TestReleaseLeadFolderFirstCommit` and `TestReleaseLeadFolderFence`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 1 | Add the schema for projects, holds and creation evidence. | New `src/server/internal/projects/migrations/0002_sprint_five.sql` follows `migrations/0001_projects.sql` at `repository_folders` and `folder_operations`. The existing `migrate.go` exposes `Migrations`. |
| 2 | Create the project and its start under the machine lock. | New `src/server/internal/projects/create_project.go` follows `operations.go` at `runFolderOperation` and `startFolderOperation`. `src/server/internal/store/receipts.go` provides `WriteOnce`. |
| 3 | Record a branch and release a checkout in the report write. | New `src/server/internal/projects/lead_lifecycle.go` follows `reports.go` at `ApplyFolderSeen` and `repositories.go` at `loadRepository`. |

**Item 1. Storage for projects, reservations and creation evidence.** This medium backend item uses the existing numbered schema pattern for three related records. It uses scope `server/backend`. It has no in-plan prerequisite and shares no build files with the other items. It implements foundation R1, R3, R4 and R7 and the Sprint 5 data table for A10–A12, A17, A19 and A21.

Create `src/server/internal/projects/migrations/0002_sprint_five.sql` and `src/server/internal/projects/sprint_five_schema_test.go`. Update the manifest-version assertions in `src/server/internal/projects/migrate_test.go` from 1 to 2. Keep the remaining database observations. Start the Sprint 5 fixture from empty with both numbered source migrations. The existing embedded migration loader discovers the second file by number.

| Record | Storage contract |
|---|---|
| `projects` | Text `id` primary key, `repository_id` referencing `repositories.id` with restricted deletion, text `folder_id`, text `machine_id`, unique text `lead_agent_id`, text `name`, text `goal` and nullable text `branch`. The machine, folder and lead identifiers are durable historical references. Index `repository_id` for the orphan check. |
| `repository_folders` | Add nullable `held_by_agent_id` with a unique partial index for non-null values. Keep the machine and exact canonical resolved-path lookup. Add a selection index on machine, repository and folder identifier in ascending byte order. |
| `folder_operations` | Extend `kind` with `create` and `state` with `unknown`. Persist `requested_name`, `expected_root` and nullable `deferred_outcome`. Only creation rows carry these fields. A creation has no target repository. Open operations have no reply, failure or retention time. Unknown creations have the unknown failure, no reply and a retention time. Pending deferred effects belong to open creations only. Succeeded and failed creations have a retention time. Keep existing inspect and add constraints and their terminal stamping behavior. Scope the removal lookup to this machine's open and unknown rows. |

Write `TestSprintFiveProjectSchema` first. Run the normal migration manifest twice on an empty database and assert the new ledger version, column constraints and existence of the project-to-repository protection. Insert two folder rows and prove one lead identifier cannot hold both. Reject a create without a name or expected root or an unknown operation without retention. Delete a held folder and check that its project's identifiers survive. Initially the new schema assertions fail. This item is risky because the constraints protect durable identity. Independently remove the hold uniqueness check and the repository deletion restriction. The corresponding assertions must fail.

**Item 2. The keyed project write.** This medium backend item composes the existing machine lock, receipt and outbox with three Agents calls. Its scope is `server/backend`. It follows item 1 and the generated contract. Use local interfaces to write its tests while Link and Agents build their implementations. It can build beside items 3 and 4 in separate checkouts. It implements foundation R2–R8 and the Sprint 5 project contract for A1, A10–A13 and A19.

Create `src/server/internal/projects/create_project.go` and `src/server/internal/projects/create_project_test.go`. Update `src/server/internal/projects/service.go` with the two dependencies below. Keep the existing `NewService` signature for existing callers. Composition configures the live dependencies before serving.

```go
type AgentLifecycle interface {
    CountHeldLeads(ctx context.Context, tx *store.Tx, machineID string) (uint32, error)
    CreateLead(ctx context.Context, tx *store.Tx, lead *webv1.Agent, goal string) error
    BindLeadStart(ctx context.Context, tx *store.Tx, agentID, startID string) error
}

type AgentStartGate interface {
    AllowAgentStart(ctx context.Context, tx *store.Tx, machineID string) (bool, error)
}

func (s *Service) WithAgentLifecycle(agents AgentLifecycle, gate AgentStartGate) *Service
func (s *Service) CreateProject(ctx context.Context, req *connect.Request[webv1.CreateProjectRequest]) (*connect.Response[webv1.CreateProjectResponse], error)
```

In the signatures, `webv1` is the generated website package and `linkv1` is the generated machine link package. The proposed Go-only Link method `(*link.State).AllowAgentStart` checks the current approved stream's accepted `AgentStarts` and its configured `link.PartHooks.AllowAgentStart` in the caller's transaction. Link reuses the predicate on `EnqueueCommand` and returns `link.ErrAgentStartsNotReady` when either gate is closed. Keep already queued starts under Link's separate delivery gate. A missing production dependency fails closed. The service constructor is wired before route advertisement.

The protected router authenticates before decoding. Validate canonical version 7 universally unique identifiers (UUIDs) for the machine and repository. Require a nonblank goal of at most 32,768 decoded bytes with valid Unicode Transformation Format in eight-bit units (UTF-8) and no zero byte. Keep the original bytes. Validate a nonempty harness slug of at most 32 bytes and nonempty supplied model and effort identifiers of at most 128 bytes each. The harness uses American Standard Code for Information Interchange (ASCII) letters, digits, dashes or underscores. The choice identifiers use the contract's nonempty UTF-8 text rule. Accept the five defined permission levels or omission. Omission uses `PERMISSION_LEVEL_AUTOMATIC_REVIEW`. An explicit unspecified or unknown value is invalid. Require exactly one valid `Lgtm-Request-Key` of 1–256 bytes before calling `WriteOnce`. An empty key would take the store's unkeyed path. Use caller `owner` from the single-owner session model and procedure `lgtmv1connect.ProjectServiceCreateProjectProcedure`. Encode validated semantic fields with unambiguous length prefixes and explicit optional presence under the store's existing fingerprint version 1. Use the store's cross-procedure key conflict behavior. Discard unknown fields when computing the fingerprint. The receipt contains only the encoded `CreateProjectResponse` with `project_id` and `lead_agent_id`.

On a fresh write, lock the machine with `Registry.Lock` first among domain rows. The store holds the receipt lock before the callback. Resolve the repository under its row lock before checking presence. Require an approved, held connection. Evaluate the start gate next. Then select the first folder matching machine and repository with `ORDER BY id COLLATE "C" LIMIT 1`. Check that its saved resolved path is nonempty, absolute, canonical and within 8,192 bytes. Check that a supplied saved repository first commit fits 128 bytes and the text rules. An absent first commit is valid. The server uses those saved records and leaves disk checks to the runner. A missing or unusable selected folder refuses this request. A held selected folder returns the hold refusal even if a second folder is free. Compare `CountHeldLeads` with the applied machine `Facts.agent_limit`, capped at 64. An absent or zero limit has no slots. The count includes a final lead until release. Then check the supported harness `claude` and validate the current description through `CreateLead`. Agents validates a usable signed-in description and advertised model and effort. An effort without a model names an effort of the default model. A blank choice is invalid at input validation. Projects defines `var ErrLeadChoiceUnavailable = store.NewDomainError("The selected agent choice is not available on this machine.")`. Agents returns it for an unavailable fresh choice.

Allocate the project and lead identifiers with `store.NewID`. Save the project and conditionally hold the one selected folder by its identifier and the machine. Name the project from the first six whitespace-delimited goal words, with one space between them, using the longest complete UTF-8 prefix within 128 bytes. Store the original goal. Pass `CreateLead` a `webv1.Agent` with the IDs, name `Project lead`, role `AGENT_ROLE_PROJECT_LEAD`, state `AGENT_STATE_STARTING`, the normalized permission, the requested harness and optional choices, and `holds_folder=true`. Agents records the first user item, number 1 and turn 1, and the lead's initial thread revision. The public active turn and started time remain absent until the start report.

Enqueue `linkv1.StartAgent` for five minutes through `CommandLink.EnqueueCommand` with `agent_id`, `harness`, `resolved_path`, optional `first_commit`, `permission_level`, optional `model_id`, optional `effort_id` and `goal`. Map the normalized permission to the same named link enum. Give the returned command identifier to `BindLeadStart`. Record one global saved `projects` feed reference keyed by project identifier, and return the two identifiers to the receipt. Agents records the lead and thread changes through the same transaction. A rejected check, failed operation or uncommitted write contributes no domain rows or feed references. A matching receipt bypasses these mutable checks.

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

Write the four tests first using real PostgreSQL, with a signed scripted peer or transaction-bound interface fixtures. A local Projects test may use a deterministic Agents fixture that persists a lead and goal through the given transaction in fixture-owned tables. The assembled test in item 7 uses the real Agents implementation and database tables.

| Test | Initial red assertion and required observation |
|---|---|
| `TestCreateProjectAtomicReplay` | A fresh call must return two nonempty identifiers. Lose the success after commit and reopen the store, then retry after the connection and choices change. Compare both identifiers, goal bytes, lead, first item, hold, one five-minute command and its bound identifier, and one keyed receipt. Include a six-word and multibyte name case, an omitted permission and a distinct explicit permission, model and effort. Assert their exact values and optional presence in the queued start. A different procedure, goal or optional presence under that key is refused. |
| `TestCreateProjectRollbackAfterLead` | Run a failure after lead and goal insertion and after enqueue, using a failing `BindLeadStart` fixture and an independent database observer. Verify the fixture reached the injected fault. Compare the project, lead, item, hold, outbox, receipt and feed against their pre-call values. A clean retry with the same key commits one of each. |
| `TestCreateProjectPreconditions` | Put two folders on the same machine for one repository. Insert them opposite identifier order. Verify the start uses the lower identifier's path and saved commit. Seed the first as held or unusable and leave the second usable. Require the exact refusal without falling through. Include a control on another machine, malformed and missing references, offline, stale or missing inventory, unknown-start cleanup pending, at-limit, a final lead with a hold, a final lead after release, and rejected harness choices. Combine adjacent refusal conditions to pin their precedence and check that refusals leave no rows. |
| `TestCreateProjectMachineLock` | Pause the first create inside its write and run a differently keyed competing create. Observe the second waiting on the machine row. Require one start for the same folder. Repeat on two folders or repositories on the same machine with one slot left and require a capacity refusal on the second. |

This item is risky because two starts in one checkout can write the same files. Independently remove the machine lock, select the second eligible folder if the first is held, bypass the receipt, or detach the lead and goal from the enclosing transaction. Require the corresponding assertions to fail on the same frozen tests.

**Item 3. Branch and release callbacks.** This medium backend item adds two writes with explicit caller correlation and a compare-and-clear hold. Its scope is `server/backend`. It follows item 1 and can build beside items 2 and 4 using saved fixtures. It implements foundation R3, R4 and R7, the reservation rule and the release portions of A5, A6, A9, A11, A12 and A19.

Create `src/server/internal/projects/lead_lifecycle.go` and `src/server/internal/projects/lead_lifecycle_test.go`. Agents defines the following consumer interface. Projects provides it through the matching `*Service` methods.

```go
type ProjectLifecycle interface {
    RecordLeadBranch(ctx context.Context, tx *store.Tx, agentID string, branch *string) error
    ReleaseLeadFolder(ctx context.Context, tx *store.Tx, agentID string, firstCommit *string) error
}
```

Agents calls the branch method only for the first matching current `AgentStarted` that advances the lead from starting. A historical start can bind its producer in Agents, while the project's branch stays as recorded. The branch method looks up the project by lead, stores the optional reported branch and records a saved project reference when the value changes. An absent branch represents a detached checkout. It never derives a branch from the repository's main branch. An unknown project or duplicate unchanged value has no effect.

Agents calls release only after matching the authenticated machine, the lead and its exact start and validating the report's producing run or the authorized later-run cleanup correlation. The release reports are `AgentStartFailed` and `AgentEnded`. Cleanup of an unknown start belongs to Agents and cannot name a Projects hold by folder. Projects finds the project by lead, locks its repository before changing a folder, and changes only the original folder on that machine whose `held_by_agent_id` still equals the lead. It returns successfully without changes after removal or repeated cleanup. Update `Agent.holds_folder` and stop intent in the same write in Agents. No outcome, timer, disconnect, run change, inventory or final state calls release.

A release can carry the first commit observed in the verified initially unborn checkout. Validate a present value as nonempty UTF-8 without zero bytes within 128 bytes. Under the repository row lock, fill `repositories.first_commit` only as part of a matching release when the stored value is absent. An equal value leaves the row unchanged. A conflict or unusable optional value preserves the stored value and still releases a valid hold. Record a saved repository reference only when the commit changes. The next lead sees the committed evidence. Scope the commit write to the same repository as the matching folder. A stale or repeated report cannot change first-commit evidence.

| Test written first | Initial red assertion and required observation |
|---|---|
| `TestProjectLeadBranch` | A stored project must pick up the optional branch within the report write. Inspect the row and one saved reference, repeat the value and check for no duplicate, then verify a separate detached checkout keeps an absent branch. Agents' assembled test proves finality and stale-start fencing. |
| `TestReleaseLeadFolderFirstCommit` | A matching cleanup changes the hold and an absent commit atomically, and emits one repository save. Include equal, absent and conflicting evidence. Inject a failure on the repository update, assert that the hold remains, and retry. |
| `TestReleaseLeadFolderFence` | A matching report releases the first lead. Assign a new lead to the same row, then apply duplicate cleanup and evidence for the old lead, and send cleanup for an unknown lead. The successor hold and saved commit stay intact. Check two different machines with the same resolved path. |

This item is risky because stale cleanup could free a live checkout. Remove the matching-holder condition, move the commit update before the guarded release, or record the repository default branch in place of the report. Run each mutation independently and require its regression to fail.

**Design artifact.** The server behavior comes from the project contract, reservation rules and data table in the running-agent design and the folded contract. The website plan owns screens.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A retry or a second request starts an extra process. | High | The keyed transaction covers the project, goal, hold and outbox. The machine lock orders concurrent writes. |
| A final lead or a report for an earlier start frees the wrong checkout. | High | Agents correlates the report and Projects compares the exact holder inside the same write. |
| The first commit changes outside a confirmed release. | Medium | Update an absent commit only in the guarded release, and cover a conflicting later report. |

**Verify.** The orchestrator runs `deploy/test/with-postgres.sh -- go test -count=1 ./src/server/internal/projects -run 'Test(SprintFiveProjectSchema|CreateProject(AtomicReplay|RollbackAfterLead|Preconditions|MachineLock)|ProjectLeadBranch|ReleaseLeadFolder)'` on the host and requires zero exits and no skipped cases. A worker can run the same package tests with `LGTM_TEST_POSTGRES` when PostgreSQL is reachable. The package tests need no real client. The paired process confirmation stays on the host.

**Rollout detail for steps 1 and 2.** Run the schema manifest on a clean test database before exercising the three callbacks. Confirm the actual inserted start and rollback with the Link and Agents implementations in rollout step 3.

**WS-2: A repository can be made by name**

The operation remains in the database after the caller stops waiting. A completed report can settle the same operation later, including after the owner has found and attached the folder.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 4 | A fresh request saves the expected root and queues one command. An expired wait and a retry leave its identity intact. | `TestCreateRepositoryAdmission` and `TestCreateRepositoryReplay`. |
| 5 | A correlated creation report publishes a repository and folder once. A manual attachment and a delayed success keep the same folder identity and any later hold. | `TestRepositoryMadeEvidence` and `TestRepositoryMadeSharesAttachment`. |
| 5 | History repair preserves the ledger outcome. The operation takes its domain result at the fresh inventory cutoff, and a late report can repair unknown within the retention window. | `TestMakeRepositoryDeferredHistory` and `TestRepositoryMadeRetention`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 4 | Add a keyed creation request and capture the current stream's reported root. | New `src/server/internal/projects/create_repository.go` follows `operations.go` at `runFolderOperation`, `folderRequest.receipt` and `waitFolderOperation`. |
| 5 | Apply creation evidence, settlement and the fresh inventory cutoff. | New `src/server/internal/projects/repository_reports.go` follows `reports.go` at `Service.ApplyFolderSeen`, `Service.SettleCommand` and `Service.attachRepository`. `retire.go` provides `retireOperation`. |

**Item 4. Keyed repository creation request.** This medium backend item extends the existing retained receipt and short-write operation. Its scope is `server/backend`. It follows item 1 and the generated contract. It can build beside items 2 and 3. It implements foundation R2–R4 and R6–R8 and the request side of A17.

Create `src/server/internal/projects/create_repository.go` and `src/server/internal/projects/create_repository_test.go`. Change `src/server/internal/projects/operations.go` and `src/server/internal/projects/errors.go` to share admission, receipt, wait and result decoding. Keep `InspectFolder` and `AddRepository` on their existing request fingerprints, actions, limits and refusal order.

```go
func (s *Service) CreateRepository(ctx context.Context, req *connect.Request[webv1.CreateRepositoryRequest]) (*connect.Response[webv1.CreateRepositoryResponse], error)
```

Validate the machine identifier, the name and the request key. A name is 1–128 ASCII bytes, drawn from letters, digits, dots, dashes and underscores, with `.` and `..` excluded. A malformed machine identifier gives `invalid_argument` with The identifier, turn, or agent choice is invalid. An invalid request key gives `invalid_argument` with The request key is invalid. An invalid name gives `invalid_argument` with The repository name is invalid. Fingerprint the exact machine and name with the existing length-prefixed encoding and procedure `lgtmv1connect.ProjectServiceCreateRepositoryProcedure`. Authentication and the single owner's caller identity follow item 2. `WriteOnceRetained` saves the operation identifier and returns the current operation on replay before checking mutable records. The same key with a different valid body or procedure gets the existing conflict.

For a fresh request lock the machine first, require approved held presence, and read the canonical `Facts.repository_root` for the current approved stream. Machines persists the optional field in the existing facts row. Projects uses it only when the proposed Go-only `machines.Presence.FreshFactsReceived bool` is true. Link clears that signal on admission and sets it on a valid approved Facts event after retained replay for that stream. A later fresh Facts with no root replaces the old root. Existing presence and its website fields retain their current behavior. Missing, stale or unusable root, or a joined child beyond 8,192 bytes, gives `failed_precondition` with The folder path cannot be used. Validate an absolute clean slash path and exact direct child using the `path` package. The server uses path syntax and the machine performs the filesystem check. The request stores the name and root, and enqueues `linkv1.MakeRepository` with `operation_id`, `name` and `expected_root` in the same write, with a 20-second expiry. Save the assigned command identifier on the operation. Return the existing offline and missing-machine replies. The callback does no filesystem work. It returns before the call begins waiting.

Wait outside the write for at most 25 seconds or the request deadline, whichever is sooner. An elapsed wait on an open operation returns `deadline_exceeded` with The machine did not answer the folder request. An open operation remains open. An unknown result returns the fixed unknown sentence immediately. A retried wait uses the saved operation and does not enqueue another command. Normal terminal receipts and retirement keep their shared owner and key semantics.

| Test written first | Initial red assertion and required observation |
|---|---|
| `TestCreateRepositoryAdmission` | An approved connected machine with fresh facts accepts creation and commits the operation, receipt and one 20-second command with the root snapshot. Try missing, old-stream and unsafe roots, the exact joined path limit and one byte over, valid 128-byte and invalid 129-byte names, illegal names and missing machine or connection. Roll back the receipt and command when the operation insert faults. |
| `TestCreateRepositoryReplay` | Use the existing operation wait fixture to expire the first wait while the operation stays open. Close and reopen the store. Change root or presence and replay the original key. It reaches the original operation and creates no additional command. Accept a later stored success under that key and reject a different valid name or procedure. Check the 25-second server limit and a shorter caller deadline without requiring 25 seconds in each case. |

This item is risky because a retry could repeat a disk change. Move the root and connectivity checks ahead of receipt lookup, omit the captured root, or start a separate command on replay. Each mutation must fail its corresponding test.

**Item 5. Creation reports, history cutoff and retention.** This medium backend item uses the existing operation state and path attachment pattern with one deferred domain transition. Its scope is `server/backend`. It follows items 1 and 4 and the Link report and settlement definitions. It can build beside items 2, 3 and 6 after its prerequisites. It implements foundation R3, R4 and R6–R10, A17's server behavior and the Sprint 5 extension of H5, H6, H7, H8 and H13.

Create `src/server/internal/projects/repository_reports.go` and `src/server/internal/projects/repository_reports_test.go`. Update `src/server/internal/projects/reports.go` to reuse the existing resolved-path attachment and distinguish the old kinds. Update `src/server/internal/projects/retire.go` only where needed to preserve immediate creation retention stamps and atomic held-pair expiry. Retain the legacy look outcome behavior in `SettleCommand`.

```go
func (s *Service) ApplyRepositoryMade(ctx context.Context, tx *store.Tx, machineID string, made *linkv1.RepositoryMade) error
func (s *Service) SettleMakeRepository(ctx context.Context, tx *store.Tx, settlement link.Settlement) error
func (s *Service) AgentStartsApplied(ctx context.Context, tx *store.Tx, machineID string, starts *linkv1.AgentStarts) error
```

Link supplies the same machine-locked transaction. Own the following callback behaviors.

| Evidence | Operation transition and observation |
|---|---|
| A report has the wrong machine, operation, command or operation kind. | Consume it without a Projects write. Use all four predicates for an eligible row. |
| An eligible report contains a valid success. | Require its exact stored direct-child path and name, `main` for both branch values, clean true, absent origin and first commit, and remote omitted false. Apply the facts through the same ownership lookup as `AddRepository`, with no target repository. Convert the attachment result to `CreateRepositoryResponse` and persist it in the operation. |
| A correlated success contains contradictory creation facts. | Close the eligible operation with the fixed unusable-path refusal. Leave repository rows intact. Link should route a decodable report with intact correlation even when these domain facts disagree. |
| An eligible report contains a fixed refusal. | Close it with the reported enum's fixed sentence. `NAME_EXISTS` gives `already_exists` with That repository name already exists on the machine. `PATH_NOT_USABLE`, `NOT_READABLE` and `INITIALIZATION_FAILED` give `failed_precondition` with The folder path cannot be used., The folder cannot be read., and The machine could not initialize the repository. respectively. An unspecified or unsupported refusal supplies no evidence. |
| An ordinary settlement is expired or unsupported without a report. | End an open creation as failed with `deadline_exceeded` and The machine did not take the folder command. |
| An ordinary settlement is done, failed, interrupted, timed out or `history_restored` without a report. | End an open creation as unknown with `deadline_exceeded` and The outcome of the folder request is unknown. |
| Link defers a newly settled creation during admission repair. | Keep its ledger outcome. If still open, persist the code in `deferred_outcome`. A report applied before the cutoff wins. If still open when the fresh accepted inventory is applied, clear the marker and make the result unknown. This also applies to a known outcome that Link deferred. Use the ordinary outcome table outside that repair. |
| The machine is removed. | Set open or unknown operations to machine removed, clear deferred state and preserve any existing retention time. Item 6 also covers operations whose ledger already settled. |

Use `attachRepository(ctx, tx, machineID, nil, facts)` for a verified creation, or extract its machine and resolved-path lookup for both callers. A late report uses the operation's saved root even when current Facts names another root. A folder already saved at the exact path returns its identifiers and the current repository projection. Keep the existing origin, branch facts, first commit and hold. A fresh attachment alone records a saved repository change. A replay or reused attachment publishes no duplicate. The report, operation reply, any created records and feed changes commit with Link's mark. Keep unchanged Link ledger outcome and request-key association.

Stamp creation retention on its first transition out of open with the database clock. Preserve that timestamp when unknown resolves to success, refusal or machine removed. Accept a matching report only while open or while unknown with a database time strictly before its first terminal timestamp plus 24 hours. Lock or guard the eligible row before changing the repository. At the logical expiry, ignore the report even if the sweep has yet to run. Retire the operation and held receipt together using `RetireReceipt`. Do not change the settled outbox row, reopen a resolved or removed operation, or repair a retired operation. A later user intent after actual retirement follows the existing new-operation rules.

Apply the cutoff only through `link.PartHooks.AgentStartsApplied`. The Projects callback ignores inventory content and checks deferred rows for the authenticated machine. Link calls it after retained replay and Agents' liveness reconciliation, before committing readiness. Process the affected operations in the existing transaction without publishing a feed reference per operation. Persist pending effects through a lost Welcome, old replayed inventory and restart. H5's Sprint 4 folder look still fails promptly when its covered report is missing and keeps its original no-answer mapping.

| Test written first | Initial red assertion and required observation |
|---|---|
| `TestRepositoryMadeEvidence` | A matching success finishes the operation and publishes both identities. A wrong machine, command, operation or kind has no effect. Cover wrong root, nested child, mismatched name, branch, origin, first commit and cleanliness on correlated success. Cover each fixed refusal and every stated ordinary outcome. Inject a feed or reply-write failure and verify the mark, repository, folder and result roll back before retry. |
| `TestRepositoryMadeSharesAttachment` | Run both orders of delayed success and existing `AddRepository`. The same machine and canonical path yields one folder and one repository. After manual attach, change saved facts and place a hold before sending the old creation report. Replay the original creation key and check that both saved IDs, changed facts and hold survive. Both orders publish one membership save. |
| `TestMakeRepositoryDeferredHistory` | Stage a known waiting result and a handed action with no result on separate operations. Apply the Link settlement hook during history repair and assert that the ledger settles but the domain rows stay open. Reopen the store and deliver a replayed success for one operation ahead of the fresh report. The first result survives, the other becomes unknown once, and an untouched open control stays open. A lost Welcome and repeated or obsolete inventory must leave the marker pending. Pair this with the real Link and History tests. |
| `TestRepositoryMadeRetention` | In a real database prove late success and late refusal just before expiry, preserving the first terminal time and key, and at-expiry refusal of repair with the sweep paused. Race the late report against retirement. Observe a consistent pair and no extra repository or folder. Machine removal prevents a subsequent report from repairing the operation. |

Where another item owns the removal race or Link callback routing, freeze that observation with its fixture in the same integration cycle. This item is risky because a late report could claim an unrelated folder or repeat a creation. Drop a correlation predicate, validate against current rather than captured root, replace facts on an already attached path, reopen expired unknown, or apply the deferred effect at admission. Each independent mutation must fail its named test.

**Design artifact.** The running-agent design's folder operation and history-restored placement sections describe this server behavior. The website plan owns the dialog.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| Loss of a reply creates a second checkout for one intent. | High | Hold the receipt through the operation and converge both attachment paths on the saved identity. |
| History repair reports uncertainty before replay can provide evidence. | High | Preserve the ledger result and defer the domain change to the accepted fresh report. |
| An expired or contradictory report mutates saved repositories. | Medium | Lock the eligible row, use its saved root and retain the first terminal timestamp. |

**Verify.** The orchestrator runs `deploy/test/with-postgres.sh -- go test -count=1 ./src/server/internal/projects -run 'Test(CreateRepository|RepositoryMade|MakeRepositoryDeferredHistory|ProjectFolderSettlement|ProjectReceiptRetention|ProjectReplayRetirementRace)'` on the host and requires zero exits and no skipped cases. A worker can run the same package tests with `LGTM_TEST_POSTGRES` when PostgreSQL is reachable. A scripted stream is sufficient in the package. The host runs the real creation and restore cases.

**Rollout detail for steps 2 and 3.** Use the real signed Link callbacks on the integrated candidate to prove that a settlement and a report reach the intended operation write. The contract's retained replay and cutoff oracles apply after revision 3 activation.

**WS-3: The workspace follows projects and keeps their history**

A project remains readable after its machine goes away. Removing a machine may affect hundreds of repositories, so one refresh tells open repository watches to take a replacement snapshot.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 6 | Removal drops folders and holds, closes open and unknown operations, and keeps project references and repositories with one bounded repository refresh. | `TestSprintFiveProjectRemoval`, `TestProjectMachineRemoval` and `TestProjectConcurrentOrphanRemoval`. |
| 7 | A signed-in stream sees an initial project snapshot and committed saves, including a reported branch, and ends on session expiry. | `TestWatchProjectsSnapshotAndChanges` and `TestWatchProjectsSession`. |
| 7 | The protected registered handler reaches validation on a goal of 32,769 decoded bytes in binary and browser JavaScript Object Notation (JSON). Each valid 32,768-byte goal succeeds. | `TestCreateProjectProtectedReadLimit`. |
| 7 | A retry after a lost success returns the same committed identities, and a fault after real Agents wrote the lead and goal rolls back the whole transaction. | `TestCreateProjectIntegratedAtomicity`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 6 | Close operations and retain any repository with a project when removing a machine. | `src/server/internal/projects/removal.go` at `Service.RemoveMachine` and `deleteOrphanRepositories`. `removal_test.go` provides `TestProjectMachineRemoval` and `TestProjectAttachAgainstRemoval`. |
| 7 | Serve the project watch and prove the app's protected entries. | New `src/server/internal/projects/project_watch.go` follows `watch.go` at `Service.WatchRepositories` and `watchError`. `src/server/internal/api/server.go` contains `NewHandler`. `src/server/internal/api/projects_test.go` contains `TestProjectRouterReadLimit`. |

**Item 6. Machine removal and repository refresh.** This medium backend item extends the existing cleanup and keeps one change-feed reference for affected repositories. Its scope is `server/backend`. It follows item 1 and can build alongside items 2–5. It implements foundation R3, R4, R5 and R7 and Sprint 5 removal in A21.

Change `src/server/internal/projects/removal.go` and `src/server/internal/projects/removal_test.go`. Create `src/server/internal/projects/sprint_five_removal_test.go`. Keep the public hook `func (s *Service) RemoveMachine(ctx context.Context, tx *store.Tx, machineID string) error`. It runs in the one removal transaction owned by Machines. Link can settle pending commands as removed first. The hook also closes open and unknown creations with already settled commands, including deferred operations. Preserve closed successes and refusals. Mark the creation's original terminal time or stamp it with the database clock if absent. Leave other machines' operations intact.

Under the same machine lock, keep the existing ascending repository row lock order before deleting the departing machine's folder rows. Delete an affected repository only if there is neither a saved folder nor a row in `projects` that refers to it. Leave project fields including the original machine and folder IDs, branch, repository and lead intact. No project feed reference is needed when its record has not changed. Record one global `repositories` saved reference with key `refresh` when repository membership changes. This applies to both small and large removals. With Machines' reference and Agents' up to three refresh references, the transaction needs at most five feed references. Agents owns final lead, hold projection, active turn and note changes. Composition invokes both parts inside the same removal and rolls back both on failure.

Write `TestSprintFiveProjectRemoval` first. Seed a held last folder with a project, another affected orphan, a repository with a surviving folder elsewhere and open, unknown, deferred and completed operations. Assert the original project IDs and repository stay, the hold and folders disappear, the unrelated folder stays, and only the true orphan disappears. Check one project-side refresh in single-folder and 254-or-more membership cases. Exercise removal before and after the late creation report, including a settled unknown operation. A fixture-triggered failure rolls back operation changes and folder removal. The new test is red on the missing preservation or refresh observation. Before freezing, update only the superseded per-repository removal reference expectations in `TestProjectMachineRemoval`, `TestProjectConcurrentOrphanRemoval` and `TestProjectAttachAgainstRemoval`. Preserve the rollback, lock-order, event-fence, replay and attach feed assertions. The Projects and assembled watch tests read the replacement snapshot.

This item is risky because an orphan check can remove a live project's repository, and an oversized cleanup can fail the write. Remove the project guard or restore per-repository removal references. Each mutation must fail the history or bounded-feed assertions.

**Item 7. Project watch and assembled entry points.** This medium backend item reuses the authenticated shared watch and exercises the integrated router with database fixtures. Its scope is `server/backend`. It follows items 2, 3, 5 and 6, and composition's router and shared watch support. Test writing for the watch may run alongside item 6. It implements foundation R2, R4, R5 and R8, the watch portions of A1 and A22, and the server record portion of A21.

Create `src/server/internal/projects/project_watch.go`, `src/server/internal/projects/project_watch_test.go` and `src/server/internal/projects/create_project_http_test.go`. Update `src/server/internal/projects/watch.go` to use the shared `watch.Source.RefreshKey` for repositories with value `refresh`. Keep the existing lagged and session-ended status mapping.

```go
func (s *Service) WatchProjects(ctx context.Context, req *connect.Request[webv1.WatchProjectsRequest], stream *connect.ServerStream[webv1.WatchProjectsResponse]) error
```

Use `watch.Serve`, with topic `projects` and empty scope, ordered snapshot by project ID, and load of the current whole project by saved key. Read the snapshot and high-water in one store read. Use `all`, `saved` and `removed_id` with `position` as the generated response shape, including an empty `ProjectList`. Sprint 5 has no project deletion producer. The project watch uses the long-stream deadline, shutdown and per-delivery session recheck of `WatchRepositories`. Use its initial and ended-session sentences and the shared `aborted` lag outcome.

Composition registers the three new exact `lgtmv1connect.ProjectService{WatchProjects,CreateRepository,CreateProject}Procedure` constants once in the existing protected service, and advertises `lgtm.v1.ProjectService` and `lgtm.v1.AgentService` only when served. This item adds the three Service methods in their assigned Projects files via items 2, 4 and 7. The actual router registration takes place in the Agents and composition plan. Add a conditional protected request read cap of 262,144 decoded body bytes for `CreateProject`. Keep the existing caps on other Projects procedures. The binary maximum is 32,772 + 76 + 34 + 262 + 2 = 33,146 bytes. An escaped JSON request with a goal one decoded byte over fits within 6 × (32,769 + 32 + 128 + 128) + 72 + 256 = 198,670 bytes. The semantic validator therefore decides the one-byte-over case through both encodings.

| Test written first | Initial red assertion and required observation |
|---|---|
| `TestWatchProjectsSnapshotAndChanges` | Open a signed-in watch on an empty fixture and require `all` and its snapshot position. Open another with preexisting rows. After each initial snapshot commit a create and a branch report. Require increasing positions and the full matching `Project`, with all four historical join identifiers and the exact goal. After removal reconnect the repository watch and verify replacement records, and ensure the project watch retains the project. |
| `TestWatchProjectsSession` | Reject an unauthenticated watch. End or expire a session after its snapshot and then commit a project change. Require `unauthenticated` with the fixed sentence and no additional project data. Hold a watch past the shared lag bound with separate bounded transactions and require the existing `aborted` mapping. |
| `TestCreateProjectProtectedReadLimit` | Mount the actual protected router with Projects, a real session and a ready machine, and send 32,768 and 32,769 decoded bytes through Protocol Buffers binary, plain JSON and JSON with six-character escapes. Each valid test has a free checkout and capacity. Require success at the exact semantic limit and `invalid_argument` with The goal or message is invalid. one byte over. Check unique keys across independent attempts and no extra row or command on refusal. Cover authentication before decoding and fixed malformed-body refusal. |
| `TestCreateProjectIntegratedAtomicity` | Use real Agents and Link composition and PostgreSQL, with a signed scripted machine. Send a create, lose its first response after commit, then repeat the key and inspect the same project, lead, first goal item and one queued start. In a separate fixture wrap the real `AgentLifecycle` at bind to cause an error after real Agents has inserted the lead and goal and after Link queued the start. Observe rollback in the database and public watches, including no hold, no receipts and no feed change. Retry successfully with the original key. |

This item is risky because an unguarded route can leak history and a shared low cap can reject an otherwise valid goal. Remove session reauthorization or restore the previous cap for `CreateProject`. The frozen tests must detect both independently. Remove the Projects refresh recognition and require the replacement-snapshot observation to fail.

**Design artifact.** The running-agent design's website section defines the joins and visibility. The Website plan owns presentation, including the Define stage and the End result empty state.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| High-cardinality removal loses project history or fails to commit. | High | Preserve historical identities and use one repository refresh. |
| A signed-out page receives a project update. | High | Reuse the shared watch authorization and verify after ending a session. |
| Browser escaping hits a lower cap before validation. | Medium | Exercise the actual protected handler with escaped JSON and binary. |

**Verify.** The orchestrator runs `deploy/test/with-postgres.sh -- go test -count=1 ./src/server/internal/projects -run 'Test(SprintFiveProjectRemoval|ProjectMachineRemoval|ProjectConcurrentOrphanRemoval|ProjectAttachAgainstRemoval|WatchProjects|CreateProjectProtectedReadLimit|CreateProjectIntegratedAtomicity)'` on the host. Require zero exits and no skips. A worker can run the package command with `LGTM_TEST_POSTGRES` when PostgreSQL is reachable. The package uses no installed client or device. The orchestrator runs the browser and real process checks on the host.

**Rollout detail for steps 3 and 4.** Run `deploy/test/with-postgres.sh -- go test -race -count=1 ./src/server/internal/projects ./src/server/internal/api ./src/server/internal/app` on the host after composition. The orchestrator then runs `deploy/test/with-postgres.sh -- go test -race -count=1 ./src/linktest` on the host and records the Stack Checks browser and deployed results. A worker can run `go build ./src/server/...` without PostgreSQL. Paired tests require the host because the client needs a state root whose ownership checks pass. An unset or unreachable database cannot prove the package gates. The orchestrator runs `deploy/test/with-postgres.sh -- bash scripts/check-go.sh` on the host with the reviewed `LGTM_LINK_BASE` after the coordinated revision 3 cutover.

**Frozen tests.** Before implementing each item, write and freeze its test files. Use compile-only method or schema stubs where necessary, and demonstrate the named assertion failure on runnable stubs. Builders compare the same tests and fixtures on the passing candidate. Run each named mutation separately against the frozen tests and record the assertion that fails. Keep the mutation out of the candidate. Existing Sprint 4 coverage remains except for the stated schema-ledger and removal publication assertions.

</details>

<details><summary><b>Traceability (gate 4)</b></summary>

**Source universe.** The [running-agent design](../../../docs/specs/2026-11-27-running-an-agent-design.md) supplies its six shared rules sections and Sprint 5. The [history design](../../../docs/specs/2026-11-28-server-authority-on-history-design.md) supplies admission, settlement and H1–H13. The [foundation design](../../../docs/specs/2026-11-25-go-rewrite-foundation-design.md) supplies R1–R11. The [folded contract](../../../.foundry/go-rewrite/results/fold-go-s5-contract-r1.md) supplies the exact names and Projects requests. The [bounded assignment](../../../.foundry/go-rewrite/tasks/plan-go-s5-server-projects.md) supplies the package boundary and acceptance. The [phase 4 build design](../../../docs/specs/2026-11-05-build-loop-design.md#4-build) supplies the frozen test sequence. The [decision log](decisions.md) records implementation choices.

| Source item | Workstream | Coverage |
|---|---|---|
| Shared identifiers, Link interface, settlement clocks and replay readiness. | WS-1 and WS-2 | Project and operation identities, machine-lock order, stored commands, settlement and cutoff. Link owns delivery and replay. |
| Shared byte budgets and client filter. | WS-1, WS-2 and WS-3 | Bound goal, path, name, commit and choices and use fixed sentences. Client Runner owns filtering. Link owns encoded envelope validation. |
| Sprint 5 part, website contract, reservation, inventory, states, commands, events and history failure placement. | WS-1, WS-2 and WS-3 | Implement project creation, repository creation, hold, report handling, local operation result and project watch. Agents owns the lead state machine and the thread. |
| Sprint 5 removal, data table, refusals, and folded Projects requests. | WS-1, WS-2 and WS-3 | Items 1–7 cover the owned tables, correlation, rollback, late attachment, repository retention, generated methods and read limit. Composition owns the router. |
| Sprint 5 owner flow, thread items, output, adapter, website and approvals. | WS-3 | The project fields and joins are verified here. Runner, Agents, Website and Stack Checks prove the remaining behavior. |
| History rules, precedence and amendments. | WS-1 and WS-2 | Keep holds during uncertainty. Keep the Sprint 4 folder look behavior. Apply deferred creation results after eligible replay and fresh reconciliation. Preserve the link mismatch refusal in Link. |
| Foundation R1–R8. | WS-1, WS-2 and WS-3 | One package owns its tables. Go interfaces, store writes, shared watch, outbox, durable state and fixed errors follow the reviewed contract. |
| Foundation R9–R11. | WS-1, WS-2 and WS-3 | Keep fixed diagnostics, real PostgreSQL gates and source ownership. Stack Checks owns paired proof. The work uses the repository's own patterns. |
| Both running-agent round-three closing lists. | WS-1, WS-2 and WS-3 | Projects owns the lost create reply, rollback, watch reuse and server-side byte cases. The other plans own permits, client replay and filesystem proof, adapter preflight, output, sample views and browser controls. |
| Bounded assignment and phase 4. | WS-1, WS-2 and WS-3 | Seven sized units with named files, frozen red tests, mutations and separate worker and host gates. |
| Decision log rows 1–15. | WS-1, WS-2 and WS-3 | Scope, implementation choices and explicit deferrals are used below. |

The next two tables distinguish package observations from the full end-to-end checks. Stack Checks runs the full approved Sprint 5 set and reruns or coordinates the existing History suite even when a Projects test proves a server subcase.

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
| H8 | WS-2. Pending effects survive a lost Welcome and obsolete inventory. | Confirm first-frame and fresh-inventory gating on redial and no duplicate History failure. |
| H9 | No direct Projects assertion. | Rerun the invalid counter refusals. |
| H10 | No direct Projects assertion. | Rerun the damaged-file stop. |
| H11 | No direct Projects assertion. | Rerun the absence of the obsolete machine warning in the browser. |
| H12 | WS-2. Creation failure stays in the keyed operation reply. | Rerun bell count, retry and expiry, with no new bell kind. |
| H13 | WS-2. A known outcome remains recorded while its creation effect waits. | Exercise both higher thresholds with a real reset and the fresh cutoff. |

**Open questions.** The adapter preflight is for Client Runner. The disposition of a result waiting on lost events is answered by the 2026-11-28 history design and its contract fold. Projects applies the creation and look consequences in item 5. Steering during an active turn goes to Sprint 6. The foundation's Claude Code sandbox and the later tool-secrets design remain open outside Projects. The other foundation questions about harness sandboxes and investigation-agent access are also outside this work. The placement of the restored creation error remains the proposed dialog placement while the owner considers the bell. The new fixed sentences remain proposed copy. The fold's follow-up on an identical replacement at the same checkout path stays with the orchestrator.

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
| 1 | backend | `server/backend` | medium | It extends an existing schema with related constraints and independent database assertions. | No | None. |
| 2 | backend | `server/backend` | medium | It uses the keyed write and machine lock for a single transaction with defined calls. | Yes | 1 and generated contract. Build beside 3 and 4 with fixtures. |
| 3 | backend | `server/backend` | medium | Two callbacks use existing report, repository lock and feed patterns. | Yes | 1. Build beside 2 and 4. |
| 4 | backend | `server/backend` | medium | One new operation reuses the existing write and wait pattern. | Yes | 1 and generated contract. Build beside 2 and 3. |
| 5 | backend | `server/backend` | medium | One new report type extends the existing operation's state and retention. | Yes | 1, 4 and Link callbacks. Build beside 2, 3 or 6 when available. |
| 6 | backend | `server/backend` | medium | Existing machine and repository cleanup gets one orphan guard and bounded publication. | Yes | 1. Build beside 2–5. |
| 7 | backend | `server/backend` | medium | Shared watch and protected router fixtures cover three integrated entry points. | Yes | 2–6 and Agents composition. Start independent watch test writing beside 6. |

**Load.** Budget one planner, four plan review seats, seven test writers, seven builders and one post-build reviewer for twenty launches from one vendor. The owner decided on 2026-11-26 that these roles use the same vendor, so the cross-vendor rule is unmet. The orchestrator compares the remaining nineteen launch seats with the actual available allowance at dispatch and stages any excess. The assignment supplies no current allowance. The `server/backend` scope checker passed at planning. The orchestrator owns scope updates and dispatch.

</details>

<details><summary><b>Attack log (gate 7, tier M)</b></summary>

| Round | New findings | Outcome |
|---|---|---|
| 1 | Pending. | The bounded planner assignment ends after the pre-review self-check. The orchestrator runs review and records findings and dispositions in this round. |

</details>
