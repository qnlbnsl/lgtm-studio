---
topic: go-s5-contract
status: done
tier: M
created: 2026-11-28
updated: 2026-11-28
epic: go-rewrite
---

# The contract for the first project lead

## Overview

Sprint 5 gives the website a real project lead. This plan defines what the website, server and machine can send each other before any of them starts building the feature. The contract lets the owner create a project, read a growing answer, send a follow-up message, cancel a reply, and stop the lead. It also lets the owner make an empty repository by name.

A machine reports which leads it still holds whenever it reconnects. That report lets a restored server find a process whose record it lost. The server holds the checkout until the machine confirms cleanup. If a request's result is lost, the website can show the effect on the lead, in the conversation or in the repository dialog.

The contract work ends when the new messages and service names are fixed, both sample modes still work, and the new link passes review against the previous freeze. The server, machine program and website then build against those names.

## Key decisions

A server and client built for Sprint 5 speak link revision 3. Both use the existing refusal when the other end speaks a different revision. The website keeps its own revision and learns whether it can show real agents from the list of services the server advertises.

The server records a lost command once. A folder stays held until the client confirms that the lead is gone or the machine is removed. An owner-requested stop stays in effect while the server waits for that confirmation.

Scan and restart failures still use the bell. The five proposed placements for the new actions are in the result.

Full log → [decisions.md](decisions.md)

## Workstreams

### Machines can run a lead and make a repository

The next link carries the request to start an agent, its messages and controls, its reports, and the request to make a repository. Reports identify the start and the process run that produced them. The contract tests pin their numbers and show how a long answer fits in bounded, ordered pieces.

### The website can follow a real project and its conversation

The website receives projects, agents, harness choices and conversation items from the server. An agent state carries the thread revision it needs, so the website can keep showing the lead as working until the final text arrives. Both sample transports still work from the same generated contract. The existing agent, thread and folder-operation records carry the effects of a lost request.

## Rollout order

1. Finish the History contract prerequisite, including the retirement of client field 19. Land item 1 independently. The other Sprint 5 teams use the names in the fold result.
2. Land item 2 sources, generated bindings, contract assertions, readme and the single appended freeze line atomically against amended revision 2 with the previous live peers. Check the exact integrated commit against that base. Move the shared base to that full commit only after the check passes, then rerun the gate. (seam 11)
3. Items 3 and 4 can land separately in that order. Item 5 follows items 2 through 4. Check generation, discovery and both sample transports before the runtime cutover.
4. Land the Contract declarations separately with the previous live peers. Hold all active revision changes for one joint candidate including Stack 1 and 2, Runner 9, Link 1–9 and the required Projects and Agents composition. Only that candidate can pass and publish the revision 3 gate. Before Stack dispatch, add `src/linktest/**` to its launch scope. Website item 1 edits `src/frontend/` only and observes the existing standalone sample; if it needs a producer change, assign a separate explicit scope first. Keep explicitly historical fixtures at their recorded revisions. The orchestrator owns the launch scopes and the private cutover gate. (architect-r1 11) (seam 11)

---
<!-- ⛔ implementation details and gate evidence below; owner overview is complete -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

**WS-1: Machines can run a lead and make a repository**

The link adds five agent commands, one repository command and eight reports. The server can identify the exact command or turn a report belongs to. The event limits let a client buffer output while the server is away.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 1 | The real freeze script accepts an append to the amended revision 2 baseline and preserves the earlier lines at their original positions. The instructions specify when the baseline moves. | `TestLinkFreezeAppendAgainstPriorBaseline`, `TestFreezeCheckFailsClosed` and `TestLinkFreezeAppendIsDocumented`. |
| 2 | Every new link arm round-trips under its assigned tag. Existing proof text, earlier arms and wire result codes keep their bytes and numbers. | `TestSprintFiveLinkSchema`, `TestEveryLinkNameIsDescribed`, `TestProofExamplesHoldTogether` and `TestLinkCodesAreWritten`. |
| 2 | The largest valid examples fit their budgets. The written rules pin report ordering, folder ownership and the effects of history reconciliation. | `TestSprintFiveLinkBudgets`, `TestSprintFiveLinkRules` and `TestRevisionTwoLinkRulesAreWritten`. |
| 2 | All five link sources match the final revision 3 record. Amended revision 2 and revision 1 keep their exact bytes and positions. | `TestLinkIsFrozenAtItsRevision`, the actual history comparison in rollout step 2, and the reviewed-head check in step 3. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 1 | Prove and document the revision 3 append against amended revision 2. | `src/contracts/freeze_test.go` at `newFreezeCheck` and `TestLinkFreezeAppendAgainstPriorBaseline`. `scripts/check-go.sh` at `link_base`. `src/contracts/README.md` at Rules. |
| 2 | Add and freeze the link fields, record the new report and settlement rules, and generate the bindings. | `src/contracts/proto/lgtm/link/v1/commands.proto` at `Command.action`. `events.proto` at `Event.report`. `folders.proto` at `FolderSeen`. New `src/contracts/proto/lgtm/link/v1/agents.proto` follows `folders.proto`. `link.proto` at `Hello.link_revision`, `Welcome.link_revision` and `LinkService.Open`. `src/contracts/open_test.go` at `TestEveryLinkNameIsDescribed`. `src/contracts/rules_test.go` at `TestRevisionTwoLinkRulesAreWritten`. (seam H8) `src/contracts/envelopes_test.go` at `TestFolderWireBudgets` and `newMessage`. |

**Item 1. Freeze history check**

This low-complexity item has no prerequisite. It can run beside item 3 in a separate checkout. Its scope is `contract/contracts`. It implements foundation D1, R2 and the Sprint 5 revision procedure. It protects the history amendment and the baseline from H1–H13.

Change only `src/contracts/README.md` and `src/contracts/freeze_test.go` in this item. Read the comparator in `scripts/check-go.sh`. The comparator already accepts leading-comma appends and compares the historical lines by position, so its source needs no edit. Preserve the dated one-time amendment in both the instructions and the test.

Write the tests first. Extend `TestLinkFreezeAppendIsDocumented` to require amended revision 2 as the comparison base for revision 3 and a move after reviewed landing. It initially fails on the missing instruction. Extend `TestLinkFreezeAppendAgainstPriorBaseline` with an independent third revision in the scratch repository. A candidate passes against the amended second revision, with a leading comma on the third line of records. A trailing comma on revision 2, either earlier line moved or replaced, and the unamended baseline all fail. A reviewed revision 3 candidate passes against itself and a descendant passes against it. Editing revision 3 against that new base fails. Keep the existing missing-base and pre-freeze base cases in `TestFreezeCheckFailsClosed`. The script still refuses a missing base in a shallow repository. The append cases characterize the existing comparator and should pass before implementation.

This item is risky because line order protects the history. In the scratch repository, put the comma at the end of revision 2, move the revision 1 entry down one line, then corrupt revision 3 after rebasing the gate onto the reviewed revision 3 record, as three independent trials. Each must fail the history comparison. Removing the new baseline instruction must fail its written-rule assertion.

**Item 2. Link revision 3**

This medium item follows item 1 and can run beside items 3 and 4 in separate checkouts. It owns `contract/contracts`. It covers D1, D6–D8, D19, R2, R6–R10, C7–C11, A1–A19, A21, H1–H10 and H13.

Change `src/contracts/proto/lgtm/link/v1/{link,commands,events,folders}.proto` and create `src/contracts/proto/lgtm/link/v1/agents.proto`. Change `src/contracts/README.md`, `src/contracts/testdata/link-frozen.json`, `src/contracts/open_test.go`, `src/contracts/rules_test.go` (seam H8), and `src/contracts/testdata/golden/{commands,events,folders}.txt`. Create `src/contracts/sprint_five_link_test.go`, `src/contracts/testdata/golden/link-agents.txt` and `src/contracts/testdata/link-v3-limits.json`. Keep `src/contracts/testdata/{link-codes,link-v2-limits}.json` in use for their earlier assertions. No module additions are needed.

Generate `src/contracts/gen/go/lgtm/link/v1/{agents,commands,events,folders,link}.pb.go`, `src/contracts/gen/go/lgtm/link/v1/linkv1connect/link.connect.go` and `src/contracts/gen/lgtm/link/v1/{agents,commands,events,folders,link}_pb.{js,d.ts}`. Update both revision comments to `speaks, which is 3.` and the readme to revision 3. Preserve the existing proof, standing, clocks and receipt rules.

**Tests written first.** The work item uses `newMessage`, `fixtureMessage`, `wireRoundTrip`, `wireBytes` and `matchDescription`. The test writer updates the existing fixture entries in place and freezes the new expectations before implementation. Links to the schema table below are the public names for this item.

| Test in `src/contracts/sprint_five_link_test.go` | First failure and assertions |
|---|---|
| `TestSprintFiveLinkSchema` | The new descriptors are absent. Compare all new agent descriptors with `link-agents.txt`. Look up each added arm through reflection before constructing its payload, and verify the arm's number, exact message, name and oneof membership against the table. Check the added optional Facts root and the two cleanup fields. Binary round-trip all fourteen arms and every `ThreadOutput.part` and `RepositoryMade.result` arm through the outer Open wrappers. Raw field encodings detect tag drift. Verify explicit omission for first commit, model and effort. Keep `TestEveryLinkNameIsDescribed` and `TestEveryLinkRuleIsWritten` exhaustive for the fifth source. |
| `TestSprintFiveLinkBudgets` | At least one new descriptor or declared source limit is absent. Populate every action and report at its valid maxima, with the widest attempt or event number and the widest valid timestamp with negative seconds and nonzero nanoseconds. `harness_description_bytes=32768` measures the encoded nested `HarnessDescription`, including `cut`. `command_event_bytes=49152` measures the complete Command or Event. `link_message_bytes=65536` measures the outer link message, on the wire and after decompression. Assert nested encodings of 32,768 and 32,769 bytes with `cut` included. The exact-limit example fits at 32,818 / 32,852 / 32,856 bytes for report / Event / Open. The one-byte-over fixture exceeds only the description cap. (seam 5) Check the largest valid success and refusal for `RepositoryMade`. Cover field values at the limit and one byte over, including a multibyte character at the text cut. Pin the deterministic description choice order and the nested size rule in the written rules. Check that the enclosing report has no separate 32,768-byte cap. (seam 5) Measure the payload, inner envelope and complete Open message independently. Decode an over-budget but decodable event above 49,152 bytes within the outer limit as a rejection fixture. Check a complete 64-entry inventory and reject invalid or duplicate correlations. (critic-r1 8) (architect-r1 12) Runtime rejection, truncation and numbering are proven by the dependent tests. |
| `TestSprintFiveLinkRules` | The new declarations and comments that own these rules are absent. Check independent text assertions for each new command's expiry, completion evidence, reset outcome and staged-result repair. Pin the fresh-report cutoff, start gate and the sender preconditions of both release reports. Check the producing run, start and turn fences, cleanup-report exception, folder release predicates, output chunk and item limits, UTF-8 boundaries, duplicate rule, and filter-before-offset order. Keep the existing amended admission and replay assertions green. Assert this exact `link.proto` comment text. After a reset, when its Welcome is lost, the server carries the pending first-frame wait to the succeeding stream until it has received a qualifying client frame after that stream's Welcome. SetState retains its standing exception. (seam H8) Assert these settlement rules independently. An ordinary covered done start still lacking its report fails with `OTHER` and keeps the hold pending cleanup. Use `HISTORY_RESTORED` only for an unresolved repair cutoff. (seam 6) |
| `TestRevisionTwoLinkRulesAreWritten` in `src/contracts/rules_test.go` | Replace its superseded stream-only predicate with the lost-Welcome carryover assertion above. The old comment fails the new assertion. Keep the separate assertions for the ordinary post-reset wait, durable Welcome adoption, no additional failures on repeat and the standing exception. (seam H8) |
| `TestLinkIsFrozenAtItsRevision` in `src/contracts/freeze_test.go` | The existing digest test characterizes revision 2 before the build. After the edit it must discover exactly the five link files and see their five digests in the new revision 3 entry. `TestSprintFiveLinkSchema` also asserts that the final record and both source revision declarations say 3, which is red on the prior contract. |

