---
topic: go-s5-contract
status: attack
tier: M
created: 2026-11-28
updated: 2026-11-28
epic: go-rewrite
---

# The contract for the first project lead

## Overview

Sprint 5 gives the website a real project lead. This plan defines what the website, server and machine can send each other before any of them starts building the feature. The contract lets the owner create a project, read a growing answer, send a follow-up message, cancel a reply, and stop the lead. It also lets the owner make an empty repository by name.

A machine can return with an older copy of its history while a lead still holds a folder. The server ends calls whose results are lost and keeps the folder held until the machine confirms it is safe to use. The owner still needs to choose where the website shows each new kind of lost request and whether it offers the action again.

The contract work ends when the new messages and service names are fixed, both sample modes still work, and the new link passes review against the previous freeze. The server, machine program and website then build against those names.

## Key decisions

A server and client built for Sprint 5 speak link revision 3. Both use the existing refusal when the other end speaks a different revision. The website keeps its own revision and learns whether it can show real agents from the list of services the server advertises.

The server records a lost command once. A folder stays held until the client confirms that the lead is gone or the machine is removed. An owner-requested stop stays in effect while the server waits for that confirmation.

The owner can choose where to show the five new kinds of failed requests and their fixed display text. The recommendation is to use the project, conversation, or repository dialog that knows the original request. Each recovery surface is proposed in the result.

Full log → [decisions.md](decisions.md)

## Workstreams

### Machines can run a lead and make a repository

The next link carries the request to start an agent, its messages and controls, its reports, and the request to make a repository. Reports identify the start and the process run that produced them. The contract tests pin their numbers and show how a long answer fits in bounded, ordered pieces.

### The website can follow a real project and its conversation

The website receives projects, agents, harness choices and conversation items from the server. An agent state carries the thread revision it needs, so the website can keep showing the lead as working until the final text arrives. Both sample transports still work from the same generated contract. The failing-command list gains kinds for the new owner actions.

## Rollout order

1. Review the plan and settle any owner choice that would change the wire. Complete the History team's existing build boundary before integrating this contract. The other Sprint 5 plans take their names from the cleared contract plan.
2. Prove that the freeze check accepts an append to the reviewed history. Build the link change with its generated files and append revision 3 in the same change. Review the candidate against amended revision 2.
3. Land the additive website schema and generated files with the link contract. Check the combined candidate, both sample transports and the unchanged link proof. Move the shared baseline only after the reviewed revision 3 contract lands.
4. Build and verify the two programs against the frozen contract. Move the client and server to revision 3 together for the Sprint 5 stack checks.

---
<!-- ⛔ implementation details and gate evidence below; owner overview is complete -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

**WS-1: Machines can run a lead and make a repository**

The link adds five agent commands, one repository command and seven reports. The server can identify the exact command or turn a report belongs to. The event limits let a client buffer output while the server is away.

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
| 2 | Add and freeze the link fields, record the new report and settlement rules, and generate the bindings. | `src/contracts/proto/lgtm/link/v1/commands.proto` at `Command.action`. `events.proto` at `Event.report`. `folders.proto` at `FolderSeen`. New `src/contracts/proto/lgtm/link/v1/agents.proto` follows `folders.proto`. `link.proto` at `Hello.link_revision`, `Welcome.link_revision` and `LinkService.Open`. `src/contracts/open_test.go` at `TestEveryLinkNameIsDescribed`. `src/contracts/envelopes_test.go` at `TestFolderWireBudgets` and `newMessage`. |

**Item 1. Freeze history check**

This low-complexity item has no prerequisite. It can run beside item 3 in a separate checkout. Its scope is `contract/contracts`. It implements foundation D1, R2 and the Sprint 5 revision procedure. It protects the history amendment and the baseline from H1–H13.

Change only `src/contracts/README.md` and `src/contracts/freeze_test.go` in this item. Read the comparator in `scripts/check-go.sh`. The comparator already accepts leading-comma appends and compares the historical lines by position, so its source needs no edit. Preserve the dated one-time amendment in both the instructions and the test.

Write the tests first. Extend `TestLinkFreezeAppendIsDocumented` to require amended revision 2 as the comparison base for revision 3 and a move after reviewed landing. It initially fails on the missing instruction. Extend `TestLinkFreezeAppendAgainstPriorBaseline` with an independent third revision in the scratch repository. A candidate passes against the amended second revision, with a leading comma on the third line of records. A trailing comma on revision 2, either earlier line moved or replaced, and the unamended baseline all fail. A reviewed revision 3 candidate passes against itself and a descendant passes against it. Editing revision 3 against that new base fails. Keep the existing missing-base and pre-freeze base cases in `TestFreezeCheckFailsClosed`. The script still refuses a missing base in a shallow repository. The append cases characterize the existing comparator and should pass before implementation.

This item is risky because line order protects the history. In the scratch repository, put the comma at the end of revision 2, move the revision 1 entry down one line, then corrupt revision 3 after rebasing the gate onto the reviewed revision 3 record, as three independent trials. Each must fail the history comparison. Removing the new baseline instruction must fail its written-rule assertion.

**Item 2. Link revision 3**

This medium-complexity item follows item 1. It can run beside items 3 and 4 in separate checkouts. It owns `contract/contracts` and covers foundation D1, D6–D8, D19, R2, R6–R10 and C7–C11. It supplies the contract portion of Sprint 5 A1–A19 and A21 and the command and event rules carried forward from H1–H10 and H13.

Change `src/contracts/proto/lgtm/link/v1/{link,commands,events,folders}.proto` and create `src/contracts/proto/lgtm/link/v1/agents.proto`. Change `src/contracts/README.md`, `src/contracts/testdata/link-frozen.json`, `src/contracts/open_test.go`, and `src/contracts/testdata/golden/{commands,events,folders}.txt`. Create `src/contracts/sprint_five_link_test.go`, `src/contracts/testdata/golden/link-agents.txt` and `src/contracts/testdata/link-v3-limits.json`. Keep `src/contracts/testdata/{link-codes,link-v2-limits}.json` in use for their earlier assertions. No module additions are needed.

Generate `src/contracts/gen/go/lgtm/link/v1/{agents,commands,events,folders,link}.pb.go` and `src/contracts/gen/go/lgtm/link/v1/linkv1connect/link.connect.go`. Generate `src/contracts/gen/lgtm/link/v1/{agents,commands,events,folders,link}_pb.{js,d.ts}`. Retain only actual reproducible generator differences. Update both link revision comments to use the existing exact phrase `speaks, which is 3.` Keep the package, service, methods, Hello and Welcome fields, signed proof strings, event number space, link error codes, standing exception and clock rules. Change the readme's two current link revision statements to 3 and add the agent and repository creation rows. The transition preserves the Sprint 4 legacy receipt and payload rules and adds no earlier-file reader.

**Tests written first.** The work item uses `newMessage`, `fixtureMessage`, `wireRoundTrip`, `wireBytes` and `matchDescription`. The test writer updates the existing fixture entries in place and freezes the new expectations before implementation. Links to the schema table below are the public names for this item.

