---
topic: web-one-thread
status: done
tier: M
created: 2026-11-29
updated: 2026-11-29
epic: go-rewrite
---

# One thread component for every agent

## What changes for the owner

Every conversation on the website is drawn by one component.
A real lead, a sample lead and an agent on the Chat screen then fold tool calls, format text and follow new messages in the same way.

**Tool calls.** A run of tool calls reads as one line, such as "37 tool calls · Read plan.md".
The line adds "· 1 errored" when a call errored.
A caret opens the list of the calls.
A single call shows its own title and its status word.
The Chat screen and the side panel fold runs too; today they show each call on its own line.
A sample run that already has a summary by kind, such as "Read 4 files, searched 3 times and ran 3 commands", keeps that summary and its seconds.

**Text of a real lead.** It shows lists, bold words, inline code and code blocks.
It shows no link and no button.

**A real lead's column gains what the sample column has.** It shows day headings, the clock on a message, and the working mark while the lead works.

**The button "Latest".** The lead's column shows it when the reader has scrolled away from the end, as the Chat screen does today.

**Older items.** A thread whose older items are not loaded starts with the line "Earlier messages are outside this view."

**The menu "Agent actions".** It stays open while the watch of the agents reconnects, and "Stop agent" stays as the last known record had it.

**A repository's Command center.** It shows a plain list of that repository's projects, each name a link to the project's End result page.

**Four screen texts** change, as the owner approved them on 2026-11-29.

## What stays as it is

The Chat screen and the lead's column keep their two approved layouts.
The one component draws both.

The preview of one tool call of a real agent, and a fold line of a real agent that reads by kind, wait for sprint 6, because the contract carries only a title and a status today.

The client still passes on at most eight tool calls of a turn at once; lifting that limit is a client item of its own on issue 1743.

## Units of work, in order

1. **The menu that stays open.** It is independent of the thread and lands first.
2. **Inert text.** `Rich` gets a mode without links and actions, and the real lead's text uses it.
3. **One component.** `ThreadView` draws both layouts from one row model, and the three old components go.
4. **The fold.** The decided wording for a run of tool calls, in every thread.
5. **The line of older items.**
6. **The list of projects on a repository's Command center.**
7. **Four screen texts.**

Units 6 and 7 are independent of the others.
After the last unit, `node scripts/texts-extract.mjs` runs once, so that new texts stand in the catalog.

---
<!-- ⛔ implementation details and gate evidence below; owner overview is complete -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

All paths are under `src/frontend/`. Tests are browser specs and unit tests under `e2e/`, run with `pnpm exec playwright test --config src/frontend/playwright.config.ts --reporter=line` and `pnpm --filter @lgtm/frontend typecheck`.

**Design brief (gate 3).** The look of each row is the look it has today in its layout. `Conversation` in `src/screens/mission.tsx` is the brief for the layout `column`, and `Thread` in `src/ui.tsx` is the brief for the layout `page`. The layout `column` keeps the classes `mc-thread`, `mc-col`, `mc-msg`, `mc-who`, `mc-prose`, `mc-note`, `mc-act` and `mc-working`. The layout `page` keeps `thread`, `msg`, `meta`, `body`, `tools` and `tool-line`. No new colour, spacing or type is introduced. The button "Latest" in `column` uses the same button as in `page`.

## Unit 1: the menu that stays open

| # | Task | Anchor |
|---|---|---|
| 1.1 | While the agents watch reconnects, `readiness` takes `showStop` and `canStop` from the last known record, `view.eligibleAgent`. The menu stays mounted and open. A stop that cannot be delivered errors through the usual path. `canStop` must not read a field of an undefined agent. | `readiness` in `bindRealLeadActions` (`src/server/agent-actions.ts`); `RealLeadColumn` (`src/screens/mission.tsx`); `reconcileAgent` (`src/server/agent-thread.ts`) |

Done when:

