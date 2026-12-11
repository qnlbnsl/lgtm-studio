# The workflow builder implementation checkpoint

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

## What the checkpoint contains

captured: The initial demo captures are in [workflow-builder](workflow-builder/).
The list and a phase detail were captured at 1440 × 900 and 390 × 844.
Field and Dusk were set through `data-theme`.
These initial captures precede the final spacing adjustment.
The remaining capture matrix is outstanding.

parts: Tabs, menus, dialogs, empty states, and the resize handle come from the shared interface module.
The navigator uses the shared resize primitive with bounds of 240 and 400 pixels.
The list-specific resizer cannot express those bounds.
Instructions use the existing code editor.
Setting rows, sections, and switches come from the service settings screen.
The stepper is shared with the project's Workflow settings.
The problems menu wraps the server's sentences.
The Map adds no dependency.

motion: The new screen adds no animation.
The existing controls retain their press feedback.

worst case: The mock worker supplied the stress data.
The full visual inspection of that data is outstanding at this checkpoint.
Long names wrap in the navigator.
The instruction meter counts encoded bytes across the phase and its blocks.
The meter warns at 90 percent and shows Too long above 24 kibibytes.

## Verification and remaining work

gate: run by the coordinator.

fingerprint: The list uses the application's table and setting rows.
The editor uses its project-style tab row and the Field and Dusk tokens.
All new screen classes use the `wfb-` prefix.
The old sample editor and its local storage paths are removed.

access: run by the coordinator.

review: run by the coordinator.

not checked: The complete capture matrix is outstanding.
The final browser run passed eight cases.
Its two Stall watch cases failed because discovery could not reach the temporary fixture server.
Those cases had passed in earlier runs.
The workflow-specific cases passed in that final run.
The shared fixture's intermittent discovery failure needs investigation.
The Map needs a visual routing review with demo and stress data.
The worst-case list and editor need inspection at desktop and phone sizes.
The 1000-pixel layout needs a visual pass.
No real-server browser specification names this page in the inspected test folder.
The coordinator's space gate, access gate, and blind review have not run.
Optional instruction-grammar highlighting is deferred.

## Decisions that remain with the owner

Long navigator names wrap at this checkpoint.
The owner can choose truncation after inspecting the stress data.
The shipped phase names include numbers in their names.
The detail suppresses a second position number for those names.
The owner can decide whether the shipped names should lose their embedded numbers in separate work.