| Test in `src/contracts/sprint_five_link_test.go` | First failure and assertions |
|---|---|
| `TestSprintFiveLinkSchema` | The new descriptors are absent. Compare all new agent descriptors with `link-agents.txt`. Look up each added arm through reflection before constructing its payload, and verify the arm's number, exact message, name and oneof membership against the table. Binary round-trip all thirteen arms and every `ThreadOutput.part` and `RepositoryMade.result` arm through the outer Open wrappers. Raw field encodings detect tag drift. Verify explicit omission for first commit, model and effort. Keep `TestEveryLinkNameIsDescribed` and `TestEveryLinkRuleIsWritten` exhaustive for the fifth source. |
| `TestSprintFiveLinkBudgets` | At least one new descriptor or declared source limit is absent. Populate every action and report at its valid maxima, with the widest attempt or event number and a maximum valid timestamp. Test a description at 32,768 encoded bytes and an example one byte over. Check the largest valid success and refusal for `RepositoryMade`. Cover field values at the limit and one byte over, including a multibyte character at the text cut. Pin the deterministic description choice order and whole-payload size in the written rules. Measure the payload, inner envelope and complete Open message independently. Decode a valid event above 49,152 within the outer limit as a budget fixture. Runtime rejection, truncation and numbering are proven by the dependent tests. |
| `TestSprintFiveLinkRules` | The new declarations and comments that own these rules are absent. Check independent text assertions for each new command's expiry, completion evidence, reset outcome and staged-result repair. Check the producing run, start and turn fences, cleanup-report exception, folder release predicates, output chunk and item limits, UTF-8 boundaries, duplicate rule, and filter-before-offset order. Keep the existing amended admission and replay assertions green. |
| `TestLinkIsFrozenAtItsRevision` in `src/contracts/freeze_test.go` | The existing digest test characterizes revision 2 before the build. After the edit it must discover exactly the five link files and see their five digests in the new revision 3 entry. `TestSprintFiveLinkSchema` also asserts that the final record and both source revision declarations say 3, which is red on the prior contract. |

This item is risky because command settlement and report order affect durable work. Change the `TurnEnded` tag, remove the written requirement that `AgentStarted` is numbered before first output, or change the written rule to let a lost command free the folder. Run each independently and require the corresponding schema or text test to fail. Change one digest or one frozen source comment in a separate trial and require `TestLinkIsFrozenAtItsRevision` to fail.

**Report identity and evidence.** A run, an agent, a start, an operation and a command use 36-byte canonical version 7 universally unique identifiers (UUIDs). The start is the identifier of the stored `StartAgent`, including on later commands. The server derives machine identity from the authenticated stream. It checks the machine, record and start before any report can change an agent or its folder. It also checks the producer `run_id` against the recorded run for session output and turn-end reports. Events buffered during an older process retain that older producer identity when sent. `AgentStarted` binds the run while the agent is starting, and turn 1 is the goal. `AgentStartFailed` carries the producing run and is eligible for the matching starting agent or that start's final cleanup. An older run's `AgentEnded` can close its own start after normal replay. A new process can send `AgentEnded` with its own run for the same start as a cleanup confirmation after it has verified the old guard and process group are gone and made the durable refusal record. An `AgentEnded` for an unknown-to-the-runner agent after a stop uses this same confirmation rule. This exception permits only the end and cleanup effects. It never associates output with that run or revives a final agent.

For all new link arms, an absent required field, unknown or zero enum for a required choice, malformed identifier, or invalid part is validated under the existing command and next-event rules. A turn is the positive item number of the user message that opened it, at most 2^63 − 1. A runner's `item_id` is a canonical version 7 UUID with stable value for the life of its item. The server assigns each item its own positive increasing thread number in the same range. For the first output of a turn, require that the corresponding start and turn are already recorded. A valid late output tied to that start, its producer run and a recorded turn is persisted for a final agent without changing its state. A `TurnEnded` or a command's state callback affects only its matching current state and active turn. Already applied facts and finality win when outcomes settle later. A final agent can free its folder on a matching `AgentEnded` or `AgentStartFailed` cleanup confirmation. Machine removal releases the folder and preserves the project, its lead and its thread. The lead stays charged against capacity until final and free.

**Command clocks and expected results.** Use the existing offer window of 23 hours past expiry, receipt horizon of 24 hours, hourly sweep at 24 hours and first-result watermark. A decline alone is no confirmation of absence. Use a 30-second Agents sweep and an eight-minute start deadline. After requesting cancellation the runner allows ten seconds before ending the guard and sending the end confirmation with the cancel-ignored reason. `StartAgent` expires after five minutes and is done when the goal is written and `AgentStarted` is buffered. Its failure normally has `AgentStartFailed` buffered first. A start checks the resolved folder and the first commit again. Compare absent to absent for an unborn repository. A prompt and cancellation expire after two minutes. A prompt is done when written, or when a partial write has caused confirmed process teardown and `AgentEnded` is buffered. A cancellation is done once requested, once the unwritten prompt is withheld, or when the named turn has already ended. Completion of a turn comes from `TurnEnded`, with a stable note for each outcome other than finished. The resulting state is idle until separate evidence ends the agent. `StopAgent` expires after two minutes and is done after the client durably refuses future starts of that lead, confirms its process is gone, and buffers `AgentEnded`. A stop repeats while confirmation is absent. `DescribeHarness` expires after five minutes and is done when `HarnessDescribed` is buffered. Each applied description must answer the newest command for that machine and harness. A reason replaces old choices when it comes from that newest command. All other outcomes leave the description as it was. `MakeRepository` expires after 20 seconds and is done when a success or fixed refusal is buffered. Failed without a report means the client could not return a report.

Normal outcomes follow the rows under Commands of Sprint 5 in the design. For a missing active start report, failed means other, expired or unsupported means start not delivered, and interrupted means start interrupted. Keep the eight-minute failure and asked stop for a timed-out start. An active prompt that failed, expired or was unsupported leaves the lead idle with `THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED`. A timed-out prompt fails it with machine did not answer and asks for a stop. An interrupted prompt or cancellation leaves the run-change callback in charge. A cancellation that failed, expired, was unsupported or timed out leaves a same-turn note and leaves the turn active. A stop outcome cannot establish that the process is gone. Folder operation outcomes retain the Sprint 4 table with the MakeRepository uncertainty and late-report rule below.

**History reconciliation of the new commands.** The history-recovery callback uses the machine's admitting write and lock. A durable decision to hand over any attempt survives a later preparation. In a reset, settle a handed-over command without a result as `history_restored` only once. Keep SetState under its current rules and send untouched work in order after readiness and the first post-Welcome frame. The same historical command identifier is never offered again. A known waiting result retains its own outcome as the mark advances or a reset discards the missing past. A late result cannot change the finished ledger row. A stopped agent remains stopped on removal. Other agents on the machine show machine removed, with their prior thread preserved. `history_restored` is a server ledger value and adds no `CommandOutcome` value.