| # | Criterion | Observed by |
|---|---|---|
| 1a | With the menu open (found by the role `menu`), the agents watch is dropped and restored; the menu is open throughout, and "Stop agent" is enabled in between when the last record allowed it. | `e2e/agent-transcript.spec.ts` |
| 1b | A stop sent while the watch is down shows the usual error of an undelivered stop. | the same spec |
| 1c | `readiness` with no current lead and a last record returns the record's values and does not throw. | `e2e/agent-actions.test.ts` |

## Unit 2: inert text

`Rich` in `src/ui.tsx` makes exactly two forms active today: a reference `[[kind:id|label]]`, which becomes a link, and a fenced block marked `sh`, `bash`, `zsh`, `shell` or `console`, which gets the button "Paste in terminal" when `onCommand` is given. A Markdown link, a bare address and an HTML tag are never parsed.

| # | Task | Anchor |
|---|---|---|
| 2.1 | Add the property `mode: 'active' \| 'inert'` to `Rich`, required, with no default. In the inert mode a reference shows its source text exactly as written, and a fence shows no button; `pid` and `onCommand` are not accepted. Lists, bold, inline code and fences are formatted in both modes. An unfinished fence in a growing answer still renders as code. | `Rich`, `inline` (`src/ui.tsx`) |
| 2.2 | `LeadRows` draws the text of an agent and of the owner through `Rich` in the inert mode, inside `div.mc-prose`. `LeadText` is deleted. | `LeadRows`, `LeadText` (`src/screens/mission.tsx`) |
| 2.3 | Every existing call of `Rich` passes `mode="active"`. | call sites of `Rich` |

Done when:

| # | Criterion | Observed by |
|---|---|---|
| 2a | A real lead's answer with a list, a bold word, inline code and a fence renders list items, a bold element, `code` and `pre`. | `e2e/agent-transcript.spec.ts` |
| 2b | An answer and an owner message that each hold `[[task:x\|label]]`, `[[agent:y\|label]]`, a fence marked `sh`, a Markdown link, a bare address and an HTML tag render no `a`, no `button` and no element from the text's own tags, and the two references show their source text. | the same spec; the existing step "real thread text has no application actions" passes unchanged |
| 2c | A call of `Rich` without `mode` fails the typecheck. | `pnpm --filter @lgtm/frontend typecheck` on a fixture file of the unit test |

## Unit 3: one component

| # | Task | Anchor |
|---|---|---|
| 3.1 | Add `src/thread.tsx` with the type `ThreadRow` and the component `ThreadView`. Properties: `rows`, `layout: 'column' \| 'page'`, `center`, `label`, `empty` (the text of an empty thread), `busy`, `focusId` (a row to scroll to and focus on opening), `below` (the count of open requests below, for the button), and `resetKey` (the agent). | new file |
| 3.2 | `ThreadView` owns scrolling in both layouts: it opens at the end or at `focusId`, follows while the reader is within 60 pixels of the end, keeps the end when its box changes height (the `ResizeObserver` of today), and shows the button "Latest", or "Latest · {count} requests below", when the reader is away. | `Thread` (`src/ui.tsx`, the layout effects, `onScroll`, the button); `Conversation` and `LeadRows` (`mission.tsx`, the `ResizeObserver`) |
| 3.3 | `ThreadRow` kinds, each with the fields that are drawn today: `day`; `mine` (text, attachments, context tags, clock, the statement reference with its jump); `agent` (speaker head with avatar, name and clock, shown when the speaker changes in `column` and always in `page`; text; the requests under it); `peer` (the label with its team); `tool` (one call: title, status text, errored flag, optional `raw`, optional details, optional verb and argument); `activity` (a sample run with its own text and seconds); `note` (icon, tone, text, optional subject, optional clock); `request`; `question`; `large`; `working` (the working mark or the typing mark); `older`. A request under a message is drawn by a function that the caller supplies, because `Thread` draws a `req-stack` of `RequestBlock` and `Conversation` draws `TeamAsk` after its `recut` filter. | `Conversation`, `Thread` |
| 3.4 | `sampleRows(s, agentId, options)` maps `threadOf(s, agentId)` into rows. The options carry what differs between the two sample call sites: the statement jump, the questions of Define, the terminal command action, the request opener and the request drawing. `chatLive.watchThread(agentId)` stays with the caller. | `Conversation` (`mission.tsx`); `Thread` (`ui.tsx`); `src/app.tsx`; `src/screens/chat.tsx` |
| 3.5 | `leadRows(view, lead)` maps the server's items, after `placeLeadNotes`, as in the table below. | `LeadRows`, `placeLeadNotes` (`mission.tsx`); `LeadThreadView` (`src/server/agent-thread.ts`) |
| 3.6 | Replace the call sites and delete `Conversation`, `Thread` and `LeadRows`. In this unit a tool row is drawn as it is today in its source: the sample column keeps its fold "{first} and {n} more" through `Activity`, the Chat screen keeps one `ToolGroup` per call, and a real lead keeps its flat row. Unit 4 replaces all three. | `mission.tsx`, `ui.tsx`, `app.tsx` line 433, `chat.tsx` line 116 |

