---
topic: web-one-thread
status: self-check
tier: M
created: 2026-11-29
updated: 2026-11-29
epic: go-rewrite
---

# One thread component for every agent

## What changes for the owner

Every conversation on the website is drawn by one component.
A real lead, a sample lead and an agent on the Chat screen then fold tool calls, format text and follow new messages in the same way.

A run of tool calls reads as one line, such as "37 tool calls · Read plan.md".
The line adds "· 1 errored" when a call errored.
A caret opens the list of the calls.
A single call shows its own title.

The text of a real lead shows lists, bold words, inline code and code blocks.
It shows no link and no button.

A thread whose older items are not loaded shows the line "Earlier messages are outside this view."

The menu "Agent actions" of a lead stays open while the watch of the agents reconnects.

A repository's Command center shows a plain list of that repository's projects, each name a link to the project's End result page.

Five screen texts change, as the owner approved them on 2026-11-29.

## What stays as it is

The Chat screen and the lead's column keep their two approved layouts.
The one component draws both, so no approved screen changes its look beyond the items above.

The preview of one tool call, and a fold line that reads by kind, wait for sprint 6, because the contract carries only a title and a status today.

The client still passes on at most eight tool calls of a turn at once; lifting that limit is a client item of its own on issue 1743.

## Workstreams

### 1. One row model and one component

A new file holds the row model and the component. The sample data and the server's thread view are each mapped into rows. `Conversation`, `Thread`, `LeadRows` and `LeadText` are removed.

### 2. The folded tool line

The component folds consecutive tool calls into one line with the decided wording, for sample data and for a real lead.

### 3. Formatted text without links, and the earlier-messages line

A real lead's text is formatted with no link and no action. The line for older items appears when the view says that older items exist.

### 4. The menu that stays open

The lead's menu keeps its open state across a reconnect of the agents watch.

### 5. The list of projects on a repository's Command center

The body that says unavailable is replaced by the list for a real repository.

### 6. Five screen texts

The five approved texts are changed in the catalog and in the controls that hold them.

## Rollout order

Workstream 1 lands first, with every existing browser test passing unchanged except the ones the plan names.
Workstreams 2 to 4 build on it in order.
Workstreams 5 and 6 are independent of the others and of each other.
After the last one, `node scripts/texts-extract.mjs` is run once, so that new texts stand in the catalog.

---
<!-- ⛔ implementation details and gate evidence below; owner overview is complete -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

All paths are under `src/frontend/`. Tests are browser specs under `e2e/` and unit tests beside them, run with `pnpm exec playwright test --config src/frontend/playwright.config.ts --reporter=line` and `pnpm --filter @lgtm/frontend typecheck`.

**Design brief (gate 3).** The look of each row is the look it has today in its layout: `Conversation` in `src/screens/mission.tsx` is the brief for the layout `column`, and `Thread` in `src/ui.tsx` is the brief for the layout `page`. The folded tool line uses the existing `details.mc-act` in `column` and `details.tools` in `page`. No new class of colour, spacing or type is introduced.

**Workstream 1**

| # | Task | Anchor |
|---|---|---|
| 1.1 | Add `src/thread.tsx` with the type `ThreadRow` (day, message of the owner, message of an agent, message of a peer, tool run, note, request, question, large item, working mark, older-items line) and the component `ThreadView({ rows, layout, label, empty, onScrollState })` with `layout: 'column' \| 'page'`. It owns scrolling: it opens at the end, follows while the reader is at the end, and shows the button "Latest" when the reader is away. | new file; scrolling from `Thread` in `src/ui.tsx` and `Conversation` in `src/screens/mission.tsx` |
| 1.2 | Add `sampleRows(s, agentId, options)` that maps `threadOf(s, agentId)` into rows, with the options that today differ between `Conversation` and `Thread` (statement references, questions of Define, the terminal command action, the request opener). | `Conversation` (`mission.tsx`), `Thread` (`ui.tsx`) |
| 1.3 | Add `leadRows(view, lead)` that maps `LeadThreadView.items` into rows, keeping `placeLeadNotes`. | `LeadRows`, `placeLeadNotes` (`mission.tsx`), `src/server/agent-thread.ts` |
| 1.4 | Replace the three call sites and delete `Conversation`, `Thread`, `LeadRows`, `LeadText`, `Activity`. | `src/app.tsx` (`<Thread`), `src/screens/chat.tsx`, `mission.tsx` (`RealLeadColumn`, `ProjectShell`) |

