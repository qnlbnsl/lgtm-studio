# Round 1 findings on the plan web-one-thread

- Task identifier: web-one-thread-review-1
- Nonce: rv-5495
- Reviewer: claude-opus-5-5, high effort, as a test writer and a builder would meet the plan.
- Plan read: `plan.md` as of 2026-11-29, identical to `attack/plan-v1.md`, at commit `0482bbd8`.

## Findings, most severe first

### 1. BLOCKER: workstream 4 disables Stop agent, but the owner decided that it stays as the last record had it

- Sentence of the plan: "Keep the menu "Agent actions" mounted and open while the agents watch reconnects; the item "Stop agent" is disabled until the watch is ready again." (task 4.1, and risk row 4.)
- Evidence: the decision of 2026-11-29 on issue 1807 in `docs/issues.md` says that the menu and Stop agent stay as the last known record had them until the fresh record arrives, and that a stop which cannot be delivered in that moment errors in the usual way. The plan's own decision 5 in `decisions.md` records only that the menu stays open, so the disabled item is not covered by any decision. In the code, the menu disappears because `readiness` in `bindRealLeadActions` (`src/frontend/src/server/agent-actions.ts`) computes `showStop` from `currentLead(scope, agentId)?.agent`, which is undefined while the agents watch reconnects. The last known record is still at hand: `reconcileAgent` in `src/frontend/src/server/agent-thread.ts` calls `present(view.eligibleAgent, false)` and keeps `eligibleAgent`.
- Failure: a builder who follows the plan builds the behaviour that the owner decided against, and a test writer writes a spec that asserts it. The anchor is also wrong: the change lives in `readiness`, which the plan does not name, and not in `useRealLeadActions`, which only binds it. A careless fix that derives `showStop` from the last record would also reach `!agent.stopping` in `canStop` with `agent` undefined and throw.
- Done row: no browser spec covers the lead's menu today. A search of `src/frontend/e2e/` for "Agent actions" finds nothing, and `e2e/agent-actions.test.ts` drives `bindRealLeadActions` through a probe without the column, so it cannot observe that a menu stays open.
- Smallest change: rewrite 4.1 as "While the agents watch reconnects, `readiness` in `bindRealLeadActions` takes `showStop` and `canStop` from the last known record (`view.eligibleAgent`); the menu stays mounted and open; a stop that cannot be delivered errors through the usual path." Anchor it at `readiness` in `src/server/agent-actions.ts` and `RealLeadColumn` in `mission.tsx`. Observe it in `e2e/agent-transcript.spec.ts` with the menu found by role `menu`, the agents watch dropped and restored, Stop agent enabled in between, and a stop sent in between that shows the usual error.

### 2. MAJOR: workstream 1 deletes `LeadText` and `Activity` before workstreams 2 and 3 bring their replacements

- Sentence of the plan: "Replace the three call sites and delete `Conversation`, `Thread`, `LeadRows`, `LeadText`, `Activity`." (task 1.4), together with "Workstream 1 lands first, with every existing browser test passing unchanged except the ones the plan names." (rollout order).
- Evidence: the inert mode of `Rich` arrives only in task 3.1, and the mapping of sample `activity` items arrives only in task 2.4, whose anchor is `Activity` in `mission.tsx`. The spec "real thread text has no application actions" in `e2e/agent-transcript.spec.ts` (line 560) must keep passing after workstream 1. It requires no link, no "Paste in terminal" button and the literal source of `[[task:fixture-task|the fixture task]]` in the column. `Rich` in `src/ui.tsx` turns that reference into `<a class="ref">` (the `inline` function, lines 79 to 89).
- Failure: the builder of workstream 1 has two choices, and both are wrong. If the real lead's text goes through `Rich` now, the existing spec fails. If the builder moves `LeadText` into `src/thread.tsx` under another name, criterion 1a passes, because it checks names only, and the second formatter survives. Task 2.4 then points at a symbol that workstream 1 has already deleted.
- Smallest change: move tasks 3.1 and 3.2 (the inert mode and its use in `leadRows`) into workstream 1, because they are small and the deletion of `LeadText` depends on them. Move the deletion of `Activity` from task 1.4 to task 2.4. Alternatively, state that workstream 1 draws every row exactly as today, including the fold "{first} and {n} more" and the fence-only text, and name where that interim code lives.