What `leadRows` emits:

| Item of the server | Rows |
|---|---|
| The first item of a day, by `began_at` | a `day` row before it |
| A text of the owner | `mine`, inert, with the clock from `began_at` |
| A text of the agent | `agent`, inert, with the speaker head when the speaker changes, and the clock |
| A tool | `tool` with the title, the status word of `leadToolStatus`, and the errored flag for the errored status |
| A note of a known kind | `note` with its sentence and its masked `subject` in `mc-lead-subject`, which is never a link |
| A note of an unknown kind | no row |
| `eligibleAgent` is working | a `working` row at the end |
| No items | the empty text "Loading thread" until `view.ready \|\| view.revision > 0n`, then "No messages" |

The day headings, the clocks and the working mark are new on a real lead's column; decision 2 covers them.

Done when:

| # | Criterion | Observed by |
|---|---|---|
| 3a | In `src/frontend/src`, the scroll-follow arithmetic on `scrollHeight`, the `ResizeObserver` that follows the end, the root classes `mc-thread` and `thread`, and the attribute `data-thread-layout` occur only in `src/thread.tsx`. `Rich` is the only formatter of thread text. No component named `Conversation`, `Thread`, `LeadRows` or `LeadText` exists. | a unit test that reads the source tree, `e2e/thread-one-component.test.ts` |
| 3b | The sample lead column, the Chat screen, the side panel and a real lead column each render exactly one element with `data-thread-layout`, with the value of its layout. | `e2e/thread-one-component.spec.ts` |
| 3c | A thread opens at its end, follows a new item while at the end, does not move while the reader is away, shows "Latest" then, and returns to the end on its click. This holds in both layouts and for a real lead. The Chat screen opened with a request in its address lands on that request, and the button names the count of requests below. The Chat screen keeps its centred column. | `e2e/thread-one-component.spec.ts` |
| 3d | A real lead's column shows a day heading, a clock on each message and the working mark while the lead works; a note keeps its subject; an unknown note kind draws nothing; the two empty texts appear as before. | `e2e/agent-transcript.spec.ts` |
| 3e | Every browser spec that passed before passes. `e2e/repository-discovery.spec.ts` lines 123 to 125 still find `.mc-thread` and `.mc-msg:not(.mine) .mc-prose`. | the whole browser suite |

## Unit 4: the fold