| Command | What the server does on `history_restored` | Agent, turn, folder and project | Person request |
|---|---|---|---|
| `StartAgent` | Fail a matching agent still starting with `AGENT_FAILURE_REASON_HISTORY_RESTORED`, before start. Ask for cleanup with a new stop command. If an applied start already proved the session exists and its initial turn is still active on the same run, treat the unreconciled turn as a failure after start and ask for cleanup. If the turn already ended, keep the applied state. A run-change callback owns an older run. | Keep the goal. Close an unresolved initial turn with `THREAD_NOTE_KIND_HISTORY_RESTORED` when the start is failed. Clear any active turn for that failure. Keep the project and the reservation until confirmation or removal. Terminal agents stay final. | Yes, from `CreateProject`. |
| `Prompt` | Fail a matching still-active turn's agent with `AGENT_FAILURE_REASON_HISTORY_RESTORED`, after start. Ask for cleanup with a new stop command. | Keep the user item and all applied output. End the unresolved turn with `THREAD_NOTE_KIND_HISTORY_RESTORED` and clear the active turn. Keep the reservation and project. An ended or superseded turn receives no state change. | Yes, from `SendMessage`. |
| `CancelTurn` | Add `THREAD_NOTE_KIND_CANCELLATION_UNCONFIRMED` once if the named turn is still active. | Leave that turn active and leave the agent, reservation and project in place. A settled or superseded turn is untouched. | Yes, from `CancelReply` that stored a command. |
| `StopAgent` | Keep the pending cleanup or owner stop. Issue a fresh command through the usual connected sweep or admission path when no stop is pending and confirmation is still missing. | Preserve existing state, active turn if any, stop attribution, reservation and project until ordinary reports or removal change them. | The first command stored for the owner's outstanding stop intent is eligible once, even if it was queued upon reconnection. A cleanup or automated repeat is ineligible. |
| `MakeRepository` | With no applied report, settle the open operation as outcome unknown and return `deadline_exceeded` with the fixed sentence below. Keep the original command terminal. | Keep any previously saved repository and folder. Create no new row on the outcome alone. There is no agent, turn, reservation or project change. A later eligible matching report can resolve the uncertain operation. | Yes, from `CreateRepository`. |
| `DescribeHarness` | Keep the description until a valid report answers the newest description command. | No change to an agent, turn, folder reservation or project. | No. The scan and this follow-up are different commands. |

For a staged result whose awaited reports become unreachable, apply normal outcome rows with the evidence present. If a staged done start has no start report and the agent is still starting, use the same missing-start failure, note and cleanup as above. If a staged done start, prompt or cancellation covers a missing suffix and its matching turn remains active on the same run, fail that unresolved turn with the history-restored reason and note, and ask for cleanup. The ledger keeps done. The missing suffix may have held the turn-end report. On a new run the run-change callback fails an older live agent with client restarted and asks for cleanup. An already ended or superseded turn stays settled. A staged stop result without `AgentEnded` leaves the stop pending. A repository command with lost report returns unknown when its recorded outcome would have depended on that report or allowed creation. The genuine declines, refusal and machine-removal mappings still apply when their own conditions are known. The server-behind mark advance likewise keeps the ledger outcome and never invents report evidence. A look from Sprint 4 keeps its own missing-report rule.

A late `RepositoryMade` resolves an open operation or one previously settled as unknown after interruption, timeout or history loss. It must be a new eligible numbered report of the authenticated machine, match operation and command, and satisfy the ordinary facts or refusal validation. It never reopens a resolved or removed operation or changes the ledger outcome. It stores the repository and folder at most once. An admitted request-key retry reads the original durable operation, and can see its completed result after that late report. A fresh create of an already existing name is still refused. The dialog can recover the existing folder through the Add repository flow.

**Byte budgets and ordered output.** Use the Unicode Transformation Format in eight-bit units (UTF-8) and the existing no-zero-byte rule. All limits count bytes. The body of the outer Protocol Buffers message fits 65,536 bytes on the wire and after decompression. It excludes transport framing. The complete inner Command or Event fits 49,152 encoded bytes. A maximum-size inner envelope needs four more bytes for its outer Open field, for 49,156 uncompressed. Compression and transport still enforce the wire cap independently. The local checks run before command storage and before event numbering. For calculation, allow 128 bytes above each payload for either enclosing pair, including identifiers, the widest attempt or event number, timestamp and length tags. The following upper bounds allow both full envelopes within their limits.

| Payload | Largest fields and local rule | Payload ceiling |
|---|---|---|
| `StartAgent` | Two strings of 32,768 and 8,192 bytes for goal and resolved path. Bound the harness slug at 32 bytes, first commit at 128 bytes, and model and effort identifiers at 128 bytes each. Include the agent and permission level. | 42,000 bytes |
| `Prompt` | Agent and start identifiers, turn and text of 32,768 bytes. | 33,000 bytes |
| `CancelTurn` | Agent and start identifiers and turn. | 128 bytes |
| `StopAgent` | Agent and start identifiers. | 128 bytes |
| `DescribeHarness` | Harness slug of at most 32 bytes. Use `claude` in Sprint 5. | 64 bytes |
| `MakeRepository` | Operation identifier and name of 1–128 American Standard Code for Information Interchange (ASCII) bytes. Allow letters, digits, dots, dashes and underscores. Exclude the names `.` and `..`. | 256 bytes |
| `RepositoryMade` | Operation and command identifiers. Success uses existing FolderFacts, with a resolved path of at most 8,192 bytes, the validated name, both branch values of `main` and no origin or first commit in the new empty repository. The refusal arm is an enum. Existing later folder inspections use the general 2,048-byte sanitized origin rule. | 8,512 bytes |
| `HarnessDescribed` | Cap the entire encoded payload at 32,768 bytes, including its command, harness, result wrapper and cut flag. Bound the adapter version and each display label and choice identifier at 128 bytes each. | 32,768 bytes |
| `AgentStarted` | Three UUIDs, a session identifier of at most 256 bytes, optional branch up to 1,024 bytes, optional model, effort and mode identifiers at most 128 bytes each. | 2,048 bytes |
| `AgentStartFailed` | Three UUIDs and a fixed reason. | 128 bytes |
| `ThreadOutput` | Four UUIDs including item, one turn, one kind and one part. A text piece fits 16,384 bytes, a tool title 512 bytes and a note subject 1,024 bytes. Each text offset is at most 32,768 and each tool revision lies in 1 through 2^63 − 1. | 16,768 bytes |
| `TurnEnded` | Three UUIDs, a turn and a fixed outcome. | 160 bytes |
| `AgentEnded` | Three UUIDs and a fixed reason. | 128 bytes |

For the nested structures, one `HarnessOption` fits 264 bytes. A `HarnessModel` and a `HarnessDescription` each fit inside the 32,768-byte parent after their encoded tags and lengths are charged to the parent. An `OutputText` fits 16,400 bytes, an `OutputTool` fits 528 bytes and an `OutputNote` fits 1,032 bytes. Test these ceilings separately with the largest values that the parent allows. The reused `FolderFacts` success shape for repository creation fits 8,400 bytes.

Retain the website's refusal at 32,768 bytes for a goal or message and 4,096 for a typed folder path. Preserve the 8,192-byte resolved path limit. The creation client checks the proposed resolved path and safe name before creation. It reports path not usable when the folder's safe facts cannot fit. For a start, an unusable required identity or path produces the corresponding fixed failure before successful start. A missing reported session identifier produces a fixed start failure. Omit an unusable optional displayed choice identifier or optional branch, with a fixed local diagnostic. Never shorten identifiers. Trim a masked display label or note at a character boundary. The shortened tool title ends with one ellipsis whose bytes count against the limit.

