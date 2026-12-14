# The workflow diagram editor

surface: The Workflows list and the workflow diagram editor.

platforms: The desktop website at 1440 × 900 and 1000 × 900 pixels.
The phone website uses Text at 390 × 844 pixels.

reference: The workflow builder reference record remains in [the reference list](../references/workflow-builder.md).
The owner approved the diagram editor on 2026-12-12.
The Jira references numbered 11 through 15 supplied the toolbar, selection panel, rule dialog, and text density structure.
The editor uses LGTM Studio's tokens, icons, and shared controls.

## The screen plan

plan: Workflows remains inside the Settings shell.
Opening a workflow uses the full content width beside the application sidebar.
Diagram and Text edit one draft.

| Region | Job | Part | Visible content | Empty state |
|---|---|---|---|---|
| Header | Name the workflow and save its next version. | A heading and shared buttons. | Name, version, draft state, discard, and save. | Loading skeleton. |
| Toolbar | Switch views and add phases, transitions, and rules. | Shared buttons and local popovers. | Diagram, Text, add actions, label toggle, Fit, and zoom. | Add rule explains its disabled state until a transition is selected. |
| Legend | Explain who moves work and what holds it. | Icons and text. | You, the agent, checks, and forward or back line styles. | Always present on Diagram. |
| Canvas | Explain phase order and transitions. | The existing Scalable Vector Graphics (SVG) routing code. | Once per project and Every sprint columns. | No phases. |
| Phase node | Show what happens in the phase and offer the next step. | A button with a lane stripe and a bottom plus. | Name, lane stripe, ordered doers, and the total step count. | No steps in the warning colour. |
| Transition | Explain why and how work moves, and insert a phase. | A labelled arrow, a keyboard button, and a neighbour insertion plus. | Label, actor glyph, and optional lock. | The phase panel explains missing outgoing transitions. |
| Phase panel | Edit the phase's message and execution structure. | Shared fields, a parsed step list, and the existing code editor. | Properties, What the lead is told, blocks, and Transitions out. | The implicit lead block is described. |
| Transition panel | Edit the path and rules immediately. | Shared fields and two rule rows. | Label, From phase, To phase, actor, and check meaning. | Must pass first can be None. |
| Next-step picker | Suggest phases, add workers, or connect existing phases. | The editor popover and the shared menu listbox structure. | Search, grouped descriptions, lane stripes, and a bounded scrolling list. | A blank phase remains available. |
| Rule dialog | Choose a rule type, then its value. | The shared Dialog. | Who moves it or Must pass first. | The server's fixed checks are filtered by source scope. |
| Workflow details | Edit the name and loop settings, and restore versions. | Existing settings and History parts. | Repositories using the workflow, settings, and kept versions. | Shipped workflows explain their lack of local versions. |
| Text | Provide the navigator and detail sheet on phones. | Existing Navigator and shared selection panel. | File order, blocks, fields, and transitions. | No phases with an add action. |

The owner approved the top-to-bottom layout on 2026-12-12.
Time runs down each column in file order.
Once per project appears on the left.
Every sprint appears on the right.
Each column has its own heading and Start marker.
The sprint column ends with Repeats each sprint.
Neighbour transitions use short vertical arrows with their glyphs and labels on the right.
Most node gaps are 40 pixels.
Parallel neighbour transitions receive separate arrows and label lines.
Forward skips arc on the right of their column.
Back transitions arc on the left.
Each arc has its own track at a pitch of 16 pixels.
Shorter arcs take the inner tracks.
Arc endpoints spread across the side edge of each node.
Horizontal labels sit beside the vertical runs near their midpoints.
Coincident labels spread by one line to stay separate.
Masks interrupt crossing lines before they reach another label.
All transitions remain present.
A column with more than eight back transitions dims those transitions to 40 percent.
Pointing to or selecting a phase restores its connected transitions to full strength.
The diagram opens at Fit.
Fit follows pane resizing until a zoom control is used.
Fit never reduces the scale below 70 percent.
The demo fits beside the panel at 92 percent at 1440 × 900 pixels.
At 1000 × 900 pixels, the columns stack and scroll vertically at 100 percent.
The stacked demo needs no horizontal scrolling.
The step count remains visible when the doer text is truncated.
Oversized diagrams scroll within their own pane.
The diagram stores no extra workflow fields.

## The next-step picker, approved on 2026-12-13

A node's bottom plus opens Suggested next, Add a worker to this phase, Go to an existing phase, and Blank phase.
The template phases and their move rules are read through the shipped workflow contract.
Names are matched without the shipped numbering prefix.
Suggested rows use plain names and descriptions.
The worker descriptions follow the contract's role meanings.
The first five existing phases appear before searching.
Search includes names and descriptions in all four groups.
The combobox keeps focus while arrow keys move the active option.
Enter chooses that option.
Escape dismisses and returns focus to the originating plus.
The popover is at most 320 pixels wide and 360 pixels tall.
Its grouped list scrolls below the search field.
The search field visibly says Search phases and workers.
Muted section headings have a gap above each group.
The popover opens beside its originating plus or ghost, toward the side with more free canvas.
It shifts within the canvas when that side cannot contain it.
The node's plus follows the node in keyboard order.
The visible plus remains small inside a larger pointer target.