This item is risky because command settlement and report order affect durable work. Change the `TurnEnded` tag, remove the written requirement that `AgentStarted` is numbered before first output, or change the written rule to let a lost command free the folder. Run each independently and require the corresponding schema or text test to fail. Measure the enclosing report against 32,768 bytes and require the budget test to fail. (seam 5) Restore the stream-only wait wording and require the admission text assertion to fail. (seam H8) Give an ordinary missing done start the repair-cutoff failure reason and require the settlement text assertion to fail. (seam 6) Change one digest or one frozen source comment in a separate trial and require `TestLinkIsFrozenAtItsRevision` to fail.

**Report identity and evidence.** Use 36-byte canonical version 7 universally unique identifiers (UUIDs). The stored command identifier is the start. The server derives the machine from the authenticated stream. Reports carry the run that produced the process evidence, including on replay. Require matching agent, start and producing run for output and a known turn for output and turn ends. A matching late `AgentStarted` can bind the producing run and initial turn for historical output even if the lead is final. Preserve the first binding on a repeated matching report. It leaves the final state, failure phase, active turn, branch, stop intent and reservation as they were. A conflicting producer cannot replace the binding. A valid late output is stored once. (critic-r1 3) (logic-r1 3) (threat-r1 04)

**Release evidence.** The Client Runner sends `AgentStartFailed` before launch only after it has durably refused later execution of that start and excluded any concurrent spawn. For a failure during startup it must also cancel or join the spawn and observe the guard and the full managed process group gone. It sends `AgentEnded` after a natural end, confirmed stop or cleanup after settlement only after those same checks. A new run can confirm an earlier start or a stop for an unknown start after checking its saved guards, excluding in-flight launch and durably refusing use of the start. This confirms cleanup only. It supplies no producer binding or permission to revive the lead. Only either matching release report or machine removal releases the reservation. The server keeps a final lead's stop intent and reservation until confirmation. (critic-r1 1) (logic-r1 5)

The cleanup reports can carry `first_commit` only for a start that opened an unborn checkout and observed its first commit in that same held directory during cleanup. Agents checks the machine and start, then Projects records the first commit with release in the same write. Projects fills the repository's absent first commit or accepts the same recorded value. A conflicting value never replaces an existing identity. Without that observation, the entry is absent and the saved commit is unchanged. (logic-r1 6)

**Fresh agent state after Welcome.** No Sprint 5 report already carries the held starts. After every usable Welcome the Client Runner sends one fresh numbered `AgentStarts` with Facts and HarnessesFound, under their standing rule. A waiting stream sends it upon approval. It queues the complete snapshot after the retained suffix. Serialize capture and numbering with start and teardown tracking. Discard an unnumbered snapshot if its stream is replaced. Include every held start, including preparation and cleanup, until the release confirmation has been buffered. The list is empty when no starts are held. The configured upper limit is 64, and the runner counts preparation and cleanup against the local slots until they end. Each entry reports the agent, start, producing run and whether any process in the managed group lives. Reject duplicate agents or starts. Order entries by start identifier. Use the current run for a start preparing its spawn. (architect-r1 1)

Link applies only the first valid inventory on the current approved stream above both `Hello.last_event_number` and `Welcome.last_event_number`. Retained inventory cannot open the gate. Link clears the gate on each admission. Until the current report commits, Link stores or offers no `StartAgent` on that stream's machine. An already queued, unoffered start waits. A fresh `CreateProject` returns `unavailable` with the readiness sentence below, and commits no partial state. Settle the snapshot in the applying write after replay and run promotion, with the machine locked. Link signals the accepted report through `PartHooks.AgentStartsApplied` to Agents and Projects. Link checks its stream gate and Agents' `PartHooks.AllowAgentStart` when storing a start. Return `ErrAgentStartsNotReady` to Projects when either gate is closed.

A held start missing from the server gets a durable cleanup stop, even if the snapshot caught it before spawn. This blocks storing new starts on that machine until matching cleanup confirms. After the fresh report, untouched queued work keeps its link order. The client still refuses an earlier queued start in the held checkout until its local cleanup confirmation is buffered. A subsequent start report therefore follows that confirmation. A final lead that still reports a held start continues through the same stop loop. A server lead recorded as living whose exact start and producing run are absent or no longer live fails with `AGENT_FAILURE_REASON_PROCESS_NOT_REPORTED`. Its active turn ends with `THREAD_NOTE_KIND_AGENT_FAILED`. Keep an existing final state or earlier run-change failure. A known starting lead never handed over stays eligible to start. An applied release report wins over later inference. An inventory entry or absence alone never releases a reservation. (architect-r1 1)

**Command clocks and expected results.** Keep the 23-hour offer window past expiry, 24-hour receipt horizon, hourly sweep and first-result watermark. The Agents sweep runs every 30 seconds. Its start deadline is eight minutes. An ignored cancellation gets ten seconds before confirmed cleanup.

| Command | Expiry | Evidence for done |
|---|---|---|
| `StartAgent` | 5 minutes | The goal was written and `AgentStarted` buffered. A start failure normally buffers `AgentStartFailed` first. |
| `Prompt` | 2 minutes | The text was written, or partial write led to confirmed teardown and a buffered `AgentEnded`. |
| `CancelTurn` | 2 minutes | The exact turn received cancellation, its unwritten prompt was withheld, or it already ended. Its own end report controls the turn. |
| `StopAgent` | 2 minutes | The start was durably refused, its group was confirmed gone, and `AgentEnded` was buffered. |
| `DescribeHarness` | 5 minutes | `HarnessDescribed` was buffered. Apply only a report for the newest command for that machine and harness. |
| `MakeRepository` | 20 seconds | A success or fixed refusal was buffered. |

`StartAgent` opens the exact saved checkout. It checks the working-tree root and first commit and launches in the same opened directory. Compare absent to absent for an unborn checkout. Return folder missing if absent, or folder changed for a redirected root, different commit or existing physical claim. Hold that claim through process-group exit and release confirmation entering the buffer. Aliases share the claim. Serialize spawn and durable refusal. (threat-r1 01) (logic-r1 2)

`StopAgent` keeps durable intent separate from an unsettled command. Under the machine lock, ready admission and the sweep enqueue one fresh stop when the intent still needs confirmation and no unsettled stop exists for that start. Keep attribution, including after repeated attempts. This covers final leads and unknown-start cleanup. A decline never proves absence. (logic-r1 5) (threat-r1 03)

Normal outcomes follow the rows under Commands of Sprint 5 in the design. For a missing active start report, failed means other, expired or unsupported means start not delivered, and interrupted means start interrupted. Keep the eight-minute failure and asked stop for a timed-out start. An active prompt that failed, expired or was unsupported leaves the lead idle with `THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED`. A timed-out prompt fails it with machine did not answer and asks for a stop. An interrupted prompt or cancellation leaves the run-change callback in charge. A cancellation that failed, expired, was unsupported or timed out leaves a same-turn note and leaves the turn active. A stop outcome cannot establish that the process is gone. The folder creation outcomes are below. The Sprint 4 folder look keeps its own table.

**History reconciliation of the new commands.** The history-recovery callback uses the machine's admitting write and lock. A durable decision to hand over any attempt survives a later preparation. In a reset, settle a handed-over command without a result as `history_restored` only once. Keep SetState under its current rules and send untouched work in order after readiness and the first post-Welcome frame. The same historical command identifier is never offered again. A known waiting result retains its own outcome as the mark advances or a reset discards the missing past. A late result cannot change the finished ledger row. A stopped agent remains stopped on removal. Other agents on the machine show machine removed, with their prior thread preserved. `history_restored` is a server ledger value and adds no `CommandOutcome` value.

In the `LinkService.Open` comment in `src/contracts/proto/lgtm/link/v1/link.proto`, replace the sentence that limits the wait to one stream with the following text. After a reset, when its Welcome is lost, the server carries the pending first-frame wait to the succeeding stream until it has received a qualifying client frame after that stream's Welcome. SetState retains its standing exception. Preserve the ordinary post-reset wait and the requirement to save what Welcome asks before sending a frame. (seam H8)

| Command | What the server does on `history_restored` |
|---|---|
| `StartAgent` | If its start is still unresolved and the lead is starting at the fresh-report cutoff, fail it before start with `AGENT_FAILURE_REASON_HISTORY_RESTORED`, close the initial turn with `THREAD_NOTE_KIND_AGENT_FAILED` and ask for cleanup. Keep the project and reservation. Preserve an applied start or final state. |
| `Prompt` | If the exact turn is still active at the cutoff, add one `THREAD_NOTE_KIND_HISTORY_RESTORED` there. Keep that turn active for its terminal report or a fresh cancellation of that exact turn. Preserve the lead, project and reservation. |
| `CancelTurn` | If the exact turn is still active at the cutoff, add one `THREAD_NOTE_KIND_CANCELLATION_UNCONFIRMED` there. Keep the turn, lead, project and reservation. |
| `StopAgent` | Keep the attributed stop intent and the live lead's `Agent.stopping` if the owner asked. Enqueue a fresh command when the intent, connectivity and in-flight checks permit it. Keep the reservation until confirmation or removal. |
| `MakeRepository` | If the keyed operation still lacks an applied report at the cutoff, return the unknown-outcome reply. The original key can retrieve a subsequent matching report while the operation is retained. |
| `DescribeHarness` | Keep the latest stored description unless a valid inventory or a later matching description changes its selectability. |

The Server writes those effects into existing Agents, thread and folder-operation records. The Website reads them there. `Client.failed_requests` keeps scan and restart as its only action kinds, with History expiry and supersession. (critic-r1 6) (architect-r1 8) (logic-r1 9) (threat-r1 10)

**Evidence after a history repair.** Link keeps the actual ledger outcome in the admitting write. Link sets `Settlement.DeferForAgentStarts bool` on newly settled Sprint 5 start, prompt, cancel and repository commands when admission changes the mark or resets history. The existing Link settlement hook writes the flag in its callback value. Agents and Projects read it and persist any deferred effect with the affected domain record until that machine's next accepted fresh `AgentStarts`. The fresh report is the one evidence cutoff. There is no skipped-range callback. Eligible retained reports apply first, and `RunChanged` owns the older live run's failure and note. This also works if the Welcome is lost, because the pending effects survive stream replacement. After reconciling liveness, apply each deferred effect once before opening the start gate. Coalesce a pending history note by kind on the exact turn. For a Link hook with `link.UseFeedRefresh(ctx)`, pass that context through every nested lifecycle call. Persist all changes and thread revisions, and record once per affected topic with `Tx.RecordOnce`. Agents uses the global saved key `!refresh` for `agents`, `agent_thread` and `harness_choices`. Projects uses the global saved key `refresh` for `projects` and `repositories`. Each owning watch sets `watch.Source.RefreshKey` to its key. A refresh terminates the watch with the existing aborted response, so a replacement reads the committed snapshot. Keep the separate five-reference removal bound. A deferred creation outcome by itself records no feed reference. Link, Agents and Projects own those writes. (seam 7) (logic-r1 4) (architect-r1 7) (threat-r1 02) (critic-r1 2)

A known done start with no applied start evidence fails if still starting at the cutoff, with the missing-start history reason and cleanup above. An ordinary covered done start still lacking its report fails with `OTHER` and keeps the hold pending cleanup. Use `HISTORY_RESTORED` only for an unresolved repair cutoff. (seam 6) A done prompt or cancel leaves turn completion to matching reports. A machine-wide watermark proves neither a particular report nor a turn end. A done stop keeps its intent until separate confirmation. A missing repository report follows the table below. Keep already applied facts and finality. A Sprint 4 look keeps its existing missing-report rule.

