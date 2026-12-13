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
| Phase node | Show what happens in the phase. | A button with a lane stripe. | Name, lane caption, ordered doers, and first instruction line. | No instructions in the warning colour. |
| Transition | Explain why and how work moves. | A labelled arrow and a keyboard button. | Label, actor glyph, and optional lock. | The phase panel explains missing outgoing transitions. |
| Phase panel | Edit the phase's message and execution structure. | Shared fields and the code editor. | Properties, What the lead is told, blocks, and Transitions out. | The implicit lead block is described. |
| Transition panel | Edit the path and rules immediately. | Shared fields and two rule rows. | Label, From phase, To phase, actor, and check meaning. | Must pass first can be None. |
| Rule dialog | Choose a rule type, then its value. | The shared Dialog. | Who moves it or Must pass first. | The server's fixed checks are filtered by source scope. |
| Workflow details | Edit the name and loop settings, and restore versions. | Existing settings and History parts. | Repositories using the workflow, settings, and kept versions. | Shipped workflows explain their lack of local versions. |
| Text | Provide the navigator and detail sheet on phones. | Existing Navigator and shared selection panel. | File order, blocks, fields, and transitions. | No phases with an add action. |

The diagram retains horizontal file order, separate arc tracks, label masking, and vertical detours around labels.
A band with more than 12 transitions shows the active phase's transitions and neighbour arrows.
Each arc track has a pitch of 20 pixels.
The diagram adds a Start marker before each band.
A sprint return from the last phase to the first carries Next sprint.
A sprint band without that move says Repeats each sprint.
The canvas scrolls within its own pane.
The diagram stores no extra workflow fields.

## The captures

captured: The editor matrix contains 76 captures in [workflow-builder](workflow-builder/).
Field and Dusk are set through `data-theme`.
Demo captures use the mock server.
Stress captures use the in-page sample with `?data=worst`.

| Filename prefix | State |
|---|---|
| `diagram-details` | Nothing selected, with Workflow details. |
| `diagram-phase` | A phase selected, with its instructions editor. |
| `diagram-transition` | A transition selected, with its path and rules. |
| `diagram-rule` | The two rule types. |
| `diagram-rule-form` | The Must pass first form. |
| `diagram-problem` | A phase or transition marked with its problem. |
| `text-navigator` | The phone's grouped phase list. |
| `text-details`, `text-phase`, `text-transition`, `text-rule`, `text-rule-form`, `text-problem` | The corresponding phone sheets and dialogs. |

Stress filenames add `worst-`.
Desk filenames end with `1440` or `1000`, followed by `light` or `dark`.
Phone filenames use `390`.
The existing list captures remain separate.
Captures of the removed tabs are deleted.

## The shared parts and deployment modes

parts: Buttons, menus, Dialog, the resize primitive, and empty states use the existing interface module.
What the lead is told uses the existing CodeMirror bundle.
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
The excerpt remains one measured line when text spacing changes.
The full instructions remain available in the selected phase panel.
The phase with nine outgoing transitions retains its own active routes in a dense band.
Oversized instructions identify the exact bytes to remove and block Save.
History retains all 20 versions.
Long diagrams scroll inside the canvas.
The page has no horizontal overflow at the inspected widths.

## The verification record

gate: The supplied access runner has plans for five editor states with both data sets at all three widths.
Two additional plans cover the phone navigator.
The latest full matrix passed 28 of 32 plans.
The final button focus adjustment still requires its verification pass.
The plans and raw outputs are retained in the external task gate bundle.

fingerprint: The editor uses shared density, spacing, colour, typography, and focus tokens.
The Jira references supplied the interaction structure.

access: Browser checks cover selecting phases and transitions, editing the lead's message, adding a transition by popover, adding rules, saving, conflicts, restoring versions, and deleting overrides.
Desktop checks also exercise connection dragging, label visibility, label geometry, file-order keyboard traversal, and Escape focus return.
Phone checks exercise the equivalent Text path.

review: The final 1000-pixel matrix was inspected in both themes with both data sets.
The final 1440-pixel and phone matrices still require inspection after the dialog capture timing correction.
The browser geometry checks reject label overlaps, crossings through labels, clipped nodes, and page overflow.

not checked: Final access reruns and the remaining capture inspection are handed off.
Actual screen-reader announcements remain untested.
Frontend typechecking and the production build pass.
The repository typecheck passes.
Both workflow browser specifications pass 17 cases.
Three phone cases are skipped because those features use the Text path there.
