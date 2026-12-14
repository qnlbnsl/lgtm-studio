# The Models page as one matrix

surface: The Models page in the guided first run and in service, project and repository Settings.

platforms: The desktop website at 1440 × 900 and 1024 × 900 pixels.
The phone website at 390 × 844 pixels.

status: The owner approved this design on 2026-12-13.
It is not built yet.
This file is the build contract until the build replaces it with the hand-over record.

reference: The reference record is in [the reference list](../references/models-page.md).
The approved mock is [mock.html](models-page/mock.html).
It runs from the file system with sample data.
It shows layout and behaviour.
It is not source to copy, because it uses its own sample model and its own markup.

| Picture | What it shows |
|---|---|
| [page-1440-light.png](models-page/page-1440-light.png) | The whole page with one cell selected. |
| [page-1440-dark.png](models-page/page-1440-dark.png) | The same page in the dark palette. |
| [panel-menu-light.png](models-page/panel-menu-light.png) | The model menu open on the first choice. |
| [panel-skipped-dark.png](models-page/panel-skipped-dark.png) | A skipped first choice and the choice that runs. |
| [panel-many-light.png](models-page/panel-many-light.png) | A selection of many cells with different orders. |
| [panel-project-light.png](models-page/panel-project-light.png) | A project choice with the action that inherits again. |
| [panel-empty-light.png](models-page/panel-empty-light.png) | The panel with nothing selected. |

## What the owner decided on 2026-12-13

1. The page opens on what runs. Guide is a second view behind a switch. Guide stays read only.
2. At a desk, a side panel replaces the editor dialog. Below 1,024 pixels the panel is a full sheet.
3. The step named “Apply to draft” is removed. Every edit changes the draft at once. One Save writes the draft atomically.
4. The screen says “order” and “fallback”. It does not say “ladder” or “rung”. Code and the contract keep their names.
5. A cell shows a short model name such as “Opus 5.5”. The launch identifier appears in the model menu.
6. The side panel uses a numbered chain of choices, as the mock shows.

The decisions of 2026-12-08 that remain in force are in [the design contract](../DESIGN.md) under “Models”.
A Guide cell is never a setting.
A group change never silently replaces an explicit work override.
The server decides eligibility. The website only displays it.

## Words on the screen

| Contract term | Word on the screen |
|---|---|
| Ladder | Order |
| Rung | Choice. The second and later choices are fallbacks. |
| Suggested ladder | Studio’s pick |
| Explicit work override | Own setting |
| Scope fallback or a rung rank above one | Falling back |

## The screen plan

| Region | Job | Part | Visible content | Empty state |
|---|---|---|---|---|
| Header | Name the page and its scope, and switch views. | A heading and a two-button switch. | “Models”, the scope line, “What runs” and “Studio’s guide”. | The loading line “Reading the models your agents offer…”. |
| Notices | Report save and conflict states. | The existing alert and status lines. | Save errors, an unknown save outcome, and changes made elsewhere. | Absent. |
| Scope controls | Constrain the preview. | The existing “On machine” and “Preview in project” selects. | Shown under the existing conditions only. | Absent. |
| Filter bar | Narrow the matrix. | A three-button switch and one quiet action. | “All work”, “Changed by you”, “Falling back today”, each with a count. | Counts of zero stay visible. |
| Matrix | Show what runs for every kind of work. | One table. | Five group rows, work rows, and Low, Medium and High complexity columns. | “Sign in to an agent to choose models.” with the link to agent sign-ins. |
| Side panel | Edit the order for the selection. | An aside at a desk. A sheet below 1,024 pixels. | Heading, status line, Order, Studio’s pick. | “Nothing selected” with three hints. |
| Save bar | Save or discard the draft. | A bar pinned to the bottom of the panel column. | The unsaved count, “Discard” and “Save”. | “No unsaved changes”. |
| Legend | Explain the marks. | One line under the matrix. | Harness tags, the marks, and the arrow. | Always present. |

The matrix and the panel sit side by side.
The panel is 344 pixels wide.
The row height is `--row`.
All colours, radii and type sizes come from `src/frontend/src/css/tokens.css`.
The page uses no literal colour.

## The matrix

The table’s accessible name is “What runs for each kind of work”.
Its column headers are “Kind of work”, “Low complexity”, “Medium complexity” and “High complexity”.

### Rows

