---
topic: go-s5-server-link
status: attack
tier: M
created: 2026-11-28
updated: 2026-11-28
epic: go-rewrite
---

# The server link for the first project lead

## Overview

Sprint 5 gives the server a way to send work to a project lead and receive its reports. The link stores requests to start a lead, send a message, cancel a reply, stop a process, describe a harness and make a repository. It delivers reports to the server parts that own the project, lead and conversation.

When a machine reconnects, the server waits for a fresh account of the starts the machine still holds before it can send another start. This matters after a restore because the machine can still hold a checkout that the server has forgotten. The server asks for cleanup and waits for confirmation before it accepts new starts on that machine.

If the machine loses history, the server records the result it already knows and holds back work that might have run before. Replay and the fresh report give the server parts a chance to recover evidence before they mark a lead, message, cancellation or repository operation as unresolved. The decision about whether those outcomes should also appear in the bell remains with the owner and the Website plan.

## Key decisions

The machine's report of held starts belongs to one connection. Replay can restore older reports, but only a fresh report can establish which starts the machine holds now. If the server has lost the record of a held start, it asks the machine to clean it up. The server can accept another start after the machine confirms that cleanup.

The command record keeps the outcome the server actually received. After a history repair, the parts that own starts, messages, cancellations and repository creation wait for replay and fresh evidence before deciding what that outcome means for their records. A stop request can outlast any one attempt to deliver it.

[Full decision log](decisions.md)

## Workstreams

### The server can carry the new commands and reports

The server and the scripted machine connect on revision 3. The server stores six new commands and calls the part that owns each report or command outcome. Tests check that a report and its effect survive together and that a repeated report applies once.

### A reconnected machine accounts for the starts it holds

An old report or a lost Welcome cannot make a start eligible. Tests show an existing start staying in the queue until the machine's current report commits, and a new start staying unavailable until a forgotten start is cleaned up. The machine can replay its events while other machines are using the command writers.

### History repair keeps known results and waits for fresh evidence

Tests show that a command already handed over cannot be sent again when its result was lost in a reset. They also show a known outcome staying recorded while the owning part waits for the machine's fresh report. A server that lost history can take the machine's acknowledged number and keep processing newer reports.

## Rollout order

1. Take the reviewed and generated revision 3 contract as the build input. Prepare the server and scripted peer together. Use the numbered schema on a fresh test database.
2. Build the transactional routes, history settlement and the fresh inventory checks. Give the owning parts the same transaction seams for their work.
3. Assemble the revision 3 server and client together with the application registrations and current-protocol fixtures. Run the server checks before the paired, browser and deployed checks.

---
<!-- ⛔ implementation details and gate evidence below -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

**Evidence environments**

The generated package alias `linkv1` refers to the Go bindings of the Link Protocol Buffers package. In the technical sections, a UUID is a canonical 36-byte version 7 universally unique identifier. Text limits count bytes in the Unicode Transformation Format in eight-bit units (UTF-8). The server link runs on HTTP/2, the second version of the Hypertext Transfer Protocol.

| Check | Command and environment | Expected observation |
|---|---|---|
| Packages compile after generation. | The worker can run `go test ./src/server/internal/link/... ./src/server/servertest -run '^$'`. | Exit 0 with the generated revision 3 types and no test execution. |
| Shape checks with no database. | The worker runs `go test ./src/server/internal/link -count=1 -run '^TestSprintFiveLink.*Shape$'`. | Both named tests run and pass. |
| Focused real database tests and mutations. | The worker runs `go test ./src/server/internal/link ./src/server/servertest -count=1 -v -run 'TestSprintFive'` and the same command with `-run TestServerLinkRevisionThree`, `-run TestRevisionThreeProofAndRunAdmission`, and `-run 'TestResetWaitsForFirstClientFrame'` when an authorized `LGTM_TEST_POSTGRES` is reachable. Otherwise the orchestrator runs the same command on the host, prefixed by `deploy/test/with-postgres.sh --` if needed. Apply the same split to the item-specific mutation and red runs using the named test in `-run`. | The clean candidate exits 0 and the listed database cases run. Each mutation and new red case fails on its specified assertion. A skipped test is missing evidence. |
| Full server regression. | The worker with database access can run `go test -race -count=2 -v ./src/server/internal/link/... ./src/server/servertest`. The orchestrator runs it on the host when the worker cannot reach PostgreSQL, with the same wrapper if needed. | Exit 0 with the existing history, authentication, feed, sweep, and folder tests executed. |
| Integrated checks. | The orchestrator runs `deploy/test/with-postgres.sh -- go test -race -count=2 -v ./src/linktest` and the integrated `scripts/check-go.sh` through the same PostgreSQL wrapper with the reviewed link base set. The Stack plan supplies the browser and deployed commands. | The paired cases execute with both programs, and the integrated gates exit 0. The worker sandbox cannot run the real client because its state-folder check requires a filesystem root owned by the client user. |
| Document privacy. | The worker runs the pinned Node.js 26.13.0 executable on `scripts/check-private.mjs`. | Exit 0. Check the new planning files separately until they are tracked. |

Use disposable PostgreSQL databases in the existing fixtures and a real Link service. A callback stub may write test records in that database. It stands in for a domain part while Link is built. Use explicit stream holds, transaction observers and acknowledgement frames to prove ordering. Use a bounded deadline to fail a stalled test. A quiet interval is insufficient evidence that a send or write could have happened. The tests and any compile-only stubs precede implementation. Freeze the approved tests and fixtures before handing off each build. Record the failing assertion on the base, the green candidate and each independent temporary mutation.

**WS-1. The server can carry the new commands and reports**

A stored command is the durable link between a request and its eventual result. A report enters through the authenticated machine's stream and is applied in the same transaction that advances the event mark.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 1 | A scripted revision 3 peer verifies the signed challenge and receives Welcome 3. An enrolled revision 2 peer receives the fixed mismatch and makes no admission write. The fresh schema accepts the six labels. | `TestRevisionThreeProofAndRunAdmission`, `TestSprintFiveLinkSchema`. |
| 2 | Each new action can be offered and settled with the same stored identifier, fields and owner. A rolled-back enqueue leaves no row or wake. | `TestSprintFiveLinkActionShape`, `TestSprintFiveLinkCommandRoutes`. |
| 3 | A valid ordinary report updates its owner's record before a covered result is called. Retry, rollback and unrelated identities preserve exactly one applied effect. | `TestSprintFiveLinkReportShape`, `TestSprintFiveLinkReportRoutes`. |
| 7 | The real application fixture admits the scripted peer with the current schema, applies an empty fresh inventory and requires a fresh one again after restart. | `TestServerLinkRevisionThreeWiring`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 1 | Adopt revision 3 and append the schema. | `src/server/internal/link/handshake.go` at `LinkRevision`, `errLinkRevision` and `MachineProofText`. `src/server/internal/link/machinetest/machine.go` at `Machine.handshake`. New migration follows `migrations/0003_link_revision_two.sql` at `link_commands_action`. |
| 2 | Store and settle the six commands. | `src/server/internal/link/outbox.go` at `State.EnqueueCommand`, `commandAction` and `commandWithinBudget`. `src/server/internal/link/parts.go` at `CommandKind`. |
| 3 | Route ordinary reports in the applying write. | `src/server/internal/link/inbox.go` at `State.applyEvent` and `State.applyReport`. `src/server/internal/link/parts.go` at `ReportKind`, `RegisterPart` and `dispatchReport`. |
| 7 | Run the scripted peer against the assembled fixture and cover real framing. | `src/server/servertest/server.go` at `Start`, `Server.Link` and `Server.Restart`. `src/server/servertest/link_v2_test.go` at `testFixtureLinkPoolRestart` and `testFixtureLinkEvents`. |

