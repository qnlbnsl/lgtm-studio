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
| Instructions | Edit the document given to the lead. | The shared code editor. | Instructions are the main document. | At least 16 instruction lines. | A persistent syntax hint. |
| Blocks | Open the parts of a phase. | A list. | Each block has a role and instructions. | Up to 32 rows, with scrolling. | The implicit lead block is described. |
| Moves out | Edit destinations, labels, actors, and gates. | A table with an inline form. | Every move has the same properties. | Usually one to three rows. | A terminal or unreachable-phase sentence. |
| Arrives from | Open incoming move sources. | An inline list. | Incoming moves are references. | A wrapped line. | Nothing moves here. |
| Map | Inspect phase order, scopes, and moves. | Two horizontal bands over an inline vector image. | Each scope follows file order. | Both demo rows and the legend fit at 1440 × 900. | No phases. |
| Loop settings | Edit the draft's execution rules. | Shared setting rows. | Each setting has one control. | One column. | The contract supplies the settings shape. |
| History | Open an older version as a draft. | A table. | Versions share a saved time and action. | Up to 20 versions. | The shipped workflow has no local versions. |

The list's target main offset is 0.16 of a 900-pixel viewport.
The editor's target main offset is 0.09 of that viewport.
The measured offsets are recorded in the gate matrix below.

The Map layout was revised on 2026-12-11.
Project and Each sprint each have one horizontal phase row in file order.
Board lanes appear as muted captions below the nodes.
Neighbouring forward moves use short straight arrows.
Every forward move has a visible label above its arrow.
Long labels are shortened to about 16 characters with an ellipsis.
The accessible name retains the full label.
Neighbour spacing fits a short label.
A band with more than 12 moves shows only the selected or focused phase’s moves and neighbour arrows.
The legend names the phase whose moves are shown.
Other forward moves arc above the row.
Back moves arc below the row with dashed lines.
Each arc has its own track.
Tracks are 20 pixels apart.
Shorter arcs occupy the inner tracks.
Labels are centred on their horizontal runs with opaque backgrounds.
Vertical legs detour around other move labels.
Gate and owner glyphs precede the label on the same run.
Owner glyphs use the warning colour.
A move between scopes uses a vertical connector at its source column between the bands.
Its accessible name also names the destination.
Each band's height follows its row and tracks.
The legend occupies one line above the scroll container.
Both demo bands fit vertically at 1440 × 900.
Their wider labels can require sideways scrolling.
Wider rows scroll sideways inside the Map.
Band labels stay at the left edge during sideways scrolling.
The scroll sentence appears only when the Map overflows.
Selection uses a two-pixel border.
Every node remains a button in file order.
Enter opens its phase on Phases.
Hovering or focusing a node fades unrelated moves to 30 percent.
These rules are the same in all four deployment modes.

## The captures and visual findings

captured: The final captures are in [workflow-builder](workflow-builder/).
The initial eight captures have been replaced.
The demo set has 50 captures.
The stress set has 54 captures.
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
| `problems` | The payment workflow’s one problem in the open panel. |
| `problem-move` | The actionable gate-scope problem beside the offending move. |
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

The selected phase's outgoing arcs use a 36-pixel gutter.
Each arc has two horizontal stubs and a vertical bracket.
Nine outgoing moves occupy separate lanes inside the gutter.
The Phases tab has its own legend.
Each arc connects the measured source and target rows.
Forward arcs are solid.
Back arcs are dashed.
A gate mark sits on its own arc near the target.
The Build to Verify arc carries the Tasks done lock.
Expanded blocks and wrapped names are included in the row measurements.

The Map captures show the revised two-row layout.
The selected Build phase has no check mark over its name.
The full demo loop and legend remain above the bottom of the 900-pixel viewport.
At 1000 pixels, sideways scrolling stays inside the Map pane.
The stress set also includes captures of the far right of the diagram.

