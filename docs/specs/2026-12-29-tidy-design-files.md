# Design files that a person can read and open quickly

This document was written on 2026-12-29.
It records what the first import produced, what OpenPencil offers, and a proposed order of work.
Nothing in it is built.
The owner works out the design editor first and then decides on the order below.

## What is wrong with the design file of the first import

The import wrote one design file for the whole interface of Studio.
The file holds 435 screen states, 591 drawings of components and eight component sets, which together are about 185,000 layers.
All of them stand in one row on the page "Components".
The page "Screens" holds only eight small component instances.
The names of the screens are addresses with a fingerprint.
OpenPencil needed about 80 seconds to open the file in a browser, and one browser tab was reset during an attempt.
The lines between screens appear only for selected layers, and they cover each other in this row.

## What OpenPencil offers

Studio uses a build of OpenPencil from 2026-11-08.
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

## The proposed order of work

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
