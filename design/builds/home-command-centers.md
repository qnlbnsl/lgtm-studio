# Home as command centers that people build

surface:    app screen
reference:  the approved mock, screen 3, in `design/builds/addons-and-home/mock.html`, and its references in `design/references/addons-and-home.md`. Taken from them: tabs for several dashboards with a tab that adds one (Twenty), a side panel that lists widgets with "Add" while Home stays visible (Asana), and the author under each widget's name (Jira). The three sizes follow the widgets on an iPhone.
state:      built on 2026-12-14 from the specification `docs/specs/2026-12-14-addons-home-and-fonts-ui.md`, section "Home", and fixed the same day after the review R3 (task T6b).

## The plan

| # | Region | Container | Columns of four | Rows in the first viewport | Empty state |
|---|---|---|---|---|---|
| 1 | Command center tabs | row of links, then "New" | the whole width | one row; it scrolls sideways inside itself on a phone | only "Default" |
| 2 | "Arrange" or "Done", and "Widgets" with its count | two buttons at the end of the tab row | none | one row | "Arrange" is disabled with no widget |
| 3 | Recent repositories and the phone offer | the existing rows of Home | the whole width | one row each, on "Default" only | "Add repositories" |
| 4 | Scope | chips, then "Change scope" on every command center but Default | the whole width | one row | "All repositories" and "Every type" |
| 5 | Needs attention | table with filters | 2 or 4 | every open request | "No open requests." or the filter's own line |
| 6 | Agents waiting on you, Coming up, Working now | list | 1, 2 or 4 | every sample row | "Nothing to show yet." |
| 7 | Usage, Spend by repository | bars | 1, 2 or 4 | every bar, two when Small | "Nothing to show yet." |
| 8 | An add-on's view | figure, list or table from its view | 1, 2 or 4 | every sample row | "Nothing to show yet." |
| 9 | The "Widgets" panel | side panel, 344 pixels | beside the grid; over it, as a modal dialog, below 760 pixels | the widgets on this command center, then the others | "None yet." and "Every widget you have is on this command center." |
| 10 | No command center | a line and "New" | the whole width | one row | "No command centers to show." |

main offset: 0. The tab row starts at the top of the pane.
navigation: the tab row. Each tab is a link to `/home?center=<key>`, so a command center has its own address.
parts:      tabs are the website's own `Tabs`, menus are its `Menu`, and errors use its toasts. Icons come from the website's Lucide set. Dragging to move is `@dnd-kit/dom` 0.5.3 with `Sortable` and a handle. Resizing by the corner uses pointer events.
motion:     after a drop, a move, a resize or a size button, the widgets settle from their old places with `--motion-fast` and `--ease`, and do not move under reduced motion. The token may be written in seconds or milliseconds; it is turned into milliseconds before it reaches the browser. Grabbing a corner finishes any settle first.
feedback:   every result shows in place. A failed save puts the layout back and says why in a toast. Until the first snapshot arrives, the page says "Loading command centers."
captured:   1440 by 900 and 390 by 844, light and dark, on sample data: `T6-home-desktop-light.png`, `T6-home-desktop-dark.png`, `T6-home-phone-light.png` and `T6-home-phone-dark.png` in `design/builds/addons-and-home/`. The dark pictures have the "Widgets" panel open with "Working now" added.
worst case: `?data=worst` at 1280 by 800 with "Arrange" on and the panel open. Long request titles and repository names are cut with an ellipsis, and nothing scrolls sideways. At 400 pixels wide in "Arrange", nothing scrolls sideways either.

## Behaviour