When a fresh cancellation names the exact turn the runner already ended, it buffers the matching terminal `TurnEnded` again before done. Keep the last terminal observation of the live session until a newer turn supersedes it. If the runner can neither cancel the named turn nor prove its end, and it has no evidence of a newer turn, it confirms teardown with `AgentEnded` and `AGENT_REPORT_REASON_OTHER` before answering. A cancellation that names a turn older than the runner's current or last known turn never alters the successor. The owner can still stop the lead if the old end cannot be recovered. The server keeps current output and finality and only clears the matching unresolved turn, or finishes the lead on cleanup with the normal failure and turn note. (critic-r1 5)

**Repository creation evidence.** Projects applies a correlated valid `RepositoryMade` under the machine lock. Success requires the exact requested name, a canonical direct child of the configured repository root, checked-out and main branches `main`, a clean checkout, and absent first commit and origin with `remote_omitted=false`. In fresh approved Facts, the client reports its canonical usable root in `Facts.repository_root`, separate from the display workspace. It omits an unsafe or unavailable root. Projects uses the current stream's root and snapshots it into `MakeRepository.expected_root` when storing the command. An absent root refuses creation with the path-unusable sentence. The client compares the expected root with its opened configured root before mutation. Projects checks the report path against the stored root and requested name. The exact joined path must fit 8,192 bytes. Both creation and Add repository reuse the existing machine-locked resolved-path lookup. Return existing folder and repository identifiers at that path, preserving later saved facts and reservations. A correlated success with contradictory creation facts ends the eligible operation with the fixed path-unusable refusal, changes no folder and is consumed. A report with mismatched machine, operation or command is consumed without changing the operation. (architect-r1 4) (threat-r1 05) (logic-r1 7)

| Evidence for the creation operation | Reply |
|---|---|
| Applied valid success or fixed refusal. | Return the saved repository and folder, or the specific refusal. A fixed client refusal guarantees this attempt left no usable new folder. |
| Expired or unsupported without a report. | Return the fixed command-not-taken reply. |
| Done, failed, interrupted, timed out or `history_restored` without a report. | Return unknown. When deferring history settlement, decide this at the fresh-report cutoff. |
| Machine removal. | End an open or unknown operation as machine removed. |
| The call's wait elapsed while the operation was open. | Return no answer for that call. Leave the operation open. |

A correlated, eligible late report resolves an open or unknown operation only while the key and operation are retained. Use the existing 24-hour terminal-operation retention starting at the first terminal write. Keep that timestamp on repair. A report at or after the logical expiry cannot repair the operation even if the sweep has yet to delete it. A key replay observes the same operation's current result and never starts a second creation. A late report cannot change a closed success or refusal, a removed or retired operation, or a ledger outcome. If the machine may have left a usable folder after an error, the client sends no fixed refusal for that attempt. The dialog keeps its fields and can attach the existing folder. (logic-r1 7)

**Byte budgets and ordered output.** Use the Unicode Transformation Format in eight-bit units (UTF-8) and the existing no-zero-byte rule. All limits count bytes. The body of the outer Protocol Buffers message fits 65,536 bytes on the wire and after decompression. It excludes transport framing. The complete inner Command or Event fits 49,152 encoded bytes. A maximum-size inner envelope needs four more bytes for its outer Open field, for 49,156 uncompressed. Compression and transport still enforce the wire cap independently. The local checks run before command storage and before event numbering. A UUID field uses 38 bytes. A turn or event number uses at most 10 bytes. A timestamp field uses at most 19 bytes, including negative valid seconds and nonzero nanoseconds. Command adds 63 bytes before the arm and Event adds 29. A new arm adds a two-byte tag and its encoded length. The Open field adds one byte and its encoded length. The following upper bounds exclude unknown fields. (critic-r1 8) (architect-r1 12)

| Payload | Largest fields and local rule | Payload / inner / Open bytes |
|---|---|---|
| `StartAgent` | Two strings of 32,768 and 8,192 bytes for goal and resolved path. Bound the harness slug at 32 bytes, first commit at 128 bytes, and model and effort identifiers at 128 bytes each. Include the agent and permission level. | 41,434 / 41,502 / 41,506 |
| `Prompt` | Agent and start identifiers, turn and text of 32,768 bytes. | 32,858 / 32,926 / 32,930 |
| `CancelTurn` | Agent and start identifiers and turn. | 86 / 152 / 155 |
| `StopAgent` | Agent and start identifiers. | 76 / 142 / 145 |
| `DescribeHarness` | Harness slug of at most 32 bytes. Use `claude` in Sprint 5. | 34 / 100 / 102 |
| `MakeRepository` | Operation identifier, canonical expected root and name of 1–128 American Standard Code for Information Interchange (ASCII) bytes. Allow letters, digits, dots, dashes and underscores. Exclude the names `.` and `..`. | 8,235 / 8,302 / 8,305 |
| `RepositoryMade` | Operation and command identifiers. Success uses existing FolderFacts, with a resolved path of at most 8,192 bytes, the validated name, both branch values of `main` and no origin or first commit in the new empty repository. The refusal arm is an enum. Existing later folder inspections use the general 2,048-byte sanitized origin rule. | 8,419 / 8,452 / 8,455 |
| `HarnessDescribed` | `HarnessDescribed` with `harness=claude` carries at most 32,768 encoded bytes of nested `HarnessDescription`, including `cut`. The command identifier, harness and result wrapper count toward the complete 49,152-byte Event, and the complete link message is subject to 65,536 bytes. Bound the adapter version, display labels and choice identifiers at 128 bytes each. (seam 5) | 32,818 / 32,852 / 32,856 |
| `AgentStarted` | Three UUIDs, a session identifier of at most 256 bytes, optional branch up to 1,024 bytes, optional model, effort and mode identifiers at most 128 bytes each. | 1,793 / 1,826 / 1,829 |
| `AgentStartFailed` | Three UUIDs, a fixed reason and an optional first commit bounded at 128 bytes. | 247 / 280 / 283 |
| `ThreadOutput` | Four UUIDs including item, one turn, one kind and one part. A text piece fits 16,384 bytes, a tool title 512 bytes and a note subject 1,024 bytes. Each text offset is at most 32,768 and each tool revision lies in 1 through 2^63 − 1. | 16,560 / 16,594 / 16,598 |
| `TurnEnded` | Three UUIDs, a turn and a fixed outcome. | 126 / 158 / 161 |
| `AgentEnded` | Three UUIDs, a fixed reason and an optional first commit bounded at 128 bytes. | 247 / 280 / 283 |
| `AgentStarts` | Sixty-four entries. Three UUIDs and a true Boolean require 116 bytes per entry. Each repeated wrapper adds two bytes. | 7,552 / 7,585 / 7,588 |

The start payload sums 38 + 34 + 8,195 + 393 + 2 + 32,772. MakeRepository uses at most 38 + 8,191 + 6 bytes for the identifier, root and name, since the joined path includes a separator. The added Facts root costs at most 8,195 bytes. Facts as a whole uses at most 8,609 / 8,641 / 8,644 bytes, including the existing fields. Repository success uses 76 + 3 + (8,195 + 131 + 6 + 6 + 2) bytes. Its fixed refusal uses 78 / 110 / 112. Each cleanup report uses 114 + 2 + 131 with a first commit, and each inventory entry uses 114 + 2 before its repeated wrapper. A harness option uses at most 262 bytes. Model wrappers inside the description count toward its nested limit. The report adds 38 bytes for the identifier, eight for `claude` and four for the description wrapper. `harness_description_bytes=32768` measures the encoded nested `HarnessDescription`, including `cut`. `command_event_bytes=49152` measures the complete Command or Event. `link_message_bytes=65536` measures the outer link message, on the wire and after decompression. (seam 5) The text, tool and note nested bounds are 16,392, 527 and 1,029 bytes. Check the final attempted or numbered inner envelope and test both independent outer limits at transport.

Retain the website's refusal at 32,768 bytes for a goal or message and 4,096 for a typed folder path. Preserve the 8,192-byte resolved path limit. The creation client checks the proposed resolved path and safe name before creation. It reports path not usable when the folder's safe facts cannot fit. For a start, an unusable required identity or path produces the corresponding fixed failure before successful start. A missing reported session identifier produces a fixed start failure. Omit an unusable optional displayed choice identifier or optional branch, with a fixed local diagnostic. Never shorten identifiers. Trim a masked display label or note at a character boundary. The shortened tool title ends with one ellipsis whose bytes count against the limit.

Initialize one streaming filter before any describer, runner or folder report can emit text. Apply it before logging or buffering, including the client key, held connection tokens and readable harness sign-in values. Screen the session identifier as a key and the adapter version as display text. Keep the filter active across input pieces. Display text is masked. Withhold an unsafe key, or refuse the folder when a required name, path, branch or commit is unsafe. Strip origin credentials before deciding whether to withhold the origin. Keep harness standard error local. Use only fixed enum reasons. The server chooses failure sentences.

Batch filtered text for 300 milliseconds. Replace each zero or malformed display byte with U+FFFD before measuring. Timer flushes preserve the filter's pending character or possible match. Final flush applies the same replacements. Each piece takes the longest complete UTF-8 prefix within the remaining item and piece caps. The next item starts at offset zero with a new identifier. The server binds an item identifier to its producer, start, turn and kind on first use. Reject conflicting bindings, empty pieces, and appends whose total exceeds 32,768 bytes in the same write. Check without wrap. Ignore a wholly stored equal slice. Other offset mismatches preserve the item and add `THREAD_NOTE_KIND_OUTPUT_MISSING`. Keep the highest tool revision. Ignore a conflicting equal revision with a fixed diagnostic. (architect-r1 10) (logic-r1 8) (critic-r1 8)

Number accepted output before its turn end and agent end. Buffer each required report before its command result. At a full buffer, pause reading and hold at most 65,536 pending bytes per agent. A stop still kills the process. Drain accepted output before `AgentEnded`. Put the stop note on the active or last turn, including turn 1 during startup. A process death before buffering uses the restarted note.

Charge the base and `cut=true` before taking whole entries in this priority order: recognized permission modes, default-model efforts, the default model when identified, then remaining models in adapter order. Preserve source order within each group. Cap each group at its longest fitting prefix, then try the next group. A model keeps its own longest fitting effort prefix once its identifier and label fit. Exclude invalid identifiers and keep the first occurrence of each choice identifier within its list. Mark `cut` for size omissions. Omitted choices select adapter defaults, even if the first effort or model was cut. Explicit choices must occur in the latest selectable description for the chosen model or its default. The server checks again when creating the project. A newer refusal or inventory without the harness clears selectability. A valid signed-in base remains usable with empty optional lists. For a signed-in result, the required mode is `auto`. Use `OTHER` if its base or that mode cannot be represented. Signed-out with choices is descriptive only. Signed-out without choices is a fixed refusal. Map pending, in-progress, completed and failed to the same named ToolStatus values. Map cancelled to failed. Omit unrecognized tool states with a fixed local diagnostic. (critic-r1 7) (architect-r1 9) (threat-r1 08)

**Allocation for later sprints.** Keep tags 14–15 and 22–23 of `Command.action` free after consuming 16–21. Keep tags 13–15 of `Event.report` free after consuming 16–23. Leave 24–31 in both envelopes free for Sprint 6 steering, resume and compaction, and 32–39 free for Sprint 7 permission request and reply work. Leave 40 onward open for later design. These are unassigned numbers and written allocation guidance. A Protocol Buffers `reserved` declaration would prevent the later use. Sprint 6 owns the paging shape.