## The shared parts and deployment modes

parts: Tabs, menus, dialogs, empty states, and the resize handle come from the shared interface module.
The navigator uses the shared resize primitive with bounds of 240 and 400 pixels.
The list-specific resizer cannot express those bounds.
Instructions use the existing code editor.
Setting rows, sections, and switches come from the service settings screen.
The stepper is shared with the project's Workflow settings.
The problems menu names each move's source, destination, and label.
The selected phase also shows its problem inline.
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
The phase with nine outgoing moves has nine complete navigator brackets.
A phase without outgoing moves shows its warning.
The phase with 32 blocks disables Add block.
The one-letter block Q can be opened.
The instruction meter warns at 23.9 kibibytes.
At 24.1 kibibytes, it shows Too long and the workflow cannot be saved.
The message gives the number of bytes to remove from the phase or its blocks.
History contains 20 kept versions.
The stress Map scrolls sideways for its wider row.
It also scrolls vertically when its 40 moves require more tracks than fit in the pane.
The page itself has no horizontal overflow at the inspected widths.

The stress filenames start with `worst-`.
They include `list`, `phases`, `map`, `map-bottom`, and `map-right` at desk widths.
The phone also has `navigator` captures.
The 1440-pixel and phone sets also include `blocks`, `block`, `near-limit`, `over-limit`, `moves`, `no-moves`, and `history`.

## The earlier space and access gates

gate: Confirmed live on 2026-12-11, seven of twelve space runs exit zero.
The remaining five runs report only the intentional empty areas explained below.
Every plan and raw report remains in the external task gate bundle.
No new waiver was added.

The matrix reports finding counts.
An access count of zero means the scripted run exits zero.
A space count above zero means the run exits one.

| Data and page | Viewport, in pixels | Declared main offset | Measured main offset | Space findings | Access findings |
|---|---|---|---|---|---|
| Demo list | 1440 × 900 | 0.16 | 0.160 | 3 | 0 |
| Demo list | 1000 × 900 | 0.16 | 0.181 | 3 | 0 |
| Demo list | 390 × 844 | 0.16 | 0.239 | 2 | 0 |
| Stress list | 1440 × 900 | 0.16 | 0.160 | 1 | 0 |
| Stress list | 1000 × 900 | 0.16 | 0.181 | 1 | 0 |
| Stress list | 390 × 844 | 0.16 | 0.239 | 0 | 0 |
| Demo Phases | 1440 × 900 | 0.09 | 0.091 | 0 | 0 |
| Demo Phases | 1000 × 900 | 0.09 | 0.091 | 0 | 0 |
| Demo Phases | 390 × 844 | 0.09 | 0.105 | 0 | 0 |
| Stress Phases | 1440 × 900 | 0.09 | 0.091 | 0 | 0 |
| Stress Phases | 1000 × 900 | 0.09 | 0.091 | 0 | 0 |
| Stress Phases | 390 × 844 | 0.09 | 0.173 | 0 | 0 |

The demo list contains four rows.
All four rows and the folder control are visible.
The gate counts the empty area below them once for the main landmark and again for its content pane.
The Settings navigation has a finite set of destinations.
The gate counts its empty area separately at both desk widths.
Adding filler or stretching these rows would contradict the compact table and shared Settings shell.
These are written exceptions, rather than suppressed findings.
The external hand-access report names each selector and its measured gap.

The scripts report the Compact tokens as a 30-pixel row, a 28-pixel control, and a 10-pixel inset.
The phone uses the shared larger controls where required.
Its workflow navigator, disclosure buttons, back button, and action menus have 44-pixel targets.

The supplied space and access modules export functions without command-line entry points.
A scratch runner calls those exports with the supplied plans and real repository state.
The scripts and their assets were copied unchanged into a scratch folder.
Playwright, axe-core, Ajv, pngjs, and pixelmatch were installed there.
No repository or plugin dependency was changed.
The browser wrapper accepts the local development certificate.
The reports identify the measured working tree as based on commit 97173317.
Two walks interrupted by a development reload were repeated after the last source edit.
Their final runs pass.

