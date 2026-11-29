# Post-build review of item 8: the transcript renderer of a real lead

Task identifier: `postbuild-go-s5-web-agents-item-8`. Nonce: `869507`. Reviewer: Claude (claude-sonnet-5-5, high effort). The code is commit `e4fe2d0a` on `sprint-0`. The build is by a Codex worker and the frozen tests are by a Claude worker.

## Verdict

SHIP.

## Top finding

The code does what the plan's "Done when" row says, but the frozen tests accept an 80-pixel end tolerance, a missing size observer, a cancellation note placed after the first reply of its turn, a missing reset on a change of lead, and smooth scrolling, so five rules of the item are held by the code alone (post-item-8 1 to 3).

## What I ran

All runs used one scratch copy built from `git archive` of commit `e4fe2d0a` (frontend, contracts, mock-server, `design/mock`, the vendored `third_party` folders and the fonts). The copy used the checkout's installed dependencies.

| Command | Printed |
|---|---|
| `playwright test agent-transcript.spec.ts`, both widths | `6 passed (10.6s)`. |
| `tsc --noEmit` in `src/frontend` | No output, exit 0. |
| `playwright test` (whole frontend suite) | `12 failed`, `2 skipped`, `530 passed (6.7m)`. |

The 12 failures are not item 8. Four are the two cases of `agent-create.spec.ts` at lines 1348 and 1370, once per width, which the task names as red by design. The other eight are the four specs that start the standalone mock server (`failed-machine-requests.spec.ts:499`, `repository-discovery.spec.ts:259`, `repository-entry.spec.ts:271`, `repository-routes.spec.ts:451`), each once per width. The first of them prints `The standalone mock exited.` The builder's result reports the same cases green in the shared checkout, so I take this as a limit of my scratch copy, not of the item. The orchestrator should run these four specs on the host to be sure.

I could not run the paired suite, a real client, PostgreSQL, or the whole-tree gate in my sandbox. The orchestrator runs those on the host.

## Check 1: the places no reviewer read before the build

The plan has no `UNREVIEWED FIX` marker for item 8. Markers exist only for items 4 and 7. The one post-build scenario that belongs to item 8 is the last row of the plan's "Post-build checks". It is covered by the three frozen cases `lead follows growth at the end`, `restore effects stay with their action` and `real thread text has no application actions`. All three pass on both widths.

## Check 2: the code against the plan

The code matches the item's "Done when" row and its restore table.

- User and agent text, tool rows with their status, and notes are all rendered by one component, `LeadRows`, at `src/frontend/src/screens/mission.tsx:467`.
- The prompt note (`HISTORY_RESTORED`) is placed after the last user item of its turn, and the cancellation note (`CANCELLATION_UNCONFIRMED`) after the last agent or tool item of its turn, with the user item as the fallback (`placeLeadNotes`, line 415). A note whose turn has no visible target keeps its watched position.
- The deviation from the plan's anchor `Conversation` is explained in the builder's result, and I agree with it. `Conversation` (line 257) is untouched and still serves the sample workspace and the embedded engine.
- The older-items line is not built. The plan's copy table marks it as awaiting the owner, so this is correct.

## Check 3: the plan's mutations and my own

I restored `mission.tsx` after each trial. "Fails" means the named assertion failed on both widths.

| Mutation | Result |
|---|---|
| Plan: place restored notes on the newest turn. | Fails: `The prompt note sits beside its own earlier message, and the cancellation note on its reply.` |
| Plan: scroll on row count alone. | Fails: `A reader at the end follows the growth of the last item.` |
| Plan: turn reference-shaped text into a link. | Fails: `Agent text supplies no link.` |
| Plan: add a `Paste in terminal` button under code. | Fails: `Shell text offers no terminal action.` |
| Always follow, ignoring the reader's position. | Fails: `The reader keeps their position above the end.` |
| Render each note twice. | Fails on a strict-mode violation of the note text. |
| Hide the tool status. | Fails: `The tool row shows its new status.` |
| Show Errored as Completed. | Fails: `A failed tool reads differently from a completed one.` |
| Drop the masked refusal subject. | Fails: `The masked subject appears once, character for character.` |
| End tolerance of 80 pixels in place of 1 pixel. | **All six pass.** |
| Remove the `ResizeObserver`. | **All six pass.** |
| Place the cancellation note after the first reply of its turn. | **All six pass.** |
| Remove `key={lead.id}` from `LeadRows`. | **All six pass.** |
| Set `scroll-behavior: smooth` on the thread. | **All six pass.** |
| Show the speaker header on every agent row. | **All six pass.** |

A concrete wrong implementation that every test accepts is therefore the one that combines the last six rows: it follows within 80 pixels of the end, never reacts to a layout change, puts the cancellation note beside the first reply, keeps its reader position across a change of lead, scrolls smoothly and repeats the speaker header.