**Design artifact.** The linked design's sections Link revision 3, Commands of Sprint 5 and Events of Sprint 5 are the implementation brief. This work edits no screen.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A new result is replayed as fresh work or lets a second lead into an occupied folder. | High | Match the machine, start, run and turn. Settle once and keep the reservation through uncertainty. Require an independent matching cleanup confirmation. |
| A field-number or frozen-line change hides an incompatible shape. | High | Pin every added descriptor and old arm. Check the real frozen history against amended revision 2 and review the final five digests. |
| Output growth exhausts a frame or drops part of a character. | High | Filter first, split by character and measure each encoded envelope. Pin byte-boundary fixtures and hand off the backpressure proof. |

**Verify.** Run `go test ./src/contracts -run 'Test(LinkFreeze|FreezeCheck|SprintFiveLink|EveryLink|LinkIsFrozen|RevisionTwoLinkRules|ProofExamples|LinkCodes)'` and `go test ./src/contracts`. Require zero exits. Contract tests need the pinned generators, Git and Go. No physical device is needed. The dependent paired run needs a real PostgreSQL.

**Rollout detail for steps 2 and 3.** The orchestrator supplies the full amended revision 2 commit as `LGTM_LINK_BASE` to each checkout, including clean clones. Verify that it begins `fd44b066` and is an ancestor of the candidate. The shared pointer is an orchestrator input. (critic-r1 9) Run `pnpm --filter @lgtm/api generate` before the freeze. Compute the Secure Hash Algorithm 256-bit (SHA-256) digests of `agents.proto`, `commands.proto`, `events.proto`, `folders.proto` and `link.proto` from their final bytes including comments. Append one object before the closing bracket in `src/contracts/testdata/link-frozen.json`, with its comma at the front of the new line. Preserve the lines for revisions 1 and 2 byte for byte and at the same line numbers. Require the record diff against the saved base to show exactly one inserted revision line and zero edits to the two prior entries. Run `deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$prior_base" bash scripts/check-go.sh` with the saved commit in `prior_base`. Expect exit 0 on the reviewed declaration candidate with the previous live peers. After landing the freeze, the orchestrator moves `.foundry/go-rewrite/link-base.txt` to the full landed commit and reruns the PostgreSQL gate with that base. The joint runtime candidate uses that same landed base. A fresh source rehash on revision 2 never substitutes for the append. (seam 11)

Run `pnpm --filter @lgtm/api check` on a clean committed candidate. The orchestrator reruns both Go gate comparisons on the exact integrated revision 3 commit and records exit 0 and ancestry before publishing the new base.

**WS-2: The website can follow a real project and its conversation**

Both collections and the selected thread use snapshot-and-change watches. The new calls return durable identities or an acknowledgement. The existing watches carry agent and turn failures after a history restore.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 3 | The agent service has three server-streaming methods and three unary actions. Thread snapshots can announce a cut, and whole-item updates carry a thread revision distinct from the feed position. | `TestSprintFiveAgentService`, `TestThreadWindowCarriesItsRevision` and `TestEveryWatchCallHasTheSharedShape`. |
| 4 | A project can join to its repository, folder and lead. Create replies retain the identities needed to join both watches. The request and refusal tables are pinned. | `TestSprintFiveProjectService`, `TestSprintFiveProjectIdentities` and `TestSprintFiveProjectRules`. |
| 5 | The new service is opt-in. Both actual sample responses retain website revision 1, sample mode and their service lists. | `TestSprintFiveServiceDiscovery` and the two instrumented sample browser cases. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 3 | Add the agent service, the thread snapshot metadata and the watch checks. | New `src/contracts/proto/lgtm/v1/agents.proto` follows `projects.proto` at `WatchRepositoriesResponse` and `AddRepository`. `src/contracts/proto/lgtm/v1/common.proto` at the shared Watch comment. `src/contracts/watchshape_test.go` at `TestEveryWatchCallHasTheSharedShape`. |
| 4 | Extend Projects with project and repository creation and project updates. | `src/contracts/proto/lgtm/v1/projects.proto` at `ProjectService`, `RepositoryFolder` and `AddRepositoryResponse`. `src/contracts/projects_test.go` at `TestRepositoryReplyCanJoinItsWatchRecord` and `TestProjectRefusalRulesAreWritten`. |
| 5 | Document discovery and run the generated consumer checks. | `src/contracts/proto/lgtm/v1/session.proto` at `GetServerResponse.services` and `src/contracts/service_discovery_test.go` at `TestGetServerServiceDiscoveryIsAdditive`. `src/contracts/package.json` at `exports` and `scripts.check`. |

**Item 3. Agents, the thread and harness choices**

This medium-complexity item has no implementation prerequisite and can run beside item 1 or 2 in separate checkouts. It owns `contract/contracts` and covers foundation D1, D8, R2, R4–R9 and C3. It supplies the agent website portion of A1–A6, A8, A13, A16, A18 and A20–A22.

Create `src/contracts/proto/lgtm/v1/agents.proto`, `src/contracts/sprint_five_agents_test.go` and `src/contracts/testdata/golden/web-agents.txt`. Change `src/contracts/proto/lgtm/v1/common.proto` and `src/contracts/watchshape_test.go`. Generate `src/contracts/gen/go/lgtm/v1/agents.pb.go`, `src/contracts/gen/go/lgtm/v1/lgtmv1connect/agents.connect.go` and `src/contracts/gen/lgtm/v1/agents_pb.{js,d.ts}`. Generate `src/contracts/gen/go/lgtm/v1/common.pb.go` and `src/contracts/gen/lgtm/v1/common_pb.{js,d.ts}` and retain any actual differences from the comment update. Keep the existing generator and package exports. No new contract package or dependency is needed. The website permission level in this file can be imported by `projects.proto`. This file imports `common.proto` and the standard timestamp only.

Write `TestSprintFiveAgentService` first. Resolve methods by string, compare descriptors and Connect paths with the golden, and round-trip the records and actions in binary and Protocol Buffers JavaScript Object Notation (JSON). Cover absent choices, both failure phases, a final agent with a hold and two machines with one harness. Assert the authentication and request-key comments. The missing service is the red assertion.

Write `TestThreadWindowCarriesItsRevision` and extend `TestEveryWatchCallHasTheSharedShape`. The missing descriptor must fail first. Assert the four outer fields and `ThreadItemList.items` at tag 1. Allow the two metadata fields only on this list. Check an empty nonzero-revision snapshot, a cut suffix, and repeated whole-item updates whose revision comes from the ordered feed row. Keep the other wrappers and preview exclusions.

This item is risky because the state barrier depends on ordering. Change `ThreadItemList.has_older_items` to an outer field, change the saved revision tag, or change one watch to unary, independently. Each must fail the shape or details tests. The independent missing-procedure and comments assertions must fail if `WatchHarnessChoices` or the active-turn state fence is omitted.

**Agent and choice records.** Require a session throughout. WatchProjects and WatchAgents send whole collections. WatchThread is scoped to the agent. WatchHarnessChoices sends every machine and harness pair. A project lead is the only role. Agent identity and machine references are server records. Before the session reports its choices, the Agent fields reflect the request. The actual model, effort and optional mode come from the runner. The website receives the permission level, model and effort. The Agents part can keep the reported mode internally. The server sets `started_at` when it applies the start and `last_output_at` when it stores output. Failure has a reason and a before-start flag. The stopped composer handles a final failure after start. The live agent's active turn is absent outside its turn. Stopping is true only for an owner's unconfirmed stop on a live agent. Cleanup of a failed process is reflected by `holds_folder` until the release. Store a stable `HarnessChoice.id` for each machine and harness pair. Use that identifier in `removed_id`, including removed machines. The machine and harness pair stays unique. A description of a signed-out or failed harness is unselectable. Omitted model and effort select adapter defaults. The permission default is automatic review when omitted. The project lead's five permission levels map in order to `plan`, `default`, `acceptEdits`, `auto` and `bypassPermissions`. Permission requests become fixed refusal notes with masked subject. They do not become interactive requests.

Agents writes the recorded failure and note kinds. The Website renders fixed text. Use these exact sentences for history and cleanup. They are proposed visible copy.

| Watched value | Sentence |
|---|---|
| `AgentFailureReason.HISTORY_RESTORED` | The machine's history was restored before the start could be confirmed. |
| `AgentFailureReason.PROCESS_NOT_REPORTED` | The machine no longer reports this agent running. |
| `ThreadNoteKind.HISTORY_RESTORED` | The machine's history was restored. This message may not have reached the agent. |
| `ThreadNoteKind.CANCELLATION_UNCONFIRMED` | The machine's history was restored before cancellation could be confirmed. |
| `ThreadNoteKind.AGENT_FAILED` | The agent failed before this turn could finish. |
| `ThreadNoteKind.AGENT_STOPPED` | The agent stopped. Some output may be missing. |
| `ThreadNoteKind.OUTPUT_MISSING` | Some output of the agent is missing here. |

A matching `AgentStartFailed` ends a starting lead with the same-named website reason and `before_start=true`. For `AgentEnded`, an owner stop produces stopped. Otherwise, use the same-named failure reason, with an unrequested STOPPED mapped to PROCESS_ENDED. `before_start` is true until a start was applied. Cleanup after finality changes the hold and stop intent only. A matching active `TurnEnded` moves the lead to idle and clears the active turn. FINISHED adds no note. CANCELLED, REFUSED, NO_USAGE_LEFT and SIGNED_OUT use their same-named notes. FAILED uses TURN_FAILED. A stale turn end leaves the current state intact.

**Thread records.** Give each item a server number within its thread. Give it a turn and the server time it began. The initial snapshot contains the newest chronological suffix that fits both 500 items and 2,097,152 bytes of stored text, tool titles and note subjects. Return the suffix in ascending item order. Fixed note labels are rendered from their kind and do not consume that text allowance. Stop before the next older item would exceed either limit, and set `has_older_items` exactly when any earlier item was skipped. The snapshot's `thread_revision` comes from the same read as the items and feed high-water. Each later `saved` carries a complete current item and the delivery revision of the ordered change it represents. Use a per-call snapshot closure inside `watch.Source.Snapshot` to capture empty or nonempty items, cut and revision in the Store snapshot. Its paired sender combines the captured values with the shared watch position. The Agents thread mutator writes topic `agent_thread`, scope equal to the agent identifier, and key `<item-number>/<thread-revision>` in positive decimal. The Agents watch loader reads that key. Publish the Agent state barrier in the same write that publishes the terminal note or last applicable thread change. (architect-r1 6) Read the item by number. Stamp the delivered copy with the feed key's revision even when rereading the item finds newer text. The snapshot can keep each item's last stored revision. Every persisted item change increases the thread's revision. Coalescing may advance the delivery revision only through a contiguous run of delivered changes for that item. It may never skip the intervening change of another item. The website applies the lead state when the observed thread revision reaches `Agent.thread_revision`. Neither feed position nor item number is a substitute for that revision. A resumed watch replaces its prior window. The shared shape retains `removed_id`. Sprint 5 sends no individual item removals.

**Item 4. Projects and repository creation**

This medium-complexity item follows item 3 for `PermissionLevel` and can run beside item 2. It owns `contract/contracts` and covers foundation D1, D5, R2–R8 and C3. Its checks feed A1, A10–A12, A17, A19, A21 and A22.

Change `src/contracts/proto/lgtm/v1/projects.proto`, `src/contracts/projects_test.go` and `src/contracts/testdata/golden/projects.txt`. Generate `src/contracts/gen/go/lgtm/v1/projects.pb.go`, `src/contracts/gen/go/lgtm/v1/lgtmv1connect/projects.connect.go` and `src/contracts/gen/lgtm/v1/projects_pb.{js,d.ts}`. Keep the existing methods, message tags and method declaration order. Extend the exact counts in `TestProjectsMatchItsDescription` from ten to eighteen top-level messages and from three to six methods. Add the three calls and their records according to the names table. The reply for `CreateRepository` contains both the full repository and a copy of its specific attached folder, mirroring `AddRepositoryResponse`.

