---
topic: go-s5-server-agents
status: attack
tier: M
created: 2026-11-28
updated: 2026-11-28
epic: go-rewrite
---

# The server runs the first project lead through its machine

## Overview

Sprint 5 will let the owner start a real project lead from the website and see its answer grow in the lead column. The server will keep the goal, conversation and controls in PostgreSQL. A signed-in owner can send a follow-up, cancel a specific reply or stop the lead. The server will supply the choices available on each machine and the data that tells the Machines page how many slots are in use.

A disconnected or restored machine may still have a process in a checkout. The server will keep the checkout reserved until the machine confirms cleanup or the owner removes the machine. On reconnect, a report of held starts lets the server find a process it no longer knows about and ask for cleanup before accepting a new start there. Planned checks cover a lost response, repeated stop attempts and reports that arrive after the lead has failed.

## Key decisions

Projects owns the saved checkout and its reservation. Agents owns the lead and conversation. They write the project, first message, reservation and start in the same transaction. The website follows thread revisions so it can show the end of the answer before it shows the lead as idle.

When a restore makes the outcome of an action uncertain, the lead and conversation carry the proposed feedback. The bell continues to show failed scans and restarts. The decision on whether the new feedback should appear there too is still open. The fixed sentences are proposed copy.

Full log → [decisions.md](decisions.md)

## Workstreams

### The server records each lead and its conversation

The project start creates its lead and first message together. The server records output in order and accepts matching cleanup evidence before releasing the checkout. After machine removal, the project and conversation remain visible as history.

### The owner can send a message, cancel one reply and stop the lead

Retries return the first response. Cancellation names one reply. A stop requested while the machine is offline remains pending until the machine returns and confirms cleanup. A reconnect reconciles the machine's report before the server accepts new starts.

### The website follows available choices, thread updates and agent capacity

A signed-in website can follow leads, choices and the newest window of a conversation. Its separate lead and thread streams agree about when the answer is complete. The shared startup runs the new services and database setup before the server begins accepting requests.

## Rollout order

1. Land the reviewed contract and generated code. Wire the plan's precise transaction boundaries with the Link and Projects teams.
2. Build the durable records, reports and commands under the existing server guards. Add the choices, watches and startup wiring. Verify each work item with its frozen checks.
3. Integrate the client and server revision together with the current paired fixtures. Run the complete database-backed gate on the reviewed revision.
4. Run the paired, browser and deployed checks on the host. The deployed owner journey proves a real lead can answer, take a second message, cancel, reload and stop.

---
<!-- ⛔ implementation details and gate evidence below; owner overview is complete -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