Done when:

| # | Criterion | Observed by |
|---|---|---|
| 1a | No file under `src/frontend/src` defines `Conversation`, `LeadRows`, `LeadText` or a second scrolling thread; `Thread` exists only as `ThreadView`. | a unit test that reads the source tree, `e2e/thread-one-component.test.ts` |
| 1b | The sample lead column, the Chat screen and a real lead column each render through `ThreadView`: the root of each thread carries `data-thread-layout`. | `e2e/thread-one-component.spec.ts` |
| 1c | Every browser spec that passed before passes, changed only where this plan names a text or a fold line. | the whole browser suite |
| 1d | A thread opens at its end, follows a new item while at the end, does not move while the reader is away, and shows "Latest" then. This holds in both layouts and for a real lead. | `e2e/thread-one-component.spec.ts` |

**Workstream 2**

| # | Task | Anchor |
|---|---|---|
| 2.1 | Fold consecutive tool rows into one tool run in `ThreadView`, for every source. | `src/thread.tsx` |
| 2.2 | The summary of a run of two or more reads "{count} tool calls · {title of the latest call}", and adds " · {n} errored" when n calls have the errored status. A run of one shows that call's title. The texts go through `t()` with a plural entry. | `src/texts/en.json`, `src/texts/index.ts` |
| 2.3 | Opening the run lists every call with its title and its status word. A call with details (sample data) has its own caret and shows them through `ToolDetail`; a call without details has no caret. | `ToolGroup`, `ToolDetail` (`ui.tsx`) |
| 2.4 | The sample item of the type `activity` maps into the same tool run, with its lines as calls. | `Activity` (`mission.tsx`), `ActivityItem` (`src/types.ts`) |

Done when:

| # | Criterion | Observed by |
|---|---|---|
| 2a | A real lead with five consecutive tool items shows one line "5 tool calls · " followed by the fifth title, and five rows after the caret is opened. | `e2e/agent-transcript.spec.ts` |
| 2b | With one errored call among them the line ends " · 1 errored"; with two, " · 2 errored". | the same spec |
| 2c | One tool item between two texts shows its own title and no count. | the same spec |
| 2d | A tool item that arrives while the run is open joins the open list, and the open state is kept. | the same spec |
| 2e | The sample project and the Chat screen show the same wording. | `e2e/thread-one-component.spec.ts` |

**Workstream 3**

| # | Task | Anchor |
|---|---|---|
| 3.1 | Give `Rich` an inert mode: lists, bold, inline code and fenced code are formatted; a link, a reference to a statement, a mention and a command render as plain text, and nothing in the text is clickable. An unfinished fence in a growing answer still renders as code. | `Rich` (`ui.tsx`), `LeadText` (`mission.tsx`) |
| 3.2 | `leadRows` asks for the inert mode for the text of an agent and for the owner's own messages of a real lead. | `src/thread.tsx` |
| 3.3 | When `view.hasOlderItems` is true, the first row is the line "Earlier messages are outside this view." | `LeadThreadView.hasOlderItems` (`src/server/agent-thread.ts`) |

Done when:

| # | Criterion | Observed by |
|---|---|---|
| 3a | A real lead's answer with a list, a bold word, inline code and a fence renders `li`, `strong` or `b`, `code` and `pre` elements. | `e2e/agent-transcript.spec.ts` |
| 3b | The same answer with a Markdown link, a bare address, an HTML tag and a statement reference renders no `a`, no `button` and no element from the text's own tags. | the same spec |
| 3c | The line of older items is shown when the view has older items and is absent otherwise. | the same spec |