| Group | Rows | Cells per row |
|---|---|---|
| Leads | Repository agent, Project lead, Team lead | One cell that spans the three complexity columns. |
| Builders | The nine work areas, with the labels in `model-policy.ts` | Three cells. |
| Test writers | “Any area” | Three cells. |
| Reviewers | “Any area” | Three cells. |
| Small jobs | “Commit and pull request messages” | One spanning cell. |

Each group has a header row.
The header row holds the group name as a button, the group’s rule text where one exists, and a count such as “27 choices · 3 changed”.
The rule text for Test writers is “Never the same model as the builder”.
The rule text for Reviewers is “Another vendor than the builder”.

The Leads group has one group slot in the contract and thirty work keys.
The Leads header row therefore also holds one spanning cell, labelled “All leads”, for the group slot.
Each lead row shows its own setting when it has one.
Otherwise it shows the group’s order in muted text, like an inherited project cell.
A “Show lead work areas” checkbox above the matrix adds nine area rows under each lead role.
Those rows behave like the lead rows.

### A cell

A cell is one button.
It shows, in fixed positions: the harness tag, the short model name, the effort, and “→” with the next choice.
The Models card uses the full width of the settings content, without the 860 pixel section limit.
The model name is never cut to a letter. When a cell is narrow it drops “→” and the next choice first, then shows the family word alone, such as “Sonnet”, “Opus” or “Sol”.
More than two choices add “+1”, “+2” and so on after the next choice.
An empty order shows “No model set”.

| Mark | Meaning | Source |
|---|---|---|
| Filled dot | The order differs from Studio’s pick at service scope. | `sameLadder` against `suggestedUpdates`. |
| Filled square | The order is set at this project or repository. | `local` holds a slot or an override. |
| Ring | The cell has an unsaved edit. | The draft’s edits. |
| “Falling back” | The saved preview does not use the first choice of this scope. | `resolution.rungRank` above one, or a scope fallback. |
| “Cannot run” | The saved preview has no selection. | `resolution.selection` is absent. |
| Muted text | The cell inherits from a lower scope, or a lead row inherits from its group. | No local value. |

The cell’s accessible name starts with `workLabel(key)`.
It continues with the model, the effort, the next choice, and the marks in words.
An example is “Builder · Server logic · Medium: Sonnet 5.5, High effort, then GPT-6.1 Sol, not saved yet”.
`aria-pressed` reports selection.

### Selection

A click on a cell selects that cell alone.
A second click on the only selected cell clears the selection.
A click with Control, Command or Shift adds or removes one cell.
A click on a row name selects the row’s cells. Its accessible name is “Select row: ” and the row label.
A click on a group name selects the group’s cells. Its accessible name is “Select all of ” and the group name.
Selection never crosses into cells that are hidden by the filter.
The Escape key clears the selection when no menu is open.
Arrow keys move focus between cells in the grid.

### Filters

“All work” shows every row.
“Changed by you” shows rows with a cell that differs from Studio’s pick.
At project or repository scope it reads “Set for this project” or “Set for this repository”.
“Falling back today” shows rows with a cell marked “Falling back” or “Cannot run”.
A row that matches keeps all its cells. Cells that do not match are dimmed.
The quiet action on the right reads “Use all of Studio’s picks” at service scope and “Inherit everything” elsewhere.
It opens the existing confirmation dialog, which lists what will be removed.
That dialog’s button reads “Reset” or “Inherit”, and it changes the draft.

## The side panel

The aside’s accessible name is “Selected work”.
It stays open while the selection changes.

### Heading and status

The first line is muted context: the group and the complexity.
The second line is a level-two heading: the work area, the lead role, “Test writer”, “Reviewer”, or the count such as “27 kinds of work”.
A “Close” button clears the selection.

The status line has one statement and at most one action.

| Scope | State | Statement | Action |
|---|---|---|---|
| Service | Equal to Studio’s pick | “Matches Studio’s pick” | None. |
| Service | Different | “Differs from Studio’s pick” | “Reset”, named “Reset to Studio’s pick: ” and the work label. |
| Project or repository | Local value | “Set for this project” or “Set for this repository” | “Inherit from ” and the source scope’s name. |
| Project or repository | No local value | “Inherited from ” and the source scope’s name, then “An edit sets it for this project only.” | None. |
| Any | A work override over a group slot | “Own setting, apart from its group” | “Use group default”, named “Use group default: ” and the work label. |