| # | Task | Anchor |
|---|---|---|
| 4.1 | `ThreadView` folds consecutive `tool` rows into one run, for every source. A run is keyed by its first item, so a new call does not remount it. The latest call is the one with the highest item number, not the one updated last. A run of one that becomes two starts closed. | `src/thread.tsx` |
| 4.2 | The closed line of a run of two or more reads "{count} tool calls · {title of the latest call}", and adds " · {n} errored" when n calls are errored. A run of one shows that call's title and its status word. The texts go through `t()` with plural entries; a title is passed as a value and is never parsed. | `src/texts/en.json`, `src/texts/index.ts` |
| 4.3 | The open list shows every call. In `column` it uses `.mc-act > ol li`: the first column holds the verb of a sample call and is empty for a real call, the second the title or the argument, the third the status word. In `page` each call is a `tool-line` with the title and the status. A call with `raw` or details has its own caret and shows them through the body of `ToolGroup` and `ToolDetail`; a call without them has no caret. | `ToolGroup`, `ToolDetail` (`ui.tsx`); `src/css/mission.css` line 90 |
| 4.4 | A sample `tools` item maps `summary` to the title and `status` to the status text, and keeps `raw` and `details`. A sample `activity` item keeps its own text and its seconds on the closed line and shows "errored" for a line with `failed`; it uses the shared caret and list. `Activity` is deleted here. | `Activity` (`mission.tsx`); `ThreadItem` (`src/types.ts`); `src/define.ts` line 62 |

Done when:

| # | Criterion | Observed by |
|---|---|---|
| 4a | A real lead with five consecutive tool items shows one line "5 tool calls · " followed by the fifth title, and five rows after the caret is opened. | `e2e/agent-transcript.spec.ts` |
| 4b | With one errored call the line ends " · 1 errored"; with two, " · 2 errored". | the same spec |
| 4c | One tool item between two texts shows its title and its status word, and no count. The existing step "Update the tool and stay at the end" passes: the status word changes from in progress to completed to errored. | the same spec |
| 4d | A tool item that arrives while the run is open joins the open list; the open state and the element of the run are kept. A title that holds `<b>` is shown as text. | the same spec |
| 4e | The sample column, the Chat screen and the side panel show the same wording for a run of sample `tools` items, and a call's command and details open under its own caret. A sample activity run shows its summary by kind and its seconds. | `e2e/thread-one-component.spec.ts` |

## Unit 5: the line of older items

| # | Task | Anchor |
|---|---|---|
| 5.1 | When `view.hasOlderItems` is true, `leadRows` puts the row `older` first, with the text "Earlier messages are outside this view." through `t()`. | `LeadThreadView.hasOlderItems` (`src/server/agent-thread.ts`) |

Done when: the line is the first row when the view has older items and is absent otherwise (`e2e/agent-transcript.spec.ts`).

## Unit 6: the list of projects

| # | Task | Anchor |
|---|---|---|
| 6.1 | For a real repository, `Projects` shows `ul.cc-rows` with one link per project name to `/p/<id>/end-result`, and the count on the widget head. A repository without a project shows the existing empty statement. The sample table is unchanged. | `Projects` (line 319) and `RepoCenter` (line 452) in `src/screens/center.tsx` |

Done when: a real repository with two projects shows two links that open each project's End result, a second repository shows only its own, and one with none shows no list (`e2e/agent-views.spec.ts`, which controls the projects watch). `docs/website-checklist.md` gets its note.

## Unit 7: four screen texts

| # | Text | Change | Anchor |
|---|---|---|---|
| 7.1 | New project, the controls Harness and Subscription | Both show "Claude Code". | `RealNewProject` and `CompatibilityNewProject` in `src/dialogs.tsx` (near line 513) |
| 7.2 | New project, the empty fields Goal and repository name | They show no example text; the placeholder keys are removed from the catalog. | `src/dialogs.tsx` lines 475, 498, 569 and 592 |
| 7.3 | Sign in | The button is disabled until a password is typed. The `empty` path and the key `auth.login.enter_the_password` are removed. | `Login` in `src/screens/auth.tsx` (lines 62, 71 and 123) |
| 7.4 | The state word of an agent that errored | "Errored" in place of "Failed", in `mission.state_word.failed` only. | `STATE_WORD` (`mission.tsx`), `src/texts/en.json` |