Dragging shows a live line from the bottom of the source.
A target phase receives a focus-colour outline.
Dropping there creates and selects the transition and opens Why it moves on.
Dropping on empty canvas opens the same picker with a provisional Select step node.
Dismissal adds nothing.
Pointer movement shorter than six pixels follows the click path.
A connector plus offers the same groups except workers.
Insertion replaces the chosen transition with two transitions in one draft operation.
The first transition retains its old label, actor, and check.
Other transitions remain unchanged.
A template carries its name, lane, steps, and blocks into the draft.
A worker opens its block with the empty steps focused.
A blank phase opens with its name focused.
The selected panel describes the operation and offers Undo until the next edit.
Save and validation retain their existing behavior.

The toolbar's Add phase uses the same picker.
Its column selector chooses the last phase of that column as the source.
At 390 pixels, Text is the only view.
Each navigator phase offers Add phase after this.
That action opens the same picker as a modal sheet.
The sample and all four deployment modes use the same frontend and contract.
There is no machine selector for this operation.

## The captures

captured: The editor matrix contains 88 captures in [workflow-builder](workflow-builder/).
Field and Dusk are set through `data-theme`.
Demo captures use the mock server.
Stress captures use the in-page sample with `?data=worst`.

| Filename prefix | State |
|---|---|
| `diagram-details` | Nothing selected, with Workflow details. |
| `diagram-phase` | A phase selected, with its readable step list. |
| `diagram-phase-edit` | The same phase with Edit text enabled. |
| `diagram-transition` | A transition selected, with its path and rules. |
| `diagram-rule` | The two rule types. |
| `diagram-rule-form` | The Must pass first form. |
| `diagram-problem` | A phase or transition marked with its problem. |
| `text-navigator` | The phone's grouped phase list. |
| `text-details`, `text-phase`, `text-phase-edit`, `text-transition`, `text-rule`, `text-rule-form`, `text-problem` | The corresponding phone sheets and dialogs. |

Stress filenames add `worst-`.
Desk filenames end with `1440` or `1000`, followed by `light` or `dark`.
Phone filenames use `390`.
Six additional diagram-canvas captures expose the complete scrolling canvases for inspection.
The existing list captures remain separate.
Captures of the removed tabs are deleted.

## The shared parts and deployment modes

parts: Buttons, menus, Dialog, the resize primitive, and empty states use the existing interface module.
The toolbar and next-step picker share the local Popover.
The picker uses the existing menu-item and grouped listbox structure.
Dialog accepts an initial focus selector so the phone sheet opens on Search phases and workers.
What the lead is told opens as a numbered step list.
Each parsed row shows its path and its optional action on separate lines.
Question steps have a labelled question glyph.
Other lines remain plain text rows.
Edit text opens the existing CodeMirror bundle with its help and size meter.
Done returns to the list.
Parsing never changes the stored text.
The editor grows with its document from a six-line minimum.
Loop settings retains the existing setting rows, switches, and stepper.
History retains the existing version contract.
The new transition panel edits the existing move fields through the shared draft callback.
The phase picker and drag shortcut apply the same draft operation.
No dependency was added.

The sample and a connected server use the same screens.
All four deployment modes use the same workflow precedence, editing rules, and routes.
Workflow editing has no machine selector.
The project's Workflow settings retain their existing save behaviour.

motion: The editor adds no animation.
Shared controls retain their existing feedback and reduced-motion behaviour.

## The worst-case behaviour

worst case: The sample contains 14 phases and 40 transitions.
The long phase name wraps inside its node and navigator row.
The 32-block phase lists roles in order and exposes every block in its panel.
The doer keeps one line and exposes its full text in the tooltip and accessible name.
The step count has its own space at the end of that line.
The full instructions remain available in the selected phase panel.
The phase with nine outgoing transitions retains every route.
Dense diagrams retain readable text and scroll at the same minimum Fit scale.
Their canvas supports scrolling and further zoom changes.
Oversized instructions identify the exact bytes to remove and block Save.
History retains all 20 versions.
Long diagrams scroll inside the canvas.
The page has no horizontal overflow at the inspected widths.

## The verification record

gate: The supplied access runner has 48 plans for the editor and picker.
The matrix includes demo and worst-case data at 1440, 1000, and 390 pixels.
Ten plans cover a node picker, a transition picker, or the phone sheet.
All ten picker plans pass.
The final results contain 47 passing plans and one focus finding.
Two plans interrupted by a development reload passed when repeated against stable files.
Every final plan ran all automated checks.
The remaining finding concerns Add block at 390 pixels in Edit text.
The gate's evidence crop misses the focused button after the panel scrolls.
A separate keyboard-only capture shows its two-pixel focus ring.
The button remains inside the viewport after 500 milliseconds.
The written reason and button capture are retained as ui9-access-dispositions.md and ui9-add-block-390.png in the external task gate bundle.
The gate exits one because that finding is retained.