Apply one streaming filter before logging and before buffering, including the client key and current connection token in all held forms and readable harness sign-in values. Keep the filter active across input pieces. Display text is masked. Withhold an unsafe key, or refuse the folder when a required name, path, branch or commit is unsafe. Strip origin credentials before deciding whether to withhold the origin. Keep harness standard error local. Use only fixed enum reasons. The server chooses failure sentences.

A runner batches filtered text for 300 milliseconds. Measure a text position in bytes after filtering. Cut at a character boundary so a piece stays at or below 16,384 bytes. Close each text item before another character would take it above 32,768 bytes and continue with a fresh item identifier and position zero. Ignore an equal slice entirely within stored text. For any other offset mismatch, keep stored text and add `THREAD_NOTE_KIND_OUTPUT_MISSING`. Increment a tool's revision for each update, and keep only the highest one on the server. Send every accepted piece before the end of its turn and every report before the end of its agent. Buffer each required event before recording the matching command result. Stop reading the harness while the durable buffer is full and limit pending memory to 65,536 bytes per agent. A stop ends the process even while sending is blocked. Drain every already accepted piece before buffering `AgentEnded`. The stop note records that output may be missing. Attach it to the active turn or to the last opened turn if the lead is idle. Use turn 1 if cleanup confirms a lead that stopped during its initial start. A process death before buffering is addressed by the client-restarted note.

Measure a candidate harness description with parent tags, length prefixes and `cut=true` included before appending entries. Include the usable modes and efforts of the default model first, then model choices in harness order with the default first when identified. Each model carries its own efforts. Keep the largest fitting prefix and set `cut` if size forced an omission. Within a bounded prefix, preserve source order and exclude invalid identifiers. Keep the description usable when signed in and trimmed. A failed description uses the refusal arm. A sign-in requirement with no choices uses `HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT`. A usable choices payload can also record `signed_in=false` when the adapter returns choices without a signed-in session.

**Allocation for later sprints.** Keep tags 14–15 and 22–23 of `Command.action` free after consuming 16–21. Keep tags 13–15 and 23 of `Event.report` free after consuming 16–22. Leave 24–31 in both envelopes free for Sprint 6 steering, resume and compaction, and 32–39 free for Sprint 7 permission request and reply work. Leave 40 onward open for later design. These are unassigned numbers and written allocation guidance. A Protocol Buffers `reserved` declaration would prevent the later use. Use new website methods for thread paging when it is built. The new message fields use their declared sequential tags and leave later tags free.

**Design artifact.** The linked design's sections Link revision 3, Commands of Sprint 5 and Events of Sprint 5 are the implementation brief. This work edits no screen.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A new result is replayed as fresh work or lets a second lead into an occupied folder. | High | Match the machine, start, run and turn. Settle once and keep the reservation through uncertainty. Require an independent matching cleanup confirmation. |
| A field-number or frozen-line change hides an incompatible shape. | High | Pin every added descriptor and old arm. Check the real frozen history against amended revision 2 and review the final five digests. |
| Output growth exhausts a frame or drops part of a character. | High | Filter first, split by character and measure each encoded envelope. Pin byte-boundary fixtures and hand off the backpressure proof. |

**Verify.** Run `go test ./src/contracts -run 'Test(LinkFreeze|FreezeCheck|SprintFiveLink|EveryLink|LinkIsFrozen|RevisionTwoLinkRules|ProofExamples|LinkCodes)'` and `go test ./src/contracts`. Require zero exits. Contract tests need the pinned generators, Git and Go. No physical device is needed. The dependent paired run needs a real PostgreSQL.

**Rollout detail for steps 2 and 3.** Read `LGTM_LINK_BASE` from `.foundry/go-rewrite/link-base.txt` and verify it resolves to the commit beginning `fd44b066` and is an ancestor of the candidate. Run `pnpm --filter @lgtm/api generate` before the freeze. Compute the Secure Hash Algorithm 256-bit (SHA-256) digests of `agents.proto`, `commands.proto`, `events.proto`, `folders.proto` and `link.proto` from their final bytes including comments. Append one object before the closing bracket in `src/contracts/testdata/link-frozen.json`, with its comma at the front of the new line. Preserve the lines for revisions 1 and 2 byte for byte and at the same line numbers. Require the record diff against the saved base to show exactly one inserted revision line and zero edits to the two prior entries. Run `deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$prior_base" bash scripts/check-go.sh` with the saved commit in `prior_base`. Expect exit 0 on the reviewed candidate. A fresh source rehash on revision 2 never substitutes for the append.

Use a clean committed candidate for `pnpm --filter @lgtm/api check` because that command reports any generated difference or untracked generated file. At landing keep the comparison against amended revision 2 and select the exact integrated commit that first contains the reviewed revision 3 sources and appended record. If integration changes the commit identifier, rerun on that integrated candidate. After review and a passing landing check, the orchestrator sets the pointer in `.foundry/go-rewrite/link-base.txt` to that full commit identifier and reruns the Go gate with the new base. Require exit 0 and Git ancestry. The Contract builder leaves the pointer to the orchestrator.

**WS-2: The website can follow a real project and its conversation**

Both collections and the selected thread use snapshot-and-change watches. The new calls return durable identities or an acknowledgement. The failure kinds remain additive to the machine record.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 3 | The agent service has three server-streaming methods and three unary actions. Thread snapshots can announce a cut, and whole-item updates carry a thread revision distinct from the feed position. | `TestSprintFiveAgentService`, `TestThreadWindowCarriesItsRevision` and `TestEveryWatchCallHasTheSharedShape`. |
| 4 | A project can join to its repository, folder and lead. Create replies retain the identities needed to join both watches. The request and refusal tables are pinned. | `TestSprintFiveProjectService`, `TestSprintFiveProjectIdentities` and `TestSprintFiveProjectRules`. |
| 5 | The new service is an opt-in service name. All new failure kinds retain their values and names in the snapshot and saved arms. The sample transports still have usable actions. | `TestSprintFiveServiceDiscovery`, `TestClientFailedRequestsAreAdditive`, `TestClientFailedRequestsKeepTheirWatchJSONNames`, and the two existing sample browser cases. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 3 | Add the agent service, the thread snapshot metadata and the watch checks. | New `src/contracts/proto/lgtm/v1/agents.proto` follows `projects.proto` at `WatchRepositoriesResponse` and `AddRepository`. `src/contracts/proto/lgtm/v1/common.proto` at the shared Watch comment. `src/contracts/watchshape_test.go` at `TestEveryWatchCallHasTheSharedShape`. |
| 4 | Extend Projects with project and repository creation and project updates. | `src/contracts/proto/lgtm/v1/projects.proto` at `ProjectService`, `RepositoryFolder` and `AddRepositoryResponse`. `src/contracts/projects_test.go` at `TestRepositoryReplyCanJoinItsWatchRecord` and `TestProjectRefusalRulesAreWritten`. |
| 5 | Document discovery, add the new failure kinds and run the generated consumer checks. | `src/contracts/proto/lgtm/v1/session.proto` at `GetServerResponse.services`, `clients.proto` at `WatchClients` and `FailedClientRequestKind`, and `src/contracts/service_discovery_test.go` at `TestGetServerServiceDiscoveryIsAdditive` and `TestClientFailedRequestsAreAdditive`. `src/contracts/package.json` at `exports` and `scripts.check`. |

