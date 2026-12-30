# How the user interface import fills the design file

**Design · Decisions of 2026-12-20**

This document replaces the user interface part of the import in [the build plan](plan.md).
It changes the meaning of units 7 and 8 there.

## Decisions of 2026-12-21

The coordinator made this decision pending the owner's review.
In every deployment mode, the Import lead owns the one drawing in the Import lead's checkout.
Team leads record the inventory and page scripts for their assigned states.
They may request captures of those states.
Since 2026-12-27, a builder that holds a task of such a team may request the captures of its screens too.
A builder captures no component, and it cannot replace a capture that belongs to another open task.
The next holder of a released task can capture the screens of that task again.
The checks and the links stay with the team lead.

## How Studio processes lists from 2026-12-27

In both deployment modes, the server saves each list before it acknowledges the call.
A lead sends up to 128 declared states to `capture_ui_page` with a preview identifier and a script for each key.
The server gives each team a turn of up to 32 captures or 64 checks.
A turn can end sooner when the time or size budget runs out.
The states in a group share one drawing and the same primary fonts.
The editor loads each distinct fallback font subset once for the group.
A component and a page that uses it belong to separate groups.
The editor saves the group once and reopens the drawing for the checks.
The editor has five minutes for an interface import.
A rejected input leaves the preceding drawings intact.
The server splits the group if the editor cannot save a safe prefix.
A failed render affects only its own state.
After an unexpected server error, the list waits two seconds and then four seconds before the last attempt.
The other teams keep their turns while it waits.
A builder can submit only the captures of the pages of its task.
The lead submits keys to `check_ui_item` for those pages, changed links and final checks.
Both tools accept a caller-chosen `list_id` that identifies the same attempt across retries.
A call with that identifier alone reads the progress or the result.
The agent gets one notice when the list ends.
A call with `detail_key` reads placements or the current evidence without starting work.
A stopped start loses permission to continue and the stored results remain available.
The server carries a check across its own save only from the exact input file.
It invalidates the edited states and their dependents, including sources of links to changed targets.
The editor checks the structure and geometry of the other layers across the save.
It also compares links and the full contents of the masters used by the group.
The runner compares the pictures in up to two processes.
The server matches each pair of pictures against the last saved comparison for that state.
The pictures, the specification, the kind and the comparison code must all match for reuse.
Starting another check clears the earlier pass of that state.
The pages that use an unchanged component keep their checks even if the component fails its new check.
The component must pass before a new page check or delivery.
The Import lead registers the finished file and checks only the states that still lack a valid pass on that revision.
Studio always renders the saved layers and checks their placement and interactions.
The tools `capture_ui_page`, `add_ui_flow` and `check_ui_item` all use that same file.
A capture uses the Import lead's preview or an authorized team preview that is still running.
After integration, the Import lead can start a new preview and pass its identifier to the checks.
Only the Import lead commits and registers the combined drawing.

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
   In Personal and Connect modes, the lead sends all pages together in the `pages` list of one `add_ui_flow` call, up to 32 distinct screens.
   Each page has a `screen_key` and up to 384 entries in `links`.
   For one page the lead can also give these two fields directly.
   Each entry names a placed component by `instance_id` or a layer drawn directly on the page by its unique `layer_name`.
   The capture names an element by its `data-name`, its identifier or its tag with the first two classes, in that order.
   The drawing keeps those names, but it does not keep the page's full element tree.
   Each link gives the destination screen's `destination_key`, or sets `remove` to true to remove a click.
   Studio refuses only the affected page if a source is missing, ambiguous or repeated.
   Each flow becomes a real prototype link in the design file, and Studio's database keeps the same links.
   The check clicks each source in the browser and compares the route and state with the recorded destination.
   If a redraw would lose a linked layer, Studio names the layer and keeps the previous drawing.
   If the whole screen was deleted, Studio recreates it and reports the clicks to restore.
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
- The structural and interaction checks stay independent of the visual comparators.
  A visual result never passes or fails coverage, placement or behaviour.

## How several visual comparators are combined

The owner decided on 2026-12-20 that every component and screen is compared by several visual comparators.

- The comparators in use are these:
  - a count of clearly different pixels, with a tolerance for anti-aliasing;
  - Pixelmatch at a threshold of 0.1;
  - the structural similarity comparison with the CIE94 colour difference that Playwright offers;
  - a local comparison of contrast, structure and colour in small patches.
- Each comparator sees defects that another misses.
  The research hand-off of 2026-12-20 reported these cases on the first test run's browser captures:
  - Raising the green channel of the Allow button's fill by 8 of 255 was flagged by the structural similarity comparison alone, on 1,002 pixels.
  - Erasing 316 pixels of the Sign in screen's top border was flagged by Pixelmatch and the local comparison, while the structural similarity comparison counted no pixels.
  - Shifting a label by one pixel also split the comparators.
  - The local comparison found 12 of 12 planted defects with no flags on four harmless changes, while a flat limit of 0.5 percent changed pixels passed all 12.
- Results are compared by region, not by item.
  Each comparator's flags are grouped into regions and mapped to the captured element that contains them.
  Two failing comparators can have found two different defects, so each region is judged on its own.
- Known capture artefacts are normalised explicitly before any comparison.
  Examples are a one-pixel bounds mismatch from fractional positions and a focus ring outside a Focused variant.
- No vote is taken.
  - A region that every comparator passes is passed.
  - A region that the comparators disagree on goes to an agent for a targeted decision.
  - A region that every comparator flags enters the fix rule below.
- The agent receives one compact review entry for each unique discrepancy.
  The entry holds both crops, the location, the element and each comparator's score.
  The agent decides whether the region is a defect or a false positive, and the reason is recorded.
- Identical repeated instances are reviewed once, and the decision applies to all of them.
  A recorded decision is reused until the evidence for that region changes, and changed evidence is checked again.
- A region judged to be a defect follows the owner's fix rule.
  The agent first writes down what differs, then fixes the cause in the capture library or page script, and runs the comparison again.
  After three rounds, the agent may pass the region only with a recorded reason, such as a list, live data or a clock.
- Comparator limits are calibrated on captures the comparators have not seen, including a product with a heavy user interface.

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
