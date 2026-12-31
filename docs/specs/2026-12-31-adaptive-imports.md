# Give builders a working preview and start independent work earlier

On 2026-12-31, the owner chose a small web release before the next import.
Studio will be used to build the remaining improvements.
The [feature list](../features.md#stabilize-studio-after-importing-its-repository) records the decisions.
This is a project brief for the [Studio change workflow](../demonstration.md).
The release order and the progress views are proposals.

## What the first web release changes

In all four [deployment modes](../modes.md), the existing project runner still handles the import.
The lead instructions now separate the inputs for writing from the inputs for checking the work.
The lead can release a queued assignment when its actual inputs arrive.
The lead still decides when it is safe to remove that dependency.
The release keeps the existing limit on workers.

An import builder with a writable build task can start one private preview in its assigned working copy.
The owner must have selected the interface for this import and allowed previews.
The runner can prepare packages only under “Prepare when needed”.
“Run with existing packages” allows a launch without installation.
“Skip previews” permits neither action.
On Linux and macOS, a launch that passes `"$PORT"` as a command argument lets the runner choose another port when the requested one is occupied.
A fixed command or a Windows launch still needs its own available port.

The builder can use the managed browser to check a route and see a screenshot.
A private preview cannot supply a drawing or count as a review.
A failed private preview affects that builder alone.
When the claim ends, access ends and the server reclaims the preview on its periodic cleanup pass.
The reviewer checks the submitted work independently.
The lead still checks navigation and the integrated result in a shared preview.
That preview alone cannot prove which revision the reviewer saw.

## The next web project for Studio

Automate the decisions about shared inputs and give each reviewer a preview of the exact submission.
The requirements and trials below cover the whole workflow, including work that remains after the first release.

Let two builders work on separate parts of a web application, run their own changes and submit them for independent review.
Neither builder should have to wait for a lead to copy the work into a running application.
Keep the existing permissions, agreed scope and delivery checks.
Use the [December run](../research/2026-12-31-import-baseline.md) as the baseline.

### What a builder needs to start

The lead identifies the smallest shared example, its registration format, the sample data and the files each team owns.
Record the example at a particular revision where every assigned team can read it.
Each task states separately what it needs to start writing, to run and to pass review.
Queue all independent assignments once their own inputs are ready.
An unfinished deliverable blocks only the operations that still need its output.

For example, once the component registration format is available, four builders can write demos in separate files.
The host builder can still be finishing navigation.
The demo builders need a working host to run their checks.
Bulk capture of linked screens still waits for the saved two-page navigation check.
Screens use checked versions of the components they depend on.
Only one writer updates each shared record at a time.
If a shared input changes, reopen affected checks and preserve the rest.

### What the runner supplies

1. Give the builder a private working copy of the approved revision and its task changes.
2. Prepare the selected packages through the runner under the saved preview permission.
   Share verified downloads across compatible setups and keep writable installations separate.
   Keep the lockfile frozen and respect the installation script policy.
   With existing packages only, report missing prerequisites.
   With previews skipped, neither install nor launch.
3. When the builder needs a browser, start the preview from that copy.
   Coordinate with the [private network work](2026-12-31-preview-networks.md) for [issue 2890](../issues.md#2890-two-previews-can-need-the-same-port).
   Prefer a private network per preview where supported.
   Elsewhere, let the runner choose a free port for hosts that accept one.
   Check the expected application before reporting readiness.
   Never stop another application's listener.
4. Let the builder inspect, click, capture and correct its own changes.
   Refresh the preview when its inputs change.
   Release idle previews that Studio owns, and preserve active work.
5. Give the independent reviewer a read-only preview built from the submitted revision.
   Include the affected states, the checks performed, their results and any missing evidence.
   A builder's check cannot grant approval.
   A change during review invalidates the affected evidence.

### What the verifier must demonstrate

| Trial | Required result |
|---|---|
| Two independent demos and an unfinished host | The builders can write concurrently before the host passes review. Capture waits for its prerequisites. |
| Two different edits to the same route in separate copies | Each builder sees its own edit. The reviewer sees the submitted commit even after another local edit. |
| A builder cannot reach the package registry | With preparation allowed, the runner can provide approved dependencies. A failed setup identifies the obstacle and leaves other work running. |
| Two simultaneous preview requests and an occupied port | Both builders see the right application without choosing a port. The original listener survives. A restart leaves no duplicate preview. |
| A deliberately broken link, blank page or wrong state | The check fails. The affected operation can resume after repair without repeating unrelated approvals. |
| A clean checkout after delivery | The selected screens, states, links and drawing can be restored. Each missing item has a visible explanation. |

Use an isolated candidate and scripted fixtures first.
Compare elapsed time, waiting time, rework and verified output at the same scope before claiming a speed improvement.
The web project can ship before native execution or distributed scheduling.

## How Studio chooses a machine for each operation

The runner asks the server for the eligible machines and their available capabilities.
It supplies the target, operation, required tools and revision.
The server filters by access, connection, approved roles and available resources.
The runner proposes a match and the server reserves capacity across projects.
The selected machine checks the revision, tools and available resources again before starting.
When no machine qualifies, show what is missing and keep independent tasks moving.

| Operation | Selection rule |
|---|---|
| Discover a repository | Read the checkout once and identify shared code and platform targets without launching them. |
| Build an Android application | Consider eligible Linux, Windows and macOS machines with the required tools. Check emulator support separately. |
| Build or simulate an iPhone application with Xcode | Find a Mac with compatible tools and the requested runtime. |
| Build a Windows application | Allow a cross-build when the toolchain supports it. Verify native Windows behavior on Windows. |
| Inspect a Godot interface | Select the matching engine and graphics capabilities for the requested menu or overlay. |

The browser is the first implementation of prepare, build, run, interact, capture and verify.
Future plugins supply the corresponding native operations.
Record the target, revision and runtime for each result.
Keep a simulated preview separate from native verification.
Follow the [window sharing design](2026-12-18-import-questionnaire.md#proposed-screen-sharing) for viewing and explicit control.
An import never starts a remote control session.

In either single-node mode the runner uses its own machine and defers unsupported operations.
In either multi-node mode the server can offer compatible machines for queued work.
Active previews and shares stay on the chosen machine.
In local modes include the local server's load when it shares the runner's machine.
In remote modes account for work on the server separately from work on each runner.

## How resource usage replaces the agent count

The [web import release](2026-12-31-import-reliability.md) implements the machine budget and a lower import setting.
The remaining proposals in this section cover other operating systems and a breakdown of load by application.

Each machine has one default resource budget shared across projects.
Each import inherits the default and may choose a lower level, including during a run.
Replace the fixed import count and reconcile the machine and workflow limits so a hidden count cannot defeat this setting.
Retain explicit operational safeguards, account restrictions and independent review.

Offer Low, Balanced, High and Maximum.
An information button marked ⓘ explains the processor and memory targets for every level on focus, hover or tap.
Calibrate the percentages across operating systems before publishing them.
Show how much capacity other applications are using.
Account for work that has started but has yet to appear in a measurement.
Keep room for review and for the operating system.
Under sustained pressure, delay expensive starts and release idle environments.
Increase concurrency gradually as capacity returns.
Use conservative scheduling when measurements are missing.

## What the Import Center could show

Compare three views of the same import before choosing a layout.

- **Progress by result** shows verified screens, components, states and interactions against the agreed totals.
- **Work and blockers** shows which teams are building or reviewing, the last useful result and what would release the next task.
- **Machines** shows the current load, the chosen resource level, running environments and queued operations on each machine.

Keep one definition of completion across all views.
Show separate milestones for a usable preview, an accepted result and a restorable delivery.
Only a decision that requires a person should appear as waiting for the owner.
