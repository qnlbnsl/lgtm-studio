# Design files that a person can read and open quickly

This document was written on 2026-12-29.
It records what the first import produced, what OpenPencil offers, and a proposed order of work.
The following implementation notes distinguish the working changes from the original proposal.

## What the importer and the organizer now do

Studio uses OpenPencil 0.19.0.
The [importer](../../deploy/openpencil-tools/ui-layout.mjs) places screens on pages by area.
Each screen gets a named section, with its states side by side.
The [server](../../src/server/internal/mockups/ui_names.go) uses the agreed screen title when available.
The inventory identity stays on the layer, so the owner can rename a section without losing its states.
New components wrap into rows on a separate page.
Copying an imported section leaves the original section responsible for new states.
Overlapping notes stay in place when a capture still fits.

The organizer checks an existing Studio import against the edit records that protect a person's changes.
It records where each original layer was and which instance names and text directions were implicit.
On reopening, it reconstructs the original arrangement for the comparison and checks the actual layer contents.
A mismatch stops the export.
The next capture can recognize a moved drawing while preserving any subsequent edits.
For this import, all three supported snapshot formats matched for each of the 435 states and 591 components.

The registered drawing of the first import had ten area pages and a components page.
It was removed on 2026-12-31 to make room for a new import, and it remains in Git history at `7b7813dfc`.
The [organizer](../../third_party/open-pencil/README.md#opening-a-smaller-copy-of-an-import) exports ten smaller drawings, a file of components and a searchable index that works offline.
Each smaller drawing carries the masters and variants it needs.
Every instance with a component reference resolved after reopening the exported files.

| What was checked after reopening | Result |
|---|---|
| Sections for screens and their states | 86 screens and 435 states |
| The complete drawing | All 1,181 original prototype links still resolve |
| Links within area drawings | 629 links still work inside the files |
| Links between areas | 552 connections appear in the index with their source and destination |
| Components in the original import | All 591 component drawings and eight component sets remain |

The check compared the source layer, target layer and trigger for every link, including repetitions.
The check also verified that states fit in their sections without overlapping.
One timing trial used a fresh Node.js process for each drawing and loaded all its pages.
Reading the complete grouped drawing took 46.4 seconds.
The median for the ten areas was 6.6 seconds.

A separate test loaded only the first page with the OpenPencil 0.19 reader in Node.js.
The original import took 44.8 seconds and loaded 185,464 nodes.
The grouped drawing took 8.8 seconds and loaded 9,109 nodes.
The test renamed a section with the other pages still unloaded, saved a copy and reopened every page.
The new name and all 1,181 links survived.
Each timing is a single observation. These measurements exclude browser rendering and network transfer.

The editable source in Studio remains the complete drawing in all deployment modes.
The small drawings are independent exports.
Saving one does not update the registered drawing or another area.
In a Chromium trial on a busy machine the complete drawing took 65 seconds to show the Components canvas.
Switching to Settings took another 41 seconds.
The separate Settings file opened on the requested area in 49 seconds.
These are single observations on the first grouped export, including rendering.
Chromium reported three unavailable or substituted font faces on Settings.
Opening an area directly from Studio and managing shared edits across files remain open.
The organizer preserves similar masters so that existing instances and overrides stay intact.
The lead now checks the layout before review. Studio does not enforce a separate review gate.

## What went wrong in the first import

The import wrote one design file for the whole interface of Studio.
The file holds 435 screen states, 591 drawings of components and eight component sets, which together are about 185,000 layers.
All of them stand in one row on the page "Components".
The page "Screens" holds only eight small component instances.
The names of the screens are addresses with a fingerprint.
OpenPencil needed about 80 seconds to open the file in a browser, and one browser tab was reset during an attempt.
The lines between screens appear only for selected layers, and they cover each other in this row.

## What OpenPencil offers

The first import used a build of OpenPencil from 2026-11-08.
It was compared with version 0.19.0 from 2026-12-24, which is 986 commits newer.
The points marked "tried" were tried on copies of the design file with the command line of version 0.19.0.
The other points come from its documentation and source, and its editor was not run.

| Need | What version 0.19.0 offers | Checked |
|---|---|---|
| Order in a file | It has pages, named sections and a tool named `arrange`. | Tried |
| A change of a whole file | A script can change a file in one run, without an open editor. | Tried, about one minute |
| An editor inside another program | The package `@open-pencil/embed` opens a file in a frame and hands each save to the page around it. | Read |
| Shared components | A file can publish its components as a library for other files. | Tried, and refused for this import |
| Permanent lines between screens | It has connector lines, and `arrange` can place sections along them. | Tried |
| Click-through screens | It has none. | Read |
| Two versions of one file | A draft proposal, number 3061, compares and merges two files by layer. | Read |

Four limits matter for Studio.

- **The size of a file decides how fast it opens.** Version 0.19.0 needed about 30 seconds to read the file of the import, as long as the present version. A file with only the settings screens and the components took about seven seconds.
- **A library has a size limit of 50 mebibytes.** The components of the import passed it. Many of them are close copies of each other.
- **The command line cannot place a component of a library in a file.** The documentation describes this for the open editor.
- **Many lines are hard to read.** The settings screens alone gave 58 lines between their sections.

Click-through screens already exist in Studio, outside OpenPencil.
The recorded screens are real pages, and a click in one of them opens the next page.
The links in the design file are an addition of Studio to OpenPencil.
A proposal in OpenPencil, number 3178, would keep and copy such links, and it would not play them.

## The original proposed order of work

1. Studio moves to OpenPencil 0.19.
2. Agents may run a script on a design file. The tools that Studio gives them today leave out `eval`.
3. The import writes one file for each area of the product and one file for the components.
4. The instructions of the agents state the rules of the next section.
5. An agent checks every design file against these rules before the review starts.

Studio itself then needs one addition: a repository has several design files, and Studio lists them and opens the right one.

## The rules for a tidy design file

- A file holds one area of the product.
- Each screen has its own section, and the section has the name of the screen.
- The states of a screen stand side by side in its section.
- A name is made of words, and it holds no address and no fingerprint.
- A component exists once, and its variants belong to one component set.
- Permanent lines show only the main paths between screens.
- A link to a screen in another file stays in the flow list of Studio.

## How the deployment modes differ

The files and the rules are the same in all four [deployment modes](../modes.md).
The files belong to the repository, so they are on the machine of the runner.
In single node local mode, the editor and the files are on the same computer.
In the other three modes, the files can be on another computer, and Studio has to bring them to the editor.
How Studio does this belongs to the design of the editor, which is still open.

## What is still open

- Whether the editor becomes a bundled part of the desktop app without a part of the server.
- How Studio joins the change of a person with the change of an agent in the same file.
- What Studio shows when a person makes a wrong change, such as a deleted screen.
- How the import makes fewer and better components.
- How fast the editor of version 0.19.0 opens a file of one area.
