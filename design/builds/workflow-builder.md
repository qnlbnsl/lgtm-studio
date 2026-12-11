# The workflow builder implementation

surface: The Workflows list and the full-width workflow editor.

platforms: The desktop website at a desk, and the phone website for review.

reference: [The reference record](../references/workflow-builder.md) names incident.io and Plane.
The approved handoff supplied the screen plan.
The owner approved its four decisions on 2026-12-11.

## The screen plan

plan: Workflows remains inside the Settings shell.
Opening a workflow uses the full content width beside the application sidebar.
The editor keeps its own draft across four tabs.

| Screen and region | Job | Container | Reason | Visible rows at the target size | Empty state |
|---|---|---|---|---|---|
| List heading | Name the page and create an override. | None. | The heading has one primary action. | One heading. | The shipped workflow remains available. |
| Places | Show precedence, usage, versions, age, and health. | A table. | Every row has the same facts. | About 14 two-line rows at desktop height. | The shipped row and the server-copy action remain. |
| Folder | Change the server's workflow folder. | A setting row and dialog. | It changes one setting. | One row. | An unavailable folder is shown as a dash. |
| Editor tabs | Switch views and save the draft. | The shared tab row. | All four views edit or inspect one definition. | One row on desktop. | Loading hides the save controls. |
| Navigator | Select phases and blocks. | A grouped list. | The workflow has a fixed file order and two scopes. | About 25 ordinary rows on desktop. | No phases and Add phase. |
| Phase properties | Edit the name, scope, lane, and first phase. | A property grid. | These are short properties of one phase. | Two property rows on desktop. | No phase selected. |
| Instructions | Edit the document given to the lead. | The shared code editor. | Instructions are the main document. | At least 16 instruction lines. | A procedural placeholder. |
| Blocks | Open the parts of a phase. | A list. | Each block has a role and instructions. | Up to 32 rows, with scrolling. | The implicit lead block is described. |
| Moves out | Edit destinations, labels, actors, and gates. | A table with an inline form. | Every move has the same properties. | Usually one to three rows. | A terminal or unreachable-phase sentence. |
| Arrives from | Open incoming move sources. | An inline list. | Incoming moves are references. | A wrapped line. | Nothing moves here. |
| Map | Inspect lanes, scopes, and moves. | A chart with buttons over an inline vector image. | Positions follow lane and scope. | All ordinary phases. | No phases. |
| Loop settings | Edit the draft's execution rules. | Shared setting rows. | Each setting has one control. | One column. | The contract supplies the settings shape. |
| History | Open an older version as a draft. | A table. | Versions share a saved time and action. | Up to 20 versions. | The shipped workflow has no local versions. |

The list's target main offset is 0.16 of a 900-pixel viewport.
The editor's target main offset is 0.09 of that viewport.
These offsets have not been measured by the coordinator's gate.

## The captures and visual findings

captured: The final captures are in [workflow-builder](workflow-builder/).
The initial eight captures have been replaced.
The demo set has 46 captures.
The stress set has 50 captures.
Field and Dusk were set through `data-theme`.
Every capture uses the real frontend and the workflow contract.
The demo uses the separate mock process.
The stress set uses the in-page sample with `?data=worst`.

The following demo states have both light and dark captures at 1440 × 900 and 390 × 844.
The filename ends with the width and the theme, such as `list-1440-light.png`.

| Filename prefix | State shown |
|---|---|
| `list` | The precedence list, usage, saved times, validity, and the broken override. |
| `phases` | Build selected, with its real instructions, properties, and outgoing arcs. |
| `settings` | The draft's loop settings. |
| `history` | The server's four kept versions. |
| `block` | The Threat model block of the payment workflow. |
| `problems` | The payment workflow's one problem in the open popover. |
| `move-edit` | An outgoing move edited inside its phase. |
| `unsaved` | A changed draft, including the phone's bottom save bar. |
| `readonly` | The shipped Build phase and its copy action. |

Map has light and dark captures at 1440 × 900.
Map is hidden below 860 pixels, so there is no phone Map capture.
The phone navigator has separate `navigator-390` captures in both themes.
The list, Phases, and Map also have light and dark captures at 1000 × 900.

The list now uses the shared Settings content pane and its 900-pixel maximum width.
At 1100 pixels and below, usage, version, and saved time move below the workflow name.
The phone keeps its row menu visible.
The phone's heading follows the Settings navigation without an empty grid row.
The phase header shows only the saved name.
It adds no computed phase number.
The scope and lane controls size to their content.
A single-line move row uses the density's row token.
Changing the selected phase or block resets the detail to its heading.
Fresh saved times use the existing Just now branch of the relative-time helper.

