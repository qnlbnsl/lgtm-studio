---
topic: go-s5-server-agents
status: done
tier: M
created: 2026-11-28
updated: 2026-11-28
epic: go-rewrite
---

# The server runs the first project lead through its machine

## How the server keeps the lead and its checkout

Sprint 5 lets the owner start a project lead, watch its answer grow, send a follow-up, cancel a reply and stop the lead. Agents stores the thread and supplies the Machines page’s occupied slots.

A disconnect or restore can leave a process in a checkout. The server keeps the checkout reserved until the machine confirms cleanup or the owner removes the machine. On reconnect, it checks the machine’s held starts before accepting another start.

## Key decisions

Projects writes the project and reservation. Agents writes the lead and first message in the same transaction. The website waits for the thread update before showing a completed reply as idle.

Restore feedback shows the failed start on the lead, uncertainty beside the message or cancellation it affects, a pending stop on the lead, and an unknown creation outcome in the original repository dialog. Build and verify those five effects now. The bell shows failed scans and restarts. Later changes to placement or copy go through the website plan. (seam 6)

[Decisions](decisions.md)

## Workstreams

### The server records each lead and its conversation

Starting a project saves its lead and goal. The server stores ordered output and keeps the conversation after machine removal.

### The owner can send a message, cancel one reply and stop the lead

Retries return the first response. Cancellation names one reply. An offline stop remains pending until matching cleanup.

### The website follows available choices, thread updates and agent capacity

The website reads leads, choices and the latest thread window. Startup prepares the database and routes before serving.

## Rollout order

1. Land the Contract declarations separately with the previous live peers. (seam 11)
2. Build and verify the nine work items with their frozen checks.
3. Hold all active revision changes for one joint candidate including Stack 1 and 2, Runner 9, Link 1–9 and the required Projects and Agents composition. Only that candidate can pass and publish the revision 3 gate. Before Stack dispatch, add `src/linktest/**` to its launch scope. Website item 1 edits `src/frontend/` only and observes the existing standalone sample; if it needs a producer change, assign a separate explicit scope first. The orchestrator owns the launch scopes and runs the full PostgreSQL gate on that candidate. (seam 11)
4. Run the paired and browser checks on the private host stack with the scripted agent. The owner separately runs the deployed journey. The Runner plan owns the adapter preflight outside the build.

---
<!-- ⛔ implementation details and gate evidence below; owner overview is complete -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