**Item 3. Agents, the thread and harness choices**

This medium-complexity item has no implementation prerequisite and can run beside item 1 or 2 in separate checkouts. It owns `contract/contracts` and covers foundation D1, D8, R2, R4–R9 and C3. It supplies the agent website portion of A1–A6, A8, A13, A16, A18 and A20–A22.

Create `src/contracts/proto/lgtm/v1/agents.proto`, `src/contracts/sprint_five_agents_test.go` and `src/contracts/testdata/golden/web-agents.txt`. Change `src/contracts/proto/lgtm/v1/common.proto` and `src/contracts/watchshape_test.go`. Generate `src/contracts/gen/go/lgtm/v1/agents.pb.go`, `src/contracts/gen/go/lgtm/v1/lgtmv1connect/agents.connect.go` and `src/contracts/gen/lgtm/v1/agents_pb.{js,d.ts}`. Generate `src/contracts/gen/go/lgtm/v1/common.pb.go` and `src/contracts/gen/lgtm/v1/common_pb.{js,d.ts}` and retain any actual differences from the comment update. Keep the existing generator and package exports. No new contract package or dependency is needed. The website permission level in this file can be imported by `projects.proto`. This file imports `common.proto` and the standard timestamp only.

Write `TestSprintFiveAgentService` first. Compare the exact contract table with the frozen descriptor golden. Resolve each method by string so a missing service fails on the assertion. Inspect the generated service and full Connect paths. Round-trip each action and representative records in binary and Protocol Buffers JavaScript Object Notation (JSON). Include absent optional choices, both phases of failure, a final agent with its folder still held, and harness choice records for two machines with the same harness. Pin the shared authentication, watch and request-key requirements and the notes and refusal rules in the source comments.

Write `TestThreadWindowCarriesItsRevision` first. Assert `WatchThreadResponse` uses the four shared outer fields and `ThreadItemList` has exactly the fields in the table. Round-trip a snapshot with no entries and a nonzero thread revision, a truncated snapshot and successive whole-item updates for the same identifier. Check snapshot metadata against `ThreadItem.thread_revision`, which supplies the delivery revision for a saved item. In the rule test, require the revision of a saved update to follow its ordered feed change when a current-item reread is ahead of that change. Its feed position remains distinct and can skip numbers. The comments pin both inclusive window limits, suffix selection and state visibility. This test fails first at the absent thread descriptor. In `TestEveryWatchCallHasTheSharedShape`, allow supplemental list metadata only for `lgtm.v1.AgentService.WatchThread`. Require that its list wrapper still has exactly one repeated field of the saved item type, named `items` at tag 1. Check the exact two supplemental fields in `TestThreadWindowCarriesItsRevision`. All other snapshot wrappers keep the one-field requirement. Keep the map and preview exclusions as they are.

This item is risky because the state barrier depends on ordering. Change `ThreadItemList.has_older_items` to an outer field, change the saved revision tag, or change one watch to unary, independently. Each must fail the shape or details tests. The independent missing-procedure and comments assertions must fail if `WatchHarnessChoices` or the active-turn state fence is omitted.

**Agent and choice records.** Each watch requires a session throughout. A project lead is the only role. Agent identity and machine references are server records. Before the session reports its choices, the Agent fields reflect the request. The actual model, effort and optional mode come from the runner. The website receives the permission level, model and effort. The Agents part can keep the reported mode internally. The server sets `started_at` when it applies the start and `last_output_at` when it stores output. Failure has a reason and a before-start flag. The stopped composer handles a final failure after start. The live agent's active turn is absent outside its turn. Stopping is true only for an owner's unconfirmed stop on a live agent. Cleanup of a failed process is reflected by `holds_folder` until the release. Store a stable `HarnessChoice.id` for each machine and harness pair. Use that identifier in `removed_id`, including removed machines. The machine and harness pair stays unique. A description of a signed-out or failed harness is unselectable. Omitted model and effort select adapter defaults. The permission default is automatic review when omitted. The project lead's five permission levels map in order to `plan`, `default`, `acceptEdits`, `auto` and `bypassPermissions`. Permission requests become fixed refusal notes with masked subject. They do not become interactive requests.

**Thread records.** Give each item a server number within its thread. Give it a turn and the server time it began. The initial snapshot contains the newest chronological suffix that fits both 500 items and 2,097,152 bytes of stored text, tool titles and note subjects. Return the suffix in ascending item order. Fixed note labels are rendered from their kind and do not consume that text allowance. Stop before the next older item would exceed either limit, and set `has_older_items` exactly when any earlier item was skipped. The snapshot's `thread_revision` comes from the same read as the items and feed high-water. Each later `saved` carries a complete current item and the delivery revision of the ordered change it represents. Persist the thread revision with the item identity in the scoped change-feed key, such as `<item-number>/<thread-revision>`, when naming the change in the store write. Read the item by number. Stamp the delivered copy with the feed key's revision even when rereading the item finds newer text. The snapshot can keep each item's last stored revision. Every persisted item change increases the thread's revision. Coalescing may advance the delivery revision only through a contiguous run of delivered changes for that item. It may never skip the intervening change of another item. The website applies the lead state when the observed thread revision reaches `Agent.thread_revision`. Neither feed position nor item number is a substitute for that revision. A resumed watch replaces its prior window. The shape includes shared `removed_id`. No Sprint 5 path removes an individual item. If one is later removed, the identifier is the item's positive decimal number within the requested agent's thread.

**Item 4. Projects and repository creation**

This medium-complexity item follows item 3 for `PermissionLevel` and can run beside item 2. It owns `contract/contracts` and covers foundation D1, D5, R2–R8 and C3. Its checks feed A1, A10–A12, A17, A19, A21 and A22.

Change `src/contracts/proto/lgtm/v1/projects.proto`, `src/contracts/projects_test.go` and `src/contracts/testdata/golden/projects.txt`. Generate `src/contracts/gen/go/lgtm/v1/projects.pb.go`, `src/contracts/gen/go/lgtm/v1/lgtmv1connect/projects.connect.go` and `src/contracts/gen/lgtm/v1/projects_pb.{js,d.ts}`. Keep the existing methods, message tags and method declaration order. Extend the exact counts in `TestProjectsMatchItsDescription` from ten to eighteen top-level messages and from three to six methods. Add the three calls and their records according to the names table. The reply for `CreateRepository` contains both the full repository and a copy of its specific attached folder, mirroring `AddRepositoryResponse`.

Write `TestSprintFiveProjectService`, `TestSprintFiveProjectIdentities` and `TestSprintFiveProjectRules` first in `projects_test.go`. Extend the descriptor golden with exact types, tags and method streaming forms. Use a missing descriptor or absent comment as the initial red assertion. Round-trip a project with a selected folder, lead and optional branch. Join it through `repository_id`, `folder_id`, and `lead_agent_id` against sample watch data, including retained identities after removal of a machine. Check that a created folder inside the create reply shares the identity in the repository payload. Pin required request-key comments, original operation replay, no early release, wait clocks, and the fixed refusal mappings. Keep existing repository request-key, refusal and identity tests green. If the existing refusal test reads the complete service comment, preserve its Sprint 4 table and place new rules in method comments with an independent test for the new clauses.