fingerprint: The measured row, control, and inset tokens match Compact.
The list retains the shared table and Settings content pane.
The editor retains the shared tab row and the Field and Dusk tokens.
Workflow-specific classes keep the wfb- prefix.
The shared shell changes provide a real main landmark and working skip link.
The closed phone drawer is inert.
The instruction editor uses the existing shared editor.
No dependency was added to the repository.

access: All twelve final scripted access runs exit zero.
Each run has zero findings and zero checks left unrun.
Every forward focus walk wraps back to its start.
The longest walk visits 191 controls.
The scripts still label criteria as partial or not tested when human judgment is needed.
The manual checks and their limits are recorded below.

review: run by the coordinator.

## The earlier manual access checks

Confirmed live on 2026-12-11, the browser checks exercised the following behavior at 1440 and 390 pixels.
The external bundle retains the keyboard results and visual evidence.

- Enter opens New workflow.
  Tab and Shift+Tab stay inside its dialog.
  Escape returns focus to New workflow.
- Navigator arrows expand blocks, select a block, return to its phase, and collapse it.
  Home and End select the first and last phases.
  Alt+Up and Alt+Down reorder a phase and keep focus on it.
- Go to moves focuses the Moves out heading.
  Tab visits every field in the add row.
  Enter adds a complete move and focuses its destination.
  Empty destinations and labels prevent adding a move.
- The problems menu opens with Enter.
  Its item names the phase and move.
  Arrows focus its item.
  Escape returns focus to the problems button.
- Shift+Tab leaves the instruction content and its scroller.
  The scroller has its own visible focus ring.
- The list menu opens with Enter and accepts arrows.
  Escape restores focus after the selected item receives focus.
  The folder dialog also returns focus when closed.
  An empty workflow name prevents Create.

The review inspected reflow, increased text spacing, forced colors, and reduced motion captures for all twelve plans.
The selected long phase was also checked at 320 pixels with increased text spacing and forced colors.
Its full title remains available.
The stress fixture's trailing dots are part of its actual name.
The editor accepts landscape orientation without page overflow.
The page has no audio, video, timed task, or interaction animation to evaluate.
The workflow shortcuts use modifier keys or apply inside a focused widget.
Focus order follows the shell, tabs, navigator, properties, instructions, and moves.
The page title, English language, visible labels, groups, table headings, names, and states were inspected.
Problems and selection use icons or words in addition to color.
Native title hints contain supplemental information.
The problems menu stays open until dismissed or selected.

The light and dark body contrast ratios are 15.39 and 14.76 to one.
Muted text measures 5.91 and 7.53 to one.
Faint text measures 5.32 and 5.53 to one.
Warning text measures 5.67 and 11.53 to one.
Error text measures 5.97 and 8.77 to one.
Primary button text measures 6.74 and 9.46 to one.
The lowest measured control-edge contrast is 3.12 and 3.18 to one.
The remaining axe-core contrast uncertainties concern pseudo-element backgrounds in the shared sidebar.
The token measurements resolve those sampled pairs.

A screen reader was not available.
Actual announcement timing for status messages remains untested under criterion 4.1.3 of the Web Content Accessibility Guidelines.
The status and alert markup was inspected.
These checks are bounded evidence, rather than a claim of complete conformance.

## The blind review dispositions

The finding numbers refer to the coordinator's first blind review.
An owner decision preserves an explicit handoff requirement or avoids inventing contract data.

