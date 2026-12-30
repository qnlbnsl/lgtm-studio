# What the OpenPencil refactor must accomplish, step by step

This document was written on 2026-12-29.
It describes how people and agents must be able to work with a design after the refactor of OpenPencil in Studio.
It does not say how the refactor is built.
[The document about tidy design files](2026-12-29-tidy-design-files.md) covers the form of the files.
The [proposal for live editing](2026-12-29-live-design-editing.md) covers the technical build.

A step in this document is a requirement for the refactor, unless the text calls it open.
The section "What is decided and what is open" says which requirements rest on a decision of the owner.
Every requirement that this section does not name is a proposal of this document.

## The result in five sentences

1. The design file is the source of truth for every screen of a product.
2. A person can open it in the Studio app, find a screen quickly and change it.
3. Several agents and a person can work on it at the same time, and nobody's work is lost.
4. The owner approves one exact version, and the build is compared with that version.
5. The design file and the code reach the base branch together.

## Who takes part

| Role | What it does with a design |
|---|---|
| Owner | Looks at a design, changes it, comments on it and approves it. |
| Project lead | Asks for the design work, and asks the owner when a decision is needed. |
| Design agent | Changes the design file and answers comments. |
| Builder | Builds the sample pages and the product from the approved version. It does not change the approved version. |
| Reviewer | Compares the result with the approved version. |
| Studio | Keeps the versions, joins the changes, compares, and shows who changed what. |

## Procedure 1: An existing product gets its design file

**It starts** when an import includes the user interface.

1. Studio runs the product with sample data.
2. An agent lists the components, the screens, their states and the paths between them.
3. A program copies them into the design files. The components come first, and the screens use them.
4. Studio compares every drawing with the running product.
5. An agent corrects the differences or records why a difference is right.
6. An agent checks the files against the rules for a tidy design file.
7. A reviewer checks the result, and the import delivers the files.

**It is done** when every agreed screen, state and component is in the files, every path works, and a person finds a screen by its name.

**Today** the importer groups the drawings and the leads have instructions for step 6.
A separate automatic check before review remains open.
The first import put everything in one row of one file, which is issue 2829.

## Procedure 2: A person opens a design

**It starts** when a person opens the design of a repository or a project.

1. Studio shows the areas and the screens of the product by name.
2. The person chooses one, and the editor opens at that screen.
3. The person can click through the screens as in the product.
4. Studio shows when somebody else is changing the same file, and where.

**It is done** when the person sees the screen and can start to change it.

**Today** the editor comes from a container beside the server.
It stayed empty on 2026-12-29 in the Studio app when the app reached Studio through its secure web address.
The file of the first import needed about 80 seconds to open.

## Procedure 3: Agents design a change

**It starts** when a project changes a screen and its end result is agreed.

1. The project lead writes a task for each screen or group of screens.
2. The design agent reads the current screen and its components.
3. It changes the existing components and screens, and adds a new one only when none fits.
4. Several design agents can work at once, each on its own screens.
5. Each agent looks at the drawn result before it finishes.
6. The lead checks that the screens fit together and that every path still leads somewhere.
7. The lead asks the owner to look at the design.

**It is done** when the changed screens and all their states are drawn, and the file still follows the rules.

**On 2026-12-30** the runner shares edits immediately in every deployment mode.
After editing, an agent calls `openpencil` with `{"operation":"save"}` before committing and before calling `record_design` or `record_mocks`.
The reply confirms the file digest in the checkout.

## Procedure 4: A person changes a design

**It starts** when a person changes something in the editor.

1. The change appears at once.
2. Studio saves it without a separate step.
3. The person can undo their own change, and the work of others stays.
4. The agents that work on this screen learn what changed, by layer and by value.
5. They continue from the changed design and do not turn it back.

**It is done** when the change is kept, and every agent on this screen knows it.

**Today** the agent that recorded the design gets a message that the file changed.
The message does not say what changed, and other agents get no message.

## Procedure 5: Two participants change the same part

**It starts** when a change arrives for a part that changed since its author last saw it.

1. Changes to different parts are joined, and nobody is asked.
2. When a person and an agent changed the same part, the change of the person stays.
3. Studio tells the agent what the person changed.
4. The agent tries again with this change in mind.
5. When two agents changed the same part, the lead decides which result fits.
6. Studio asks the owner only when no participant can settle it.

**It is done** when one result stands, both authors know it, and the other version can still be seen.

**On 2026-12-30** the last accepted edit to a property wins in the shared drawing.
An edit to a deleted layer is refused with its identifier.

## Procedure 6: A change breaks the design

A change breaks the design when it removes something that is still needed.
Examples are a deleted screen that a path leads to, a deleted component that is in use, and a broken file.

1. Studio notices what the change broke.
2. It waits a short time, because the author may undo the change or move the screen.
3. When an agent made the change, Studio returns it to that agent and does not ask the owner.
4. When a person made the change, Studio shows what is affected and offers the ways to settle it.
5. The deleted part can be brought back until the question is settled.
6. No agent brings back on its own what a person deleted.