Done when: each text is asserted by the spec of its screen (`e2e/agent-create.spec.ts`, the spec of the sign-in, `e2e/agent-transcript.spec.ts`).

## Existing specs this plan changes

| Spec | Place | New expectation | Unit |
|---|---|---|---|
| `e2e/agent-views.spec.ts` | the step "Keep checkout facts and the tree link in the real repository", near line 358 | The Projects widget shows the list, or the empty statement for a repository without a project, in place of the unavailable body. | 6 |
| `e2e/agent-transcript.spec.ts` | lines 463, 483 and 491, `shows(page, 'Failed')` | "Errored". | 7 |
| `e2e/agent-transcript.spec.ts` | the steps that count flat tool rows of a real lead | The folded line and the opened list of unit 4. | 4 |
| specs of the sample lead column that find "{first} and {n} more" | wherever they occur | The wording of unit 4. | 4 |
| specs of the sign-in that click "Sign in" with an empty field | wherever they occur | The button is disabled. | 7 |

The test writer lists every changed assertion with its row of this table. Any other existing spec stays unchanged.

**Risks (gate 5)**

| Unit | Risk | Severity | Mitigation |
|---|---|---|---|
| 1 | The menu shows an action from a stale record that the server then refuses. | minor | The usual error path of an undelivered stop; criterion 1b. |
| 2 | Formatting lets a link or an action through for text that a model wrote. | major | The mode is required; criterion 2b holds both active forms; the existing inert spec stays. |
| 3 | A sample screen changes its look, or loses a behaviour of `Thread` or `Conversation`. | major | The layouts keep their classes; task 3.3 lists the row fields; criteria 3c and 3e; the space checks of the mock before and after. |
| 3 | The promise of one component is met in name only. | major | Criterion 3a searches for the scrolling code and the root classes, not for names. |
| 4 | The fold hides an errored call, or remounts on each new call. | major | Criteria 4b and 4d. |
| 5 | The line appears for a thread that has no older items. | minor | The unit's criterion checks both cases. |
| 6 | The list shows a project of another repository. | minor | The spec uses two repositories. |
| 7 | A changed text breaks a spec that finds an element by words. | minor | The table of changed specs. |

**Verification (gate 6).** Typecheck, the whole browser suite, `node scripts/texts-extract.mjs --verify`, `scripts/check-private.mjs`, and a look at the sample project, the Chat screen and a real lead at phone and desktop width. No server or client code changes.

**Guardrails (gate 9)**

| Rule | How it is met |
|---|---|
| The visible UI is semi-frozen | Every visible change is listed under "What changes for the owner" and is covered by a decision in `decisions.md`. |
| No instructional copy | No new sentence instructs; the sentence "Enter the password." leaves. |
| Engineering terms | "errored", never "failed". |
| No person's name on screen | No new name. |
| Design work in `src/frontend` only | All files are there. |

**Sizing (gate 10)**

| Unit | Work area | Scope | Complexity | Reason |
|---|---|---|---|---|
| 1 | website | website/frontend | low | One function and one spec. |
| 2 | website | website/frontend | medium | One formatter mode with a security-relevant criterion. |
| 3 | website | website/frontend | high | One component replaces three; it cannot be cut smaller without leaving two components alive. |
| 4 | website | website/frontend | medium | The fold and its wording. |
| 5 | website | website/frontend | low | One row. |
| 6 | website | website/frontend | low | One list. |
| 7 | website | website/frontend | low | Four texts. |

Test writer and builder are of different vendors; the reviewer is of the vendor that did not build. Units 1, 2, 5, 6 and 7 go to one test writer and one builder as a group; units 3 and 4 follow as a second group.

**Review (gate 7).** Round 1 on 2026-11-29 returned 1 blocker, 10 majors and 4 minors in `attack/round-1-findings.md`. All fifteen are folded into this text; `decisions.md` rows 10 to 16 record how.

</details>