### 3. MAJOR: the inert mode lists forms that `Rich` never makes active, and criterion 3b would pass a build that leaves the active ones in

- Sentence of the plan: "a link, a reference to a statement, a mention and a command render as plain text, and nothing in the text is clickable" (task 3.1), and "The same answer with a Markdown link, a bare address, an HTML tag and a statement reference renders no `a`, no `button` and no element from the text's own tags." (criterion 3b).
- Evidence: `Rich` in `src/ui.tsx` makes exactly two forms active. The first is the reference `[[kind:id|label]]`, which `inline` turns into an `a` element. The second is a fenced block marked `sh`, `bash`, `zsh`, `shell` or `console`, which gets the button "Paste in terminal" when `onCommand` is given (lines 130 to 137). A Markdown link and a bare address are never parsed, and an HTML tag is escaped by JSX, so they are inert already. `Rich` has no mention. "A reference to a statement" is the `mc-ref` button that `Conversation` draws from `it.about` (`mission.tsx` line 295); it is not part of the text at all.
- Failure: the answer that 3b prescribes contains none of the two active forms, so an inert mode that still emits `<a class="ref">` passes 3b. "Plain text" is also ambiguous. A builder who shows the label "the fixture task" in place of the source text breaks the existing spec of finding 2, which requires the source text.
- Checked and safe: the fold line puts a tool title through `t()`. `fill` in `src/texts/index.ts` parses tags only in the catalog's template and inserts a value as a child (line 59), so a title that contains `<b>` stays text.
- Smallest change: in 3.1, name the two active forms and say that in the inert mode they show their source text, with no `pid` and no `onCommand`. Make the mode a required field of the text row, so that a real row cannot get the active mode by default. In 3b, add `[[task:x|label]]`, `[[agent:y|label]]` and a fence marked `sh` to the answer and to an owner message.

### 4. MAJOR: three existing specs break, and the plan does not name them

- Sentence of the plan: "Every browser spec that passed before passes, changed only where this plan names a text or a fold line." (criterion 1c).
- Evidence and failure:
  - `e2e/agent-views.spec.ts`, the step "Keep checkout facts and the tree link in the real repository" (near line 358), asserts that "The joined repository shows the unavailable body inside its Projects widget." Workstream 5 replaces exactly that body, so the step fails. The plan names `e2e/repository-navigation.spec.ts` for workstream 5 instead.
  - `e2e/agent-transcript.spec.ts`, lines 463, 483 and 491, assert `shows(page, 'Failed')`. Task 6.4 turns that word into "Errored", so the three assertions fail. The plan names `e2e/agent-views.spec.ts` for 6.4.
  - `e2e/repository-discovery.spec.ts`, lines 123 to 125, finds the thread by `.mc-thread` and a reply by `.mc-msg:not(.mine) .mc-prose`. `LeadText` wraps its text in `div.mc-prose`, but `Rich` returns bare blocks. If `ThreadView` drops that wrapper in the column layout, the spec fails.
- Smallest change: add a short table "Existing specs this plan changes" that lists the three files and lines with the new expectation. State in the design brief that the column layout keeps `mc-thread`, `mc-msg` and `mc-prose`.

### 5. MAJOR: the plan does not say what `leadRows` emits, so the look of a real lead is left to the builder

- Sentence of the plan: "Add `leadRows(view, lead)` that maps `LeadThreadView.items` into rows, keeping `placeLeadNotes`." (task 1.3).
- Evidence: the contract's `ThreadItem` carries `began_at` (`src/contracts/proto/lgtm/v1/agents.proto`, line 219). Issue 1810 names the missing day headings of a real lead as part of the problem. `LeadRows` today draws no day heading, no clock on a message, no working mark and no clock in the speaker head. `Conversation` draws all four, and it draws the working mark `mc-working` while the agent works (`mission.tsx` line 325). `LeadRows` also carries three details the row model must keep: the masked `subject` of a note in `mc-lead-subject` (line 500), which the spec at `agent-transcript.spec.ts` line 514 checks is not a link; the rule that a note of an unknown kind is dropped (line 502); and the empty text that reads "Loading thread" until `view.ready || view.revision > 0n` and "No messages" after (line 483).
- Failure: decision 2 says that the source of the items does not change how a thread looks. One builder adds days, clocks and a working mark to the real column; another leaves them out. Both pass every criterion, and they produce two different visible screens. If the subject or the loading text is lost, nothing in the plan catches it.
- Smallest change: add a table to task 1.3 that maps each item kind to its rows: a day row and a clock from `began_at`, a working mark while `eligibleAgent` is `WORKING`, a note row with `subject`, no row for an unknown note kind, and the two empty texts. Name decision 2 as the cover for the days, clocks and working mark that appear on the real column.