**Workstream 4**

| # | Task | Anchor |
|---|---|---|
| 4.1 | Keep the menu "Agent actions" mounted and open while the agents watch reconnects; the item "Stop agent" is disabled until the watch is ready again. | `RealLeadColumn` (`mission.tsx`), `useRealLeadActions` (`ui.tsx`), issue 1807 |

Done when: with the menu open, a dropped and restored agents watch leaves the menu open, and the item is disabled between the two (`e2e/agent-actions.test.ts` or the spec that covers the lead's menu).

**Workstream 5**

| # | Task | Anchor |
|---|---|---|
| 5.1 | For a real repository, the Command center body shows the heading and a list of the repository's projects as links to `/p/<id>` (End result), in the list style the page already uses. A repository without a project shows the existing empty statement. | the repository Command center screen; `docs/website-checklist.md` line "See projects, open requests, checkouts, and base-branch activity for a repository" |

Done when: a real repository with two projects shows two links that open each project's End result, and one with none shows no list (`e2e/repository-navigation.spec.ts`). The checklist line gets its note.

**Workstream 6**

| # | Text | Change |
|---|---|---|
| 6.1 | New project, the controls Harness and Subscription | Both show "Claude Code". |
| 6.2 | New project, the empty fields Goal and repository name | They show no example text. |
| 6.3 | Sign in | The button stays disabled until a password is typed. |
| 6.4 | The last state word of an agent | "Errored" in place of "Failed" (`mission.state_word.failed` and the other state words for the same state). |
| 6.5 | The line of older items | "Earlier messages are outside this view." (workstream 3). |

Done when: each text is asserted by the spec of its screen (`e2e/agent-create.spec.ts`, the sign-in spec, `e2e/agent-views.spec.ts`).

**Risks (gate 5)**

| Workstream | Risk | Severity | Mitigation |
|---|---|---|---|
| 1 | A sample screen changes its look because two layouts were merged carelessly. | major | The layout prop keeps both sets of classes; the whole browser suite and the space checks of the mock run before and after. |
| 1 | Scrolling differs subtly (80, 60 and 1 pixel thresholds today). | minor | One threshold of 60 pixels; criterion 1d in both layouts. |
| 2 | The fold hides an errored call. | major | The count of errored calls is on the closed line; criterion 2b. |
| 3 | Formatting lets a link or an action through for text that a model wrote. | major | Criterion 3b lists the forms that must stay inert; the inert mode is a parameter with no default of "active" for a real lead. |
| 4 | The menu shows a stale enabled action. | minor | The item is disabled until ready. |
| 5 | The list shows a project of another repository. | minor | The spec uses two repositories. |
| 6 | A changed text breaks a spec that finds an element by words. | minor | The test writer changes exactly those assertions and lists them. |

**Verification (gate 6).** Typecheck, the whole browser suite, `node scripts/texts-extract.mjs --verify`, `scripts/check-private.mjs`, and a look at the three screens in the running mock at phone and desktop width. No server or client code changes.

**Guardrails (gate 9)**

| Rule | How it is met |
|---|---|
| The visible UI is semi-frozen | Every visible change here is a decision of the owner of 2026-11-29 (issues 1743, 1797, 1807, 1810, the five texts, the list of projects). |
| No instructional copy | No new sentence instructs; the new line is a statement. |
| Engineering terms | "errored", never "failed". |
| No person's name on screen | No new name. |
| Design work in `src/frontend` only | All files are there. |

**Sizing (gate 10)**

| Unit | Work area | Scope | Complexity | Reason |
|---|---|---|---|---|
| Workstreams 1 to 4 | website | website/frontend | high | One component replaces three, with scrolling and folding. |
| Workstreams 5 and 6 | website | website/frontend | low | A list and five texts. |

Test writer and builder are of different vendors; the reviewer is of the vendor that did not build.

</details>