The selected phase's outgoing arcs use a 28-pixel gutter.
Each arc connects the measured source and target rows.
Forward arcs are solid.
Back arcs are dashed.
A gate mark sits on its own arc near the target.
The Build to Verify arc carries the Tasks done lock.
Expanded blocks and wrapped names are included in the row measurements.

Map gives every move its own horizontal track.
The endpoint gutters stay outside the phase boxes.
Labels use separate tracks rather than sharing the same midpoint.
Gate and owner marks stay on the route, including moves between scope bands in an invalid draft.
The ordinary nine-phase diagram fits at 1440 pixels.
The diagram can scroll horizontally at a narrow desk width.
Hovering or focusing a phase fades unrelated moves.

## The shared parts and deployment modes

parts: Tabs, menus, dialogs, empty states, and the resize handle come from the shared interface module.
The navigator uses the shared resize primitive with bounds of 240 and 400 pixels.
The list-specific resizer cannot express those bounds.
Instructions use the existing code editor.
Setting rows, sections, and switches come from the service settings screen.
The stepper is shared with the project's Workflow settings.
The problems menu wraps the server's sentences.
Map uses an inline Scalable Vector Graphics (SVG) diagram.
No dependency was added.

The sample and a connected server use the same workflow screens.
All four deployment modes use the same scope precedence and routes.
Workflow editing has no machine selector.
The project's Workflow settings retain their existing save behavior.

motion: The screen adds no animation.
The shared controls retain their press feedback.

## The worst-case inspection

worst case: The stress set was inspected at 1440 × 900, 1000 × 900, and 390 × 844 in both themes.
The list contains 60 repository overrides.
The list's filter appears and filters by workflow or repository name.
The 64-character repository name wraps inside its cell.
The 82-character phase name wraps in the navigator.
The selected workflow has 14 phases and 40 moves.
A phase with nine outgoing moves keeps its moves beside the instructions.
A phase without outgoing moves shows its warning.
The phase with 32 blocks disables Add block.
The one-letter block Q can be opened.
The instruction meter warns at 23.9 kibibytes.
At 24.1 kibibytes, it shows Too long and the workflow cannot be saved.
History contains 20 kept versions.
The stress Map scrolls vertically so its labels and nodes remain readable.
The page itself has no horizontal overflow at the inspected widths.

The stress filenames start with `worst-`.
They include `list`, `phases`, `map`, and `map-bottom` at desk widths.
The phone also has `navigator` captures.
The 1440-pixel and phone sets also include `blocks`, `block`, `near-limit`, `over-limit`, `moves`, `no-moves`, and `history`.

## Verification and remaining coordinator checks

gate: run by the coordinator.

fingerprint: The list uses the application's table and Settings content pane.
The editor uses the project-style tab row and the Field and Dusk tokens.
All new screen classes use the `wfb-` prefix.
The old sample editor and its local storage paths are removed.

access: run by the coordinator.

review: run by the coordinator.

Confirmed live on 2026-12-11:

- The frontend typecheck passes.
- The frontend production build passes with the existing large-chunk warning.
- The whole-repository typecheck passes.
- Both workflow browser specifications pass on desktop and phone.
- The compact-control regression failed before the fix.
- The cross-scope gate-placement regression failed before the fix.
- The phase-selection scroll regression failed before the fix on both sizes.
- The move-editor test waits for the chosen phase before filling its form.
- No real-server browser specification opens the Workflows list or editor.

The earlier Stall watch discovery failure did not reproduce.
The server fixture and browser fixture are identical to their bodies on `dev`.
The discovery transport and Settings synchronization source are unchanged from `dev`.
A disposable `dev` snapshot passed 13 desktop Stall watch runs, including ten at 12-worker parallelism.
The `dev` specification skips its phone cases.
This branch passes Stall watch on both desktop and phone.
No speculative fixture change was made.
The cause of the earlier transient connection failure remains unconfirmed.

not checked: The coordinator's space gate, access gate, and blind review have not run.
Optional instruction-grammar highlighting remains deferred.

## Presentation choices for the owner

Long navigator names wrap so their complete text remains available.
The owner can choose truncation after inspecting the stress captures.
The shipped phase names retain their embedded numbers.
No second number is computed in the detail header.
The stress Map uses scrolling rather than compressing 40 labelled moves into one viewport.