**Item 1. Revision 3 and the schema**

This medium item covers the Sprint 5 revision section, foundation decisions D1, D4, D5 and D7, rules R1–R4 and R10, and H9. It needs the generated contract. Item 2 may prepare its tests after the generated types are available. The two items integrate in order.

Change `src/server/internal/link/handshake.go`, `src/server/internal/link/machinetest/machine.go`, `src/server/internal/link/admission_v2_test.go`, `src/server/internal/link/handshake_test.go`, `src/server/internal/link/migration_v2_test.go` and `src/server/internal/link/presence_test.go`. Add `src/server/internal/link/migrations/0004_link_revision_three.sql` and `src/server/internal/link/migration_v3_test.go`. The new migration follows the existing embedded numbered manifest. Change the action constraint to admit the six labels in the routing table and the four existing labels `scan_harnesses`, `set_state`, `restart` and `look_at_folder`. Add connection columns `fresh_report_after bigint`, `agent_starts_received boolean` and `repository_root_received boolean`, all required, with a nonnegative cutoff and zero or false defaults. Add `link_machines.history_first_frame_pending boolean NOT NULL DEFAULT false`. Keep the stage, handoff, attempt, expiry and terminal constraints. The build has no conversion or earlier-format reader. Preserve the earlier migration files. Pin the historical revision 2 schema test through migration 0003. Change the active manifest expectation in `TestBecomeCurrent` to 4.

Set `link.LinkRevision` and the independent `machinetest.linkRevision` to 3. Update the scripted peer's Welcome error to The server did not send a revision 3 Welcome. Use the server's refusal sentence The server speaks revision 3 of the link. Keep `failed_precondition`, header `Lgtm-Link-Refusal: link_revision_mismatch` and the established order of the signed challenge, registry lookup, revision refusal and Proof verification for an admitted stream. Preserve refusal precedence, the proof bytes and the rest of the Hello and Welcome fields.

Write the revised `TestRevisionThreeProofAndRunAdmission` in `admission_v2_test.go` first. Pin the literal 3 independently of the production constant. Verify a real signed Challenge with the enrolled peer, then require Welcome 3 for a valid revision 3 Proof. For revisions 1 and 2, require the fixed code, sentence and metadata, no Welcome, no change in the machine's mark or current stream, and no new feed row. Keep bad-proof and malformed-number cases in the existing precedence matrix. For H9 test both invalid ranges with valid Proof and confirm the incumbent state is intact. Update the dynamic unsupported case in `TestHandshakeDecisionOrder` to exercise 2 while keeping its precedence assertions. Write `TestSprintFiveLinkSchema` in `migration_v3_test.go` against the fresh manifest. Assert version 4, the connection defaults and bounds, the machine default, the membership of the ten allowed action labels and rejection of an unknown one. The old revision and missing column or label supply red assertions.

This item is risky because it changes admission at the authentication boundary. Independently leave the active revision at 2, alter the proof domain string, and omit one of the six labels. Require the valid admission, independent signature and schema assertions respectively to fail.

**Item 2. Durable storage of the six actions**

This medium item follows item 1 and supplies the command halves of items 3–6. It implements Sprint 5 Link interface points 1–4, the command and byte tables, R3, R4, R6, R7 and R10, and the Link portions of A1, A3, A4, A6, A7, A10 and A17.