## Check 4: defects of the code itself

I found no race, leak, swallowed error, secret in a log, or open file. The `ResizeObserver` is disconnected in the effect's cleanup. The `atEnd` ref is only written from the scroll handler and read by the two scroll effects. Thread text, tool titles and note subjects are Preact text nodes, so a hardening point only (post-item-8 7).

## Check 5: the design

- A1 (a growing answer is shown), A8 (the same items with the exact text once after a restart), A13 (the refusal note holds what was asked) and A20 (the lead shows as working until the end of the answer) are served by this renderer and are covered by the frozen cases or by the watch layer under it.
- The section "The website in sprint 5" of `docs/specs/2026-11-27-running-an-agent-design.md` says `Paste in terminal` is not shown and the command is shown as text. The code and the third frozen case agree.
- H11 (no "Out of sync" status) is not touched by this item. The two restore notes follow the table of 2026-11-28.

## Findings

### post-item-8 1 — MINOR — The end tolerance and the size observer are not pinned by any test

Statement: Following the reader at the end is implemented with a tolerance of one pixel (`mission.tsx:480`) and a `ResizeObserver` (`mission.tsx:473`), and no test fails when either is changed.
Evidence: With the tolerance at 80 pixels, and with the observer removed, all six frozen cases passed on both widths. Plan item 8 names the reader position under growth as its risk.
Failure scenario: A later edit copies the 80-pixel tolerance of `Conversation` (line 263). A reader who scrolled 60 pixels up to read a line is pulled back to the end on every growth step of the answer. Or the observer is dropped, and the transcript stops following when a code block wraps after a width change.
Fix: Add a case that scrolls the reader a few pixels above the end and expects the position to hold through growth, and a case that narrows the viewport while at the end and expects the end to hold.

### post-item-8 2 — MINOR — A cancellation note on the first rather than the last reply of its turn passes every test

Statement: The plan places the cancellation note after the last agent or tool item of its turn, and the fixtures have one reply per turn, so the first reply and the last reply are the same item.
Evidence: `placeLeadNotes` at `mission.tsx:415`. With the note placed after the first reply of the turn, all six cases passed.
Failure scenario: A turn holds two replies and a tool row, and the cancellation is not confirmed. The note appears between the replies, so it reads as if the agent's later output came after a cancellation that it survived.
Fix: Give the restore case a turn with two replies and a tool row, and assert the note sits after the last of them.

### post-item-8 3 — MINOR — Three more rules of the renderer have no frozen case

Statement: The reset of the reader position on a change of lead, the instant scroll, and the speaker-header rule are untested.
Evidence: Removing `key={lead.id}` (`mission.tsx:536`), setting `scroll-behavior: smooth` in `mission.css` (`.mc-lead-thread { scroll-behavior: auto; }`), and showing the header on every agent row all passed. The header rule (`mission.tsx:508`) is not reset by tool or note rows, so a second reply after tool rows has no header; the screenshots at both widths show the first reply after tool rows with a header only because a user message came before it.
Failure scenario: A person switches from one lead to another and the second transcript opens at the old scroll position. Or smooth scrolling makes the scroll handler see intermediate positions and detach from the end during a growth step.
Fix: Add one case for each, or state in the plan that they are left to the review.

### post-item-8 4 — MINOR — Text after a fence marker on its own line is dropped

Statement: `LeadText` (`mission.tsx:442`) takes the rest of an opening fence line as an information string and does not show it, and a closing fence line with text after it does not close the block.
Evidence: My copy of the parser printed, for an opening line such as a fence marker followed by `Next line`, a code block that begins on the following line, so `Next line` is not shown. A closing line with text after the marker stays inside the block, so the text after it is shown as code. A fence marker that is not at the start of a line (as in my screenshot) is shown intact.
Failure scenario: An agent writes a fence marker, then text on the same line, at the start of a line. The person sees the code without that text, and the transcript no longer holds every byte of what the agent wrote, which A16 asks of the stored thread and a reader expects of the view.
Fix: Treat only a language word as an information string, or show an opening line with other text as prose.

### post-item-8 5 — MINOR — Markdown that the sample renders is shown as raw characters

Statement: Lists, bold and inline code are not formatted, and a code block is followed by a larger gap than the text around it.
Evidence: The screenshots at both widths show `- first item`, backticks and double asterisks literally, and an empty band under the code block. The builder chose the plain renderer on purpose so that no reference becomes a link. The owner has not seen this layout.
Failure scenario: A long real answer with a list reads as a block of symbols and dashes. It is the cost of the inert renderer, and it should be an owner decision, not a surprise.
Fix: Put the point in the owner list below. If the owner wants formatting, add lists and inline code to `LeadText` without any link or action.