“ · not saved yet” follows the statement while the selection holds an unsaved edit.
“Inherit” changes the draft at once.
The panel then shows the inherited order and names its source scope, which is the preview before Save.

### Order

The section heading is “Order” with the hint “Studio starts the first one that can run”.
The list is an ordered list named “Order”.
Each choice is one card on a vertical line with its number in a circle.

| Part | Behaviour | Accessible name |
|---|---|---|
| Model button | Shows the harness tag, the short model name and a chevron. Opens the model menu. | “Choice 1: Sonnet 5.5 on Claude Code. Change model” |
| Effort | A segmented control with the efforts the server offers for this model. The label “Effort” sits before it. | Group “Effort, choice 1”. Each button reports `aria-pressed`. |
| Move up, Move down, Remove | Icon buttons. Visible on pointer hover and on keyboard focus within the card. Always visible where the device has no hover. | “Move choice 1 up”, “Move choice 1 down”, “Remove choice 1” |
| Status | “Runs now” or “Skipped”, on the right of the effort line. | Plain text in the list item. |
| Detail line | The machine and account under the choice that runs. The reason under a skipped choice. | Plain text. |

A model with a fixed effort shows “Fixed effort” in place of the control.
An effort the server does not allow is disabled and carries the server’s reason as its title.
“Add a fallback” ends the list. It appends the first allowed model that the order does not hold yet, at Medium effort where offered.
The order holds at most 32 choices, as today.
Focus follows a moved choice.
After a removal, focus moves to the previous choice’s model button.
The build may add dragging by a handle. The three buttons remain for the keyboard.

### Runs now and skipped

The saved preview for the work key supplies “Runs now”.
The choice at `resolution.rungRank` gets the filled number and “Runs now”.
Its detail line reads “On ”, the machine name, “ · account ”, and the sign-in.
Each rejection in the preview marks its choice “Skipped” with the server’s detail text.
When the preview fell back to another scope, a warning box above the list names the skipped scope, its reason and the scope in use.
When the preview has no selection, an error box reads “Nothing in this order can run. Sign in to an eligible agent or add a choice that can run.”

A preview describes saved settings only.
When the selected cell has an unsaved edit, no choice shows “Runs now”.
The section then shows “Save to check what runs.”
A choice that the server’s editor choices mark as not allowed still shows “Skipped” with the server’s reason.
A selection of several cells shows no “Runs now” status.

### The model menu

The menu has the role `menu` and the name “Model for choice 1”.
Each item has the role `menuitemradio`.
Items are grouped under each signed-in harness name.
An item shows the short model name, the launch identifier in the monospace face, and a check when current.
An item carries the tag “Studio’s pick” when the Guide’s best choice for this work on that harness is this model.
A model the server does not allow is disabled. Its second line gives the server’s reason in place of the identifier.
A saved model that the server no longer offers stays listed as current with “Saved choice, currently unavailable”.
Choosing a model keeps the current effort when the model offers it. Otherwise it takes the nearest offered effort.
For a selection of several cells, a model is allowed only when the server allows it for every selected work key.
The menu opens under the button, or above it when the space below is too short.
Arrow keys move between items. Escape closes the menu and returns focus to the button. A click outside closes it.

### Short model names

`model-policy.ts` gains `modelName(harness, modelId)`.
It returns the display name from the harness catalog when the catalog has one for that identifier.
Otherwise it derives one: it drops a leading vendor word, writes a version as digits with a point, and capitalises words.
“claude-opus-5-5” becomes “Opus 5.5”. “gpt-6.1-sol” becomes “GPT-6.1 Sol”.
An identifier it cannot read is shown unchanged.
The contract has no display-name field today. Adding one is a later contract change.

### Studio’s pick

The section heading is “Studio’s pick” with the hint “Best rated model and effort per harness”.
It has one line for each signed-in harness: the tag, the model, the effort, and “Provisional” where the Guide says so.
A harness without an evaluation shows “Not evaluated”.
“Use first” moves that choice to the top of the order and removes any duplicate. Its accessible name is “Use first: ” and the harness name.
The line shows “First” with a check when the order already starts with it.
For a selection whose Guide cells differ, the section shows “Studio’s pick differs across this selection.” and no buttons.

### Editing several cells

One edit applies to every selected cell.
When the selected cells hold different orders, a warning box with the role `status` says so.
Its text is “These have different orders today. An edit replaces all 3 with the order below, which starts from Builder · Server logic · Low.”, with the real count and work label.
The contract write for a cell is its group slot, unless the cell already holds a work override at this scope.
Lead rows always write a work override. “All leads” writes the group slot.
A selection that includes cells with their own setting lists them under “Kept as they are”.
A checkbox “Also replace these” includes them. It is off by default.