### 6. MAJOR: the props of `ThreadView` drop behaviours that `Thread` and `Conversation` have today

- Sentence of the plan: "the component `ThreadView({ rows, layout, label, empty, onScrollState })` with `layout: 'column' | 'page'`" (task 1.1), and "with the options that today differ between `Conversation` and `Thread` (statement references, questions of Define, the terminal command action, the request opener)" (task 1.2).
- Evidence in `src/ui.tsx`, `Thread`:
  - `focusReq` scrolls to `#req-<id>` and focuses it (line 859). Both call sites pass it: `src/screens/chat.tsx` line 116 and `src/app.tsx` line 433.
  - The button reads "Latest · {count} requests below" when open requests sit below (`ui.thread.latest_count_requests_below`, line 920), not only "Latest".
  - `center` gives the Chat screen its centred column (line 868), and the side panel in `app.tsx` uses the same layout without it.
  - `aria-busy`, the effect `chatLive.watchThread(agentId)` (line 852) and the live branch of `LargeItem` belong to the live mode.
  - The typing mark for `s.pending` (line 912) differs from the working mark of `Conversation`.
  - An owner message carries context tags and attachments (line 881). A peer message shows `agentLabel(..., { withTeam: true })` (line 888).
  - Requests under an agent message are a `req-stack` of `RequestBlock` in `Thread` (line 896). In `Conversation` they are filtered by `recut` and drawn as `TeamAsk` (lines 279 to 284 and 309).
- Evidence in `mission.tsx`: `Conversation` and `LeadRows` keep the reader at the end when the box changes height through a `ResizeObserver` (lines 264 and 469). The dock of open decisions above the message box depends on that.
- Failure: the Chat screen opened with `?req=` no longer lands on the request, the count of requests below is lost, and the Chat screen loses its centred column. Each of these is a visible regression that no criterion tests.
- Smallest change: add `focusId`, `center`, `busy` and the count of requests below to the props in task 1.1, keep the `ResizeObserver` in both layouts, and say that `watchThread` stays with the caller. Extend the option list of task 1.2 with context tags, attachments, the peer label, the typing mark, and the two ways of drawing requests under a message.

### 7. MAJOR: a single tool call loses its status word, and an existing spec depends on it

- Sentence of the plan: "A run of one shows that call's title." (task 2.2), and "One tool item between two texts shows its own title and no count." (criterion 2c).
- Evidence: `LeadRows` shows the title and the status word of each call (`mission.tsx` lines 490 and 491, through `leadToolStatus`). The step "Update the tool and stay at the end" of `e2e/agent-transcript.spec.ts` (lines 328 to 340) requires the text of a lone tool row to change from in progress to completed to errored.
- Failure: a build that follows 2.2 literally shows only the title, and the existing spec fails. A reader can no longer tell a running call from a finished one.
- Smallest change: make 2.2 read "A run of one shows that call's title and its status word", and make 2c assert the status word.

### 8. MAJOR: sample activity items lose their own summary and their seconds

- Sentence of the plan: "The sample item of the type `activity` maps into the same tool run, with its lines as calls." (task 2.4).
- Evidence: an activity item carries its own summary by kind, such as "Read 4 files, searched 3 times and ran 3 commands" (`src/define.ts` line 62), its seconds, and lines of a verb and an argument with a failed mark (`Activity` in `mission.tsx`, lines 52 to 68). Issue 1743 names a line by kind as the form that follows in sprint 6.
- Failure: the Define sample turns its line by kind into "7 tool calls · {last argument}" and drops the seconds. The sample regresses to a weaker form than it shows today. No decision covers that change.
- Smallest change: say that an activity run keeps its own text and seconds on the closed line. It uses the shared fold only for the caret and the list, and it shows "errored" for a line with `failed`. Otherwise, record an owner decision for the new wording.

### 9. MAJOR: the per-call row of sample data drops fields, and the fold of the Chat screen is not listed as a change