Write `TestSprintFiveProjectService`, `TestSprintFiveProjectIdentities` and `TestSprintFiveProjectRules` first in `projects_test.go`. Extend the descriptor golden with exact types, tags and method streaming forms. Use a missing descriptor or absent comment as the initial red assertion. Round-trip a project with a selected folder, lead and optional branch. Join it through `repository_id`, `folder_id`, and `lead_agent_id` against sample watch data, including retained identities after removal of a machine. Check that a created folder inside the create reply shares the identity in the repository payload. Pin request keys, operation replay, release evidence, wait clocks and refusal comments. Keep Sprint 4 assertions and add independent assertions for the new comments.

This item is risky because the project, lead, folder reservation and command must agree on order and identity. Remove the reply's lead identity, drop the operation reuse requirement, or omit the atomic reserve-and-enqueue rule, independently. The relevant identity or rule assertion must fail.

**Projects.** A create stores project, lead, goal item, reservation, and stored start command in one write under the machine lock. Use the first six whitespace-delimited words of the goal, joined with one space, capped at 128 bytes at a complete character. Keep the goal itself exact. The website represents its stage as Define and its result as Not written. `Project.branch` is set when a valid `AgentStarted` reports the checked-out branch. It is absent until reported or when detached. The project keeps its original identity, machine, folder and repository references after machine removal. The live folder can go away and the project still resolves to its repository and lead. If the machine and repository each exist, select their saved folder with the lowest folder identifier in ascending byte order under the machine lock. Reserve exactly that folder, or refuse if it is absent, unusable or held. The picker names the machine and repository pair. It does not choose a second folder if the first is unavailable. A receipt replay returns the first identities. (architect-r1 2) (logic-r1 2) The database stores the reservation with that folder. The lead uses the resolved path straight from the stored selection and supplies the saved first commit to the runner. Enforce the reported machine capacity, with the runner configuration's absolute maximum of 64. A machine at its capacity refuses a new lead. In the website count, include each agent on the machine unless its state is final and `holds_folder` is false.

`CreateRepository` uses the existing durable folder operation pattern with `MakeRepository` instead of a look. The operation and command are saved together. The server's receipt reserves the caller key and points to that operation. The call waits at most 25 seconds outside the transaction. Retries find the original operation before live availability checks. Creation uses only local operations and refuses an existing entry. Store matching facts and publish the changes in one write, even after the caller leaves.

**Projects and Agents write boundary.** Projects defines `AgentLifecycle` for its call sites. Agents implements `CountHeldLeads`, `CreateLead` and `BindLeadStart`. Projects allocates the lead identifier and writes the project, then asks Agents to write the starting lead and goal as thread item 1. Projects stores the command and binds its identifier to the lead before commit. Agents defines `ProjectLifecycle` for `RecordLeadBranch` and `ReleaseLeadFolder`. Projects implements them. Agent reports call those methods after correlation in the same machine-locked write. Agents owns state and active turn. Projects owns the selected folder and its hold.

**Machine removal and watches.** Machines owns one removal write. Projects removes folders but keeps repositories referenced by projects. Project machine and folder identifiers remain historical values even when the live rows are gone. Agents updates every affected lead and active turn in that write. Publish at most five feed references for this removal: the machine change and one global refresh reference for each affected topic `repositories`, `agents`, `harness_choices` and `agent_thread`. Projects writes its existing repository refresh key `refresh`. Agents writes `!refresh` for each affected agent topic. Their watches read it using `watch.Source.RefreshKey string`, which the shared Watch code checks on its own topic even when the watch has an agent scope. Return the existing `aborted` watch error, and replace the watch snapshot on reopen. The open thread receives the terminal note and its barrier from the replacement snapshot. (architect-r1 3)

**Website request sizes.** Use a 262,144-byte decoded request limit on each of `CreateProject` and `SendMessage`. Limit the goal or text to 32,768 decoded bytes. The largest binary CreateProject uses 32,772 + 76 + 34 + 262 + 2 = 33,146 bytes, and SendMessage uses 32,772 + 38 = 32,810. Allow six JSON bytes per text, harness or choice byte, 36 per canonical identifier, and 256 for field names, punctuation and the permission enum. Even an input one decoded byte over fits in 6 × (32,769 + 32 + 128 + 128) + 72 + 256 = 198,670 bytes for CreateProject and 6 × 32,769 + 36 + 256 = 196,906 for SendMessage. Check exact-size plain and escaped nonblank text through the protected browser JSON and binary handlers. One decoded byte over reaches validation and returns the fixed goal-or-message error. Keep existing read caps for the old folder calls. (logic-r1 1) (architect-r1 5) (critic-r1 4) (threat-r1 06)

**Website calls and refusals.** Use exactly one nonempty `Lgtm-Request-Key` following the store's text rules and 256-byte limit on `CreateRepository`, `CreateProject`, `SendMessage`, `CancelReply` and `StopAgent`. The request identity contains the caller, procedure and validated semantic request including presence of optional choices. A matching replay returns the stored reply or durable operation lookup before mutable preconditions. A conflicting reuse returns the existing error. `SendMessage` stores the user item and queued prompt atomically, and returns the turn number. `CancelReply` addresses the supplied turn. A known ended or superseded turn on a connected machine succeeds without a command. The exact active turn queues cancellation and returns an empty reply once the start has applied. The server sends no `CancelTurn` for a lead whose start has not applied. A starting lead’s saved goal gets the empty receipt with no new command. (seam 6) A well-formed unknown or future turn, including a thread item that never opened one, returns `not_found` with the turn sentence below. Apply this distinction when there is no active turn too. (threat-r1 09) A `StopAgent` can be accepted on an offline machine before finality, and its empty reply confirms the intent. An already pending owner stop creates no second stop intent. Procedure comments define the following proposed fixed sentences. They include no raw harness text. The browser keeps the input on a refusal.

| Condition | Connect code | Fixed sentence |
|---|---|---|
| The session is missing or ended. | `unauthenticated` | Sign in to continue. |
| The session ends during a watch. | `unauthenticated` | Sign in again to reopen this watch. |
| A watch falls behind the shared limit. | `aborted` | The watch fell behind and must be reopened. |
| A protected body is malformed. | `invalid_argument` | The request body is invalid. |
| The machine is offline for a fresh CreateRepository, CreateProject, SendMessage or CancelReply. | `unavailable` | The machine is not connected. |
| The machine is connected but checking held starts or awaiting unknown-start cleanup for CreateProject. | `unavailable` | The machine is checking its running agents. |
| A well-formed cancellation turn does not exist on the lead. | `not_found` | The turn was not found. |
| The saved path is no longer a folder. | `failed_precondition` | The path is not a folder. |
| The saved folder is no longer a Git repository. | `failed_precondition` | The folder is not a Git repository. |
| The folder does not match the selected repository. | `failed_precondition` | The folder does not belong to the selected repository. |
| A repository lacks a usable saved folder on the chosen machine. | `failed_precondition` | The repository has no usable folder on this machine. |
| The new repository folder cannot be read. | `failed_precondition` | The folder cannot be read. |
| The new repository path is unusable or could not be safely reported. | `failed_precondition` | The folder path cannot be used. |
| Git initialization failed. | `failed_precondition` | The machine could not initialize the repository. |
| The folder belongs to another repository. | `already_exists` | The folder is already saved for another repository. |
| The folder holds a lead. | `already_exists` | A lead already holds this folder. |
| The new repository name exists. | `already_exists` | That repository name already exists on the machine. |
| A name breaks the repository name rules. | `invalid_argument` | The repository name is invalid. |
| A typed folder path breaks its existing rules. | `invalid_argument` | The machine, repository, or folder path is invalid. |
| A goal or message is blank, contains a zero byte, or exceeds its byte limit. | `invalid_argument` | The goal or message is invalid. |
| An identifier, turn, or supplied choice value is malformed. | `invalid_argument` | The identifier, turn, or agent choice is invalid. |
| A harness is unsupported for the lead. | `failed_precondition` | This harness cannot start a lead yet. |
| The selected harness is unavailable or a selected model or effort is absent from a current usable description. | `failed_precondition` | The selected agent choice is not available on this machine. |
| The request key is invalid or missing. | `invalid_argument` | The request key is invalid. |
| The same caller's key names a different request. | `already_exists` | That request key was already used for a different request. |
| A turn is active when SendMessage arrives. | `failed_precondition` | The agent is already answering. |
| The agent is starting when SendMessage arrives. | `failed_precondition` | The agent is starting. |
| The agent is stopping when SendMessage arrives. | `failed_precondition` | The agent is stopping. |
| The agent is final for a new SendMessage or StopAgent. | `failed_precondition` | The agent has ended. |
| The machine reached its agent limit. | `resource_exhausted` | The machine has reached its agent limit. |
| The repository call timed out waiting and its operation remains open. | `deadline_exceeded` | The machine did not answer the folder request. |
| The repository command was expired or unsupported with no report. | `deadline_exceeded` | The machine did not take the folder command. |
| The creation operation ended without proof of success, refusal or non-delivery. | `deadline_exceeded` | The outcome of the folder request is unknown. |
| The machine was removed while the repository operation was open or unknown. | `not_found` | The machine was removed. |
| The machine, agent, project or repository is unknown. | `not_found` | Use The machine was not found. The agent was not found. The project was not found. Or The repository was not found. Match the named record. |

For a fresh action after authentication, validate its request and key first. Resolve its references and then check connectivity for a method that requires it. For SendMessage after connectivity, check final, stopping, starting and active-turn conditions in that order. For CreateProject after connectivity, check agent-inventory readiness, folder eligibility, reservation, capacity and the selected harness choices in that order. For CancelReply check connectivity before deciding whether the named turn is stale. Retain the Sprint 4 path and check order for existing folder methods. The server plan pins corresponding runtime mapping and cross-origin dispatch coverage.

**Item 5. Discovery and sample consumers**

This low-complexity item follows items 2–4 on the integrated contract candidate. It also needs the History website plan's final reservation boundary before starting its shared-file edits. It owns `contract/contracts`. It covers foundation D1, D11, R2, R5, R8, C1 and C3, the service discovery for A20 and A22, and additive projection for H11 and H12.

Change `src/contracts/proto/lgtm/v1/session.proto`, `src/contracts/service_discovery_test.go` and `src/contracts/README.md`. Generate `src/contracts/gen/go/lgtm/v1/session.pb.go`, `src/contracts/gen/go/lgtm/v1/lgtmv1connect/session.connect.go` and `src/contracts/gen/lgtm/v1/session_pb.{js,d.ts}`. Retain reproducible differences. The History website plan owns the field 19 retirement and its tests. Preserve that reservation and the existing watch behavior in the candidate. Website discovery stays at revision 1. (seam 11)

Write `TestSprintFiveServiceDiscovery` first in `service_discovery_test.go`. Require the source doc and readme to name the fully qualified service and use both services to enter the full real-agent mode. Pin field 6's shape and the additive website revision. Round-trip the full name list in a real response and the absent list in a sample response. Assert the new name agrees with the generated Connect service name and is case sensitive in the contract. The first red observation is the missing new service discovery rule. Retain the old ProjectService-only fixture and ignored-unknown rule.

Change the full discovery name in the source comment and require the discovery test to fail. Keep the existing scan and restart projection assertions green.

`GetServerResponse.services` remains repeated string at tag 6. A real Sprint 5 server that serves both capabilities lists `lgtm.v1.ProjectService` and `lgtm.v1.AgentService` by exact full name. The website enters the Sprint 5 real-agent data path when both are present and `sample` is false. A ProjectService-only real server keeps Sprint 4 behavior. Unknown entries are ignored. Absence of a recognized service preserves the existing discovery behavior. A sample response still selects sample mode. Both sample transports keep their current revision, service advertisements and sample behavior.