fingerprint: The editor uses shared density, spacing, colour, typography, and focus tokens.
The Jira references supplied the interaction structure.

access: Browser checks cover selecting phases and transitions, editing the lead's message, adding a transition by popover, adding rules, saving, conflicts, restoring versions, and deleting overrides.
Desktop checks also exercise connection dragging, label visibility, label geometry, file-order keyboard traversal, and Escape focus return.
Phone checks exercise the equivalent Text path.

review: The desktop captures were inspected in contact sheets and representative full-size images.
The 88 editor captures were regenerated in a complete run.
Six complete scrolling canvases were captured separately.
The 12 unchanged list captures were retained.
A later capture rerun was interrupted by the mock server exiting.
The next-step matrix was regenerated and inspected in this assignment.
Representative diagram, phase, and focus captures were also inspected directly.
The step list is readable in the phase panel.
The vertical demo layout retains readable names, labels, and step counts.
Fit is 92 percent at 1440 pixels.
The stacked layout is 100 percent at 1000 pixels.
The browser geometry checks reject label overlaps, crossings through labels, labels over nodes, clipped nodes, and page overflow.
They verify vertical file order and the stacked scrolling fallback.

not checked: Actual screen-reader announcements remain untested.
Frontend typechecking and the production build pass.
The repository typecheck passes.
The final workflow browser run passed 26 cases.
Two existing Stall watch cases could not connect to their fixture server in that run.
Both passed in an isolated rerun.
The preceding full matrix passed all 28 cases.
They verify initial Fit, vertical order, horizontal cross-column connectors, distinct arc endpoints, and the exact preservation of the original message through viewing, editing mode, and an unrelated save.
Six phone cases are skipped because those features use the Text path there.

## Verification of the next-step picker

Confirmed live on 2026-12-13:
The workflow checks passed across the final matrix and the two isolated fixture reruns.
Six phone cases were skipped because their actions belong to Diagram.
The new checks cover template contents and move rules, worker roles and steps focus, provisional drops, target highlighting, insertion, Undo, toolbar columns, and keyboard selection.
The frontend typecheck and production build passed.
The whole-repository typecheck passed.
The build retains its existing large-chunk warning.
The capture matrix adds 52 next-step images.
Its prefixes are next-node-picker, next-empty-drag, next-ghost-picker, next-target-drag, next-insert-picker, next-added, and next-sheet.
Each desktop state has demo and worst-case data at 1440 and 1000 pixels in both themes.
The phone sheet has demo and worst-case data at 390 pixels in both themes.
The first access run found that the plus pointer targets needed more space.
The targets were expanded while retaining the small visible glyph.
The 52 final captures were inspected in contact sheets.
Representative desktop, phone, and worst-case captures were also inspected at full size.
The final access results are recorded above.
The privacy and whitespace checks pass.

## The next-step corrections, approved on 2026-12-13

Each insertion plus sits beside its own forward arrow, at the vertical midpoint and opposite the label.
The collision pass reserves the full pointer target before positioning any label.
The pass checks both columns, other plus targets, route segments, arrowheads, and nodes.
Labels use the same occupied boxes.

Fit stacks the columns only when their combined width would require a scale below 70 percent.
Adding a phase preserves the current layout and zoom.
Fit or a pane resize can choose a different layout.
The new phase scrolls into view only as far as necessary.
The selected phase remains visible when the header or overflow caption resizes the canvas.
At narrow desktop widths, save controls wrap before they squeeze the workflow title.
The generated transition label and addition sentence omit a leading phase number.
Stored phase names and existing transition labels retain their exact text.
These rules apply to the sample and all four deployment modes.
The phone retains its Text view and modal picker sheet.

Confirmed live on 2026-12-13:
The demo remains side by side after an addition at 1440 pixels.
Its current zoom is preserved.
The browser checks reject insertion targets that overlap labels, other plus targets, or route segments.
They check picker bounds and size, generated text, unchanged stored names, and the new phase's visibility after the narrow header resizes.
All 52 next-step captures were regenerated.
All six desktop states were inspected with both datasets, widths, and themes.
The four phone sheets were also inspected.
The final workflow browser matrix passed 29 cases and skipped nine Diagram-only phone cases.
Both Stall watch cases failed to load their fixture fields in that run.
Both passed in an isolated rerun on the final source.
All ten picker access plans passed with no findings and no unrun checks.
Sixteen independent geometry probes passed across both desktop widths, datasets, and themes before and after additions.
The frontend typecheck, production build, repository typecheck, privacy check, and whitespace check passed.
The production build retains its existing large-chunk warning.
