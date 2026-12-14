# The Add-ons step of the guided first run

surface:    app screen, step 4 of 5 of the guided first run
reference:  the approved mock `design/builds/addons-and-home/mock.html`, screen "1", and the section "The first-run step" of `docs/specs/2026-12-14-addons-home-and-fonts-ui.md`. The spec wins where the two differ. The frame and the foot come from the Agents step, `src/frontend/src/screens/agents-step.tsx`.
state:      built on 2026-12-14 on sample data and, for the states a sample cannot show, on a fake server. Changed the same day after the independent review R3 (task T4b, parts 1 and 2). The owner decided the mock on 2026-12-02, so no part of its look was reopened.

## The plan

| # | Region | Container | Rows in the first viewport | Empty state |
|---|---|---|---|---|
| 1 | Title and one sentence | head of the first-run frame | 1 title, 1 sentence | none |
| 2 | On this server | list of rows, with a section line that counts what is on | every add-on the server holds, kept cheap by `content-visibility` | "No add-on is on this server yet." |
| 3 | Key field under a row | form inside the row of an add-on that needs a key | 1 field and 1 button | none |
| 4 | Add more add-ons | search field, one segmented filter, a grid of cards | 6 cards, then "Show more" | "No add-on matches.", "No add-ons in this list.", "There is nothing more to add.", or a line that says the add-on list is out of date, could not be read or is switched off, with "Try again" |
| 5 | Add-on from a folder or Git link | button that opens a dialog | 1 button | none |
| 6 | Approval | the website's `Dialog`, one at a time | what turns on, what it may do (permissions, own programs and the machine they run on), what it sends and whether the key goes with it, what needs a key, and a line when the plan changed | none |
| 7 | Foot | Back, Skip for now, Continue | 3 buttons | none |

main offset: 0. The step sits in the 540 pixel column of the first-run frame, under the same step line as the other steps.
navigation: the rail names the step "Add-ons" as the fourth of five. Back returns to Repositories, and both Skip for now and Continue go to Done. Back from Done returns here.

parts:      the website's own `Dialog`, `Spinner`, `Icon` and the segmented control of the first run (`gs-seg`). The icons are Lucide icons by the name of the kind. Nothing is drawn by hand. The kind icon and name, the state word and the plan of the approval are the shared parts of `addons-shared.tsx`, so this step and the Add-ons page say the same things. The step loads the stylesheet of the Add-ons page for them.
motion:     none of its own.
feedback:
- Turn on, Add and Turn off → the state word of the row changes at once, and the count in the section line follows.
- Add an add-on that needs another → a dialog lists what will turn on, and the person confirms once. Both rows then show their state.
- Save a key → the key is saved, then the add-on is turned on, and a plan that comes back opens the approval. A key the server refuses stays in its field, and the reason shows under it. What was typed meanwhile stays.
- A plan that was refused or revised → the dialog stays or reopens with the current plan and says that it changed. Only one approval waits at a time.
- A call the server refuses → the reason shows in the row, or in a toast for a card. The row keeps its old state.
- A catalog that is slow → the spinner line changes to a sentence that says so after 12 seconds, and Continue stays enabled.
captured:   `T4-first-run-light.png` and `T4-first-run-dark.png` in `design/builds/addons-and-home/`, at 1440 by 900 on sample data. The spec writes them only when `LGTM_ADDONS_SCREENSHOTS` names a folder, so an ordinary run leaves the tracked pictures alone. The phone was looked at at 390 by 844 in the worst case, and it is not kept as a picture.
worst case: a fake server with 1000 add-ons to add and 40 on the server, each name of about 90 characters and each author with a long hyphenated name. The names end in an ellipsis and the cards clamp their line at two rows. The filter wraps to a second row at 390 pixels. The page has no sideways scroll at 390 pixels. A search, a filter and "Show more" over 1000 add-ons take under 5 seconds in the browser, and the logic alone takes under 500 milliseconds in a unit test. A server with no add-on shows both empty lines. A server that does not offer add-ons says so, and Continue still works.
gate:       the Playwright specs `addons-first-run.spec.ts` (18 runs) and `addons-first-run-states.spec.ts` (10 runs) pass on the desktop and the phone project, in light and dark for the first. The existing `guided-first-run.spec.ts` passes with the new step. The eight space checks of the screen-build method were not run, because the repository has no `pnpm ui-test`.
access:     every control is a native button, field or dialog with a name. The filter buttons carry `aria-pressed`. The lists carry a name. A live region says how many cards match after a search. Escape closes the dialog, and a case walks that with the keyboard. Focus trapping is the website's `Dialog` and was not tested here. No scripted axe run was made.
walked:     the first run, from Agents to Done, in `guided-first-run.spec.ts`. No flow of `design/flows.md` was written.

## Differences from the mock

| # | Difference | Why |
|---|---|---|
| 1 | "Show more" is one button, with "Showing 6 of 12" beside it, and both appear only when more results exist. The mock has "Show N more" and "Show fewer". | The spec says six at a time and "Show more". Nothing in it asks for "Show fewer". |
| 2 | The state words "Errored" and "Blocked" exist. The mock shows only Off, On and Needs a key. | The contract has six states, and a row must say what it is. |
| 3 | While a search is typed, "Recommended" holds every hit. | A search reaches the whole list, as the spec says. |
| 4 | The step line reads "Sample · step 4 of 5". | The frame already says the mode before the step. |
| 5 | One approval dialog serves the "Turn on" of a row and the "Add" of a card. The mock shows none. | The contract needs two calls, and the second carries the digest of what the person approved. |
| 6 | A key is asked for only after the approval of turning the add-on on, and "Save key" then turns the add-on on again. | The server stages the activation first, and a key does not change what the person asked for. |
| 7 | Back is disabled while a clone from the Repositories step runs. | The Repositories step shows that clone, and the step after it cannot. |
| 8 | The source dialog has a Git link field and a folder path field, and no folder picker. | A browser cannot read a folder path. The picker belongs to the client. |
| 9 | The paging line and the source button stand in two rows. The mock puts them in one. | Not aligned. It is left for the owner to decide. |

## The blind review

A blind reviewer has not run. The method asks for one, and this task had no worker to give it to. The table below is my own review of the six pictures, and it is not a substitute.

| # | Finding | Label | Region | What was done |
|---|---|---|---|---|
| 1 | The filter was clipped on the right and touched the first card | major | Add more add-ons | The filter wraps, with a 10 pixel gap below it. |
| 2 | The section line said nothing when no add-on was on | minor | On this server | It always shows "0 on". |
| 3 | A name with a hyphen breaks at the hyphen in a two-line card | minor | cards | Left. It reads well and never overflows. |
| 4 | "Showing 6 of 6" stands under a list that has no more | minor | cards | Left. It states a fact and costs one line. |
| 5 | The rows of the server are not capped, so 40 rows push the search far down | minor | On this server | Left. They stay cheap to draw, and a server holds few. |
| 6 | The key field fell below the button on a phone | minor | Key field | The line wraps and the button takes the full width. |

not checked: a blind review with pictures. The eight space checks. A scripted axe run and a screen reader. 320 pixels and a tablet. The folder picker, which the client has to offer. The real server path, which only the fake server covers. A hovered row, and keyboard focus in a picture.