The Website plan adds an explicit assertion to each existing sample browser case on the actual GetServer result, captured from that transport without substituting a reply. Expect revision 1, `sample=true` and no `lgtm.v1.AgentService`, along with the existing operation assertions. (critic-r1 10)

**Design artifact.** The sections The contract for the website in Sprint 5 and The website in Sprint 5 describe the existing dialogs and views the new wire supports. The design records the five visible changes the owner approved on 2026-11-28. The Website plan owns any screen changes.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A project appears before its lead or a reply looks idle before the final text. | High | Keep stable join identities and separate the thread revision from the feed position. Test a cut snapshot and a coalesced saved item. Preserve the delivery revision across a reread that sees newer text. |
| A client retries into a different operation or confuses a pending stop with a command. | High | Use the store receipt and keep a stop intent through failed command attempts. |
| The generated contract changes sample startup or quietly omits a new service. | Medium | Require a clean generation, literal discovery and method descriptors, and the existing browser sample cases. |

**Verify.** Run `go test ./src/contracts -run 'Test(SprintFive|ThreadWindow|EveryWatch|ClientFailedRequests|GetServerServiceDiscovery)'`, `pnpm --filter @lgtm/frontend typecheck`, `pnpm --filter @lgtm/frontend build`, and `pnpm --filter @lgtm/mock-server typecheck`. Run `pnpm --filter @lgtm/frontend exec playwright test e2e/repository-discovery.spec.ts -g '(in-page sample|standalone mock) keeps sign-in, sample work and simulation'` and require both sample cases to pass. Use fresh browser contexts. In both cases assert actual discovery as specified in item 5. No physical device is needed for the contract. A22 needs the deployed stack and real agent.

**Rollout detail for steps 1 and 3.** Merge in item order where files overlap and run generation once more with both packages present. Use a clean candidate to run `pnpm --filter @lgtm/api check`, `go build ./...`, the Go gate from Workstream 1 and `node scripts/check-private.mjs`. Require exit 0 for each. Report any generated paths that differ from a clean rerun. The mutation proof and the contract build review use the exact reviewed candidate. The service remains unadvertised by the existing sample and mock. The runtime and browser behavior of new real agents are sprint checks. For History check H9, Link item 1 runs `TestRevisionThreeProofAndRunAdmission` against the item 2 contract. For H11, Website item 2 uses the failed-request and machine-status browser regressions against item 5. The joint revision 3 gate follows rollout step 4. Include the assembled Link item 7 proof and run `deploy/test/checks-s5.sh --cutover <candidate-commit>` against the exact private candidate before publication. (seam 11)

**Scope of the frozen tests.** Only the test writers replace superseded fixture assertions under the build loop. Item 1 owns the old freeze append probes. Item 2 owns the old link descriptor fixtures and comment coverage. Item 3 owns the shared watch test. Item 4 owns the ProjectService test and description. Item 5 owns the service discovery expectations after the History website build. Preserve unaffected assertions. Hash and freeze the new tests and their fixtures before giving the source files to a builder. The builder records the initial red observation, the passing commit and each mutation's failing assertion. A test writer can characterize an existing passing rule, but each item contains a new assertion that fails on the baseline. Separate worktrees can build independent items. Generate and review serially in a shared checkout because generation cleans the whole output tree.

**Post-build checks**

| Owners | Scenario and expected result |
|---|---|
| Server Link, Server Agents and Client Runner | Restore the server to before a live start. Lose a Welcome and replay an old inventory. No start is stored or offered until the new report applies, and the unknown checkout stays blocked until matching teardown. Repeat with a recorded live lead missing from inventory and with a retained late start and answer. The missing lead fails with its note, while ordered late output appears once without reviving a final lead. |
| Server Link, Projects, Agents and Client Runner | Reset while a retained start report precedes the awaited watermark, and raise a mark across an unrelated event for a done prompt on another healthy lead. Replay evidence first and keep both known outcomes. Repeat on a changed run, on a truly missing done start, and with two lost stop attempts and an ignored cancel. Expect the recorded run-change reason when it already applies. For a still-starting lead missing its report, compare the ordinary `OTHER` reason with the repair-cutoff `HISTORY_RESTORED` reason and retain both holds pending cleanup. (seam 6) A same-turn repeat restores `TurnEnded` or confirms teardown. No result alone frees a checkout. |
| Client Runner and Server Projects | Hold a child during startup failure, and stop another start after its refusal check but before spawn. Require no release until process-group exit and durable refusal. Replay a start after cleanup and observe no new process. Redirect one of two same-commit checkouts before launch and alias a running checkout. Require folder-changed refusal and one managed writer. Let an initially unborn checkout acquire its first commit under the lead, confirm release and start another lead there. |
| Server Projects and Website | Deliver a successful creation after unknown, before and after manual attachment. The original key returns the same identities, a later reservation survives, and a contradictory report records no folder. With a second saved checkout use the same selected folder and no fallback on a held reservation. |
| Server Agents and Website | Remove a machine with at least 254 repository memberships and multiple leads with active turns. One bounded commit completes, projects and their repository identities survive, and reopened watches include final leads and notes. Delay a thread watch across interleaved items and the state barrier. It must wait for the actual delivery revision, including with an empty snapshot. |
| Contract, Client Runner and Stack | For 16,383 ASCII bytes, a four-byte character and one ASCII byte, expect piece lengths 16,383 and 5 with offsets 0 and 16,383. For 32,767 ASCII bytes and the same suffix, expect lengths 16,384 and 16,383 at offsets 0 and 16,384 in one item, then 5 at offset zero in a new item. Split the character across a timer flush, replay exact bytes, stop with a full buffer and reject conflicting or oversized appends without replacing stored text. Exercise both transport caps independently. |
| Client Runner, Server Agents and Stack | Oversize modes, default efforts and a model's nested efforts separately. A valid signed-in prefix stays selectable with adapter defaults and only advertised explicit choices. A refusal or a fresh scan without the harness clears the previous selection. A18 uses Stack item 7, `TestSprintFiveHarnessChoices`. Accept the valid 32,768-byte encoded nested `HarnessDescription` including `cut` when its enclosing report is larger. Consume a decodable event with a 32,769-byte received description without applying choice changes. Keep the complete Event and outer link limit independent. (seam 5) |
| Server composition, Website and Stack | Send the largest plain and escaped valid text and one decoded byte over to each protected handler. Assert both actual sample discovery replies. Run fresh, expired and signed-out sessions and verify no post-sign-out watch data. Run the clean schema gate and then the paired cutover on their exact bases. |
| Client Runner and Stack | Describe a harness before starting a lead. Rotate planted secrets while its process still writes and reconnect during a split value. Check event buffers, persisted data, watches and diagnostics for absence of those values. Use fixed diagnostics. (threat-r1 07) |

**Names the other plans of Sprint 5 build against**

In this table, the number after a field name is its Protocol Buffers tag. Fields are singular unless marked repeated. Optional scalar fields have explicit presence and a present string is nonempty. A regular singular message retains presence in Protocol Buffers. Fields in a named oneof are alternatives. `Timestamp` means `google.protobuf.Timestamp`. An enum row gives the full prefix and every suffix with its value. A procedure row gives the service, procedure and request and response types. A server stream sends the named response type more than once as changes occur.

