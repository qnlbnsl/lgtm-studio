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
| Phase node | Show what happens in the phase. | A button with a lane stripe. | Name, lane stripe, ordered doers, and the total step count. | No steps in the warning colour. |
| Transition | Explain why and how work moves. | A labelled arrow and a keyboard button. | Label, actor glyph, and optional lock. | The phase panel explains missing outgoing transitions. |
| Phase panel | Edit the phase's message and execution structure. | Shared fields, a parsed step list, and the existing code editor. | Properties, What the lead is told, blocks, and Transitions out. | The implicit lead block is described. |
| Transition panel | Edit the path and rules immediately. | Shared fields and two rule rows. | Label, From phase, To phase, actor, and check meaning. | Must pass first can be None. |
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
The popover and connection handle call the same transition creation function.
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

gate: The supplied access runner has plans for five editor states with both data sets at all three widths.
Two additional plans cover the phone navigator.
The first complete layout run passed 37 of the 38 plans.
All 32 original plans passed.
Five of the six Edit text plans passed.
The remaining plan retained an Add block focus finding at 1000 pixels.
Its evidence crop shows the editor edge instead of the button.
A separate keyboard check confirms a visible two-pixel focus ring.
The button stays inside the viewport through the 500-millisecond observation.
The finding has a written reason and a separate button capture in the external task gate bundle.
All 38 plans ran every automated check in that complete run.
A later rerun after the resize callback adjustment was interrupted by the mock server exiting.
The complete matrix must be repeated against the committed source before final acceptance.
The plans and raw outputs are retained in the external task gate bundle.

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
The final matrix and its visual inspection remain a handoff check.
Representative diagram, phase, and focus captures were also inspected directly.
The step list is readable in the phase panel.
The vertical demo layout retains readable names, labels, and step counts.
Fit is 92 percent at 1440 pixels.
The stacked layout is 100 percent at 1000 pixels.
The browser geometry checks reject label overlaps, crossings through labels, labels over nodes, clipped nodes, and page overflow.
They verify vertical file order and the stacked scrolling fallback.

not checked: The final access and capture reruns remain open after the mock server exited.
Actual screen-reader announcements remain untested.
Frontend typechecking and the production build pass.
The repository typecheck passes.
Both workflow browser specifications pass 20 cases.
They verify initial Fit, vertical order, horizontal cross-column connectors, distinct arc endpoints, and the exact preservation of the original message through viewing, editing mode, and an unrelated save.
Four phone cases are skipped because those features use the Text path there.