- Sentence of the plan: "Opening the run lists every call with its title and its status word. A call with details (sample data) has its own caret and shows them through `ToolDetail`" (task 2.3).
- Evidence: a sample `tools` item carries `summary`, `raw` (the command), `status` as free text, `details`, and sometimes `lines` (`ThreadItem` in `src/types.ts` line 155; `data.ts` line 261). `ToolGroup` shows `raw` and `status` in a `tool-line` (`ui.tsx` line 810). `Thread` does not fold at all today: each `tools` item is its own `details.tools` (line 903). The CSS of `.mc-act > ol li` (`src/css/mission.css` line 90) is a grid of a 62-pixel verb, an argument and a result, which does not fit a title and a status word without a stated mapping.
- Failure: the command line and the result of a sample call disappear when the run opens. The Chat screen starts to fold runs, which is a visible change that "What changes for the owner" does not list.
- Smallest change: in task 2.3, map `summary` to the title, `status` to the status text, and keep `raw` and `details` behind the call's own caret. State how a real call fills the three columns of `.mc-act > ol li`. Add the folded runs on the Chat screen and the side panel to "What changes for the owner" under decision 2.

### 10. MAJOR: the button "Latest" appears in the column layout, and no line of the plan says so

- Sentence of the plan: "shows the button "Latest" when the reader is away" (task 1.1), and "This holds in both layouts and for a real lead." (criterion 1d).
- Evidence: `Conversation` and `LeadRows` have no "Latest" button today. Only `Thread` has one (`ui.tsx` line 918). Decision 8 keeps the look of both approved layouts.
- Failure: the sample lead column and the real lead column gain a floating button. That is a visible change on a semi-frozen screen, and "What changes for the owner" does not list it.
- Smallest change: add the line "The lead's column shows the button Latest when the reader has scrolled away" to "What changes for the owner", with decision 2 as its cover. Otherwise, limit the button to the layout `page` and change 1d to match.

### 11. MAJOR: criteria 1a and 1b would pass a build that keeps three components

- Sentence of the plan: "No file under `src/frontend/src` defines `Conversation`, `LeadRows`, `LeadText` or a second scrolling thread; `Thread` exists only as `ThreadView`." (1a), and "the root of each thread carries `data-thread-layout`" (1b).
- Evidence: a source test that searches for names cannot tell a renamed component from a removed one, and "a second scrolling thread" is not defined in terms a test can search for. Any component can carry the attribute `data-thread-layout`.
- Failure: a build that renames `Conversation` to `SampleThread` and adds the attribute to it passes both rows, and the plan's central promise of one component is unmet.
- Smallest change: make 1a assert that the scroll-follow logic (`scrollHeight - `), the `ResizeObserver` follow, the root classes `mc-thread` and `thread`, and the attribute `data-thread-layout` occur only in `src/thread.tsx`, and that `Rich` is the only formatter of thread text.

### 12. MINOR: the fold's key and the meaning of "latest" are not fixed

- Sentence of the plan: "{count} tool calls · {title of the latest call}" (task 2.2), and "A tool item that arrives while the run is open joins the open list, and the open state is kept." (2d).
- Evidence: `Conversation` keys a run by its first item (`'run-' + it.id`, `mission.tsx` line 274). The step "Grow the last item" of `e2e/agent-transcript.spec.ts` checks with `stillMarked` that a growing row keeps its element.
- Failure: a run keyed by its latest item remounts its `details` element on every new call. It closes the open list, which fails 2d, and rebuilds rows. "Latest" can be read as the call that was updated last, which makes the closed line jump while calls finish.
- Smallest change: define the latest call as the one with the highest item number, key a run by its first item, and say that a run of one that becomes two starts closed.

### 13. MINOR: workstream 5 names its screen loosely, and its Done row points at a spec without a projects feed

- Sentence of the plan: "the repository Command center screen" (anchor of task 5.1), "in the list style the page already uses", and "(`e2e/repository-navigation.spec.ts`)".
- Evidence: the body is `Projects` in `src/frontend/src/screens/center.tsx` (line 319), called from `RepoCenter` (line 452), which passes `joined` and shows `NotConnected` when the repository has a project. The sample style is a `cc-table` with phase, sprints and activity columns, and it links to `/p/<id>/center`. The owner approved a plain list of names that link to End result. The rig of `repository-navigation.spec.ts` controls only the machines and repositories watches (line 83). The projects watch is controlled in `e2e/agent-views.spec.ts` (line 59).
- Smallest change: anchor 5.1 at `Projects` and `RepoCenter` in `center.tsx`. Specify `ul.cc-rows` with one link per name to `/p/<id>/end-result` and the count `n` on the widget head. Observe it in `e2e/agent-views.spec.ts`.