| Subject | What it does |
|---|---|
| Tabs | "Default" first, then each Dashboard add-on that is on with "by" and its author, then each command center the person made with "by you". A tab whose add-on is off is gone, and its layout is kept by the server. |
| New | Makes an empty command center named "My command center", or "My command center 2" and so on, opens it and opens the "Widgets" panel. |
| Sizes | Small is one column of four, Medium two and Large four. On a phone the grid has two columns: Small takes one, and Medium and Large take both. A widget offers only the sizes its registry record lists. |
| Arrange | Widgets at rest carry no controls. While arranging, each widget has a handle, "Move earlier", "Move later", S, M and L with sizes it does not offer disabled, "Remove", and a corner to drag. "Done" ends it, and so does a change of tab. |
| Drag | Starts only from the handle. The widget stays at half opacity and a copy at half opacity follows the pointer, with no shadow. A 2-pixel line in the primary colour marks the landing place: at the side of a widget, or above or below a widget as wide as the grid. Nothing moves until release. Escape puts it back. |
| Keyboard | Space or Enter on the handle picks the widget up, the arrow keys choose a place with the same line, and Space or Enter drops it. "Move earlier", "Move later", S, M, L and "Remove" are buttons. dnd kit announces each step with texts from the catalog. |
| Corner | A 24-pixel target. Dragging it snaps the widget to the nearest size it offers while the pointer moves, and saves on release. On a phone, where Medium and Large both fill the row, dragging the corner 48 pixels down asks for Large and 48 pixels up asks for Medium. A drag the browser cancels, or one that loses the pointer, puts the widget back and saves nothing. |
| Needs attention | Today's table with every column, the one-hour amber age, search, the type segments, the Repository and Project filters, "Show answered", rows that open in place and the phone layout. It opens with the longest wait first, and every column title sorts it. Where the phone layout hides the column titles, a "Sort" menu offers the same columns and the two directions, and its name says the current order. Answered rows join the same order with no group row. Medium shows Title, Type and Waiting. With the panel open, it drops Repository, Project and Agent. A command center's scope narrows the requests, the type segments and the filter menus. Each command center keeps its own search and filters; they start empty on each tab. The filter counts still count open requests only, even with "Show answered" on, as the old Home did. |
| Hidden widgets | A placement whose add-on is off is not drawn and keeps its place in the saved list. The panel lists it among the placed widgets with "Add-on off", so it can be removed. |
| Change scope | A dialog with a box for each repository and each request type. No box chosen means all of them. "Save scope" saves through `saveCommandCenter` with the layout. Default holds everything and has no "Change scope". |
| Widgets panel | Beside the grid on a desk, where the page stays usable. Below 760 pixels it covers the page, so it is a modal dialog: the page behind it is inert and Tab wraps inside it. Escape closes it from any control inside, and focus goes back to "Widgets". |
| Small bars | A Small widget with bars shows the first bar's value as a figure, with its label as the line. A Medium list shows at most five rows unless its view sets a limit. |
| Saving | Each change saves the whole ordered list and the scope through `saveCommandCenter`. Saves for one command center go one at a time. A change made while a save runs waits, and only the latest waiting change is sent next. The change shows at once as a draft. The draft ends when the server's copy matches it, or at the first copy the watch brings after the last save was answered, so a layout saved later elsewhere is never hidden or overwritten by a stale draft. A failed save drops the draft only when no newer change is waiting. |
| No Home service | A server without the Home service shows "Default" with "Needs attention" alone, as Home was before, with no "New", "Arrange" or "Widgets". |
| Loading | Until the first snapshot arrives, Home shows that same layout with the buttons disabled, the bar marked busy, and the line "Loading command centers." |
| No command center | A snapshot with no command center, or with every one hidden, shows "No command centers to show." and "New". |
| Removal | After "Remove" in Arrange, focus goes to the handle of the next widget, or the one before it, or to "Done" when none is left. |

## Differences from the mock

| Mock | Build | Why |
|---|---|---|
| The filter bar of "Needs attention" shows on "Default" only. | It shows on every command center and at both sizes. | The specification keeps today's filters. |
| No Project filter, no "Show answered" and no Stage column. | All three are there. | The specification keeps today's columns and filters. |
| With the panel open, "Needs attention" shows Title, Type and Waiting. | It shows Title, Type, Stage and Waiting. | The assignment drops Repository, Project and Agent only. |
| "Change scope" on Release watch and on a new command center. | Built as a dialog with a box for each repository and each request type. | The contract saves both lists; the specification does not say more. |
| "New" disappears after one command center is made. | "New" stays, and each new one gets the next free name. | Nothing in the specification limits the number. |
| A puzzle icon beside an add-on widget's source, and "home" and "grid" tab icons. | "package", "house" and "layout-dashboard". | The website's Lucide set has no puzzle icon, and the icon file is generated. |
| Arrange buttons of 20 pixels. | 24 pixels. | The smallest target the design contract allows. |
| Bars with no track. | Bars on the sunken track, as the project command center draws them. | The track shows what 100 percent is. |
| A coloured dot alone marks a row's state. | The dot has a tooltip and a word for a screen reader. | Status is never colour alone. |
| The panel has no search. | A search appears past 12 widgets. | The list may hold a thousand widgets. |
| No sort control on a phone. | A "Sort" menu beside the filters. | The phone layout hides the column titles, which are the only other way to sort. |
| "Arrange" and "Widgets" always show their words. | Below 520 pixels they show their icons, and the words stay for a screen reader. | The tab row keeps room on a phone. |
| Recent repositories are chips. | They are Home's existing buttons, and the phone offer stays. | Existing Home behaviour and its tests. |

not checked: a blind review. A placed widget whose add-on is off, in the panel, because no sample center places one. A snapshot with no command center, which the sample engine cannot produce; the unit test of `pickCenter` covers the choice. A widget whose add-on is off in the browser. The `ui-test` space and access scripts, which the repository does not have; the Playwright spec checks sideways scroll, focus after Add and Remove, Escape, and keyboard dragging instead. A thousand add-ons, very long widget names and no add-ons at all, because the sample engine has no such fixture and the assignment keeps the engine as it is. A screen reader reading dnd kit's announcements. A real server, which does not offer the Home service yet. Touch dragging on a phone.