The [Sprint 5 design](../../../docs/specs/2026-11-27-running-an-agent-design.md) gives checks A1–A22. The [History design](../../../docs/specs/2026-11-28-server-authority-on-history-design.md) takes precedence and gives checks H1–H13. The [contract fold](../../../.foundry/go-rewrite/results/fold-go-s5-contract-r1.md#names-the-other-plans-of-sprint-5-build-against) fixes the Protocol Buffers names, limits and refusal sentences. The generated website and link packages are called `webv1` and `linkv1` below. Identifiers use lowercase version 7 universally unique identifiers (UUIDs). Text sizes count Unicode Transformation Format, eight-bit (UTF-8) bytes. JSON denotes the Protocol Buffers JavaScript Object Notation encoding. Each workstream (WS) names its evidence.

**Build evidence.** Write and freeze the named tests before implementation. Record the failing observation, green result and each isolated mutation. Use `storetest.NewDatabase` with real PostgreSQL and record that database cases ran without skips. A signed scripted peer controls report order. The Stack checks use the real client and scripted agent.

**WS-1. The server records each lead and its conversation**

The project write creates the reserved lead. The report writer records producer and release evidence.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 1 | A fresh schema builds and one mutation can store the lead and goal, bind its start, commit its feed and count its occupied slot. An aborted write leaves none of those records. | `TestAgentsMigration`, `TestLeadCreationAtomic` and `TestCountHeldLeads`. |
| 2 | A matching report can advance the lead or clear the reservation. Older reports preserve final state. Removing a machine retains the conversation and commits a bounded refresh. | `TestLeadReportLifecycle`, `TestLeadReleaseTransaction`, `TestLeadRunPromotion` and `TestAgentRemovalProjection`. |
| 3 | Output preserves identity, byte offsets and revisions. The scoped watch reads the consistent suffix and sends ordered changes. | `TestLeadOutputText`, `TestLeadOutputIdentity`, `TestLeadOutputToolAndNote`, `TestAgentThreadSnapshot` and `TestAgentThreadOrderedRevision`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 1 | Add the owned schema and the lead creation and counting boundary. | New `src/server/internal/agents/migrate.go` and companions follow `src/server/internal/projects/migrate.go`, `Migrations`, and `src/server/internal/projects/migrations/0001_projects.sql`. Use `src/server/internal/store/feed.go`, `Tx.RecordOnce`. |
| 2 | Apply start, terminal and run evidence and perform the Agents side of removal. | New `src/server/internal/agents/reports.go` and `removal.go` follow `src/server/internal/projects/reports.go`, `ApplyFolderSeen`, and `src/server/internal/projects/removal.go`, `RemoveMachine`. Use `src/server/internal/link/parts.go`, `RunChange` and `PartHooks`. |
| 3 | Persist ordered text, tool state and refusal notes. | New `src/server/internal/agents/output.go` follows the report-write pattern of `src/server/internal/projects/reports.go`, `ApplyFolderSeen`. The scoped reader in new `thread_watch.go` follows `src/server/internal/projects/watch.go`, `Service.WatchRepositories`, and `src/server/internal/store/read_feed.go`, `Store.Snapshot`. |

**Item 1. The lead, first turn and occupied slots.** Backend, medium, scope `server/backend`. A single migration and the existing Store write pattern cover one part's records. This item needs the generated contract and the Projects choice refusal seam. It can start beside item 7’s Machines work and item 8’s route and Watch work. It covers the Sprint 5 website record, storage and creation sections and the server portions of A1 and A19.

Create `src/server/internal/agents/{migrate.go,service.go,lead.go,thread.go,models.go,stop_intents.go,records_test.go}` and `src/server/internal/agents/migrations/0001_agents.sql`. Construct it with `agents.NewService(db *store.Store, sessions *auth.Sessions, registry *machines.Registry, commands CommandLink, projects ProjectLifecycle, follower *store.Follower, shutdown context.Context) *Service`. Its `CommandLink` uses the existing signatures `EnqueueCommand(context.Context, *store.Tx, string, *linkv1.Command, time.Duration) (string, error)` and `Presence(context.Context, machines.Querier, []string) (map[string]machines.Presence, error)`. `agents.Migrations() store.Migrations` embeds its numbered schema. The Service has immutable dependencies. Domain state belongs in PostgreSQL.

| Agents table | Columns and invariant |
|---|---|
| `agents` | `id`, `project_id`, `machine_id`, `name`, `harness`, `model_id`, `effort_id`, `permission_level`, `state`, `created_at`, `start_id`, `run_id`, `session_id`, `mode_id`, `active_turn`, `last_turn`, `holds_folder`, `failure_reason`, `failure_before_start`, `started_at`, `last_output_at`, `last_item_number`, `thread_revision` and `state_thread_revision`. Uniquely index the project and nonempty bound start. Index by machine, and by the starting deadline for the sweep. Role is always `AGENT_ROLE_PROJECT_LEAD`. Foreign references to other parts are historical identifiers. |
| `thread_items` | `agent_id`, `number`, `turn`, `began_at`, `revision`, `kind`, `text`, `tool_title`, `tool_status`, `tool_revision`, `note_kind` and `note_subject`. The primary key is `(agent_id, number)`. A user item satisfies `number = turn` and is the durable record of a known turn. Keep thread records on machine removal. |
| `thread_output_items` | `agent_id`, `item_id`, `start_id`, `run_id`, `turn`, `kind` and immutable `item_number` and `began_at`. Agents writes this private table. Its output reducer reads the primary key `(agent_id, item_id)` and uses its unique `(agent_id, item_number)` to materialize an item even after a gap (logic-r1 2, critic-r1 3, architect-r1 7). |
| `harness_choices` | `id`, `machine_id`, `harness`, `present`, `describe_command_id` and `result`. The machine and harness pair is unique. Store a validated website description or refusal and distinguish discovered but pending from absent. |
| `agent_stop_intents` | `machine_id`, `start_id`, `agent_id`, `owner_requested_by`, `requested_at`, `unknown_start` and `command_id`. The primary key is `(machine_id, agent_id, start_id)`. Agents writes and reads the key for action, reconciliation, settlement and release. The nullable command identifier points to the one unsettled attempt for that pair. An unknown start may have no Agent row (logic-r1 4, threat-r1 2). |
| `agent_deferred_settlements` | `machine_id`, `command_id`, `agent_id`, `start_id`, `turn`, `kind`, `outcome`. The primary key is `(machine_id, command_id)`. Agents writes it at settlement and reads by machine at the cutoff. Link owns the ledger outcome. The reducer groups effects by lead and exact turn and applies its fixed effect order (logic-r1 5, threat-r1 7). |

Use named checks for positive signed database counters, valid state and kind combinations, and a unique owner of each output item. Use only Agents-owned foreign keys. Reserving an item number increments the item counter. Each visible item insert or update increments the revision counter. Row checks allow an active turn only when the lead is working and require the working turn to exist as a user item. Use checked signed 64-bit arithmetic. Overflow aborts without consuming a number. A state transition or cleanup changes the stored current agent and captures the current thread head as its state barrier. `Agent.thread_revision` projects that barrier. Accepted output changes `last_output_at` and emits the Agent update while preserving the existing state barrier. Changes use the same Store transaction as records. Add an Agent save on topic `agents` with empty scope and the agent identifier as key. Thread item changes use topic `agent_thread`, agent identifier scope and `<item-number>/<thread-revision>` in positive decimal. Use `Tx.RecordOnce` for identical Agent references in one write.

**The two directions between Projects and Agents.** Projects declares `projects.AgentLifecycle`. Agents implements the following methods on `*agents.Service`. The caller supplies a transaction already holding the machine row lock.

~~~go
CountHeldLeads(ctx context.Context, tx *store.Tx, machineID string) (uint32, error)
CreateLead(ctx context.Context, tx *store.Tx, lead *webv1.Agent, goal string) error
BindLeadStart(ctx context.Context, tx *store.Tx, agentID, startID string) error
~~~

Projects allocates both identifiers, resolves the permission default to `PERMISSION_LEVEL_AUTOMATIC_REVIEW`, writes project and folder hold, and passes the chosen harness and optional values to `CreateLead`. `CreateLead` uses the latest usable machine choice after Projects checks. It inserts the lead as `STARTING` with `holds_folder=true`, last turn 1 and no active turn. Only the accepted current `AgentStarted` makes turn 1 active (logic-r1 3). It appends the goal verbatim as user item 1 at revision 1 and publishes the Agent barrier. Use the same database transaction timestamp for project and lead creation so the start deadline is the same. Projects stores the authorized `StartAgent` and calls `BindLeadStart` using the returned command identifier. Bind once. The same binding is harmless and a different binding fails the write. Projects returns both identifiers in the stored receipt. `CountHeldLeads` includes starting, working and idle and every final lead still holding the folder. A final lead contributes zero when its hold is clear. In the machine-locked create write, Projects compares this count with the saved limit capped at 64 before it writes a hold or calls `CreateLead`. Lowering the limit keeps existing holds and blocks further admission until the count is below the new limit. Machines writes the capped value and Projects reads it for admission. The Website reads the same value for display. Unknown starts are handled by the admission gate (threat-r1 1).

Agents declares `agents.ProjectLifecycle`. Projects implements the methods below. Only current start evidence can write the branch. Only correlated release evidence triggers the release call. The caller passes the same machine-locked transaction that applies the report. A database failure aborts the full write.

~~~go
RecordLeadBranch(ctx context.Context, tx *store.Tx, agentID string, branch *string) error
ReleaseLeadFolder(ctx context.Context, tx *store.Tx, agentID string, firstCommit *string) error
~~~

Projects alone changes the reservation row. Agents clears its `holds_folder` projection after the release call succeeds. Projects matches the saved hold to the lead and updates first-commit evidence only in that release transaction. Absent evidence preserves the saved value. Equal evidence is idempotent. A contradiction preserves the saved identity and still permits release of the correctly correlated hold. Use a fixed diagnostic. Machine removal clears the projection and deletes live folders through the two parts' removal callbacks.

The private selection lookup in `lead.go` reads the current stable choice inside `CreateLead`, under the machine lock. Only `claude` may start a lead. Require a usable description. Omitted options use adapter defaults. Effort alone must occur in the default-model efforts, model alone must occur in the models list, and effort with a model must occur on that model. Projects validates option shape and permission presence before receipt lookup. Agents returns the Projects-owned `projects.ErrLeadChoiceUnavailable` for an unavailable selection, and Projects maps it to `failed_precondition` with The selected agent choice is not available on this machine. Projects handles unsupported harness before calling the lifecycle. Item 7 writes descriptions and does not edit the lead writer (critic-r1 6, architect-r1 5, logic-r1 6).

The private writers in `stop_intents.go` read, insert or obtain intent by exact tuple, install a command only on a row without one, retire only the matching command, and delete only for exact confirmed cleanup or machine removal. Preserve the first owner attribution and its request time across repeat owner calls and automatic reuse. An owner request may attribute a previously automatic intent once. Item 2 uses these operations directly. Item 5 adds retry and settlement rules (logic-r1 6, logic-r1 8).

**Tests written first in `records_test.go`.** `TestAgentsMigration` checks six tables on blank PostgreSQL, rejects invalid counters and a second start binding, and preserves the first turn on restart. `TestLeadCreationAtomic` creates a lead with a seeded usable choice. Assert the starter, references and verbatim goal. Fail after bind and reread from a second connection to prove rollback. `TestAgentHarnessChoiceSelection` covers omitted and explicit choices, wrong-model effort, missing auto and unavailable or superseded descriptions. A signed-out replacement before write must give the fixed refusal and leave no committed lead, goal or feed. The joined gate checks the other parts. `TestCountHeldLeads` seeds every state across two machines, including final held and final free leads. Check each count and the decrement only at release. The first reds are missing schema, initializer, choice refusal or count.

**Ordering mutations.** Bind a second start over the first, use item zero for the initial goal, accept effort from the wrong model, or exclude a failed held lead from capacity. Require the matching test to fail independently.

**Item 2. Start, turn end, cleanup, run change and removal.** Backend, medium, scope `server/backend`. It adds lifecycle and release to the machine-locked report path. It follows item 1 and can run beside items 3 and 7 using the row schema. It covers lead correlation, finality and release in A1, A2, A4–A6, A9–A12, A19 and A21.

Create `src/server/internal/agents/{reports.go,removal.go,reports_test.go,removal_test.go}`. The callbacks are methods on `*agents.Service`. They take `(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.<Report>) error` for `ApplyAgentStarted`, `ApplyAgentStartFailed`, `ApplyTurnEnded` and `ApplyAgentEnded`. `RunChanged(ctx context.Context, tx *store.Tx, change link.RunChange) error` and `RemoveMachine(ctx context.Context, tx *store.Tx, machineID string) error` consume the lifecycle hooks. Build in order on the authenticated machine, exact agent and start, then the producing run and turn for reports that require them. A stale or foreign correlation consumes the event without a domain write. A Store or callback error rolls back event application and its mark.

For a Link hook with `link.UseFeedRefresh(ctx)`, pass that context through every nested lifecycle call. Persist all changes and thread revisions, and record once per affected topic with `Tx.RecordOnce`. Agents uses the global saved key `!refresh` for `agents`, `agent_thread` and `harness_choices`. Projects uses the global saved key `refresh` for `projects` and `repositories`. Each owning watch sets `watch.Source.RefreshKey` to its key. A refresh terminates the watch with the existing aborted response, so a replacement reads the committed snapshot. Keep the separate five-reference removal bound. A deferred creation outcome by itself records no feed reference. This publication rule applies to items 2–7. A hook without the marker keeps ordinary itemized publication. (seam 7)

| Evidence | Effect of applying it |
|---|---|
| `AgentStarted` | On a starting lead bind the first run, set the server persistence time, session and actual optional model, effort and mode. Transition to working with turn 1 and call `RecordLeadBranch` with the reported branch or absence. For a final lead with valid previously unseen start evidence, bind the producing run and turn 1 for historical output. Preserve failure phase, state, active turn, branch, stop intent and hold. A repeat preserves the first binding and a conflicting producer changes nothing. |
| `AgentStartFailed` | A matching failure before applied start gives the same-named `AGENT_FAILURE_REASON_` with `before_start=true` while the lead is starting. Close the saved goal turn with `THREAD_NOTE_KIND_AGENT_FAILED`. A confirmed owner stop during startup is handled by `AgentEnded` as the stop report. Matching release evidence for a final lead only clears its hold and stop intent. A start failure incompatible with an already applied live start is stale. |
| `TurnEnded` | Require the bound producer and exact active turn. Make the lead idle and clear that turn. `FINISHED` adds no note. `CANCELLED`, `REFUSED`, `NO_USAGE_LEFT` and `SIGNED_OUT` use the corresponding note kinds. `FAILED` uses `THREAD_NOTE_KIND_TURN_FAILED`. Preserve the durable turn-opening item for later known-turn cancellation. Keep a pending owner stop while idle. |
| `AgentEnded` | A live lead with owner intent becomes stopped. Use `THREAD_NOTE_KIND_AGENT_STOPPED` on the active or last turn, including turn 1 at startup. Otherwise fail it with the matching reason, mapping unrequested `STOPPED` to `PROCESS_ENDED`. Use `CLIENT_RESTARTED` when indicated or `AGENT_FAILED` for another failure ending an active turn. Derive the failure phase from applied start evidence. A final lead receives release only. |
| Either release report | Link supplies authenticated, approved, current-stream ordered application, including retained reports. Require the exact machine, agent and immutable start, a valid report kind and reason, and valid optional first-commit shape. A matching unknown intent is checked first and either release report closes only that intent, including one for an already released pair. An unbound held lead accepts matching `AgentStartFailed` or `AgentEnded`. A bound held lead accepts matching `AgentEnded`, including a cleanup report from a replacement run replayed by a third run. An applied start makes `AgentStartFailed` incompatible. The matched terminal report carries the sender’s durable refusal and teardown proof for that start. Run equality or identifier order adds no proof of release. Starting, output and turn changes retain their producer rules. A stale stream, wrong tuple, incompatible report or already-consumed release changes nothing. For a held lead, call Projects, clear the Agent hold and close that exact intent together. The release never binds a producer (architect-r1 1, logic-r1 1, critic-r1 5). |
| `RunChanged` | Fail previously bound working and idle leads on earlier runs with `AGENT_FAILURE_REASON_CLIENT_RESTARTED`. Add `THREAD_NOTE_KIND_CLIENT_RESTARTED` to the active or last turn, clear the active turn and retain the hold. Record automatic stop intent for cleanup and make one attempt when the promoted approved stream can receive it. Starting leads with no applied start, final leads and a same-run reconnect keep their state. |
| Machine removal | Link settles commands as removed and calls both parts in one write. This callback preserves stopped leads and marks other leads failed with `MACHINE_REMOVED`. It preserves a failure's recorded phase if already final. Close any active turn with `AGENT_FAILED`. Clear holds, stop intents, choices and deferred effects. Keep agents and thread history. Use one global saved `!refresh` reference per affected topic `agents`, `harness_choices` and `agent_thread`. An item changed here advances the thread and state revisions and uses the global thread refresh in place of an individual reference. Projects supplies one global repositories refresh and Machines supplies its removal reference. |

For an owner stop that interrupts startup, Runner buffers `AgentEnded(STOPPED)` after confirmed teardown and durable refusal. Runner includes that event in the watermark of the start result it would otherwise fail. Link applies the report first. Agents stops the starting lead, appends one stop note and releases the hold. An independent startup failure already applied remains final (threat-r1 4).

Use the common thread writer and the shared refresh rule for run changes and removals. Suppress itemized feed references while retaining item counters and thread revisions. Use constant feed size even for a long agent history or many folders. (seam 7) Keep the former machine identifier on historical records. Machine removal is the explicit final-reason exception in the design. It never moves a final agent into a live state.

**Tests written first.** `TestLeadReportLifecycle` in `reports_test.go` applies a start and immediate turn end. Check branch, timestamps and note kinds. Repeat stale reports after a new turn and late matching and conflicting starts after timeout. Require unchanged state, phase, branch, hold and intent. `TestLeadReleaseTransaction` checks pre-start refusal, owner stop before spawn, same-run end, unrequested stop, cancel ignored, first-commit evidence and wrong machine or start. Use a real registered callback with a signed peer for cleanup by run 2 replayed on run 3 after run 1 started the lead. Check original producer, stale-stream and unknown-intent controls. Fail Projects release once and verify rollback before replay. The joined gate checks the real mark and Projects first-commit write. `TestLeadRunPromotion` checks old bound live leads fail, unbound starts wait, same-run reconnect changes nothing and later cleanup preserves the restart reason. `TestAgentRemovalProjection` in `removal_test.go` seeds active and final leads with choices and pending work. Assert retained thread and identities, terminal projection and no more than three Agents refresh references. First reds are missing transition, release, run failure or refresh.

**Ordering mutations.** Release without the start match, let a late start publish working, bind a cleanup run as producer, or use per-agent removal references. Require the corresponding protected observation to fail independently.

**Item 3. Thread output and scoped delivery.** Backend, medium, scope `server/backend`. The reducer and watch share item identity and revision rules. It needs item 1 and the shared Watch marker from item 8. It can run beside item 2 using seeded producer bindings. It covers output in A1, A2, A8, A12, A13, A15 and A16.

Create `src/server/internal/agents/{output.go,output_test.go,thread_watch.go,thread_watch_test.go}`. The report reducer and its scoped watch share the same item numbers and revisions. `ApplyThreadOutput(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.ThreadOutput) error` accepts the matched machine, start, bound run, existing user turn and valid typed part. On first valid identity, reserve its immutable item number and start time and bind the identifier to start, run, turn and kind. Reserve before appending a gap note. A first gapped item stays hidden until a valid offset-zero piece materializes the reserved number with a new delivery revision. The gap note has its own number (logic-r1 2, critic-r1 3, architect-r1 7). Apply only an exact append through byte 32,768. Use checked offset and length comparisons before slicing. A piece may contain at most 16,384 bytes. Reject an empty piece, conflicting identity or excess stored length. Use the already filtered, valid text bytes for comparison. An identical contained piece is a no-op. Another offset mismatch preserves the stored text and appends `THREAD_NOTE_KIND_OUTPUT_MISSING` on the same turn. A fresh valid offset-zero piece can fill an item first seen at a gap. Keep the highest valid positive tool revision. Repeat the same revision and value as a no-op. A conflicting equal revision emits a fixed diagnostic and keeps the stored tool. Map `PERMISSION_REFUSED` output to the same-named note and retain its first masked subject. An identical repeat changes no item or revision. A conflicting repeat keeps the first note and emits a fixed diagnostic, even under a new numbered event (architect-r1 3, logic-r1 2, critic-r1 3, threat-r1 8). Enforce the 512-byte tool title and the 1,024-byte note subject caps. Runner handles character replacement and filtering before Link numbers output. Agents preserves exact valid data and emits fixed diagnostics without raw output.

Accept correlated historical output after finality or an earlier turn's end. It may update the text, tool, note and output persistence time. It never changes the terminal state barrier or turns a late output into new actionable work. An ordinary report uses one item feed reference and an Agent save when its public output time changed. A Link hook selected for refresh uses item 2’s rule for both topics, including the scoped thread watch. In that mode the saved key is global and the thread revision still advances. Set `watch.Source.RefreshKey` to `!refresh`. (seam 7)

**Tests written first in `output_test.go`.** `TestLeadOutputText` takes 16,383 single-byte characters followed by a four-byte character and one single-byte character. Check byte append positions, then the 32,768-byte item rollover and 16,385-byte piece refusal. Duplicate, overlapping, conflicting, gapped and overflowing data must preserve accepted bytes. `TestLeadOutputIdentity` applies A at a gap, B at zero, then A at zero. A’s reserved number precedes B and the gap note. A’s recovery revision follows B. Reopen to check item-number order. Include wrong run, start, machine, turn and kind and late accepted output after finality. `TestLeadOutputToolAndNote` sends tool revisions 2, 1, equal identical, equal conflicting and 3. Expect only two tool changes. Repeat a refusal note identically and with a conflicting subject at fresh event numbers. Keep one note with its first number, revision and subject. Emit a fixed diagnostic on conflict and refuse a title or subject one byte over. First reds are missing content, identity, ordering or tool rules.

**Ordering mutations.** Treat offsets as character counts, let a duplicate append a second time, allocate a new number on gap recovery, append a second runner note, or replace a tool with a lower revision. The associated output test must fail.

Implement the generated `WatchThread` signature with the shared follower and the common refresh marker from item 8. Authorize before examining identifier or existence. Return `invalid_argument` with The identifier, turn, or agent choice is invalid. for a malformed identifier. Return `not_found` with The agent was not found. for a valid unknown identifier (critic-r1 9). All Agents watches use the shared authorization recheck, shutdown, send deadline and fixed lag and session errors.

In one snapshot read the feed position, thread head, newest suffix and older flag. Read at most 501 rows in descending item number. Keep the newest ordered suffix that fits 500 items and 2,097,152 bytes of user and agent text, tool titles and note subjects. Fixed note text costs zero. Send the suffix ascending, with `has_older_items` only if an older saved row was excluded. For a saved reference load the full current item and stamp the delivery revision from its scoped key. Emit each reference in feed order. The thread has no individual removals in Sprint 5.

`TestAgentThreadSnapshot` in `thread_watch_test.go` tests a synthetic empty sender at revision zero, separate from the end-to-end stored lead fixture that always has a goal. Verify populated head, exact and excess window limits, thread isolation, the malformed and unknown identifier refusals and session precedence. `TestAgentThreadOrderedRevision` holds delivery and commits A at one revision, B at the next and an A update at the third. Expect the newer body of A stamped with the first revision, then B and then A’s final revision. A separately seen terminal Agent at the last barrier still needs the matching ordered frame. Reopen after refresh and check the replacement. Tests first fail on missing read behavior. Mutate the snapshot to read its revision separately or stamp a saved frame from the advanced row (threat-r1 9).

**Design artifact.** Use the Sprint 5 agent state and thread briefs.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A failure frees a checkout that might still be in use. | High | Keep the hold through inference and settlement. Release under the machine lock with exact cleanup correlation and transactional Projects updates. |
| A late report overwrites a final state or changes a newer turn. | High | Match the start, producer and turn. Preserve first binding and use focused late-report assertions. |
| A long stream duplicates text or moves the barrier ahead of an unseen thread change. | High | Compare exact bytes, keep ordered revisions and send the saved item through the common Watch. |

**Verify.** The orchestrator runs `deploy/test/with-postgres.sh -- go test ./src/server/internal/agents -run 'Test(AgentsMigration|LeadCreationAtomic|CountHeldLeads|LeadReportLifecycle|LeadReleaseTransaction|LeadRunPromotion|AgentRemovalProjection|LeadOutput|AgentHarnessChoiceSelection|AgentThread)' -count=1 -v` on the host and verifies that the named cases pass without database skips. A worker can compile the package with `go test ./src/server/internal/agents -run '^$'`. Physical process and guard evidence is part of the Stack checks in rollout step 4.

**WS-2. The owner can send a message, cancel one reply and stop the lead**

Receipts protect actions from repeat execution. Durable stops and fresh inventory handle reconnect.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 4 | Requests use canonical identities and stable replies. A cancellation can affect only the named turn. An offline stop persists. | `TestAgentSendReceiptAndPrecedence`, `TestAgentCancelExactTurn` and `TestAgentStopIntentReceipt`. |
| 5 | Ordinary results follow their command's evidence rules. Overdue starts fail while still held, and settled stop attempts are replaced until cleanup. | `TestAgentCommandOutcomeMatrix`, `TestAgentStartDeadline`, `TestAgentStopReplacement`, `TestAgentHistoryCutoff`, `TestAgentWatermarkFanout` and `TestAgentHistoryFanout`. |
| 6 | A fresh inventory reconciles held starts, then invokes the frozen cutoff reducer. Replacing an inventory cannot clear another pair’s hold or stop pointer. | `TestAgentStartsReconcile` and `TestAgentStartsCutoffOrder`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 4 | Accept keyed message, cancellation and stop requests. | New `src/server/internal/agents/actions.go` follows `src/server/internal/projects/operations.go`, `runFolderOperation` and `folderRequest.receipt`. Use `src/server/internal/store/receipts.go`, `Store.WriteOnce`. |
| 5 | Implement settlement, the deferred reducer and the Agents sweep. | New `src/server/internal/agents/settlement.go` and `sweep.go` follow `src/server/internal/link/outbox_result.go`, `finishCommand`, and `src/server/internal/link/outbox_sweep.go`, `RunCommandSweep`. |
| 6 | Reconcile current inventory and call the existing reducer in the same write. | New `src/server/internal/agents/inventory.go` use `src/server/internal/link/history_admission.go`, `reconcileHistory`, and `src/server/internal/link/admission.go`, `promoteRun`. |

**Item 4. Send, cancel and stop requests.** Backend, medium, scope `server/backend`. Three small methods share one receipt pattern and the named domain transitions. It depends on items 1 and 5 and can run beside items 6 and 7. It covers Sprint 5 call, turn and refusal rules and A3, A4 and A6.

Create `src/server/internal/agents/{actions.go,errors.go,actions_test.go}`. Implement the three generated unary handler signatures on `*agents.Service`. Router authentication establishes the owner before decode. A direct service invocation also requires `api.SessionVerifier`. Validate the decoded request and exactly one nonempty `Lgtm-Request-Key` field before any mutable reference. Apply existing Store text and 256-byte key checks. Hash the decoded values, excluding unknown wire fields. Use the authenticated single owner principal `owner` and generated procedure name in the Store fingerprint identity. Keep stable semantic fingerprints across binary and JSON. Return the matching committed receipt before the mutable checks, including after disconnect, removal, turn completion or a lost response. A key already used for different caller-scoped intent gets the fixed conflict. Only successful replies have receipt bytes.

A fresh write resolves the agent and its immutable machine identifier. Read that identifier before taking any write lock. Lock the machine first, then reread the agent in the same transaction. Check approval and current held presence for Send and Cancel. The owner may record Stop while disconnected. The agent can be historical after removal. Fresh online actions then return the missing-machine error, and a fresh Stop on an already final historical lead gives the agent-ended refusal. Receipt lookup precedes both paths.

| Method | Checks after receipt and effect |
|---|---|
| `SendMessage` | Check connectivity, then final, stopping, starting and active turn in the specified order. Text must be valid UTF-8, nonblank, free of a zero byte and at most 32,768 bytes. Keep its bytes verbatim. On idle, append a user item whose number opens the turn, mark working and queue `Prompt` with exact agent, start, turn and text for two minutes. Its turn is the reply. One commit includes that state, item, command, reply and feed. |
| `CancelReply` | The identifier must be valid and the turn positive. Check connection before inspecting turn age. Use a user item with that turn number as proof it opened a turn. A known ended or superseded turn succeeds with no command. While the lead is still starting, a request naming its saved goal turn also succeeds with an empty, replayable reply and no command or state change. A4’s before-write cancellation applies to a subsequent active `Prompt`. The Website reads no active turn before an applied start (logic-r1 3). A positive number that never opened a turn returns the turn-not-found refusal, even if it is an output item number. A positive number outside the database integer range is a well-formed unknown turn. An exact active turn queues one `CancelTurn` with agent, start and turn for two minutes. Reply empty and rely on a matching terminal report for state. The server sends no `CancelTurn` for a lead whose start has not applied. (seam 6) |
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

Reuse Projects’ fixed Store errors for cancellation, deadline, busy write, unknown commit and outage. Use fixed errors for Structured Query Language (SQL) and harness failures.

Direct website writes keep their itemized references. Run the shared Agent and thread writers under item 2’s refresh rule when a Link hook invokes them. Pass the hook context into those writers. (seam 7)

**Tests written first in `actions_test.go`.** `TestAgentSendReceiptAndPrecedence` proves one turn and command, busy refusal, exact bytes, replay offline after turn completion, key conflict across body or procedure, and queue rollback. Observe state, command, receipt and feed. Include 32,768 and 32,769 bytes, valid and uppercase or wrong-version identifiers, malformed key, missing agent and offline, final, stopping, starting and active collisions. `TestAgentCancelExactTurn` distinguishes active, ended, superseded, output-number, future, zero and offline targets. The saved goal is inactive while starting and records a replayable empty no-op. After applied start a fresh key queues the exact turn. Check a later held prompt separately. `TestAgentStopIntentReceipt` repeats an offline stop at a later controlled time with the same and a different key. Require one intent, the first time and attribution, and empty replies. Automatic cleanup preserves both. After release, a fresh call gives the ended refusal and the old key replays. First reds are missing effect or refusal precedence.

**Ordering mutations.** Check connectivity before receipt replay, use the current turn in place of a cancellation's named turn, or overwrite attribution on a second stop. The associated request test must fail.

**Item 5. Ordinary results and stop delivery.** Backend, medium, scope `server/backend`. The result reducer shares the sweep’s machine lock. It needs items 1 and 2 and can run beside item 3's integration and item 8. It covers the Sprint 5 command and clock sections, A3–A7 and A9–A12. Its reducer is called by item 6.

Create `src/server/internal/agents/{settlement.go,sweep.go,history.go,settlement_test.go,sweep_test.go,history_test.go}`. The hooks are `SettleCommand(ctx context.Context, tx *store.Tx, settlement link.Settlement) error` and `StreamAdmitted(ctx context.Context, tx *store.Tx, admission link.Admission) error` on `*agents.Service`. Supply `Sweep(ctx context.Context, now time.Time) error` for a controlled deadline and `RunSweep(ctx context.Context, report func(error))` for application startup and each 30-second tick. Each sweep reads the candidate identifiers again under the lock of one machine in a Store write. Recheck state, outstanding intent and presence under that lock. In production read PostgreSQL `clock_timestamp()` after taking the lock. Fail starting at or after `agents.created_at + interval '8 minutes'`. The tick schedules the pass. Only the controlled Sweep entry supplies time for deadline tests (logic-r1 7). Process other machines after one fails and return a fixed sweep diagnostic. Link owns command expiry, the 23-hour offer limit, 24-hour receipt and settlement horizon, staged-result ordering and its hourly sweep.

The suffixes in the failure and note columns refer to the corresponding `AGENT_FAILURE_REASON_` or `THREAD_NOTE_KIND_` values in the fold. Use the stored action's exact machine and start. For prompt and cancellation, require the named turn still active before changing it. The following table applies to ordinary settlements. The cutoff uses the last column. Link owns the actual ledger result throughout.

| Command | Done | Failed | Expired or unsupported | Interrupted | Timed out | Removed | `history_restored` |
|---|---|---|---|---|---|---|---|
| `StartAgent` | Applied start or finality wins. An ordinary covered done start still lacking its report fails with `OTHER` and keeps the hold pending cleanup. Use `HISTORY_RESTORED` only for an unresolved repair cutoff. Queue cleanup for the exact hold. (seam 6) | Preserve prior applied report. Otherwise still starting fails with `OTHER` and asks for cleanup. | Still starting fails with `START_NOT_DELIVERED` and asks for cleanup. | Still starting fails with `START_INTERRUPTED` and asks for cleanup. An exact cancellation received by the runner before the initial goal uses `COMMAND_OUTCOME_INTERRUPTED` and the same failure path. Keep the hold pending exact cleanup or machine removal. (seam 6) | Preserve the eight-minute failure. If still starting, record `START_TIMED_OUT` and ask for cleanup. | Removal callback owns final state and hold. | If still starting at the cutoff, fail with `HISTORY_RESTORED` and ask for cleanup. |
| `Prompt` | Keep state and wait for exact terminal evidence. | With exact active turn, return to idle with `MESSAGE_NOT_DELIVERED`. | Same as failed. | Run change owns failure. | With exact active turn, fail with `MACHINE_DID_NOT_ANSWER` and ask for cleanup. | Removal callback owns final state and hold. | If still active at the cutoff, write `HISTORY_RESTORED` and keep the turn active. |
| `CancelTurn` | Keep state and wait for exact terminal evidence. | With exact active turn, write `CANCELLATION_NOT_DELIVERED` once for that turn and keep it active (critic-r1 1). | Same as failed. | Run change owns failure. | Same as failed. | Removal callback owns final state and hold. | If still active at the cutoff, write `CANCELLATION_UNCONFIRMED` and keep the turn active. |
| `StopAgent` | Retire only this matching command pointer. The intent and hold persist until confirmation. | Same as done. | Same as done. | Same as done. | Same as done. | Removal clears the intent. The individual settlement emits no domain change. | Same as done. The owner attribution persists and the next eligible attempt uses a fresh identifier. |
| `DescribeHarness` | Apply only a matching report in item 7. Settlement leaves the choice as stored. | Same as done. | Same as done. | Same as done. | Same as done. | Removal clears choices. | Same as done. |
| `MakeRepository` | Projects preserves an applied report. Without one the result is unknown. | Same as done. | Without an applied report the command was not taken. | Same as done. | Same as done. | Projects reports machine removal for open or unknown operations. | At the cutoff, unresolved creation is unknown. A matching late report may resolve the retained original operation. |

Failure of a starting lead leaves one `AGENT_FAILED` note on turn 1 with `before_start=true`. Failure of a bound lead with an active turn leaves that note unless report or run evidence requires a more specific one. A failure without qualifying cleanup retains its hold and creates or reuses automatic intent. Preserve existing owner attribution. The eight-minute sweep is independent of command expiry.

An action and the sweep use held approved presence. On approved `StreamAdmitted` with `admission.Ready`, use the admitting callback under the machine lock, since the hub is still publishing that stream. Check approval from the registry in the same write. An approved promotion can retry intents created during replay. At fresh inventory retry existing live owner stops, known final held cleanup and unknown cleanup without waiting for a sweep tick. Each path keeps one outstanding command per exact intent. Link controls delivery behind the first-frame and replay fences. An exact settlement retires only the matching pointer. One outbox reference wakes Link per machine (architect-r1 2, logic-r1 4).

Item 5 owns `history.go` and `history_test.go` as a separately frozen reducer. For flagged Start, Prompt and Cancel, write one deferred row per command and leave the ledger outcome with Link. The private `applyDeferredSettlements(ctx context.Context, tx *store.Tx, machineID string) error` is implemented by this item and called by item 6 after liveness. Recheck finality and correlation. Apply the exact active prompt effect, then ordinary and history cancellation notes in that order if the turn is still active. Keep at most one note of each kind per exact turn, including ordinary results before the cutoff. Preserve both cancellation facts when both apply. A still-starting deferred done start without its report fails with `HISTORY_RESTORED`. A known non-done outcome follows its ordinary row unless it is `history_restored`. Done Prompt and Cancel require their own terminal report. Delete consumed rows in the same transaction. `TestAgentHistoryCutoff` uses saved rows after a service restart. Require the complete ordered note sequence, unchanged turn, hold and ledger, ordinary and repair start reasons, terminal evidence and no duplicate note on rollback, replay or an earlier ordinary result. Mutate the reducer to drop the ordinary cancellation notice or infer terminal state from done Prompt (logic-r1 5, threat-r1 7, threat-r1 3, logic-r1 6).

Apply item 2’s refresh rule during admission repair, promotion and covered-result fanout. Keep the effect order and exact-turn note deduplication. An unchanged Agent needs no save. The applying write permits at most seven references, five domain topics plus one Machines save and one outbox wake. A deferred creation outcome alone adds none. `TestAgentWatermarkFanout` in `settlement_test.go` stages at least 257 results across distinct turns and includes repeats of one exact cancellation and overlapping run promotion. Require all ledger rows to settle, all eligible effects to persist, and one committed mark with only the affected Agents topic markers. Assert one note per matching turn and kind. In the no-promotion control the exact turn stays active. `TestAgentHistoryFanout` in `history_test.go` covers the three note kinds across 64 active leads at cutoff. Require an unchanged Agent projection, persisted thread revisions and one global thread marker. Mutate the publication back to itemized references. Link item 7’s `TestServerLinkRevisionThreeFeedBudget` proves the assembled threshold, including readiness and watch replacement. (seam 7)

**Tests written first.** `TestAgentCommandOutcomeMatrix` in `settlement_test.go` covers the whole Agents table with `DeferForAgentStarts=false`, old and current correlation, active and final states, and applied or missing report evidence. Check note, turn, phase and hold. Apply an interrupted pre-goal start without a start or conflicting terminal report. Require `AGENT_FAILURE_REASON_START_INTERRUPTED` and the still-held folder until exact cleanup. Contrast the ordinary covered done and unresolved repair cutoff reasons. (seam 6) Apply an owner-attributed startup stop before the covered failed start result and require one stop note and one release. Contrast an independent failure applied first. `TestAgentStartDeadline` in `sweep_test.go` checks just before, at and beyond eight minutes using the stored creation time. The real tick control observes one note and a held slot when the deadline passes. (seam 9) `TestAgentStopReplacement` settles two attempts, one expired and one history-restored or timed out. Pause the sweep before same-run offline-stop reconnect. Require one attempt from admission, no duplicate at inventory or sweep and a fresh pointer per settlement. Done without cleanup still retries. Assert original requester and release only on matched confirmation. First reds are missing effect, timeout or replacement.

For H8 run `LostWelcome` and `WithPendingSetState`. For H13 run `WaitingResult` and `PendingRun`. Retain the amended History test observations after the suffix change. In Stack's disposable database, update the exact test lead's `agents.created_at` to just before or just beyond eight minutes, then observe the ordinary thirty-second sweep and its real failure transition. Agents item 5 proves both sides of the threshold against the same column. Stack writes this fixture and uses no production clock setter. The named paired receipts belong to Stack, including H8 in items 1 and 5 and H13 in items 1 and 6. (seam 9)

**Ordering mutations.** Clear the hold on expired or done stop, treat done Prompt as turn end, or stop retrying after the first replacement. Require the named matrix or sweep test to fail independently.

**Item 6. Fresh held starts and the start gate.** Backend, medium, scope `server/backend`. Reconciliation reuses both reducers under the machine lock. It needs items 1, 2 and 5 and can run beside items 3, 4 and 7. It covers A9–A12 and the Agents extensions of H1, H5–H8 and H13 (architect-r1 6, threat-r1 6, logic-r1 6).

Create `src/server/internal/agents/{inventory.go,inventory_test.go}`. Agents implements `AgentStartsApplied(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentStarts) error` and `AllowAgentStart(ctx context.Context, tx *store.Tx, machineID string) (bool, error)` on `*agents.Service`. Link invokes the hooks of those names. Link calls Agents before Projects on the first fresh inventory of the current approved stream above both announced numbers, after retained replay and promotion. Link provides `(*link.State).AllowAgentStart(ctx context.Context, tx *store.Tx, machineID string) (bool, error)` as a combined read. Projects calls it before folder eligibility and maps a false result or enqueue’s `link.ErrAgentStartsNotReady` to the fixed unavailable reply.

1. For each recorded working or idle lead, require an exact machine, agent, start and producing run with `process_alive=true`. Missing, dead or conflicting evidence fails it with `PROCESS_NOT_REPORTED` and ends an active turn with `AGENT_FAILED`. Preserve applied finality and prior run-change failure. Leave an unbound starting lead without a settlement pending, including a handed-over but unsettled start. Its next valid report, settlement or deadline decides it. Never-offered starts remain queued. Inventory creates no producer binding.
2. For a reported pair without a matching held lead, keep a separate exact-tuple unknown cleanup intent even if an identifier overlaps a known pair. Preserve the original intent, pointer and hold. Recheck exact correlation for all cleanup paths. A previously released pair is cleanup-only. Missing entries do not clear unknown cleanup. Only its matching confirmation or removal clears it. The Agents gate stays closed while an unknown intent exists. Known final held leads request cleanup. Retry pending live owner stops as well.
3. Invoke `applyDeferredSettlements` after liveness. Queue any remaining eligible stops before returning. An error rolls back the domain effects, intent and command writes, inventory mark and readiness. The persisted deferred rows are available to the next fresh apply. Keep the Link context through liveness, the deferred reducer and any nested release or branch calls. Publish by item 2’s refresh rule in that write. (seam 7)

**Tests written first in `inventory_test.go`.** `TestAgentStartsReconcile` distinguishes living, missing, dead, stale-run, never-offered, handed-over unsettled, final and unknown pairs. In successive inventories claim a known start for a different agent. Observe both pointers and original attribution. Confirm each tuple separately and show only the matching hold or intent clears. Reopen after omission and show the unknown gate remains closed. `TestAgentStartsCutoffOrder` stages a deferred effect for a lead that liveness first makes final, then a fixture where the turn stays active. Require only the eligible note. Force stop enqueue to fail and observe rollback of reconciliation and consumption. The first reds are incorrect liveness, tuple isolation or in-transaction cutoff order.

**Ordering mutations.** Reuse a conflicting tuple’s pointer, clear unknown intent on absence, or invoke the reducer before liveness. Require the corresponding test to fail.

**Design artifact.** Use the Sprint 5 and History feedback tables.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A repeated request stores a second prompt or targets its successor. | High | Use the Store receipt before mutable preconditions and preserve the human's exact turn. |
| A lost Welcome strands history effects or lets an unknown start occupy the next checkout. | High | Persist effects and unknown cleanup in the machine-locked write. Reconcile before opening the gate and require independent release evidence. |
| A completed command or offline period gets mistaken for completed cleanup. | High | Keep attributed stop intent and use the exact cleanup report as the release predicate. Test repeated replacement. |

**Verify.** The orchestrator runs `deploy/test/with-postgres.sh -- go test ./src/server/internal/agents -run 'TestAgent(SendReceipt|CancelExact|StopIntent|CommandOutcome|StartDeadline|StopReplacement|Starts|History|Watermark)' -count=1 -v` on the host and checks the named cases ran without skips (critic-r1 2, architect-r1 4). A worker can compile the package with `go test ./src/server/internal/agents -run '^$'`. The paired repair, teardown and producer observations are Stack checks in rollout step 4.

**WS-3. The website follows choices and lead state through guarded routes**

The follower supplies lead and choice lists. Delivery and startup have independent tests.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 7 | Scans and matching descriptions update stable visible choices. Facts preserves the root and caps advertised capacity. | `TestAgentHarnessChoiceReports`, `TestAgentCollectionWatches` and `TestMachineRepositoryRootFacts`. |
| 8 | The protected router dispatches nine additions, advertises mounted services and enforces session, origin and decode rules. The shared refresh ends an affected watch after authorization. | `TestAgentRouterRoutesAndDiscovery`, `TestAgentRouterBodies` and `TestWatchGlobalRefresh`. |
| 9 | Normal startup migrates and wires both parts before listening, and shutdown joins the sweep. Missing hooks and failed migrations prevent readiness. | `TestAgentAppRegistration`, `TestAgentAppShutdown` and `TestAgentMigrationFailureFromCommand`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 7 | Save descriptions and root, and serve the whole lead and choice lists. | New `src/server/internal/agents/choices.go` follows `src/server/internal/projects/reports.go`, `ApplyFolderSeen`. New `collection_watch.go` follows `src/server/internal/projects/watch.go`, `Service.WatchRepositories`. `src/server/internal/machines/store.go` contains `Registry.ApplyFacts`. |
| 8 | Extend common delivery guards and refresh. | `src/server/internal/watch/watch.go` contains `Source` and `readChange`. `src/server/internal/api/server.go` contains `NewHandler` and `router.serveWeb`. `src/server/internal/api/session.go` contains `GetServer`. `src/server/internal/api/session_decode.go` contains `redactingProjectService`. `src/server/internal/api/link_decode.go` contains `linkOpenProto.Unmarshal` and `openEventWireSize`. (seam 5) |
| 9 | Compose the services, callbacks and lifetime. | `src/server/internal/app/start.go` contains `startup.run` and `startup.release`. `src/server/internal/app/projects_hooks.go` contains `registerProjectHooks`. `src/server/cmd/lgtm-server/main.go` contains `serve`. |

**Item 7. Choice records, machine facts and the two collection watches.** Backend, medium, scope `server/backend`. The choice writer and collection watches share a projection. It needs items 1 and 8 for the Agents files and can run beside items 2–6. The Machines write can start alongside item 1. It covers A17–A19 and the collection portion of A21.

Create `src/server/internal/agents/{choices.go,choices_test.go,collection_watch.go,collection_watch_test.go}`. Change `src/server/internal/machines/store.go` and create `src/server/internal/machines/repository_root_test.go`. `Registry.ApplyFacts` preserves the presence of `Facts.repository_root` and saves `AgentLimit` capped at 64. A zero limit permits no start. Machines writes the facts. Link reads the optional root via `func (m Machine) RepositoryRoot() *string` and provides the current approved-stream root to Projects through `CurrentRepositoryRoot(ctx context.Context, tx *store.Tx, machineID string) (string, error)`. Projects consumes the Link read. The Machines page keeps `Client.workspace` as its display path and reads the capped `Client.agent_limit`. Lowering capacity leaves the existing holds intact (threat-r1 1).

Implement `ApplyHarnessesFound(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.HarnessesFound) error` and `ApplyHarnessDescribed(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.HarnessDescribed) error`. One accepted scan with any installed `claude` entry stores one five-minute `DescribeHarness`. A nonempty version signals installed. Keep the stable machine and harness identifier and newest command. Removal from inventory invalidates the result and emits a removed choice. Rediscovery reuses the identifier. A new description request keeps the current stored result until its matching report. A Link hook selected for feed refresh publishes a single global `!refresh` for affected choices under item 2’s rule. Persist choice invalidation and stable identity before publication. (seam 7) A first pending pair is visible with an absent `HarnessChoice.result`. Agents writes it and Website treats it as unavailable, with no new arm (critic-r1 4).

Link validates a nested `HarnessDescription` at up to 32,768 encoded bytes including `cut` and a complete event at up to 49,152 bytes. Runner packs the ordered prefix. Agents retains the accepted order and marker. A matching newest refusal replaces the old choice. A signed-out description is unusable. A signed-out description without choices maps to `HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT`. A signed-in description missing a usable base or `auto` maps to `HARNESS_DESCRIPTION_FAILURE_OTHER`. Older descriptions and ordinary settlements preserve the latest choice (critic-r1 4, threat-r1 5).

Implement generated `WatchAgents` and `WatchHarnessChoices`. Use whole snapshots sorted by identifier, then whole records and stable removals at the shared feed position. Set `watch.Source.RefreshKey` to `!refresh` on both global sources and on the scoped source in item 3. (seam 7) Report lag or refresh with `aborted` and The watch fell behind and must be reopened. Use the fixed missing and ended-session messages. The website counts `Agent.client_id` by the same final-and-free exclusion as `CountHeldLeads`.

**Tests written first.** `TestAgentHarnessChoiceReports` in `choices_test.go` asserts one command for a duplicate-installed scan, stable pending projection, newest result, cut and ordering, stale refusal, inventory removal and rediscovery. Link item 7’s assembled fixture supplies a cut nested description of exactly 32,768 received bytes and a 32,769-byte received description that merges below the limit. Require the first choice change, and an advancing mark with no choice effect for the second. Item 8 owns received-size decoding. (seam 5) `TestAgentCollectionWatches` in `collection_watch_test.go` sees initial collections, saves and a stable removed choice, then session revocation on idle and blocked watches. `TestMachineRepositoryRootFacts` saves present and absent roots and limits 4, 65, 64, 1 and 0. Assert the root, normalized limit and distinct workspace round trip without mutation of Agent holds. First reds are missing choice, watch or preserved fact. Mutate newest-result correlation or strip the root.

**Item 8. Protected routes and the shared watch refresh.** Backend, medium, scope `server/backend`. This is the existing delivery layer. Router tests use generated handler doubles and can start as soon as the contract lands, alongside item 1. The shared refresh does not require an Agents implementation. It covers the Sprint 5 router assertions in A1, A3, A17–A20 and A22.

Change `src/server/internal/api/{server.go,session.go,session_decode.go,link_decode.go}` (seam 5) and create `src/server/internal/api/agents_test.go`. Change `src/server/internal/watch/{watch.go,watch_test.go}`. Add `api.Options.Agents lgtmv1connect.AgentServiceHandler`. App writes the option and the router reads it. Mount the six Agent and three new Project procedures with generated route names. Reuse origin, session, deadline and watch write-deadline guards. Advertise the exact mounted full names `lgtm.v1.ProjectService` and `lgtm.v1.AgentService` through `GetServer` at website revision 1. Preserve Project-only discovery and existing folder transport caps. Only `SendMessage` and `CreateProject` get 262,144 decoded bytes after decompression. Other new methods use the existing 32-kibibyte cap. Their text limit stays 32,768 decoded bytes.

For the nine protected additions, extend the current redacted decode marker to Protocol Buffers binary as well as JavaScript Object Notation (JSON). Gate session and origin before decoding. Have each decoder mark failure, with the same fixed refusal in unary interception and the four streaming wrappers. For a successful binary parse remove a top-level unknown marker identical to the reserved sentinel before dispatch, so valid unknown fields cannot forge a decode failure. Preserve existing size errors. This extends the existing marker to a new codec. **UNREVIEWED MECHANISM** applies to binary sentinel normalization because the existing JSON decoder discards unknown fields by design (critic-r1 9).

Composition owns the received nested-description check in `src/server/internal/api/link_decode.go`. Under message merging, charge surviving description bytes, preserve the valid event number on a decodable oversize, and discard the report before domain application. The 32,768-byte cap includes the encoded `cut` flag. Use the received-size pattern in `openEventWireSize`. Reset the merge group when another recognized Open, report or result arm replaces it. Keep the complete 49,152-byte Event and the 65,536-byte outer link limit independent. The outer limit covers transmitted and decompressed bytes. Link item 7 owns `TestSprintFiveLinkFrameBudgets` and the assembled mutation which omits the received check while keeping the choice callback live. (seam 5)

Add `RefreshKey string` to `watch.Source[T]`. Projects sets it to `refresh` for `projects` and `repositories`. Agents sets it to `!refresh` for `agents`, `agent_thread` and `harness_choices`. (seam 7) Shared Watch reads it before scope filtering, then uses its existing bounded authorization read before returning `store.ErrWatchLagged` on a matching global saved marker. A session failure wins over refresh. The marker reaches neither `Load` nor the sender. Other rows use the existing match rules.

**Tests written first.** `TestAgentRouterRoutesAndDiscovery` in `api/agents_test.go` asserts all nine protected dispatches using doubles, both names independently and together, no names with neither group, and no dispatch for denied origin and missing or expired session. Send malformed binary message bytes and malformed JSON separately through actual unary and streaming dispatch. Require `invalid_argument` with The request body is invalid. Test the valid binary sentinel collision and the unauthorized malformed cases. `TestAgentRouterBodies` uses typed length sentinels to distinguish the semantic limit from transport. Deliver both exact and one-byte-over text through binary and plain and worst-escaped browser JSON, then exceed the transport bound with a compressed valid request. Assert the existing folder cap. `TestWatchGlobalRefresh` in `watch_test.go` verifies matching global refresh, unaffected source and scope controls, revoked session before the next tick, and replacement snapshot. First reds are an absent route, wrong cap or missing refresh. Mutate the discovery mount, decode cap or authorization order.

**Item 9. Application composition and lifetime.** Backend, medium, scope `server/backend`. This item wires the tested router and domain hooks using the existing startup path. It follows items 1–8 and the Server Link and Server Projects interfaces. The joined sprint gate owns the cross-part cases. **UNREVIEWED MECHANISM** for critic-r1 7. Keep one plan by moving broad scenarios to the already required sprint gate and freezing the router, composition, deferred reducer and liveness tests independently (architect-r1 6, logic-r1 6, threat-r1 6).

Change `src/server/internal/app/{start.go,projects_hooks.go,link_stream_test.go,commands_test.go,review_commands_test.go,projects_test.go}` and `src/server/cmd/lgtm-server/main_test.go`. Create `src/server/internal/app/{agents_hooks.go,agents_test.go}`. Agents owns the named app fixture files. In the joint cutover update their signed peers to revision 3 and qualify startup with the fresh report suffix Facts, HarnessesFound and AgentStarts where required. Assert Link manifest 4 for the active startup and keep isolated historical manifests, approved transport caps and explicit mismatch cases. `TestProjectStartupAndFixedRefusals` and `(*projectApp).requireMigration` advance Projects 1 to 2 and land with Projects item 1. In `testProjectAppAttachmentAndRemoval` and `testProjectAppQueuedSave` observe the original positioned save, then the live stream abort and replacement snapshot with retained identities. Land those assertions with Projects item 7. (seam 11)

In `startup.run` register `agents.Migrations()` after Projects. Construct Projects with Link as its command dependency. Construct Agents with Projects as its `agents.ProjectLifecycle`. Call `projectsService.SetAgentLifecycle(agentsService)` once before publishing either service. Projects reads readiness through its command dependency's `AllowAgentStart(ctx context.Context, tx *store.Tx, machineID string) (bool, error)`. The same dependency supplies `CurrentRepositoryRoot(ctx context.Context, tx *store.Tx, machineID string) (string, error)`. (seam 1)

Composition populates `api.Options.Agents`. Call `RegisterPart(hooks link.PartHooks) error` in Agents-then-Projects order. Register all seven typed Agents report callbacks and five Agents settlement routes. Register the existing Look action and `link.CommandMakeRepository` with `(*projects.Service).SettleRepositoryCommand(ctx context.Context, tx *store.Tx, settlement link.Settlement) error`. Keep the Look report handler and route `link.ReportRepositoryMade` to `(*projects.Service).ApplyRepositoryMade`. (seam 2)

Install Agents and Projects inventory callbacks in that order and the one Agents start provider. Attach Agents run, ready admission and removal plus Projects removal. Pass the full settlement, including the defer flag, and the hook context to both parts. Call `SealSprintFiveParts() error` after registration and before Link workers and serving revision 3. Start the sweep in `st.workers`. Join it and drain watches before closing the shared follower and Store. (seam 7) (seam 11)

**Tests written first.** `TestAgentAppRegistration` in `app/agents_test.go` observes both actual discovery names, empty lead and choice snapshots from the real Store, one representative typed incoming callback, complete registration and a startup refusal for a missing or duplicate route. `TestAgentAppShutdown` holds an idle protected watch and the worker, cancels startup and requires both to finish before Store close. `TestAgentMigrationFailureFromCommand` in `main_test.go` forces failure at the new migration in disposable PostgreSQL. Require exit 1, the fixed migration diagnostic and no readiness line or listener. First reds are a missing app registration, detached lifetime and missing migration. Mutate one route, strip the Projects defer flag, omit Agents migration or detach the worker.

**Joined sprint gate.** The orchestrator runs the integrated candidate with revision 3, real PostgreSQL and a scripted peer or runner as the check requires. Check exact create reply, lost reply replay, held first selection, choice refusal with no writes, limit lowered with existing holds, release and later create, and exact-limit and one-byte-over requests through real handlers. Use binary and browser JSON for both methods. The one-over message still fits in 196,906 escaped bytes and the goal in 198,670. Keep the Projects 2 outbox-insert fault as the isolated proof. In `TestCreateProjectIntegratedAtomicity` use the disposable post-enqueue bind fault, verify no rows or feed commit, then retry with the same key. Item 9 installs the test-only `BEFORE UPDATE OF start_id` trigger on `agents` in `src/server/internal/app/projects_test.go`. The fixture witnesses the lead’s goal in `thread_items` and the actual new `link_commands.id` before raising its fault. Require the fixed public diagnostic and no committed project, lead, goal, hold, command, receipt or feed change. Remove the trigger and retry the same key for one successful write. Mutate away bind-error propagation and require the rollback test to fail. Stack 7 consumes both proofs. (seam 1) For report rollback use `servertest.LinkSeams.BeforeEventCommit` after both release writers. Verify rollback of the mark and both projections, then a single replayed release. Also check fresh inventory, both restores, delayed terminal projection and bounded removal with at least 254 memberships. The Stack plan owns the paired and browser evidence below. This gate is separate from item 9’s focused tests (critic-r1 7).

In the same app test file freeze `TestCreateProjectProtectedReadLimit` for exact, semantic oversize and transport oversize goals, `TestWatchProjectsProtectedDecode` for authenticated malformed input and session precedence, and `TestCreateRepositoryIntegratedReport` for typed wrong-report consumption, exact correlation, watched save and same-key replay. Link item 7 supplies `TestServerLinkRevisionThreeWiring`, `TestServerLinkRevisionThreeRepositoryRoot`, `TestSprintFiveLinkFrameBudgets` and `TestServerLinkRevisionThreeFeedBudget` against this same composition. (seam 2) (seam 5) (seam 7) (seam 11)

The assembled proof uses `servertest.Start(t testing.TB, options servertest.Options) *servertest.Server`, `(*servertest.Server).Link()` and `(*servertest.Server).Restart(t testing.TB)` with the same disposable database on restart. Link retains `BeforeEventAck func(context.Context, string, uint64)`, `BeforeEventCommit func(context.Context, string, uint64) error` and `BeforeCommandSend func(context.Context, string, string) error`. Stack pairs these with the real client fixture and scripted agent to observe actual frames and process exit. (seam 11)

**Design artifact.** The Sprint 5 website section specifies the controls. Website owns their layout and browser proof.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A stale installed choice looks usable or a large inventory interrupts the stream. | Medium | Keep only the newest correlated result. Verify description budget and exact option presence. |
| A slow watch presents idle before all thread changes or continues with a removed repository. | High | Stamp the ordered key revision, close on global refresh, and test replacement from the committed records. |
| A guarded route rejects valid maximum input or advertises a capability that is absent. | High | Use generated procedure constants, per-method caps, real discovery and boundary tests in both encodings. |
| Startup opens before data and hooks are available, or shutdown leaves a sweep using the Store. | High | Register before listening, use the joined application lifetime and verify the command entry point. |

**Verify.** A worker compiles the server with `go test ./src/server/... -run '^$'` and can run the focused router tests against doubles. The orchestrator runs `deploy/test/with-postgres.sh -- go test ./src/server/internal/agents ./src/server/internal/watch ./src/server/internal/machines ./src/server/internal/api ./src/server/internal/app ./src/server/cmd/lgtm-server -run 'Test(Agent|MachineRepositoryRoot|WatchGlobalRefresh|ProjectRouter)' -count=1 -v` on the host. Verify the named tests pass and check their subtests for database skips. The sandbox cannot run the real client and may lack PostgreSQL. The orchestrator runs the real paired and browser checks on the private host stack.

**Integrated verification.** At step 3 the orchestrator supplies the reviewed freeze commit as `LGTM_LINK_BASE` and runs `deploy/test/with-postgres.sh -- bash scripts/check-go.sh` on the host. Require exit zero and executed database cases. Use the single candidate from step 3 with both revision 3 peers, Runner’s held-start emitter, Link validation and application, Agents and Projects callbacks, the relay observer and all active peer and startup assertions. The private host runs `deploy/test/checks-s5.sh --cutover <candidate-commit>` on that same candidate before publication. (seam 11) Step 4 uses the Stack plan’s paired and browser commands. Deployment and adapter preflight are outside the build. The signed refusal covers earlier revisions (critic-r1 2, architect-r1 4).

### Post-build checks on the integrated candidate

| Scenario and owner | Expected result |
|---|---|
| Stack and Runner stop before spawn and replay cleanup from an intervening run. Agents observes a same-run reconnect before the sweep. (A6, A9, H8) | Require confirmed group exit, durable refusal and one exact release. Preserve the saved producer. A stale stream or wrong tuple changes nothing. Record one stop attempt before the sweep. |
| Agents and Website delay interleaved thread frames and lose an acknowledgement. Reopen after a global refresh. (A8, A20) | Frames keep revision order, recovery keeps item order, and the saved bytes and refusal note appear once. The browser waits for the terminal thread barrier. Revoking the session before refresh yields the session-ended refusal and no extra frame. |
| Link, Agents, Projects and Stack restore before a live start, lose Welcome and replay old inventory. Roll back a real release once. (A12, A19, H5, H7, H8) | The gate stays closed until fresh inventory and the exact cleanup. A retained done prompt without its terminal report leaves the turn active. The aborted release preserves mark and both projections. Replay commits once and permits a new project. |
| Agents, Projects and Stack remove a machine with at least 254 memberships and compare slot counts before release. (A19, A21) | At most five references commit. The affected watches abort and reopen from replacement snapshots that retain project, repository and thread identities. The unaffected project watch continues. A second machine stays usable. A final held lead counts until cleanup. (seam 7) |
| Agents and Projects use the real protected handlers on the private host stack. (A3, A17) | Exact-limit messages and goals pass in binary and browser JSON. One decoded byte over gets the fixed semantic refusal. Oversize transport bodies get the transport refusal. |

The security observations and owners are listed in the fold result.

</details>

<details><summary><b>Traceability (gate 4)</b></summary>

The source universe is the foundation decisions D1–D23, rules R1–R11 and checks C1–C13, the Sprint 5 sections and A1–A22, the History rules and H1–H13, the reviewed contract fold, both closing Round 3 review lists, the [Sprint 5 seam report](../../epics/go-rewrite/sprint-5-seams.md) and this plan’s decision log.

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
| Sprint 5 seams 1, 2, 5, 6, 7, 9 and 11. | WS-1, WS-2 and WS-3 | Items 2–7 carry refresh and settlement. Item 5 proves the deadline. Item 8 owns nested decoding. Item 9 owns method wiring and the joined candidate. (seam 1) (seam 2) (seam 5) (seam 6) (seam 7) (seam 9) (seam 11) |
| Decisions 1–37 in `decisions.md`. | WS-1, WS-2 and WS-3 | The decisions log gives dated scope and assumptions and this plan gives their implementation points. (seam 1) (seam 2) (seam 5) (seam 6) (seam 7) (seam 9) (seam 11) |

| Check | Workstream | Agents proof and Stack proof |
|---|---|---|
| A1 | WS-1 and WS-3 | Items 1–3 and the joined gate observe goal, start, ordered growth and idle. Stack observes the exact real client adapter payload, selected checkout and session choices. |
| A2 | WS-1 | Items 2–3 prove immediate ordered reports and full answer. Stack runs the immediate stand-in. |
| A3 | WS-2 and WS-3 | Item 4 and the joined gate prove keyed replay, busy refusal, exact new item and prompt. Stack proves exactly two accepted messages at the real runner. |
| A4 | WS-1 and WS-2 | Items 2, 4 and 5 prove matching note, stale no-op and exact target. Stack proves the same session and cancellation before prompt write. |
| A5 | WS-1 and WS-2 | Items 2 and 5 prove cancel-ignored failure and confirmed release. Stack proves the ten-second teardown and child exit. |
| A6 | WS-1 and WS-2 | Items 2, 4 and 5 prove offline and during-start intent and finality after release evidence. Stack proves guarding and full exit. |
| A7 | WS-2 | Item 5 proves fresh replacement after expiry on a connected stream. Stack proves expired send and eventual process exit. |
| A8 | WS-1 and WS-3 | Items 3 and 8 prove repeat handling, exact text, ordered revisions and replacement reads. Stack proves restart after commit with a lost acknowledgement. |
| A9 | WS-1 and WS-2 | Items 2 and 6 prove held cleanup, restart reason and the before/after start distinction after ordered reports. Stack proves process death at each buffer boundary. |
| A10 | WS-1 and WS-2 | Items 1 and 6 keep the unbound start and its hold. Stack proves the queued start is eventually sent once after restart. |
| A11 | WS-1 and WS-2 | Items 1, 2 and 5 observe the eight-minute failure, held slot and release following report. Stack proves outage, refusal, expired delivery and later cleanup. |
| A12 | WS-1 and WS-2 | Items 2, 3 and 6 exercise late historical binding and output with a final state and held checkout. Stack proves the buffered live-start case. |
| A13 | WS-1 and WS-3 | Items 1 and 3 preserve default and explicit permissions, refusal note and masked subject. Stack proves option refusal, mode timing and fallbacks. |
| A14 | WS-3 | Runner and Stack prove checksum with the scripted agent. The separate adapter preflight checks installed-service startup on Linux and macOS. |
| A15 | WS-1 | Item 3 checks the validated report projection and fixed diagnostics. Stack and Runner prove screening, path refusal and absence of planted values in stored, watched and logged data. |
| A16 | WS-1 and WS-3 | Items 2, 3 and 8 preserve exact accepted output and the stop note. Stack proves the full buffer, live process stop and ordered refill. |
| A17 | WS-3 | Items 7 and 9 wire the reported root and protected create. Projects and Stack prove creation, the unborn main branch, refusal, interruption and manual attachment. |
| A18 | WS-3 | Items 7–9 prove cut usability, refusal, freshness and watched choices. Runner and Stack prove actual budget cutting. |
| A19 | WS-1 and WS-3 | Items 1 and 7 and the joined gate prove capacity, final-held counting and restored eligibility. Website and Stack prove the displayed count and real stop. |
| A20 | WS-1 and WS-3 | Items 3 and 8 prove interleaved revisions, authorized replacement and the Agent barrier. Website and Stack prove delayed browser rendering. |
| A21 | WS-1 and WS-3 | Items 2, 3, 7 and 8 and the joined gate prove bounded removal, retained records and replacement snapshots. Stack proves client process exit after learning removal. |
| A22 | WS-3 | Item 9 proves the guarded server path and discovery. The owner’s separate deployed journey proves the real harness after the build. |
| H1 | WS-2 and WS-3 | Items 5 and 6 and the joined gate cover fresh inventory and reset effects. Stack proves the mark, fresh Facts and HarnessesFound on the real pair. |
| H2 | WS-2 | The real client test belongs to Stack. Agents reads only the accepted fresh inventory. |
| H3–H4 | WS-2 and WS-3 | The joined gate protects the existing scan and restart projection. Link and Stack prove original identifiers stay terminal and untouched work still sends. |
| H5 | WS-2 and WS-3 | Items 5, 6 and 9 cover preserved outcomes and missing Sprint 5 evidence. Projects keeps the existing folder-look result and Stack proves the original waiting call. |
| H6 | WS-2 | Item 6 observes the priority of applied evidence. Stack proves replay of the retained range on the real pair. |
| H7 | WS-2 | Item 6 checks cutoff after a raised mark, premature done interpretation, missing and unknown starts. Stack proves actual server rollback and client freshness. |
| H8 | WS-2 and WS-3 | Items 5 and 6 and the joined gate prove deferred effects persist and stale inventory keeps readiness closed. Stack proves the dropped Welcome, first-frame fence and one bell item in `TestServerAuthorityOnHistoryCommands/H8/{LostWelcome,WithPendingSetState}`. (seam 9) |
| H9–H10 | WS-2 | Link, Client and Stack own numeric and damaged-file handling. Items 5–6 consume only Link-accepted boundaries. |
| H11–H12 | WS-3 | The joined gate verifies Sprint 5 feedback on its watched records and preserves the two machine failure kinds. Website and Stack prove no recovery warning, a single bell action, retry and expiry. |
| H13 | WS-2 | Item 6 covers the deferred effect once Link chooses reset. Stack and Link prove independent waiting-result and run-boundary resets in `TestServerAuthorityOnHistoryCommands/H13/{WaitingResult,PendingRun}`. (seam 9) |

**Open questions that affect this plan**

| Source question | Disposition |
|---|---|
| Will the self-contained adapter use the installed sign-in under the client service? | The Runner plan specifies adapter preflight outside work items and the orchestrator resolves who runs it. Server choices project the resulting report. |
| What happens to a result that waits for an event lost with the client buffer? | History answers the ledger outcome. Items 5 and 6 answer the local Sprint 5 effects after eligible replay, run promotion and fresh liveness reconciliation. Projects applies the same cutoff to creation. |
| How does a new message steer a running turn? | Sprint 6 answers it. Item 4 refuses a send while an unresolved turn exists. |
| Does the harness apply its sandbox under the Agent Client Protocol, and can a tool read a real secret through another path? | The tools-secrets design owns that proof. The Sprint 5 fixed reporting boundary and security list carry the current policy. |
| Can a checkout replaced at the same canonical path with the same first commit be identified before open? | Issue 1718 owns the later filesystem identity decision. Projects and Runner apply the folded checkout evidence in this sprint. |
| What can the owner revise about restore placement and copy after the build? | The five local effects are built and verified now. Scan and restart remain the two bell kinds. Later owner-approved screen or wording changes follow in Website. (seam 6) |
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
| 3 | backend | `server/backend` | medium | One thread projection reads and writes ordered items with existing report and watch patterns. | Yes | 1 and 8. Can run beside 2, 4–7. |
| 4 | backend | `server/backend` | medium | Three action handlers share existing receipt design and known transitions. | Yes | 1 and 5. Can run beside 6–8. |
| 5 | backend | `server/backend` | medium | One reducer covers ordinary and deferred settlement, with a machine-locked retry worker. | Yes | 1 and 2. Can run beside 3, 7 and 8. |
| 6 | backend | `server/backend` | medium | Fresh inventory reuses the frozen cutoff reducer and exact intent operations. | Yes | 1, 2 and 5. Can run beside 3, 4 and 7. |
| 7 | backend | `server/backend` | medium | Choice and machine facts use known report and collection patterns. | Yes | 1 and 8 for Agents files. Machines work can run beside 1. |
| 8 | backend | `server/backend` | medium | Shared delivery changes use existing route guards, codec and follower patterns. | Yes | Generated contract. Can run beside 1 and 7’s Machines work. |
| 9 | backend | `server/backend` | medium | Startup joins already tested guards and reducers. The sprint gate owns cross-part state proofs. | Yes | 1–8 and the Link and Projects seams. |

Load. Count two planning seats, four plan reviewers, nine test writers, nine builders and one integrated reviewer, for 25 seats in one vendor. The cross-vendor rule is unmet by the owner's decision of 2026-11-26. A remaining vendor allowance was unavailable in the planning evidence. The orchestrator checks build and review seats against that allowance before dispatch. The `server/backend` scope passed its check during planning. Linkage and continued scope validity at dispatch belong to the orchestrator.

</details>

<details><summary><b>Attack log (gate 7, tier M)</b></summary>

| Round | New findings | Outcome |
|---|---|---|
| 1 | Four reviewers filed 33 numbered findings, with zero blockers. | The [findings register](attack/round-1-findings.md) maps outcomes and host proofs. The orchestrator closes planning. |

</details>