| Finding | Status | Change or reason |
|---|---|---|
| 1. Instructions hide moves. | Owner decision, with an improvement. | The editor now uses the specified 16-line minimum and has Go to moves. Reducing that minimum or moving Moves above Blocks changes the approved handoff. |
| 2. Map routes and labels collide. | Fixed. | The Map revision on 2026-12-11 uses two phase rows, 20-pixel tracks, clear labels, straight neighbour arrows, internal scrolling, sticky band labels, and border selection. |
| 3. Navigator arcs are unreadable. | Fixed. | Complete brackets use a 36-pixel gutter. Gate and owner marks stay on their arcs. The Phases tab explains the marks. Nine outgoing brackets were checked. |
| 4. Problems and vendor selection rely on color. | Fixed. | Warning triangles identify problems. A check circle identifies the selected vendor choice. |
| 5. Problems lack a source and phone affordance. | Fixed. | An outlined button opens a menu. Each move problem names its source, destination, and label. The selected phase shows it inline. Escape returns focus. |
| 6. Builder vocabulary and instruction syntax are unclear. | Owner decision, with an improvement. | The handoff prescribes the labels. A persistent hint now explains the actual instruction syntax. Renaming the vocabulary needs the owner. |
| 7. The size limit gives no recovery path. | Fixed. | The message gives the exact bytes to remove across the phase and its blocks. Save remains disabled while validation fails. |
| 8. Phone names, breadcrumbs, navigation, and targets clip. | Fixed. | Titles wrap above the action row. Breadcrumbs retain Workflows and the complete place. Settings reveals its active destination. The affected targets are 44 pixels. |
| 9. History lacks authors and differences. | Owner decision. | The contract provides a version and saved time. The handoff prescribes the columns and Open in editor action. Authors and comparisons require contract and design work. |
| 10. List rows repeat content and hide openability. | Fixed in part; kept in part. | Phone chevrons now remain visible. Duplicate place subtitles are omitted. Valid, actual problem counts, and the fallback sentence retain the specified wording and status treatment. |
| 11. Board lanes resemble status, and numbers skip. | Owner decision. | The lane hint now says Board lane. Scope grouping, lane labels, and embedded phase numbers come from the handoff and data. Renumbering or renaming changes them. |
| 12. Move controls and edit context are inconsistent. | Fixed; native selects kept. | Add and Apply are primary. The edit form names the move, focuses its first field, and restores row focus. Empty move tables are omitted. Native selects follow the handoff. |
| 13. A one-line block has a tall editor. | Owner decision. | The block uses the specified 16-line instruction editor. A smaller minimum changes that requirement. |
| 14. Loop settings lack help and clear switch states. | Fixed in part; width kept. | The stuck and approval settings have help from the contract comments. Switches show On or Off. The 720-pixel content cap follows the handoff. |
| 15. Navigation words repeat, and footer icons have no visible names. | Owner decision. | Workflow and Workflows lead to different existing destinations. Footer icons retain accessible names and shared hints. Changing the global navigation requires a design decision. |
| 16. The dirty state and focused title compete. | Fixed in part; owner decision on styling. | The wrapping title keeps the actions visible. The phone save bar is captured. The shared muted status treatment remains for the owner to judge. |
| 17. Instructions have nested scrolling. | Owner decision, with an improvement. | The approved shared editor and separate detail pane remain. Its scroller now has a keyboard stop and visible focus. Automatic expansion changes the minimum-height design. |
| 18. Instructions and moves appear to duplicate meaning. | Owner decision. | Instruction text and graph moves are separate contract fields. Rewriting one from the other would invent execution behavior. |

## The earlier verification

Confirmed live on 2026-12-11:

- The frontend typecheck passes.
- The frontend production build passes with the existing large-chunk warning.
- The whole-repository typecheck passes.
- Both workflow browser specifications pass on desktop and phone, with 20 passes.
  The two new Map checks are skipped on the phone because its Map tab is hidden.
- The shared access specification adds eight passes and four existing phone skips.
- The bracket regression failed on desktop and phone before the routing fix.
- The privacy check passes.
- The whitespace check passes.
- No real-server browser specification opens the Workflows list or editor.