The [Sprint 5 design](../../../docs/specs/2026-11-27-running-an-agent-design.md) gives checks A1–A22. The [History design](../../../docs/specs/2026-11-28-server-authority-on-history-design.md) takes precedence and gives checks H1–H13. The [contract fold](../../../.foundry/go-rewrite/results/fold-go-s5-contract-r1.md#names-the-other-plans-of-sprint-5-build-against) fixes the Protocol Buffers names, limits and refusal sentences. The generated website and link packages are called `webv1` and `linkv1` below. An identifier is a canonical lowercase version 7 universally unique identifier (UUID). Text lengths count bytes in Unicode Transformation Format, eight-bit (UTF-8). JavaScript Object Notation (JSON) means the generated Protocol Buffers JSON encoding. Workstream (WS) labels identify the implementation evidence below.

**Build evidence.** Each named test is written against the design before the implementation. Use compiling stubs if a symbol is new. Record an initial failure on the named observation, freeze the test files, then run the green case and each isolated mutation against the candidate. Use real PostgreSQL through `storetest.NewDatabase`. A transactional seam stub can supply link or project callbacks in a domain test, with observable state or errors. An integrated test uses the real services and a signed machine peer to prove routing. A peer fixture is suitable for controlled report order and never stands in for the real client in a Sprint check. Use a controlled database time or a passed sweep time with synchronization barriers where the test depends on ordering. Confirm the named tests actually ran. A skipped database test supplies no evidence.

**WS-1. The server records each lead and its conversation**

The project write gives the lead an identity, a reserved checkout and its first turn. The server then records exactly which process produced the answer and whether the machine confirmed that it can release the checkout.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 1 | A fresh schema builds and one mutation can store the lead and goal, bind its start, commit its feed and count its occupied slot. An aborted write leaves none of those records. | `TestAgentsMigration`, `TestLeadCreationAtomic` and `TestCountHeldLeads`. |
| 2 | A matching report can advance the lead or clear the reservation. Older reports preserve final state. Removing a machine retains the conversation and commits a bounded refresh. | `TestLeadReportLifecycle`, `TestLeadReleaseTransaction`, `TestLeadRunPromotion` and `TestAgentRemovalProjection`. |
| 3 | Stored output grows by verified offsets and tool revisions. Duplicate and conflicting reports preserve accepted content. | `TestLeadOutputText`, `TestLeadOutputIdentity` and `TestLeadOutputToolAndNote`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 1 | Add the owned schema and the lead creation and counting boundary. | New `src/server/internal/agents/migrate.go` and companions follow `src/server/internal/projects/migrate.go`, `Migrations`, and `src/server/internal/projects/migrations/0001_projects.sql`. Use `src/server/internal/store/feed.go`, `Tx.RecordOnce`. |
| 2 | Apply start, terminal and run evidence and perform the Agents side of removal. | New `src/server/internal/agents/reports.go` and `removal.go` follow `src/server/internal/projects/reports.go`, `ApplyFolderSeen`, and `src/server/internal/projects/removal.go`, `RemoveMachine`. Use `src/server/internal/link/parts.go`, `RunChange` and `PartHooks`. |
| 3 | Persist ordered text, tool state and refusal notes. | New `src/server/internal/agents/output.go` follows the report-write pattern of `src/server/internal/projects/reports.go`, `ApplyFolderSeen`. Use the thread append and correlation boundary from items 1 and 2. |

**Item 1. The lead, first turn and occupied slots.** Backend, medium, scope `server/backend`. A single migration and the existing Store write pattern cover one part's records. This item needs the generated contract and can start beside items 7's Machines work, 8's shared Watch work and 9's router tests. It covers the Sprint 5 website record, storage and creation sections and the server portions of A1 and A19.

Create `src/server/internal/agents/{migrate.go,service.go,lead.go,thread.go,models.go,records_test.go}` and `src/server/internal/agents/migrations/0001_agents.sql`. The constructor is `agents.NewService(db *store.Store, sessions *auth.Sessions, registry *machines.Registry, commands CommandLink, projects ProjectLifecycle, follower *store.Follower, shutdown context.Context) *Service`. Its `CommandLink` uses the existing signatures `EnqueueCommand(context.Context, *store.Tx, string, *linkv1.Command, time.Duration) (string, error)` and `Presence(context.Context, machines.Querier, []string) (map[string]machines.Presence, error)`. `agents.Migrations() store.Migrations` embeds its numbered schema. The Service has immutable dependencies. Domain state belongs in PostgreSQL.

| Agents table | Columns and invariant |
|---|---|
| `agents` | `id`, `project_id`, `machine_id`, `name`, `harness`, `model_id`, `effort_id`, `permission_level`, `state`, `created_at`, `start_id`, `run_id`, `session_id`, `mode_id`, `active_turn`, `last_turn`, `holds_folder`, `failure_reason`, `failure_before_start`, `started_at`, `last_output_at`, `last_item_number`, `thread_revision` and `state_thread_revision`. Uniquely index the project and nonempty bound start. Index by machine, and by the starting deadline for the sweep. Role is always `AGENT_ROLE_PROJECT_LEAD`. Foreign references to other parts are historical identifiers. |
| `thread_items` | `agent_id`, `number`, `turn`, `began_at`, `revision`, `kind`, `text`, `tool_title`, `tool_status`, `tool_revision`, `note_kind` and `note_subject`. The primary key is `(agent_id, number)`. A user item satisfies `number = turn` and is the durable record of a known turn. Keep thread records on machine removal. |
| `thread_output_items` | `agent_id`, `item_id`, `start_id`, `run_id`, `turn`, `kind` and nullable `item_number`. The primary key is `(agent_id, item_id)`. This also retains a first valid identity seen at a gap before there is a rendered item. |
| `harness_choices` | `id`, `machine_id`, `harness`, `present`, `describe_command_id` and `result`. The machine and harness pair is unique. Store a validated website description or refusal and distinguish discovered but pending from absent. |
| `agent_stop_intents` | `machine_id`, `start_id`, `agent_id`, `owner_requested_by`, `requested_at`, `unknown_start` and `command_id`. One row per machine and start. The nullable command identifier points to the one unsettled stop. An unknown start may have no Agents row. |
| `agent_deferred_settlements` | `machine_id`, `command_id`, `agent_id`, `start_id`, `turn`, `kind`, `outcome` and `recorded_order`. The primary key is `(machine_id, command_id)`. Read by machine in recorded order. This holds domain work only. Link owns the ledger outcome. |

Use named checks for positive signed database counters, valid state and kind combinations, and a unique owner of each output item. Use only Agents-owned foreign keys. Allocation of an item increments both counters and allocation of an item revision increments only the revision counter. Use checked signed 64-bit arithmetic and fail the write without changing a committed counter if its space is exhausted. A state transition or cleanup changes the stored current agent and captures the current thread head as its state barrier. `Agent.thread_revision` projects that barrier. Accepted output changes `last_output_at` and emits the Agent update while preserving the existing state barrier. Changes use the same Store transaction as records. Add an Agent save on topic `agents` with empty scope and the agent identifier as key. Thread item changes use topic `agent_thread`, agent identifier scope and `<item-number>/<thread-revision>` in positive decimal. Use `Tx.RecordOnce` for identical Agent references in one write.

**The two directions between Projects and Agents.** Projects declares `projects.AgentLifecycle`. Agents implements the following methods on `*agents.Service`. The caller supplies a transaction already holding the machine row lock.

~~~go
CountHeldLeads(ctx context.Context, tx *store.Tx, machineID string) (uint32, error)
CreateLead(ctx context.Context, tx *store.Tx, lead *webv1.Agent, goal string) error
BindLeadStart(ctx context.Context, tx *store.Tx, agentID, startID string) error
~~~

Projects allocates both identifiers, resolves the permission default to `PERMISSION_LEVEL_AUTOMATIC_REVIEW`, writes project and folder hold, and passes the chosen harness and optional values to `CreateLead`. `CreateLead` uses the latest usable machine choice after the preceding Projects checks. It inserts the lead as `STARTING` with `holds_folder=true` and turn 1 active. It appends the goal verbatim as user item 1 at revision 1 and publishes the Agent barrier. Use the same database transaction timestamp for project and lead creation so the start deadline is the same. Projects stores the authorized `StartAgent` and calls `BindLeadStart` using the returned command identifier. Bind once. The same binding is harmless and a different binding fails the write. Projects returns both identifiers in the stored receipt. `CountHeldLeads` includes starting, working and idle and every final lead still holding the folder. A final lead contributes zero when its hold is clear. Unknown starts are handled by the admission gate.

Agents declares `agents.ProjectLifecycle`. Projects implements the methods below. Only current start evidence can write the branch. Only correlated release evidence triggers the release call. The caller passes the same machine-locked transaction that applies the report. A database failure aborts the full write.

~~~go
RecordLeadBranch(ctx context.Context, tx *store.Tx, agentID string, branch *string) error
ReleaseLeadFolder(ctx context.Context, tx *store.Tx, agentID string, firstCommit *string) error
~~~

Projects alone changes the reservation row. Agents clears its `holds_folder` projection after the release call succeeds. Projects matches the saved hold to the lead and updates first-commit evidence only in that release transaction. Absent evidence preserves the saved value. Equal evidence is idempotent. A contradiction preserves the saved identity and still permits release of the correctly correlated hold. Use a fixed diagnostic. Machine removal clears the projection and deletes live folders through the two parts' removal callbacks.

**Tests written first in `records_test.go`.** `TestAgentsMigration` expects the six tables and keys on a blank PostgreSQL database, rejection of a second start binding or invalid counters, and repeat startup that preserves an inserted lead and turn. Its first failure is the missing schema. `TestLeadCreationAtomic` calls the real lifecycle methods in one machine-locked write with a seeded usable choice. Assert the exact starter record, references and verbatim goal, then force an error after binding and inspect committed data and feed from a second connection. Its first failure is the missing linked initial record. `TestCountHeldLeads` seeds two machines and each state, including a failed held lead and a stopped free lead. Expect the exact count on each machine and a decrease only when the failed hold clears. Its first failure is the missing count.

**Ordering mutations.** Bind a second start over the first, use item zero for the initial goal, or exclude a failed held lead from capacity. Require the matching test to fail independently.

**Item 2. Start, turn end, cleanup, run change and removal.** Backend, medium, scope `server/backend`. It implements the bounded lifecycle reducer and release callbacks on the existing machine-locked report path. It follows item 1 and can run beside items 3 and 7 using the row schema. It covers the Sprint 5 identifier, finality, event, reservation and machine-removal sections and portions of A1, A2, A4–A6, A9–A12, A19 and A21.

Create `src/server/internal/agents/{reports.go,removal.go,reports_test.go,removal_test.go}`. The callbacks are methods on `*agents.Service`. They take `(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.<Report>) error` for `ApplyAgentStarted`, `ApplyAgentStartFailed`, `ApplyTurnEnded` and `ApplyAgentEnded`. `RunChanged(ctx context.Context, tx *store.Tx, change link.RunChange) error` and `RemoveMachine(ctx context.Context, tx *store.Tx, machineID string) error` consume the lifecycle hooks. Build in order on the authenticated machine, exact agent and start, then the producing run and turn for reports that require them. A stale or foreign correlation consumes the event without a domain write. A Store or callback error rolls back event application and its mark.

| Evidence | Effect of applying it |
|---|---|
| `AgentStarted` | On a starting lead bind the first run, set the server persistence time, session and actual optional model, effort and mode. Transition to working with turn 1 and call `RecordLeadBranch` with the reported branch or absence. For a final lead with valid previously unseen start evidence, bind the producing run and turn 1 for historical output. Preserve failure phase, state, active turn, branch, stop intent and hold. A repeat preserves the first binding and a conflicting producer changes nothing. |
| `AgentStartFailed` | A matching failure before applied start gives the same-named `AGENT_FAILURE_REASON_` with `before_start=true` while the lead is starting. Close its active turn using `THREAD_NOTE_KIND_AGENT_FAILED`. A confirmed owner stop during startup is handled by `AgentEnded` as the stop report. Matching release evidence for a final lead only clears its hold and stop intent. A start failure incompatible with an already applied live start is stale. |
| `TurnEnded` | Require the bound producer and exact active turn. Make the lead idle and clear that turn. `FINISHED` adds no note. `CANCELLED`, `REFUSED`, `NO_USAGE_LEFT` and `SIGNED_OUT` use the corresponding note kinds. `FAILED` uses `THREAD_NOTE_KIND_TURN_FAILED`. Preserve the durable turn-opening item for later known-turn cancellation. Keep a pending owner stop while idle. |
| `AgentEnded` | A live lead with owner intent becomes stopped. Use `THREAD_NOTE_KIND_AGENT_STOPPED` on the active or last turn, including turn 1 at startup. Otherwise fail it with the matching reason, mapping unrequested `STOPPED` to `PROCESS_ENDED`. Use `CLIENT_RESTARTED` when indicated or `AGENT_FAILED` for another failure ending an active turn. Derive the failure phase from applied start evidence. A final lead receives release only. |
| Either release report | Accept qualifying evidence from the producing run or a verified cleanup report from a newer run. Match the machine, agent and start, and check the report's allowed reason and optional first-commit shape before calling Projects. Cleanup from a new run creates no producer binding. If the exact tuple matches an unknown-start intent, close that intent only. It has no saved folder to release. In other cases apply Projects release, clear the projection and close the corresponding stop intent in one write. A repeat with an already released hold changes nothing. |
| `RunChanged` | Fail previously bound working and idle leads on earlier runs with `AGENT_FAILURE_REASON_CLIENT_RESTARTED`. Add `THREAD_NOTE_KIND_CLIENT_RESTARTED` to the active or last turn, clear the active turn and retain the hold. Record automatic stop intent for cleanup. Starting leads with no applied start, final leads and a same-run reconnect keep their state. |
| Machine removal | Link settles commands as removed and calls both parts in one write. This callback preserves stopped leads and marks other leads failed with `MACHINE_REMOVED`. It preserves a failure's recorded phase if already final. Close any active turn with `AGENT_FAILED`. Clear holds, stop intents, choices and deferred effects. Keep agents and thread history. Use one global saved `!refresh` reference per affected topic `agents`, `harness_choices` and `agent_thread`. An item changed here advances the thread and state revisions and uses the global thread refresh in place of an individual reference. Projects supplies one global repositories refresh and Machines supplies its removal reference. |

Use the common thread writer with an explicit removal path that updates item counters but suppresses per-item and per-Agent feed references until the global refresh is recorded. Use constant feed size even for a long agent history or many folders. Keep the former machine identifier on historical records. Machine removal is the explicit final-reason exception in the design. It never moves a final agent into a live state.

**Tests written first.** `TestLeadReportLifecycle` in `reports_test.go` commits a start, text fixture and immediate turn end, then repeats old start and end reports with a newer active turn. Assert the branch, timestamps, fixed note mapping, and stale-turn no-op. Repeat with late matching and conflicting starts after the eight-minute failure, and assert the original state, phase, branch, hold and intent. `TestLeadReleaseTransaction` in that file exercises each release report, incorrect machine and start, same-run and newer-run proof, stopped with owner intent, unrequested STOPPED, cancel ignored, and first commit. Force `ReleaseLeadFolder` to fail once and verify no domain or feed change commits. Retry the same report and observe the committed release. Item 9 checks the actual event mark. Compare matching and conflicting committed first-commit evidence in the Projects integration. `TestLeadRunPromotion` observes an applied old-run start followed by promotion, failed old live leads, an untouched unbound start, a same-run reconnect and a later cleanup that preserves the restarted reason. `TestAgentRemovalProjection` in `removal_test.go` seeds multiple active and already final leads, choices, stops and pending effects. Assert preserved thread and identifiers, exact terminal states, absent holds and no more than three global Agents references. Each test is initially red on the missing transition, transactional release, run failure or refresh.

**Ordering mutations.** Release without the start match, let a late start publish working, bind a cleanup run as producer, or use per-agent removal references. Require the corresponding protected observation to fail independently.

**Item 3. Thread output.** Backend, medium, scope `server/backend`. Idempotent appends and validated tool replacement use a small report reducer and the item writer. Requires item 1. It can be implemented next to item 2, using seeded persisted bindings to keep the two report files independent. It covers the Sprint 5 output and item rules and the server portions of A1, A2, A8, A12, A13, A15 and A16.

Create `src/server/internal/agents/{output.go,output_test.go}`. `ApplyThreadOutput(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.ThreadOutput) error` accepts the matched machine, start, bound run, existing user turn and valid typed part. First valid identity binds the runner item identifier to start, run, turn and kind. A valid text piece at offset zero creates the rendered item. Apply only an exact append through byte 32,768. Use checked offset and length comparisons before slicing. A piece may contain at most 16,384 bytes. Reject an empty piece, conflicting identity or excess stored length. Use the already filtered, valid text bytes for comparison. An identical contained piece is a no-op. Another offset mismatch preserves the stored text and appends `THREAD_NOTE_KIND_OUTPUT_MISSING` on the same turn. A fresh valid offset-zero piece can fill an item first seen at a gap. Keep the highest valid positive tool revision. Repeat the same revision and value as a no-op. A conflicting equal revision emits a fixed diagnostic and keeps the stored tool. Map `PERMISSION_REFUSED` output to the same-named thread note and retain only its masked subject. Enforce the 512-byte tool title and the 1,024-byte note subject caps. Runner handles character replacement and filtering before Link numbers output. Agents preserves exact valid data and emits fixed diagnostics without raw output.

Accept correlated historical output after finality or an earlier turn's end. It may update the text, tool, note and output persistence time. It never changes the terminal state barrier or turns a late output into new actionable work. An ordinary report uses one item feed reference and an Agent save when its public output time changed.

**Tests written first in `output_test.go`.** `TestLeadOutputText` uses 16,383 single-byte characters followed by a four-byte character and one single-byte character. Assert exact valid append positions and a second fixture crossing the 32,768-byte item limit using a new item identifier. Feed duplicate bytes, mismatched contained bytes, overlaps, gaps, a piece one byte over and a stored-total overflow. Assert exact final text, revisions and absence of false growth on repeat. `TestLeadOutputIdentity` exercises a gap on first sight, a valid recovery to that item, wrong run, start, machine, turn or kind, and late output after finality. Assert the retained binding and no state revival. `TestLeadOutputToolAndNote` sends revisions 2, 1, equal identical, equal conflicting and 3. Observe only two revisions of the rendered tool and an independently masked refusal note. Reject a title or subject one byte over the field size. The first failures are missing stored content, enforced identity and tool revision respectively.

**Ordering mutations.** Treat offsets as character counts, let a duplicate append a second time, or replace the highest tool revision with a lower one. The associated output test must fail.

**Design artifact.** The Sprint 5 sections on agent state and thread items are the brief for the server records. The approved website layout is implemented by the Website plan.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A failure frees a checkout that might still be in use. | High | Keep the hold through inference and settlement. Release under the machine lock with exact cleanup correlation and transactional Projects updates. |
| A late report overwrites a final state or changes a newer turn. | High | Match the start, producer and turn. Preserve first binding and use focused late-report assertions. |
| A long stream duplicates text or moves the barrier ahead of an unseen thread change. | High | Compare exact bytes, keep ordered revisions and send the saved item through the common Watch. |

**Verify.** The orchestrator runs `deploy/test/with-postgres.sh go test ./src/server/internal/agents -run 'Test(AgentsMigration|LeadCreationAtomic|CountHeldLeads|LeadReportLifecycle|LeadReleaseTransaction|LeadRunPromotion|AgentRemovalProjection|LeadOutput)' -count=1 -v` on the host and verifies that the named cases pass without database skips. A worker can compile the package with `go test ./src/server/internal/agents -run '^$'`. Physical process and guard evidence is part of the Stack checks in rollout step 4.

**WS-2. The owner can send a message, cancel one reply and stop the lead**

The server accepts each deliberate action once. It keeps the owner's stop even if a connection or a command result is lost. The next connection supplies evidence about what the machine still holds.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 4 | Requests use canonical identities and stable replies. A cancellation can affect only the named turn. An offline stop persists. | `TestAgentSendReceiptAndPrecedence`, `TestAgentCancelExactTurn` and `TestAgentStopIntentReceipt`. |
| 5 | Ordinary results follow their command's evidence rules. Overdue starts fail while still held, and settled stop attempts are replaced until cleanup. | `TestAgentCommandOutcomeMatrix`, `TestAgentStartDeadline` and `TestAgentStopReplacement`. |
| 6 | Fresh held starts reconcile and then consume deferred effects in one write. A rollback or lost Welcome cannot clear the hold or make the domain apply a settlement twice. | `TestAgentStartsReconcile`, `TestAgentHistoryCutoff` and `TestAgentHistoryFanout`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 4 | Accept keyed message, cancellation and stop requests. | New `src/server/internal/agents/actions.go` follows `src/server/internal/projects/operations.go`, `runFolderOperation` and `folderRequest.receipt`. Use `src/server/internal/store/receipts.go`, `Store.WriteOnce`. |
| 5 | Implement ordinary settlement and the Agents sweep. | New `src/server/internal/agents/settlement.go` and `sweep.go` follow `src/server/internal/link/outbox_result.go`, `finishCommand`, and `src/server/internal/link/outbox_sweep.go`, `RunCommandSweep`. |
| 6 | Implement current inventory and deferred history effects. | New `src/server/internal/agents/inventory.go` and `history.go` use `src/server/internal/link/history_admission.go`, `reconcileHistory`, and `src/server/internal/link/admission.go`, `promoteRun`. |

**Item 4. Send, cancel and stop requests.** Backend, medium, scope `server/backend`. Three small methods share one receipt pattern and the named domain transitions. It depends on items 1 and 5 and can run beside item 6. It covers the Sprint 5 website call, turn identity, refusal and command sections and the server portions of A3, A4 and A6.

Create `src/server/internal/agents/{actions.go,errors.go,actions_test.go}`. Implement the three generated unary handler signatures on `*agents.Service`. Router authentication establishes the owner before decode. A direct service invocation also requires `api.SessionVerifier`. Validate the decoded request and exactly one nonempty `Lgtm-Request-Key` field before any mutable reference. Apply existing Store text and 256-byte key checks. Hash the decoded values, excluding unknown wire fields. Use the authenticated single owner principal `owner` and generated procedure name in the Store fingerprint identity. Keep stable semantic fingerprints across binary and JSON. Return the matching committed receipt before the mutable checks, including after disconnect, removal, turn completion or a lost response. A key already used for different caller-scoped intent gets the fixed conflict. Only successful replies have receipt bytes.

A fresh write resolves the agent and its immutable machine identifier. Read that identifier before taking any write lock. Lock the machine first, then reread the agent in the same transaction. Check approval and current held presence for Send and Cancel. The owner may record Stop while disconnected. The agent can be historical after removal. Fresh online actions then return the missing-machine error, and a fresh Stop on an already final historical lead gives the agent-ended refusal. Receipt lookup precedes both paths.

| Method | Checks after receipt and effect |
|---|---|
| `SendMessage` | Check connectivity, then final, stopping, starting and active turn in the specified order. Text must be valid UTF-8, nonblank, free of a zero byte and at most 32,768 bytes. Keep its bytes verbatim. On idle, append a user item whose number opens the turn, mark working and queue `Prompt` with exact agent, start, turn and text for two minutes. Its turn is the reply. One commit includes that state, item, command, reply and feed. |
| `CancelReply` | The identifier must be valid and the turn positive. Check connection before inspecting turn age. Use a user item with that turn number as proof it opened a turn. A known ended or superseded turn succeeds with no command. A positive number that never opened a turn returns the turn-not-found refusal, even if it is an output item number. A positive number outside the database integer range is a well-formed unknown turn. An exact active turn queues one `CancelTurn` with agent, start and turn for two minutes. Reply empty and rely on a matching terminal report for state. |
| `StopAgent` | Refuse a final lead on a fresh call. Remember one durable intent for the exact start. Keep its first owner attribution and use that attribution for `Agent.stopping` while live. If there is a ready delivery path, queue one two-minute `StopAgent` with agent and start, subject to the in-flight rule. A still-pending stop accepts a new request key with an empty reply and neither replaces attribution nor creates another command. An offline reply records intent. |

| Condition | Code | Sentence |
|---|---|---|
| Session missing or ended. | `unauthenticated` | Sign in to continue. |
| Invalid identifier or zero turn. | `invalid_argument` | The identifier, turn, or agent choice is invalid. |
| Invalid text. | `invalid_argument` | The goal or message is invalid. |
| Missing or invalid key. | `invalid_argument` | The request key is invalid. |
| Conflicting receipt. | `already_exists` | That request key was already used for a different request. |
| Missing agent, machine or well-formed unknown turn. | `not_found` | The agent was not found. The machine was not found. The turn was not found. Use the relevant sentence only. |
| Fresh online action with disconnected machine. | `unavailable` | The machine is not connected. |
| Final, stopping, starting or working Send. | `failed_precondition` | The agent has ended. The agent is stopping. The agent is starting. The agent is already answering. Use the first applicable sentence only. |
| New Stop on a final lead. | `failed_precondition` | The agent has ended. |
| Unsupported lead harness or a missing explicit option. | `failed_precondition` | This harness cannot start a lead yet. The selected agent choice is not available on this machine. Use the relevant sentence only. |

Use the previous Projects fixed Store error mapping for a canceled call, deadline, retryable busy write, unknown commit and other database outage. Return no SQL or raw harness error text.

**Tests written first in `actions_test.go`.** `TestAgentSendReceiptAndPrecedence` proves one new turn and one command, rejection of a competing send, exact goal and text reuse, a duplicate after the turn ends and machine goes offline, a changed body and procedure conflict, and rollback when the queue refuses. Verify state, feed and receipt after each. Include invalid request and key before lookup, missing agent before connectivity, then offline, final, stopping, starting and working cases with collisions to pin precedence. `TestAgentCancelExactTurn` distinguishes active, ended, superseded, output-number, future, zero and offline cases while active and idle. It compares stored commands before and after each call and expects the exact start and turn in one new active command. `TestAgentStopIntentReceipt` records an offline stop, repeats with the same and a different key, and observes original attribution, a single intent and empty replies. A true release followed by a fresh final call returns the ended refusal while the old key replays. The initial reds are absent side effects or wrong refusal precedence.

**Ordering mutations.** Check connectivity before receipt replay, use the current turn in place of a cancellation's named turn, or overwrite attribution on a second stop. The associated request test must fail.

**Item 5. Ordinary results and stop delivery.** Backend, medium, scope `server/backend`. The command table and a machine-locked sweep cover result-driven work. It needs items 1 and 2 and can run beside item 3's integration and item 8. It covers the Sprint 5 command and clock sections, A3–A7 and A9–A12. It supplies the outcome rules reused by item 6.

Create `src/server/internal/agents/{settlement.go,sweep.go,settlement_test.go,sweep_test.go}`. The hooks are `SettleCommand(ctx context.Context, tx *store.Tx, settlement link.Settlement) error` and `StreamAdmitted(ctx context.Context, tx *store.Tx, admission link.Admission) error` on `*agents.Service`. Supply `Sweep(ctx context.Context, now time.Time) error` for a controlled deadline and `RunSweep(ctx context.Context, report func(error))` for application startup and each 30-second tick. Each sweep reads the candidate identifiers again under the lock of one machine in a Store write. Recheck state, outstanding intent, presence and the eight-minute deadline under that lock. Process other machines after one fails and return a fixed sweep diagnostic. Link owns command expiry, the 23-hour offer limit, 24-hour receipt and settlement horizon, staged-result ordering and its hourly sweep.

The suffixes in the failure and note columns refer to the corresponding `AGENT_FAILURE_REASON_` or `THREAD_NOTE_KIND_` values in the fold. Use the stored action's exact machine and start. For prompt and cancellation, require the named turn still active before changing it. The following table applies to ordinary settlements. Item 6 applies the history-specific column at the fresh evidence cutoff. Link owns the actual ledger result throughout.

| Command | Done | Failed | Expired or unsupported | Interrupted | Timed out | Removed | `history_restored` |
|---|---|---|---|---|---|---|---|
| `StartAgent` | Applied start or finality wins. Still starting without its report fails with `HISTORY_RESTORED` and asks for cleanup. | Preserve prior applied report. Otherwise still starting fails with `OTHER` and asks for cleanup. | Still starting fails with `START_NOT_DELIVERED` and asks for cleanup. | Still starting fails with `START_INTERRUPTED` and asks for cleanup. | Preserve the eight-minute failure. If still starting, record `START_TIMED_OUT` and ask for cleanup. | Removal callback owns final state and hold. | If still starting at the cutoff, fail with `HISTORY_RESTORED` and ask for cleanup. |
| `Prompt` | Keep state and wait for exact terminal evidence. | With exact active turn, return to idle with `MESSAGE_NOT_DELIVERED`. | Same as failed. | Run change owns failure. | With exact active turn, fail with `MACHINE_DID_NOT_ANSWER` and ask for cleanup. | Removal callback owns final state and hold. | If still active at the cutoff, write `HISTORY_RESTORED` and keep the turn active. |
| `CancelTurn` | Keep state and wait for exact terminal evidence. | With exact active turn, write `CANCELLATION_NOT_DELIVERED` and keep it active. | Same as failed. | Run change owns failure. | Same as failed. | Removal callback owns final state and hold. | If still active at the cutoff, write `CANCELLATION_UNCONFIRMED` and keep the turn active. |
| `StopAgent` | Retire only this matching command pointer. The intent and hold persist until confirmation. | Same as done. | Same as done. | Same as done. | Same as done. | Removal clears the intent. The individual settlement emits no domain change. | Same as done. The owner attribution persists and the next eligible attempt uses a fresh identifier. |
| `DescribeHarness` | Apply only a matching report in item 7. Settlement leaves the choice as stored. | Same as done. | Same as done. | Same as done. | Same as done. | Removal clears choices. | Same as done. |
| `MakeRepository` | Projects preserves an applied report. Without one the result is unknown. | Same as done. | Without an applied report the command was not taken. | Same as done. | Same as done. | Projects reports machine removal for open or unknown operations. | At the cutoff, unresolved creation is unknown. A matching late report may resolve the retained original operation. |

Failure of a starting lead closes turn 1 with `AGENT_FAILED` and `before_start=true`. Failure of a bound lead closes an active turn with `AGENT_FAILED` unless report or run evidence requires a specific note. Every failure without matching release retains the hold and records an automatic stop intent. Keep an existing owner attribution even when failure creates or reuses the intent. The eight-minute sweep is independent of the five-minute Start command expiry. At onset of intent, on a ready admission, during fresh inventory reconciliation and in the sweep, enqueue when connected and without a command pointer. Link owns send readiness, so storing an ordinary stop during a connected sweep leaves delivery behind the existing replay and first-frame fences. A callback on nonready admission can leave the intent for the ready path. Store the stop pointer in the same write as enqueue. Any settlement of the exact pointer permits a later attempt. No settlement clears the hold. Wake through the Link outbox feed. A successful release closes the intent even if the old stop command settles later.

**Tests written first.** `TestAgentCommandOutcomeMatrix` in `settlement_test.go` iterates all ledger outcomes for the five Agents commands, with matching and superseded correlation, active and terminal states, and applied and missing start evidence. It verifies the exact notes, turn, state, phase and persistent reservation in the table. These tests exercise the ordinary matrix with `DeferForAgentStarts=false`, including the immediate stop and describe history dispositions. Item 6 tests the deferred cases. `TestAgentStartDeadline` in `sweep_test.go` puts an offline start just before and on the eight-minute boundary. Require a failure only at the latter, one note, a held slot and durable cleanup. `TestAgentStopReplacement` loses two consecutive attempts on the same connected stream, one expired and one history-restored or timed-out, using write barriers. Compete a ready admission with the sweep. Observe one new identifier per settled attempt, none while unsettled, the original requester and release only when matching cleanup commits. In a control, settle a done stop without cleanup and observe a further attempt. The initial reds are the missing effect, timeout or replacement.

**Ordering mutations.** Clear the hold on expired or done stop, treat done Prompt as turn end, or stop retrying after the first replacement. Require the named matrix or sweep test to fail independently.

**Item 6. Fresh held starts and repair cutoff.** Backend, medium, scope `server/backend`. The Link hook already defines the cutoff. This item reconciles machine-scoped durable rows and applies the ordinary table once on that cutoff. It needs items 1–3 and 5 and can run beside items 4, 7 and 8. It covers the Sprint 5 held-start report and local history rules, A9–A12, and the Agents extensions of H1, H5–H8 and H13.

Create `src/server/internal/agents/{inventory.go,history.go,inventory_test.go,history_test.go}`. Add to `settlement.go` only the defer branch after item 5 lands. Supply `AgentStartsApplied(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentStarts) error` and `AllowAgentStart(ctx context.Context, tx *store.Tx, machineID string) (bool, error)` on `*agents.Service`. Link calls only the first fresh valid inventory on the current approved stream above the two reported number bounds, after eligible replay and run promotion. Composition registers these methods as `link.PartHooks.AgentStartsApplied` and `link.PartHooks.AllowAgentStart`. The callback runs under the machine lock. Link's proposed read-only `CheckAgentStart` returns `link.ErrAgentStartsNotReady` if either gate is closed. Projects checks it before folder eligibility and maps it to the fixed unavailable sentence. Enqueue checks it again in the same write.

1. Match each held entry on machine, agent and start. Compare producer run and `process_alive` for liveness. A stored working or idle lead without matching living evidence fails with `PROCESS_NOT_REPORTED`. Its active turn closes with `AGENT_FAILED` and its stop intent persists. Preserve applied finality and any prior run-change failure. An unbound starting lead may wait for delivery, a retained report or settlement. A starting lead never handed over stays eligible to start. Inventory creates no producer binding.
2. Create or retain one unknown-stop row for each reported pair that has no matching held lead, including an orphan caught before spawn. An unexpected return of an already released pair is cleanup-only and never reopens historical state. Queue its exact cleanup stop. The prior unknown intent persists if a later inventory omits it. Only a matching recorded release report or removal clears it. `AllowAgentStart` checks these rows to block fresh starts. A known, final, held lead uses its existing or newly recorded cleanup intent. When an exact held pair reports a conflicting run, fail a live lead under the liveness rule and use its known start for cleanup.
3. Read deferred effects for the machine after reconciliation. A start still unresolved applies the Start table. For an exact active prompt or cancellation, apply the recorded ordinary result or its history note according to the table. On history loss the turn stays active. Applied report evidence and earlier run failure remain authoritative. A known done prompt or cancellation supplies no terminal evidence, including when its watermark covered another agent's missing event. Apply the command's identifying tuple again at the cutoff. Link retains its original outcome.
4. Consume the deferred work in this same transaction. Retryable database or enqueue errors abort reconciliation, changes, consumed effects and the fresh mark together. Keep the Link gate closed through rollback. Retry processing may reuse the resulting transaction logic, and a lost Welcome leaves persisted effects ready for the next accepted fresh report.

Defer only records flagged by `Settlement.DeferForAgentStarts` for Start, Prompt and Cancel. A queued but never handed-over start with no settlement is untouched. An ordinary done Start without an applied report takes the same missing-evidence failure even without the flag. Use one deferred row per command. At a cutoff group by lead and sequence the active prompt effect before cancellation note effects. A final or ended turn skips remaining notes. Keep at most one prompt-related and one cancellation-related note per affected lead. Coalesce repeated cancellation effects at the cutoff and prefer `CANCELLATION_UNCONFIRMED` when a history-restored cancellation is among matching effects. Preserve the separate ledger entries. This selects the more specific notice when two forms of uncertainty affect the same turn. The normal delivery-note writer can coalesce a repeated notice of the same kind on the same turn. Emit at most one Agent and two thread references per affected lead. At 64 counted leads this contributes at most 192 references. A per-machine outbox wake uses `Tx.RecordOnce`. Projects deferred operations add no watch reference. Run promotion keeps its earlier replay fence. The integration test verifies total writes stay below the Store budget at the maximum supported count.

**Tests written first.** `TestAgentStartsReconcile` in `inventory_test.go` supplies a living exact pair, a missing lead, a dead held lead, a never-delivered start, an older-run already failed lead and an unknown pair without a living process yet. Observe exact failure and notes, all holds retained, one durable unknown stop, gate closed until matching confirmation, and unchanged history when the same reported tuple appears again. Later absence and wrong tuple confirmation keep the unknown stop. Roll back enqueue and check that domain changes and the unknown-stop row did not commit. Item 9 checks the actual stream gate. `TestAgentHistoryCutoff` in `history_test.go` stages all flagged Start, Prompt and Cancel outcomes, simulates loss of Welcome by rebuilding the service before applying inventory, then exercises known done versus local history loss, a retained terminal report, old-run promotion, late historical start and output, a final lead and repeated cutoff. Check actual pending rows, exact notes and what was queued. `TestAgentHistoryFanout` seeds the maximum 64 leads with active turns and multiple distinct cancellations and verifies the exact note types, order, deduplication and at most three references per affected lead, plus one outbox wake. Missing correlation, durable cutoff or the bound is the initial red.

**Ordering mutations.** Apply deferred effects before reconciling liveness, clear unknown cleanup on absence, or infer a turn end from a done prompt. The respective tests must fail.

**Design artifact.** The Sprint 5 command and restore tables and the later History design specify the feedback. The Website plan renders it.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A repeated request stores a second prompt or targets its successor. | High | Use the Store receipt before mutable preconditions and preserve the human's exact turn. |
| A lost Welcome strands history effects or lets an unknown start occupy the next checkout. | High | Persist effects and unknown cleanup in the machine-locked write. Reconcile before opening the gate and require independent release evidence. |
| A completed command or offline period gets mistaken for completed cleanup. | High | Keep attributed stop intent and use the exact cleanup report as the release predicate. Test repeated replacement. |

**Verify.** The orchestrator runs `deploy/test/with-postgres.sh go test ./src/server/internal/agents -run 'TestAgent(SendReceipt|CancelExact|StopIntent|CommandOutcome|StartDeadline|StopReplacement|StartsReconcile|History)' -count=1 -v` on the host. A worker can compile the package with `go test ./src/server/internal/agents -run '^$'`. The paired repair, teardown and producer observations are Stack checks in rollout step 4.

**WS-3. The website follows available choices, thread updates and agent capacity**

The website receives available lead choices and follows the complete current lead record through normal startup and reconnect. The Machines page can calculate the same occupied slots that the server enforces on project creation.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 7 | Valid discovered choices keep their stable identifiers. Superseded descriptions cannot undo a newer refusal or disappearance. The reported repository root reaches Projects without changing the displayed workspace. | `TestAgentHarnessChoiceReports`, `TestAgentHarnessChoiceSelection` and `TestMachineRepositoryRootFacts`. |
| 8 | Shared watches send a replacement snapshot after a refresh. Thread changes carry their ordered revision even when a saved item has grown beyond that revision. | `TestWatchGlobalRefresh`, `TestAgentCollectionWatches`, `TestAgentThreadSnapshot` and `TestAgentThreadOrderedRevision`. |
| 9 | The real listener mounts the nine procedures with their guards and exact discovery. Its request limits and report routes reach the owned state. Its removal write stays within five references. | `TestAgentRouterRoutesAndDiscovery`, `TestAgentRouterBodies`, `TestAgentAppProjectAndReports`, `TestAgentAppRemovalAndShutdown` and `TestAgentMigrationFailureFromCommand`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 7 | Persist descriptions and plumb machine repository-root facts. | New `src/server/internal/agents/choices.go` follows `src/server/internal/projects/reports.go`, `ApplyFolderSeen`. `src/server/internal/machines/store.go` at `Registry.ApplyFacts` and `Registry.ApplyHarnesses`. `src/server/internal/machines/project.go` at `ProjectWithPresence`. |
| 8 | Add per-source refresh and the three new watches. | `src/server/internal/watch/watch.go` at `Source`, `serve` and `readChange`. New `src/server/internal/agents/watch.go` follows `src/server/internal/projects/watch.go`, `Service.WatchRepositories`. |
| 9 | Register the services and hooks, and mount them on the normal program path. | `src/server/internal/api/server.go` at `NewHandler` and `router.serveWeb`. `src/server/internal/api/session.go` at `GetServer`. `src/server/internal/api/session_decode.go` at `redactingProjectService`. `src/server/internal/app/start.go` at `startup.run` and `startup.release`. `src/server/internal/app/projects_hooks.go` at `registerProjectHooks`. `src/server/cmd/lgtm-server/main.go` at `serve`. |

**Item 7. Choice records and machine facts.** Backend, medium, scope `server/backend`. A discovery callback, a correlated result and one extension to the existing Facts projection cover this item. It follows item 1 for its Agents files. Its Machines work can run beside item 1. The remaining files are independent of items 2–6 and 8. It covers the Sprint 5 harness, choice, creation and byte-budget sections and the server portions of A17–A19.

Create `src/server/internal/agents/{choices.go,choices_test.go}`. Change `src/server/internal/machines/store.go` and create `src/server/internal/machines/repository_root_test.go`. Link uses the existing registry to save the named facts. `Registry.ApplyFacts` preserves optional `Facts.repository_root` with its original presence when it rebuilds the stored message. Provide `func (m Machine) RepositoryRoot() *string` for Projects to read the stored fact from its locked machine. Link confirms this value belongs to accepted current-stream Facts before Projects uses it. The existing website `Client.workspace` remains the display path.

Supply `ApplyHarnessesFound(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.HarnessesFound) error` and `ApplyHarnessDescribed(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.HarnessDescribed) error`. After each accepted scan that reports installed `claude`, store a five-minute `DescribeHarness` and update the stable machine and harness row's newest command in the same write. For the current scan format, a nonempty version is the installed signal. When the scan lacks that signal, make the pair nonselectable, invalidate the pending command correlation and emit the same stable identifier as removed if the pair was visible. Retain the pair identifier for rediscovery. Pending descriptions have a visible identifier and no selectable result. When a scan still finds the harness, retain any last selectable result until the new matching description or refusal arrives.

Only a validated `HarnessDescribed` for the newest command of that exact machine and harness updates its choice. Preserve optional list order and `cut`. A reported refusal becomes the stable row's failure. A valid signed-out description with choices is descriptive only. A signed-out description without choices maps to `HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT`. A signed-in result with no usable base or no `auto` mode maps to `HARNESS_DESCRIPTION_FAILURE_OTHER`. The complete encoded report has a 32,768-byte cap applied by Link, and the selected and displayed identifiers and labels follow their 128-byte limits. Link validates the field forms. The Runner chooses the fitting ordered prefix and leaves invalid identifiers out. Agents uses the received contract values in their reported order. Unknown descriptions, stale reports and outcome-only callbacks preserve a newer choice. Use topic `harness_choices`, global scope and the stable choice identifier for saves or individual removals.

Validate the user selection under the same machine lock in `CreateLead`. Only `claude` starts a lead. With a current usable description, absent model and effort use adapter defaults. Effort alone must occur among default-model efforts. Model alone must occur in the models list. With both values, effort must occur on that model. Project validation treats malformed optional values and an explicitly unspecified permission as invalid before receipt replay. Agents validates availability after capacity. The Runner validates actual session choice again before starting the goal. The website derives slots used from `Agent.client_id`, `state` and `holds_folder` with the same predicate as `CountHeldLeads`. The denominator is the existing `Client.agent_limit`. There is no additional count field in the fixed contract.

**Tests written first.** `TestAgentHarnessChoiceReports` in `choices_test.go` observes the stored command and stable choice for installed discovery, then a newer scan and a late old result, a valid cut description, a matching signed-out or other refusal, a scan without the harness, and rediscovery. Assert exact latest identifier, result, selectability, saved or removed feed and five-minute command. `TestAgentHarnessChoiceSelection` in that file accepts omitted options, a listed model, an exact model effort and a default effort. Refuse unadvertised options, wrong model effort, missing auto, unavailable result and unsupported lead harness. Require description state to be read under the create write. `TestMachineRepositoryRootFacts` in `repository_root_test.go` saves present then absent values in real PostgreSQL. Read through the exposed machine value and confirm that the Machines contract still uses the distinct original workspace. Each starts red on the missing effect or lost field.

**Ordering mutations.** Accept a stale description after an inventory cleared it, look up an effort in the wrong model, or strip the root from the saved Facts copy. Require the respective case to fail.

**Item 8. A shared refresh and three Agent watches.** Backend, medium, scope `server/backend`. The existing shared follower and generated streaming APIs serve the three reads. This item needs the schema from item 1. It can run beside items 2–7 using directly seeded, valid row fixtures. The shared Watch change can start alongside item 1. It covers the Sprint 5 watch and thread-barrier rules and the server portions of A1, A8, A16, A18, A20 and A21.

Change `src/server/internal/watch/{watch.go,watch_test.go}`. Create `src/server/internal/agents/{watch.go,watch_test.go}`. Add `RefreshKey string` to `watch.Source[T]`. When the ordered follower sees a saved global marker on the source's own topic, with the exact nonempty configured key, terminate with `store.ErrWatchLagged` before applying the normal scope filter. Respect cancellation and the existing session authorization precedence. An unrelated topic, scoped marker or unconfigured key follows normal processing. Neither load nor send a matching marker as a record. Projects configures `refresh` for its repositories watch. Set `!refresh` on all three Agents sources. Watch reopens with a replacement snapshot.

Implement the generated `WatchAgents`, `WatchThread` and `WatchHarnessChoices` handler signatures. Share one Store follower, existing authorization rechecks, shutdown cancellation, transport send deadline and terminal bound across watches. Project the whole collections in deterministic identifier order. Use `position` from the shared watch message. Map lag and refresh to `aborted` with The watch fell behind and must be reopened. A missing session at start returns `unauthenticated` with Sign in to continue. A revoked or expired session after the first frame returns `unauthenticated` with Sign in again to reopen this watch. Use the existing retryable and shutdown errors for the corresponding infrastructure failures. A valid unknown thread identifier returns `not_found` with The agent was not found. Authorize before querying or returning its existence.

`WatchThread` uses one per-call snapshot closure and its sender. In the same read transaction capture current thread revision, the newest chronological suffix and its older flag, including an empty result. Read at most the newest 501 rows in descending item order, stop before the first older item would exceed 500 items or 2,097,152 counted bytes, then return the kept items in ascending order. Count user and agent text, tool titles and note subjects. Fixed note text comes from its kind and costs zero. Set `has_older_items` only if an earlier row was skipped. The shared Store snapshot reads the feed head in that same transaction. Each scoped saved reference parses the two positive decimal numbers in the key. Load the complete current item by item number and stamp its copy with the feed key's revision. Even if it already contains later text, it cannot advance the barrier past an intervening item's saved frame. Send each ordered reference without coalescing. This slice emits no individual thread removals. The agent and its active or terminal thread barrier are from the same write.

**Tests written first.** `TestWatchGlobalRefresh` in the shared `watch_test.go` starts a global and a scoped watch and observes that a configured global marker aborts the correct topic without reaching `Load`. Use normal updates and other markers as controls. Start a replacement snapshot and prove it captures the current records. `TestAgentCollectionWatches` in Agents `watch_test.go` streams whole lists, a saved lead, a changed choice and a removed choice with its stable identifier. Assert session revocation ends an idle and a blocked watch without another record. `TestAgentThreadSnapshot` tests a scoped empty snapshot with a positive thread revision, a nonempty snapshot with head and items from a single read, an exact 500-item and exact byte cap, both over-limit cases, ascending suffix and isolation from another thread. `TestAgentThreadOrderedRevision` blocks the thread stream, commits A at revision 1, B at revision 2 and A at revision 3, then reads A's latest body at revision 1, B at revision 2 and A at revision 3. It observes a separate saved Agent with terminal barrier 3 and proves receipt of that value alone does not satisfy the thread cutoff. Repeat through global refresh and observe the new snapshot with barrier and final note. The first failures are the missing refresh or missing ordered or snapshot state.

**Ordering mutations.** Test the marker only after scope filtering, take the thread revision outside the snapshot, or stamp saved output with a newer row revision. The corresponding watch test must fail.

**Item 9. Router and program composition.** Backend, medium, scope `server/backend`. The existing guarded route registration, migration list and startup lifecycle support the integration. It follows items 1–8 and the Link and Projects seams for runtime integration. The router test staging can start beside item 1. It covers the Sprint 5 service registration, removal, website request and capacity clauses, A1, A3, A19–A22, and the local extensions of H5, H8 and H12.

Change `src/server/internal/api/{server.go,session.go,session_decode.go}`, `src/server/internal/app/{start.go,projects_hooks.go}` and `src/server/cmd/lgtm-server/main_test.go`. Create `src/server/internal/api/agents_test.go` and `src/server/internal/app/{agents_hooks.go,agents_test.go}`. Coordinate with the Server Link plan before changing active protocol fixture assertions in `src/server/internal/app/{link_stream_test.go,review_commands_test.go}`. This plan owns those two app-file fixture edits if the reviewed cutover confirms they are still needed. Update active transcript expectations to revision 3 using the shared revision constants where applicable. Keep explicitly historical fixture cases at their recorded revisions.

Add `api.Options.Agents lgtmv1connect.AgentServiceHandler`. Register the six Agent procedures and the three new Projects procedures in the exact generated Connect route table. Reuse cross-origin guards, protocol deadline, request gate and fixed malformed-body handling. Extend protected streaming decode wrappers for all three Agent watches and `WatchProjects`. Route watches through `transport.WithWriteDeadline`. Use conditional Connect read options so only `SendMessage` and `CreateProject` get 262,144 decoded bytes, including after decompression. Preserve the existing 32-kibibyte Projects cap for existing folder calls and use that existing cap as the default on the new Agent handlers. The unary semantic limit is 32,768 decoded bytes for text. A maximum binary SendMessage uses 32,810 bytes. Its worst escaped JSON at one byte over is 196,906 bytes. The respective CreateProject sizes are 33,146 and 198,670. Prove both procedures' unary fixed semantic refusal for one decoded byte over through browser JSON and binary, and a transport refusal beyond the decoded body cap.

Set the discovery context from successfully mounted route groups in `router.serveWeb`. `GetServer` returns the exact generated names `lgtm.v1.ProjectService` and `lgtm.v1.AgentService` for the mounted groups. Keep website revision 1 and the existing Project-only path. A mount with neither group advertises neither. The Website plan verifies actual discovery of both sample transports. A refused cross-origin or unauthenticated request does not dispatch to an owned handler.

In `startup.run` include `agents.Migrations()` after Projects and before listening. Construct Projects, give it to Agents as `ProjectLifecycle`, then install Agents through `(*projects.Service).SetAgentLifecycle(lifecycle projects.AgentLifecycle)` on that Projects instance during composition. Register the two parts before the Link starts and before listening. Route Agents reports to their typed methods and pass the full `link.Settlement` to Agents and the repository creation callback. Keep the established Sprint 4 folder lookup callback. Connect both `AgentStartsApplied` callbacks and Agents' `AllowAgentStart`. Register Agents' run, ready admission and machine removal callbacks. The current Link route registration rejects duplicate routes. Any required registration error stops startup using a fixed diagnostic. Supervising `RunSweep` uses `st.workers` and the existing lifetime and report function. No command runner or new settings are added to the binary. Join the sweep and drain the watches before closing the shared follower and database through the existing startup release path.

**Tests written first.** `TestAgentRouterRoutesAndDiscovery` in the new application programming interface (API) `agents_test.go` installs observable typed handler fixtures. Exercise all nine preflights and actual route dispatch with an allowed origin and current session. Verify denied origin, missing or expired session and malformed unary and streaming messages produce their exact fixed response. Assert procedure call counts and discovery for both, Projects only, Agents only and neither. `TestAgentRouterBodies` in that file checks transport caps using a typed length sentinel. The exact semantic limit and one decoded byte over reach both typed handlers in binary and ordinary and worst-escaped browser JSON. Include compressed bodies and over-cap valid input. Verify legacy folder caps and the fixed malformed-body response. The missing mounted route or incorrect cap is the red assertion.

`TestAgentAppProjectAndReports` in the app's `agents_test.go` uses the real app, a signed revision 3 peer and the real database. It observes the exact project-plus-lead reply, stored goal, one start and live watch updates after the peer sends a start and ordered answer. Assert one normal turn and both encoded boundary replies using real handlers. Drop the create reply after commit and replay its key after disconnect. Reject a second create at capacity until release. With two saved folders, verify a held first selection refuses without falling back to the other folder. Force a queue or binding error after lead and goal insertion and verify no project, lead, folder hold, command, receipt or feed from that write remains. Use Link's fixture to present a still-live start missing from the restored database. Lose the Welcome and replay an old inventory. Observe that neither permits a new create. Then observe fresh reconciliation, a durable cleanup stop, and refusal of a new start until matching cleanup. Repeat with a missing recorded live lead and a done result whose watermark covered an unrelated lead's event. Block a true release callback after its writes and force rollback. The event is reapplied once and the mark and projections remain aligned.

`TestAgentAppRemovalAndShutdown` in the app's `agents_test.go` opens the machine, repository, project, agent, choice and thread watches. Remove a machine with at least 254 memberships and multiple running or past leads. Assert a single commit with at most five references, including only the expected global keys and machine removal. Keep project and repository references and ended thread records, and read the failed states and notes via replacement snapshots. After removing one machine, a second stays usable. End the app while a protected watch waits and the sweep observes cancellation. Assert the watches end and the worker returns before Store close. Include committed scan and restart history regressions and a Sprint 5 local failure. Only those two existing kinds produce `Client.failed_requests`. The first reds are the unavailable real service or missing migration, mutation routing, bounded removal and worker wiring. `TestAgentMigrationFailureFromCommand` in `src/server/cmd/lgtm-server/main_test.go` makes the Agents migration fail using the existing command PostgreSQL fixture, then requires exit 1, the fixed migration diagnostic and no readiness line or listener. Without Agents in startup it fails on the wrong startup observation.

**Ordering mutations.** Apply the old read cap to SendMessage or CreateProject, publish the Agent service without its handlers, omit Agents migration registration, skip the Agents removal hook or detach the sweep from the joined lifetime. The matching router, program or shutdown observation must fail independently.

**Design artifact.** The Sprint 5 website section names the existing controls and the five approved visible changes. This plan provides server data for those controls and the Machines slot count. The Website plan owns the browser design and proof.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A stale installed choice looks usable or a large inventory interrupts the stream. | Medium | Keep only the newest correlated result. Verify description budget and exact option presence. |
| A slow watch presents idle before all thread changes or continues with a removed repository. | High | Stamp the ordered key revision, close on global refresh, and test replacement from the committed records. |
| A guarded route rejects valid maximum input or advertises a capability that is absent. | High | Use generated procedure constants, per-method caps, real discovery and boundary tests in both encodings. |
| Startup opens before data and hooks are available, or shutdown leaves a sweep using the Store. | High | Register before listening, use the joined application lifetime and verify the command entry point. |

**Verify.** A worker runs `go test ./src/server/... -run '^$'` for compile coverage. The orchestrator runs `deploy/test/with-postgres.sh go test ./src/server/internal/agents ./src/server/internal/watch ./src/server/internal/machines ./src/server/internal/api ./src/server/internal/app ./src/server/cmd/lgtm-server -run 'Test(Agent|MachineRepositoryRoot|WatchGlobalRefresh|ProjectRouter)' -count=1 -v` on the host. Verify the named tests pass and check their subtests for database skips. The worker's sandbox cannot run the real client under its owned state-root check and may have no database endpoint. The orchestrator runs real paired, browser and deployed checks on the host.

**Rollout detail.** Steps 1 and 2 use the exact reviewed generated bindings and machine hook seams. After the joint runtime cutover in step 3, the orchestrator supplies the reviewed freeze commit as `LGTM_LINK_BASE` and runs `deploy/test/with-postgres.sh bash scripts/check-go.sh` on the host. Require exit zero and an actual PostgreSQL run. At step 4 the orchestrator uses the Stack plan's paired, browser and deployed commands. No upgrade run or earlier state reader is in this rollout.

</details>

<details><summary><b>Traceability (gate 4)</b></summary>

The source universe is the three designs and the reviewed Sprint 5 contract fold. It includes the dated owner decisions in those designs and the assignment, the numbered foundation decisions D1–D23, rules R1–R11 and checks C1–C13, the Sprint 5 domain sections and A1–A22, and the History rules and H1–H13. It includes the two round 3 closing review lists and the decisions recorded for this plan. Each check below names the portion proved by this server plan and the full observation retained by `go-s5-stack-checks`.

| Source item | Workstream | Status |
|---|---|---|
| Foundation D1–D5, D7–D8, D11, D13, D16 and D19. R1–R11. C1–C12. | WS-1, WS-2 and WS-3 | Preserve the Go part boundaries, store, session, machine identity and authenticated command link. Apply the Sprint 5 state and website extensions in items 1–9. The already assigned foundation and paired checks remain integrated regression proofs. |
| Foundation D6, D9–D10, D12, D14–D15, D17–D18, D20–D23 and C13. | WS-1, WS-2 and WS-3 | Steering, relocation, secrets, sessions shared by machines, memory, proxying, alternate runtimes and investigation belong to their later designs. Vault and transport deployment proofs stay with Stack. |
| Sprint 5 four identifiers, link interface, event and command clocks, budgets, outgoing filter, state, data, runner order and hold rules. | WS-1 and WS-2 | Items 1–6 implement persistence, release, output, actions, ordinary results, recovery and cutoff. Link and Runner prove clocks they own, sender ordering, local guarding and screening. |
| Sprint 5 website contract, calls, options, permission, website changes, removal, storage and error sections. | WS-1, WS-2 and WS-3 | Items 1–9 implement the server half using the fold's exact names. Browser changes and deployed proof are downstream. |
| History admission, both restores, fixed ledger and bell. | WS-2 and WS-3 | Items 5, 6 and 9 preserve the ledger outcome, defer only the named effects, and keep Sprint 5 notices on the existing watched records. Link owns admission and command delivery and Website owns the bell. |
| Contract's Server Agents and composition requests and post-build checks. | WS-1, WS-2 and WS-3 | Items 2, 3 and 5–9 cover all route, inventory, stop, revision, capped removal and encoding requests. The result gives exact dependencies and owners for cross-part behavior. |
| Round 3 logic review closing list. | WS-1, WS-2 and WS-3 | Items 3, 5, 8 and 9 cover byte rollover, stop retries, replacement snapshots, loss after create and rollback. Stack, Link, Runner and Website cover real send permits, full-buffer stop, deployed composer and configured checkout. |
| Round 3 fit review closing list. | WS-1 and WS-3 | Items 3, 8 and 9 cover byte caps, the older flag, startup registration and stable identity. Runner owns installation preflight. Website owns late dialog replies, scroll, narrow layout and individual views. |
| Decisions 1–19 in `decisions.md`. | WS-1, WS-2 and WS-3 | The decisions log gives dated scope and assumptions and this plan gives their implementation points. |

| Check | Workstream | Agents proof and Stack proof |
|---|---|---|
| A1 | WS-1 and WS-3 | Items 1–3, 8 and 9 observe goal, start, ordered growth and idle on a signed peer. Stack observes the exact real client adapter payload, selected checkout and session choices. |
| A2 | WS-1 | Items 2–3 prove immediate ordered reports and full answer. Stack runs the immediate stand-in. |
| A3 | WS-2 and WS-3 | Items 4 and 9 prove keyed replay, busy refusal, exact new item and prompt. Stack proves exactly two accepted messages at the real runner. |
| A4 | WS-1 and WS-2 | Items 2, 4 and 5 prove matching note, stale no-op and exact target. Stack proves the same session and cancellation before prompt write. |
| A5 | WS-1 and WS-2 | Items 2 and 5 prove cancel-ignored failure and confirmed release. Stack proves the ten-second teardown and child exit. |
| A6 | WS-1 and WS-2 | Items 2, 4 and 5 prove offline and during-start intent and finality after release evidence. Stack proves guarding and full exit. |
| A7 | WS-2 | Item 5 proves fresh replacement after expiry on a connected stream. Stack proves expired send and eventual process exit. |
| A8 | WS-1 and WS-3 | Items 3 and 8 prove repeat handling, exact text and replacement reads. Stack proves restart after commit with a lost acknowledgement. |
| A9 | WS-1 and WS-2 | Items 2 and 6 prove held cleanup, restart reason and the before/after start distinction after ordered reports. Stack proves process death at each buffer boundary. |
| A10 | WS-1 and WS-2 | Items 1 and 6 keep the unbound start and its hold. Stack proves the queued start is eventually sent once after restart. |
| A11 | WS-1 and WS-2 | Items 1, 2 and 5 observe the eight-minute failure, held slot and release following report. Stack proves outage, refusal, expired delivery and later cleanup. |
| A12 | WS-1 and WS-2 | Items 2, 3 and 6 exercise late historical binding and output with a final state and held checkout. Stack proves the buffered live-start case. |
| A13 | WS-1 and WS-3 | Items 1 and 3 preserve default and explicit permissions, refusal note and masked subject. Stack proves option refusal, mode timing and fallbacks. |
| A14 | WS-3 | Runner and Stack alone prove adapter checksum and service launch. |
| A15 | WS-1 | Item 3 checks the validated report projection and fixed diagnostics. Stack and Runner prove screening, path refusal and absence of planted values in stored, watched and logged data. |
| A16 | WS-1 and WS-3 | Items 2, 3 and 8 preserve exact accepted output and the stop note. Stack proves the full buffer, live process stop and ordered refill. |
| A17 | WS-3 | Items 7 and 9 wire the reported root and protected create. Projects and Stack prove creation, the unborn main branch, refusal, interruption and manual attachment. |
| A18 | WS-3 | Items 7–9 prove cut usability, refusal, freshness and watched choices. Runner and Stack prove actual budget cutting. |
| A19 | WS-1 and WS-3 | Items 1 and 9 prove refusal at capacity, failed-but-held counting and success after release. Website and Stack prove the displayed count and real stop. |
| A20 | WS-3 | Item 8 proves interleaved thread revision, replacement and Agent barrier independent of arrival. Website and Stack prove delayed browser rendering. |
| A21 | WS-1 and WS-3 | Items 2, 8 and 9 prove atomic removal, retained records and replacement snapshots. Stack proves client process exit after learning removal. |
| A22 | WS-3 | Item 9 proves the guarded server path and discovery. Stack owns the deployed owner journey with the real harness. |
| H1 | WS-2 and WS-3 | Items 6 and 9 cover fresh inventory and local effects after reset. Stack proves the mark, fresh Facts and HarnessesFound on the real pair. |
| H2 | WS-2 | The real client test belongs to Stack. Agents reads only the accepted fresh inventory. |
| H3–H4 | WS-2 and WS-3 | Item 9 protects the existing failed scan and restart projection. Link and Stack prove original identifiers stay terminal and untouched work still sends. |
| H5 | WS-2 and WS-3 | Items 5, 6 and 9 cover preserved outcomes and missing Sprint 5 evidence. Projects keeps the existing folder-look result and Stack proves the original waiting call. |
| H6 | WS-2 | Item 6 observes the priority of applied evidence. Stack proves replay of the retained range on the real pair. |
| H7 | WS-2 | Item 6 checks cutoff after a raised mark, premature done interpretation, missing and unknown starts. Stack proves actual server rollback and client freshness. |
| H8 | WS-2 and WS-3 | Items 6 and 9 prove deferred effects persist and a stale inventory cannot clear readiness. Stack proves the dropped Welcome, first-frame fence and one bell item. |
| H9–H10 | WS-2 | Link, Client and Stack own numeric and damaged-file handling. Items 5–6 consume only Link-accepted boundaries. |
| H11–H12 | WS-3 | Item 9 proves Sprint 5 outcomes add no machine failure kind. Website and Stack prove no recovery warning, a single bell action, retry and expiry. |
| H13 | WS-2 | Item 6 covers the deferred effect once Link chooses reset. Stack and Link prove the actual waiting-result and run-boundary admissions. |

**Open questions that affect this plan**

| Source question | Disposition |
|---|---|
| Will the self-contained adapter use the installed sign-in under the client service? | The Runner plan owns the service-user preflight and packaging decision. Server choices project the resulting report. |
| What happens to a result that waits for an event lost with the client buffer? | History answers the ledger outcome. Items 5 and 6 answer the local Sprint 5 effects after eligible replay, run promotion and fresh liveness reconciliation. Projects applies the same cutoff to creation. |
| How does a new message steer a running turn? | Sprint 6 answers it. Item 4 refuses a send while an unresolved turn exists. |
| Does the harness apply its sandbox under the Agent Client Protocol, and can a tool read a real secret through another path? | The tools-secrets design owns that proof. The Sprint 5 fixed reporting boundary and security list carry the current policy. |
| Can a checkout replaced at the same canonical path with the same first commit be identified before open? | Issue 1718 owns the later filesystem identity decision. Projects and Runner apply the folded checkout evidence in this sprint. |
| Should new history failures also appear on the bell, and is the fixed copy approved? | The owner has the placement and copy question. This plan supplies the proposed local fields and preserves scan and restart as the bell kinds. |
| What is the exact paired test entry point and where does link transport encryption end? | Issue 1634 assigns the test packages and Stack host proof. Issue 1633 retains the existing private transport arrangement. This plan changes no network policy. |
| Which alternate process sandbox, investigation privileges or later recovery tools are chosen? | The foundation questions remain with the later designs. |

</details>

<details><summary><b>Guardrails triggered (gate 9)</b></summary>

| Repository rule | How this plan satisfies it |
|---|---|
| `AGENTS.md` gives the three parts one contract and places exchange changes in `src/contracts/proto/`. | The runtime uses only the reviewed generated contract. The plan proposes Go seams within the server and no new exchange fields. |
| `AGENTS.md` puts new Go work outside the old engine and credits any copied code. | The bounded runtime files are in the named Server folders. The plan uses existing repository patterns with no copied project code. |
| `AGENTS.md` calls for dated decisions and records of issues. | The plan keeps dates, sources and repository-relative paths. Any follow-up outside the assignment is an orchestrator request. |
| `AGENTS.md` sends finished work through a pull request. | The orchestrator integrates and lands the plan and built work. This assignment creates only the plan and result files. |
| Foundation R1–R11 and the dated history ruling. | The plan uses part-owned tables and migrations, shared watches, machine-locked Store transactions, fixed user errors, authenticated link callbacks and real PostgreSQL. It preserves text as data and the actual command ledger outcome. |
| Epic file ownership and Build Loop phase 4. | Files have one writer per unit, tests are frozen before implementation and a passing exact-commit report is required. Risky ordering mutations are isolated. The staffing exception is stated below. |

</details>

<details><summary><b>Execution sizing (gate 10)</b></summary>

| Unit | Work area | Scope | Complexity | Why this complexity | Attack pass | Depends on |
|---|---|---|---|---|---|---|
| 1 | backend | `server/backend` | medium | One bounded schema and transaction own the lead and first item. | No | Generated contract. |
| 2 | backend | `server/backend` | medium | A state reducer applies existing report and removal hooks and one outgoing release seam. | Yes | 1. Can run beside 3, 7 and 8. |
| 3 | backend | `server/backend` | medium | A report reducer adds offsets, stable identity and tool revision checks to a shared item writer. | Yes | 1. Can run beside 2, 5, 7 and 8. |
| 4 | backend | `server/backend` | medium | Three action handlers share existing receipt design and known transitions. | Yes | 1 and 5. Can run beside 6–8. |
| 5 | backend | `server/backend` | medium | One table of ordinary outcomes and one per-machine sweep use the existing command link. | Yes | 1 and 2. Can run beside 3, 7 and 8. |
| 6 | backend | `server/backend` | medium | Fresh reconciliation applies persisted effects through one existing callback transaction. | Yes | 1–3 and 5. Can run beside 4, 7 and 8. |
| 7 | backend | `server/backend` | medium | The harness result route and machine fact use existing report and storage patterns. | Yes | 1 for Agents files. Machines work can run beside 1. |
| 8 | backend | `server/backend` | medium | Three watch projections and a shared refresh follow the existing follower design. | Yes | 1 for Agents files. Shared Watch work can run beside 1. |
| 9 | backend | `server/backend` | medium | Services use existing startup, router, decode and worker patterns. Prior units own their domain logic. | Yes | 1–8 and the reviewed Link and Projects seams. Router test preparation can run earlier. |

Load. Allow one planner, four plan review seats, nine test writers, nine builders and one integrated code reviewer, for 24 seats in one vendor. The cross-vendor rule is unmet by the owner's decision of 2026-11-26. A remaining vendor allowance was unavailable in the planning evidence. The orchestrator checks the remaining 23 seats against that allowance before dispatch and sequences them as needed. The `server/backend` scope passed its check during planning. Linkage and continued scope validity at dispatch belong to the orchestrator.

</details>

<details><summary><b>Attack log (gate 7, tier M)</b></summary>

| Round | New findings | Outcome |
|---|---|---|
| 1 | Pending. | The bounded assignment ends at self-check. The orchestrator runs the first review, records findings and folds them before marking planning done. |

</details>