Change `src/server/internal/link/outbox.go` and `src/server/internal/link/parts.go`. Add `src/server/internal/link/agent_actions.go` and `src/server/internal/link/sprint_five_actions_test.go`. Keep the existing `State.EnqueueCommand` interface. Define and register the single `PartHooks.AllowAgentStart` provider here, with use of the provider in item 5. Validate the declared arm and its typed payload before insertion. Reconstruct the command from declared fields, preserving optional presence, and let Link set the identifier, attempt and expiry. A nil arm, unknown enum or malformed field returns `ErrInvalidMessage`. Retain the worst-attempt size check on the full inner command. Use the canonical UUID rule for record identifiers and positive turns in the signed storage range, up to 9,223,372,036,854,775,807. Require nonblank goal and prompt text within 32,768 bytes and an absolute clean path within 8,192 bytes. Use the [fold's names and limits](../../../.foundry/go-rewrite/results/fold-go-s5-contract-r1.md#names-the-other-plans-of-sprint-5-build-against). For the creation name use 1–128 bytes of letters, digits, dots, dashes and underscores, excluding the two names made from one or two dots. Check that joining the name to the canonical expected root fits 8,192 bytes. Require a known permission level and nonempty optional strings when present. Projects and Agents provide the durations in the table. The existing claim, sweep and terminal store use those durations. Item 5 adds the transaction gate for start storage.

Write `TestSprintFiveLinkActionShape` in `sprint_five_actions_test.go` as a table over all six arms. Observe the declared fields and optional presence in the stored payload shape. Cover nil arms, unknown enum, missing or malformed identifiers, zero and overflowing turns, invalid paths, invalid creation names and the exact text boundary with a multibyte character. Use the existing maximum-envelope fixture pattern and check the generated identifier, expiry and maximum attempt in its size. Write `TestSprintFiveLinkCommandRoutes` in the same file with an approved ready machine. Register a provider that answers true and send an explicit empty snapshot before storing the commands. The numbered snapshot is consumed without a gate effect in item 2. The same fixture opens the gate after item 5. Enqueue all six in one machine-locked write, abort an independent write, and compare database rows, sequence, expiry and the outbox wake. Observe the six actual frames in enqueue order. Complete each with its returned command identifier and current attempt and assert only the named callback receives the decoded command, actual outcome and watermark. Include a later duplicate and a separate timeout and removal for new kinds. Expect the new arms to be refused on the base.

This item is risky because persisted identities and order must agree with the outgoing frames. Independently make the start identifier differ from its stored identifier, swap two action labels, drop a required text limit and omit the outbox wake. The delivery, callback, shape and transaction assertions must fail respectively.

**Command routing and clocks**

The names below are Go constants of type `link.CommandKind`. The six action arms are the exact contract arms and tags from the contract fold.

| Action and tag | Go constant and ledger label | Enqueues and settles | Expiry |
|---|---|---|---|
| `StartAgent`, 16 | `CommandStartAgent`, `start_agent` | Projects enqueues in the project, goal and reservation write. Agents settles the lead's command. The returned `Command.id` is the start. | 5 minutes |
| `Prompt`, 17 | `CommandPrompt`, `prompt` | Agents enqueues with the user item and owns settlement. | 2 minutes |
| `CancelTurn`, 18 | `CommandCancelTurn`, `cancel_turn` | Agents enqueues for the exact active turn and owns settlement. | 2 minutes |
| `StopAgent`, 19 | `CommandStopAgent`, `stop_agent` | Agents enqueues for the exact start and owns settlement, including unknown-start cleanup and retry. | 2 minutes |
| `DescribeHarness`, 20 | `CommandDescribeHarness`, `describe_harness` | Agents enqueues after an applied scan that finds the supported harness and owns settlement. | 5 minutes |
| `MakeRepository`, 21 | `CommandMakeRepository`, `make_repository` | Projects enqueues with the operation and saved root and owns settlement. | 20 seconds |

The link's existing offer horizon is 23 hours past expiry. The receipt horizon is 24 hours past expiry on the client. Link sweeps hourly for unstaged ordinary commands 24 hours past expiry and retains terminal rows under its existing seven-day policy. Its first eligible result carries the claimed command and last buffered event number. Results use the current approved stream, the matching dispatched attempt and the first durable outcome. A staged result cannot be offered, restaged or timed out. Sweep and removal notify the same settlement owner in their own locked writes.

**Item 3. Ordinary report routing and validation**

This medium item follows item 2. Item 4 can prepare its distinct ledger files while item 3 owns the inbox. It covers Sprint 5 Link interface points 3–4, the four identifiers, the event and size tables, R3, R4, R7–R10, and the Link portions of A1, A2, A4, A6, A8, A12, A17, A18 and A21.

Change `src/server/internal/link/inbox.go` and `src/server/internal/link/parts.go`. Add `src/server/internal/link/agent_reports.go` and `src/server/internal/link/sprint_five_reports_test.go`. Leave `AgentStarts` to item 5. The seven other new report arms follow the existing approval, machine and stream checks. Route the authenticated machine identifier and the validated event to one registered owner inside the applying write. Dispatch the existing `HarnessesFound` to an optional `ReportHarnessesFound` route after `Registry.ApplyHarnesses` with the machine still locked. Link keeps the presence changes and acknowledgement. Validate the declared report before any state effect, and keep raw report content out of diagnostics. Owners verify their own record identities, choose fixed reasons and publish their feed references.

At the Link boundary check the required arm and nested values, canonical identifiers, positive bounded turn or revision, known kind and matching part or reason, and the byte budgets. The complete `HarnessDescribed` payload, including its correlation and cut marker, fits 32,768 bytes. Match the fold's allowed start-failure and end reason sets. The two cleanup reports' `first_commit` remains optional. Do not compare a producer run to the current stream's run. Agents matches producer identity for historical output and matches cleanup to the intended start even when a later run confirms it. For `RepositoryMade`, Link validates its operation and command identities, the result arm and bounded safe field representations. Projects decides whether present facts prove the exact expected direct child and creation facts. A correlated success with contradictory facts reaches Projects for its fixed path refusal. An unrelated report reaches the owner without permission to change a record.

Keep 49,152 bytes on an inner Command or Event. The existing application decoder checks the original decoded Event field lengths before normal message re-encoding. The existing wrappers independently enforce 65,536 bytes on the outer frame payload before and after decompression. A valid contiguous event consumed for invalid shape or foreign domain identity advances the mark and is acknowledged. A duplicate returns the committed mark without reapplying. An unparseable frame, invalid event number, gap or stale stream follows its existing refusal. A hook error rolls back its effects, mark, settlements and feed and sends no acknowledgement for the failed advance.

Write `TestSprintFiveLinkReportShape` in `sprint_five_reports_test.go`. Give each ordinary new arm a valid fixture. Test missing nested arms, unrecognized enum, contradictory kind, invalid identifiers, zero and overflowing numbers, text and description caps, and valid optional cleanup evidence. Include a bounded contradictory repository success that is structurally accepted for Projects. Write `TestSprintFiveLinkReportRoutes` in the same file. Send real approved, waiting and replaced stream events with two machines and a distinct producer run. In the valid cases inspect the concrete callback's stored effect, machine identifier, report and feed. Race replacement with a blocked report write under the machine lock. For rollback deliberately return a fixed domain error after writing a marker, then redial and replay the same event number successfully. Stage a result that awaits a valid report, inspect the marker from the settlement callback and require acknowledgement only after commit. Replay one acknowledged number and require the same mark with no additional effect or settlement. Include the applied `HarnessesFound` path with a hook that reads the inventory and enqueues `DescribeHarness`. Missing route effects supply red assertions.

This item is risky because a report and a result can race with replacement and retry. Independently dispatch a report twice, call settlement before the report, ignore the callback error and replace the authenticated machine argument with a fixture's other machine. Require a persisted-count, order, rollback and ownership assertion respectively to fail.

**Report routing**

Except for the special inventory callback, the names below are Go constants of type `link.ReportKind`. Register the callbacks from composition. An existing `FolderSeen` route stays with Projects.

| Report and tag | Link route | Transactional owner and effect |
|---|---|---|
| `AgentStarted`, 16 | `ReportAgentStarted` | Agents correlates the start and producer. It uses Projects' interface to record a current branch. |
| `AgentStartFailed`, 17 | `ReportAgentStartFailed` | Agents correlates evidence and uses Projects' release interface where the report proves release. |
| `ThreadOutput`, 18 | `ReportThreadOutput` | Agents correlates producer, start, turn and item and applies the growing item or its note. |
| `TurnEnded`, 19 | `ReportTurnEnded` | Agents applies the matching active turn's result and note. |
| `AgentEnded`, 20 | `ReportAgentEnded` | Agents handles exact teardown and cleanup intent. It calls Projects' release interface for a matching saved hold. |
| `HarnessDescribed`, 21 | `ReportHarnessDescribed` | Agents applies evidence for the newest matching description command and harness. |
| `RepositoryMade`, 22 | `ReportRepositoryMade` | Projects correlates the operation, command, machine and creation facts. |
| `AgentStarts`, 23 | `PartHooks.AgentStartsApplied` | Link accepts current inventory once. Agents reconciles and applies its deferred effects first. Projects resolves its deferred creation effects next. |
| Existing `HarnessesFound` | `ReportHarnessesFound` | Machines saves the inventory first. Agents can clear selectability or enqueue its next description in the same write. |
| Existing `Facts` | `Registry.ApplyFacts` | Machines saves the declared fields. Link records whether a current approved root is available. |

Use a single application state for the queue, inbox and lifecycle hooks. `StreamAdmitted` runs in admission, including same-run reconnections. Its existing `Admission.Ready` describes run-prefix readiness. Agents can use ready admission to consider retry of unresolved stops and `RunChanged` to do so on later promotion. Link's first-frame and start gates still control wire offers. `RunChanged` runs once when the admitted run is promoted. `MachineRemoved` runs in the deletion write after Link settles unsettled records with `OutcomeRemoved`. Agents and Projects retain their own matching, finality and removal rules. Hooks use the supplied context and `*store.Tx`, and can enqueue using the already held machine lock. They do not begin another write, acquire a second machine lock or wait for a client.

**Item 7. Current application fixture and wire budgets**

This medium item follows items 1–6. It can prepare its tests beside items 4–6. It implements the Sprint 5 revision, standing and budget rules, R2, R8 and R10, and the application portion of H6, H8 and H9.

Change `src/server/servertest/link_v2_test.go` and the `BeforeEventCommit` comment in `src/server/servertest/server.go`. State that the seam aborts an event write after report handling and before commit. Add `src/server/servertest/link_v3_test.go`. In the existing fixture, change the active version assertion to 4 and preserve its restart and transaction retention probes. Keep `servertest.Start`, `Server.Restart`, `Server.Link`, `Options.ConfigurePostgres` and `Options.LinkSeams` as the entry points. The scripted peer's `Machine.Connect` leaves event numbers and snapshot timing under the test's control. It performs no automatic inventory report.

Write `TestServerLinkRevisionThreeWiring` first. Use `servertest.Start` against PostgreSQL, then join, prove and approve a scripted machine. Send an empty fresh `AgentStarts` at the first allowed event number. Observe the acknowledgement and the committed inventory gate in a second database connection. Restart the server without recreating that database. Use the first inventory as an acknowledged or retained event, and require that the replacement stream's gate opens only after a new empty report with a higher number. Verify the schema version and the unchanged signed entry points. The missing current gate and Welcome revision provide the red assertions.

Write `TestSprintFiveLinkFrameBudgets` in `link_v3_test.go`. Through the real application route, test 65,536-byte outer frames and one byte over independently on wire and after decompression. Use the existing `TestRevisionTwoEventBudgetsAndAcks` fixture as the pattern for binary protocol and framing controls. Within the outer cap, use a decodable numbered new report with precisely 49,152 inner bytes and one with 49,153. Include a repeated encoded field whose merged re-encoding is smaller. Verify the inner case by its report effect and by the next mark and acknowledgement, with an oversized inventory as the no-readiness control. Transport rejection cannot advance the mark. Use shape-valid generated payloads plus harmless unknown padding to hit the envelope limits. Require the revision 3 inventory to open the gate at the permitted boundary.

This item is risky because the real fixture and transport enforce the cutover and budgets. Independently accept the retained inventory on restart, disable the decoded cap or use only re-encoded size for the inner cap. The replacement gate, outer rejection and inner-effect assertions must fail respectively. The two transport mutations outside this plan's folders are temporary orchestrator probes coordinated with Agents and composition.

**Design artifact.** The checked-in Sprint 5 sections on revision, messages and reports provide the design. This workstream changes no screen or hierarchy.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A successful callback and its ledger or mark can disagree after a rollback. | High | Observe the callback and acknowledgement through a failed write and a successful replay. |
| A valid report is consumed without reaching its owner. | High | Put an independently readable effect behind each route. Confirm the assembled server still reaches the current fixture. |
| A frame expands beyond the decoder's limit, or one selected action loses a field. | Medium | Exercise the three independent size boundaries and compare actual command frames with the stored payload. |

**Verify.** Run the compile, shape, focused and full server commands in the evidence table. Use the scripted peer and real PostgreSQL for the focused tests and assembled server. A physical machine is unnecessary for this workstream. The integrated operator checks use the host.

**WS-2. A reconnected machine accounts for the starts it holds**

The start gate protects a folder after a reconnect or a restored server database. The gate belongs to an authenticated connection. The corresponding cleanup intent belongs to Agents and can survive several connections.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 5 | A retained report, an invalid snapshot, a waiting machine and a replaced stream cannot authorize a start. An approved fresh empty report can. A failed applying write keeps the gate closed. | `TestSprintFiveInventoryCommit`, `TestSprintFiveCurrentRepositoryRoot`. |
| 5 | A restored ledger with no record of a live start allows a cleanup command but refuses new starts until matching cleanup. The known outcome survives replacement. | `TestSprintFiveRestoredServerStartGate`. |
| 6 | A queued start stays unclaimed through replay, then goes out once at its original position. Replay and inventory acknowledgements proceed during saturation and a stale claim cannot send. | `TestSprintFiveQueuedStartOrder`, `TestSprintFiveInventoryWhilePermitsBusy`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 5 | Apply fresh inventory atomically, expose readiness and gate start storage. | `src/server/internal/link/presence.go` at `State.BecomeCurrent`. `inbox.go` at `State.applyEvent`. `parts.go` at `State.RegisterPart`. `outbox.go` at `State.EnqueueCommand`. New `agent_readiness.go` follows `admission.go` at `runReady` and `presence.go` at `checkCurrentStream`. |
| 6 | Preserve queue order and enforce the first-frame and inventory fences at claim and handoff. | `src/server/internal/link/outbox_claim.go` at `commandCursor` and `State.claimNext`. `outbox_send.go` at `State.sendClaimed`. `stream.go` at `Service.serve`. `handshake.go` at the assignment of `Handle.reset`. |

**Item 5. Fresh inventory, storage readiness and the current repository root**

This medium item follows items 1–4. Item 6 may prepare claim and stream tests alongside it. It implements the 2026-11-28 held-start and restoration sections, Link interface points 1–4, R3, R4, R6, R7 and R10, and the Link portions of A1, A9–A12, A17, A19, H1, H6–H8 and H13.

Change `src/server/internal/link/presence.go`, `parts.go`, `inbox.go` and `outbox.go`. Add `src/server/internal/link/agent_readiness.go` and `src/server/internal/link/sprint_five_inventory_test.go`. In the write that admits a stream, store `fresh_report_after = max(Hello.last_event_number, Welcome.last_event_number)` and clear both connection flags. Do that on insert or replacement, including a same-run reconnect, a waiting admission and a raised mark. The row is tied to the current stream identifier. Existing disconnection, restart cleanup and removal discard the row. Store the wait for the first frame as described in item 6.

For `AgentStarts`, require the actual current stream, approval, contiguous event number strictly above the saved cutoff, a still-closed inventory bit, and a valid list. Check the complete inner size, 0–64 nonnil entries, canonical identifiers, no duplicate agent or start and ascending start identifier order. A false `process_alive` still names a held preparation or teardown. The producing run need only be a valid identifier here. A retained, consumed, superseded or extra inventory does not call either part or set the bit. The record of an old inventory can still advance the mark when it is contiguous. A valid empty list establishes readiness.

On the accepted event, first complete prior replay and promote the run if due. Call the accepted inventory hooks in registration order, with Agents before Projects. The Agents hook first reconciles liveness and creates durable cleanup intents and stop commands where justified. It then applies deferred agent effects that remain unresolved. The Projects hook applies its deferred repository effects. The machine lock, mark, domain changes, inventory bit and outbox wake commit together. A staged normal result newly covered by this inventory event settles after its report effect, in that same write. Keep `BeforeEventCommit` as a way to abort the whole write after report handling, including for this special route. Reuse `RecordOnce` for the machine's outbox wake even when reconciliation formed no commands. Enqueue cleanup through the ordinary queue before the gate opens. No direct send is permitted from a hook.

`State.AllowAgentStart` is a read in the caller's already machine-locked write. Check the approved current-connection inventory bit first. When it is set, ask the one registered cleanup provider. A missing provider or a false answer closes new start storage. Keep an error from the provider as a transactional failure. Check again inside `EnqueueCommand` for `StartAgent`, before allocating the identifier, inserting or recording the wake. Return `ErrAgentStartsNotReady` on a closed gate. The closure applies only to creating new starts. The project action can use the read after its connectivity check and before folder selection. Both reads use the same machine lock to serialize with the stream and cleanup writes.

For `Facts.repository_root`, accept a present root only if absolute, clean, nonempty, within 8,192 bytes and valid text. Preserve the existing facts and presence semantics for replay. Withhold the root field on waiting or retained Facts while applying the other declared fields. For fresh approved Facts, pass the optional value through `Registry.ApplyFacts` and set `repository_root_received` in the applying write. Use the same cutoff as inventory. A later fresh Facts with the field absent clears the stored optional value. `State.CurrentRepositoryRoot` checks the approved connection flag and reads the validated field through Machines in the caller's write. It returns an empty value if a current root is absent. Project creation of a repository uses that lookup. Ordinary agent readiness has its own independent gate.

Write the following tests first in `sprint_five_inventory_test.go`.

| Test | First red assertion and observations |
|---|---|
| `TestSprintFiveInventoryCommit` | A start is refused with the named sentinel before a current report. Stage a retained number above the original mark and reject it as fresh at the Hello cutoff. Repeat with an older client whose Welcome mark is greater than Hello's last number. Reject the inventory at the Welcome mark, even though it exceeds the Hello cutoff. Send valid inventory on a waiting stream and show no callback. Approve the same stream, then try malformed identifiers, out-of-order starts, duplicate starts, duplicate agents, a list of 65 and an invalid shape. Verify that a later valid 64-entry list and a separate empty list open the gate, each exactly once. Send another valid list and a stale stream report. Barriers prove promotion before either callback, Agents before Projects, and both before a normal result awaiting the inventory number. Return an error in the second callback after both write markers. The observer sees neither marker, bit, advanced mark nor outbox wake. Redial with the old report in Hello's replay suffix and apply a distinct fresh report. Test a duplicate provider registration with an otherwise usable route and verify neither change is installed. |
| `TestSprintFiveRestoredServerStartGate` | A restored server posture lacks the stored start and lead, while the scripted peer holds their identifiers and announces an acknowledged number ahead of the database. Seed the pre-start database state and use a database-backed Agents hook stub to represent the missing lead and durable cleanup intent. Drop the first raised Welcome without sending a frame. On the next stream replay an old inventory listing the held start. Attempt a machine-locked enqueue after each barrier and require no new start row, claimed attempt or wake. A fresh report stores the exact cleanup `StopAgent`. A done or expired result for that stop, or cleanup for a different start or machine, leaves the storage gate closed. A matching `AgentEnded` clears the intent in its write. From the same first writable phase a new start commits, and its frame uses the returned identifier. Verify a previously queued eligible start keeps its order even when cleanup blocks fresh storage. The Stack plan repeats this with the real parts and a real database restore. |
| `TestSprintFiveCurrentRepositoryRoot` | The lookup returns no root on a new stream before fresh approved Facts. Read it inside a locked write before and after a retained Facts, an unapproved Facts and a fresh Facts with a valid root. Verify the optional value round-trips through Machines and is cleared by fresh absence. Reconnect with a different root and show the prior value is unavailable until the new one commits. Confirm an invalid oversized root does not affect the start gate or become selectable. The root test needs the small Machines writer change to persist the declared field. Land that in the Agents plan before running this gate. Other item 5 tests can run independently of that change. |

This item is risky because an earlier snapshot can hide an unknown held process, or a failed transaction can leave a gate open. Independently accept the cutoff number, keep the bit across replacement, open the bit before the second hook commits, and ignore `AllowAgentStart` after inventory. The corresponding replay, restart, rollback, and unresolved-cleanup assertions must fail. Remove the fresh-root check as a separate mutation and require the retained-root assertion to fail.

**Go seams for other server parts**

`link.PartHooks.CommandSettled` remains `map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error`. `link.PartHooks.ReportApplied` remains `map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error`. Use the keys in the routing tables. `link.State.RegisterPart(hooks link.PartHooks) error` runs before workers. Ordinary route keys and the cleanup provider are unique. The inventory callbacks are ordered and can both participate. The admission, run-change and removal signatures remain those in `parts.go`.

| Go name | Exact signature or shape | Contract with its caller |
|---|---|---|
| `(*link.State).EnqueueCommand` | `(ctx context.Context, tx *store.Tx, machineID string, action *linkv1.Command, ttl time.Duration) (string, error)` | Call with the machine already locked. Use the identifier only if the surrounding write commits. |
| `link.PartHooks.AgentStartsApplied` | `func(context.Context, *store.Tx, string, *linkv1.AgentStarts) error` | The string is the authenticated machine identifier. Link invokes this once for a committed fresh approved inventory. |
| `link.PartHooks.AllowAgentStart` | `func(context.Context, *store.Tx, string) (bool, error)` | Agents returns true only when that machine's unknown-start cleanup is clear. This check acquires no second machine lock. |
| `(*link.State).AllowAgentStart` | `(ctx context.Context, tx *store.Tx, machineID string) (bool, error)` | Projects checks the combined gate in a fresh `CreateProject` write after connectivity and before folder eligibility. This is a read method proposed by this plan. |
| `link.ErrAgentStartsNotReady` | Package sentinel constructed with `store.NewDomainError`. | Projects maps a false preflight or this enqueue error to `unavailable` and The machine is checking its running agents. A receipt replay returns before the check. |
| `(*link.State).CurrentRepositoryRoot` | `(ctx context.Context, tx *store.Tx, machineID string) (string, error)` | Projects obtains the current approved root for `MakeRepository.expected_root`. This is a read method proposed by this plan. An empty value maps to the contract's path-unusable refusal. |
| `link.Settlement` | `MachineID string`, `Command *linkv1.Command`, `Outcome link.SettlementOutcome`, `LastEventNumber *uint64`, `DeferForAgentStarts bool`. | The hook receives the actual outcome and original watermark when supplied. A true flag hands the affected domain effect to the owner's next accepted inventory write. |

**Item 6. Queue and handoff fences**

This medium item follows items 4 and 5. Item 7 can prepare its fixture in parallel. It implements the first-frame rule, the Sprint 5 replay and held-start sections, R4, R6, R7 and R10, and the Link parts of A7–A12, A16, H6, H8 and H13.

Change `src/server/internal/link/outbox_claim.go`, `outbox_send.go`, `stream.go`, `handshake.go`, `hub.go` and `presence.go`. Add `src/server/internal/link/sprint_five_delivery_test.go`. In the admitting write, set the machine's first-frame bit on reset and carry an existing wait into replacement. Keep the new reset result separate from the inherited wait so history diagnostics still describe the write that performed a reset. After a successful Welcome and the first frame handled on the current stream, clear the durable wait in a machine-locked write. A stale or malformed frame does not release the wait. Reuse the existing command writer's standing-only mode and check the durable bit in direct claim and send entry points. Keep SetState eligible after the run prefix is applied, including while approval or the first frame is pending. A successful heartbeat acknowledgement alone opens neither the run prefix nor the inventory gate.

In `claimNext`, determine inventory readiness under the same machine lock as stream identity. When an otherwise eligible start is the first blocked ordinary row, leave the ordinary cursor strictly before it. Release the shared writer permit and wait for a wake or inbound work. An independent standing-only pass can supply SetState without advancing past the blocked ordinary row. Preserve the existing scan and folder serialization rules and skip terminal, staged and no-longer-offerable rows as before. In `sendClaimed`, recheck run, current stream, approval, first-frame and start eligibility before marking durable handoff, and repeat the checks before transport. Keep the marker sticky across attempts and keep the same two-second budget for both writes. A claim by itself is insufficient to mark a handoff. When fresh inventory commits, the service can claim from the saved cursor even if no new request arrives. The permit wait must keep inbound acknowledgements and replay moving. Once the current inventory has committed, the unknown-start rule constrains new storage only. Already queued work keeps its order, and the runner enforces matching checkout ownership locally.

Write the following tests first in `sprint_five_delivery_test.go`.

| Test | First red assertion and observations |
|---|---|
| `TestSprintFiveQueuedStartOrder` | Persist an unoffered start on a ready connection, followed by ordinary work. Redial without delivering it. At an observed writer turn before inventory require no claim, marker or ordinary frame at or after that start. Queue an eligible SetState and prove it can pass. Old inventory and heartbeat acknowledgements leave the start untouched. Commit fresh inventory, require the original start identifier before the following ordinary frame, and compare the stored attempt. In a separate run, pause after claim, replace the stream and prove the old claim cannot set a new marker or reach transport. The successor still needs its own inventory. |
| `TestSprintFiveInventoryWhilePermitsBusy` | Occupy all three shared permits on other machines through `BeforeCommandSend`. On an admitted run with a retained prefix, apply the old events and old inventory in order. Observe both the acknowledgements and the state of the target queue. Complete run promotion and apply a fresh inventory while the other three holds remain armed. The target has no permit during replay and no advanced ordinary cursor or handoff before inventory. Release one hold and receive the queued target start and next command in their order without reconnecting. A direct blocked-claim subtest provides a red assertion even when permit saturation itself masks an early-send mutation. |
| `TestSprintFiveFirstFrameAfterLostWelcome` | Reset once for a waiting result above the offered last number, with a queued start and another queued ordinary action. Drop Welcome before any client frame. The same run reconnects after the admission has cleared the staged fence. Observe SetState and no ordinary claim, marker or delivery before the first frame. Send a valid heartbeat and observe its acknowledgement. The ordinary action at the preceding sequence position may go out, while the start still needs fresh inventory. Apply the fresh report and observe the original start once. Preserve the single settlement and its time across redial. Retain `TestResetWaitsForFirstClientFrame` as the older-mark control. |

The first-frame test stores the unoffered ordinary action before the start so it can separate the two waits. For the claim and send fault, repeat with a prior handoff so reassigning the attempt cannot erase it. The subsequent reset has to settle that identifier once and never reoffer it.

This item is risky because a cursor advance or send can cross a connection boundary. Independently skip the blocked head, enter the writer before retained replay, remove the pre-transport current-stream check, clear the sticky marker on reassignment, and clear the history wait at admission. Require the order, permit, stale transport, handoff and lost-Welcome assertions respectively to fail.

**Design artifact.** The held-start and history sections define the boundaries of these cases. This workstream changes no screen or hierarchy.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A replayed inventory is mistaken for the current state. | High | Store both sides' cutoff in a current connection row and exercise old reports, replacement, waiting approval, lost Welcome and commit faults. |
| An inventory can change another machine's lead or checkout hold. | High | Use the authenticated machine in Link. Require Agents to match the start and confirm teardown in its own records. |
| An eligible queue row is skipped forever or stalls unrelated machines. | High | Keep the cursor before the blocked row, use a coalesced wake and prove replay with three occupied permits. |
| Readiness opens on a partial reconciliation write. | High | Commit hooks, mark, gate and wake together. Keep known outcomes while retrying hook effects from durable domain records. |

**Verify.** Run the focused and full server database commands in the evidence table. Use two current or replaced stream fixtures, hold all three shared permits, and observe the write through a separate connection. The Stack proof of a physical process and a restored database runs on the host.

**WS-3. History repair keeps known results and waits for fresh evidence**

The server cannot assume that a command can run again after it might have reached the client. It can still trust a result it already stored. Link settles that result and lets the owning part consider newer evidence before changing the user's record.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 4 | A reset settles the handed-over unknown result once, preserves a staged result's own outcome, leaves unoffered work pending and keeps the standing exception. | `TestSprintFiveHistoryResetSettlements`, `TestCommandHandoffSurvivesReassignment`. |
| 4 | A raised mark settles only covered stages. The four named action kinds defer their domain work only during admission repair. Normal results, timeouts and removal carry immediate semantics. | `TestSprintFiveHistoryRaisedMark`, `TestSprintFiveSettlementDeferMatrix`. |
| 5–6 | Replay and promotion precede the fresh inventory callback. A dropped Welcome leaves the recorded outcomes unchanged and the deferred effects available to a later current stream. | `TestSprintFiveInventoryCommit`, `TestSprintFiveFirstFrameAfterLostWelcome`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 4 | Scope deferred domain effects to repaired settlements. | `src/server/internal/link/history_admission.go` at `State.reconcileHistory`. `outbox_result.go` at `State.finishCommand` and `State.AcceptResult`. `inbox.go` at `State.settleCoveredResults`. `parts.go` at `Settlement`. |
| 5–6 | Keep the next accepted inventory as the evidence cutoff through redial. | `src/server/internal/link/presence.go` at `State.BecomeCurrent`. `src/server/internal/link/inbox.go` at `State.applyEvent`. `src/server/internal/link/stream.go` at `Service.serve`. |

**Item 4. Settlement context for both admission repairs**

This medium item follows items 2 and 3 for final integration. Its ledger and history tests can be prepared beside item 3. It implements the history design's comparison, reset and raise sections, the 2026-11-28 Sprint 5 history behavior, the outcome and clock rules, R3, R4, R6, R7 and R10, and H1, H3–H8 and H13.

Change `src/server/internal/link/parts.go`, `history_admission.go`, `inbox.go` and `outbox_result.go`. Add `src/server/internal/link/sprint_five_history_test.go`. Give the terminal path an explicit admission-repair context. Keep the ordinary settlement callers on the immediate path, including normal result, normal replay, sweep and removal. Reuse the existing ordinary entry point for those callers and add a private variant that carries the repair context. In the raised-mark path, settle only stages now covered and keep their outcomes and watermarks. Preserve the existing raise-before-reset order and the exception for an unseen run below the newly raised mark. When the client is behind, settle the remaining staged results at their actual outcomes and fail the remaining handed-over ordinary commands as `OutcomeHistoryRestored`. Leave never-handed-over commands pending in their original order. Preserve the existing SetState exception and lost-folder-look settlement.

At the callback boundary set `Settlement.DeferForAgentStarts` only for newly terminal `CommandStartAgent`, `CommandPrompt`, `CommandCancelTurn` and `CommandMakeRepository` when the cause is either admission repair. A staged result retains its original watermark and outcome. A handed-over command without a result has a nil watermark and the existing `history_restored` outcome. Keep the ordinary result mapping and the existing scan and restart failure projection. New action kinds never appear in `Client.failed_requests`. Existing terminal rows have no new callback on a retry. The owner persists the deferred record inside this transaction, because Link clears the terminal payload and the connection can disappear before inventory arrives. Agents and Projects apply their records once at the fresh cutoff. Keep an eight-minute start deadline, stop retries and folder-release evidence in their owning parts.

| Settlement class | Callback behavior |
|---|---|
| Raise or reset settles a staged result on a named deferred kind. | Preserve the recorded result and watermark. Set the defer flag. |
| Reset finds a named deferred kind durably handed over with no result. | Record `history_restored` and set the defer flag. |
| Repair settles `StopAgent` or `DescribeHarness`. | Settle immediately with the actual outcome. Agents keeps stop intent or the prior description according to its own rules. |
| Normal result or event, sweep, or removal settles a new kind. | Pass the actual outcome with the flag false. |
| Repair affects scan, restart, standing or folder look. | Use the history design's existing rules. Only a lost handed-over scan or restart contributes a bell entry. |

Write these tests first in `sprint_five_history_test.go`.

| Test | First red assertion and observations |
|---|---|
| `TestSprintFiveHistoryResetSettlements` | Use PostgreSQL fixtures with dispatched and claimed-only rows, a prior handoff whose later claim did not send, a staged result at an unreachable number, an unoffered start, a pending SetState and an unanswered look. Include independent resets against the current mark, a waiting result and a pending prior-run boundary. Expect the actual retained outcome and watermark for the stage. Expect `history_restored` for unknown handed-over ordinary commands, with no retry or duplicate callback after replacement. Read the unchanged queued rows, mark and machine notice projection. Make the settlement callback fail once and prove that the admitting write rolls back. The missing defer flag on a new settlement is red. |
| `TestSprintFiveHistoryRaisedMark` | Start with the mark below the peer's acknowledged floor. Stage a named command below or at the new mark and another above it. A signed admission reports the raised Welcome mark, preserves the covered result with the flag true, leaves the later result staged and fails no command. Include a separate raise followed by reset when a higher previously staged number is still unreachable. The newly raised mark exception keeps the appropriate run ready. Replay the suffix and settle the later stage ordinarily with the flag false. Include an unrelated retained event in the covered range to show that a mark does not prove any specific domain effect. |
| `TestSprintFiveSettlementDeferMatrix` | Use each of the six new kinds in normal direct and staged-result, timeout, removal, raised-stage, reset-stage and reset-unknown cases. Assert the flag only for the four named kinds and the two repair causes, and the actual ledger result for all. Assert an immediate callback for a pre-existing look and no new failed-request kind. Make a stub persist a pending note in the same transaction and check it after dropping Welcome. The posted result stays terminal. In the combined gate after item 5, require eligible evidence, run-change precedence and the one deferred-effect hook pass before readiness opens. |

This item is risky because premature domain settlement can fail a lead or end the wrong turn. Independently overwrite a staged outcome, set the flag on normal settlement, omit it from either admission repair, and include StopAgent in the deferred set. Require the named outcome and matrix assertions to fail. Run the sticky handoff case with the marker reset on reassignment and require the existing regression to fail.

**Design artifact.** The history repair and Sprint 5 restoration sections give the evidence and fixed effects. This workstream changes no screen or hierarchy.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| An unknown handoff runs twice or a known result changes on restoration. | High | Reuse the sticky handoff and first-result fences. Exercise the ledger across claim, send, reset and restart. |
| An owning part interprets a watermark as an applied report. | High | Mark only the named effects as deferred, and run the deferred callback after reconciliation. Check a known done result that awaited an unrelated event. |
| Too many effects overwhelm one applying write. | High | Keep the Link wake coalesced. Ask Agents to coalesce at most one Agent and two thread references per affected lead as the fold specifies. Projects records its deferred operation without a watch reference. Prove the maximum accepted inventory and a 64-lead domain fixture against the store's 256-reference limit. |

**Verify.** Use the focused and full server commands for the history tests and the old handoff, watch, look and replay controls. The database-backed callback fixture requires PostgreSQL. The orchestrator runs the real client restore cases and the browser bell proof.

**Rollout detail for steps 1–3.** The orchestrator supplies the reviewed revision 3 generated bindings and the checked link base. The server-side schema is applied as part of ordinary startup on a fresh PostgreSQL. The Link and scripted peer revision change lands with the Client Runner revision and all current-protocol fixture updates in the integrated candidate. Preserve historical fixtures with explicitly pinned inputs. Agents owns application route registration, the Machines Facts writer and the active manifest assertions in the adjacent application tests. Stack owns the paired and deployed fixtures. Use the external checks in the evidence table after the server gate passes. The plan includes no live migration or publishing operation.

**Open design questions**

| Question | Disposition |
|---|---|
| Can the standalone adapter run under the installed service with its existing sign-in? | Leave to Client Runner's Linux and macOS service-user proof. Link accepts the reviewed contract's resulting reports. |
| What becomes of a result waiting for an event that was lost with the client buffer? | This plan answers Link's part. A known outcome settles during reset with its original evidence watermark. Covered results settle during a raise. The owners defer only the four named effects until fresh inventory. |
| How does a message steer a running turn? | Leave to Sprint 6. The Sprint 5 link delivers the existing prompt and exact-turn cancellation separately. |
| Does the harness sandbox apply through the Agent Client Protocol? | Leave to the tool-secrets design. Sprint 5 retains the one client output filter. |
| Can a same-path same-commit checkout replacement be detected before launch? | Leave persistent filesystem identity to the follow-up named in the contract fold. Runner verifies and pins the opened checkout for this sprint. |
| Do the Sprint 5 restoration effects also belong on the bell, and what fixed text should they show? | Leave the placement and copy to the owner and Website plan. Use the reviewed local record effects pending that decision. Link keeps the two existing bell kinds. |

</details>

<details><summary><b>Traceability (gate 4)</b></summary>

The source universe is the Sprint 5 assignment and common planner rules, the foundation decisions D1–D23, rules R1–R11 and checks C1–C13, the shared running-agent rules and Sprint 5 sections and checks A1–A22, the history design and H1–H13, both round 3 closing lists, the contract fold's Server Link requests and seam names, and the dated rows in [decisions.md](decisions.md). Foundation identifiers follow the order in the approved foundation design. A local assertion below proves only the server link behavior described in its cell. The Stack plan owns the complete Sprint 5 and history release observations.

| Source item | Workstream | Status and evidence boundary |
|---|---|---|
| Assignment, common rules, and decisions 1–14. | WS-1, WS-2 and WS-3 | The three workstreams cover the required paths, proof split, open choices, authoring scope and host handoff. |
| Foundation D1, D2, D3, D4, D5, D7, D16, D17 and D19. R1–R4, R6–R10. C5–C12. | WS-1, WS-2 and WS-3 | Keep the one Go server and client, signed machine admission, durable ordered state, bounded wire and replay. Preserve the existing join and presence regressions. Stack and composition own the full service and deploy checks. |
| Foundation D6, D8–D15, D18 and D20–D23. R5 and R11. C1–C4 and C13. | WS-1, WS-2 and WS-3 | Existing watch and copying rules apply at their owning parts. Website, vault, cookie, steering, relocation, sign-ins, tools, memory and agent workflows outside the assignment remain with their existing or later plans. |
| Running-agent shared rules on identifiers, Link interface, outcomes, clocks, run replay, byte budget and one filter. | WS-1, WS-2 and WS-3 | Items 1–6 preserve the transport and write boundaries. The client filter and process order belong to Runner. |
| Sprint 5 revision, parts, command and report tables, held starts, restoration, reservation and removal. | WS-1, WS-2 and WS-3 | Items 1–7 specify Link's routes, gate, history and assembled fixture. Agents and Projects own matched evidence, holds, state and bounded removal. |
| Sprint 5 website contract, states, thread, runner, output, refusals, approved visible changes, open questions and pending copy. | WS-1, WS-2 and WS-3 | The work supplies transports and readiness. The open-question table and handoff name the downstream owners. |
| History admission, reset, raised mark, lost report, first frame, proof bounds and the two bell kinds. | WS-2 and WS-3 | Items 4–6 extend the admission and delivery rules. The link preserves the existing bell projection. |
| Contract fold Server Link requests. | WS-1, WS-2 and WS-3 | Items 1 and 7 pin the revision and signed refusal. Items 2–3 route six actions and seven ordinary reports. Items 5–6 route inventory, prove restoration and lost Welcome, and keep replay moving with three busy permits. Item 4 preserves ledger outcomes and defers four named effects. |
| Round 3 logic closing list. | WS-1, WS-2 and WS-3 | Item 6 covers three permits and a stationary cursor. Stack and Runner own output rollover, both replay forms and full-buffer stop. Projects owns lost create reply, rollback and the unborn branch proof with Runner. Website owns replacement snapshots, late replies and both stop controls. |
| Round 3 fit closing list. | WS-1 and WS-2 | Items 2, 3 and 7 cover encoded boundaries and the live wire. Agents owns startup service registration. Runner owns the pinned adapter service preflight. Website owns the returned repository identity, late dialog replies, growth scroll, views and older-items indicator. |

| Sprint check | Workstream | Local test or slice, and remaining Stack observation |
|---|---|---|
| A1 | WS-1 and WS-2 | Command and report tests prove the stored start identifier, goal bytes, inventory gate and routing. Stack proves the correct checkout and harness settings, growth and idle. |
| A2 | WS-1 | Report and result ordering proves immediate reports apply in sequence. Stack proves the complete instant answer and idle. |
| A3 | WS-1 | Command tests prove prompt delivery and result routing. Stack proves the two accepted messages, active-turn refusal and keyed replay. |
| A4 | WS-1 | Command and report tests preserve the exact turn and dispatch to Agents. Stack proves held prompt, cancellation, stale turn and reuse of the session. |
| A5 | WS-1 | Cleanup and turn report routing are covered. Stack proves timeout, process-group exit and actual release. |
| A6 | WS-1 and WS-2 | Command routing, inventory and removal fences cover delivery and matching callbacks. Stack proves online, offline and startup stop against actual processes. |
| A7 | WS-1 and WS-2 | The first result or timeout leaves a settlement hook and the next eligible command can reach the wire. Stack and Agents prove replacement stop intent and process exit. |
| A8 | WS-1 | Report tests prove exact-once application and the committed mark on replay. Stack proves exact persisted thread text after a lost acknowledgement and server restart. |
| A9 | WS-2 and WS-3 | Inventory, run promotion and fenced settlement are covered with the scripted peer. Stack proves all three crash windows, actual process exit and checkout release. |
| A10 | WS-2 and WS-3 | Queued unoffered start survives history and keeps its position. Stack proves one new-process start and continuous hold. |
| A11 | WS-1 and WS-2 | Link covers expiry, settlement and cleanup routing. Stack proves the eight-minute failure, hold, refusal and release on return. |
| A12 | WS-1 and WS-2 | Late output and cleanup reports reach the owning hooks in order. Stack proves finality, late evidence and real teardown. |
| A13 | WS-1 | Link proves bounded command and output-note shape. Stack proves refusal choices, mode and note text with the scripted agent. |
| A14 | WS-1 | Stack and Runner own service-user adapter provenance, execution and checksum evidence. |
| A15 | WS-1 | Link keeps fixed diagnostics and bounded reported shapes. Stack proves planted data absent from stored output, watches and logs, and refuses the unsafe folder. |
| A16 | WS-1 and WS-2 | Replay acknowledgements and command permits are covered. Stack proves full-buffer backpressure, byte order and stop. |
| A17 | WS-1 and WS-2 | Link proves creation command, report and current root routing. Stack proves the actual local repository, refusals, unknown outcome and later attachment. |
| A18 | WS-1 | Link proves whole-description size and choice report routing. Stack proves truncation and selectability. |
| A19 | WS-2 | Link proves readiness gating. Stack and Agents prove capacity and new availability after cleanup. |
| A20 | WS-1 | Stack and Website own the browser's thread revision barrier. |
| A21 | WS-1 and WS-3 | Link proves terminal removal routing and rejects a replaced or removed stream. Stack proves retained project and lead records and process exit. |
| A22 | WS-1, WS-2 and WS-3 | The owner and Stack check the installed website, real machine and Claude Code flow on the host. |

| History check | Workstream | Local test or slice, and remaining release observation |
|---|---|---|
| H1 | WS-3 | Reset preserves the server mark and accepts newer reports. Stack proves replacement of the client file, exact next number, fresh Facts and HarnessesFound and Online. |
| H2 | WS-3 | Stack and Runner prove the real client can open missing history with its intact identity. |
| H3 | WS-3 | Reset ledger test proves one failure, no reoffer and pending unoffered work. Stack proves the real scan finishes when it waited unsent. |
| H4 | WS-3 | Reset ledger test proves the handed-over restart is terminal and is not reoffered. Stack observes the real process staying alive on the second stream. |
| H5 | WS-3 | The matrix proves stored outcomes and callbacks, including the lost folder look. Stack proves the waiting website call returns the error. |
| H6 | WS-1 and WS-2 | The server replay and permit tests prove ordered application across admissions. Stack proves the real retained suffix. |
| H7 | WS-2 and WS-3 | The signed raised-mark test and restored posture prove the new mark and covered settlement. Stack proves the real client proceeds and becomes Online. |
| H8 | WS-2 and WS-3 | The lost-Welcome server tests prove no second settlement and no premature claim. Stack proves the redial and bell projection together. |
| H9 | WS-1 | `TestRevisionThreeProofAndRunAdmission` proves both invalid ranges through the real signed server route. Stack keeps the historical regression at cutover. |
| H10 | WS-3 | Stack and Runner prove damaged history reports its existing client exit and diagnostic. |
| H11 | WS-3 | Stack and Website own the removal of the status and reason line. |
| H12 | WS-3 | Existing Link tests cover scan and restart projection, removal, retry and expiry. Stack and Website prove the browser count and retry. |
| H13 | WS-2 and WS-3 | The reset test proves admission with staged-result and pending-run fences. Stack proves both cases with persistent client history. |

</details>

<details><summary><b>Guardrails triggered (gate 9)</b></summary>

| Repository rule | How this plan satisfies it |
|---|---|
| `AGENTS.md` puts cross-program changes in `src/contracts/proto/` and new server work in Go. | The approved revision 3 bindings precede the runtime. Planned code stays in the two allowed server folders. This plan adds no third-party code or Go module. |
| `AGENTS.md` treats the old engine as reference and credits any copied code. | Reuse existing Go server patterns. The implementation uses no copied third-party sources. |
| `AGENTS.md` records problems and lands finished work through a pull request. | The bounded planning assignment forbids issue-file edits and assigns landing to the orchestrator. The result records unresolved items and handoffs. |
| `AGENTS.md` and the common planner require dated plain prose and private-detail checks. | Log owner decisions by source and date. Use repository-relative paths and run the tracked-file check and a check of the new documents. |
| Foundation R1–R4, R6–R8 and R10. | Put the numbered schema under Link, hold the machine lock before other domain rows, use Store writes and callbacks, and test on real PostgreSQL. Run the combined program proof in the Stack plan. |
| Foundation R9 and the Sprint 5 filter and fixed-failure rules. | Link uses fixed diagnostics and machine and stream fences. Runner owns filtering. The result records additional ongoing security requirements. |
| The phase 4 build loop freezes tests, requires mutations, and names one writer per file set. | Each item includes assertion-red and mutation evidence and its dependencies. Overlapping files integrate in order. The owner assigned the seats to one vendor on 2026-11-26. |

</details>

<details><summary><b>Execution sizing (gate 10)</b></summary>

The work area is drawn from the planning work-area sheet. The scope check printed `ok: server/backend`. This assignment's narrower path list governs the Link work within that scope.

| Unit | Work area | Scope | Complexity | Why this complexity | Attack pass | Depends on |
|---|---|---|---|---|---|---|
| 1 | backend | `server/backend` | medium | It aligns existing handshake, fixture and database schema mechanisms with one revision. | Yes | Generated contract. |
| 2 | backend | `server/backend` | medium | Six typed action shapes reuse one established queue and callback path. | Yes | 1. Tests can be prepared alongside 1 after generation. |
| 3 | backend | `server/backend` | medium | Seven report shapes and one scan route reuse the existing inbox and owner dispatch. | Yes | 2. It can run beside preparation of 4. |
| 4 | backend | `server/backend` | medium | An existing terminal ledger distinguishes two repair causes from ordinary settlement. | Yes | 2–3. Final edits to shared files follow 3. |
| 5 | backend | `server/backend` | medium | One current connection fence adds a transactional callback and two narrow reads. | Yes | 1–4. The assembled root proof also needs the Machines Facts writer from Agents. |
| 6 | backend | `server/backend` | medium | Existing claim and send fences add two readiness predicates and one cursor pause. | Yes | 4–5. Item 7 can prepare its fixtures in parallel. |
| 7 | backend | `server/backend` | medium | The assembled fixture and existing framing pattern prove cutover and independent limits. | Yes | 1–6. Tests can be prepared while they build. |

Load. One vendor supplies one planner, four plan review seats in the first round, seven test writers, seven builders and one post-build review seat. That is twenty planned launches and nineteen remaining after this planner. A later review round adds its actual seats to that total. The current weekly allowance is unavailable in the bounded planning inputs. Before dispatch, the orchestrator compares the nineteen remaining launches with the vendor's live remaining allowance and schedules any excess after it resets. The cross-vendor test and review rule is unmet by the owner's decision of 2026-11-26.

</details>

<details><summary><b>Attack log (gate 7, tier M)</b></summary>

| Round | New findings | Outcome |
|---|---|---|
| 1 | Pending. | The orchestrator owns the tier M adversarial review after this self-check handoff. |

</details>