| Package and name | Added fields, enum values or procedure signature |
|---|---|
| `lgtm.link.v1.Command.action` | `start_agent=16 StartAgent`, `prompt=17 Prompt`, `cancel_turn=18 CancelTurn`, `stop_agent=19 StopAgent`, `describe_harness=20 DescribeHarness`, `make_repository=21 MakeRepository`. |
| `lgtm.link.v1.Event.report` | `agent_started=16 AgentStarted`, `agent_start_failed=17 AgentStartFailed`, `thread_output=18 ThreadOutput`, `turn_ended=19 TurnEnded`, `agent_ended=20 AgentEnded`, `harness_described=21 HarnessDescribed`, `repository_made=22 RepositoryMade`, `agent_starts=23 AgentStarts`. |
| `lgtm.link.v1.AgentStarts` and `lgtm.link.v1.HeldAgentStart` | `starts=1 repeated HeldAgentStart`, maximum 64. Entry fields are `agent_id=1 string`, `start_id=2 string`, `run_id=3 string`, `process_alive=4 bool`. Client Runner writes. Server Link validates and Server Agents reconciles. |
| `lgtm.link.v1.StartAgent` | `agent_id=1 string`, `harness=2 string`, `resolved_path=3 string`, `first_commit=4 optional string`, `permission_level=5 PermissionLevel`, `model_id=6 optional string`, `effort_id=7 optional string`, `goal=8 string`. The containing `Command.id` is the start. |
| `lgtm.link.v1.Prompt` | `agent_id=1 string`, `start_id=2 string`, `turn=3 uint64`, `text=4 string`. |
| `lgtm.link.v1.CancelTurn` | `agent_id=1 string`, `start_id=2 string`, `turn=3 uint64`. |
| `lgtm.link.v1.StopAgent` | `agent_id=1 string`, `start_id=2 string`. |
| `lgtm.link.v1.DescribeHarness` | `harness=1 string`. |
| `lgtm.link.v1.Facts.repository_root` | `repository_root=7 optional string`. The Client writes the canonical safe configured root. Machines stores it and Projects reads it for creation. |
| `lgtm.link.v1.MakeRepository` | `operation_id=1 string`, `name=2 string`, `expected_root=3 string`. Projects writes the saved root. Client Folders reads it and checks it before creating. |
| `lgtm.link.v1.RepositoryMade` | `operation_id=1 string`, `command_id=2 string`. Oneof `result` contains `facts=3 FolderFacts` and `refusal=4 RepositoryRefusal`. |
| `lgtm.link.v1.RepositoryRefusal` | `REPOSITORY_REFUSAL_` + `UNSPECIFIED=0`, `NAME_EXISTS=1`, `PATH_NOT_USABLE=2`, `NOT_READABLE=3`, `INITIALIZATION_FAILED=4`. |
| `lgtm.link.v1.HarnessDescribed` | `command_id=1 string`, `harness=2 string`. Oneof `result` contains `description=3 HarnessDescription` and `failure=4 HarnessDescriptionFailure`. |
| `lgtm.link.v1.HarnessDescription` | `adapter_version=1 string`, `signed_in=2 bool`, `modes=3 repeated HarnessOption`, `default_model_efforts=4 repeated HarnessOption`, `models=5 repeated HarnessModel`, `cut=6 bool`. |
| `lgtm.link.v1.HarnessOption` | `id=1 string`, `label=2 string`. |
| `lgtm.link.v1.HarnessModel` | `id=1 string`, `label=2 string`, `efforts=3 repeated HarnessOption`. |
| `lgtm.link.v1.HarnessDescriptionFailure` | `HARNESS_DESCRIPTION_FAILURE_` + `UNSPECIFIED=0`, `ADAPTER_MISSING=1`, `SIGNED_OUT=2`, `OTHER=3`. |
| `lgtm.link.v1.AgentStarted` | `agent_id=1 string`, `start_id=2 string`, `run_id=3 string`, `session_id=4 string`, `checked_out_branch=5 optional string`, `model_id=6 optional string`, `effort_id=7 optional string`, `mode_id=8 optional string`. |
| `lgtm.link.v1.AgentStartFailed` | `agent_id=1 string`, `start_id=2 string`, `run_id=3 string`, `reason=4 AgentReportReason`, `first_commit=5 optional string`. Client Runner writes first-commit evidence. Server Agents validates and Server Projects applies it on release. |
| `lgtm.link.v1.ThreadOutput` | `agent_id=1 string`, `start_id=2 string`, `run_id=3 string`, `turn=4 uint64`, `item_id=5 string`, `kind=6 ThreadOutputKind`. Oneof `part` contains `text=7 OutputText`, `tool=8 OutputTool` and `note=9 OutputNote`. Each part must match its kind. |
| `lgtm.link.v1.OutputText` | `position=1 uint32`, `text=2 string`. |
| `lgtm.link.v1.OutputTool` | `title=1 string`, `revision=2 uint64`, `status=3 ToolStatus`. |
| `lgtm.link.v1.OutputNote` | `kind=1 OutputNoteKind`, `subject=2 optional string`. |
| `lgtm.link.v1.ThreadOutputKind` | `THREAD_OUTPUT_KIND_` + `UNSPECIFIED=0`, `AGENT=1`, `TOOLS=2`, `NOTE=3`. |
| `lgtm.link.v1.OutputNoteKind` | `OUTPUT_NOTE_KIND_` + `UNSPECIFIED=0`, `PERMISSION_REFUSED=1`. |
| `lgtm.link.v1.TurnEnded` | `agent_id=1 string`, `start_id=2 string`, `run_id=3 string`, `turn=4 uint64`, `outcome=5 TurnOutcome`. |
| `lgtm.link.v1.TurnOutcome` | `TURN_OUTCOME_` + `UNSPECIFIED=0`, `FINISHED=1`, `CANCELLED=2`, `REFUSED=3`, `NO_USAGE_LEFT=4`, `SIGNED_OUT=5`, `FAILED=6`. |
| `lgtm.link.v1.AgentEnded` | `agent_id=1 string`, `start_id=2 string`, `run_id=3 string`, `reason=4 AgentReportReason`, `first_commit=5 optional string`. Client Runner writes first-commit evidence. Server Agents validates and Server Projects applies it on release. |
| `lgtm.link.v1.AgentReportReason` | `AGENT_REPORT_REASON_` + `UNSPECIFIED=0`, `ADAPTER_MISSING=1`, `SIGNED_OUT=2`, `CHOICE_REFUSED=3`, `START_TIMED_OUT=4`, `FOLDER_MISSING=5`, `FOLDER_CHANGED=6`, `PROCESS_ENDED=7`, `CANCEL_IGNORED=8`, `CLIENT_RESTARTED=9`, `STOPPED=10`, `OTHER=11`. A start failure uses adapter missing, signed out, choice refused, start timed out, folder missing, folder changed, process ended or other. An end uses signed out, process ended, cancel ignored, client restarted, stopped or other. Server-only state reasons are separate. |
| `lgtm.link.v1.PermissionLevel` and `lgtm.v1.PermissionLevel` | In each package, `PERMISSION_LEVEL_` + `UNSPECIFIED=0`, `READ_ONLY=1`, `ASK_BEFORE_EVERY_CHANGE=2`, `EDIT_WITHOUT_ASKING=3`, `AUTOMATIC_REVIEW=4`, `FULL_ACCESS=5`. The server resolves a missing website choice before making the link command. |
| `lgtm.link.v1.ToolStatus` and `lgtm.v1.ToolStatus` | In each package, `TOOL_STATUS_` + `UNSPECIFIED=0`, `PENDING=1`, `IN_PROGRESS=2`, `COMPLETED=3`, `FAILED=4`. |
| `lgtm.v1.ProjectService.WatchProjects` | `WatchProjectsRequest` → server stream `WatchProjectsResponse`. |
| `lgtm.v1.ProjectService.CreateRepository` | `CreateRepositoryRequest` → `CreateRepositoryResponse`. |
| `lgtm.v1.ProjectService.CreateProject` | `CreateProjectRequest` → `CreateProjectResponse`. |
| `lgtm.v1.WatchProjectsRequest` | Empty message. |
| `lgtm.v1.WatchProjectsResponse` | Oneof `change` contains `all=1 ProjectList`, `saved=2 Project` and `removed_id=3 string`. `position=4 FeedPosition`. |
| `lgtm.v1.ProjectList` | `projects=1 repeated Project`. |
| `lgtm.v1.Project` | `id=1 string`, `repository_id=2 string`, `folder_id=3 string`, `client_id=4 string`, `lead_agent_id=5 string`, `name=6 string`, `goal=7 string`, `branch=8 optional string`. |
| `lgtm.v1.CreateRepositoryRequest` | `client_id=1 string`, `name=2 string`. |
| `lgtm.v1.CreateRepositoryResponse` | `repository=1 Repository`, `folder=2 RepositoryFolder`. |
| `lgtm.v1.CreateProjectRequest` | `client_id=1 string`, `repository_id=2 string`, `goal=3 string`, `harness=4 string`, `model_id=5 optional string`, `effort_id=6 optional string`, `permission_level=7 optional PermissionLevel`. An explicitly supplied unspecified level is invalid. |
| `lgtm.v1.CreateProjectResponse` | `project_id=1 string`, `lead_agent_id=2 string`. |
| `lgtm.v1.AgentService.WatchAgents` | `WatchAgentsRequest` → server stream `WatchAgentsResponse`. |
| `lgtm.v1.AgentService.WatchThread` | `WatchThreadRequest` → server stream `WatchThreadResponse`. |
| `lgtm.v1.AgentService.WatchHarnessChoices` | `WatchHarnessChoicesRequest` → server stream `WatchHarnessChoicesResponse`. |
| `lgtm.v1.AgentService.SendMessage` | `SendMessageRequest` → `SendMessageResponse`. |
| `lgtm.v1.AgentService.CancelReply` | `CancelReplyRequest` → `CancelReplyResponse`. |
| `lgtm.v1.AgentService.StopAgent` | `StopAgentRequest` → `StopAgentResponse`. |
| `lgtm.v1.WatchAgentsRequest` | Empty message. |
| `lgtm.v1.WatchAgentsResponse` | Oneof `change` contains `all=1 AgentList`, `saved=2 Agent` and `removed_id=3 string`. `position=4 FeedPosition`. |
| `lgtm.v1.AgentList` | `agents=1 repeated Agent`. |
| `lgtm.v1.Agent` | `id=1 string`, `project_id=2 string`, `client_id=3 string`, `role=4 AgentRole`, `name=5 string`, `harness=6 string`, `model_id=7 optional string`, `effort_id=8 optional string`, `permission_level=9 PermissionLevel`, `state=10 AgentState`, `active_turn=11 optional uint64`, `stopping=12 bool`, `failure=13 AgentFailure`, `thread_revision=14 uint64`, `started_at=15 Timestamp`, `last_output_at=16 Timestamp`, `holds_folder=17 bool`. |
| `lgtm.v1.AgentRole` | `AGENT_ROLE_` + `UNSPECIFIED=0`, `PROJECT_LEAD=1`. |
| `lgtm.v1.AgentState` | `AGENT_STATE_` + `UNSPECIFIED=0`, `STARTING=1`, `WORKING=2`, `IDLE=3`, `STOPPED=4`, `FAILED=5`. |
| `lgtm.v1.AgentFailure` | `reason=1 AgentFailureReason`, `before_start=2 bool`. |
| `lgtm.v1.AgentFailureReason` | `AGENT_FAILURE_REASON_` + `UNSPECIFIED=0`, `ADAPTER_MISSING=1`, `SIGNED_OUT=2`, `CHOICE_REFUSED=3`, `START_TIMED_OUT=4`, `START_NOT_DELIVERED=5`, `START_INTERRUPTED=6`, `FOLDER_MISSING=7`, `FOLDER_CHANGED=8`, `PROCESS_ENDED=9`, `CANCEL_IGNORED=10`, `CLIENT_RESTARTED=11`, `MACHINE_DID_NOT_ANSWER=12`, `MACHINE_REMOVED=13`, `OTHER=14`, `HISTORY_RESTORED=15`, `PROCESS_NOT_REPORTED=16`. Agents writes and Website reads the new reason, rendered as The machine no longer reports this agent running. |
| `lgtm.v1.WatchThreadRequest` | `agent_id=1 string`. |
| `lgtm.v1.WatchThreadResponse` | Oneof `change` contains `all=1 ThreadItemList`, `saved=2 ThreadItem` and `removed_id=3 string`. `position=4 FeedPosition`. |
| `lgtm.v1.ThreadItemList` | `items=1 repeated ThreadItem`, `thread_revision=2 uint64`, `has_older_items=3 bool`. |
| `lgtm.v1.ThreadItem` | `number=1 uint64`, `turn=2 uint64`, `began_at=3 Timestamp`, `kind=4 ThreadItemKind`, `thread_revision=5 uint64`. Oneof `content` contains `text=6 string`, `tool=7 ThreadTool` and `note=8 ThreadNote`. Both user and agent kinds use the text arm. |
| `lgtm.v1.ThreadTool` | `title=1 string`, `status=2 ToolStatus`. |
| `lgtm.v1.ThreadNote` | `kind=1 ThreadNoteKind`, `subject=2 optional string`. The refusal note can include its masked subject. |
| `lgtm.v1.ThreadItemKind` | `THREAD_ITEM_KIND_` + `UNSPECIFIED=0`, `USER=1`, `AGENT=2`, `TOOLS=3`, `NOTE=4`. |
| `lgtm.v1.ThreadNoteKind` | `THREAD_NOTE_KIND_` + `UNSPECIFIED=0`, `CANCELLED=1`, `REFUSED=2`, `NO_USAGE_LEFT=3`, `SIGNED_OUT=4`, `TURN_FAILED=5`, `PERMISSION_REFUSED=6`, `AGENT_STOPPED=7`, `MESSAGE_NOT_DELIVERED=8`, `CANCELLATION_NOT_DELIVERED=9`, `OUTPUT_MISSING=10`, `CLIENT_RESTARTED=11`, `HISTORY_RESTORED=12`, `CANCELLATION_UNCONFIRMED=13`, `AGENT_FAILED=14`. The stop note includes the possibility of missing output. An agent-failed note is used when a live turn ends with agent failure and has no more specific note. |
| `lgtm.v1.WatchHarnessChoicesRequest` | Empty message. |
| `lgtm.v1.WatchHarnessChoicesResponse` | Oneof `change` contains `all=1 HarnessChoiceList`, `saved=2 HarnessChoice` and `removed_id=3 string`. `position=4 FeedPosition`. |
| `lgtm.v1.HarnessChoiceList` | `choices=1 repeated HarnessChoice`. |
| `lgtm.v1.HarnessChoice` | `id=1 string`, `client_id=2 string`, `harness=3 string`. Oneof `result` contains `description=4 HarnessDescription` and `failure=5 HarnessDescriptionFailure`. |
| `lgtm.v1.HarnessDescription` | `adapter_version=1 string`, `signed_in=2 bool`, `modes=3 repeated HarnessOption`, `default_model_efforts=4 repeated HarnessOption`, `models=5 repeated HarnessModel`, `cut=6 bool`. |
| `lgtm.v1.HarnessOption` | `id=1 string`, `label=2 string`. |
| `lgtm.v1.HarnessModel` | `id=1 string`, `label=2 string`, `efforts=3 repeated HarnessOption`. |
| `lgtm.v1.HarnessDescriptionFailure` | `HARNESS_DESCRIPTION_FAILURE_` + `UNSPECIFIED=0`, `ADAPTER_MISSING=1`, `SIGNED_OUT=2`, `OTHER=3`. |
| `lgtm.v1.SendMessageRequest` | `agent_id=1 string`, `text=2 string`. |
| `lgtm.v1.SendMessageResponse` | `turn=1 uint64`. |
| `lgtm.v1.CancelReplyRequest` | `agent_id=1 string`, `turn=2 uint64`. |
| `lgtm.v1.CancelReplyResponse` | Empty message. |
| `lgtm.v1.StopAgentRequest` | `agent_id=1 string`. |
| `lgtm.v1.StopAgentResponse` | Empty message. |
| `lgtm.v1.GetServerResponse.services` | Existing tag 6 advertises new full service name `lgtm.v1.AgentService`, beside `lgtm.v1.ProjectService`. |
| `lgtm.v1.Client.failed_requests` | The History projection still carries scan and restart. The Server writes it and the Website reads it. |
| Local history effects | The Server writes the existing watched fields and reply. The Website reads them. The command-specific conditions are in the history table. |
| `link.Settlement.DeferForAgentStarts` | Boolean set by Link while settling affected commands during history repair. Agents and Projects record its deferred domain effect. |
| `link.PartHooks.AgentStartsApplied` | `func(context.Context, *store.Tx, string, *linkv1.AgentStarts) error`. Link calls it after accepting a fresh report with the machine identifier. Agents and Projects register callbacks for their writes. |
| `link.PartHooks.AllowAgentStart` and `link.ErrAgentStartsNotReady` | `func(context.Context, *store.Tx, string) (bool, error)`. Agents implements the unknown-start cleanup check. Link calls it with the machine identifier and returns the named readiness error to Projects if either gate is closed. |
| `projects.AgentLifecycle` | `CountHeldLeads(ctx context.Context, tx *store.Tx, machineID string) (uint32, error)`, `CreateLead(ctx context.Context, tx *store.Tx, lead *webv1.Agent, goal string) error`, `BindLeadStart(ctx context.Context, tx *store.Tx, agentID, startID string) error`. Projects defines and calls it. Agents implements it. The count includes every lead except a final one with its folder free. |
| `agents.ProjectLifecycle` | `RecordLeadBranch(ctx context.Context, tx *store.Tx, agentID string, branch *string) error`, `ReleaseLeadFolder(ctx context.Context, tx *store.Tx, agentID string, firstCommit *string) error`. Agents defines and calls it after correlation. Projects implements it. |
| `watch.Source.RefreshKey` | String set to `refresh` by Projects and `!refresh` by Agents. The shared Watch reads it. Project and agent removal writers use the global feed key described above. |
| Link revision and ledger outcome | `Hello.link_revision=3` and `Welcome.link_revision=3` as numeric field values. The existing `history_restored` server ledger code covers the new command kinds. No new link refusal or wire outcome code is added. |
| Link admission after lost Welcome | After a reset, when its Welcome is lost, the server carries the pending first-frame wait to the succeeding stream until it has received a qualifying client frame after that stream's Welcome. SetState retains its standing exception. (seam H8) |
| History settlement and ordinary done | An ordinary covered done start still lacking its report fails with `OTHER` and keeps the hold pending cleanup. Use `HISTORY_RESTORED` only for an unresolved repair cutoff. (seam 6) |
| Website action header and Connect codes | Existing `Lgtm-Request-Key` applies. The new calls use `unauthenticated`, `aborted`, `invalid_argument`, `unavailable`, `failed_precondition`, `already_exists`, `resource_exhausted`, `deadline_exceeded` and `not_found` under the conditions in the refusal table. |
| `src/contracts/testdata/link-v3-limits.json` | Pin `link_message_bytes=65536`, `command_event_bytes=49152`, `goal_message_bytes=32768`, `typed_path_bytes=4096`, `resolved_path_bytes=8192`, `remote_bytes=2048`, `thread_piece_bytes=16384`, `thread_item_bytes=32768`, `tool_title_bytes=512`, `note_bytes=1024`, `choice_label_bytes=128`, `choice_id_bytes=128`, `harness_description_bytes=32768`, `repository_name_bytes=128`, `harness_name_bytes=32`, `first_commit_bytes=128`, `session_id_bytes=256`, `branch_bytes=1024`, `adapter_version_bytes=128` and `unacked_events=32`, `held_agent_starts=64`, `create_project_read_bytes=262144` and `send_message_read_bytes=262144`. `harness_description_bytes=32768` measures the encoded nested `HarnessDescription`, including `cut`. `command_event_bytes=49152` measures the complete Command or Event. `link_message_bytes=65536` measures the outer link message, on the wire and after decompression. (seam 5) |