The Map captures were refreshed in both themes after the layout revision.
The full capture set now contains 100 images.
A live geometry probe found all nine outgoing navigator arcs.
The 40-move Map has zero overlapping label pairs.
Its arc tracks are 20 pixels apart.
The demo diagram measures 1104 × 482 pixels after rounding.
Its bottom is at 618 pixels in the 1440 × 900 capture.
The stress diagram measures 5374 × 1140 pixels.
All 16 Map captures were checked by eye in both themes at 1440 and 1000 pixels.
No move label crosses another move label or an unrelated route.
A browser geometry check also samples every stress route against the other label rectangles.
The stress nodes keep their full names and block counts within their borders.
The keyboard checks visit all nine demo nodes and all 14 stress nodes in file order.
Enter opens the selected phase on Phases.
The four Map access runs cover demo and stress data at 1440 and 1000 pixels.
Each run exits zero with zero findings and zero checks left unrun.
Their plans and raw reports remain in the external task gate bundle.
Optional instruction-grammar highlighting remains deferred.
The owner decisions above and the screen-reader status check remain open.

## The second blind review fixes

Confirmed live on 2026-12-11, the second review’s nine major findings are addressed.
The gate-scope check resolves a move from the identifiers in the draft.
It does not depend on the server’s reason sentence.
The contract supplies no phase or move location fields for other server problems.
Legacy reasons are resolved once using their move number or exact quoted identifier.
The website replaces the gate-scope wording, so the mock sentence is not shown verbatim.
The mock and Go server were outside this frontend assignment.

The offending move row carries the problem and a warning icon.
An unrelated block does not show the parent move’s problem.
The problems panel opens below the tabs and has a visible Close problems button.
Escape returns focus to its trigger.
Editing replaces one move row and temporarily hides the add form.
The other move rows remain visible.
A changed valid draft has a filled Save as version button.
A clean draft has a muted disabled button and a No changes to save tooltip.

The empty stress editor reflects an empty phase document.
Its 1.3 KiB total belongs to the block documents.
The meter now says that it includes blocks.
The empty phase explains that its 32 blocks have their own instructions.
The Map shows every forward label.
Dense bands show the selected or focused phase’s moves and neighbour arrows.
Long labels end with an ellipsis and keep their full accessible name.
The dense view has no hatched attachment bars.
The broken-file row shows File not valid with its first reason and Not used.
On a phone, State says Not valid and the reason appears below the workflow name.
The filter has a visible Filter label.

The small fixes add gutter inset, suppress the closed drawer’s leaked shadow, reserve phone toolbar space, align Go to moves, prevent lane words from wrapping, expose numeric setting hints, label the title, preserve its focus ring, use the same Save wording on both widths, and clarify instruction syntax and size errors.
The 16-line editor and phone font remain owner-fixed.
Embedded numbering, existing navigation destinations, native selects, status colours, and History’s available contract data remain as previously decided.

The final verification for this revision is recorded in the external result and gate bundle.
Earlier gate measurements above describe the preceding revisions.

## The second review verification

Confirmed live on 2026-12-11, both workflow browser specifications pass with 24 passes.
The two phone Map cases remain skipped because the Map is hidden on a phone.
All ten required access runs pass with zero findings and zero checks left unrun.
They cover the list and Phases at 1440 and 390 pixels with demo and stress data.
They cover the Map at 1440 pixels with both data sets.
The frontend and whole-repository typechecks pass.
The production build passes with the existing chunk-size warning.
Privacy and whitespace checks pass.
All 104 captures were refreshed.
The unsaved desktop captures contain a changed draft and a filled Save button.
The new problem-move captures show the marked row and its recovery instruction.
The external task bundle retains the plans, raw reports, capture scripts, and logs.
Screen-reader announcement timing remains untested.
A broken file’s detail is limited to the reason supplied by the server.