## Saving

Edits accumulate in the existing draft through `model.stage`.
`compactEdits` keeps one edit for each key.
An edit that returns a cell to its saved value removes that cell from the draft.
The save bar shows the count of unsaved cells, “Discard” and “Save”.
Its status line has the role `status`.
After a save it reads “Model choices saved.”
“Discard” asks for confirmation when the draft has edits.
The existing guards stay: leaving the scope asks first, a failed save keeps the draft, an unknown outcome keeps its request, and a change elsewhere offers the review dialog.
“Compare with Studio’s suggestions”, the conflict review and “Acknowledge list version” keep their behaviour.
Their dialogs show each order as a read-only chain in the new style.
A viewer is read only when the server refuses the write with a permission error, as today.
A read-only viewer sees the matrix and the panel without edit controls.

In the guided first run, the save bar becomes the guided footer.
It holds “Back”, and “Save and continue” or “Keep defaults and continue”, with the existing rules.
“Continue without changing models” appears under its existing conditions.

## Studio’s guide

The second view uses the same rows and columns.
Its table’s accessible name is “Studio’s guide for each kind of work”.
A segmented control picks one signed-in harness.
Each cell shows the evaluated model and effort, “Provisional”, “Not evaluated”, or “Unavailable now” beside the evaluated winner.
A cell is plain content. It is not a button and takes no selection.
A Guide cell is one line at the matrix row pitch: the model, the effort, and a mark for “Provisional”.
No cell holds a control. A cell’s evidence summary is its title and its accessible description.
The side panel holds the list version and the list’s evidence note, in one disclosure.
The panel explains that Guide is the evaluation and that “What runs” changes what Studio launches.
The list version and its evidence note sit in the bar above the Guide matrix.

## Narrow screens

Below 1,024 pixels the panel is a sheet through the shared Dialog.
The sheet opens when a selection is made, and closing it clears the selection.
Its accessible name is the panel heading. Its footer holds “Done”.
The save bar stays pinned to the page.
Below 760 pixels the matrix shows one complexity column at a time.
A “Low”, “Medium”, “High” switch above the matrix picks the column.
Spanning cells stay visible for every choice of column.
Targets are at least 44 pixels on a phone.
The page has no horizontal scrolling at 390 pixels.
The owner has approved the sheet. The single-column matrix is the designer’s proposal and is checked at the preview.

## Deployment modes

The matrix and the panel are the same in all four modes.
The machine and account in “Runs now” come from the preview, as [the design contract](../DESIGN.md) describes under “Machine scope in each deployment mode”.
“On machine” appears only when more than one client is online.

## States to check

| State | Expectation |
|---|---|
| No signed-in harness | The matrix shows its empty state. The guided footer still continues. |
| Loading | The header shows the loading line. The matrix shows skeleton rows. |
| Saving | The whole fieldset is disabled and busy. |
| A long work label | It truncates in the row header with the full text as its title. |
| A long model identifier | It truncates inside the menu item. |
| Thirty-two choices | The panel scrolls. The save bar stays pinned. |
| A model that is unavailable now | The choice is kept and marked “Skipped” with the reason. |
| Every choice unavailable | The cell reads “Cannot run”. The panel shows the error box. |
| A draft, then a filter | The unsaved count stays visible. |
| A change made elsewhere | The alert and the review dialog appear as today. |
| Light and dark palettes | All marks keep a contrast of at least 4.5 to 1 against their background. |

## Files

| File | Change |
|---|---|
| `src/frontend/src/screens/model-defaults.tsx` | Rebuilt. It may be split into files under `src/frontend/src/screens/models/`. |
| `src/frontend/src/css/models.css` | Rebuilt from tokens. |
| `src/frontend/src/model-policy.ts` | Gains `modelName` and the pure helpers the matrix needs. |
| `src/frontend/src/server/model-defaults.ts` | Unchanged unless the draft needs a small addition. |
| `src/frontend/e2e/model-defaults.spec.ts` and `model-defaults.test.ts` | Rewritten walks and helper tests. |
| `src/frontend/e2e/real-server/models.spec.ts` | Updated to the new controls. |
| `src/contracts/` and the Go server and client | Not changed. |