**Open design questions**

| Question | Disposition |
|---|---|
| Can the standalone adapter use the installed harness and sign-in under the client service? | The Client plan runs the Linux and macOS service-user preflight. Choice of packaging is outside the contract. |
| What if the missing buffer held an event a result waits for? | The history design answers link settlement. Workstream 1 states the necessary Sprint 5 domain effects of missing evidence. |
| Can the server identify a same-path replacement with an identical first commit before the runner opens it? | Persisting filesystem identity from initial inspection is outside Sprint 5. The runner checks the canonical path and commit and pins the opened directory through launch and teardown. The result requests a follow-up issue. |
| How is a running turn steered? | Sprint 6 designs steering. Sprint 5 keeps one active turn and separate prompt and cancellation commands. |
| Does the harness's sandbox apply under the Agent Client Protocol (ACP)? | The tools-secrets design handles the foundation question. Keep the current filter and the security-list item in this sprint. |

</details>

<details><summary><b>Traceability (gate 4)</b></summary>

The source universe is the foundation decision rows D1–D23, rules R1–R11 and checks C1–C13. It includes the Sprint 5 rules and sections assigned in the task, the Sprint 5 checks A1–A22, the History decisions and checks H1–H13, the two closing round-3 review lists, and the dated choices in [decisions.md](decisions.md). The foundation numbers follow the approved design order. Existing sprint release proofs belong to the runtime and stack plans.

| Source item | Workstream | Status |
|---|---|---|
| Foundation D1, D6–D8 and D19. Rules R1–R3 and R6–R10. C5–C11 and C12. | WS-1 | Define the new types and fences. Keep the prior proof, authentication, replay, retry and durable store semantics. Paired PostgreSQL proofs belong to the runtime and stack plans. |
| Foundation D3–D5 and D11. Rules R1–R5, R7, R8 and R10. C1–C4 and C12. | WS-2 | Comment the watch, receipts, authenticated handler preconditions and cases. Live database, sessions, cross-origin requests and deployed checks are dependent proofs. |
| Foundation D2, D9–D10, D12–D18, D20–D23, R11 and C13. | WS-1 and WS-2 | Go, copying credit and part boundaries apply. No copied code, vault, memory, session cookie, network, certificate, recovery relocation, or later product workflow change is needed here. The prior C13 check remains a stack check. |
| Sprint 5 revision, four identifiers, command outcomes and clocks, message budget, single filter, command and report tables, runner order, reservation and output. | WS-1 | Direct contract work in items 1–2. Runner guard, process checks and output flow are downstream. |
| Sprint 5 website contract, agent states, thread items, harness choices, permission levels, refusal and machine-removal rules. | WS-1 and WS-2 | Wire and scope in items 2–5. Agent process and server state transitions are dependent work. |
| Sprint 5 A1–A8. | WS-1 and WS-2 | Requests, ordered content, turn, stop and replay contracts. Client, Agents and Stack prove the interactions. |
| Sprint 5 A9–A12 and A19. | WS-1 and WS-2 | Confirmed release, finality, restart and capacity representation. Projects, Agents, Client and Stack prove real lifetimes. |
| Sprint 5 A13–A16. | WS-1 and WS-2 | Permission levels, fixed notes, filter and output budget. Client and Stack prove adapter and buffer behavior. Security list records later hardening. |
| Sprint 5 A17–A18. | WS-1 and WS-2 | Folder creation, operation replay and choice truncation. Client, Projects, Agents and Stack prove the results. |
| Sprint 5 A20–A22 and the five approved visible changes. | WS-1 and WS-2 | State-to-thread revision, removal and discovery. Website and Stack exercise the approved experience. |
| History decisions, H1–H4, H6–H10 and H13. | WS-1 | Preserve amended admission, staged outcome and ready-stream rules. Extend the settlement table without changing the Hello or Welcome layout. Replay proofs belong to the program plans. |
| History H5. | WS-1 | A staged result keeps its outcome. Apply each new command's missing-report handling. The existing folder look is unchanged. |
| History H11–H12. | WS-2 | The previous warning field retirement stays in its own plan. Preserve scan and restart. Use existing agent, thread and folder-operation records for the new local effects. |
| Round-3 logic review closing list. | WS-1 and WS-2 | Pin byte boundaries and thread stop surfaces. Hand off send-permit saturation, both replay forms, full-buffer stop, replacement snapshots, lost create reply, atomic rollback and the unborn main branch. |
| Round-3 fit review closing list. | WS-1 and WS-2 | Pin bytes and the older-items indicator. Hand off startup registration, service-user preflight, matching repository identities, late dialog replies, scroll on text growth and the real view inventory. |
| Decisions 1–33 and the Sprint 5 seam report. | WS-1 and WS-2 | The decision log covers each selected assumption and owner choice. Item 2 covers the nested byte cap, lost-Welcome wait and missing-start settlement. The rollout order covers the separate declarations and joint cutover. (seam 5) (seam H8) (seam 6) (seam 11) |

</details>

<details><summary><b>Guardrails triggered (gate 9)</b></summary>

| Repository rule | How the plan satisfies it |
|---|---|
| `AGENTS.md` places cross-part messages in `src/contracts/proto/`. | Both contract surfaces begin with Protocol Buffers. The existing Go and TypeScript generators produce the bindings. |
| `AGENTS.md` keeps old engine code as reference and credits any copied code. | The build works in Contract files and uses the repository's existing description, freeze and generation patterns. The plan calls for no third-party copying. |
| `AGENTS.md` uses a pull request to land finished work and records decisions without private details. | The assignment gives the orchestrator the landing. The plan uses repository-relative paths and dated decision sources. |
| Foundation R2–R8 and R10. | Contract review precedes dependent builds. The runtime uses the stored commands, authenticated calls, shared watch and real database proofs. |
| Foundation R9. | Agent text is data. The runner filters text at the client boundary and uses enums for failures. Later hardening is in the result. |
| Epic team boundaries and dependency rule. | Contract edits only its own files. No module additions are planned. Runtime changes and the shared pointer go to their owners. |
| Phase 4 build loop and the owner's staffing decision. | Tests are written first, then frozen. Separate seats build and review. Each item has a specific red assertion and mutation evidence. |

</details>

<details><summary><b>Execution sizing (gate 10)</b></summary>

| Unit | Work area | Scope | Complexity | Why this complexity | Attack pass | Depends on |
|---|---|---|---|---|---|---|
| 1 | contracts | `contract/contracts` | low | It adds documentary and scratch-repository cases to an existing freeze check. | No | None. |
| 2 | contracts | `contract/contracts` | medium | Existing envelope and fixture patterns cover a bounded set of new types and their atomic freeze. | Yes | 1. It can run beside 3 or 4 in separate checkouts. |
| 3 | contracts | `contract/contracts` | medium | A new service uses the existing watch pattern with focused snapshot metadata. | Yes | None. It can run beside 1 or 2 in separate checkouts. |
| 4 | contracts | `contract/contracts` | medium | Three calls extend a service using existing operation, retry and record patterns. | Yes | 3. It can run beside 2 in separate checkouts. |
| 5 | contracts | `contract/contracts` | low | It extends service discovery and checks generated consumers. | Yes | 2–4 and the History website field-reservation boundary. |

Load. One vendor supplies two planners, four plan reviewers, five test writers, five builders and one post-build reviewer, for seventeen seats. The cross-vendor rule is unmet by the owner's decision of 2026-11-26. The orchestrator checks allowance before dispatching the remaining eleven seats.

The `contract/contracts` scope passed its scope check during scouting. The orchestrator owns its continued validity when it dispatches workers.

</details>

<details><summary><b>Attack log (gate 7, tier M)</b></summary>

| Round | New findings | Outcome |
|---|---|---|
| 1 | 41 findings across four reviews. | [The findings register](attack/round-1-findings.md) records duplicate groups, dispositions and remaining verification. The orchestrator cleared the folded plan for seam alignment before the build. (seam 11) |

</details>
