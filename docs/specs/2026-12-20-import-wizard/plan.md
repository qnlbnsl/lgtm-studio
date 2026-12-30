# How the import wizard is built

**Build plan · Decisions of 2026-12-20**

This plan turns the import wizard design into work units.
The design is [the brief](brief.md) together with [the mockups](mockups/index.html).
Where this plan and the brief disagree, this plan is newer and wins.
The user interface part of the import is described in [its own design](ui-import.md).
It replaces the old screen recording, and it changes the meaning of units 7 and 8.

## How an import keeps Studio triggers

Decision of 2026-12-22. Studio keeps its local event choices in the optional `actionTriggers` array in `.lgtm/studio.json`.
Each entry has an `event` and a `workflow`.
For example, `studio:task_completed` can select `.github/workflows/check.yml`.
The other supported events are `studio:review_finished` and `studio:merge_finished`.
The setup accepts up to 64 distinct pairs.

The import review shows the changes to those pairs.
A follow-up import keeps the selected mappings.
The repository’s Actions page and setup settings can commit a revised list on the clean main branch.
A missing or renamed file remains visible for correction.
The workflow files stay unchanged.

All four [deployment modes](../../modes.md) use the same approval rule.
The server keeps approvals for the installation.
The owner approves the exact workflow bytes in Actions and then approves each mapping separately.
Restoring or saving a list leaves the mappings inactive.
The Actions page shows the installation’s approvals even when the folder is on a feature branch.
The owner can withdraw an approval during an import or with unsaved changes.
A change to the committed setup on the main branch invalidates the old approvals.
The server checks that setup before it queues a run.
A fresh installation has no record of earlier runs.
See [how local events run](../2026-12-02-rest-of-the-website-design.md#actions).

## How the work reaches the base branch

All work for this feature lands on one team branch, `feat/import-wizard`, cut from `dev`.
Each work unit is built on its own branch from the team branch.
A unit merges back into the team branch after its review passes, without asking the owner.
The team branch merges into `dev` through one pull request, which waits for the owner's approval.
After that merge, the owner's stack is reloaded and the acceptance check below runs.

Each unit has one builder and one reviewer from the other model vendor.
On 2026-12-20 the builders are Claude Sonnet 5.5 agents, and the reviewers run on Codex.
No separate plan document or plan review is written per unit, following the owner's decision of 2026-11-30.
Units in the same wave own separate files, so they can run side by side.

## Decisions this plan rests on

The owner decided these on 2026-12-20.

- Adding a repository starts nothing.
  Twenty added repositories start no agents and no imports.
- Opening a repository shows the Repository agent's conversation with a fixed greeting written by Studio.
  The Repository agent starts only when the owner sends it a message or presses Start importing.
- While a repository is not imported, its Command center shows a Start importing panel in place of widgets.
- Start importing creates the import project and starts its Import lead.
- The basic import has no skip.
  Other agents and projects can run while it works.
- The import project is a special kind of project.
  Each repository has at most one, and it stays after the import finishes.
- In the import project, the Command center tab is replaced by the Import center.
  All other tabs of a project stay.
- The Repository agent can do anything to a project that the owner can, such as messaging its lead.
  It cannot create another import project.
- The original three paths for Extras were superseded by the per-cell decision on 2026-12-21.
  - **Choose now** shows the grid of components against Tests and User interface, with a side panel for each cell.
  - **As you go** imports nothing up front.
    A test is indexed the first time an agent runs it, and a screen is recorded before an agent first changes it.
    Each addition lands in the pull request of the work that touched it.
  - **Skip extras** is a small button at the bottom right.
- Estimates show complexity and elapsed time only.
  They show no token counts and no share of the weekly allowance, and no new usage measuring is added.
- Every other project's Command center is the repository's Command center, filtered to that project.
  A chip reading "Filtering for" and the project name sits beside the Widgets button.
  Its close button shows the whole repository until the owner leaves the project.
- The `/import` command and the notices about commits pushed outside Studio are not part of this build.
  The mockups mark them as such.
- The old import path, where the Repository agent turns into an Import agent, is removed.
  Each unit removes the old code its new code replaces.
  A separate agent handles the wider removal of old code.
- The user interface import fills the design file in OpenPencil with components, every screen and state, and the flows between them.
  It also makes previews work, meaning the product running with sample data.
  A capture program makes the copy, and agents direct it with short page scripts.
  See [the user interface import](ui-import.md).
- Flows become real prototype links, added to OpenPencil.
- Screens are designed for a laptop only.

The brief asked for a share of the weekly allowance, for `/import`, and for flagging every change on return.
Those three parts of the brief are superseded by the decisions above.

## Decisions of 2026-12-21

The owner decided these on 2026-12-21. Where they differ from the decisions above, these win.

### When the work counts as finished

- No part of the import wizard counts as finished until the user interface import lands.
  That is unit 11 phase B, unit 12, and the screen half of As you go.
- The User interface column in Extras stays visible while that work is built.

### How an import ends

- The Import lead decides when the import is done.
- When the owner tells the lead that the import is done, the lead reconciles what was imported against what was selected.
- The import then has one of these statuses:
  - **In progress** while the lead works.
  - **Complete** when every selected part was imported.
  - **Partial** when the owner ended the import with selected parts left over.
  - **Needs refresh** when an automated check finds files changed outside Studio that the import covered.
    The name of this status is open; the owner may rename it.
- Starting the import project again from Needs refresh or Partial imports what is left.
- This reverses the earlier decision that left notices about commits pushed outside Studio out of this build.
  The automated check is part of the build.
- The statuses, the import's settings and its stored records are typed in the contract.
  The software enforces them.
  No agent has to interpret free words.

### What happens to the Import lead

- The Import lead writes a session report as its last act, and is then archived.
- Resuming an archived Import lead does not reload its whole conversation.
  The lead resumes from its session report, which is a compacted account of the session.
- The owner may extend this to other agents later. It is not part of this build.

### How the Extras choices combine

- The three choices mix per cell.
  Each cell of components against extras is set to Now, As you go or Skip on its own.
  For example, tests can be imported now for two components and skipped for two others, while the interface of one component is imported now and another's as you go.
- Only Now cells count toward progress and completion in this import.
  As you go defers test proposals until first use and captures each screen before its first edit.
  Skip leaves the cell out of both workflows.

### The Deliverables tab

- The Deliverables tab stays beside the Import center.
- On an import project, the Command center is shown as the Import center.
- Since 2026-12-26, the Deliverables tab holds the requirements that the import lead wrote, and later the state, the tasks and the evidence of each one.
- The approval stands in this tab when a requirement declares a part outside the saved Extras, when the lead proposes something, and after the owner reopened the requirements.
- The tab carries a mark while a decision waits there.
- The address of the end result opens this tab for an import, so there is one page with this content.

### Which Extras screen shows the per-cell choice

The owner chose variant C on 2026-12-21.
Each row has a column for Now, As you go and Skip.
The owner can group rows by component or by extra.
The mockup is [mockups/extras-mix.html](mockups/extras-mix.html).

## What exists on `dev` that the build extends

The file references below were read on `dev` at revision 616f982bb on 2026-12-20.
Line numbers drift, so a builder searches for the named function.

- `FileService.RepositorySetup` with the action `start_import` reaches `StartImport` in `src/server/internal/projects/direct_import.go`.
  It creates a work project with an Import lead on the workflow `repository-import.json`.
- The website's Start import panel is in `src/frontend/src/screens/repo.tsx`, in the agent column, with a `decide` function.
- The add-repository dialog chains into a dialog that offers to start the Repository agent, in `src/frontend/src/screens/service.tsx`.
- Sample mode creates a Repository agent by itself through `SampleRepoSetup` in the same file.
- Opening a repository page runs a read-only scan on the client, through `useInventory`.
  It starts no agent.
- Discovery parts are stored in `import_discovery` and shown by `ImportDiscovery` in `src/frontend/src/screens/mission.tsx`.
- The Import lead's questions about products, tests, design and previews are in `src/server/internal/requests/import_choice.go`.
- `ProjectKind` has only `WORK` and `REPOSITORY`.
  An import project is recognised today only by `import_request_id`.
- The project tab row is built in `src/frontend/src/app.tsx`.
  The end-result tab already relabels itself for import projects.
- `ProjectCenter` and `RepoCenter` in `src/frontend/src/screens/center.tsx` hold different widget sets.
  The repository's widgets take a repository and no project.
- The only estimator is the architecture estimate in `src/server/internal/architecture/jobs.go`.
  It covers the map agent only.

## The work units

### Wave 1: four units that start together

**Unit 1. The import project kind.**
This unit touches the contract and the server.

- Add `PROJECT_KIND_IMPORT` to `src/contracts/proto`, with a database migration.
- `StartImport` creates a project of that kind.
- The server refuses a second import while the repository has an unfinished import that has not been archived or deleted.
- The Repository agent's role gains the project actions, except creating an import project.
- Remove the old Import-agent path in `create_project.go` and its branch in the website.

**Unit 2. Lazy repositories and Start importing.**
This unit touches the website.

- Remove the chained Repository-agent dialog after adding a repository.
- Remove the Repository agent that sample mode creates by itself.
- Show a fixed greeting from Studio in the agent column while no Repository agent exists.
- Show the Start importing panel in `RealRepoCenter` and `SampleRepoCenter` while the repository is not imported.
  The panel shows the file count, branch, last commit, machine and languages from the existing scan.
- Start importing calls the existing `start_import` action and opens the new project's Import center.
- Remove the old Start import and Skip panel in `repo.tsx`.
- Remove the Skip path and the basic-setup delivery that only the Skip path uses, if nothing else uses them.

**Unit 3. The time estimator.**
This unit touches the contract and the server.

- The scan reply gains an elapsed-time range and a complexity score for each part of the import.
- A part's estimate multiplies a count from the scan by a fixed rate.
- The first rates come from Studio's records of one repository and from the capture test runs, all on 2026-12-20:

| Part | Rough rate |
|---|---|
| Discovery | about 2 minutes per 1,000 files |
| Repository guide | about 80 minutes |
| Tests | about 3 minutes of machine time per 100 tests |
| Screens | about 3 to 8 minutes per screen with the capture program |

- The builder first checks which counts the scan already reports.
  A count the scan lacks is added to the scan.
- Every range is wide, because the rates come from a single repository.

**Unit 4. The Command center filtered to a project.**
This unit touches the website and does not depend on the import.

- The repository's widgets accept an optional project.
- A project's Command center becomes the repository's Command center with that project set.
- The chip and its close button follow [the mockup](mockups/index.html), section 4.

### Wave 2: two units that need unit 1

**Unit 5. The Import center and the Discover step.**

- For a project of the import kind, the `center` tab becomes the Import center.
- The stepper reads Discover, Products, Extras and Import.
- The Discover step reuses the architecture page's live graph and the existing discovery list.

**Unit 6. The Products step.**

- Product cards highlight their part of the map.
- The selection answers the existing products question of the Import lead.
- A repository with one product skips this step.
- The Import lead's workflow does not change.

### Wave 3: three units that need units 3 and 5

**Unit 7. The Extras step.**

- Build the grid, the side panel for each cell, the As you go path and the Skip extras button, following the mockups.
- A User interface cell means copying that component's screens or parts into the design file, as [the user interface import](ui-import.md) describes.
- The grid's selection answers the existing questions about tests, design and previews.
- The import project stores the timing of each cell.
- Since 2026-12-26, saving the grid also approves the import, as [the import workflow](../2026-12-18-import-workflow.md) describes.

**Unit 8. Import as you go.**
This unit is the least defined, so it starts with a short design inside the unit.

- When a task runs a test that the index does not hold, the test is registered through the existing `register_tests`.
- When a task is about to change a screen that is not in the design file, the capture program copies it in first.
- Both additions land in that task's own pull request.
- The import project keeps the count of what was added.

In every deployment mode, ordinary work uses the newest import of the repository that has saved its Extras choices.
Archived and deleted imports are excluded.
The choices from a completed import still apply while the next import waits for a decision.
Once the new import saves its choices, ordinary work reads original screen captures only from that import.
The earlier captures stay with the earlier import.
If the new import also defers a screen, the team must capture it again before its first edit under the new choices.

**Unit 9. The progress view.**

- Group the work into Needs you, Running, Done and Not in this import.
  Since 2026-12-29, a table with one row for each deliverable replaces the groups Running and Done.
  Its columns are Built, Checked automatically, Reviewed and Delivered.
- Build the groups from the discovery parts and the open requests.
- Pair each percentage with the work it measures, using the existing staging of test and mockup imports.

### Units that run beside the waves

**Unit 10. Prototype links in OpenPencil.**

- OpenPencil 0.17 stores prototype interactions in its file format, but nothing creates, reads or shows them.
- The unit models them, adds tools to create, remove and list links, and shows a link in the editor.
- It is built as patches applied when Studio builds the editor image, like the existing patches.
- It started on 2026-12-20, beside wave 1.

**Unit 11. The capture library and the checks.**

- The capture program and the check script move from the test run into Studio.
- The client runs the capture against the preview, and the server writes the design file.
- New tables hold components, screens, flows and check results, keyed by stable source keys.
- The check runs the four comparators and the review entries that [the user interface import](ui-import.md) describes.
- It starts when the test run's fourth round reports.

**Unit 12. Reliable previews.**

- Every capture needs the product running with sample data, and past imports failed there.
- The unit starts from Studio's records of past preview launches and observations, and makes a failed preview report its reason plainly.
- It comes before unit 11 in a real import.

## How each unit is checked

- The Go tests and the website type check pass on the host.
- The screen works with sample data and against the real server.
- A screen that a service does not offer hides itself, because the mock server's `RepositorySetup` is only a stub.
- Screenshots are compared side by side with the mockups.
- A unit that changes stored events or tool data also runs `pnpm live-check`.

The acceptance check runs after the team branch merges into `dev`.
The owner's stack is reloaded, and the sample repository is imported through the new flow from start to finish.

## How the deployment modes differ

The flow is the same in all [four deployment modes](../../modes.md).
Discovery, the scan and as-you-go recording run on the client that holds the repository.
The server stores the import project, the estimates and the records in every mode.
In the multi-node modes, the Start importing panel names the machine that holds the repository.

## Status on 2026-12-20

- Wave 1, units 1 to 4, started on 2026-12-20, each on its own branch from `feat/import-wizard`.
- Unit 10 started on the same day.
- The capture test run is on the branch `spike/ui-capture`, and it is not merged.
  - Round 1 copied Studio's sign-in and settings pages into a design file in 38 seconds, with text kept as text and working components and instances.
  - Round 2 copied the live Command center of Studio's own repository, and every item passed.
    It confirmed the fixes for missing borders, rotated icons, doubled text, instance fonts and ligatures.
  - Round 3 copied two screens of a product with a heavy user interface, launched from its mockups with test data.
    The remaining differences came from the design tool's copy of a font.
  - A flat limit of 0.5 percent changed pixels passed screens with real defects, which led to the several comparators in [the user interface import](ui-import.md).
  - Round 4 adds those comparators, truncated text, the product's own fonts, and a flow of three screens.

## Risks

- Unit 8 is the least known, and it may need more than one unit.
- Text widths depend on the exact font build, so the capture loads each product's own font files into the design tool.
- The comparators flag many regions on text, and most of those are noise.
  Their limits are calibrated on captures they have not seen, and only a disagreement reaches an agent.
- The removal of old code in units 1 and 2 may collide with the separate removal work.
  Whichever agent touches a file first owns it.

## Questions that are still open

- Which timing the Extras step initially shows for each cell.
