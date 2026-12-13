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
| Canvas | Explain phase order and transitions. | The existing Scalable Vector Graphics (SVG) routing code. | Once per project and Every sprint bands. | No phases. |
| Phase node | Show what happens in the phase. | A button with a lane stripe. | Name, lane stripe, ordered doers, and the total step count. | No steps in the warning colour. |
| Transition | Explain why and how work moves. | A labelled arrow and a keyboard button. | Label, actor glyph, and optional lock. | The phase panel explains missing outgoing transitions. |
| Phase panel | Edit the phase's message and execution structure. | Shared fields, a parsed step list, and the existing code editor. | Properties, What the lead is told, blocks, and Transitions out. | The implicit lead block is described. |
| Transition panel | Edit the path and rules immediately. | Shared fields and two rule rows. | Label, From phase, To phase, actor, and check meaning. | Must pass first can be None. |
| Rule dialog | Choose a rule type, then its value. | The shared Dialog. | Who moves it or Must pass first. | The server's fixed checks are filtered by source scope. |
| Workflow details | Edit the name and loop settings, and restore versions. | Existing settings and History parts. | Repositories using the workflow, settings, and kept versions. | Shipped workflows explain their lack of local versions. |
| Text | Provide the navigator and detail sheet on phones. | Existing Navigator and shared selection panel. | File order, blocks, fields, and transitions. | No phases with an add action. |

The diagram retains horizontal file order, separate arc tracks, label masking, and vertical detours around labels.
All transitions remain present.
A band with more than eight back transitions dims those transitions to 40 percent.
Pointing to or selecting a phase restores its connected transitions to full strength.
Each arc track has a pitch of 20 pixels.
The diagram adds a Start marker before each band.
A sprint return from the last phase to the first carries Next sprint.
A sprint band without that move says Repeats each sprint.
The diagram opens at Fit.
A node grows vertically at small scales to retain a 24-pixel click target.
Fit follows pane resizing until a zoom control is used.
The demo workflow fits beside the panel at both desktop widths.
Zoomed diagrams scroll within their own pane.
The diagram stores no extra workflow fields.

## The captures

captured: The final editor matrix contains 88 captures in [workflow-builder](workflow-builder/).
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
The summary keeps one line and exposes its full text in the tooltip and accessible name.
The full instructions remain available in the selected phase panel.
The phase with nine outgoing transitions retains every route.
Dense diagrams open at no less than 50 percent when they contain more than nine phases.
Their canvas supports scrolling and further zoom changes.
Oversized instructions identify the exact bytes to remove and block Save.
History retains all 20 versions.
Long diagrams scroll inside the canvas.
The page has no horizontal overflow at the inspected widths.

## The verification record

gate: The supplied access runner has plans for five editor states with both data sets at all three widths.
Two additional plans cover the phone navigator.
All 32 original plans pass against the final source.
Six additional plans cover Edit text.
Four of those plans pass.
Two additional plans retain an Add block focus finding, at 1000 and 390 pixels.
Their evidence crops show the editor instead of the button after the growing editor changes the layout.
A separate keyboard check confirms a visible two-pixel focus ring at both widths.
The focused button remains visible after 500 milliseconds.
Those findings have written reasons and separate button captures in the external task gate bundle.
All 38 plans ran every automated check.
The plans and raw outputs are retained in the external task gate bundle.

fingerprint: The editor uses shared density, spacing, colour, typography, and focus tokens.
The Jira references supplied the interaction structure.

access: Browser checks cover selecting phases and transitions, editing the lead's message, adding a transition by popover, adding rules, saving, conflicts, restoring versions, and deleting overrides.
Desktop checks also exercise connection dragging, label visibility, label geometry, file-order keyboard traversal, and Escape focus return.
Phone checks exercise the equivalent Text path.

review: All 100 retained captures were inspected in contact sheets.
The 88 editor captures were regenerated.
The 12 unchanged list captures were retained.
Representative diagram, phase, and focus captures were also inspected directly.
The step list is readable in the phase panel.
Fit shows the whole demo, but its text is too small for the intended reading task.
Its scale is about 46 percent at 1440 pixels and 20 percent at 1000 pixels.
The diagram readability outcome therefore remains open at this handoff.
The browser geometry checks reject label overlaps, crossings through labels, clipped nodes, and page overflow.

not checked: The diagram still needs a layout pass that keeps the full demo visible while preserving readable text.
The fit geometry alone does not satisfy that outcome.
Actual screen-reader announcements remain untested.
Frontend typechecking and the production build pass.
The repository typecheck passes.
Both workflow browser specifications pass 19 cases.
They verify distinct arc endpoints and the exact preservation of the original message through viewing, editing mode, and an unrelated save.
Three phone cases are skipped because those features use the Text path there.