This item is risky because the project, lead, folder reservation and command must agree on order and identity. Remove the reply's lead identity, drop the operation reuse requirement, or omit the atomic reserve-and-enqueue rule, independently. The relevant identity or rule assertion must fail.

**Projects.** A create stores project, lead, goal item, reservation, and stored start command in one write under the machine lock. The project name comes from the first words of the goal. The website represents its stage as Define and its result as Not written. `Project.branch` is set when a valid `AgentStarted` reports the checked-out branch. It is absent until reported or when detached. The project keeps its original identity, machine, folder and repository references after machine removal. The live folder can go away and the project still resolves to its repository and lead. The server looks up the unique saved folder for the selected machine and repository. An unknown pair or an absent live folder cannot start a lead. The database stores the reservation with that folder. The lead uses the resolved path straight from the stored selection and supplies the saved first commit to the runner. A machine at its capacity refuses a new lead. In the website count, include each agent on the machine unless its state is final and `holds_folder` is false.

`CreateRepository` uses the existing durable folder operation pattern with `MakeRepository` instead of a look. The operation and command are saved together. The server's receipt reserves the caller key and points to that operation. The call waits at most 25 seconds outside the transaction. Retries find the original operation before live availability checks. The client creates only a direct child of the configured repositories folder. An existing entry is a refusal. It initializes an empty Git repository with the unborn branch `main`. Creation uses local operations and supplies only the validated name field. A matching success report stores the repository and folder in the same write that publishes their changes. The same late-report and receipt rules given for `RepositoryMade` apply even if the caller has already left.

**Website calls and refusals.** Use exactly one nonempty `Lgtm-Request-Key` following the store's text rules and 256-byte limit on `CreateRepository`, `CreateProject`, `SendMessage`, `CancelReply` and `StopAgent`. The request identity contains the caller, procedure and validated semantic request including presence of optional choices. A matching replay returns the stored reply or durable operation lookup before mutable preconditions. A conflicting reuse returns the existing error. `SendMessage` stores the user item and queued prompt atomically, and returns the turn number. `CancelReply` addresses the supplied turn; a valid stale turn on a connected machine succeeds without a new command. A current cancellation can succeed through the asynchronous path. A `StopAgent` can be accepted on an offline machine before finality, and its empty reply confirms the intent. An already pending owner stop creates no second stop intent. Procedure comments define the following proposed fixed sentences. They include no raw harness text. The browser keeps the input on a refusal.

| Condition | Connect code | Fixed sentence |
|---|---|---|
| The session is missing or ended. | `unauthenticated` | Sign in to continue. |
| The session ends during a watch. | `unauthenticated` | Sign in again to reopen this watch. |
| A watch falls behind the shared limit. | `aborted` | The watch fell behind and must be reopened. |
| A protected body is malformed. | `invalid_argument` | The request body is invalid. |
| The machine is offline for a fresh CreateRepository, CreateProject, SendMessage or CancelReply. | `unavailable` | The machine is not connected. |
| An existing folder refusal applies. | `failed_precondition` | Use the existing ProjectService folder sentence for that condition. |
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
| The repository call timed out waiting or a done or failed command had no report outside recovery. | `deadline_exceeded` | The machine did not answer the folder request. |
| The repository command was expired or unsupported with no report. | `deadline_exceeded` | The machine did not take the folder command. |
| Creation ended with an unknown outcome, including applicable history recovery. | `deadline_exceeded` | The outcome of the folder request is unknown. |
| The machine was removed while the repository operation was open. | `not_found` | The machine was removed. |
| The machine, agent, project or repository is unknown. | `not_found` | Use The machine was not found. The agent was not found. The project was not found. Or The repository was not found. Match the named record. |

For a fresh action after authentication, validate its request and key first. Resolve its references and then check connectivity for a method that requires it. For SendMessage after connectivity, check final, stopping, starting and active-turn conditions in that order. For CreateProject after connectivity, check folder eligibility, reservation, capacity and the selected harness choices in that order. For CancelReply check connectivity before deciding whether the named turn is stale. Retain the Sprint 4 path and check order for existing folder methods. The server plan pins corresponding runtime mapping and cross-origin dispatch coverage.

**Item 5. Discovery and failed-request kinds**

This low-complexity item follows items 2–4 on the integrated contract candidate. It also needs the History website plan's final reservation boundary before starting its shared-file edits. It owns `contract/contracts`. It covers foundation D1, D11, R2, R5, R8, C1 and C3, the service discovery for A20 and A22, and additive projection for H11 and H12.

Change `src/contracts/proto/lgtm/v1/{session,clients}.proto`, `src/contracts/service_discovery_test.go` and `src/contracts/README.md`. Generate `src/contracts/gen/go/lgtm/v1/{session,clients}.pb.go`, `src/contracts/gen/go/lgtm/v1/lgtmv1connect/{session,clients}.connect.go` and `src/contracts/gen/lgtm/v1/{session,clients}_pb.{js,d.ts}`. Retain reproducible generator differences, including any edited method documentation. Read the client warning field boundary from the landed History work. The field 19 retirement and its assertions belong to that plan. The only new client schema declarations here are enum values. Existing tags 20 and 1–3 of the entry retain their shapes.

Write `TestSprintFiveServiceDiscovery` first in `service_discovery_test.go`. Require the source doc and readme to name the fully qualified service and use both services to enter the full real-agent mode. Pin field 6's shape and the additive website revision. Round-trip the full name list in a real response and the absent list in a sample response. Assert the new name agrees with the generated Connect service name and is case sensitive in the contract. The first red observation is the missing new service discovery rule. Retain the old ProjectService-only fixture and ignored-unknown rule.

Extend `TestClientFailedRequestsAreAdditive` and `TestClientFailedRequestsKeepTheirWatchJSONNames` first in the same file. Assert exact enumeration values 0–7, the shape of the unchanged entry, empty list defaults, and binary and JSON round trips of the new kinds through both watch arms. The old three-value enumeration fails on the missing kinds. Update independent expected text to pin the projection rules in `WatchClients` and `Client.failed_requests`, and verify the generated Connect method comments match the source. Apply these changes after the earlier field retirement so its test edits remain effective.

This item is risky because the order of ledger writes governs which failed requests are visible. As independent contract trials, change the tag of the new prompt failure kind or delete the full discovery name from the source comment. The kind or discovery test must fail. Reverse after-failure and before-failure supersession in the written comment and require the amended failed-requests rule test to fail.

`GetServerResponse.services` remains repeated string at tag 6. A real Sprint 5 server that serves both capabilities lists `lgtm.v1.ProjectService` and `lgtm.v1.AgentService` by exact full name. The website enters the Sprint 5 real-agent data path when both are present and `sample` is false. A ProjectService-only real server keeps Sprint 4 behavior. Unknown entries are ignored. Absence of a recognized service preserves the existing discovery behavior. A sample response still selects sample mode. Both sample transports keep their current revision, service advertisements and sample behavior.