### post-item-8 6 — MINOR — Values the contract may add later render as nothing or as an empty word

Statement: An unknown note kind renders no row, and an unspecified tool status renders an empty status span.
Evidence: `leadNoteText` and `leadToolStatus` are `Partial` maps (`mission.tsx:389`, `mission.tsx:406`), and the note row returns null when no sentence exists (`mission.tsx:490` to `502`).
Failure scenario: A kind added to `agents.proto` is stored and shown by the server, but the website silently hides it, so a restore effect is missing from the history with no sign.
Fix: Show a fixed neutral sentence for an unknown kind, and add a case that lists every kind of the contract.

### post-item-8 7 — MINOR — Hardening: bidirectional and control characters in thread text are not filtered here

Statement: What must hold is that the client and the server filter control and direction-changing characters before text reaches the stored thread, and that the website keeps showing text only as text nodes.
Evidence: `LeadText`, the tool title and the note subject are text nodes with `white-space: pre-wrap` (`mission.css:103`). No filter exists in the renderer.
Failure scenario: Not given, as the task asks. The place to hold the rule is the filter of the client, with this renderer as the second line.
Fix: Keep the frozen case that checks for no links, controls or markup, and add one string with direction marks to it.

### post-item-8 8 — MINOR — Every row is parsed again on each growth step

Statement: `LeadText` parses its text on every render and nothing memoises it, so a long thread is parsed in full on each growth step of the last answer.
Evidence: `LeadRows` maps all rows on each change of `view.items` (`mission.tsx:467`), and `LeadText` has no memo.
Failure scenario: A thread of several hundred long messages makes each growth step of the live answer cost the whole thread, and the reader sees stutter on a slow phone.
Fix: Memoise `LeadText` on its text, or measure with a long thread and record that it is fast enough.

### post-item-8 9 — MINOR — A transcript with omitted older items shows no sign of it

Statement: The watch reports `hasOlderItems`, and the display leaves the proposed line out, so a transcript that begins in the middle looks complete.
Evidence: `src/frontend/src/server/agent-thread.ts:9` keeps the field. The plan's copy table lists the sentence `Earlier messages are outside this view.` as awaiting the owner, and the builder's result says the same.
Failure scenario: A person opens a long thread, sees a first message that is a reply, and cannot tell that the goal is missing.
Fix: Put the decision to the owner in the list below and build the line once it is approved.

## What a person now sees that they did not see before

Every row below is in the lead's column of a real (watched) project. The sample workspace and the embedded engine do not show it.

| Place | What is new |
|---|---|
| Tool row | A wrench icon, the watched title, and a small faint status word after it: Pending, In progress, Completed or Errored. A failed tool reads Errored, which follows the owner's wording of 2026-11-28. |
| Note row | A small dot icon and a fixed sentence for each of the 14 note kinds, for example `The machine's history was restored. This message may not have reached the agent.` and `The agent's permission request was refused.` |
| Refusal note | The masked subject on a second line, as literal text, with no label. |
| Restore notes | They sit beside the prompt or the reply they are about, not at the end of the thread. |
| Code in a message | A grey block that wraps its lines, with no horizontal scroll and no keyboard stop. The block is followed by an empty band. |
| Message text | Lists, bold and backticks appear as typed. Addresses and `[[task:…]]` references appear as plain text and cannot be clicked. |
| Reader position | The transcript follows an answer only while the reader is at the end, and it moves without animation. |
| Speaker header | The agent's name and icon appear above a reply when the previous text row was not the agent's. Tool and note rows between two replies do not bring it back. |
| Not shown | No older-items line, no extra Working line (the header's word stays), no `Paste in terminal` button, no counters. |

## Questions asked by the task

- **No instructing sentence was added.** All 14 note sentences, the status words and the refusal line are statements.
- **The sample workspace and the embedded engine look as before.** `LeadRows` is called only from `RealLeadColumn` (`mission.tsx:536`), `Conversation` is unchanged, and the new CSS is scoped to `.mc-lead-*`. The builder's full run and my run both passed the sample and embedded-engine cases, apart from the scratch-copy failures listed above.
- **Reader position under growth.** At both widths the frozen case keeps a reader at the end at the end and a reader above the end in place through growth and status updates. Its tolerance is looser than the code's, see post-item-8 1.
- **Links, controls and markup.** By construction thread text, titles and subjects are text nodes, so no input can produce a link, control or markup. My mutations that add a link or a button fail the frozen case, so the case does guard it. I tried a reference, an address, a bracketed pair and a fence marker inside a user message, and none produced an element.

## Grade

7 out of 10. The code is correct, small and scoped, and the inert-text rule holds under every input I tried. The grade is held down because six rules of the item can change without a test failing, and because the fence parser drops text on a fence line.