**It is done** when no path and no component is broken, or when the owner accepted the break.

**Today** nothing notices such a change when it is made.
The screens for step 4 are not designed.

## Procedure 7: The owner approves a design

**It starts** when the lead asks the owner to look at it.

1. Studio shows only the screens that changed, each beside its earlier version.
2. The owner comments on a screen, changes it, or approves it.
3. A comment goes to the design agent, and the answer appears under the comment.
4. The approval covers one exact version of the design.
5. A later change to an approved screen ends the approval of that screen only.
6. The approval of all screens moves the project to its plan.

**It is done** when every changed screen has an approval for its present version.

**Today** an approval covers the recorded sample pages.
It names no version of the design file, so a drawing can change after the approval without notice.

## Procedure 8: The approved design becomes a page and is compared

**It starts** with the approval.

1. A builder builds the screens with sample data.
2. Studio compares each page and state with the approved version.
3. The differences go to the builder, which corrects the page.
4. An accepted difference gets a written reason.
5. When the design itself is wrong, the builder reports it, and procedure 3 starts again for that screen.
6. The page is then connected to the real data of the product.
7. Studio compares it once more after this connection.

**It is done** when every approved screen matches its page, or has a reason for each difference.

**Today** the comparison runs during an import, from the product to the design.
It does not run the other way, from an approved design to a new page.

## Procedure 9: The design is delivered

**It starts** when the work of the project is reviewed.

1. The design files are in the same pull request as the code.
2. The pull request shows pictures of the changed screens.
3. When another project changed the same file in the meantime, Studio joins both versions screen by screen.
4. A screen that both projects changed is settled as in procedure 5.
5. After the merge, the repository shows the new design.

**It is done** when the base branch holds the code and the design of the same state.

**Today** Git sees a design file as one block of data, so it cannot join two versions.
One of the two projects has to repeat its design work.

## Procedure 10: The design and the code stay equal

**It starts** when code of a screen changes without a change of its design, for example through a commit from outside Studio.

1. Studio compares the changed screens with their design.
2. It lists the screens that differ.
3. A person or the lead chooses which side is right.
4. An agent then corrects the other side.
5. A repeated import updates the drawings it made and keeps the changes that people made in them.

**It is done** when the list is empty.

**Today** a repeated import updates its own drawings.
Nothing compares the screens after an ordinary change.
Studio's own design file no longer has the colours of its website, which is issue 614.

## Procedure 11: Work goes on after an interruption

1. A closed app does not stop the agents, and their changes are there when it opens again.
2. After a lost connection, the changes of the person are sent when the connection returns.
3. After a restart of the runner, each agent continues from the last saved change.
4. A change is saved exactly once, also when an answer was lost.
5. An earlier version of a design can be opened and brought back.
6. A pause of the project stops the agents, and the person can still edit.

**It is done** when no saved change is missing and none appears twice.

## What is decided and what is open

| Point | State |
|---|---|
| The design file is the source of truth. | Decided on 2026-11-07 |
| Design first, then approval, sample pages, comparison, corrections and real data. | Decided on 2026-12-20 |
| The editor is a bundled part of the Studio app. | Direction of the owner from 2026-12-29 |
| After a conflict with a person, the agent learns the change and tries again. | Direction of the owner from 2026-12-29 |
| The server has no part in the editor. | Direction of the owner from 2026-12-29. The proposal for live editing lets the server pass on the changes between a runner and an app. The two must be brought together. |
| One file for each area and one for the components. | Proposed |
| Two design agents at most for each file at the start. | Proposed |
| How long Studio waits before it reports a broken design. | Open |
| What a person sees after they break a design. | Open. It needs pictures before it is built. |
| Whether a person with the website, without the app, can edit or only look. | Open |
| Whether the approval covers a file, a screen or a single state. | This document proposes a screen with all its states. |

## How the deployment modes differ

The procedures are the same in all four [deployment modes](../modes.md).
The design files are in the repository, so they are on the machine of the runner.

- In single node local mode, the app and the runner are on one computer, and a lost connection between them is rare.
- In multi node local mode, the runner can be on another computer of the same network, and procedure 11 must cover that computer being switched off.
- In both remote modes, changes travel over the internet. The person's own change must still appear at once.
- In both multi node modes, one runner at a time holds the shared version of a file.

## The walk that shows the refactor is finished

One person does this walk in the Studio app with the design of an imported product.
The walk passes only if nobody edits a file by hand and nobody restarts anything.

1. Open a settings screen by its name.
2. Start a project that changes this screen, with two design agents.
3. Change a button on the same screen while they work.
4. Check that both agents keep the changed button.
5. Delete a screen that another screen leads to, and settle the question that Studio asks.
6. Close the app while the agents work, and open it again.
7. Approve the design, and then change one approved screen.
8. Check that only this screen asks for approval again.
9. Let the project build the screens, and read the comparison.
10. Merge the pull request while a second project has changed another screen of the same file.
11. Check that the base branch holds the design of both projects.