The machine's list derives each eligible command from the ledger. Include only the person-requested commands in the history table that ended as `history_restored`. An earlier scan and restart retain their existing eligibility. Keep the failure time, kind and command identifier. The ten-minute lifetime and machine removal rules apply. For the new record-scoped actions, assume a later person-requested command on the same machine with the same kind and same logical target hides the older entry. The target is the machine and exact repository name for MakeRepository, the chosen repository for StartAgent, the lead for Prompt and StopAgent, and the lead and exact turn for CancelTurn. Server write order decides equal recorded times. An earlier pending command and automatic cleanup or repeat do not hide an entry. Its disappearance is published by `WatchClients`. For Prompt this supersession describes a new request to the same lead, and transfers no consent to repeat old text. The history design covers machine-scoped entries. The target-aware extension is an assumption for the new actions because the same machine can hold more than one lead or repository. The browser receives no original arguments or request keys on this watch. The owner decides bell placement and any repeat behavior.

**Design artifact.** The sections The contract for the website in Sprint 5 and The website in Sprint 5 describe the existing dialogs and views the new wire supports. The design records the five visible changes the owner approved on 2026-11-28. The Website plan owns any screen changes.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A project appears before its lead or a reply looks idle before the final text. | High | Keep stable join identities and separate the thread revision from the feed position. Test a cut snapshot and a coalesced saved item. Preserve the delivery revision across a reread that sees newer text. |
| A client retries into a different operation, or an automatic stop hides a failed owner request. | High | Use the store receipt, record origin and target in the existing ledger, and pin the lifetime and replay rules. |
| The generated contract changes sample startup or quietly omits a new service. | Medium | Require a clean generation, literal discovery and method descriptors, and the existing browser sample cases. |

**Verify.** Run `go test ./src/contracts -run 'Test(SprintFive|ThreadWindow|EveryWatch|ClientFailedRequests|GetServerServiceDiscovery)'`, `pnpm --filter @lgtm/frontend typecheck`, `pnpm --filter @lgtm/frontend build`, and `pnpm --filter @lgtm/mock-server typecheck`. Run `pnpm --filter @lgtm/frontend exec playwright test e2e/repository-discovery.spec.ts -g '(in-page sample|standalone mock) keeps sign-in, sample work and simulation'` and require both sample cases to pass. Use fresh browser contexts. Observe GetServer replies in the in-page transport and the real mock transport in those cases and require no AgentService advertisement. The existing cases establish sample behavior. A sample advertisement assertion may be added to the Website plan's browser tests if the existing interception cannot expose the response. No physical device is needed for the contract. A22 needs the deployed stack and real agent.

**Rollout detail for steps 1 and 3.** Merge in item order where files overlap and run generation once more with both packages present. Use a clean candidate to run `pnpm --filter @lgtm/api check`, `go build ./...`, the Go gate from Workstream 1 and `node scripts/check-private.mjs`. Require exit 0 for each. Report any generated paths that differ from a clean rerun. The mutation proof and the contract build review use the exact reviewed candidate. The service remains unadvertised by the existing sample and mock. The runtime and browser behavior of new real agents are sprint checks.

**Scope of the frozen tests.** Only the test writers replace superseded fixture assertions under the build loop. Item 1 owns the old freeze append probes. Item 2 owns the old link descriptor fixtures and comment coverage. Item 3 owns the shared watch test. Item 4 owns the ProjectService test and description. Item 5 owns the service discovery expectations after the History website build. Preserve unaffected assertions. Hash and freeze the new tests and their fixtures before giving the source files to a builder. The builder records the initial red observation, the passing commit and each mutation's failing assertion. A test writer can characterize an existing passing rule, but each item contains a new assertion that fails on the baseline. Separate worktrees can build independent items. Generate and review serially in a shared checkout because generation cleans the whole output tree.

**Names the other plans of Sprint 5 build against**

In this table, the number after a field name is its Protocol Buffers tag. Fields are singular unless marked repeated. Optional scalar fields have explicit presence and a present string is nonempty. A regular singular message retains presence in Protocol Buffers. Fields in a named oneof are alternatives. `Timestamp` means `google.protobuf.Timestamp`. An enum row gives the full prefix and every suffix with its value. A procedure row gives the service, procedure and request and response types. A server stream sends the named response type more than once as changes occur.