### 14. MINOR: workstream 6 names no file, its state words are ambiguous, and it depends on workstream 3

- Sentences of the plan: "The five approved texts are changed in the catalog and in the controls that hold them.", "(`mission.state_word.failed` and the other state words for the same state)", "the sign-in spec", and "Workstreams 5 and 6 are independent of the others and of each other."
- Evidence:
  - Two dialogs hold the example texts. `RealNewProject` in `src/dialogs.tsx` uses them at lines 475 and 498. `CompatibilityNewProject` uses its own keys at lines 569 and 592.
  - The triggers of Harness and Subscription use the literal words "Harness" and "Subscription" outside `t()` (`dialogs.tsx` around line 513).
  - The sign-in button is in `Login` in `src/screens/auth.tsx` (line 123). Disabling it leaves the `empty` path and `auth.login.enter_the_password` unreachable (lines 62 and 71).
  - `browser.state_word.failed` is the state of a preview process (`src/screens/browser.tsx` line 21), not of an agent. The sample word "Failed start" is written directly in `agentStatus` in `src/data.ts` (line 585), not in the catalog.
  - Task 6.5 is the text of task 3.3, so workstream 6 is not independent of workstream 3.
- Smallest change: name the two dialogs, `Login` and the exact catalog keys. Say whether the `empty` path is removed. Limit 6.4 to `mission.state_word.failed`, unless the owner's list says otherwise. Drop 6.5 from workstream 6, because 3.3 owns it.

### 15. MINOR: workstream 4 does not depend on workstream 1, and workstreams 1 to 4 are one unit of high complexity

- Sentences of the plan: "Workstreams 2 to 4 build on it in order." and the sizing row "Workstreams 1 to 4 | website | website/frontend | high".
- Evidence: the menu fix of finding 1 touches `readiness` in `src/server/agent-actions.ts` and `RealLeadColumn`, and nothing in the thread component.
- Failure: the fix of a reported issue waits behind the largest unit. One builder carries a unit that replaces three components, adds a fold, a text mode, an older-items line and a menu fix, which is hard to review in one pass.
- Smallest change: make workstream 4 a unit of its own that may land first. Split workstreams 1 to 3 into units: (a) the inert mode and `leadRows` text, (b) `ThreadView` with both layouts and scrolling, (c) the fold, and (d) the older-items line.

## What I checked and what I did not check

I read `AGENTS.md`, the plan, `decisions.md`, `scouting.md`, issues 1743, 1797, 1807 and 1810, and the code the plan names: `Activity`, `Conversation`, `placeLeadNotes`, `LeadText`, `LeadRows` and `RealLeadColumn` in `mission.tsx`; `Rich`, `Menu`, `ToolDetail`, `ToolGroup`, `LargeItem`, `Thread` and `useRealLeadActions` in `ui.tsx`; the three call sites; `agent-thread.ts`; `readiness` in `agent-actions.ts`; `texts/index.ts` and the keys in `en.json` that the plan changes; the contract's `ThreadItem` and `ThreadTool`; `Projects` and `RepoCenter` in `center.tsx`; the New project dialogs; and `Login`. I searched every file under `src/frontend/e2e/` for the classes, words and widgets that the plan changes, and I read the transcript spec's helpers and its tests on growth, tools and inert text. `pnpm --filter @lgtm/frontend typecheck` passes on the current tree. I did not run any browser suite, as the task asked. I did not open the mock, so I did not compare the two layouts by eye. I did not read the owner's page of screen texts, so I could not confirm that the five texts of workstream 6 match what the owner approved. I did not review server or client code. I did not judge whether the live mode of the old engine (`src/live/chat`) can still be reached; finding 6 asks the plan to say where its watch goes either way.

## Grade

5 out of 10, with 1 B, 10 M and 4 m. The plan has the right shape and its owner overview is clear. Its workstream 4 contradicts the owner's decision on issue 1807. Its order forces workstream 1 to break an existing inert-text spec or to keep a renamed second formatter. Its row model leaves the look of a real lead and several behaviours of `Thread` to the builder. Each fix is one or two sentences in the plan.
