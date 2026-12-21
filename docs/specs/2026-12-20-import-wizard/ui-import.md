# How the user interface import fills the design file

**Design · Decisions of 2026-12-20**

This document replaces the user interface part of the import in [the build plan](plan.md).
It changes the meaning of units 7 and 8 there.

## What the user interface import produces

The owner decided on 2026-12-20 that the user interface import has two outputs.

1. **The design file in OpenPencil.**
   It holds a component library, a frame for every screen and state, and the flows between screens.
2. **Working previews.**
   A preview is the product running with sample data on the machine that holds the repository.

These two outputs serve the user interface workflow of every later project:

1. An agent designs in OpenPencil first.
2. The owner approves the design.
3. The design is built as a mockup with sample data.
4. The mockup is compared with the approved frames automatically.
5. Differences go back to the agent to fix.
6. The mockup is then wired to the product's real data.

## Why past imports left the design file empty

These findings were read on `dev` on 2026-12-20.

- The Import lead's role treats a design file as an input to keep, and never asks for one to be built.
- The acceptance checks `[design:<path>]` and `[screens:N]` pass when a file exists and enough sample-data pages exist.
  An empty design file passes them.
- The OpenPencil tool refuses every call while no design file is recorded in the checkout.
- One measured import spent about 230 agents on 32 standalone pages, and none of them reached the design file.

## How the copy is made

The owner decided on 2026-12-20 that a program makes the copy of the rendered product, and agents direct it.

1. **Previews come first.**
   The capture needs the product running with sample data.
   If the preview cannot run, the import reports why and stops its user interface part.
2. **An agent lists the components.**
   It reads the source and records every component with its source file in Studio's database, marked as not drawn.
3. **A capture library does the copying.**
   It is a fixed set of functions that run in a headless browser against the preview.
   - It reads an element's boxes, computed styles, text runs, images and icons.
   - It writes OpenPencil nodes.
     Text stays text with its font, size, weight and line height, and never becomes vector outlines.
     A flex container becomes an auto-layout frame.
     An icon becomes a vector, and an image becomes an image fill.
   - It turns a captured node into a component, or places an instance of a component that already exists.
4. **An agent writes a short script for each page.**
   The script calls the library's functions.
   It names which element is which component and which states the component has.
   It names which route in which state is which screen.
   Components are drawn first, and screens are then built from instances.
   Each item is marked done in the database as it lands.
5. **An agent adds the flows.**
   It knows each component instance and the screen that a click on it opens.
   Each flow becomes a real prototype link in the design file, and Studio's database keeps the same links.
6. **A check script compares the results.**
   It compares each component's OpenPencil render with the browser's render of the same element, then each screen.
   A result within the tolerance passes without an agent.
   Before capture, the script freezes the clock and fixes the sample data.
   A failure goes to an agent, which fixes the copy or overrides the result with a stored reason.
   Lists, random data and changing local data are expected reasons for an override.

## How the checks are divided

Comparison research handed over on 2026-12-20 adds these rules to the check script.

- Components and screens each get three separate checks.
  - **Coverage and placement** compares the independent component inventory with the saved nodes, and the listed routes with the saved screens.
  - **Visual fidelity** compares the renders.
  - **Interaction** checks that states and flows behave as recorded.
- Component defaults and per-screen overrides are stored separately.
  An explicit empty string is kept as a value, and is not treated as missing.
- The saved master component and a fresh instance of it are checked before any screen that overrides it.
- Visual fidelity uses two measures side by side.
  - The pass rule counts clearly different pixels, with a tolerance for anti-aliasing.
  - A local comparison of contrast, structure and colour in small patches finds thin defects that the pass rule misses, such as a missing border line, a rotated icon or a recoloured button.
    On 2026-12-20 it found 12 of 12 planted defects on two screens, with no flags on four harmless changes.
    The pass rule passed all 12 of those defects.
- The local comparison groups neighbouring flags into regions and names the element each region belongs to.
  Known capture artefacts, such as a one-pixel bounds mismatch or a focus ring, are normalised explicitly before comparing.
- Its raw flags do not block an import and do not start an agent.
  Its limits are calibrated on captures it has not seen, including a product with a heavy user interface.

## How a repeated import updates the design file

- Every captured item has a stable key taken from its source, such as the component's file and name or the screen's route and state.
- Studio's database maps each key to its node identifier in the design file.
- A repeated import updates matched nodes in place, rather than drawing new ones.
- A snapshot of the last import is kept, so edits made in OpenPencil since then are detected and preserved.

## What OpenPencil offers and what it lacks

These capabilities were read from the editor image Studio runs, OpenPencil 0.17.0-beta.2, on 2026-12-20.

- Text nodes with font, size, weight and line height.
- Components, instances and variants.
- Auto layout on frames and their children.
- `render`, which turns JSX into design nodes, and `batch_update`, which applies many changes in one call.
- `export_image`, which renders a node, and `diff_visual`, which compares two nodes pixel by pixel with a tolerance.

That version has no prototype links.
The owner decided on 2026-12-20 to extend OpenPencil with real prototype links, rather than drawing arrows on a separate page.
That extension is its own work unit.

## What Studio's database tracks

On 2026-12-20, Studio's database held architecture graphs, design file revisions, mockup screens, preview launches and observations, and test listings and results.
It held nothing about components, the link between a screen and its frame, flows, or check results and overrides.

New tables hold those four kinds of record.
They belong to the repository, not to a project, so deleting a project cannot remove them.

## How the deployment modes differ

The capture runs on the client that holds the repository in all [four deployment modes](../../modes.md).
The design file is written through the server's OpenPencil runtime in every mode.
In the multi-node modes, the client sends its captured nodes to the server, which writes them.

## The test run before the build

A test run checks the capture library and the check script before any unit depends on them.
It copies Studio's own website, with sample data, into a new design file.
It covers the sign-in page, one settings page, and the Button and TextField components with their instances.
It reports how accurately text, layout and fonts carry across, whether instances work, and what the check script measures.