| Package and name | Added fields, enum values or procedure signature |
|---|---|
| `lgtm.link.v1.Command.action` | `start_agent=16 StartAgent`, `prompt=17 Prompt`, `cancel_turn=18 CancelTurn`, `stop_agent=19 StopAgent`, `describe_harness=20 DescribeHarness`, `make_repository=21 MakeRepository`. |
| `lgtm.link.v1.Event.report` | `agent_started=16 AgentStarted`, `agent_start_failed=17 AgentStartFailed`, `thread_output=18 ThreadOutput`, `turn_ended=19 TurnEnded`, `agent_ended=20 AgentEnded`, `harness_described=21 HarnessDescribed`, `repository_made=22 RepositoryMade`. |
| `lgtm.link.v1.StartAgent` | `agent_id=1 string`, `harness=2 string`, `resolved_path=3 string`, `first_commit=4 optional string`, `permission_level=5 PermissionLevel`, `model_id=6 optional string`, `effort_id=7 optional string`, `goal=8 string`. The containing `Command.id` is the start. |
| `lgtm.link.v1.Prompt` | `agent_id=1 string`, `start_id=2 string`, `turn=3 uint64`, `text=4 string`. |
| `lgtm.link.v1.CancelTurn` | `agent_id=1 string`, `start_id=2 string`, `turn=3 uint64`. |
| `lgtm.link.v1.StopAgent` | `agent_id=1 string`, `start_id=2 string`. |
| `lgtm.link.v1.DescribeHarness` | `harness=1 string`. |
| `lgtm.link.v1.MakeRepository` | `operation_id=1 string`, `name=2 string`. |
| `lgtm.link.v1.RepositoryMade` | `operation_id=1 string`, `command_id=2 string`. Oneof `result` contains `facts=3 FolderFacts` and `refusal=4 RepositoryRefusal`. |
| `lgtm.link.v1.RepositoryRefusal` | `REPOSITORY_REFUSAL_` + `UNSPECIFIED=0`, `NAME_EXISTS=1`, `PATH_NOT_USABLE=2`, `NOT_READABLE=3`, `INITIALIZATION_FAILED=4`. |
| `lgtm.link.v1.HarnessDescribed` | `command_id=1 string`, `harness=2 string`. Oneof `result` contains `description=3 HarnessDescription` and `failure=4 HarnessDescriptionFailure`. |
| `lgtm.link.v1.HarnessDescription` | `adapter_version=1 string`, `signed_in=2 bool`, `modes=3 repeated HarnessOption`, `default_model_efforts=4 repeated HarnessOption`, `models=5 repeated HarnessModel`, `cut=6 bool`. |
| `lgtm.link.v1.HarnessOption` | `id=1 string`, `label=2 string`. |
| `lgtm.link.v1.HarnessModel` | `id=1 string`, `label=2 string`, `efforts=3 repeated HarnessOption`. |
| `lgtm.link.v1.HarnessDescriptionFailure` | `HARNESS_DESCRIPTION_FAILURE_` + `UNSPECIFIED=0`, `ADAPTER_MISSING=1`, `SIGNED_OUT=2`, `OTHER=3`. |
| `lgtm.link.v1.AgentStarted` | `agent_id=1 string`, `start_id=2 string`, `run_id=3 string`, `session_id=4 string`, `checked_out_branch=5 optional string`, `model_id=6 optional string`, `effort_id=7 optional string`, `mode_id=8 optional string`. |
| `lgtm.link.v1.AgentStartFailed` | `agent_id=1 string`, `start_id=2 string`, `run_id=3 string`, `reason=4 AgentReportReason`. |
| `lgtm.link.v1.ThreadOutput` | `agent_id=1 string`, `start_id=2 string`, `run_id=3 string`, `turn=4 uint64`, `item_id=5 string`, `kind=6 ThreadOutputKind`. Oneof `part` contains `text=7 OutputText`, `tool=8 OutputTool` and `note=9 OutputNote`. Each part must match its kind. |
| `lgtm.link.v1.OutputText` | `position=1 uint32`, `text=2 string`. |
| `lgtm.link.v1.OutputTool` | `title=1 string`, `revision=2 uint64`, `status=3 ToolStatus`. |
| `lgtm.link.v1.OutputNote` | `kind=1 OutputNoteKind`, `subject=2 optional string`. |
| `lgtm.link.v1.ThreadOutputKind` | `THREAD_OUTPUT_KIND_` + `UNSPECIFIED=0`, `AGENT=1`, `TOOLS=2`, `NOTE=3`. |
| `lgtm.link.v1.OutputNoteKind` | `OUTPUT_NOTE_KIND_` + `UNSPECIFIED=0`, `PERMISSION_REFUSED=1`. |
| `lgtm.link.v1.TurnEnded` | `agent_id=1 string`, `start_id=2 string`, `run_id=3 string`, `turn=4 uint64`, `outcome=5 TurnOutcome`. |
| `lgtm.link.v1.TurnOutcome` | `TURN_OUTCOME_` + `UNSPECIFIED=0`, `FINISHED=1`, `CANCELLED=2`, `REFUSED=3`, `NO_USAGE_LEFT=4`, `SIGNED_OUT=5`, `FAILED=6`. |
| `lgtm.link.v1.AgentEnded` | `agent_id=1 string`, `start_id=2 string`, `run_id=3 string`, `reason=4 AgentReportReason`. |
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
| `lgtm.v1.AgentFailureReason` | `AGENT_FAILURE_REASON_` + `UNSPECIFIED=0`, `ADAPTER_MISSING=1`, `SIGNED_OUT=2`, `CHOICE_REFUSED=3`, `START_TIMED_OUT=4`, `START_NOT_DELIVERED=5`, `START_INTERRUPTED=6`, `FOLDER_MISSING=7`, `FOLDER_CHANGED=8`, `PROCESS_ENDED=9`, `CANCEL_IGNORED=10`, `CLIENT_RESTARTED=11`, `MACHINE_DID_NOT_ANSWER=12`, `MACHINE_REMOVED=13`, `OTHER=14`, `HISTORY_RESTORED=15`. |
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
| `lgtm.v1.FailedClientRequestKind` | Add `FAILED_CLIENT_REQUEST_KIND_START_AGENT=3`, `FAILED_CLIENT_REQUEST_KIND_PROMPT=4`, `FAILED_CLIENT_REQUEST_KIND_CANCEL_TURN=5`, `FAILED_CLIENT_REQUEST_KIND_STOP_AGENT=6`, `FAILED_CLIENT_REQUEST_KIND_MAKE_REPOSITORY=7`. |
| `lgtm.v1.Client.failed_requests` and `lgtm.v1.FailedClientRequest` | Existing tag 20 and entry tags `id=1`, `kind=2`, `failed_at=3` retain their shape. The projection accepts the new kinds. |
| Link revision and ledger outcome | `Hello.link_revision=3` and `Welcome.link_revision=3` as numeric field values. The existing `history_restored` server ledger code covers the new command kinds. No new link refusal or wire outcome code is added. |
| Website action header and Connect codes | Existing `Lgtm-Request-Key` applies. The new calls use `unauthenticated`, `aborted`, `invalid_argument`, `unavailable`, `failed_precondition`, `already_exists`, `resource_exhausted`, `deadline_exceeded` and `not_found` under the conditions in the refusal table. |
| `src/contracts/testdata/link-v3-limits.json` | Pin `link_message_bytes=65536`, `command_event_bytes=49152`, `goal_message_bytes=32768`, `typed_path_bytes=4096`, `resolved_path_bytes=8192`, `remote_bytes=2048`, `thread_piece_bytes=16384`, `thread_item_bytes=32768`, `tool_title_bytes=512`, `note_bytes=1024`, `choice_label_bytes=128`, `choice_id_bytes=128`, `harness_description_bytes=32768`, `repository_name_bytes=128`, `harness_name_bytes=32`, `first_commit_bytes=128`, `session_id_bytes=256`, `branch_bytes=1024`, `adapter_version_bytes=128` and `unacked_events=32`. |

**Open design questions**

| Question | Disposition |
|---|---|
| Can the standalone adapter use the installed harness and sign-in under the client service? | The Client plan runs the Linux and macOS service-user preflight. Choice of packaging is outside the contract. |
| What if the missing buffer held an event a result waits for? | The history design answers link settlement. Workstream 1 states the necessary Sprint 5 domain effects of missing evidence. |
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
| History H11–H12. | WS-2 | The previous warning field retirement stays in its own plan. Add failure kinds and keep the old scan and restart behavior. The result asks the owner to choose placement for the new kinds. |
| Round-3 logic review closing list. | WS-1 and WS-2 | Pin byte boundaries and thread stop surfaces. Hand off send-permit saturation, both replay forms, full-buffer stop, replacement snapshots, lost create reply, atomic rollback and the unborn main branch. |
| Round-3 fit review closing list. | WS-1 and WS-2 | Pin bytes and the older-items indicator. Hand off startup registration, service-user preflight, matching repository identities, late dialog replies, scroll on text growth and the real view inventory. |
| Decisions 1–16. | WS-1 and WS-2 | The decision log covers each selected assumption and owner choice. |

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
| 5 | contracts | `contract/contracts` | low | It extends two existing discovery and kind surfaces with stable numbers. | Yes | 2–4 and the History website field-reservation boundary. |

Load. The one vendor for this assignment accounts for one planner, one tier M plan-review round with four lens seats, five test writers, five builders and one combined post-build contract reviewer. That is sixteen seats before any further review or evaluation launch. The cross-vendor rule is unmet by the owner's decision of 2026-11-26. Separate test writers, builders and reviewers remain required. Current intake and remaining allowance are confirmed by the orchestrator before dispatch. If fewer than sixteen launches remain, stagger the two independent branches and roll later seats to the next allowance window. No other vendor is requested by this plan.

The `contract/contracts` scope passed its scope check during scouting. The orchestrator owns its continued validity when it dispatches workers.

</details>

<details><summary><b>Attack log (gate 7, tier M)</b></summary>

| Round | New findings | Outcome |
|---|---|---|
| 1 | Pending review. | The assignment gives the review and disposition to the orchestrator. The planner hands off at status `attack`. Review the exact plan snapshot before build or downstream plan authoring. |

</details>
