# LGTM Studio: the feature list

Status: **draft, not approved.** The owner lifted the development freeze on 2026-11-08 for the website build.
As of 2026-12-28, the website in `src/client/ui/` talks to the Go server in `src/server/`.
The Go runner in `src/runner/` runs agents and commands on each machine.
The owner renamed the machine program from client to runner on 2026-12-23.

Each feature has a short name, one paragraph saying what it does, and a state:
**idea** (written down, not agreed), **agreed** (the owner wants it), or
**built** (merged and working).

The state **built in the engine** refers to the retired TypeScript engine at commit `6581dded7`.
The November entries describe that engine and the browser prototype where they name their commands, settings or sample screens.
A feature is **partly built** when only some of what its paragraph describes is implemented.
The earlier comparison on 2026-11-07 used the source code.
The corrections of 2026-12-28 are based on the source and the checks in the repository.
The repository import that draws the interface is in its first real trial and remains unfinished.

An earlier, much longer list of message-board features was written for the
Synapse fork. It is at `docs/message-board/features.md` in the
`herdr-synapse` checkout, and it is the main input for section 2 below.

## Agent setup and review

The [agent and review checks](specs/2026-12-22-agent-and-review-checks.md) collect the December decisions on shared setup, custom agents and review of proposed additions.
They also describe how to check that an agent can finish the work it receives.

- **Stuck work heals by itself, and Studio repairs its own faults** (agreed, 2026-12-27, not started). Work must not stay stuck because of a fault in LGTM Studio. The feature has three levels, and issue 2748 is its first case.
  - Studio looks regularly for work that no agent, no tool and no control of the website can move. It compares the stored records with what really happened, corrects what the evidence proves, and writes the correction into the history. It never passes a review, a permission or a limit in this way.
  - When no safe correction exists, Studio collects the evidence and starts an agent that repairs the code of Studio in a checkout of its own. The agent writes a test that shows the fault, and the repair is reviewed. The other work goes on meanwhile.
  - Studio opens a pull request with the repair in the repository of LGTM Studio, and a maintainer decides about the merge. The pull request holds no names, code or data of the project in which the fault occurred.
  - These questions are open: whether a person approves the pull request before it leaves the machine, whether the repaired version may run on the person's own server before the merge, and which account opens the pull request for a person who is not a maintainer.
  - The first level behaves in the same way in every deployment mode. The other two need the source code of Studio and an account for its repository, so they are decided for each mode.
- **A video of the finished feature before the merge** (agreed, 2026-12-27, not started). When the work on a feature is done, Studio records a video of the feature in action. For a change to the onboarding, the video walks through the new onboarding from its first step to its last. The video is proof for the person who decides. Studio's own checks against the design stay separate and run before it. The person watches the video and then approves the merge or sends the work back.
- **Visual comparison disagreements** (idea, 2026-12-20, partly implemented). Studio records comparison scores and the affected image regions. Group repeated discrepancies so the reviewer can decide once.
- **Scrollable widgets** (agreed, 2026-12-19). Keep the header and controls visible when the Workers list grows. Scroll long content inside each widget so the rest of the dashboard stays in place.
- **Interactive canvases beside chat** (idea, 2026-12-19). Let a person reopen a dashboard or report and request updates without losing selections. An import dashboard could filter teams by status and open evidence for a blocked check.

## Stabilize Studio after importing its repository

- **Run independent import work as soon as its inputs are ready** (first web changes implemented, 2026-12-31).
  A builder can prepare a screen while another team finishes the sample application.
  Studio supplies the approved dependencies and a private preview of the builder's own changes.
  A builder's check is private and cannot approve the work.
  The [next web project for Studio](specs/2026-12-31-adaptive-imports.md) includes automatic dependency tracking and independent previews of the exact revision submitted for review.
  The [December benchmark](research/2026-12-31-import-baseline.md) records the delays and the work completed during the import.

- **Choose resource usage instead of an agent count** (agreed, 2026-12-31).
  Each machine has a default that all projects share.
  Each import can lower that setting.
  Studio adjusts parallel work as the load changes and keeps enough room for review.
  An information button explains the processor and memory targets of each level.
  The Import Center should offer progress views that show what is ready, what is waiting and why.
  The [progress alternatives](specs/2026-12-31-adaptive-imports.md#what-the-import-center-could-show) remain open for design.
  A proposed addition is to measure storage as well as the processor and memory, because a slow disk can hold up the database while processors are free.
  The levels should also respect the [reserved processor core](#improvements-from-the-december-31-import).

- **Choose a machine for each operation** (agreed, 2026-12-31).
  The runner asks the server which approved machines can do the work.
  A build and its native verification can need different machines.
  Use one import workflow across platforms, starting with the browser.
  Later platform support builds on [window sharing and control](#runner-display-capture-and-streaming).

- **Refresh the affected parts of an import** (implemented, 2026-12-30). Studio checks which components and screens depend on a changed declaration.
  A screen can keep its drawing when a fresh capture matches.
  A single plain title that still fits can be redrawn in place.
  A changed layout, control or ambiguous dependency calls for the ordinary checks.
  A new review can reuse a clean browser observation when its recorded inputs and requirements still match.
  For a separate translation catalog, Studio checks the text the state read during loading, theme changes and clicks.
  A change to an unused plain message can keep that check.
  Changes to a message the state read, a plural form or an ordinary script still require a fresh check.
  Without complete evidence, Studio compares the entire file.
  The reviewer gives the new submission its own verdict.
  See the [incremental import plan](../.plans/plans/incremental-imports/plan.md) and the [saved workload results](../.plans/plans/import-script-reuse/evidence/results.md).

- **Recover an interrupted setup save** (implemented, 2026-12-30). The runner checks that the saved pages still have their required files.
  After an interruption, the runner can finish a pending setup if it exactly matches the regenerated content.
  Conflicting edits remain untouched.
  See the [restore tests](../.plans/plans/import-script-reuse/evidence/restore.md).

- **Tablet and phone browser tests** (agreed, 2026-12-27). Restore routine tablet and phone runs when their layouts are designed.
  Until then, run the desktop project and check sorting, keyboard focus and channel selection in narrow windows.
  Set `LGTM_TEST_PHONE=1` to include the phone project in `pnpm test:browser`.

- **[Candidate installation](candidate.md)** (agreed, 2026-12-22). Test a changed checkout in a separate installation while keeping the task. The workflow for [changing Studio through Studio](demonstration.md) is in the repository. As of 2026-12-30, tests with scripted agents prove its course up to the release, without the merge. No real agent has run it, and no verifier has checked a real candidate.

On 2026-12-18, the owner chose to use Studio to review its own backlog after import.
Check the [open issues](issues.md) against the development branch.
Link duplicates and record evidence for verified fixes in the [closed register](issues-closed.md).
Start with sandbox and credential risks.
Then restore the test suite and investigate delays in agent startup and message delivery.
Rank remaining issues by their effect on people using Studio.
This project and the feature proposals above apply in [all deployment modes](modes.md).

## Improvements from the December 31 import

These entries come from watching an import of this repository on 2026-12-31.
They are in the order of their expected benefit.
On 2026-12-31, the owner chose all nine changes for the next web import.
The [implementation notes and measurement plan](specs/2026-12-31-import-reliability.md) describe the behavior in each deployment mode.

1. A shared component that unblocks other teams gets priority in the capture queue.
   A lead can withdraw an unstarted duplicate batch.
2. The website receives changed fields after the first snapshot.
   The drawing records a single current revision for unchanged checks.
   See [issue 2932](issues-closed.md#2932-every-change-of-an-agent-sends-its-whole-record-to-every-open-website).
3. Linux keeps one complete processor core available to the services where the machine has room.
   The host administrator manages the host reservation outside a container.
4. The worker start tool returns started, failed or waiting.
   A waiting worker reports the outcome to its lead.
   See [issue 2933](issues-closed.md#2933-a-lead-is-not-told-that-a-waiting-worker-failed-to-start).
5. A finished team releases its unused previews.
   The owner keeps previews they started.
6. The machine shares one resource budget across projects.
   An import can lower its share.
   Even Maximum leaves headroom for other work.
7. A builder opens one changed state.
   The review browser checks the submitted revision.
   An independent reviewer judges the pictures and verifies any remaining interactions.
8. The drawing retains the rotation of supported text arrows, including the arrow beside an expanded list.
9. Import team leads get shorter instructions and can request short task updates.
   The owner chose to keep the current leads on Opus.
   Try one cheaper lead on a later import and compare the cost and the accepted work.

## Talking to leads

On 2026-12-20, the owner chose to run [voice in the window](specs/2026-12-20-voice-in-the-window.md).
The device connects to the provider for audio.
Studio authorizes the call and tool requests.
This is an agreed change for every deployment mode.

On 2026-12-18, the owner chose [voice conversations with leads](specs/2026-12-18-lead-voice-design.md) for personal and shared installations.
The owner can enable Voice in an existing chat, ask for a plain-language summary and open the message behind it.
The Studio lead has one voice.
Repositories and projects each receive a persistent voice in round-robin order within their level.
A handoff uses a different voice whenever one is available.
Studio supplies the tools for reading progress, opening evidence, consulting leads and handing off the call.
The first voice add-ons ship with Studio and appear as Built in on the Add-ons page.
Later, people can add a voice from the public catalog or paste a Git link on that same page.
The add-on includes its provider's translation code.

## Add-ons and Home

- **Built-in add-ons start enabled** (agreed, 2026-12-14, built).
  The Default tab on Home has Needs attention, Agents waiting on you, Coming up and Recommendations.
  The Activity dashboard groups Working now, Workflow runs and Usage.
  Each widget can be turned off separately.
  Studio keeps the person's choices and layout across restarts.
- **Install a dashboard or widget** (agreed, 2026-12-14, built).
  The server reads the catalog and verifies the published package before installation.
  People can also choose a public Git repository or a folder on an approved runner.
  The runner can create a template for either kind of add-on.
  These add-ons describe a view of Studio data.
  They cannot run a program or contact another service.
- **Read project and agent status** (agreed, 2026-12-14, built).
  The Studio Model Context Protocol service starts with no callers.
  Each caller needs its own token and explicit read permissions.
  The owner chooses which projects the caller can see.

A local server saves the catalog and layouts in SQLite.
A dedicated server saves them in PostgreSQL.
Only the selected runner reads a local source folder.
The server keeps the approved view so the folder does not have to remain online.

## Desktop diagnostics

- **Debug settings and a live log window** (agreed, 2026-12-13, built).
  A desktop user can inspect logs locally and optionally send new records to a paired collector.
  In each deployment mode, the window shows only the services the app runs on this machine.
  The standalone website has no control over desktop capture.
  See the [desktop instructions](../src/client/electron/README.md#read-diagnostics-in-studio).

## Studio memory and recovery

- **Recover a managed checkout** (agreed, 2026-12-19, built).
  In Personal and Connect modes, the runner protects Git worktree registrations during cleanup.
  A project lead or a team lead can restore its own registration or a direct worker's on the same machine.
  A sandbox can update its own Git index and commit files.
  The shared worktree registry stays read-only in the sandbox, including entries added after launch.
  When a managed checkout fails the folder check, the chat offers "Repair and resume".
  The runner checks the registration before starting the agent.
  Recovery preserves the working files and refuses a mismatch with the assigned branch.
- **Private Studio data repository** (agreed, 2026-12-18).
  Offer regular backups of the entire Studio server database to a dedicated private Git repository.
  Give the owner recovery codes during setup and encrypt each backup before upload.
  Leave OpenBao, the operating system keyring and runner worktrees outside the backup.
- **Agent continuity across harnesses** (idea, 2026-12-18).
  Give the same lead its relevant Studio preferences, repository knowledge and unfinished work when the owner changes models or harnesses.
  See [Studio memory and recovery](specs/2026-12-18-studio-memory-and-recovery.md).

## Future add-on types

- **Harness** (idea, 2026-12-18).
  Let a plugin add support for the Agent Client Protocol (ACP), an interactive terminal session or both.
  Advertise and verify each supported mode separately on each runner.
  Keep account access, isolation and permissions under Studio's control.

- **Integrations** (future add-on type, agreed 2026-12-18).
  Add Integrations alongside Control, Voice, Widget and Dashboard.
  Define how a person connects an external account, reviews access and disconnects it.
  Keep credentials out of repository settings.

- **Figma** (future plugin under Integrations, agreed 2026-12-18).
  Connect a Figma account with read-only access and link a design to its original file.
  Track the imported revision and offer a comparison when a newer version is available.
  The proposed default keeps the imported design until the owner chooses to update it.
  Disconnecting leaves the imported copy usable.

## Exploring services under Design

- **Project-specific plugins** (agreed, 2026-12-18).
  Deliver the Playground, Database Explorer, sample dataset tools, documentation viewer and preview providers as plugins.
  Show controls only in projects where the enabled plugin applies.
  Keep command-line interaction in Terminal.

- **Shared sample datasets** (agreed, 2026-12-18).
  Use one environment selector across interactive mockups, the Playground, Database Explorer and automated test setup.
  Offer Empty, Typical, Heavy and Edge cases alongside datasets the owner creates and saves.
  Each test run uses an isolated copy of the selected dataset revision.

- **Portable fixtures and sample data imports** (agreed, 2026-12-18).
  Store reusable dataset definitions and generators in `.lgtm/fixtures/`.
  Generate large datasets on demand.
  Accept comma-separated values (CSV), JavaScript Object Notation (JSON) and database dumps.
  See the [sample data design](specs/2026-12-18-service-import.md).

- **Application programming interface (API) Playground** (agreed, 2026-12-18).
  Prepare and send requests to a sample service and inspect its responses.
  The proposed **View docs** action opens the project's documentation or a local OpenAPI viewer in the existing Browser.

- **Database Explorer** (agreed, 2026-12-18).
  Show tables and their relationships in a crow’s foot entity–relationship diagram.
  Explore the same sample database used by the Playground.
  Allow row edits and custom Structured Query Language (SQL) queries only in disposable development databases.
  See [Importing a headless service](specs/2026-12-18-service-import.md).

## Scheduling browser checks and tests

On 2026-12-19, the owner chose adaptive scheduling for Personal and Connect.
The review browser shares one Chromium instance and isolates each agent's live tab.
It measures memory and process use during bursts and adjusts the number of simultaneous checks.
It releases idle tabs under pressure and queues work across agents.
Studio retries a lost read once and avoids repeating a click that may have taken effect.

Each test runner reports the peak memory of its test group when available.
Otherwise, it reports the highest memory use of an individual command.
Studio estimates the memory needed per worker from the last sixteen completed parts of the same repository, definition, suite and operating system.
It uses each compatible runner's latest load, configured slots and measured costs to plan work.
If a runner loses headroom, Studio can move queued work to another eligible machine.
A running test keeps its assignment.

## The repository conversation during an import

On 2026-12-20, the owner separated the repository conversation from the import lead in Personal and Connect.
The repository chat shows its empty history and a stopped agent until the owner sends a first message.
Opening the repository or completing a direct import does not start the repository agent.
The import lead stays in the import project.

A future check could compare commits made outside Studio with the repository index.
It could identify affected screens and test suites before waking the repository agent to investigate a specific problem.
This check is deferred in both modes.

## Verifying interactive imports

- **Use project reviews for imports** (implemented, 2026-12-20).
  In Personal and Connect, an import is a project with a shorter workflow.
  Keep the import inventory, parallel tasks, integration and evidence checks.
  Use the existing project review service for each deliverable's independent review.
  Record the reviewer, findings, risk scores and decisions in the same review history that feeds the project graphs.
  Use the workflow's reviewer policy, full review rounds, escalation thresholds and approval limits.
  Apply the repository's limits on automated review rounds.
  A replacement reviewer continues the same review history.
  An import needs no separate planning review or product test cycle.

- **Score import findings by impact** (implemented, 2026-12-20, [issue 2502](issues-closed.md#2502-a-browser-diagnostic-can-stop-a-working-import)).
  In Personal and Connect, require evidence for the agreed outcome by default.
  Reserve a clean console requirement for an explicit owner choice.
  Only the `[console:strict]` tag makes every console error an automatic failure.
  A reviewer verifies requirements written in prose and any exceptions the owner approved.
  The browser reports console diagnostics separately from exceptions, blocked requests and incomplete actions.
  The reviewer compares the same action and fixtures in the saved preview and a direct run of the same build when diagnosing a frame restriction.
  A score below 150 is a minor note.
  A score from 150 through 399 is a major defect.
  A score of 400 or more is a blocker.
  The chart gives those findings one, three and nine points respectively.
  Record a repeated harmless diagnostic once with its affected views.
  Let a verified interaction pass with a minor finding without spending a repair round.
  Apply the same rule to browser observations and the independent verdict.
  Keep missing evidence, broken required interactions and isolation violations blocking.
  A missing graphics or media capability leaves verification open while the lead looks for a suitable runner.
  Two identical incomplete reports or three consecutive incomplete reports pause verification.
  An incomplete report uses no product review round.
  For a canvas or stream, check the expected scene or frame progression and the response to a control.
  Escalate only when Studio needs a decision on scope or access, or cannot resolve a material blocker.

- **Mockup approval for subsequent projects** (agreed, 2026-12-18).
  Default to **Significant changes** for new screens, changed layouts and new interaction patterns.
  Offer **Automatic** and **Always** as alternatives.
  Every mode requires independent verification of the preview.

- **Keeping designs current after import** (agreed, 2026-12-18).
  Design each interface change in OpenPencil first.
  Convert the design to working components and preview them with sample data in Mocks.
  Wire those components to the application and verify the same behavior again.
  Refresh the affected design links, architecture and repository guide with the change.
  See [how projects maintain the imported design](specs/2026-12-18-web-import.md).

- **Repository memory** (agreed, 2026-12-18, in the import trial). The guide is `.lgtm/repository.md`.
  Keep a short guide in `.lgtm/` so a new agent can understand the repository and find the relevant code.
  Refresh the affected entries as the repository changes.

- **Recommendations from an import** (agreed, 2026-12-18).
  Give the import lead a tool to save a finding and a proposed follow-up project on the Studio server.
  Group verified existing product defects by cause and order them by severity.
  Deliver the import with those findings and require repairs for defects the import introduced.
  Continue the rest of the import and surface the recommendation afterward.
  Keep product refactoring outside the import.
  See the [repository handoff](specs/2026-12-18-existing-project-imports.md).

- **Choosing how to build interactive mockups** (agreed, 2026-12-18).
  The original design asked the mockups lead to check whether the existing frontend could run on sample data.
  The import lead was to recommend a viable approach and ask the owner to choose before building.
  A separate preview could reuse components or recreate them independently.
  As of 2026-12-28, the import lead asks for permission to launch the application after the owner finishes Extras.
  The owner can allow preparation when needed, use existing packages or skip previews.
  See the [web import choices](specs/2026-12-18-web-import.md).

- **Interface import checklist** (agreed, 2026-12-18, changed during implementation). The original choices were as follows.
  Show designs, interactive mockups, the component library, sample data and application previews directly in the import question.
  Preselect applicable items and explain dependencies as the owner changes the selection.
  Default to Complete coverage and offer Essential or Custom alongside the workload estimate.
  Independently verify the selected coverage and return omissions to the responsible team.
  As of 2026-12-28, Extras offers **Now**, **As you go** or **Skip** for each available item by component.
  Only **Now** adds work to this import.

- **Responsive previews and themes** (agreed, 2026-12-18).
  Use the application's breakpoints and allow free resizing in web previews.
  Automatically capture and verify light and dark appearances when the application supports both.
  Keep the variants together under one screen.

- **Design sources outside the repository** (agreed, 2026-12-18).
  If the owner selects editable designs without a confirmed source, ask whether they have one elsewhere.
  Support repository files and manual uploads without a plugin.
  Offer a Figma link when the integration is available.

- **Import Command Center** (deferred on 2026-12-18, now in the import trial).
  On 2026-12-20, the owner chose the Import center for the project's Command center tab.
  The steps are Discover, Products, Extras and Import.
  The original request was as follows.
  Give the import project a layout that shows which parts are running, finished, skipped or waiting.
  Show what each blocked part needs and link to the relevant action.
  Keep the first release of the import workflow independent of this layout.

- **Independent parts of an import** (agreed, 2026-12-18, in the import trial).
  Studio shows what finished, what the owner skipped and what each remaining part needs.
  The design calls for a missing machine to affect only the work that depends on it.
  The [iPhone example](specs/2026-12-18-existing-project-imports.md) shows how to connect a Mac or continue from the saved branch.

- **Combined repository import** (agreed, 2026-12-18, partly implemented).
  As of 2026-12-28, Studio skips Products for a single product.
  The original design called for the following behavior.
  Show a product checklist only when the repository contains multiple products.
  Select active products by default and explain why deprecated products are unchecked.
  One import lead plans the work for the selected products.
  Product teams work in parallel and share common assets.
  Track progress separately so that a blocker affects only the work that depends on it.
  See the [combined repository example](specs/2026-12-18-import-examples.md).

- **Library discovery during import** (agreed, 2026-12-18).
  The import lead records existing examples and tests during ordinary discovery.
  A possible library adds no required verification work.
  The owner chooses any usage checks or test runs.

- **Static websites during import** (agreed, 2026-12-18).
  Use the existing web import and preview for plain and generated sites.
  Discover pages, assets and navigation and prepare only the dependencies the site needs.

- **Shared desktop import** (agreed, 2026-12-18).
  Use one workflow for macOS, Windows and Linux.
  Match each requested native preview to a compatible runner and keep verification optional.

- **Mobile import** (agreed, 2026-12-18).
  Offer Android emulators and Apple simulators on demand.
  Defer physical phone and tablet support to a later iteration.

- **Cross-platform import** (agreed, 2026-12-18).
  Import shared code once and show platform-specific components on the same architecture map.
  Reuse designs and sample data while tracking setup and verification separately for each target.
  Keep framework-specific behavior in plugins.

- **Desktop shells with web interfaces** (agreed, 2026-12-18).
  Combine web and desktop discovery in one import.
  Show the connection between the interface and its desktop host on the architecture map.
  Label simulated desktop actions and track native results separately.

- **Browser extension import** (agreed, 2026-12-18).
  Extend the web import through a plugin that reads the manifest and maps the extension's parts.
  Offer an optional preview in a disposable browser profile through the existing Design views.

- **Optional import plugins** (agreed, 2026-12-18).
  Let plugins extend discovery, setup and previews for any project type.
  Keep ordinary repository work available when a host application or matching Studio plugin is missing.

- **Start projects during import** (agreed, 2026-12-18).
  Make the verified repository guide and architecture overview available to new projects while other import teams continue.
  Keep unfinished assets on the import branch.

- **Resume selected import work** (agreed, 2026-12-18).
  Save the reason and prerequisites for each deferred target in the portable setup.
  Match those requirements on clone without calling a model.
  Offer newly possible work quietly and let the owner request individual parts later.

- **Infrastructure in Architecture** (agreed, 2026-12-18).
  Show an Infrastructure tab inside Architecture only for repositories with infrastructure definitions.
  Use generic icons to map declared resources and their relationships.
  Plugins can add provider-specific detail and optional checks.
  See the [infrastructure import case](specs/2026-12-18-import-questionnaire.md).

- **Data pipeline discovery** (agreed, 2026-12-18).
  Show sources, transformations and destinations in the existing Architecture map.
  Defer changes to tab visibility until people can discover which views are available and why.

- **Machine learning import** (agreed, 2026-12-18).
  Discover models, datasets, training and inference commands, dependencies and hardware requirements.
  Keep large downloads, hardware reservations and execution separate from discovery.
  Leave specialized capabilities to plugins.

- **Embedded firmware import** (agreed, 2026-12-18).
  Identify target boards, toolchains, dependencies and hardware interfaces without a connected device.
  Document build, flashing and debugging commands.
  Leave simulation and physical device access to future plugins.

- **Game import** (agreed, 2026-12-18).
  Discover the engine, scenes, assets and gameplay systems without downloading or launching the engine.
  Limit OpenPencil work to the game's interface.
  Use streaming and **Take control** for optional playtesting and plugins for engine-specific support.

- **Architecture coverage** (proposal, 2026-12-18).
  Show the initial folder map while the Architecture agent groups code by responsibility.
  Verify that each active source file belongs to an area or has an explicit exclusion.
  Save descriptions of the important files and routes in small batches and show the remaining count.
  Carry verified descriptions through renames and revisit changed interfaces.
  Opening a screen should trace its requests, server handlers and data on one board.

- **Test integration during import** (agreed, 2026-12-18, partly implemented).
  As of 2026-12-28, the owner chooses testing in Extras.
  The import can save test settings without running a baseline.
  The original design called for the following choices.
  Offer Discover only, Configure testing and Configure and run.
  Default to registering suites and their environment requirements without running them.
  Record existing failures as recommendations when the owner requests a baseline.
  If no tests exist, suggest a separate testing project after import.
  See the [shared testing choices](specs/2026-12-18-import-workflow.md).

- **Development tools and project packages** (agreed, 2026-12-18).
  The design calls for the import to save the environment definition in `.lgtm/`.
  The runner would prepare the environment on first use under its Automatic, Ask first or Manual preference.
  As of 2026-12-28, only **Prepare when needed** permits the import to install packages for previews.
  The design also calls for each machine to share installed tool versions across Studio launches.
  Each working copy keeps its own writable dependencies.
  Prefer disposable containers for supporting services and reuse compatible Docker Compose definitions.
  Reclaim unused, reproducible environments under disk pressure and restore them on demand.
  The [web import design](specs/2026-12-18-web-import.md) covers mixed-language projects and native checks on another machine.

- **Trust for automatic dependency installation** (agreed, 2026-12-18).
  Trust a single repository, trust a verified GitHub account or organization, or ask for each installation.
  Store trust on the Studio server and respect each machine's installation preference.
  See the [first-use workflow](specs/2026-12-18-import-workflow.md).

- **Parallel import discovery** (agreed, 2026-12-18, in the import trial).
  The original design assigned the Architecture agent to the import lead.
  It specified High complexity for both.
  As of 2026-12-28, Studio starts the Architecture job separately.
  The import lead assigns read-only workers to products, dependencies, the interface and tests as capacity permits.
  Discovery workers start at Medium and can move to High individually.
  The lead uses early results to prepare the repository guide and combines duplicate questions.
  See the [parallel discovery checks](specs/2026-12-18-import-examples.md).

- **Repository chat on demand** (agreed, 2026-12-18, implemented with changes).
  The original design put the setup result or import invitation in repository chat.
  As of 2026-12-28, **Start importing** opens a separate import project.
  The repository agent starts when the owner sends a message that needs an agent.
  The owner can choose the import lead's harness and model or use the import model order.

- **Import delivery** (agreed, 2026-12-18, changed during implementation).
  The original decision called for the database to remember a skipped wizard for the repository.
  It required a separate Git worktree for `lgtm-studio-import`, even for a fresh clone.
  Basic setup, full imports and targeted imports were to use the selected base commit and exclude uncommitted changes.
  Skipping was to create only the basic configuration.
  Studio was to commit and push the result.
  The plan called for merging a verified import as soon as the allowed work finished.
  After a skipped wizard, Studio was to ask in repository chat who should merge basic setup.
  Existing imports were to keep their original delivery choice.
  As of 2026-12-28, **Start importing** shows whether delivery uses a GitHub pull request, a local merge or both.
  Without either route, the changes stay on `lgtm-studio-import`.

- **Import completion report** (agreed, 2026-12-18, partly implemented).
  The original design called for one concise summary in repository chat after delivery.
  It proposed links to verified results, discoveries, skipped work, deferred checks and recommendations.
  Include the Git outcome, elapsed time and available resource measurements.
  Offer **View report** and **Start project**.
  As of 2026-12-28, the lead submits a session report when the owner ends the import.
  Studio checks the selected work and records a complete or partial result.
  Delivery is a separate step.

- **[Shared import workflow](specs/2026-12-18-import-workflow.md) (proposed, 2026-12-18, in its first real trial).**
  Studio checks for saved setup before starting an agent.
  The original proposal offered a wizard once for a new repository.
  As of 2026-12-28, the owner can start an import or use saved setup when available.
  The [import lead](specs/2026-12-18-existing-project-imports.md) coordinates the selected products and independent teams.
  The [web walkthrough](specs/2026-12-18-web-import.md) shows how the owner chooses installation, interface work and test integration.
  Use the [design questionnaire](specs/2026-12-18-import-questionnaire.md) for each case.
  The [sample repositories](specs/2026-12-18-import-examples.md) cover automatic dependency installation and recovery.

- **[Automatic verification of saved mockups](specs/2026-12-18-mockup-verification.md) (idea, 2026-12-18, partly implemented).**
  In the import trial, Studio compares the drawing with captures of the running application.
  The original proposal also called for the following checks.
  Check the saved screens and interactions in the background.
  Record what each control should do and what actually happened.
  Have an independent reviewer check for omissions before delivery.

## Installation and configuration

- **A desktop app containing the Personal installation** (agreed, 2026-12-08, built).
  Single node local mode (SNLM) puts the server and its only runner on the person's computer.
  The desktop app contains everything needed for that Personal installation.
  It starts the local server and runner itself.
  It opens the website and uses the local server secret so the person needs no Studio password.
  Packaging covers macOS, Windows and Linux. [The desktop README](../src/client/electron/README.md) describes what it does today.
  The separate [desktop app design](specs/2026-12-08-snlm-desktop-app-design.md) defines the implementation.
  See [the deployment modes](modes.md) for the distinction from a server with separately joined runners.
- **Standalone installer and startup at login** (agreed, 2026-11-05).
  Install the `lgtm` command and let the owner start the service at login.
  The original proposal included an optional Herdr plugin and the `lgtm` command.
  The Go programs are `lgtm-server` and `lgtm-runner`.
  The desktop can start the local services without Herdr.
- **Project configuration in `.lgtm`** (agreed, 2026-11-05).
  Define the folder's contents and loading rules in the next piece.
  The owner decided on 2026-11-11 that `lgtm init`, run in a repository,
  creates the folder. It writes the template files, puts the project in setup
  mode, copies the global settings from `~/.lgtm` when LGTM Studio was set up
  globally before, and starts the setup conversation with the owner's
  preferred harness.
  Agents can read the folder under the proposed settings protection.
  As of 2026-12-28, repository setup uses the website and the runner.
  The Go programs have no `lgtm init` command.
- **An overridable default workflow** (agreed, 2026-11-05, built).
  LGTM Studio ships a default workflow.
  People can override its team definitions and instructions.

## 1. The foundry: roles and their lifecycle

- **Default role instructions** (built). The server ships the role texts in `src/server/internal/teams/roles/shipped/`.
  A start uses the agent profile and the instructions composed for that agent.
  The owner edits instructions in Agent files and profiles in Workflows.
  See [the role instructions document](roles.md).
- **Repository role overrides** (built). A repository can supply an agent profile and its prompt. A change takes effect after the owner approves the committed version.
- **Role instruction editor and file commands** (built). The website reads and saves role instructions through the Agent files service.
- **Evidence before done** (idea). Check that a reported completion names an existing branch head and that required checks have finished.
- **No run notes in commits** (idea). Reject a team merge that adds run notes, reports or scratch files according to an owner-approved rule.

- **Repeat the roles stall check without the cache wait** (agreed,
  2026-11-05). The retired engine offered `pnpm live-check:roles --skip-timed-flush`.
  It skipped the cache timer and reported an incomplete run with exit code 1.
  The current package has no such script.
- **LGTM Studio tools need no harness approval** (agreed, 2026-11-05). An agent
  was to be able to call Studio's own Model Context Protocol (MCP) tools in every permission mode.
  The runner supplies the tools for the agent's start.
  The server checks the caller's rights. Other servers and native
  file and command tools continue following the selected mode. The settings
  belong to the managed session or process, not the owner's harness settings.
- **Orchestrator** (built as the project lead). The project lead receives the goal and coordinates the work.
  It can start team leads and workers within its workflow's permissions.
- **Team leads** (built). One per team. A lead plans its team's work, hands it
  to workers, and reports to the project lead.
- **Worker kinds** (built). A worker has a role, such as builder, reviewer or explorer.
  Its profile supplies instructions and its harness runs the session.
- **Start, stop, and reuse** (built). A lead can start and stop workers.
  It can assign another task to an existing worker.
- **Two run modes for every harness** (partly built). The website offers the modes the runner supports for the harness.
  - **ACP mode** (built). The runner opens an Agent Client Protocol session and sends prompts.
    It reports text, tool calls and permission requests to the server.
    The recovery commands of units 6a to 7a belonged to the retired engine.
  - **Interactive mode** (partly built). A runner with support for interactive Claude Code runs the program in a terminal.
    The owner can watch and type in that terminal from the website.
  - **Agents' sessions in the terminal panel belong to the interactive mode**
    (decided 2026-12-03). The original design called for read-only viewing until takeover.
    The interactive parity change allows input as soon as the terminal attaches.
    The owner can switch a supported agent between interactive and ACP modes.
    See
    [the agent terminal design](specs/2026-12-03-agent-terminal-design.md),
    rules 6 to 12.
  - **A shell tool of LGTM Studio's tool server** (idea, 2026-12-03, for
    later). The `lgtm` tool server offers a shell tool that runs each
    command in a pseudo-terminal held by a keeper on the runner, and the
    harness's built-in shell is turned off for agents. Every agent's command
    then lives in the runner, so the owner watches it live and takes over
    the same process, in the ACP mode and for every harness. It needs a
    check that each harness can turn off its built-in shell, and that agents
    work as well with this tool.
  - Both kinds of agent share one board, roster and thread view. An ACP agent
    receives a post as a prompt. Since 2026-12-06,
    the keeper pastes a post into an interactive agent's editor without a
    marker line. It holds the owner's keys while it sends the post and waits
    for a matching prompt hook. See the [interactive parity design](specs/2026-12-04-interactive-parity-design.md).
- **Several accounts for every harness** (agreed, 2026-11-01, partly built).
  The server holds multiple sign-ins for harnesses that use accounts.
  The owner can pick a sign-in or let Studio choose an eligible one.
  OpenCode can use a local model server without a sign-in.
  The original design allowed several accounts, such as two ChatGPT accounts for Codex or three Cursor accounts, with work spread across
  them. Each account is its own sign-in, kept apart by its own home
  directory (`CODEX_HOME` for Codex, `CLAUDE_CONFIG_DIR` for Claude Code) or
  by its own API key, plus any extra environment variables. Starting an agent
  names an account, or asks for any account of that harness. Secrets are
  stored as references and never written to the event log. The design is T3
  Code's "provider instances", including Codex's "shadow home", which lets
  two Codex accounts continue the same threads. See T3 Code's
  `docs/user/providers-codex.md`, `providers-claude.md` and `cursor.md`, and
  `packages/contracts/src/providerInstance.ts`, at commit `6fc9144`.
- **A token for every agent** (built in the engine, units 5a and 5b).
  The retired engine passed an agent token in an environment variable.
  The runner now binds tool access to the agent's start.
  Borrowed from T3 Code. See
  [research/t3-code.md](research/t3-code.md), item 1.
- **LGTM Studio's tools over MCP** (built). The runner offers tools for posts, work and questions through the Model Context Protocol.
  A start receives the tools its profile permits. See research item 1.
- **A permission ceiling** (built). A worker cannot get a permission level above the ceiling passed down by its leads. See research item 6.
- **Hand-offs built from records** (built in the engine). The retired engine assembled a replacement brief from existing records without a model turn.
  The Go server can request a handoff from the agent and use its saved response when opening a new session. See research item 5.
- **Role rules enforced** (built). The server checks the calling agent's authority before allowing an action. A workflow controls which agents it can start and which work it can delegate.
- **Return Claude Code to the session folder after commands** (2026-12-19). The Agent Client Protocol launch sets `CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR` to keep the next turn in the checkout. A command can still change folders while it runs. Standing rules must still verify a command's target separately (roles round 2, N5).

## 2. The message board

- **Channels and direct messages** (built). The server creates channels as they are needed.
  A team channel holds its lead, its workers and the owner.
  The project lead and team leads share the Leads channel.
  Direct messages connect two agents or an agent and the owner.
- **Wake rules** (built). A post can ask for a reply or require an action.
  An informational note needs neither.
- **System events in a log** (idea). Joins, exits, and status changes go to
  an event log, not onto the boards that agents read.
- **A mailbox per agent, with receipts** (partly built). The server records posts and attempts delivery to the addressed agents.
  A post remains available through `read_posts` if the wake is refused.
  The thread shows messages and the agent's replies. See research item 3.
- **Wake Claude without typing** (idea). Each Claude agent keeps one
  long-lived `Monitor` running an LGTM Studio command that prints a line only when
  a post needs it. Claude Code starts the turn by itself, and nothing is typed
  into the pane. Other agents keep a typed nudge that only fires when the
  agent is idle. See research item 2.
- **Wait results that say why** (partly built). A lead can use `list_workers` and `read_worker` to see a worker's open requests and who can answer them.
  The exit codes for done, failed and waiting belonged to the retired engine's `lgtm wait` command. See research item 7.
- **Post kinds** (built). A post can be a note, question, request, handoff, blocked report, completion report, decision or answer.
- **No acknowledgement-only posts** (idea). Refuse a reply that needs no reply to a post that needed none, to stop "thanks" posts. This is item 10 of the Synapse list, and it is not in the board's first plan.
- **Purge a board post** (agreed, 2026-11-25, built on 2026-12-05). The owner can remove the text of a post that holds a secret by mistake.
  The purge also covers every copy of the post's text that the server keeps, such as the message that woke an agent.
  The button "Purge post" on the Message board calls `PurgePost` of the work service, and the post keeps its author, its time and its place.
  The purge does not rewrite an agent's transcripts, and this is a named limit that the owner decided on 2026-12-05.
  The text that an agent itself read with its tool, or quoted in an answer, stays in that agent's transcript, in the agent's stored tool output and in its own answers.
  The same ruling points secrets at a vault on the server instead, so that an agent uses a tool's key without reading it.
  Issue 326, which is closed, holds the details, and issue 2017 holds three narrow races of the purge.
- **Back-off and an investigation agent for a refused duty** (agreed, 2026-11-25). A duty that the server keeps refusing is retried with a growing wait between tries.
  After three refusals, the server starts an investigation agent, which is a short job in the background on the account with the lowest usage.
  It finds out why the duty is refused and reports to the project lead, so that the lead's own context stays small.
  The section "An investigation agent after three refusals" of the foundation design records the ruling of issue 336.
  The server already retries some work, including starts after a usage limit. The investigation agent remains a proposal.

## 3. Threads

- **One thread per agent conversation** (built). The website shows messages, approvals, tool calls and file changes in the agent's thread.
- **Threads where the owner already works** (idea, 2026-11-01). The owner
  works in the terminal, with Herdr open inside Cursor and everything else
  hidden, and found T3 Code's separate chat window awkward to work beside.
  So threads should also be readable and answerable in two places besides
  the web page: a thread viewer that runs in a Herdr pane, and a Visual
  Studio Code extension, which Cursor can also run. Forking Visual Studio
  Code itself was considered and set aside, because keeping a fork of an
  editor current is a large, permanent job. Both views are clients of the
  same client API.
- **Steer a thread from any client** (partly built). The owner can read, answer and interrupt a thread in the website and desktop app. A separate phone app remains an idea.

## 4. The client API

- **One authenticated API for every client** (built for the website and desktop app). The website uses the authenticated services in `src/contracts/proto/lgtm/v1/`.
  The desktop app opens the same website.
- **Device pairing** (dropped for phones and browsers by the owner on
  2026-11-03, in favour of one password; a pairing code remains allowed for
  worker machines). A new device is added with a one-time pairing
  code, as described in [the earlier security design](https://github.com/qnlbnsl/lgtm-studio/blob/cb44c4bc4f17c8db336dd9eefc7a5efe653de5b0/SECURITY.md).
- **Live updates** (built). Server watches stream changes to board posts, threads and agents.
- **Updates that survive a sleeping phone** (partly built). The website reconnects its watches and reads fresh state.
  The server keeps receipts for keyed writes so that retrying the same request can return the original result. See research item 9.
- **A browser terminal that cannot type into the agent** (original idea). The proposal called for read-only replay of terminal output.
  As of 2026-12-06, an attached interactive agent terminal accepts input. See research item 10.
- **Four phone alerts** (idea). The phone is alerted only for an owner
  question, an agent stuck on an approval, a stall that reached the owner, and
  a failed run. See research item 11.
- **Agents run in a sandbox** (agreed, 2026-11-05, built on Linux and macOS).
  The owner chose bubblewrap on Linux to keep worktree files owned by the owner.
  Manual runs of Codex and Claude Code used it on 2026-11-05.
  The runner uses Seatbelt on macOS.
  Machine settings report the isolation probe. A start that requires unavailable isolation is refused.
- **Agents use API keys without holding them** (idea, 2026-11-05). The
  engine runs a tool server such as Firecrawl's outside the sandbox with the
  key, and agents call the tool. A proxy that swaps a placeholder for the real
  key may follow for scripts. Trusted steps such as test commands run outside
  the agent's sandbox. It is not built.
- **macOS support for the ancestry check, engine and client** (agreed).
  On 2026-11-01 the owner chose Linux first and deferred macOS.
  The ancestry check belonged to the retired engine.
  As of 2026-12-28, the desktop and runner support macOS.
- **Filtered live updates** (idea). A subscription for phones that is filtered by agent and by event kind, with checkpoints that keep the cursor moving.
- **One password login** (built). The service reads the password from the environment variable `LGTM_WEB_PASSWORD`, and the dashboard asks for it. One person uses LGTM Studio, and a logged-in session is the owner. This replaces the device pairing entry above (client API rows 184 to 188).
- **Owner phone notification actions** (built, 2026-11-08). The owner can
  retry a failed notification through the configured service and send a real test
  notification. Retry validates the displayed generation and attempt, and records
  the next result and its time. A test creates no alert and stores no carrier
  response. Declining the first waiting request's phone notification offer is
  remembered across service restarts.
- **Phone alerts through one sender** (built). The Go notification service delivers phone alerts through ntfy. It also supports email.
- **Mobile login** (later). Starts by looking at what Home Assistant does.
- **VS Code extension** (later). One of the last things, along with the mobile app, by the owner's answer of 2026-11-03.

## 5. The stall watch

The project lead and the owner lead the work. The stall watch is the part of
LGTM Studio's background service that keeps every agent moving without
spending their turns. It never decides what the work is; it only notices when
an agent has stopped and nudges it back, or tells its lead.

- **Stall detection** (built). The stall watch checks assigned work, workers and leads against the times in Settings.
  It can nudge an agent and notify its lead.
  The owner can set how many consecutive stalls trigger worker replacement.
  The rules come from Synapse-list items 23 and 24 (see
  [research/herdr-and-synapse.md](research/herdr-and-synapse.md)).
- **One stall notice for each project** (built, 2026-12-29).
  The notice lists every piece of work that has stood still for 30 minutes, and it changes in place.
  It is a record of its own and never a question, so a question of a lead stays visible beside it.
  Each piece names its cause and the one action that a person can take.
  An action of an old notice changes nothing when the work moved, finished, stopped or was assigned again.
  The owner hears of a stall once, and hears of it again only after real progress.
  A server with saved notification settings sends the new notification when questions were on.
  The notice covers an import in every phase, also after its delivery.
  A refused step of the recovery, such as a reminder to an agent without a working sign-in, leads to the next step and at the end to the notice.
  An offline runner is no stall while the owner has the next step of an import, or after a person stopped its lead.
  A refused delivery and a deliverable whose review is paused are on the notice at once, because only the owner can go on.
  The approval of the deliverables and the first choice of the delivery are questions, so they ring the bell and are no stall.
- **Waits on purpose** (built, 2026-12-29).
  A lead records that a task, a sprint or a review waits for other work of the project, and why.
  Studio wakes nobody and announces nothing while the awaited work moves.
  The wait ends by itself when the awaited work is done.
  Studio refuses a wait for work that needs the waiting work first, also through dependencies.
- **Pause and resume of a project** (built on the server, 2026-12-29).
  One action stops every agent of the project at once, also in the middle of a tool call.
  The end of the pause starts each agent that the pause stopped once its machine and a place are available.
  The agent keeps its conversation, folder, task, questions and drawing list.
  Messages and requests for workers wait through the pause.
  An agent that stopped earlier stays stopped.
  A team with a working member or open work cannot be finished.
  Reopening work clears the team's finished status.
  A lead can pause its own teams.
  A paused project or team reports no stall.
  The rules are the same in every deployment mode.
- **Usage-limit pauses are not stalls** (built). An agent stopped by a usage
  limit is resumed when the limit resets, and the pause never counts toward
  replacing it. See research item 8.
- **Stuck input boxes and approval dialogs** (idea). An agent whose input box
  has held the same text for a long time, or that is waiting on an approval
  dialog, is reported to its lead.
- **Compaction timed to the prompt cache** (built in the engine).
  The retired engine scheduled compaction two minutes before the cache expired.
  The Go service accepts a manual compaction request for an idle agent.
- **Replacement waits for the lead's team** (agreed, 2026-11-07). When a
  lead has not answered three nudges, the stall watch marks the lead as advised
  for replacement and tells the orchestrator. When the lead's workers have all
  finished, the stall watch tells the orchestrator that the lead is ready to
  replace. The new lead starts from the original order and the old lead's
  transcript, and it reaches the team's workers directly. Issue 520 holds the
  details.
- **Runaway work** (built in the engine). Work that runs far past its expected length is
  reported to the lead, and can continue in a fresh agent with a built
  hand-off.
- **Cache lifetime setting** (built in the engine). The retired engine offered five minutes or one hour for `cacheLifetime`. The Go service has no such harness setting.
- **"Compact me when I am next idle"** (idea). An agent asks the stall watch to compact it after its current turn. This replaces the Foundry's `want-<name>` file for the context-keeper.

## 6. Source control

- **Remove agent credits when merging** (built). A setting, off by default,
  that each project can override. When LGTM Studio merges a worker's or a team's
  work with a merge commit or a squash commit, it removes the lines that
  credit a coding agent from that commit's message: `Co-authored-by:`
  trailers for known agents, and footers such as "🤖 Generated with Claude
  Code". Human co-authors stay credited. The original commits are not
  rewritten. The client API exposes the setting, so it can be changed from a
  phone. The retired engine used [code from T3 Code](https://github.com/qnlbnsl/lgtm-studio/blob/6581dded7621bb56c8280b70ae7bc26027a066eb/third_party/t3code/README.md) under its original licence.

## 7. Repository, project, and team navigation

- **A workspace folder chosen at installation** (agreed, 2026-11-05, partly built).
  Settings → Defaults sets the folder for new repositories.
  The runner uses it for clones and new repositories on its machine.
- **Repositories contain projects** (agreed, 2026-11-05, built). Repositories are the top level of navigation.
  Each repository has a page listing its projects and a New project
  action. Multiple projects can work within the same repository.
- **Exactly one lead per project** (agreed, 2026-11-05, built). The design of 2026-11-06 opened the sprint board first.
  The website now opens End result during Define and the Command center after Define.
  The lead conversation opens beside the selected view. Each project has its own
  goal, sprint board, teams, and messages. The owner's clarification
  replaces the earlier ambiguous request for multiple leads within a
  project. Multiple projects have separate leads.
- **Start a project through its lead** (agreed, 2026-11-05, built).
  New project takes a goal and opens the lead conversation.
  The owner can choose an existing repository, create one or start without a repository.
- **Dedicated project worktrees** (updated by the owner, 2026-11-09).
  The November decision gave each project a separate worktree.
  A project created from a repository's main checkout gets its own branch and worktree.
  As of 2026-12-24, New project also offers a project without a repository.
  The composer lets the owner choose a merge target where one applies.
- **Project settings** (agreed as workspace settings, 2026-11-06, built). Project Settings shows the branch, folder and machine.
  Service settings remain a global page.
  On 2026-11-14 the real page gained the lead's model and effort, a Teams
  table, and its own "Archive or restore" section.
  Settings now covers permissions, workflow choices, models, team visibility and deletion.
- **A project board of sprints** (agreed, 2026-11-05, built). The Kanban
  board shows Planned, In progress, Review, and Done. A sprint contains
  the plan's tasks and shows ownership, current phase, dependencies,
  blockers, and completion evidence. Team task lists and sprint details
  read the same assignments. The owner referenced the build-order roadmap of
  a private repository. No implementation code was copied.
- **Talk to the lead beside the board** (agreed, 2026-11-06, built).
  The conversation panel lets the owner choose the project lead or a team lead.
  The owner can hide or resize it and switch between chat and the selected view on narrow screens.
- **The project states its assigned branch** (agreed, 2026-11-06, built).
  Project Settings shows the branch and folder.
  Choosing another checkout in Files or Git changes only the inspected code.
- **Completion reflects evidence** (proposed in the mock on 2026-11-05). A completed
  sprint records verification and merge evidence. Release status is
  separate. Completed sprints do not accept new tasks. Moving a card is
  not offered as a substitute for verification or merging.
- **Teams and individual conversations** (agreed, 2026-11-05, built).
  Teams appear under their project. The team page shows the lead, workers and assignments.
  Each agent also has a direct conversation. Disclosure controls expand
  the tree independently of navigation. Senders identify their coding tool.
- **Conversation continuity** (agreed, 2026-11-05, built). The server keeps the conversation.
  The website retains the draft when switching conversations or reloading.
- **Branches and workspaces in the context menu** (agreed, 2026-11-05).
  As of 2026-12-28, workspaces have not merged.
  Files and Git let the owner choose a checkout to inspect.
  Changing that selection leaves the agent's assignment intact.
- **Project leads surface team requests** (agreed, 2026-11-05, built).
  The tree and bell show outstanding requests.
  Opening a request takes the owner to the relevant conversation.
  Answering clears the waiting state. Viewing alone leaves it open.
- **Compact chat composition** (agreed, 2026-11-05, built). The header
  combines identity and navigation. User messages have a restrained
  treatment. Agent replies use readable text with grouped tool details.
  The composer grows when needed and retains its recipient label.

### Existing page capabilities the redesign must retain

Agreed on 2026-11-06 and represented in the browser mock at the time.
These were the requirements for the redesign.
The source-to-mock mapping was `design/FEATURE-PARITY.md`. It was removed with the older
workbench on 2026-11-12, and it remains in the git history.

- Login, logout, and session expiry stay available. Rejected login and an
  unavailable session have explicit recovery states. Entered secrets clear
  when the session ends.
- Connection status stays visible. Reconnection retains the last received
  state and drafts. Stale views do not offer functioning mutation controls.
- Permission requests show their identity and action input before approval.
  Hidden inputs, held requests, denial, cancellation, and unconfirmed
  answers remain distinct from an agent's ordinary text.
- Agent stop and resume stay available. Stopping cancels permissions but
  preserves questions. A fresh resume explains its loss of prior context.
- Failed starts keep the current safe reason categories and prevent sends.
- Large thread items keep an explicit full loader with failure and retry.
- Tool calls keep identity, status, input, and output. Deliveries retain
  their sender, source, identity, and history.
- Alerts and Settings remain full pages. Alerts retain pagination, subject
  links, and notification delivery failures. Settings retain all current
  notification and web-server controls.

### Workspace scope and navigation refinement

Approved on 2026-11-06 after comparison with T3 Code and Visual Studio Code.
These were the interactions represented in the November browser mock.

- One workspace tab row follows the selected project, team, or agent.
  Git in team scope selects that team's worktree. The header names the
  worktree's branch, team or project, and machine.
- Team worktrees integrate into their project worktree. Project branches
  reach main through explicit owner review. Dirty source or destination
  worktrees and unresolved conflicts prevent integration.
- Each worktree has its own staging selection, commit message, history,
  incoming/outgoing state, and file diff. Git includes Commit, Fetch, Pull,
  Push, and conflict resolution controls.
- The navigation and project lead panel resize with pointer or keyboard.
  Focused chat stays centered and readable on wide monitors. The board fits
  four columns beside its lead at desktop width. Phone users have a status
  strip for jumping between columns.
- Composer controls show current agent progress, stop/resume, subscription
  choice, and attached file/task context. Activity details link to Git.
- An attention summary distinguishes decisions, permissions, and failed
  starts. A navigation filter hides projects with no unresolved attention.
  A keyboard quick switcher searches projects, teams, and agents.
- Named terminal sessions preserve independent input and command history
  within each machine and worktree. Context changes save the old session
  before selecting the destination.

### Terminal, Git, machines, and subscriptions

Requested on 2026-11-06. The project Terminal tab was connected on 2026-11-14.
The following limits and sharing rules describe the November implementation.
As of 2026-12-28, the sidebar opens the Terminal panel on a paired machine.
The owner can reconnect to a shell or claim its input from another page.

- The main conversation can switch to a terminal. The intended product
  provides actual direct commands on the selected machine and workspace.
  The connected website provides owner-only shells in registered local worktrees.
  Service settings has a stored switch that starts off.
  The renderer supports colours, cursor movement, full-screen programs, and resizing.
  Live output reaches the attached owner connection unchanged.
  On 2026-11-17, the owner approved reattachment after a reload.
  Sharing shells across the owner's signed-in sessions is this unit's design choice for a single-owner product.
  Up to eight independent web sessions survive service restarts for 30 days each.
  Signing out ends only that browser's session.
  The last output reader wins, while other signed-in tabs can still type.
  The displaced tab explains how to take output back and learns when the shell ends.
  Web shells survive while any signed-in owner session remains, subject to the detached grace limit.
  A reload restores the shells and at most 64 kibibytes of recent output from memory.
  The service never writes terminal input or output to disk or logs.
  At most eight sessions may be open, including detached shells.
  A detached web shell stays available for five minutes.
  The owner requested normal product copy without repeated mock disclaimers on 2026-11-06.
  The prototype has since been retired. Interactive agent terminals now accept input.
- Git combines a changed-file tree with unified and split diffs. Clicking a
  file directly opens its diff. Branch-aware commit history uses the same
  pane. There is no separate Diff tab or intermediate file preview.
  The runner reads the repository, performs Git operations and checks integrations.
- The server coordinates machines. Each runner connects to the server.
  Machines shows pairing, approval, availability and capacity.
  Selecting a machine for future runs leaves existing work in place.
- The Harnesses page supports several named accounts for the same harness.
  The server keeps the sign-ins and the owner can choose a preferred sign-in on a machine.

### Global Home, machine choice, and screen density

Requested on 2026-11-06 and represented in the browser mock at the time.

- Home is the initial global page. Needs attention combines unresolved
  questions, permissions, failed starts, and project merge reviews across
  all projects. All projects opens the selected project at its current stage.
- Questions and Approvals have their own global lists with answered history.
  Search combines with repository, project, agent, machine, and status filters.
  Requests are single-line disclosures, collapsed initially. Their details
  expand directly underneath rather than in a split pane. The same toggle
  closes them and retains keyboard focus.
  Questions and permissions can be answered without leaving Home. Merge
  requests retain the explicit review step. Links open the source conversation
  or board, preserving drafts and the requesting team's branch context.
- New project offers Run on above the goal.
  An existing repository needs a checkout on the selected online machine.
  The owner approved a dedicated worktree for each project in the original design.
  The composer now offers a merge target for repository work and a choice to work without a repository.
- Machines uses compact tables for machine status, role, agent slots,
  project counts, start actions, and future project placement. Future
  placement does not relabel running work or imply that a project moved.
- Cursor is the primary design reference. T3 Code remains secondary, with
  explicit discoverability and space usage requirements from the owner.
  The Go server queues starts and the selected runner executes them.
- Sidebar boundaries separate Home/search, Projects, and service pages.
  New project belongs to Projects. Only projects needing you names the tree
  filter's effect. All repositories is available when the sidebar shortens the list.

## 8. The build loop

The full design is in
[specs/2026-11-05-build-loop-design.md](specs/2026-11-05-build-loop-design.md).

- **A default workflow as a parsable list** (agreed, 2026-11-05, built).
  The original design looked in the repository, then the owner's home, then the built-in copy.
  Since 2026-12-24, the server looks up a definition in repository, global and shipped order.
  It keeps global definitions in its database.
- **`.lgtm` is read-only to agents** (agreed, 2026-11-05). Agents can read
  it and cannot edit it.
- **Skill files for any agent** (agreed, 2026-11-05). LGTM Studio ships skill files
  that let any agent work with it.
- **A project setup agent** (agreed, 2026-11-05, partly built). The original proposal asked the agent to produce a local `.lgtm` folder.
  Start importing now opens a separate project for the import lead.
  The owner chooses the work to include in Extras.
- **Optional testing** (agreed, 2026-11-05). The owner can turn tests off, and
  can also turn agent review off. They can turn tests on later through their
  main agent.
- **Scored stops on stuck statements** (agreed, 2026-11-05). A script scores
  review findings by the statement they come from. A stuck statement pings the
  owner, who keeps, changes or drops it.
- **A limit on review rounds** (agreed, 2026-11-05, built). The original rule restricted reviews after round 3 to blockers and majors.
  It required approval for rounds 5 and 6 and capped reviews at 6.
  The server now applies the workflow's review policy and the configured limits.
- **Autonomous fix sprints** (agreed, 2026-11-05). A fix that users would not
  notice merges and moves on without the owner.
- **A hotfix lane** (requested by the owner, 2026-11-06; not designed). The
  owner asks the project lead for a hotfix, and it starts a very limited team
  focused on fixing and pushing.
- **A way to bisect** (requested by the owner, 2026-11-06; not designed). A
  command finds the commit that broke something by halving the range of commits
  at each test.
- **A way to freeze interfaces** (requested by the owner, 2026-11-06; not
  designed). A frozen interface cannot change while teams build against it.
- **The design file is the source of truth** (decided by the owner, 2026-11-07, partly built).
  The decision called for a Figma-format `.fig` file, OpenPencil inside Studio and mockups made from real components.
  On 2026-11-08 the prototype showed the editor in a frame.
  Design now opens the recorded file in OpenPencil and can save changes.
  The runner accepts a design file up to 64 mebibytes.
  Importing the interface into that drawing is still being tried.
- **Team names that describe the work** (agreed, 2026-12-19).
  The project lead gives each team a short name when assigning the work.
  Studio uses the sprint title when the lead omits the name.
  A replacement lead inherits the team name.
  Individual agents keep a role and a number.
  An explorer inspects the repository and reports its findings.
- **Teams named for their stage** (requested by the owner, 2026-11-07).
  The original proposal named the teams Design, Planning, Build and Review.
  The decision of 2026-12-19 above lets the lead name the team for its work.
- **Mocks made by the Design team** (requested by the owner, 2026-11-07, partly built).
  Design shows recorded screens, components and sample data.
  The proposal called for real components and realistic invented data.
  While designing, the team records the fields the screens need and supplies
  reviewed comparisons with the real schema, as approved by the owner on 2026-11-09.
  The engine does not infer an application schema from mock data files.
  Fields without a supplied review remain unavailable. When the mocks are approved, new
  components move into the real component folder, and wiring them to real data
  becomes the Build team's tasks.
  The owner approved supported scenario routes on 2026-11-09, in item 2 of the
  website simplification shortlist. Each screen keeps its base route and only
  the concrete routes supplied for its supported declared scenario identities.
  The supported list may be empty. The engine does not invent missing routes
  or infer bindings from scenario names. Existing revisions remain unchanged.
- **A Reverse Fig skill** (requested by the owner, 2026-11-07, partly built).
  When someone connects a project that already has an interface, the skill
  turns its existing components and screens into a `.fig` file, so the design
  becomes the source of truth. Reverse Fig goes only from code to the design.
  The owner decided on 2026-11-08 that the conversion from the design file to
  code is a separate tool, built later as part of the Build team. A test
  on 2026-11-07 did this for three of the mock's components with OpenPencil's
  command-line tool. The result had real component sets, variants and color
  variables, and it exported back to React components. Some styling was lost
  on the way.
  A first version is in `skills/reverse-fig/` since 2026-11-08. It covers color tokens and
  components, not screens. Everything specific to a project lives in a profile
  file, so each project tunes its own profile.

## 9. Runner mode

- **LGTM Studio in client mode** (requested by the owner, 2026-11-06, built).
  The server holds the board and the project state.
  The program on each working machine has been called the runner since 2026-12-23.
  The owner can pair a runner with a one-use code and approve the machine.
- **The server does no machine work itself** (the owner's direction, 2026-11-14, built).
  - The runner executes agents, shells and Git commands on its machine.
  - The runner opens the connection to the server and receives commands over it.
  - In Personal mode the desktop starts the server and local runner by default.
  - In Connect mode the desktop connects to an existing server.
  - Additional machines join through Machines.
  - The owner sees this as a project to run inside LGTM Studio.

## 10. Design and mock modes

- **Design mode and mock mode** (requested by the owner, 2026-11-07, built in Design).
  The website lists recorded mockups and opens the design editor for a project.
  These views use the server's records. The sample mode of the website was retired.

- **Recorded mock previews and OpenPencil** (decided by the owner,
  2026-11-09, built). The original design called for the engine to render the recorded mocks.
  It specified sandboxed frames for the screen preview and OpenPencil.
  Both frames use one hostname other than
  LGTM Studio's, so the owner's cookie never reaches them. The page's content security
  policy permits frames from that hostname only. The engine starts and manages
  OpenPencil with access to only the project's design folder. No separate one-file
  capability is built. This decision does not add an editor save pipeline.
  On 2026-11-10, the owner approved `allow-same-origin` for the editor frame
  in addition to `allow-scripts`, so OpenPencil can use its display hostname
  storage. Recorded mocks retain an opaque origin. The editor receives no
  owner cookie or owner origin authority.

## Evaluation at project teardown

The owner raised these ideas on 2026-11-11. They are not decided. The decided
timing is a round after each phase step, in the build loop design's
"Evaluation rounds and the model ledger".

- When a project is torn down, LGTM Studio offers: "Would you like to evaluate
  how the models did from the session reports and help improve the model
  ledger?" The round runs only if the user says yes.
- The round reads the project's session reports and logs. The user reads the
  evaluation before anything else happens with it.
- The results are kept locally, in LGTM Studio's config files.
- LGTM Studio could send the results to a public endpoint, so that many users
  improve the shared model ledger. This sends data off the user's machine, so it
  needs the user's consent each time, and the payload must leave out code, file
  paths and anything else private. SECURITY.md applies to it.

## Open questions

- Should the name "LGTM Studio" be registered as a trademark, so that a changed version must use another name?
- Should outside contributors sign an agreement, so that the owner can offer other licence terms later?

## Decided

- **The licence is the GNU Affero General Public License, version 3 only**
  (2026-11-14). The owner wants every changed version to stay open, including
  one that is run as a network service, so that the project's history and
  credit stay visible.
- **The product is named LGTM Studio** (2026-11-11). The owner chose the name
  on 2026-11-11 and confirmed the spelling, two words with a space. On
  2026-11-12 the owner asked for the full rename.
  The original names included the `lgtm` command, the `@lgtm/...` packages and the `LGTM_` environment variables.
  The proposed folders were `~/.local/state/lgtm`, `.lgtm` and `~/.lgtm`.
  The GitHub repository is `qnlbnsl/lgtm-studio`.
  The Go rewrite ships `lgtm-server` and `lgtm-runner`.
- **The public site is `lgtmstudio.dev`** (2026-11-11). It is the product's
  public website. It is not the address where the owner's own instance runs,
  which stays out of this repository.
- **LGTM Studio product website** (2026-11-11). The owner selected LGTM Studio
  as the new public name and requested a separate product website.
  On 2026-11-12 the owner moved the website out of this repository.
  It is no longer kept here.
  This change does not rename the engine packages, commands, or state folders.

- **Language: TypeScript** (2026-10-30). The owner originally chose one language for the backend and the website.
  On 2026-11-24 the owner chose Go for the server and runner.
  The website uses TypeScript and the contract uses Protocol Buffers. See [AGENTS.md](../AGENTS.md).
- **How agents are run: both ACP mode and interactive mode, ACP first**
  (2026-10-30). This answers the earlier question "panes, a structured
  protocol, or both?". ACP mode is built first, because it is the quickest
  start and gives every harness at once. Interactive mode follows, chosen per
  harness in its settings. See section 1, "Two run modes for every harness".
  The T3 Code research's rule that every agent stays a visible session now
  applies only to agents in interactive mode.
- **The engine is built first, and it is finished when the Foundry needs
  nothing else from it** (2026-10-31). The following requirements applied to the retired engine.
  The original list covered eleven capabilities before the owner added the twelfth.
  The proposal called for one interface for agents and the owner's phone.
  1. Start an agent, with its harness, model, effort, permission mode,
     folder, name and role.
  2. Let agents start, prompt and stop their own agents, never with wider
     permissions than their own.
  3. Prompt an agent, with the sender recorded.
  4. Report each agent's state, and say when it changes.
  5. Wake a waiting agent once, when one agent or a whole set finishes,
     without polling.
  6. Stream any agent's thread live to any client.
  7. Route each permission request to the agent that started the asker,
     which answers it or passes it up. The owner can answer any request.
  8. Alert the owner's phone for a request passed up, or a question.
  9. Let the owner open and prompt any agent's thread remotely.
  10. Stop, resume and compact an agent.
  11. Group agents, as the Foundry's tabs do.
  12. Run each agent under one of several accounts for its harness, added by
      the owner on 2026-11-01.

  The board's channels and wake rules, the role rules, git worktrees, usage
  meters and interactive mode stay out of the engine.
- **The engine is one service with an event log** (2026-11-01). The retired design called for one
  background service to own every agent. In that design everything was written to
  an append-only, numbered log in SQLite before anything acted on it, and
  threads, states, waits and the live stream were read from that log. T3 Code's
  server has the same shape, and since Effect was chosen (the next entry),
  LGTM Studio can copy T3's event store with credit. The rejected options were
  saved tables updated in place, and one supervisor process per agent
  sharing files.
- **LGTM Studio is written with the Effect library** (2026-11-01). Effect is a
  TypeScript library for whole programs: failures are part of each
  function's type, every running task has an owner that cleans it up, and
  one schema both checks data and defines its type. The reason for choosing
  it is reuse: T3 Code is written with Effect 4, so its ACP client
  (`packages/effect-acp`), event store, accounts and device pairing can be
  copied with credit instead of rebuilt. The former engine pinned the same Effect
  version as the T3 Code commit it copied, so the copied code compiled
  unchanged.
- **LGTM Studio runs on Node.js 26** (2026-11-01). This decision applied to the TypeScript engine.
  The original design ruled out a single Bun binary because of the SQLite dependency and the Claude Code adapter.
  As of 2026-12-28, the root `package.json` requires Node.js `>=26.13 <27` for the JavaScript tools.
  The repository's `.nvmrc` selects `26`.


## The real browser check

The retired engine's `pnpm live-check:web` used a real Codex account and Chromium.
It exercised replies, permissions, recovery and the creation of a project from first-run setup.
As of 2026-12-28, `pnpm test:browser` uses stand-in servers.
The separate `deploy/test/browser-real-server.sh` runs the specifications in `src/client/ui/e2e/real-server/` against a Go server and runner.
Those checks can use stand-in agents.

## Evaluation rounds that update the model ledger

The owner asked for this on 2026-11-10. It is not built. At the end of each key
task and at the end of a project, the build loop runs an evaluation round. The
round grades each task from its reviews and later corrections, and it writes the
grades to the model ledger. The ledger feeds the list that says which model to
try for each kind of task. The design is in "Evaluation rounds and the model
ledger" in
[docs/specs/2026-11-05-build-loop-design.md](specs/2026-11-05-build-loop-design.md).

The owner decided on 2026-11-11 that model evaluation leaves the owner's private toolkit and becomes
part of LGTM Studio, as research. LGTM Studio ships one default model selection ledger, and each
user can update it.

## Questions that carry their own brief

The owner asked for this on 2026-11-11. The website and Go server now support a question with a brief.
The agent can include a recommendation, its rationale, evidence and links to the work that waits for the answer.
The owner can accept the recommendation or open the question to choose another answer.
The fields are in `src/contracts/proto/lgtm/v1/requests.proto`.

## A file explorer in the Git view

The owner asked for this on 2026-11-11. It is agreed. It was built on the branch
`area/files-settings` on 2026-11-14, for worktrees on this computer only. A
project has a "Files" tab, beside its Git tab, that works like the file explorer of an
editor such as Visual Studio Code. It shows a folder tree of the inspected worktree, and
the open file beside it. References in questions, approvals and plans link to a file and
open it here.

### Where the files come from

The files live on the machine that holds the worktree.
The website asks the server, which sends the request to that machine's runner.

- The service lists one folder at a time, so a large repository does not load at once.
  Each entry carries its name, its size, whether it is a folder, and its Git status.
- The runner returns text up to one mebibyte.
  Files also offers downloads up to 64 mebibytes.
- Files displays supported images and shows a notice for other binary files.
- Every path is checked on the machine against the worktree's folder, after symbolic
  links are resolved, so a request cannot read a file outside the worktree.
- The owner can edit a text file, save it, and commit it. "Simple editing in the Files
  tab" below describes how.
- When the machine is offline, the tab keeps its structure and says so. It shows the
  files again when the machine reconnects.
- The checkout selector in Files chooses which worktree to inspect.

### Which component shows the files

The owner asked on 2026-11-11 for the option that works best across platforms. The
choice is the stack that T3 Code uses, so that its code can be copied under the MIT
License:

- `@pierre/diffs` renders files and diffs. T3 Code uses it on the web and in its server,
  and its import style works in React Native as well.
- `@pierre/highlights` colours the code. T3 Code moved its web app from Shiki to it,
  because Shiki took most of the render time on large files and could freeze the window.
  T3 Code's phone app already uses the native form of `@pierre/highlights`.

Highlighting runs in each client, so the service sends plain text and stays simple. The
licences of the two Pierre packages have not been read yet, and they must be read before
any code is copied. Monaco, the editor inside Visual Studio Code, was not chosen, because
it does not support phones.

The owner chose CodeMirror 6 for the Files tab on 2026-11-12, because the tab now edits
files and the Pierre packages only display them. CodeMirror 6 works on the web and in a
phone's web view. The website loads the bundle documented in
[third_party/codemirror/](../third_party/codemirror/README.md).
The Pierre packages were the original proposal for Git diffs.

## Plans written as HTML pages

The owner decided on 2026-11-11 that plans for the owner should use one Hypertext Markup Language (HTML) template.
The agents' plans would keep their full detail.
The prototype showed a converted plan for sprint LS-A01-7.
The sprint page now shows the plan beside the tasks and can link a task to its section.
The contract carries plan text and an optional file path. It does not require the proposed template.

## An IDE button that starts a code server on demand

The owner raised this on 2026-11-14. It is an idea, not yet agreed. The owner is first
finding out what they use an IDE for, after the Files tab is in use.

- LGTM Studio does not embed Visual Studio Code in its own page. The Files tab stays the
  small editor, because it works on phones and keeps the Git review rules.
- An "IDE" button starts a dedicated code server session for the inspected worktree, on
  the machine that holds it, and opens it in its own browser tab.
- A monitor watches that session's connection. When no tab has been connected for over
  60 seconds, LGTM Studio stops the code server.
- Opening it again starts a fresh session the same way, so it acts like an IDE that
  launches on demand.
- Open questions: which code server to use and its licence, how it is authenticated
  behind LGTM Studio's single login, how it reaches a remote machine, and how its Git
  panel relates to the owner's review of merges into the base branch.

## Files and images sent with a message

The owner asked for this on 2026-11-11. The feature is built. The
owner can send files and images to an agent with a message. They come from a paperclip
button in the message box, from a drop on the message box, or from a paste. Images show
as small pictures before sending and as larger pictures in the thread. Other files show
as a name and a size. The server accepts up to 10 files in one message.
Each file can hold up to 100 mebibytes. The total limit is 200 mebibytes per message.

Large photos are resized before they are sent, decided by the owner on 2026-11-11. A photo
from a phone can be 50 megabytes or more, and the models scale large images down anyway.
The original mock followed these rules.

- A photo whose long edge is over 2,048 pixels, or whose file is over 2 megabytes, is
  redrawn on the owner's device with a long edge of at most 2,048 pixels.
- The redrawn photo is saved as a JPEG at 85 percent quality. A 33-megabyte test photo
  became 1.1 megabytes.
- Redrawing drops the photo's camera details, including the place where it was taken.
- The chip shows "Resized from 33.4 MB to 1.1 MB", with "Send original" to send the file
  as it was. A sent photo is captioned with both sizes.
- Animated images and drawings in the Scalable Vector Graphics format are sent unchanged.
- A photo that the browser cannot read is sent as a file. A HEIC photo, the iPhone's own
  format, is marked "Converted by the service", because Chrome cannot read it. Raw camera
  files, such as ProRAW, are sent as files.

As of 2026-12-28, the website resizes supported photographs and lets the owner send the original.
The thread displays supported raster images. Other attachments appear as files.
Conversion of phone photographs by the service was part of the original proposal.

### Safety of uploaded files, required by the owner

The owner set this requirement on 2026-11-14.
An uploaded file is untrusted data, even from a signed-in owner page, because a page or a pasted file can carry a malicious payload.
The path of a file is: the page, then the server, then the runner machine that runs the agent, then the agent's harness.
Every step on that path must be safe on its own.
The design must meet these points before any upload is built.

- The library that parses uploads on the server must be a well-maintained one with a record of security fixes. The choice and its reasons are written down before it is used.
- The server enforces a size limit and a count limit while the bytes arrive, not after.
- The server never trusts the file name, the folder path or the declared type that the page sends. It gives each file its own stored name. It finds the real type from the bytes.
- The server stores uploads outside every project folder and outside every folder it serves. It never runs an upload, and never unpacks an archive.
- The server and the runner machine treat image decoding as dangerous. Decoding and converting run with tight limits on memory, time and image size, apart from the main service process if possible.
- A drawing in the Scalable Vector Graphics format can carry scripts. It is never shown as a live page element. It is shown as a flat picture or as a file.
- A file served back to a page is sent with headers that stop the browser from running it or guessing its type.
- The runner machine checks a file again when the server forwards it: size, stored name and type. It does not rely on the server's checks alone.
- The agent's harness receives a file as data in a folder made for that message. The file never lands in the worktree unless the owner asks.
- Agents cannot upload through this path. Only the owner's signed-in page can.
- A security review with real malicious samples is part of the work, and SECURITY.md gains a section for it.

## Pushing a finished project and opening its pull request

The owner review flow was connected to GitHub.com on 2026-11-17.
The original flow used the GitHub command-line program.
As of 2026-12-28, the server uses its GitHub connection and the runner pushes the project branch.
The server prepares the pull request and records the result of the merge separately from the local update.
The owner can see when GitHub merged the change but the local checkout could not be updated.
Local delivery is also supported.

The owner raised this on 2026-11-12 and decided its shape the same day.
The following steps describe that proposal. Agents merge their work
locally, from an agent's worktree into its team branch and from the team branch into the
project branch. Nothing reaches the remote during that work. When the project branch
holds everything, LGTM Studio pushes that one branch and opens a pull request.

LGTM Studio is meant to be the one place where the work happens, so the merge button
lives in LGTM Studio, not only on the code host. The steps are these:

- **The project lead asks.** When every team branch is integrated, every worktree of
  the project is clean, and no merge is in progress, the project lead asks the owner a
  question. It says that everything is ready, summarises where the work stands, and asks
  whether to start a pull request. The question carries an "Open pull request" button.
- **The base can be changed.** A small menu next to the button chooses the branch the
  pull request merges into. By default it is the branch that the project's worktree was
  made from.
- **Push and open.** LGTM Studio pushes only the project branch. Team and agent
  branches stay local. It then opens the pull request through the code host, such as
  GitHub, with a title and description that the owner can edit.
- **Review in the Git tab.** To read the pull request's changes, the owner opens the
  project's Git tab. The project lead stays open in the side panel meanwhile.
- **Watch.** The project shows the pull request's number, a link, the state of its
  checks, and its review state. Later commits on the project branch, such as fixes
  after review, are pushed to the same pull request.
- **The final merge goes through the project lead.** The owner approves the merge in
  LGTM Studio, and the project lead carries it out. A merge made on the code host is
  noticed, and the project is marked merged.
- **No remote.** A repository without a remote keeps the local merge.

The proposed exception for fix sprints would allow an automatic merge after a passing full test run.

## Simple editing in the Files tab

The owner raised this on 2026-11-12 and decided its shape the same day. It is
**built**. The first implementation was on the branch `area/files-settings` on
2026-11-14, without the generated commit message. The Files tab is a
small editor for minor changes, without autocomplete or other language features. The
owner edits only one file at a time. Anything bigger is work for the project lead, and the
owner asks the lead to do it.

- The editor is CodeMirror 6, as "Which component shows the files" above says.
- An edited file shows a dot in the folder tree until it is saved.
- A "Save" button at the top of the file saves it. The keyboard shortcut is Control+S,
  or Command+S on a Mac.
- A saved file is an uncommitted change in the inspected worktree. The tree marks it as
  changed, and the Git tab shows its diff.
- After a save, a "Commit" button appears at the top of the file. It opens a small dialog
  for the owner's commit message and commits that file alone. Git offers message generation separately.
- Files opens the main checkout read-only.
- The editor warns when the worktree's agent is working and the owner has unsaved changes.
- A save carries the version of the file that the owner opened. If an agent changed the
  file since then, the save is refused and the owner sees both versions.
- Writes follow the same path check as reads, and nothing under `.git` can be written.
- The website uses the checkout service for file operations.

## A database tab with one keeper of migration numbers

The owner raised this on 2026-11-12 and decided its shape the same day. It is
**agreed**. The database tab and keeper remain proposals.

### Where the databases are listed

A repository lists its databases in its LGTM Studio config file, in the repository's
`.lgtm` folder. Each entry names the database, its kind, such as PostgreSQL or Firestore,
and where its schema and migrations live. When an agent sets up a new database, the entry
is written into the config file, so the list stays current. How the agent's change reaches
the config file is not decided yet, because agents cannot write to `.lgtm` today.

A project shows a "Database" tab only when its config file lists at least one database.

### What the tab shows

When the config file lists more than one database, a small bar at the top of the tab
switches between them, with a menu. With one database, the bar is hidden. The view
depends on the kind of database, and it stays simple:

- **Relational databases**, such as PostgreSQL and SQLite, show their tables, columns,
  keys and indexes, and the list of migrations.
- **Document databases**, such as Firestore and MongoDB, show their collections, the
  fields their documents usually carry, their indexes, and their security rules. Their
  migrations are usually scripts that rewrite data, and those are listed too.

Other kinds, such as key-value stores, wait until a project needs them.

### One keeper hands out migration numbers

Parallel agents that each write a migration pick the same next number, and the merges
then conflict. LGTM Studio's service keeps one counter for each migrations folder. An
agent asks the service for a number before it writes a migration. No two branches hold
the same number.

The config file only lists the databases. The service tracks the migrations in its own
local SQLite database, where it records these things:

- which number was given to which agent, on which branch;
- which numbers are already in the base branch;
- which numbers are still being worked on;
- whether each migration's tests have passed, and on which commit.

A number is a reservation until its migration reaches the base branch. Branches often
merge in a different order from the order they reserved in. For example, branch 1
reserves 123 and branch 2 reserves 124, while the base branch ends at 122. If branch 2
is ready first, it merges as 123, the next number after the base branch. The service
then tells branch 1 to renumber to 124 and to run its tests again on the new base. So
the final numbers follow the order of the merges.

Renumbering depends on the migration tool:

- Tools that order migrations by a number in the file name, such as Flyway and
  golang-migrate, need a rename. LGTM Studio can do that rename itself.
- Tools that chain each migration to its parent, such as Alembic and Django, need the
  parent reference rewritten. The agent that owns the branch does this.
- Tools that name migrations by timestamp, such as Rails, Prisma and Drizzle, rarely
  collide on names. They can still apply migrations in an order that nobody tested, so
  the rerun of the tests on the new base still applies.

## A one-sentence reason on every approval request

The owner asked on 2026-11-13 for an approval card to say what is being attempted.
The live website can name only the program, because a harness reports the command and not the reason.
The engine could ask the requesting agent for one sentence of intent, or take it from the agent's last message before the tool call.
The card would then show that sentence as its summary.

## One Harnesses page in place of harness settings and Subscriptions

The owner asked for this on 2026-11-13.
One page lists every harness.
Each harness shows its accounts and subscriptions.
A button on a harness adds another account or subscription.
Adding an account checks whether the harness is installed.
A harness that is not installed shows its install script and is installed from the page.
"Subscriptions" then leaves the left navigation.
The website now provides this page.
The old address opens Harnesses.
Harness defaults now live beside the accounts.

## A harness installer

The owner asked for this on 2026-11-13.
Settings → Harnesses offers installation on a connected machine.
The page shows the recipe before it runs and displays the output.
The runner scans for Claude Code, Codex, Antigravity, Cursor and OpenCode.
The server can request installation or an update of a supported harness.
The available sign-in methods depend on the harness.
The owner can complete a sign-in from the website.

## Notifications with more than one kind of delivery

The owner asked for this on 2026-11-13.
The page and its navigation entry are named "Notifications".
Delivery kinds are added, starting with email and ntfy, and others may follow.
Email is sent through the user's own mail account, with the user's own credentials or key.
LGTM Studio's maker never sends the email.

The engine and website gained independent email and ntfy delivery on 2026-11-13.
The Go server uses the owner's Simple Mail Transfer Protocol (SMTP) server for email.
Settings → Notifications lets the owner configure the carriers and their credentials.
Each configured carrier has an enable switch and a test action.
Tests report whether that carrier accepted the message.
Quiet hours use a start, an end, and a named time zone.
The owner can let urgent alerts through during quiet hours.
Sprint completion events raise sprint alerts, which are off by default.
Opening an owner merge review raises a merge alert.
The server keeps passwords and access tokens in its configured secret store.
Clients receive only whether a secret is set.


## A Workflows tab with a visual editor

The owner asked for this on 2026-11-13.
The build loop is shown in a "Workflows" tab.
A user sees the default workflow as a picture.
The owner can clone the default and edit the copy.
The original request also included making a workflow from nothing.
The server stores definitions and the website provides a visual editor.
The format and storage rules are in [the workflow document](workflows.md).
The visual editor can add and remove every phase and block in a copy.
A separate creation action remains planned.
A step can start another workflow, and the limits of a run hold for every run below it (since 2026-12-24).
An action that starts another action, and a runner that asks another runner by itself, are not built.

## Model choices before an agent starts

The runner describes the models that a harness offers for a sign-in.
The server watches the available choices for each machine and harness.
The website shows the model and effort choices for the selected account.
A scan can reuse a pending check. A requested refresh asks for a new description.
Models keeps the order for automatic assignments separately from the selection for one conversation.

## Discovery without persistent harness history

A future harness-specific discovery mode could disable session persistence through supported harness interfaces.
It must preserve the account's login and the owner's existing history.
The investigation and its limits are recorded in issue 719.


## Git actions after the website connection

The owner requested the remaining Git actions on 2026-11-13.
The website asks the server to run Git operations on the runner that holds the checkout.
The owner can resolve conflicts, abort a merge, update from the base or integrate a team branch.
The owner can approve a project merge into the base branch or send it back with a note.
Git can generate a commit message using the writer selected in Models.
The server keeps a record of GitHub delivery and the local update.

## Sign in to a harness from the page, with a login folder for each account

The owner asked for this on 2026-11-14.
Add account on Harnesses offers the sign-in methods supported by the harness.
The owner can select a separate login folder where that option is available.
The server keeps the account's credentials. The runner prepares the agent's harness folder at launch.

## A choice between the bundled harness program and the one installed on the machine

The owner asked on 2026-11-14 whether agents should run the vendor's installed program and not the copy that arrives with the adapter package.
The runner scans installed programs and can install pinned bundles for supported harnesses.
A setting for each harness could offer "Bundled with LGTM Studio" and "Installed on this machine".
The owner has not ruled on it.

## Offer a sign-in that is already on the machine

The owner asked for this on 2026-11-14.
The "Harnesses" page lists an account only after someone adds it.
A harness can already be signed in on the service's machine, in its own default folder.
The page should notice that and offer it in one step, for example "A Claude Code sign-in was found on this machine. Use it?".
The page must not add the account by itself, because an account lets agents run as the owner.
The check must read only whether a sign-in exists, as "Check again" does today.

## A simpler way to set up harnesses and subscriptions

The owner said on 2026-11-14 that adding a harness account feels weird and should be simpler.
The "Harnesses" page and its "Add account" dialog need an overhaul.
The owner plans to run that overhaul as the first project inside LGTM Studio itself.
The section "Offer a sign-in that is already on the machine" above is one part of it.

## One agreed layout for the `~/.lgtm` folder

The owner asked for this on 2026-11-14.
The folder `~/.lgtm` in the owner's home should hold a separate home for each subscription, the configuration, and the owner's overrides.
The retired engine kept login folders under `~/.lgtm/accounts/<harness>/<account id>` and used `~/.local/state/lgtm` for state.
The Go server keeps the sign-ins and global definitions.
Repository definitions live under `.lgtm/` in the checkout.
The design should say what each folder holds, which files are secret, and what a backup must include.

## A better build loop

The owner said on 2026-11-14 that the current build loop is not good enough and needs a better way.
The owner wanted the Terminal finished first.
The current workflow editor lets the owner change a copy of the shipped build loop.

## A full-size OpenPencil editor beside the chat

The owner asked for this on 2026-11-14.
In the November Mocks screen, the OpenPencil editor occupied a small area.
As of 2026-12-28, the repository's Design page gives the canvas nearly the whole page.
The original request described a toggle.
A maximize button should let the editor fill the page, with all of OpenPencil's own tools.
The chat stays open at the side while the editor is maximized.
The button returns the screen to its normal layout when it is pressed again.
This changes the look of an existing screen, so it needs the owner's approval of a mock first.

## Click an object in a mock to refer to it in the chat

The owner asked for this on 2026-11-14.
In the screen viewer under Design, formerly Mocks, the owner should be able to click one object in a mock.
The click puts a reference to that object into the chat composer.
The agent that receives the message then knows exactly which object the owner means.
Still to decide: what the reference carries, for example the object's identifier, its name, its screen and the mock revision.
Still to decide: how the reference looks in the composer and in the sent message.
The section "Files and images sent with a message" above covers a related need.

## A sprint is proposed on the board, with one approval

The owner asked for this on 2026-11-14, after a long acceptance request for a first sprint.
When an agent proposes a sprint, it should put the proposed cards on the Kanban board.
It then asks one short question, such as "I made the following changes. Do they look fine?".
The owner reads the proposal on the board, because a board is easier to read than a long card.
"Accept" keeps the cards.
"Deny" makes the agent remove the proposed cards and try again.
Proposed cards must look different from accepted cards until the owner accepts them.
This is for sprint and board changes only. Other approvals keep the short card with "Details".

## Paths by the size of work.

Requested by the owner on 2026-11-14.
The lead may propose skipping planning when the work is small.
The lead agrees that path with the owner before building starts.
The permission settings added on 2026-11-15 determine whether a separate permission card is needed.
A build team's lead may do the work itself without starting workers.
The project lead may propose doing a one-off small correction itself.
Unit s10-lead builds the opening instruction and the engine's approval gates for these paths.
Automatic choice of a path by the workflow is not built.

## A one-off agent on a repository, without a project.

Requested by the owner on 2026-11-14.
The owner asked for a way to make small, one-off changes without a project.
From a repository, the owner starts one agent by choosing a harness.
The agent takes the default model and effort.
The owner can change the model and effort in the composer bar at the bottom of the chat.
No project, sprint or team is needed.
The repository agent works in the main checkout and appears under its repository.
The owner can start the conversation without creating a work project.
The November unit s10-lead did not include this feature.

## The lead has two independent permissions, allowed by default.

Requested by the owner on 2026-11-15.
The owner decided that these settings are lead permissions, not approvals, and that each one says what it allows the lead to do.
The permission for project planning is allowed by default, because creating sprints, teams and tasks is the lead's main job.
The owner's concern was a lead that jumped straight to building before it understood the request.
The lead must first work with the owner to understand the request.
Both permissions are allowed by default.
The owner noted that the building permission need not depend on the end result, and accepted it as it is for now.
Each permission gets a dropdown with the options "Allowed", "Not allowed" and "Always ask for permission".

Unit s11-permissions implemented the following controls and card wording in the retired engine.
As of 2026-12-28, Project Settings → Agents offers separate planning and starting grants.
"Lead permissions" replaces "Approvals" in Project settings.
"Project planning" says, "The lead can create sprints, teams and tasks."
"Starting work" says, "The lead can start workers and move tasks out of the queue."
Each dropdown offers "Allowed", "Not allowed" and "Always ask for permission", in that order.
Both permissions default to "Allowed" on new projects and existing projects without a recorded setting.
The owner can change a setting through the website and its API.
A permission set to "Not allowed" refuses its gated actions and any request to grant it.
The refusal tells the lead that the owner turned it off and that it cannot be requested.
The permissions are independent.
Withdrawing Project planning leaves Starting work intact.
Starting work can be granted before Project planning.
The gated actions are unchanged from unit s10-lead.
An owner action remains ungated.
A worker can still finish or annotate its own started task.

The orchestrator interprets "Always ask for permission" as requiring one explicit owner grant that lasts until the owner changes that setting or withdraws the grant.
It does not mean asking again before each action.
The engine continues to require the owner's exact "Accepted" when granting through a card.
An ask permission displays "Granted" or "Not granted" beside its dropdown.
Only a granted ask permission shows "Withdraw".
Changing a setting clears that permission's grant and closes its open cards with a fixed note.
Choosing "Always ask for permission" starts from "Not granted", including on a project approved under pull request 58.
The lead must ask for a new grant after that change.
The other permission is unchanged.
Old approval events still replay and retain their recorded grants.
Historical grants do not override an explicit denied setting.
No permission change moves the project stage backwards.
The engine writes fixed card sentences using the new permission names and the same words as the help lines.
A combined request becomes a card for only the permissions that still need a grant.
An answer reports "Approval recorded." only when that card grants a permission.
A declined card does not report a grant made elsewhere.
The two outcome sentences remain "Approval recorded." and "Approval not recorded. Ask again if you still need it."
The old scope-withdrawn outcome is no longer produced.

A project using the standard build loop starts in Define.
The lead first works with the owner to understand the goal and agree the end result.
It asks an ordinary confirmation question before creating sprints, teams or tasks.
A permission allowed by default does not remove that conversation.
The original opening instruction included the small-work and nitpick paths requested on 2026-11-14.
A lead can request a grant through `ask_owner`.
If an action is refused because the permission is off, the lead tells the owner and stops attempting that action.

## Project stages follow newly recorded planning and work.

Fixed after review of unit s11-permissions on 2026-11-15.
The following rules describe that engine's command batches.
As of 2026-12-28, a new project enters the first project phase of its chosen workflow.
Creating a sprint, team or queued task moves a project from Define to Plan in the same command batch.
Starting or resuming a project worker moves Define or Plan to Build in the same batch.
Creating a task outside the queue or moving a task out of the queue also moves Define or Plan to Build.
These automatic moves do not move Design or later stages backwards.
They never advance beyond Build.
The owner's explicit stage changes remain available.
The lead may use `project.stage.set` when an automatic move does not fit.
These moves are explicit events in new command batches.
Replaying older stored events does not infer new stage moves.
New projects still start in Define.
The lead still confirms the end result with the owner before planning.

Changing a permission setting closes affected permission cards in the same batch.
The engine writes the fixed note, "Permission request closed because the owner changed its setting."
Withdrawing a grant also closes its affected cards with a fixed withdrawal note.
The closed card cannot be answered again.
An unrelated permission card and an ordinary question stay open.
The lead receives the closure through the ordinary question-answer delivery.
A combined card closes when either of its requested permissions changes.
The lead can request the other permission in a new card.


## Project settings controls and their server support

Unit s14 hid unsupported settings in the November website.
As of 2026-12-28, the server and website support the following controls.

- The server assigns repository letters and a project code for work labels.
- The repository's main branch was first stored by unit s30.
  The owner can now change it on the repository page.
  The former command `project.repository.base.set` belonged to the retired engine.
- Project Settings → Agents offers the permission level and the lead's grants.
- The service's Workflow settings include the default for writing tests first.
- Project Settings → Workflow stores the review limits and merge policy.
- The project can override the service policy for removing agent credits.
- Project Settings → Models lets the owner review the proposed order for each kind of work.
- Project Settings → Agents offers the lead's account, model and effort where the session supports changes.
- Each team can have its own need-to-know policy. The board checks it when reading and delivering messages.

Project Settings → General lets the owner select the machine for new runs.
Changing that choice leaves current work on its machine.

## Optional removal of a deleted project's worktree folder

The website offers no checkbox to remove a project's worktree when deleting the project.
The runner's cleanup of an ended agent's managed worktree is a separate operation.
A future removal path must prove that the engine created the exact worktree for that project.
It must verify the worktree's identity and refuse uncommitted changes.
It must never remove a branch or an externally registered folder.

## Automatic worker worktrees

State: Built. Unit s23-worktrees implemented the original version.
As of 2026-12-28, the Go server assigns the branch and the runner manages the checkout.

A builder or test writer can start in a child worktree on a branch chosen by the server.
A worker can instead share the lead's checkout.
A start cannot request both a separate branch and the lead's checkout.
Files, Git and Terminal offer the worker's checkout while it exists.
A resumed worker can reuse a kept worktree or recreate a removed one on its saved branch.
The runner can allocate the worktree on a paired machine.
The owner's decision of 2026-11-17 permits lead starts in registered worktrees inside home.
The original exception covered the starter's project worktree, team worktrees and managed allocations.
The runner verifies the worktree registration and branch before repairing a managed checkout.

## Automatic permission defaults

State: Implemented in unit s26, under the owner's decision of 2026-11-17.

Under the decision of 2026-11-17, the retired engine read every stored `ask` default as `auto`.
The website now offers Read only, Ask before every change, Edit files without asking, Automatic review and Full access.
Settings → Defaults stores separate defaults for leads and workers.
New project uses the saved lead level or falls back to Automatic review.
A worker's default is capped by the level its lead can pass on.
Explorers are read-only.

## Reconciliation of interrupted worker allocations

State: Idea.

A durable allocation intent could reconcile a Git checkout created just before a hard service crash.
The recovery path would verify the original folder and branch identities before registering or removing anything.
[Issue 1254](issues-closed.md#1254-a-hard-service-crash-can-leave-an-allocation-without-a-registration) closed on 2026-12-02 because a retry can reuse the same agent's worktree on the same branch.

## Removal of finished worker checkouts

State: Partly built. The runner can remove a finished agent's managed worktree when no other start claims it and no work would be lost.
It keeps the branch. The separate owner command below remains an idea.

An owner-directed command could remove a worker checkout after proving that its branch is merged into its parent and that its folder is clean.
See [issue 1253](issues-closed.md#1253-retained-worker-checkouts-need-an-owner-directed-cleanup-path).

## Roster work descriptions from existing tasks and threads

State: Built in unit s25-smallfix.

The original roster used the active task title or a summary from the thread.
See [issue 1363](issues-closed.md#1363-the-roster-did-not-describe-a-working-agents-active-task) and [issue 1365](issues-closed.md#1365-a-working-agent-without-an-active-task-needs-its-existing-thread-work-summary).
As of 2026-12-28, the roster shows a working agent's activity or state.
A failure, open request or waiting dialog takes priority.
The roster can show the title of a blocked or completed task.

## A website control for a harness's default permission

State: Idea recorded in round 3 of unit s26. Settings → Defaults applies to leads and workers across harnesses.

The website does not offer a control for a harness's `defaultPermission` field.
A separate per-harness default remains a proposal.
The requirement to preserve an explicit choice of Ask arose during the retired engine's settings upgrade.

## A terminal view of each harness

State: Partly built. Requested by the owner on 2026-11-17.
The website shows an interactive Claude Code session on a runner that supports it.
The owner can type as soon as the terminal attaches.

The owner wants to see a harness's own terminal program from the website, as a view of an agent.
The sidebar opens the Terminal panel. A supported agent can switch run modes there.
An agent run in ACP (Agent Client Protocol) mode has no terminal program to show, so this view depends on the interactive run mode or on a rendering of the agent's session.
`SECURITY.md` governs who may read and type into such a terminal.

## Keyboard shortcuts for navigation

State: Partly built. Requested by the owner on 2026-11-17.
The website offers keyboard shortcuts for the quick switcher and the sidebar.

The owner wants keyboard shortcuts for moving around the website, in the manner of Vim and Visual Studio Code.
Examples are moving between projects, tabs, agents and panes, and opening the quick switcher, without the pointer.
The shortcut sets, whether they can be chosen or remapped, and how they coexist with typing in the chat composer and the terminal are not decided.

## An escalation tool and an escalation agent

State: Idea. Requested by the owner on 2026-11-17, to be built later.

An agent whose command is blocked by its permission level, for example by the harness's automatic review, calls a tool named "request escalation".
The call carries the exact command and the agent's explanation of what the command is for.
The engine sends the call to an escalation agent that runs with full permissions.
The escalation agent authorises the command, refuses it, or asks the owner.
Open points are recorded here and are not decided.
The explanation is text from an agent, so rule 7 of `SECURITY.md` treats it as data, and the escalation agent must judge the command itself.
A request that touches a secret, an account, a persistent setting or a protected folder should always reach the owner.
An authorisation should apply to one exact command, once, and should be stored as an event that the owner can read.
The idea is related to standing permission rules. Since 2026-12-06, Project Settings lists a project's standing permission rules and lets the owner remove one (issue 2028).

## Tool scripts that keep intermediate results out of the agent's context

State: Idea. Requested by the owner on 2026-11-17, to be built later.

An agent that needs several tool calls in a row writes one short script.
The script runs the calls and passes each result to the next call.
Only the script's final output enters the agent's context.
The technique is known as programmatic tool calling, or code execution with the Model Context Protocol (MCP).
The harness owns each agent's tool loop, so LGTM Studio could offer this only for its own tools, as one tool on its MCP server that runs a script.
Every call inside a script would need the same caller checks, limits and redaction as a direct call.
Running agent-written code inside the engine is a new security surface and needs a sandbox decision.

## Choosing the lead when a project is created

State: Implemented on 2026-11-19, following the owner's request on 2026-11-18 and his subscription-selection clarification on 2026-11-19.

The New project dialog starts with the saved lead and lets the owner choose the harness, subscription, model and effort for that project.
Model and effort choices come from the selected harness account.
Changing the account clears the previous model and effort.
Changing the model reads that model's effort choices.
The saved defaults do not change.
The server validates the chosen lead for project creation and stores the selection.

## Custom harnesses

State: Idea. Requested by the owner on 2026-11-18. The owner will build it through LGTM Studio.

LGTM Studio supports Claude Code, Codex, Antigravity CLI, Cursor and [OpenCode for local models](opencode.md).
The owner wants a survey of the major harnesses first.
The owner then wants a simple way for a person to declare a custom harness.
The engine already stores a settings row for each harness, and issues 1399 and 1457 describe gaps for custom rows.

## LGTM Studio as a skill for other agents

State: Idea. Requested by the owner on 2026-11-18. The owner will build it through LGTM Studio.

The owner wants everything about LGTM Studio available as a skill.
A person's own agent could then build a workflow, or work with LGTM Studio in another way, by reading that skill.
`AGENTS.md` rule 6 already says that other workflows override the default in `~/.lgtm` or in a repository's `.lgtm`.

## A testing skill with fixed rules

State: Idea. Requested by the owner on 2026-11-18. The owner will build it through LGTM Studio.

The owner finds testing in this project disorganised and expensive today.
He wants a skill that sets specific rules for how testing is conducted.
The aim is that agents do not spend compute on redundant test runs, for the owner and for other users of the software.
The skill applies both to LGTM Studio's own development and to any project built with it.
Issue 1458 and the earlier load-sensitive journey issues record what the current practice costs.

## Test tools for each language, added by pull request

State: Idea. Requested by the owner on 2026-11-18. The owner will build it through LGTM Studio.

The owner uses JavaScript, TypeScript, Go and Python, and sometimes C++.
LGTM Studio would ship test tools with scripts for some languages, starting with TypeScript and Go.
Other people extend it by opening a pull request that adds a test tool for another language, such as Rust.
The testing skill tells an agent adding a tool to read how the existing tools work and what the overall rules are, before it writes the new scripts.
The same extension point covers simulator testing and testing on a physical phone.

## A Define workspace with a conversation and an evolving end-result document

State: Partly built. Requested by the owner on 2026-11-19, after using both issue 940 projects.
The owner approved the document beside the conversation on 2026-11-20.
During Define, the website shows End result beside the lead's conversation.

The owner wants precise control while agreeing what a project will build.
The original question card could bundle the lead's whole proposal into one answer.
The owner suggested a chat-centric Define view, with suggestions beside the conversation.
The end-result document should be a persistent draft that the lead's harness edits as the conversation develops.
The owner should be able to see the current proposed result without reconstructing it from older messages or cards.

The proposed direction is a main conversation beside the current end-result draft and its unresolved questions.
Each question would have its own answer, so accepting one suggestion would not accept unrelated choices.
Suggestions would identify the statement they change.
The draft would distinguish proposed wording from agreed wording and show subsequent changes.
Agreement on the end result would be separate from permission to plan or start work.
Small projects should be able to finish Define without inventing a sprint structure.

End result opens during Define. The Command center opens after Define.
Direct owner editing, the treatment of conflicting edits, and the exact approval controls are also undecided.
The existing website remains the only website.
Any implementation must expose the same document and decision actions through the client application programming interface (API).
Issue 1464 records the observed question-card defect separately from this broader idea.

## A repository board with project prefixes on its tickets

State: Built. Requested by the owner on 2026-11-19.

The owner wants the work board at the repository level.
Each ticket would show a prefix identifying its project.
The reason is that a separate board is mostly wasted space for a small project.
The repository board would make work across those projects visible together.

The repository board brings together its projects' sprints and can filter them by project.
Work labels use the repository letters and the project code.
This request concerns the work board shown on the website.
It does not decide changes to the agents' message-board channels, delivery rules or access boundaries.

## A "Where is your workspace?" setting in the Service settings

State: Built on 2026-11-20 in unit s32-workspacesetting.
The owner requested it on 2026-11-20.

The original setting required a folder containing all registered repositories.
The command `project.settings.set` belonged to the retired engine.
As of 2026-12-28, Settings → Defaults sets the folder for new repositories.
The server passes the folder to the runner when it clones or creates a repository.
An existing checkout can be added by path.

Issue 1466 records the fault that led to the request: a repository in a sibling folder could not be registered.
On 2026-11-20 the owner's own workspace folder was widened by command from one folder of projects to its parent.

## Website controls for repository worktree preparation

State: To build.
Recorded during unit s31 on 2026-11-20.

The retired engine exposed copied path patterns, submodule initialization and agent instructions through `project.repository.preparation.set`.
That command is absent from the Go contract.
The website needs controls to read and change them.
The owner's approval of their appearance remains required.
Unit s31 adds no website controls or screen changes.

## Environment variables that LGTM Studio gives to agents

State: Idea. Requested by the owner on 2026-11-20.

The owner wants to store environment variables in LGTM Studio for a repository.
LGTM Studio would provide them in the shell of every agent that works in that repository.
Any script that an agent runs would then see those variables, as it would in the owner's own shell.

This would remove the need to copy ignored environment files into each worktree for values that are plain variables.
The request came while preparing a repository whose builds need ignored environment files; issue 1469 records that fault.

Undecided: whether variables are set per repository, per project, or both.
Undecided: how secret values are stored and shown, and whether they follow the existing rules for account secrets.
Undecided: which agents receive them, and whether the terminal tab receives them too.
`SECURITY.md` governs this; a stored secret must never reach a log, an event or a trace.

### A built-in vault in the server process

State: Partly built. The owner proposed a built-in vault on 2026-11-20.
The proposal below concerned repository environment variables.

The owner is thinking of a vault that is built into LGTM Studio.
The server process holds the vault, and the vault is encrypted where it is stored.
The vault holds the environment variables of each repository and similar values.
When a project is launched, it is given access to the vault.

The owner also proposed splitting Studio into a server and a website.
As of 2026-12-28, the server owns secret storage.
The local server uses protected local storage. The dedicated deployment uses OpenBao.

The owner said on 2026-11-24 that OpenBao is launched and is where the secrets are held.
OpenBao is an open-source vault, forked from HashiCorp Vault.
The Go server implements both backends in `src/server/internal/vault/`.
The owner prefers a GitHub App for the server's access to GitHub, so that runners share one delegated access and the owner does not log in on each runner.
On 2026-11-24 the owner chose the GitHub App's bot as the default identity for pushes and pull requests.
Settings → Connections lets the owner choose a personal identity instead.
Project Settings → General can override the service choice.
Undecided: whether a project receives the whole repository scope or named values only.
Undecided: how this relates to the existing stored account secrets.

## A repository agent that works in the main checkout and prepares a repository for projects

State: Built for repository conversations. Requested by the owner on 2026-11-20.
On 2026-12-20 the owner separated the import lead from the repository agent.

The owner wants one agent per repository, at the repository level and above its projects.
It always works in the main checkout only.
The owner talks to it about one-off matters of that repository.

The original proposal started a repository survey automatically.
It covered the base branch, worktree preparation, environment variables and tests.
Adding a repository now starts no agent.
The first message starts the repository conversation.
Start importing launches a separate project in its own worktree.
The owner decides which work to include.

This extends the earlier entry "A project setup agent", which would produce a `.lgtm` folder.
It depends on worktree preparation (issue 1469) and on the environment variables entry above.

The repository agent appears under the repository in the sidebar.
The repository's portable setup is stored in `.lgtm/studio.json`.

## A better Define phase

State: Built in End result. The owner chose the direction on 2026-11-20.

The owner wanted to improve the November Define phase.
When a project starts with a goal, the Define agent must read the repository, run scripts where needed, ask questions, and then produce the end-result document.
The entry "A Define workspace with a conversation and an evolving end-result document" and issue 1464 record earlier observations.
The November proposal and the decision that followed are recorded below.

### What the owner said on 2026-11-20

The owner wants a Project view that works as the command centre of one project.
Everything the project needs is there, and everything the owner discusses with the project lead is there.
The owner opens a team or an agent directly only when something has gone wrong, for example when a problem returns after three reviews.
The owner connected this to moving the work board to the repository level, which the entry "A repository board with project prefixes on its tickets" records.

The project lead in the right-hand panel felt too muted.
The owner's attention went to the centre, where the board was.
The Chat tab was easier to read than the panel.
A long message inside a card was hard to follow, so the typography of long text needs work.

Questions, answers and follow-up messages must appear in order.
A question card must not carry the whole proposed end result.
The owner wants the design to work from the transcript of the project "We're trying issue 940".

### The original Project tab proposal

The conversation with the project lead fills the centre, and the end result sits beside it on the right.
A phase line above both shows where the project is in the build loop.
The lead's reading and commands fold into one line that opens to the list.
The proposed end result lives in the document, as numbered statements, and no longer in a card.
A statement that the lead rewrote is marked Changed and keeps its previous wording.
A question holds one decision, names the statement it decides, and offers its answers as rows.
Choosing a row only marks it, and "Send answer" sends it, so a wrong click costs nothing.
The owner can choose "Something else" and write the answer.
An answered question stays where it was asked, with the owner's answer under it.
A typed message can speak about one statement, and the message box says so.
Agreeing to the end result is one action, and it is refused while a question is open.
Agreeing ends Define: the project moves to Design when screens change, and to Plan when they do not.
After agreement, a note on a statement marks it "Change asked" and the project stays in its stage.
The top line shows the project's stages: Define, Design, Plan, Build, Review and Hand over.
A project past Define shows its statements with their build state, its open requests and its teams in the same place.
Reading text in this view is 14 pixels on a measure of about 66 characters.

### What the owner decided on 2026-11-20

The owner approved the direction: the end result is a document that the conversation works on, and it is not posed as a question.
The owner's agreement to the end result is what promotes the project out of Define.
The order is agree first, then design, so that the lead knows what it orchestrates before any design work starts.
After agreement, the work stays within the bounds of the end-result document.
A certain number of changes within those bounds are allowed, because some are unavoidable.
A heavier change of scope would redefine the project; the owner left its design for later.
An answer must not be sent by one click, because the owner cannot change a sent answer; the owner asked for a submit step.
The Project view is the view every project opens on, in place of the board.
A team's question and an approval use the new question form in the Project view; the owner asked for this on 2026-11-20.
The owner then rejected three things in that form, on the same day.
Three open blocks stacked in one conversation were annoying and used too much space, so only one decision is open at a time.
A consequence written inside an answer row could grow to a paragraph, so a row now holds only a short label.
The line "Choose an answer. Nothing is sent until you send it." stated the obvious, so the view carries no instructions.
The owner then asked to try the docked form found on Mobbin, where the waiting decisions sit above the message box.
The owner also asked that each decision opens and closes on its own, that opening one does not close another, and that an answered one keeps the same behaviour.
### What is undecided

Whether the new question form replaces the earlier cards in the Chat tab, a team's thread, the side panel and Home is undecided.
A merge request and a failed start still use their earlier cards in the Project view.
An approval cannot yet carry a reason when the owner denies it.
How many changes after agreement are allowed, and who judges that a change is too heavy, is undecided.
What redefining a project looks like is undecided.
Whether a sent answer can still be changed before the lead acts on it is undecided.
Whether the Board and Chat tabs leave the project when the board moves to the repository is undecided.
Whether the owner can edit a statement directly, and what happens to conflicting edits, is undecided.
The lead's questions now appear as requests in the sidebar, the bell and Home.

## Bringing a repository's existing mocks into LGTM Studio, and support for other languages and tools

State: Partly built. Stated by the owner on 2026-11-20, after registering a second repository.
The interface import is undergoing its first real trial. Support for every toolkit remains a proposal.

### The problem the owner saw

The second repository was registered, but LGTM Studio showed no mocks for it.
That repository already had its own mock application, a separate package that runs the product's real components on sample data.
It also had a design file in the Figma format.
At the time, LGTM Studio had no way to take either of them in.

### The process the owner described

1. Produce the OpenPencil design file, in the Figma format, holding all design components and mock screens.
2. Convert that file into the mock application.
3. Build the mock application.

The owner prefers converting an existing mock project over merely importing it.
This follows the earlier entries "The design file is the source of truth" and "Mocks made by the Design team".

### The open question: languages other than React

The owner expects a problem when a repository does not use React.
The conversion from a design file to a mock application, and the build of that application, differ for each language and user-interface toolkit.

### What the owner hopes for

The first agent that prepares a repository checks four things.
See the entry "A repository agent that works in the main checkout and prepares a repository for projects".

- Which language and toolkit does the repository use?
- Does it already have a testing framework?
- Does it already have a design framework?
- Does it already have a mocks framework?

Where LGTM Studio lacks support for what the agent finds, the agent opens a pull request against LGTM Studio that adds support for that language or tool.
This matches the earlier entry about per-language test tools arriving by pull request.

### Undecided

- What "support for a language" consists of: most likely a small adapter that states how to install, test, build and serve the mock application, and how design components map to code.
- Whether an existing mock application is used as it is, with LGTM Studio only told how to build and serve it, before any conversion from the design file is attempted.
- Who reviews a pull request that an agent opens against LGTM Studio from another repository's work, and where it is opened when the installation is not a checkout of LGTM Studio.
- How a mock application that needs a device or a simulator is shown in the Mocks tab.

## An extensible mockups module with one framework per language and tool

State: The owner agreed on the direction on 2026-11-20. This corrects the entry "Bringing a repository's existing mocks into LGTM Studio, and support for other languages and tools".
Studio can record mockups and draw a web interface. The proposed framework for each toolkit remains open.

### The decision

The owner does not want LGTM Studio to use a repository's own mock application as it is.
That application was built for one product.
Instead, LGTM Studio gets its own mockups module, and it is extensible.
The second repository's existing mocks are then converted to it.
The earlier recommendation, to point LGTM Studio at an existing mock application first, is withdrawn.

### What the module does

The module takes what a repository is building and renders it so that it runs in LGTM Studio's website.
Each mockup is rendered in the repository's own language and toolkit, and the result shown is HTML.
A phone project is shown inside a phone image, at a stated screen size and pixel ratio.
A website or another kind of project gets its own presentation, which is not designed yet.
The owner does not yet know how this works for native applications.

The owner recalled a tool that loaded Angular, Vue, Svelte and React from a content delivery network at run time and rendered components from each.
That is the model for how one page can render several toolkits.

### What you see is what you get

The Mocks tab must show exactly what users will get.
The condition is the same screen size, pixel ratio and similar settings.
This is the main requirement, and it is why the mockups render the real code in its own toolkit and are not redrawn.

### One framework per language and tool

A framework guide says how to add a language or a tool.
Every language and every tool then gets its own framework.
For mockups, a framework says: here is a new language, and here is how to render it. The language then shows up in the Mocks tab.

The same idea applies to testing.
Each test tool, such as Vitest or the TypeScript compiler written in Go, gets its own framework for how it runs tests and scripts.
Those frameworks carry the lessons from testing the owner's second repository, and improve over time.
This joins the earlier entries about a testing skill with fixed rules and per-language test tools.

### Undecided

- What a framework is in code: its files, its interface, and where it lives (inside LGTM Studio, in `~/.lgtm`, or in a repository's `.lgtm`).
- How the module builds a repository's components for the browser: bundling on the server, loading libraries at run time, or both.
- How sample data, fonts, images and the repository's own styling reach a mockup.
- Native applications: a web build where the toolkit has one (such as React Native for Web), a simulator stream, or screenshots; each weakens the "what you see is what you get" promise in a different way.
- How a mockup is isolated from LGTM Studio's own page, since it runs a repository's code inside the website.
- How the existing conversion from the design file fits: the design file stays the source of truth, and mockups come from real code.

## Linking a hosting account to add a repository directly from GitHub, GitLab or Bitbucket

State: Built for GitHub. Requested by the owner on 2026-11-20. Linked GitLab and Bitbucket accounts remain ideas.

The owner wants to link an account at a repository hosting service to LGTM Studio.
With a linked account, the owner adds a repository directly from that service, without first cloning it by hand.
The owner named the largest services: GitHub, GitLab and Bitbucket.

The owner can now add a folder, paste a repository link or select a repository from a connected GitHub account.
The runner clones a tracked repository when it is set up on a machine.
The server uses its GitHub connection for pull request delivery.

The original request covered all three services.

- A linked account per hosting service, shown in the settings beside the harness accounts.
- A list of the repositories that the account can reach, to choose from when adding a repository.
- A clone into the workspace folder, followed by the same registration as today, including the recorded base branch.
- The same linked account then serves pull request delivery for that repository.

The GitHub connection supports a GitHub App or a token. The server keeps credentials in its secret store.
Undecided: pull request delivery for GitLab and Bitbucket, which the present GitHub flow does not cover.
Undecided: self-hosted instances of these services.
`SECURITY.md` governs this, because a hosting credential can push code; accounts and secrets stay with the owner.

## A server, a runner and a website as three separate pieces

State: Built as three parts. The owner proposed the split on 2026-11-20 and chose it on 2026-11-23.
The additional replication and load balancing ideas below are separate from that split.

The owner wants LGTM Studio split into a server, a runner process on each working machine, and a website that can also be hosted by itself.
Several server nodes behind a load balancer, a replicated database, and one clone per agent on any machine are part of the idea.
The full record, with the open questions, is in [the direction document](specs/2026-11-20-server-client-website-direction.md).

## The server keeps searchable session reports

On 2026-12-12, the owner chose a server database for session reports.
Studio never writes these reports to the working tree.
In all four [deployment modes](modes.md), open Settings, then Session reports.
Recording is off until the owner turns it on.
A desktop server can keep the records in SQLite.
A dedicated server keeps them in PostgreSQL.
Users with access to the same server settings can read the reports.

Studio records the first successful turn of a session and failures that need attention.
It includes the identifiers of the agent and project.
It uses known failure categories to explain problems.
It excludes the prompt, reply, tool output and file paths from automatic reports.
A person can add a lesson with the outcome, the problem, a prevention step and a proposed improvement.
The search looks for literal text in the reports.
Turning recording off leaves the existing records available for search and deletion.

The owner can run a review now or turn on daily reviews.
The server checks for a due review when it starts and once an hour after that.
The review groups matching recommendations and links to the twenty most recent reports that support each one.
It uses fixed rules for known failures and the notes that people add.
The owner can dismiss a suggestion without losing the reports.
Deleting a report removes its contribution to a suggestion.
Only the owner applies a change.

## Recommendations on Home and in the repository Command center

On 2026-12-14, the owner chose a Recommendations view beside Needs attention.
In all four deployment modes, Home shows recommendations for the whole server.
The repository widget shows only recommendations for that repository.
Identical advice for two repositories has separate evidence and decisions.
A person can add a general lesson or choose its repository in Settings.

Agents with Studio tools use `submit_session_report` to record a lesson when Studio asks for one.
The server identifies the caller and the repository from the current start.
Reports can suggest changes to rules, skills, workflows, product behavior and reliability.
An agent cannot approve a proposal through this tool.

## Every eligible session closes with a report or a reason

On 2026-12-24, closing reports became a rule of the server for every harness.
The rule is the same in all four deployment modes, because the server alone decides and records it.
The agent's [profile](workflows.md) decides whether it has a part in the rule.
An agent owes a report only when the profile that its run or conversation keeps has the tool `submit_session_report` and the permission `session.record`.
An agent without them is never asked.
Of the shipped profiles, those of project leads, team leads, builders, test writers, reviewers, the repository agent, and repository and project chats have both.
Those of explorers, global chats, the chat that proposes starter files and the Architecture agent do not.

An assignment owes a report, whatever the agent did with it.
A worker is a team lead, a builder, a test writer or a reviewer.
It owes a report for each assignment from the first turn of that assignment on.
An assignment that never had a turn owes nothing.
A project lead owes a report when its project is finished.
In a workflow without phases, each agent owes one report for each attempt of a step.
The idle agent of a finished step files that report before the server stops it, and the next step takes its place on the machine after that.

The repository agent and the chats have no assignment, so their own work decides.
An edit of a file, a change of the board and an executed command count as work.
A commit made with a command counts for the same reason.
A command counts when it has ended, also with an error, and nobody judges what it changed.
"No lesson" is the answer to a command that changed nothing.
The title of a command decides nothing, because the agent chooses it.
Reading and searching never count, and no command counts for a chat that may only read.
What an agent does in the turn of a request, such as the call of the reporting tool, belongs to that request.
An answer to a question therefore owes no report.
Studio stores the obligation together with the tool call, so a crash right after a command still leaves a record.
Only the agent that made the call owes the report, also when several agents share a checkout.

Studio asks for the report when a session is about to close.
One request covers every assignment since the last request, so that no worker is interrupted between two assignments.
Studio fixes these assignments when it asks for the first time, and the request names them.
Studio keeps one record for each assignment, and links it to the request and its report, or to the reason that no report exists.
The list shows which assignments each report covers.
An assignment that arrives after the request waits for a request of its own, before the agent stops.
Each request has its own identifier, which the machine returns with the report of that turn.
Studio accepts a report only for a request that is still open, and it refuses every other report.
An agent therefore files nothing unasked, and nothing leaves an agent while recording is off.
An answer that arrives late never settles later work, which gets its own request.
A worker closes when its lead stops it or when its work is done.
A chat closes when it has been idle for an hour.
A lead closes when its project is done, or when its team's sprints are done.
A repository agent has no phase that ends its work.
Studio asks it after its work, when it has been quiet for ten minutes and waits for no worker and no answer.
It stays open after that request, as a project lead does.
A team that stops because it was idle is asked first, like any other session.
The session stays open until the agent files a lesson, gives the reason that it has none, or ends the turn without either.
Studio gives the turn of the request five minutes, and then closes the session with that reason.
The turn ends in time also when the agent filed its report but does not finish, and the report stays.
A message that joins the turn is answered, and it lifts the limit for that turn.
Studio then asks once more with the same request, and after that it lists the report as missing.
No message makes another request or allows another repetition.
Stop now ends an agent at once and never waits for a report.
A machine that has been away for five minutes is not waited for either.
The same report sent twice for one request is saved once, so a lost reply makes no duplicate.
A later report covers only the work after the earlier one, and an earlier failure stays in the list.
An agent that stopped or errored before Studio asked is listed with all its assignments, and its next request covers them.
The removal of a machine ends the requests of its agents, and Studio lists them as missing for that reason.
The request does not say that recording is on, because the owner can switch it off while the request is on its way.

A worker that files its report before it stops no longer blocks a new team for its sprint, or the deletion of its team.
It keeps its place on the machine until it has ended.
A lead that was refused a place on a full machine hears once from Studio when a place there is free.
The same holds for a lead whose start was refused because another worker holds the branch.
Studio registers the wait and checks the place in one step, so a place that became free in the meantime is told at once.
A lead also hears when the machine was removed, and a lead that was away at that moment hears it after its resume.

A stopped agent is never asked, and a stop or a crash before the report leaves one record of an interruption.
The project lead of an unfinished project leaves none, because it owes nothing yet.
After the agent resumes and closes again, Studio asks with the same request, at most twice in all.
Settings, Session reports lists every session that closed without a report, with its reason.
While recording is off, Studio asks for nothing, stores nothing and lists nothing new.
Switching recording off ends every open request at once, and an answer to it is refused even after recording is on again.
Work from before recording was switched on needs no report.

## The tool guide comes from the tools that an agent has

On 2026-12-24, the hand-written tables of tools left the shipped role texts.
The runner now writes the guide from the definitions that its tool server offers to the same start.
The guide holds the required steps, and for each tool its purpose, its rules and its required arguments.
It names the tool server as the agent's own program offers it, also for Cursor and Antigravity, which use a name of their own.
It follows the role text in every start and every resume, on every harness and in all four deployment modes.
Claude Code, Codex and Antigravity keep it in the system prompt, outside the conversation that a compaction shortens.
Cursor takes no system prompt, so the guide goes before the first message of each program, and again after a compaction that Cursor reports.
A role text that the owner replaced gets the same guide.
The setup of an agent shows the guide with the instructions, as the machine reported it.

## An approved suggestion changes what the next agent is told

On 2026-12-24, approving a suggestion became more than a mark on a row.
An approved suggestion becomes a new version of one [agent profile](workflows.md), like every other edit of a profile.
It behaves the same in all four deployment modes, because the server keeps the versions and every run pins its own.
Approve asks for the repository and the agent, and it adds the suggestion to what that agent is told.
The page shows the difference, the scope and the version that the change is based on, and the owner can edit the text first.
Approve without a change keeps the suggestion for follow-up work only.
A suggestion that was approved in this way can still be applied later.
An older base is refused, and the page then shows the difference to the newest version.

A change for every project takes effect at once, also when it is the first change of a shipped profile.
A change for one repository is only proposed, and the page shows the edit of each file in `.lgtm`.
Studio writes these files into the main checkout only when the owner selects **Write files**.
The change takes effect when the owner has committed the files, read them, and approved the version of that commit.
Every other change of a repository's profile or workflow follows the same rule, also an ordinary save in an editor and a copy.
Such a save writes its files at once, because the owner asked for it there.

A run keeps the profiles with which it began, for its later agents and for every resume.
The run of a repository agent lasts for as long as its repository is in Studio.
A new conversation of the repository agent therefore takes the newest version of its profile, and so does each agent that it starts from then on.
A repository agent that is resumed keeps the version of its conversation.
Withdraw and the return to an earlier version are new versions too.
The Approved list names every suggestion that a profile got, its state, and the runs and chats that received it.
A run counts when an agent opened its session with instructions that have the text of the suggestion, and it counts once.
Every one of these runs and chats can be read, also after a withdrawal.
An ordinary edit that takes the text out ends the change, and later runs do not count for it.
A withdrawal is refused while the text is still in the instructions.
The owner can also carry out a suggestion by only taking text out.
Such a change counts as present while that text is absent, and its withdrawal brings the text back.
A suggestion and a withdrawal change the instructions and nothing else, and other white space is no change.
A tool or a permission changes by an ordinary edit.
The version keeps the suggestion, the identifiers of its reports, the version it is based on and the profile before the change.
It stays in force when a report is deleted or when recording is switched off, because it is the owner's own text.
Each new global chat, each chat that proposes starter files and each Architecture agent gets the prompt of its profile too, and keeps it for as long as it lasts.

The built-in review runs locally.
The owner can also choose a model review machine in Settings under Session reports.
That choice sends report text to the selected runner and its configured Small jobs model.
This can use provider quota.
Studio sends one repository's lessons at a time and handles general lessons separately.
The daily pass queues new actionable reports.
Review now can also analyze open suggestions that still use the built-in rules.
The server runs up to four batches per pass, with up to twelve reports in a batch.
It checks the remaining queue hourly and after a manual review.
If the selected machine is offline, the review waits for another pass.
An invalid model response leaves the built-in recommendations available.

Approve saves a decision in the Approved list.
Discuss opens a separate chat draft.
Start work on an approved repository recommendation prepares a request for its repository chat.
The owner sends the request before an agent starts work.
Dismissing a proposal preserves the searchable reports.
Studio does not publish these reports or automatically delete them after review.
Hooks installed outside Studio still follow their own settings.

## How an agent receives its purpose, and which settings, hooks and memory it gets

State: Built. The owner agreed to design this on 2026-11-20.

### What happens today

Issues 1542 and 946 described the retired engine's first message and its use of the owner's ordinary settings.
The server now combines the agent profile with the managed Agent files for its start.
The runner adds the guide for the tools actually offered to that start.
The delivery of those instructions depends on the harness, as described above.
Setup in the agent thread shows the instructions and the settings that changed since the start.

### What the owner wanted decided in November

- How the purpose reaches the agent without appearing in the chat as the owner's message. The owner asked whether a session-start hook can inject it.
- Which settings, hooks and memory an agent in a project gets, and which of the owner's own it must not get.

### Notes for the design

- A session-start hook exists in Claude Code and can inject text. What other harnesses offer in the mode LGTM Studio drives them in has not been checked.
- The board, the roster and the thread view must not depend on the harness, so a hook cannot be the only way.
- Other ways to consider: a system prompt passed when the session is created, where the harness allows it; or keeping the first message and hiding the role text in the thread.
- A general rule belongs in the built-in role text; a repository's own facts belong in its `AGENTS.md`, `CLAUDE.md` or `.lgtm` folder. The owner said this on 2026-11-20 about the submodule note set for one repository.
- The entry "Environment variables that LGTM Studio gives to agents" is related: a hook can read such a variable and stay quiet inside a project.

## Watchers that LGTM Studio runs and manages, for stale agents and for waiting on work

State: Partly built. Requested by the owner on 2026-11-22.
The server watches stalls and reports worker and run outcomes. General watcher scripts remain a proposal.

### The problem

The original problem was that an agent had to start its own watcher.
A lead that waits for a builder, a test run or a pull request writes a shell loop and runs it in the background.
These scripts fail silently, differ per agent and per shell, and die with the agent's session.
Nothing shows the owner which watchers exist or what they wait for.

### The idea

LGTM Studio runs and manages watchers itself.
An agent does not launch a watcher; it asks LGTM Studio for one.
The owner wants two things watched:

- **Stale agents.** An agent that has stopped making progress is noticed and reported.
- **Watcher scripts.** A watcher that has itself stopped, hung or lost its target is noticed too.

### What exists today

The stall watch notices an agent that has gone quiet and tells its lead; a usage-limit pause is not counted as a stall.
The board wakes an agent when a message arrives for it.
The server also notifies leads of worker outcomes. Arbitrary conditions remain a proposal.

### What this would add

- A command for an agent to register a watch: on another agent finishing, a branch moving, a check or a pull request changing state, or a time passing.
- The engine evaluates the watch and wakes the agent through the board, with the reason.
- Every watch is a record: who asked, what it waits for, when it was last checked, and when it ends.
- The owner sees the active watches and can cancel one, in the website and through the client API.
- A watch has a time limit, and a watch whose target is gone ends and says so.
- Watches survive a restart of the service.

### What the owner settled on 2026-11-23

A timer is certain to be included.
Pull request monitoring is certain to be included.
Another agent finishing is included; part of it exists already.
The fixed list of conditions is accepted as the starting point.
The owner's main case is a test run: a run is started, and the agent waits for that run to finish.
The agent asks LGTM Studio to notify it when a named test run is done.
The entry "Executions: builds and tests as workflow files that LGTM Studio runs" makes a build the same kind of thing.

### What agents waited for in a private repository's history

The owner asked for a look at everything the sessions of a private repository have run as monitors and waits.
A count on 2026-11-23 covered 922 Claude Code transcript files of that repository and its worktrees.
305 of them started at least one background command, poll loop, monitor or scheduled wake-up.
There were 3,274 background shell commands, 1,792 poll loops in the foreground, 691 monitors and 116 scheduled wake-ups.
The sorting below is by keyword, so the numbers are rough, and a background command is not always a wait.

- About 1,560 waited on a test run or a test stack.
- About 1,130 waited on a file or a log line.
- About 940 waited on another agent or its terminal pane.
- About 430 were a plain timer or a wait for a process to exit.
- About 250 waited on a pull request or its checks.
- About 160 waited for a local server or port to answer.
- About 12 waited on a build, and about 11 on a branch or commit.
- About 1,350 did not match any keyword.

That repository has no cron job for this work; its scheduled work is seven GitHub Actions workflows and one systemd timer.
The count supports the owner's point: a test run is the commonest thing an agent waits for.
A wait on a file or a log line is nearly always a stand-in for "this run finished" or "this server is up".

### Undecided

- Whether an agent may supply a command of its own to be polled. A command chosen by an agent and run by the engine is a `SECURITY.md` question.
- What a stale agent is, beyond the present stall watch: no output, no tool call, no commit, or a context that stopped growing.
- What happens after a stale agent is noticed: a message to its lead, a nudge to the agent, a restart, or only a notice to the owner.
- How watches fit the direction for a server and runners on several machines.

## Executions: builds and tests as workflow files that LGTM Studio runs

State: Built as Actions for supported GitHub Actions workflows. The owner proposed this on 2026-11-23.
The following notes record the original scope.

Builds and tests follow the example of GitHub Actions.
An agent writes the build script in a YAML file.
It writes the test scripts in further YAML files, like GitHub Actions workflows.
The owner suggests renaming the "Testing" tab to "Executions" or a similar name.

Agents run these workflows themselves.
The owner can choose to run one on a different machine, with the changes synced to it.
That is for the model with several machines in [the direction document](specs/2026-11-20-server-client-website-direction.md).
The owner's reason is a lower security risk.

Every run has an identity.
An agent asks LGTM Studio to notify it when a named run is done; the watchers entry above records this.

The server accepts action definitions from `.github/workflows/`.
The runner executes supported workflows. The owner can approve a workflow from Actions.

Decided by the owner on 2026-11-23: a workflow is a GitHub Actions workflow file, used one to one.
The same workflow files give build workflows and test workflows.
The owner wants them as the managed way to test the software and to make builds.
The name of the screen is "Actions", not "Executions", as the owner decided on 2026-11-23.
The word "workflow" stays with the build loop and its replacements.
The November questions concerned support for marketplace actions, runners and secrets.
They also covered uncommitted changes, the testing service and the mockups module.
The Actions page now lists the workflows and runs. The Tests page manages test definitions and budgets.

## Automatic compaction, clearing and handover of long-running agent sessions

State: Partly built. Stated by the owner on 2026-11-23.
The server supports saved handoffs and context targets. Automatic handover based on project age remains a proposal.

### The problem

A project can stay open for months, so an agent's session can run for months.
The owner says that is not right.
On 2026-11-23 each harness managed its own compaction.
Since 2026-12-16, Models lets the owner set context targets for Claude Code and Codex.

### The owner's thoughts

A project that has not been closed in a month may need other handling, especially for its project lead.
One option is a handover: a new agent comes up and summarises the previous one.
A compaction may be the same thing, because the task is the same and not new, so a clear is not needed.
Switching a lead from one harness to another, for example from Claude to Codex, needs a handoff file; the model cannot simply be changed.

### What this would add

- A rule, set by the owner, for when a session is compacted: by context size, by age, or at a boundary such as a closed unit.
- A handover that LGTM Studio runs: the leaving agent writes a handoff file, and the arriving agent starts from it.
- The same handover for a change of harness or model.
- A record of each compaction and handover, visible to the owner.

### Undecided

- When to compact, when to hand over to a fresh session, and when to clear.
- What the handoff file must hold, and whether the engine writes part of it from its own records, such as the board, the units and the open requests.
- Whether a handover needs the owner's approval, or only a notice.
- What a project open for a month should trigger.
- How this relates to the entry "The server keeps searchable session reports".

## A Usage page for every harness account

The owner asked for this on 2026-11-20.
On 2026-12-02 this entry took in a shorter entry of the same day, "A usage page for every connected harness and account" (issue 1573).
The owner decided on 2026-12-01 that stage 1 reads account limits, spreads new work away from an account close to a limit, and warns before a limit; `docs/specs/2026-12-01-account-usage-design.md` holds that design.

### What the shorter entry added

The model is the status line the owner already has in the terminal.
For each account the page shows the model, the weekly limit and how much of it is left, and when it resets.
For each running agent it shows how full the context is.
The breakdown may also start with the harness or the account.
Reading a provider's usage may need the account's own credentials.

### What the owner said on 2026-11-20

The page shows, for every harness and every account, how much it has used and what its limits are.
Different harnesses report limits differently, so the page must not assume one shape.
The American harnesses usually report a five-hour limit and a weekly limit.
The page also shows tokens used, and what those tokens would have cost in dollars.
It breaks the use down by project, by team within the project, and by agent within the team.
That breakdown should support a report such as "In this build, planning took 30% of your tokens, and 25% of that 30% came from Planner 1 in Agent console."
An agent could read the use, name the cause of a large share, and propose a guardrail that prevents it next time.

### The first draft in the mock

The following notes describe the original Usage proposal.
It has a period switch for today, this week, and 30 days.
The Accounts table groups accounts by harness, and each account lists the limits that it reports, with the reset time of each.
Each account shows its tokens, its share of all tokens, and the cost at API prices.
"Breakdown" is one table that opens level by level, grouped by project, by stage, or by account.
Each row shows its share of the row above it, which is how "25% of that 30%" is read.
"Findings" lists what a usage review found: the cause, a proposed guardrail, and the tokens involved.
A finding has "Add guardrail" and "Dismiss".
The sidebar gains a Usage row under Harnesses, in the mock only.

### What the owner said about the draft on 2026-11-20

The owner accepted the page as a good start that can be made better.
The harness rows in the Accounts table needed a clearer separation, because they had the colour of the column titles above them.
The owner asked for the machine name to be removed from each account.
Every machine signs in to the same accounts through the server, so every machine has the same accounts to choose from.
The owner found that the Findings had the right details and a poor layout.

The draft changed in answer.
Each harness now opens its own darker band in the Accounts table.
An account row shows its name and its account address, and no machine.
A finding is now one row with its tokens, its share of the week, and its cost.
A row opens and closes on its own, and the first waiting finding starts open.
An open finding shows the cause on the left and the proposed guardrail in a box on the right, with "Add guardrail" and "Dismiss" inside the box.
The box also names where the guardrail would go, for example "Build loop · Plan review".
"Show where it went" opens the breakdown at the project and stage the finding is about.
A row in the breakdown carries a "1 finding" marker when a waiting finding is about it, and the marker opens that finding.
A finding that was added or dismissed moves under a folded "Handled" row, and "Reopen" puts it back.

### What the Usage page reads

The Go server supplies Usage with recorded tokens and estimated prices from `src/server/internal/usage/prices.json`.
The page breaks usage down by project, stage, account and agent.
It shows the limits and reset times the account reports.
The server records a finding after three automated rounds of a review.
The owner can apply a guardrail to one repository or all repositories.

### Where a guardrail goes

The owner said on 2026-11-20 that the agent that writes a finding could decide whether its guardrail is generic or specific to one repository.
The draft follows that: each guardrail arrives with a scope the agent chose, either the repository's name or "Every repository".
The owner can switch the scope in the guardrail box before adding it.
The original proposal put guardrails in `.lgtm` or `~/.lgtm`.
The server now stores applied review limits. A repository rule takes precedence over the rule for all repositories.
The designer's recommendation is that a guardrail never goes into `CLAUDE.md` or `AGENTS.md`.
It should attach to one step or one role of the workflow, so that only the agent doing that step reads it.
Where the engine can enforce a guardrail itself, such as a limit on review rounds, it should be a workflow rule and cost no context at all.
The review limit is enforced when the server opens a round.

## Short instruction files for agents

The owner asked for this on 2026-11-20.

The owner wants the `CLAUDE.md` files of projects run on LGTM Studio to be very short: simple instructions and the gotchas, and nothing else.
The reason is that every agent loads the file at the start of every session, so a long file spends context in every agent.
The owner named the file of a private repository as the example to avoid.
On 2026-11-20 that file was 32,938 bytes, and this repository's `AGENTS.md` was 7,221 bytes.
Guardrails added from the Usage page must not grow these files; the section "Where a guardrail goes" above says where they go instead.
A size figure for instruction files on the Usage page, and a finding when one grows, are possible follow-ups and are not designed.

## Ideas from the screen reference research of 2026-11-20

The owner asked on 2026-11-20 for a scan of every screen against similar products, and said that an idea that seems logical should be added.
The research is in `docs/research/2026-11-20-screen-references/`, one file for each screen.
Each file has its own longer list under "Ideas that are not in the feature list".
The designer chose the ideas below as the ones that fit how the owner works.
State: Suggested on 2026-11-20. The list records the suggestions at the time.

### Knowing what changed without opening it

- A dot on a sidebar row, a thread and a roster row that has output the owner has not seen. Devin has it. See `sidebar.md`.
- An outcome on a project or thread row, such as "PR is ready" or "+853". Devin and Cursor have it. See `chat-thread.md` and `agents-roster.md`.
- One closing line for a finished turn, such as "Worked for 37s", with a box of the files it changed. Cursor has it. See `chat-thread.md`.
- A duration on every finished phase and step of the workflow. Vercel has it. See `workflow-tab.md`.
- The failing line of a failed run lifted to the top of the run. Vercel and GitHub Actions have it. See `review-and-test-results.md`.
- A state for a flaky test, apart from passed and failed. No reference has it. See `review-and-test-results.md`.

### Answering and undoing

- An "Undo" notice after an action removes a row or changes a state. Sentry has it. See `home.md`.
- A "Skip" on a question, which tells the agent to go on without that answer. Claude and Unify have it. See `decisions-and-approvals.md`.
- Keys that move between answers and send one. Claude has them. See `decisions-and-approvals.md`.
- A marker in the conversation at the place a waiting decision was asked. Emergent and Unify have it. See `decisions-and-approvals.md`.
- A "Viewed" checkbox on each file of a change under review, with a count of files viewed. GitHub has it. See `git.md`.

### Starting work

- A prompt box that is always on screen for starting work, with the repository, branch and model as small menus on its edge. Cursor, ChatGPT Codex, Claude and Devin have it. See `new-project.md`.
- Dictation into the message box. ChatGPT and Cursor have it. See `message-box.md`.
- A setup checklist that stays in the product after the first run, with a count such as "4 of 6". Devin has it. See `login-and-first-run.md`.
- A choice of how the sidebar is grouped: by repository, stage or status. Cursor has it. See `sidebar.md`.

### Limits, accounts and notifications

- A second account that takes over when the first reaches its limit. Relevance AI has a fallback model. See `harnesses-and-accounts.md`.
- An alert when an account's limit passes a chosen percentage. The OpenAI Platform has it. See `usage.md`.
- Each limit of an account as its own row, with the time the figure was last read. Claude has it. See `usage.md`.
- A "notify me when this reply ends" button on a running reply. Claude has it. See `chat-thread.md`.
- A pause of notifications that ends at a chosen time, and a notification setting for one project. Slack and GitHub have them. See `notifications.md`.
- Model and effort joined in one menu option. Cursor has it. See `service-and-project-settings.md`.

### Looking back at what an agent did

- A searchable history of the commands an agent ran, with status, duration and start time. Devin has it. See `terminal.md`.
- A comment on a mock that can be resolved, with a filter for resolved comments. Figma has it. See `mocks-tab.md`.

## Project view changes the owner asked for on 2026-11-20

These notes record the design as of 2026-11-20.

The owner asked for these after the conversation moved to the left of every project view.
`design/DESIGN.md` records each decision under "The Project view".

- A divider between the conversation and the view that drags, with the width remembered.
- A fold button on the edge of the sidebar, so the owner does not travel to the top left corner.
- Pinned projects, shown as tiles in the folded sidebar. The owner pins and unpins a project from its row.
- The agents' message board as a part of Agents, with no Messages view of its own.
- A "Paste in terminal" button on a shell command that the project lead gives.

Not decided yet:

- Whether pinned projects also get their own group in the open sidebar.
- Where the pins are stored. The mock keeps them in the browser. A real pin belongs to the owner, so the engine should keep it.
- Whether a pasted command may open a new terminal session when none is free. The mock does.
- How narrow Git and Files may get beside the conversation. See [issue 1555](issues-closed.md#1555-git-and-files-are-too-narrow-beside-the-conversation).
- A setting that flips the whole project: the conversation on the right, the view's list on the left, and the content in the middle. The owner named this on 2026-11-21. Cursor is laid out that way.
- Whether the lead may move the owner's screen by itself, or only offer a link. The mock offers a link. The engine needs a way for an agent to name a place in the website: a view, an agent, a message, a sprint or a file.
- Whether the two panel buttons stay in the row of views. Two other layouts were named: a close button in each panel's own header with a strip on the edge to reopen it, or one group of layout buttons in the top bar.

### A move on the board is gated, and it starts a team

The owner decided this on 2026-11-21. The board now checks the workflow's requirements for a move.
The list below records the original proposal for those requirements.

- Each lane has needs. A sprint enters the lane only when they are met. The mock's needs are a first guess: In progress needs the sprints it depends on and an approved plan, Review needs every task done and a passing full run, and Done needs a clean review and the merge.
- The needs belong to the workflow, not to the website. A workflow override in `~/.lgtm` or in a repository's `.lgtm` should be able to change them.
- A move into Planned, In progress or Review starts that lane's team. The project lead is told and does not create the team.
- A forced move skips the needs. It is made from the sprint's page, after a question that lists what is skipped. The lead is told what was forced past.
- Not decided: what a move back does to a team that is working. The mock stops a team that was started for that sprint alone.
- Not decided: whether a forced move needs anything more than one question, such as a typed reason.

### Vercel's UI SDK and the lead's control of the website

The designer raised this on 2026-11-21, after the evaluation of the sprint page. Nothing is decided.

- UI SDK is a library of headless parts: menus, dialogs, tabs, selects and drag and drop, with their keyboard, focus and screen-reader behaviour. It is a 0.x beta under the Apache License 2.0.
- The mock's menu and dialog are its own small components. The evaluation found gaps in both that UI SDK's parts do not have. See [issue 1561](issues-closed.md#1561-the-edge-of-a-button-is-too-faint).
- UI SDK also has a bridge that lets an agent read a page's controls by name and use them, with a rule for what needs a person. This is one way to build the owner's wish of 2026-11-21 that the project lead can take him to a place in the website.
- The mock has no build step and loads nothing from the network, and UI SDK has no Preact package. Its web components would be the way in. That is a change of foundation for the live website, so it needs the owner's decision and a small trial first.

### What "a customizable board" can mean

The owner asked on 2026-11-21 how the board could be customizable, since its lanes are the workflow.
The designer's answer has two layers.

- **The view is the owner's to change, and it changes nothing for the agents.** This covers the order of cards, grouping by epic or team, which lanes are folded, which fields a card shows, and saved filters.
- **The lanes are the workflow's stages.** Adding, removing or renaming a lane changes what the agents do. That belongs in a workflow override in `~/.lgtm` or in the repository's `.lgtm`, and the board then draws whatever stages the workflow names.

### What else the Questions view could hold

The Questions view began as a prototype on 2026-11-22 (issue 1567).
The website now shows waiting and answered questions and approvals from the server.

- **Approvals.** The owner said on 2026-11-22 to think about approvals later. One way is a second group in the same list.
- **The questions of the Define phase.** The lead asks them about the end result. They have answers to pick and no report, so their full view would be shorter.
- **A way to the next question.** After an answer, a button could open the question that has waited longest.

### Where the website and sample screens live

The [website](../src/client/ui/README.md) uses Preact, TypeScript and Vite.
The [test server of the browser suite](../src/client/ui/e2e/support/studio/server.ts) provides example data.
On 2026-12-21, Studio removed the separate TypeScript engine and design prototype.

## Ideas from the owner's review of the website on 2026-11-23

The owner read every screen of the mock on 2026-11-23. The faults are issue 1572. These are the ideas.

### Test workflows written like GitHub Actions

The owner raised this while reading the Test runs tab. The idea is recorded in full under "Executions: builds and tests as workflow files that LGTM Studio runs".
The owner added on 2026-11-23 that the workflow should be reused elsewhere and replace the tests.
The owner then chose the name "Actions" for it instead.
In the port the Test runs tab of the Status view became Actions that day, with a Build action beside the test ones.
The owner then made it a view of its own in a project's row of views.
Whether the files are also managed at the repository is not decided.

- **The Test runs tab would show these runs.** The owner asked for no change to that tab until executions are thought through.

### A conversation with the repository

The repository has its own conversation. The agent starts when the owner sends the first message.

- **A repository chatbot.** The owner wants to talk to an agent about the whole repository, outside any project.

### The repository as the place for project management

The owner said the repository level is meant for project management.

- **The board moves up.** A repository shows the board of all its projects.
- **A project shows a filtered board.** The project's view is the same board with only its own sprints.
- **A roadmap.** The repository also shows a roadmap.

### The Design view inside a project

- **A project may change the design.** The owner asked whether the Design view also belongs in a project. Design now shows the project's recorded screens.

### A short and a detailed End result

- **Two forms of one document.** The owner asked whether the End result should have a concise view and a detailed view. The website lists statements and lets the owner inspect their details.

## Environment groups that a project lead assigns to build teams

State: Idea. Stated by the owner on 2026-11-23.

A repository's environment values are grouped.
When a project lead assigns work to a build team, it also assigns the groups that team needs.
A team receives only its assigned groups.
A repository-level agent has all of the repository's environment values.

This answers which environment files an agent receives: none by default, and a named group by assignment.
The `copyPaths` setting belonged to the retired engine.
The runner accepts machine settings in `agent_environment`. This does not implement assignment of repository groups to teams.

Related entries: "A built-in vault in the server process" would hold the values, and "Environment variables that LGTM Studio gives to agents" would deliver them.
"A repository agent that works in the main checkout and prepares a repository for projects" is the repository-level agent.

Undecided: who defines the groups, the owner or the repository agent with the owner's approval.
Undecided: whether a lead may assign any group by itself, or some groups need the owner's approval, for example production credentials.
Undecided: whether a group is delivered as files in the worktree, as variables in the agent's shell, or only to a run under "Executions".
Undecided: how a group is taken back when a team closes.
`SECURITY.md` governs this; accounts and secrets stay with the owner.

## A map of the codebase, so that an owner who does not read the code can follow changes

State: Built as Architecture. The owner chose Floorplan on 2026-11-23.
Unit s33-codemap implemented the earlier map in the retired engine.
The owner chose the dedicated Architecture agent on 2026-12-15.

### What the owner wants

A way to see how a repository fits together.
When changes are made, the map shows what is where and what was touched.
A developer who is not reading the code stays in the loop.

### What Floorplan is

[Floorplan](https://github.com/haydenschmitty/floorplan) is a plugin for Claude Code and Codex under the MIT licence.
This description comes from its README at version 0.11.0, read on 2026-11-23; it was not installed or run.

- Scripts scan a repository: files, imports, routes and web requests. They are plain Node.js with no dependencies.
- The agent names the parts and describes every file in plain English.
- The result is a `floorplan/` folder with one HTML map, an `architecture.json` file and descriptions. The folder ignores itself in Git.
- The map zooms from the whole application to a part, a file and its endpoints.
- "Recent work" marks what the agent just changed, with a note on why.
- "Health check" lists common faults, such as a key in the code or an endpoint without sign-in.
- An update reads only what changed.
- It can be run without an agent session, from scripts or continuous integration.
- Its README says it has no hooks, no Model Context Protocol servers and no downloads, and that its small server listens only on the local machine.

### What unit s33-codemap built

The following commands and limits applied to the retired engine at `6581dded7`.
The owner could read map status with `project.map`.
The reply includes file size, modification time and bounded optional graph facts.
The owner can open a ten-minute address with `project.map.open`.
The owner can revoke it early with `project.map.release`.
The commands accept a registered repository, project or workspace.
A project alone selects its own worktree.
The map remains uncommitted and belongs to that checkout.

The existing isolated preview listener serves only `floorplan/index.html`.
It refuses symbolic links, nonregular files and pages over 16 mebibytes.
It checks the opened descriptor against the checkout on Linux.
Four map frames have their own limit, separate from eight mock and editor frames.
Prepared responses are cached per token with current file and secret checks.
The response sandbox separates agent-written content from the owner's session.
The Content Security Policy blocks fetch-type background requests, peer connections and form submissions.
The page cannot read the owner's session.
An opened page can still navigate itself or open a window to another site, carrying its content and its own address.
The engine strips automatic meta refresh and speculative fetch links from the served markup.
The popup permission keeps the credit link functional.
LGTM Studio injects fonts and theme-specific accents while preserving the map's theme switch.
It adds or keeps a Floorplan credit link, which the page could hide.
A map cannot be opened on the default loopback-only setup.
Opening requires a separate HTTPS display hostname and its reverse proxy.
The engine runs no Floorplan scripts and starts no "Ask" server.
No Floorplan code is copied into this repository.

### What remains

The Map prototype of 2026-11-23 used the mock server.
The website now uses `src/contracts/proto/lgtm/v1/architecture.proto`.
Design → Architecture reads the saved graph from the server.
Recent work groups changed files by task.

### How it could fit LGTM Studio

- A "Map" view per repository or per project, showing the map for that worktree.
- "Recent work" joined to a project's units and its review, so the owner sees which parts a unit touched.
- The repository agent builds the first map during onboarding; a build team's lead updates it when a unit closes.
- The blueprint mode, a map drawn from a specification, relates to the Define phase.

### Questions from the Floorplan proposal

- Where the map is stored. Floorplan keeps it uncommitted in the checkout. A project has many worktrees, and the direction for a server keeps project data in the server.
- Who pays for the map: the first map of a large repository describes every file and uses the account's allowance.
- Whether its screen list fits repositories that are not web applications.

## The terminal as a panel, opened from the sidebar

State: Built. The owner described the panel on 2026-11-23.

The owner asked for the terminal to leave the row of views.
It opens under the view from Terminal in the sidebar or with Control and the backtick key.
It opens in the project that is open.
On 2026-12-02, the owner settled item 2 of [issue 1594](issues-closed.md#1594-open-points-after-the-row-of-views-was-shortened).
The panel shows the sessions of the open project.

## A command center for a project and for a repository

State: Built. The owner chose the grid for both on 2026-11-24, out of three layouts of each.
The website reads both command centers from the server.

The owner decided on 2026-11-23 that a command center is the landing page, because the board is not the right landing page.
A command center is made of widgets.
A widget is like one of the views, except Files and Terminal, and shows a status, such as what agents are doing and the throughput.
On a repository, the widgets are closer to analytics.
A command center can later become a custom dashboard that a person builds.

- **A project's command center.** It is the first view of a project that is past Define. Its widgets are what waits for the owner, who works now, the progress through the phases, the sprints under way, the tasks finished, the checks, the usage and the latest commits.
- **A repository's command center.** It is the first view after repository setup. Its widgets are the projects, the plan, what waits for the owner in any project, the sprints merged, the full runs, the usage by project, the base branch and the checkouts.
- **A grid of widgets.** Three layouts of each were drawn, and the owner chose the grid. The two that lost, a list of what waits and a wide panel of the current state, are described in [docs/research/2026-11-23-command-center-references.md](research/2026-11-23-command-center-references.md).
- **Custom dashboards, a first step.** The Widgets menu shows and hides widgets. The browser remembers their order and width across repository and project views. Home stores dashboard layouts on the server.
- **Add a repository by its link, or from GitHub.** Decided by the owner on 2026-11-24. The server can track a link before cloning. Set up clones it on a chosen machine. A connected GitHub account lists its repositories. The repository agent waits for the first message.
- **A terminal opens where the agent of the open place works.** Decided by the owner on 2026-11-24. A project's terminal opens in its worktree and a repository's in its main checkout. Elsewhere the website asks for the place. The runner hosts the shell.

## A repository agent, and the repository's main checkout

State: Built. The repository agent works in the main checkout.
As of 2026-12-20, its conversation is separate from the import lead's conversation.

The owner decided on 2026-11-23 to add a repository agent, so that a repository is equal to a project.
The repository has its main checkout, and the Browser page and the other views work there.
The owner works with the repository agent on an overall list of what the owner wants.
The repository agent has tools to start projects.
The owner can start a project from an open goal.

- **What is drawn.** A repository opens with its conversation beside the selected view. Its board brings together the sprints of its projects. Design includes recorded screens, the design file, Previews and Architecture. Browser is available in the desktop app.
- **The plan.** The repository agent keeps a list of what the owner wants from the repository. A line is done, or it has a project, or it has none. A line with no project has a "New project" button, which opens the new project dialog with the line as the goal.
- **The contract.** A preview and an Architecture graph can belong to a repository. The field `repository_id` is in `preview.proto` and `architecture.proto`.
- **What was missing from the prototype.** The website now has a repository board and repository settings. The original proposal also called for the repository agent to fill in epics and tasks.

Questions raised before implementation on 2026-11-23:

- Whether the repository agent may edit the main checkout. Files opens it read-only for the owner.
- Whether the repository agent makes a project by itself, or asks first. The owner said on 2026-11-14 that a lead creates no team unasked.
- What the repository agent may read of a project's conversation.

## Three parts: a website, a server and a runner

State: Built. The owner chose the split on 2026-11-23 and the Go rewrite on 2026-11-24.

The owner wanted the parts to change independently.
On 2026-12-23 the machine program was renamed from client to runner.

- **The website** is the TypeScript build in `src/client/ui/`. A build that allows a choice of server can ask for its address.
- **The server** in `src/server/` holds project state and answers the website.
- **The runner** in `src/runner/` joins a server and runs agents on its machine.
- **The contract** between them is `src/contracts/`. The owner chose Protocol Buffers and gRPC on 2026-11-12.
- **The mock server** belonged to the prototype. The browser suite uses test servers under `src/client/ui/e2e/support/`.
- **The user interface parts** live in the website. A separate package for other variants was proposed.

Built on 2026-11-23: the contract's first two services, the mock server, the screen that asks for the address, signing in, and the Machines page with client tokens.
The codebase map followed the same day, as a third service and the Map view.
The November work was tracked in issue 1613.

## The Design view: the drawn design, the running product and the architecture

The owner asked for this on 2026-11-23.
The Mocks view is renamed Design, and it shows a product in three ways.

- **What was drawn.** The screens, their changes, their components and their data, as before. The repository's design file is a page here too, on the same canvas as the repository's own Design page.
- **What runs.** Previews shows a running web product. Browser opens an address in the desktop app. The owner also wants to see products without a web build.
- **How the code is built.** The codebase map is a page here, named Architecture. The owner chose the name Architecture over Map.

Built on 2026-11-23, in the website and the mock server only: the three groups, the contract `preview.proto`, and the Browser page on a sample product.

What the owner named, and where each stands:

- **A web product.** The runner starts a configured command, such as `pnpm dev`, and the server passes the preview to the website.
- **A phone app built with Expo.** Its web build can be a separate preview with its own command.
- **A game built for the web,** for example with Unity. It is a web product too. A game needs WebGL, a pointer and a keyboard inside the frame, and that is not tried.
- **A product with no web build,** such as a desktop game. This needs the screen share below.

The following questions were raised in November.

- The owner can add or correct a preview in Settings → Previews.
- An import team can start a managed preview after authorization.
- Issue 1618 concerned products that require their own origin. The desktop Browser opens a top-level page.

### Find and start a web product from Previews

On 2026-12-30, the owner decided that Previews should offer a single start button when a project or repository has no saved preview.
The owner approved the page that day.
In all four deployment modes, Start previews shows the first command beneath the button.
When no command is available, Add preview opens the preview settings for this project or repository.

A project first offers the saved previews of its repository.
Commands run in the project lead’s worktree.
A registered site keeps its own machine.
Without a usable saved definition, the runner offers the clickable sample site recorded by the import first.
Web server scripts in the checkout’s Node.js packages follow.
It checks the main checkout for a repository.
Looking runs no scripts and saves nothing.
An offline machine or a runner without discovery support returns no suggestions.

Starting saves the displayed list and starts the first command once.
The first launch checks that the script or sample site still matches the offer.
A later start runs the saved command even if the script changed.
In a fresh checkout, the runner uses the frozen lockfile inside the preview sandbox.
An existing package installation stays untouched.
The owner can edit each definition in Settings → Previews.
An agent still needs the separate permission for previews during an import.

## The Browser page: an address, an element picker, and a message to any lead

On 2026-12-12, the owner chose an embedded browser in the desktop app.
In a project or repository, open Design, then Browser.
Enter the address of a running development server in the address bar.
The site opens as a separate top-level page inside the app.
The page can refuse to run in a frame and still open here.
It has its own temporary browsing session and no access to the Studio desktop bridge.
Closing the view ends the session.
On 2026-12-13, the owner chose tabs, a resizable viewport, and an element picker.
Inspect opens the developer tools for the active development page.
Drag a handle or enter the viewport dimensions to check responsive layouts.
Pick copies a description of one element for the owner to paste into a chat.
Picking an element grants no access to the page.

In every [deployment mode](modes.md), a local address refers to the computer displaying the desktop window.
A server on another machine must be reachable from that computer.
On 2026-12-13, the owner moved Previews beside Browser in the Design row.
Previews runs a configured command in a checkout and displays the product through the managed runner connection.
The website offers Previews without the desktop address bar.
Older links to a specific preview still open it.
In a narrow desktop window, opening the lead conversation keeps the browser visible beside or above the chat.

On 2026-12-13, the owner chose explicit access to one open tab for one agent at a time.
The owner selects Browser in the agent chat and approves the named page in the desktop window.
An external Chrome connection in Settings provides a second source of tabs on the same computer.
Connecting Chrome leaves every agent without access until the owner shares a tab.
The [desktop instructions](../src/client/electron/README.md#inspect-a-development-page-and-share-one-tab) describe the limits.

The [element picker research](research/2026-11-23-element-picker-and-browser.md) records earlier proposals for other surfaces.

- **An element picker.** The owner wants a tool that selects elements of the page. The selection is added by itself to the project lead's message box, or to any other open message box. The owner types the request after it, such as "I want to modify this row", so that an agent knows which element is meant. The owner named Cursor's browser as the model to look at.
- **The picker also works on the Design file.** The picker works while the owner talks to a build lead with the design file or the Browser page open.
- **A message to a build lead from any view.** The prototype showed a lead menu on 2026-11-24. The website now lets the owner switch between the project lead and a team lead beside a view.
- **A command center.** The owner suggested ideas for a command center of a project, a command center of the repository, and more on the Design view. The owner chose grids for the project and repository on 2026-11-24.

The following questions remain for a picker inside a managed website preview.

- A page in a sandboxed frame from another origin cannot be read by the website. This is the rule that keeps a product's page away from the session, in [the earlier security design](https://github.com/qnlbnsl/lgtm-studio/blob/cb44c4bc4f17c8db336dd9eefc7a5efe653de5b0/SECURITY.md). A picker therefore needs a helper inside the product's page. The server can add the helper when it passes the page on, or the product can load a small script in development.
- The helper sends the website only a description of the chosen element: its selector, its text, its size, and the source file when the product's build records one. The website treats that description as untrusted text.
- What an agent receives: a line of text in the message, a picture of the element, or both.

## A full browser inside the website, passed on by the server

The owner's idea of 2026-12-06, recorded as an idea. Nothing is built.

The owner parked issue 1618, a Browser page that opens a plain address, on 2026-12-06 and gave this idea in its place.
The website holds a full browser in which the owner opens a site.
The server passes the browser's traffic on, as a proxy.
The opened site sees its own host, as if the owner had opened it directly.

## Runner display capture and streaming

Agreed on 2026-12-18. Let the runner capture and stream a running application such as a Unity game.
Offer **Take control** in Design → Previews so the owner can test the shared application with the keyboard and mouse.
Keep viewing available after **Release control**.
Prefer native rendering when the selected machine can support it.
Use the [native import proposal](specs/2026-12-18-import-questionnaire.md) for resource limits and fallback behavior.
The earlier options below describe possible implementations.

A Studio runner would start a local screen share, by Virtual Network Computing (VNC) or another way that is not chosen.
The LGTM Studio server passes the share on.
The owner could then watch the project as it runs without sitting at any of the machines.

- **What it is for.** A product that has no web build, such as a game that runs in its own window. Also a look at what an agent sees on a machine.
- **Where it would show.** As one more kind of preview on the Browser page, so the owner chooses "Website", "Phone app" or "Screen of Workstation" in one place.
- **How it could work.** The runner captures one window or one screen and sends it to the server, and the server passes it to the website. VNC and Web Real-Time Communication (WebRTC) are the two usual ways. The owner also named a direct connection between the two machines, which WebRTC allows, with the server only setting it up.

The owner added on 2026-11-23, as an idea for later:

- **One program's window, not only a screen.** A person who builds a Unity game or a Windows program launches it, and the runner captures that window and sends it on. The runner captures the program's window when it is launched and forwards it to the remote session.
- **The codec follows the machine.** The runner relays a stream in AV1, VP9, H.264 or H.265, whichever the machine can encode in hardware. Without hardware encoding, the page warns that the picture will be poor. So the runner picks a codec that the machine can encode in hardware, and the page says so when there is none.
- **What it opens.** People who build games or desktop programs could build them in LGTM Studio and watch them run.

Questions that must be answered before it is built, because a screen share shows more than a product does:

- Whether the share is one window, or the whole screen. A whole screen shows passwords, mail and other projects.
- Whether the share is off until the owner turns it on for one machine, and how the machine shows that it is being watched.
- How the stream is kept from anyone without a session. `SECURITY.md` requires a session for every request, and a frame's address with its own key is an exception made for a page with no data.

## Versions of a workflow, kept beside its file

State: Built with server history. The owner decided on versions on 2026-11-23.
The prototype showed the version number, history, restore and stale-save refusal on 2026-11-24.
As of 2026-12-24, the server keeps every version of a workflow or agent profile.
A global save is approved by the owner who saves it.
A repository definition needs a committed file and owner approval.
The history folders and `.gitignore` below were the original proposal.

This settles issues 728 and 729.

### What the owner decided on 2026-11-23

A workflow change writes no event and no receipt, so the event log is not filled with them.
The owner said that a person who makes their own workflows keeps their own backups.
The shipped workflow is read-only. A person clones it and changes the clone.
The owner wants versions: each save is a version, kept with the workflow, so that a person can go back.
The history of a workflow inside a repository's `.lgtm` folder is ignored by Git.
LGTM Studio provides a default `.gitignore` file inside the `.lgtm` folder for that.

### How it could work

- Each workflow file carries a version number, and every save adds one.
- On a save, the version being replaced is copied to a history folder beside the file, such as `my-loop.history/6.json`.
- Whole copies are kept, not differences, because a workflow file is small and a whole copy can be opened and read.
- The engine keeps the last 20 versions of a workflow and removes the oldest.
- Restoring an older version is an ordinary save: version 4 becomes the new version 8.
- A save names the version it edited. If the file has a newer version, the save is refused and the editor says that the workflow changed. This is the revision check of issue 729.
- When the engine first writes into a repository's `.lgtm` folder, it writes `.lgtm/.gitignore` with a line that ignores the history folders, unless that file exists.

### Questions from the original file history proposal

- The number of versions kept. Twenty is a proposal.
- Whether the engine adds its lines to an existing `.lgtm/.gitignore`, or leaves a file that a person wrote alone.
- What else the default `.gitignore` of the `.lgtm` folder ignores.
- The history does not say who made a change. That matters only if LGTM Studio gets more than one user.

## A new machine gets the harnesses and the sign-ins the server already knows

The owner described this on 2026-11-24, after the first-run step "Harnesses" was drawn.
The server now keeps sign-ins and the runner reports installed harnesses.
The following proposal went further by installing every harness on a newly joined machine.

- A harness that the owner installs is installed on the first runner.
- The server keeps a note of every installed harness and of the credentials for each sign-in.
- When the owner installs a runner on another machine, that runner reads the server's note.
- The new runner installs every harness the first runner had, or that the server has a note of and credentials for.
- The new runner signs in to each of them, so the owner does not sign in again on each machine.

### Undecided

- Credentials use the server's secret store. A dedicated deployment uses OpenBao and a local server uses protected local storage.
- Whether a harness allows one sign-in on several machines. A subscription may limit it, and a sign-in may be tied to one machine.
- What the owner sees while a new machine installs and signs in, and what happens when one harness fails.
- Whether the owner may leave a harness out on one machine.
- `SECURITY.md` has not been read against copying a sign-in from one machine to another.

## A regular pass that reconciles the memories of agents

The owner raised this on 2026-11-25, while the design of the Go rewrite was reviewed.

- The server holds one pool of memory files for all agents.
- When two agents write the same memory, both writes stand.
- A pass, perhaps once a week, goes over the memories.
- It merges memories that say the same thing, settles those that disagree, and removes those that have gone stale.

### Undecided

- Who runs the pass: an agent of a kind of its own, or the server.
- Whether the owner sees and approves what the pass changes.
- How a memory is judged stale.
- The owner named Hermes as a project to look at for this. What it does has not been read.

## A check that the frozen contract did not change by accident

Found on 2026-11-26, while the contract of the Go rewrite was planned.

The sprint 0 plan called for freezing the contract while two teams built against it.
The contract check could run `buf breaking` against the commit that merged sprint 0, and fail on a change that breaks a reader.
It is not part of sprint 0, because adding `go_package` to the existing files itself counts as a breaking change under the strictest rule set.

## Replacing the server's credential for the vault

Found on 2026-11-26, in the review of the plan for the vault.

Wave 1 gives the server one credential for OpenBao at the first start, and nothing replaces it.
A later wave could replace it on a schedule or on request, with a role for an operator that cannot read the stored secrets.

## The automatic-review permission mode in the Go rewrite

Recorded on 2026-11-26, when the owner asked whether the rewrite supports the automatic permission mode.

The retired TypeScript engine used five levels, including `auto` for automatic review.
The Go server and runner now support Automatic review.
The contract in `src/contracts/proto/lgtm/v1/agents.proto` defines the levels.
The runner maps them to the harness and the website offers the supported choices.
Settings → Defaults sets separate levels for new leads and workers.

## Cancel the first goal before the agent has started

Found on 2026-11-28, in the review of the plan for the Agents part of sprint 5.

Sprint 5 lets a person cancel a reply while the agent works on it.
A lead that is still starting has no reply yet, so its first goal cannot be cancelled. The person can stop the agent instead.
A later sprint could let a person withdraw the first goal while the start is still on its way.
This needs a decision of the owner on what the lead shows afterwards.

## Import skills and choose the roles that receive them

On 2026-12-12, the owner chose to import skills and organize them in a dedicated chat.
In all [deployment modes](modes.md), open Settings, then Agent files and Skills to reach the global collection.
A repository or project can keep its own collection.
Choose a folder of skills or a single SKILL.md file.
The preview lists the packages, their supporting files and any conflicts.
Only the selected packages are uploaded.
Check the program flag in the editor for files that should be executable.

Each level holds up to 16 skills.
A package holds one instruction file of up to 96 kibibytes and up to 32 supporting files of up to 64 kibibytes each.
The whole package must fit in 256 kibibytes.
The combined files for a start must fit in one mebibyte.
A plugin that depends on files outside its skill folder needs those dependencies separately.

Choose all roles or a set of roles when saving a skill.
The server combines the levels before applying role restrictions to each new start.
A more specific version of a skill shadows the earlier version even for a role excluded from the new version.
Claude Code, Codex and Antigravity currently read managed skill files.
A project side chat receives only skills saved for all roles.
The server can restart agents whose setup changed.

Open Skills chat to discuss a collection with an agent in a separate scratch session.
Each level has its own chat history.
A new chat can include a preview of the selected names, roles, file counts and the first 512 characters of each instruction file.
The person reviews what to send.
The chat can suggest groupings and assignments.
The person applies the changes in Agent files.
Direct installation from a plugin registry remains a separate idea.

## One catalog for every screen text

Raised by the owner on 2026-11-29.

When the owner raised this, website texts stood inside the screen files beside the layout.
A catalog holds every text in one file, each under a stable key, and a screen names the key.
A second language is then a second file with the same keys.
The catalog also gives one place to read and approve every text, and one file for the check that a text gives no instruction.
A text with a number in it, such as a count of tool calls, needs a singular and a plural form in the catalog.
A sentence that the server sends needs a code in the contract, so that the website picks the text and the server does not write it.
The first step is the English catalog alone, with every screen reading from it and no visible change.
A language switch and a second language follow only when the owner asks for them.
This was scheduled after sprint 5 because it touched every screen file.

The first step was done on 2026-11-29.
The script `scripts/texts-extract.mjs` moved 3,067 texts from 44 files into `src/client/ui/src/texts/en.json`, and the screens read them through `t()` in `src/client/ui/src/texts/index.ts`.
The type check and browser suite passed at the time without changing a test.
A second run of the script after later work moves the new texts and keeps every existing key.
The strings that the script does not move by itself are issue 1813.

## A sprint of penetration testing

Decided by the owner on 2026-11-29.

The product gets one sprint of full penetration testing before anything ships.
Workers on the Daybreak model do the testing, with the security skills of the owner.
The orchestrator starts the workers and collects their reports, and it does not read those skills.
A finding becomes an issue that says what must hold and where, as on the security list.
The deferred entries of the security list are worked in the same sprint.
The owner decided on 2026-11-29 that it runs once, after sprint 10 and before anything ships.

## Labels on files

Proposed by the owner on 2026-11-29. Personal and Scratch labels are built.

A person can put a label on a file or a folder of a repository.
A label changes what an agent may do with the file and how long the file lives.
Two labels are named so far.

**Personal.** An agent cannot read a file with this label by itself.
The agent asks through a tool of the Model Context Protocol (MCP), the person sees the request on the website, and the agent gets the content only after the person approves.
A file is readable without a request only when the person named it in a message.

**Scratch.** A file with this label never goes into Git.
The runner archives a Scratch file seven days after its last change and deletes the archived file after 30 days.
The owner can restore an archived file from Files when the destination is free.

The original design questions were as follows.
- The label must hold against every way an agent reads a file, including a shell command. A rule in the instructions of the agent is not enough; the runner must refuse the read in its own guard or sandbox, for every harness.
- The request to read is one more kind of permission request, so this builds on sprint 7.
- Where the labels are stored: on the server per repository, so that every machine and every clone gets the same labels.
- What a label means for a file that is already committed, and for a copy the agent made before the label was set.
- Where archived scratch files go, and whether the person can bring one back.
- Whether a person can define further labels.

The server stores labels per repository. Files and Git use them across checkouts.

## A test runner that the product owns

The owner raised this on 2026-11-29, after the tests of this rewrite and of another project of the owner had grown to hours for each change.

In the original problem, agents chose the commands, concurrency and time limits themselves.
The server now assigns tests to compatible runners and records durations and budget failures.
The owner manages definitions and budgets in Tests.

The idea is that LGTM Studio owns how tests run, and an agent only writes them.

**A test runner.** Testing is a runner role. A machine can be approved for agents, tests or both.
A test runner prepares the test environment, runs its assigned parts and reports the results to the server.

The owner made the purpose precise on 2026-11-29: the server manages a pool of these test runners across machines.
- The server spreads one test run over every joined machine, so the load does not sit on the machine where the agents work.
- Each test runner reports what it is: its operating system, its processor type, its processors and memory, and the tools it has.
- A test names what it needs, and the server assigns it to a runner that fits. A test for macOS goes to a runner on macOS by itself, and no agent chooses the machine.
- When no joined runner fits a test, the run says so by name; the test is not skipped silently.

On 2026-12-06, the owner decided to set up a second Linux machine for paired checks and the browser suite after sign-in (issue 2066).
The repository's `scripts/remote.sh` can synchronize the checkout and run checks on another machine.

The original proposal for one test machine called for the following behavior.
- It runs tests side by side by default, as many at a time as the machine has processors.
- It gives each run a database in memory that never flushes to disk.
- It measures every test and reports the slowest ones with their time.
- It holds a time budget for a suite and for a single test. A run over the budget is reported as a failure of the budget, with the tests that caused it.
- It runs only the tests that a change can affect when it can tell, and the whole suite on request.

**What the build loop does with it.**
- A builder and a reviewer call the test runner and cannot replace it with a command of their own.
- The time of the suite is recorded after every build beside the verdict, and the website shows it and its trend.
- A test that waits on a real time limit of the product, or that cannot run beside other tests, is a finding of the review.
- The website tells waiting on tests apart from work by an agent, so that a person sees at once that a team is only waiting.

**A desktop client** was named in the same thought. The desktop now lives in `src/client/electron/`.

The design originally needed to settle the following questions.
- Whether the test runner is its own program or a role of the existing runner. A role is less to install; its own program can run on a machine that holds no sign-in of a harness, which fits a machine joined only for testing.
- How the code under test reaches a runner on another machine: the exact commit, and the uncommitted changes of a builder that wants a check before it commits.
- How the server cuts a suite into parts for several runners, and how it uses the measured times of earlier runs to make the parts even.
- What a runner may reach. A machine that only tests needs no sign-in of a harness and no access to other repositories.
- How a repository tells the test runner what its tests are: a small file in the repository that names the commands, the budget and what a test may use.
- How premade settings for common stacks (Go, Node with Playwright, Python) ship, so that a new repository starts fast without an agent deciding anything.
- How the budget is set and who may raise it. The owner sets it; an agent may not.

Since 2026-11-29, `scripts/go-test-pool.sh` has provided a separate way to run this repository's Go tests in parallel.
It runs each top-level test of a selected package in its own process.
The product's test service is in `src/server/internal/testruns/` and `src/runner/internal/testrun/`.

## Guardrail files and harness settings

Added by the owner on 2026-12-01, for the work after the move.
State: Built. See [Guardrail files and harness settings](specs/2026-12-02-guardrail-files-design.md).

LGTM Studio manages, from the website, the files and settings that steer each harness:

- **The guardrail files**, such as `CLAUDE.md` and `AGENTS.md`, which tell an agent the rules of a repository.
- **The settings of each harness**, such as Claude Code's settings and Codex's configuration: models, permissions, tool servers, hooks and skills.

The server combines three levels in order.

- **Global** supplies the defaults.
- **Repository** adds to or replaces the global settings for one repository.
- **Project** adds to or replaces the inherited settings for one project.

The runner receives the combined settings at the next start.
The owner can ask Studio to restart changed agents when they are idle.
Setup in the agent thread shows what the agent received and what changed since then.
Supported documents and settings depend on the harness.

## Filters and open panels in the address

Recorded on 2026-12-02 from issue 1595, fault 7.
A list's filter, an open phase of Status and the terminal panel are not part of a page's address.
A link therefore cannot open a page with a filter set, a phase open or the terminal shown.
The design must settle which of these belong in the address, and whether a change of one adds an entry to the browser's history or replaces the current one.

## Later items of the stage 2 designs, parts 9 to 12

Recorded on 2026-12-02 from the owner's answers to the stage 2 designs.
Each item was agreed for later at the time.

- **A full editor in Files** (agreed for later, part 9): replace the small CodeMirror editor of Files with a full editor built on Monaco.
- **More of the Actions tab** (partly built, part 9). The request covered pages of runs, stop and rerun, turning an action off and a run summary (issue 1615). The page now offers stop and retry and shows run details.
- **Secrets and services of a run** (agreed for later, part 9): secrets of a run other than `GITHUB_TOKEN`, kept in OpenBao, and jobs that need containers or services.
- **More notification carriers** (partly built, part 9). Email is available alongside ntfy.
- **A breakdown of an agent's context on Usage** (agreed for later, part 10): show how an agent's context was used, which the owner prefers to a size figure of the guardrail text.
- **A source sent as a difference** (agreed for later, part 11): send a check's source as the difference from a tree that the server already holds.
- **A comment beside a test that names its needs** (agreed for later, part 11): mark a single test as needing macOS or a tool, like `runs-on` of GitHub Actions, so that it runs on a fitting machine.
- **A speed factor for each machine** (agreed for later, part 11): learn each machine's speed from the same tests on different machines, and use it in the plan of a run.
- **Tests that fail at random** (agreed for later, part 11): find such tests from the history of their outcomes.
- **A proxy for the harness's sign-in** (agreed for later, part 12): hold the sign-in outside the sandbox, so that an agent's commands never see it.
- **A filter of system calls** (agreed for later, part 12): filter the system calls inside an agent's sandbox.
- **A deny of the keychain on macOS** (agreed for later, part 12): deny the keychain's services in the macOS sandbox profile.

## Later items of the bot identity design

Recorded on 2026-12-03 from the owner's answers to `docs/specs/2026-12-03-bot-identity-design.md`.

- **Unlocking the owner's GPG key from the website** (agreed for later): the owner types the passphrase of the GNU Privacy Guard (GPG) key on the website, and the runner unlocks the key on the machine. Agents otherwise hang on a passphrase prompt in a terminal or a pinentry window, and the design makes such a signature fail instead.
- **Other forges as providers** (agreed for later): forges other than GitHub, such as GitLab, Forgejo and Bitbucket, become providers of pushes and pull requests. A document says how the community adds a provider through a pull request.
- **A public GitHub App for a managed service** (idea of the owner): a public App that anyone can install, offered as a paid managed service. Until then, every App is private and belongs to one account.
- **A personal token beside the App** (idea of the owner, 2026-12-03): use a personal token for a scope that the App cannot have, while the App stays the main way that the server uses GitHub.

## A terminal interface of LGTM Studio

Recorded on 2026-12-03 as an idea of the owner, far down the road, after LGTM Studio works.

- **A terminal interface that replaces Herdr** (idea of the owner): LGTM Studio gets its own terminal user interface (TUI), built on the server's contract and friendly to the mouse and to programmers. Herdr is then removed completely. A terminal cannot show pictures, so pictures and other rich content stay on the website.

## Verification that the server holds, learned from the 100x engineer skill

Recorded on 2026-12-08 at the owner's request, after a review of the open-source 100x engineer skill.
These were proposals on 2026-12-08.
The [later testing design](specs/2026-12-11-scoped-tests-and-held-gates-design.md) records the decisions of 2026-12-11 and the server checks present on 2026-12-12.
The research note [docs/research/2026-12-08-100x-verification-lessons.md](research/2026-12-08-100x-verification-lessons.md) gives the evidence, the loopholes found in 100x, and what not to copy.
The common thread is that 100x checks these rules over files the agent can write, and LGTM Studio's server can hold them where no agent can write.
Issues 2126, 2127 and 2128 track verification of the repairs from that review.

- **Mutation testing that the server runs** (idea): the server plants one small edit at a time in a copy of the commit, from its own fixed list of edits, with a fixed seed and a cap, and reruns the task's tests. It reports a score and every edit the tests did not notice. A gate requires a minimum score, and each unnoticed edit goes to the reviewer as a finding. This replaces the lead's step of breaking risky tests on a temporary branch. The agent never supplies the edits. It belongs in the Actions of part 9, and it needs an edit list for Go and one for TypeScript.
- **A ledger of properties tied to end-result statements** (idea): each statement that carries logic gets one or more properties, each a sentence that can be false, with the files it covers and the command that checks it. The server computes a hash of the covered files at each checked commit. A change to a covered file makes the property stale, and a stale property blocks `review_closed`. The proof that a property's check can fail comes from the server's own mutation run.
- **Approval for every change to a property** (idea): syncing a stale property, changing its promise, retiring it and waiving code are events in the server's log. Each needs a reviewer of another vendor to approve the note against the diff. In 100x a false sync note brought a property back to "holds" with a bug in the code.
- **A gate for changed code that no rule covers** (idea): on the move from 4 Build to 5 Verify, changed files that hold branches or comparisons need a property or an approved waiver. A waiver over a whole folder is refused.
- **Answers to review findings that the server checks** (idea): every finding gets a decision; a finding with no severity counts as a blocker; a blocker cannot be deferred; a rejection needs a longer reason than an acceptance. A cited commit must exist and touch the finding's file, a cited path must exist, and a cited command is rerun. When a builder rejects more than half of a round's findings, a second agent rereads the rejections.
- **Rules for the review loop** (idea): a series stops as stalled after three ship tests in a row that are no better than the best so far; only the line in the verdict section counts as the answer; the reviewer writes first findings within a third of its time; the brief carries the builder's earlier answers with the instruction to check them; a round with no findings needs a recheck under another lens before it counts as clean.
- **The model that ran, recorded beside the model asked for** (idea): the server records the model and effort that the harness reports for each reviewer, and a mismatch voids that review round. Two names that differ only in an effort word are different choices.
- **Blind comparisons for the evaluation rounds** (idea): when "Evaluation rounds that update the model ledger" is designed, it uses the 100x bake-off rules: one model and one time limit for both arms, each pair judged twice with the sides swapped, a pick that follows the position counted as a tie, a planted control pair and an identical pair for each judge, and no verdict below six decisive pairs and a two-sided sign test under 0.05.

## Judging a repository's instructions file

Agreed on 2026-12-08, for later.
Studio will offer a way to judge whether a repository's instructions file is good.
The owner will build the evaluation outside this repository first.
The owner plans to bring engineering skills such as this evaluation into Studio as workflows later.
There is no design yet.

## Default repository workspace

On 2026-12-10, the owner chose `~/studio-test` as the default workspace for new checkouts.
In single-node mode, the local runner creates this folder in the local user's home.
In multi-node mode, each runner uses its own home folder.

## Server releases and explicit chat choices

On 2026-12-11, the owner chose the enrolled server as the authority for Studio runner updates.
The packaged desktop starts its bundled runner in Personal mode.
The development desktop can start the Compose stack with its local runner.
An installed runner in either multi node mode or in single node remote mode receives an update instruction when it connects to its server.
The instruction names the exact platform binary in that server release.
Each Studio release includes a snapshot of the Agent Client Protocol registry.

In every mode, an owner who explicitly selects a verified registry account for a new project or repository chat may use the harness's default model for that chat.
A lead that started this way keeps the account that the owner picked, until that account is removed.
When the owner picked only the harness, the server uses any account of the harness that works, at the start and at every Resume.
The server checks the selected account on the machine that will run the chat.
The server still applies its role policy when assigning work automatically.

## Continuing a Studio chat on another runner

On 2026-12-11, the owner asked how settings and conversations could follow an agent between runners.
The proposed settings change lets the server identify the revision of the managed settings that each start receives.
A single-node installation can verify delivery to its local runner.
A multi-node installation can compare the revision applied on each selected runner.

The server already keeps the visible conversation.
The proposed handoff stops the source agent at a turn boundary and records the last completed turn.
The destination checks its checkout and selected account before it accepts the handoff.
A harness that can import its session can resume it on the destination.
Another harness can start a new session with the server's conversation history, with that choice visible to the owner.
A failed handoff must leave the history intact and allow the source to resume.
A test should ask the destination for a value from a previous turn without repeating it in the new message.

### Restore a native conversation from a server backup

On 2026-12-11 the owner chose to keep the live Studio transcript and periodically back up the harness session.
Each connected runner checks for changed Claude and Codex session files every five minutes.
The server stores the encrypted session separately from the transcript.
In single-node mode, the owner can recover a saved conversation into a new project on the same machine.
In multi-node mode, the owner can select another runner with the same repository and verified account.
Recovery opens a new checkout and leaves the source project in place.
Uncommitted files belong to the source checkout.

### Open a repository conversation after setup

On 2026-12-12, Studio added a shortcut to the repository conversation on the last setup screen.
The owner chooses a repository when several are available.
Home shows up to three recent repositories.
Opening the conversation leaves the decision to start an agent with the owner.

### Size each runner’s agent limit from its memory

On 2026-12-12, the owner chose two agent slots per complete 256 mebibytes of memory after reserving one block.
The runner advertises at least one slot and at most 8,192 slots.
It uses four slots if the system cannot report its memory.
A machine with 16 gibibytes of memory advertises 126 slots by default.
In single-node mode, the local runner supplies the limit.
In multi-node mode, each runner reports its own limit.
The runner keeps this operational ceiling.
Since 2026-12-31, the owner sets a resource level on the server.

### Read tables and code in a chat

On 2026-12-12, the owner asked to read formatted replies in the conversation.
In both single-node and multi-node modes, the website formats Markdown as the agent writes.
Wide tables and code blocks scroll inside the message.
The reader can still see the rest of the chat at its usual width.

## Chat scopes and project titles

On 2026-12-12, the owner chose [overall, repository and project chats](specs/2026-12-06-chats-and-projects-design.md).
The overall chat opens from a floating button and keeps its own history.
A repository chat can become the lead conversation of a project.
Chats and projects should have short, editable titles that preserve the original goals.

## Standalone desktop and dedicated server downloads

On 2026-12-12, the owner chose [a local desktop and a separate Compose distribution](specs/2026-12-12-desktop-and-server.md).
A desktop should start with SQLite and protected local secrets.
The owner can attach runners without changing storage.
A manual release workflow should publish desktop and server downloads from one revision.
The [deliverables](specs/2026-12-12-self-hosted-deliverables.md) distinguish future work from the current development stack.

## Keep work running when the desktop window closes

On 2026-12-12, the owner chose the [server module as the local background service](specs/2026-12-12-desktop-and-server.md#what-keeps-running-after-the-window-closes).
The local runner also stays active after the last window closes.
A runner-only machine runs no local server.
The macOS menu bar and Windows notification area show a single icon named `lgtm-studio` in single-node mode.
In multi-node mode the icon identifies the server, runner or both.
Explicitly quitting handles active work before stopping the local services.

## Identify the server's storage and restore setup without credentials

On 2026-12-12, the owner chose to keep recovery credentials bound to the server computer.
The About screen reports the storage in use by the connected server.
A [local server](../src/server/local-runtime.md) uses SQLite and local secret storage even with several runners.
A dedicated server uses PostgreSQL and OpenBao.
A [portable setup file](../src/server/internal/settings/portable.go) can help the owner rebuild a workspace.
It carries a checklist of harnesses and repositories.
Restoring the checklist grants no access to an account or repository.
The owner still signs in and links each checkout.
The checklist is separate from the server's automatic conversation backups.

## Install the tools that a checkout requires

The owner requested automatic tool installation on 2026-12-13 after four local versions of Node failed to meet a checkout’s requirement.
On 2026-12-14, Studio adopted the [runner tool installer](specs/2026-12-13-toolsets-design.md) in all four deployment modes.
The runner looks for an existing compatible installation before it downloads a missing tool.
It keeps a verified copy in its own state directory and leaves the person’s version managers alone.
Set `LGTM_RUNNER_INSTALL_TOOLS=0` on a runner to disable downloads.
Issues 2286 and 2287 cover slow installations and the selection of test machines.

## Choose the lead and a first message when a repository is added

The owner requested this on 2026-12-13.
The request called for choosing a lead and editing a prepared message asking it to survey the repository.
As of 2026-12-20, the repository agent starts when the owner sends the first message.
The separate Start importing panel lets the owner choose the import lead.

## Repository imports and chat starts

On 2026-12-14, the owner chose automatic import of the root `AGENTS.md` in every deployment mode.
Each start reads the current instructions and expands local imports once.
File size, encoding and checkout boundaries still apply.
Repository hooks and settings keep their own permissions.
A standalone `CLAUDE.md` still needs approval in the repository settings.

Setup queues repository clones on the selected machine.
The repository page keeps the chat composer separate from Start importing.
An owner follow-up replaces the initial request when a repository conversation needs a new session.

## Review a new model from Home

On 2026-12-15, the owner chose to review new models before giving them work on a team.
The same review applies to local and connected installations.
A manual chat can use a model that a signed-in harness offers through the Agent Client Protocol.
The picker sends the identifier that the harness supplied.

Open “Needs attention” on Home to review a new model.
Use “Discuss in chat” to describe the work to a signed-in Claude or Codex assistant.
The read-only conversation stays in the global chat history.
“Use suggestion” fills out a checklist that you can edit.
You can also choose the jobs yourself.
Enter the provider if the harness did not report it.
“Save capabilities” approves those jobs across repositories on this server.
Assign the model to a role in “Models”.
Use “Team models” there to change or remove access.

## Import a repository before planning work

On 2026-12-15, the owner chose a repository import as the editable first message.
The original template asked for a survey and a proposal for the remaining deliverables.
On 2026-12-20 the owner separated that work from repository chat.
Studio checks for saved setup on the machine that holds the checkout.
The owner can start an import directly for a clone or an existing folder.
The Import lead works in a separate project.
The owner selects products and extras as discovery proceeds.
Drawing and checking the interface are implemented and still undergoing their first real trial.
An owner can start unrelated projects during a survey.
The owner starts the import from the repository page.
The owner can review the summary, design file and sample screens under Repository setup in Settings.
The owner can commit this selection as `.lgtm/studio.json`.
The commit includes a format version and the source revision.
Review the summary for secrets before committing.
The file does not transfer sign-ins, conversations, task history or the database.
A push can publish only that single new file on top of the current upstream tip.
An owner who wants to keep the commit local can finish without pushing.
On another machine, pull the same branch and select “Use saved setup” to restore it.
Studio resolves the selected assets in the new checkout.
This works in Personal mode and on a connected server.

## The original built-in Architecture viewer

The [dedicated Architecture agent](specs/2026-12-15-architecture-agent.md) supersedes this first design.

On 2026-12-15, the owner chose a built-in Architecture view.
Open Design and select Architecture.
The runner that holds the checkout groups tracked source files and estimates dependencies from imports.
Select a component to see example files, dependencies and the components that use it.
Refresh to see local changes.
The scan is bounded and indicates partial results.
It does not execute the application or load a generated page.
Use “Ask in a new chat” to discuss a component in a separate conversation.
The same controls apply on the desktop and when connected to a server.
A remote checkout needs its runner online for a fresh scan.

## The Architecture page with its dedicated agent, built on 2026-12-15

The page follows [the specification of the dedicated Architecture agent](specs/2026-12-15-architecture-agent.md).
Opening Architecture follows saved state. The owner presses Start for a manual analysis.
An import can start its own Architecture job during discovery.
The start panel says what the analysis reads, how long the scan should take and how many tokens the agent may spend.
The person chooses the runner, the account and whether the agent reviews the boundaries.

- **The scan.** The runner that holds the checkout reads only tracked files that are not private, and it runs no code of the repository. It reads Go, Protocol Buffers, SQL, TypeScript, JavaScript and Python closely, and several other languages lightly. The December 15 scan of about 6,500 files took about six seconds.
- **The graph.** The server builds a versioned graph for each repository and revision. Connections that the scan observed stay apart from connections that the agent or the person stated. Each observed connection names its path and line. The coverage lists what the scan could not map.
- **The agent.** The dedicated agent is a read-only conversation of its own with tools that only read the graph and bounded source lines. It submits the nested boundaries, a tour and flows. When it cannot start or submits nothing, the boundaries follow the folders, and the page says so.
- **The board.** Cards, links, pan, zoom, fit, search, filters, keyboard movement, breadcrumbs, details and focus work on the desktop and on a phone. A question opens the dedicated conversation, and its answer is highlighted on the smallest board that holds it.
- **Freshness and history.** A saved graph stays readable while its runner is offline. When the checkout changes, the page names the changed files, and Refresh reads only those again. Corrections of the person survive a refresh.
- **Exports.** The page offers a Markdown summary, a compact JSON document with schema version 2 and an offline page. The compact document omits file content.

Personal and Connect behave the same way.
In Connect, the server holds the graphs and the conversation, and the runner of the checkout must be online for a scan or a refresh.
An older runner is told to update instead of scanning, and it refuses the agent, so the job ends with boundaries that follow the folders.

## Personal setup and repository work on 2026-12-15

- **One agent directory** (agreed). Search installed and available agents together. Sort by name, readiness, local usage, or the change in local usage over the last two weeks. The popularity figures describe this server's sessions.
- **Lead and test writer choices** (agreed). Leads have one order, independent of complexity. The owner can pair a builder model and effort with an independent test writer from the saved order.
- **Repository selection** (agreed). Show the GitHub identity and the installation's repository access separately. Keep the selection visible while a search runs or the owner switches tabs.
- **Adjustable command centers** (agreed). The owner can resize each widget from the edges or with the keyboard. A tall widget can sit beside several smaller widgets. Save each layout on its server.
- **Pull request reviews** (agreed). Show open GitHub pull requests in the repository command center. Start an isolated review of the selected changes. Let the owner read the coverage limits, edit a draft, and confirm a comment or approval before publishing.
- **Import by agreement** (agreed). A background scan informs the first editable message. The owner decides whether to [start an import project](specs/2026-12-15-import-handoff.md). The import has requirements and a sequence of assignments.
- **A separate Architecture agent** (agreed). [Architecture opens on demand](specs/2026-12-15-architecture-agent.md). The first version ships inside Studio. A future component plugin could contribute a tab at a designated location.
- **Browser access for leads** (agreed). A lead can open a page in the desktop browser and bring its tab forward. The owner can remember read access for a site. Interaction needs separate approval. A verified development server can supply a read-only preview in Connect.

Personal uses the local Studio session and server.
Connect keeps settings, decisions, projects, and conversations on the selected server.
The Electron app owns the browser tabs in either mode.

## Sign-in feedback on 2026-12-16

- **Paste feedback** (requested). Hide the extra paste confirmation when Claude Code already displays the pasted input. Keep masked feedback when a terminal hides the input.
- **Account usage** (under discussion). Show current limits and reset times beside sign-in status in Harnesses. Keep detailed usage history available within the page.

## Importing a backend repository on 2026-12-16

In Personal and Connect, the import agent checks whether the repository has a user interface.
If the interface is missing or unclear, the agent asks whether the owner wants design work.
The owner can also say “No UI” in the first message.
The agent then skips design files, screens, browser work and mockups.
A separate question starts the import project if any setup remains.

## Context management in Models on 2026-12-16

The owner can set an automatic compaction target in Models for the whole service, a repository or a project.
The nearest scope with a matching rule wins.
Within a scope, the exact model takes precedence over the general threshold.
Selecting “Use harness settings” stops Studio from inserting a threshold at that scope.
Resetting context restores inheritance and keeps the model choices.

In Personal and Connect, the server sends the resolved settings with each new agent start.
Claude Code and Codex receive a default target of 400,000 tokens unless the managed harness document already supplies one.
Studio leaves each model's native context window intact.
Other harnesses control their own compaction.
In Personal and Connect, the chat header shows the latest context usage even when the message box is hidden.
The percentage uses the smaller of the reported window and the launch target.
Wide headers also show the token counts.
Open the meter to see the model window, its actual percentage in use, the remaining tokens and the source of the target.
A dash means the harness has yet to supply a reading.
An idle agent with a supported harness can compact from this menu.
The harness can compact earlier to reserve space for its response.

## Acceptance and assignment labels on 16 December 2026

In Personal and Connect, the project Command Center shows an Acceptance section.
The board links to the checks on each sprint and task.
An import deliverable keeps its checks even when it has no child tasks.
Expand a check to see the expected outcome, reviewer, submission and evidence.
Studio also records what backs each verdict, as [the evidence of a review check](#evidence-of-a-review-check-on-30-december-2026) describes.
The team list shows a short assignment label on a single line.

During Define, the lead writes each check on its own line starting with a dash and a space.
The same convention applies to a task's completion conditions.
A paragraph without a list counts as one check.
An independent reviewer supplies a result for each assigned check.
The server rejects missing, repeated or obsolete check identifiers.
A review assignment ends when it supplies a valid verdict.
A request for changes keeps the original work open.

An import can name a test suite with `[suite:go]`, a design path with `[design:design/app.fig]`, a minimum inventory with `[screens:37]` or a required screen with `[screen:settings]`.
Put one target at the beginning of each applicable check.
Studio compares these targets with its stored records.
A diagnostic assignment can report a test failure if the suite actually ran.
The reviewer still checks the quality of the result and the agreed exclusions.
Older records without evidence and workflows with review disabled do not earn a verified result.

## Evidence of a review check on 30 December 2026

This works in the same way in Personal and Connect.
Studio saves what backs a verdict on each check at the moment that the reviewer gives it.
The record holds the reviewer's machine, harness and model, the commit, and the method.
The method is a reading, a test run, a browser preview or a picture.
A later start of the reviewer on another machine or model does not change the record.

A reviewer names a test run or another method in front of the evidence, for example `[test run=<run identifier> result=passed]` or `[preview]`.
Evidence without such a statement counts as a reading.
Studio adds the run and its recorded result when the run belongs to the reviewed work.
The run that admitted a task belongs to it, also when another project of the repository made that run.
`[test result=passed]` without a run stands for the run that admitted the task, when that run passed and the text names no other run.
In every other case without a known run, the check has only the reviewer's own report.
A check that names a suite takes the same form, and it shows the result of that suite.
Methods and unknown runs are no evidence, so an observation of at least 8 bytes must follow them.
This rule applies when a reviewer gives a verdict, and an older verdict keeps its display.
A test run that Studio knows can stand alone.
A statement that gives the run or the result twice counts as plain text.
Studio marks a check of an import when it saw every assigned preview of that check on the same submission.

Studio refuses a statement that contradicts its records.
It refuses another result than the recorded one, a run of another commit than the submission of a task, and a run without the named suite.
The commit in the reviewer's own checkout does not change what was submitted.
The reviewer of a task or a product review can correct the statement in the same turn.
The reviewer of an import gives a corrected verdict on the same submission, and the work of the team stays as it is.
The brief of that next review always has room for the whole inventory and the whole submission.
The last result and the division of work are shortened first.
The lead gets three handoffs for the same kind of refusal of the same check, whichever run the reviewer names.
A detail that is missing or that Studio does not know causes no refusal when an observation follows.
Only the reviewer's own report then supports the check.

The Acceptance view shows the method, the reviewer environment and the test result with a link to the run.
A check without a test run or a confirmed preview has the mark "Agent report only".
A request for changes has a reviewer environment without a method, because one summary covers all its checks.
A preview outside an import is always the reviewer's own report, because Studio keeps no record of what a reviewer opened there.

## Studio chat and Super chat on 17 December 2026

The owner decided that the floating chat should support repository fixes and deployment work.
In Personal mode the local runner runs the session.
In Connect mode the selected runner runs it.
Closing the panel leaves a running session on that machine.

Choose a repository in Workspace to edit its checkout with a managed account.
The repository agent sets the permission limit.
A chat without a repository still starts in a read-only folder.

Choose Super chat to start or resume Codex or Claude Code on the selected machine.
The machine must have the chosen assistant installed.
The assistant uses the machine account's files, tools, sign-in and approval settings.
Any signed-in Studio user with machine terminal access can operate that shell.
Super chat respects the server's Project terminal switch.
A session identifier selects a saved conversation on the machine.
Leaving it empty under Resume opens the assistant's own picker.
Open sessions reconnects to a running process.
Close session and End process stop it.

## Super chat window controls on 17 December 2026

In Personal and Connect, use the top edge, left edge or top left corner to resize Super chat.
The window remembers the size on this device.
Double-click a handle to reset the size.
On a phone the window fills the available screen.
Minimize keeps the terminal attached and replaces the panel with a restore button.

## The repository health check is independent of import

Built on 17 December 2026.
In both personal and server mode, starting or restoring an import checks the committed test settings without executing them.
A new definition appears in Tests for review before use.
Import can finish without approving any test command or finding runners for every platform.
The repository command center shows the latest full base branch run.
Open Tests to request a run, inspect the results or see which machine requirements could not be met.
A health check leaves the repository files alone.

## Project activity, clipboard images and interactive design imports

On 2026-12-17, the owner chose these behaviors for both personal installations and shared servers.

- **Project activity.** The sidebar shows active agents even if the lead is idle.
  The Command center links to their conversations and shows the last output time.
- **Super chat images.** Pasting a screenshot sends it to the machine running the selected shell.
  The shell holds up to 64 images totaling 64 mebibytes, with a limit of 8 mebibytes per image.
  The files leave with the shell.
- **Interactive mockups.** Import teams can build demos of existing components with sample data.
  The current import trial also captures screens from the running application.
  The Components view links a demo to its source and the screens that use it.
  An independent reviewer checks that controls work in the saved pages.
  A repository without a user interface can skip this work.

## Moving the chat window and its launcher

On 2026-12-17, the owner requested movable chat controls in personal and shared installations.
Drag the title bar to move the chat window.
Drag the chat icon or the minimized Super chat button to move the launcher.
The browser remembers the two positions separately.
Focus either control and use the arrow keys to move it or Home to restore its default position.
On phones, the launcher moves and the open chat fills the screen.

## Reviewing interactive mockups on 17 December 2026

A reviewer can open a recorded screen, state or component demo with `read_design_record` and kind `preview`.
The server chooses the checkout and the commit from the saved record.
The browser reports visible text, controls, style information and errors.
A reviewer can supply up to three selectors to click and compare the resulting view with the original.
The browser cannot navigate to an arbitrary site or use an owner's session.
The Compose stack supplies the browser on both a shared server and a local stack.
A standalone server without the browser service reports that the check is unavailable.

## Super chat can identify the current Studio tab

On 2026-12-17, Super chat gained the read-only tool `current_studio_view` for Codex and Claude.
The assistant can use it when the owner refers to the current page.
It reports the Studio tab, subtab, repository and project identifiers and viewport dimensions.
It excludes page contents, browser addresses, query parameters, file names and terminal input.
The monitor button turns sharing off or on and remembers the choice on that device.

The active page can keep sharing while Super chat is minimized.
Hiding the website, disconnecting or giving another page control of the terminal clears the shared view.
If the connection fails, the last view expires after 45 seconds.
The same rules apply to a local machine and a connected server.
To add the tool to an existing conversation, resume it from a new Super chat shell.

## Import teams and independent checks

On 2026-12-18, the owner chose a staged workflow for new repository imports.
Personal installations and connected servers follow the same workflow.
The import lead writes the deliverables in Define, and since 2026-12-26 the saved Extras approve what lies inside them.
Independent teams can start together once their dependencies are complete.

Each team inventories its assets and records how it will divide the work.
Multiple acceptance checks, multiple screens or linked components call for at least two tasks.
A lead working alone records the reason for the independent reviewer.
Workers use the configured model choices and respect available capacity.
Since 2026-12-31, the owner can lower the machine budget for one import in Extras.
The runner reports processor use, memory use and disk pressure where available.
The server queues new starts when resources run short.
It keeps room for review and lets running work finish.
A small installation can run the tasks in sequence.

Studio posts starts, handoffs, blockers and results to the team channel.
Each submitted task gets its own review.
A local repair keeps earlier task evidence available.
The team checks affected paths and shared dependencies during integration.
The independent reviewer compares the integrated result with the inventory and the approved checks.
Studio returns missing screens to the team even if the reviewer accepted the count.

After repeated failures, the owner can authorize one more repair and review in Import deliverables.
Only a change to the agreed result needs an amendment.
Studio verifies the combined records before local delivery.
Publishing remains a separate choice.

## Hand a health finding of Architecture to an agent

Since 2026-12-18, a health finding of Architecture offers "Copy a request to fix", which puts a request that names the items, the files and the lines on the clipboard.
A later step could start a task for an agent of the repository from the same request, without the clipboard.
The task would need the person's consent, because it changes code.
In Personal, the task would run on the local runner.
In Connect, the task would run on the runner that holds the checkout.

## Route forms that neither Studio nor Floorplan reads

On 2026-12-19, the route recognition of the Architecture scan was compared with Floorplan 0.11.0, and these forms are read by neither tool.
Each is an idea for later, outside the parity checklist.
The scan runs on the runner that holds the checkout, so each form would behave the same way in Personal and in Connect.

- **NestJS route modules and versions** (idea, 2026-12-19). Put the prefix of a `RouterModule` registration and the version of a controller with URI (Uniform Resource Identifier) versioning in front of its routes.
- **Grouped Firebase functions** (idea, 2026-12-19). Read functions exported in an object, such as `exports.orders = { create: onCall(...) }`, which Firebase deploys as `orders-create`.
- **Rust routers held in a variable** (idea, 2026-12-19). Follow an Axum router that a variable holds, rather than a function that returns it, through `nest` into the routes that it gives.
- **Serverless handlers in other languages** (idea, 2026-12-19). Place a Serverless Framework route at a handler written in Go, Java or another language without a script extension, which today keeps the route at the configuration.

## The combined view of several repositories beyond parity

On 2026-12-19, the combined view of several repositories gained one search and a way back.
On the same day, the parity work added the deployable parts, the shared libraries, the stores, the external hosts and the packages that the agent of a repository marked as outside services to its overview, and flows and a tour across them.
One difference from Floorplan 0.11.0 remains, and it is an idea for later.
The combined view is composed from saved graphs, so the idea would behave the same way in Personal and in Connect.

- **Databases shared by repositories** (idea, 2026-12-19). Let the scan record the connection target of a store, such as the database that a table lives in, so that the overview can draw one database for each target and join the stores of two repositories when the target is the same.

## Research interface designs through a Studio integration

On 2026-12-19, the owner chose Mobbin as the first provider for user interface research.
The integration should expose one provider interface so that another research service can be added without changing the agent workflow.

In Personal and Connect, the Studio server should proxy the Model Context Protocol (MCP) connection to the chosen provider.
The server should hold the provider credentials in its secret store.
An agent should receive the available research tools and their results.
The provider credentials should stay out of the agent's context, repository, logs and exported settings.
The owner should be able to change providers or disconnect one in Studio.

## The voice call away from the desk

On 2026-12-19, the owner described using a voice call from a phone, from a car, or with headphones while cooking.
The call bar floats above the message box on every screen, and the page follows the lead that speaks.
These ideas would behave the same way in every deployment mode, because the call runs on the device that shows Studio.

- **A phone app for the call** (idea, 2026-12-19). Open Studio on a phone, start a call with a lead and keep working by voice with the screen off.
- **A call that survives a lost screen** (idea, 2026-12-19). Keep a call alive when the phone locks or the browser moves to the background, as a car or a headset needs.

## Share a browser for import preview checks

On 2026-12-19, the owner proposed a Studio-managed browser for import agents.
Use a shared Chromium process with a separate browser context and one tab for each active agent.
A team should be able to check a development preview before it becomes a saved mockup.
Personal and Connect now route these checks through the isolated review service.
The team lead starts a managed preview after the owner authorizes preparation.
Each agent can request a page, up to three clicks and an optional screenshot.
The browser adjusts concurrency to available resources and can release idle tabs under pressure.
Only the independent check of a saved revision contributes to the review record.
The [browser proposal and import findings](research/2026-12-19-import-browser.md) distinguish this implementation from future batch work.

On 2026-12-19, the shared browser gained computed style checks for live and saved pages.
Each check can name one element, up to 16 properties, a light or dark preference and up to four root data attributes.
The import lead can direct teams to verify their own running pages before recording any screens.

- **Check saved previews before scaling up** (idea, 2026-12-19). Studio should [prove a saved page works](specs/2026-12-18-mockup-verification.md#prove-one-saved-page-before-building-the-rest) before teams generate the remaining demos and screens. Reuse the same build across teams and send packaging failures back automatically.

## Workflow approval on the Actions page

On 2026-12-19, the owner chose a new Actions page that lists the workflows beside the open workflow.
The page shows a workflow's file in colour, with Approve, Approve all and Run beside it.
These ideas would behave the same way in every deployment mode, because the server keeps every approval.

- **The import agent approves the imported workflows** (idea, 2026-12-19). The agent that imports a repository should read its workflows and approve them, because the owner trusts the workflows of their own repository. A workflow that errors later goes to an agent that finds the cause.
- **Other continuous integration providers** (idea, 2026-12-19). Studio runs workflows in the GitHub Actions format today. Studio should run the files of other providers, or translate them into that format.
- **Colours for workflow expressions** (idea, 2026-12-19). The file view could give each `${{ }}` expression its own colour. The bundled CodeMirror build does not export the decoration parts that this needs, so the bundle must be rebuilt first.

## A project's command center on Home's grid

On 2026-12-19, the owner chose to rebuild a project's command center on the grid that Home uses.
The website now shows the repository's command center filtered to the project.
The owner can hide, restore, reorder and resize widgets.
A placed add-on keeps its repository scope when the project filter changes.
The browser remembers the shared layout. Home keeps its own dashboards on the server.
The ideas below would behave the same in every deployment mode with a server.

- **Keep the project layout on the server** (idea, 2026-12-19). The layout is kept in the browser today, so a second browser shows the usual layout. The server could keep it beside Home's command centers.
- **A layout for each project** (idea, 2026-12-19). One layout serves every project today. A project with many workers or no workflows might want its own.
- **The repository command center on the same grid** (partly built, proposed 2026-12-19). The project and repository share one grid and widget menu. The proposed Home editing controls remain separate.

## New project as a composer

On 2026-12-19, the owner chose to rebuild the New project dialog as a composer, the way coding agents start a task.
The goal box carries the project lead's harness, model and effort, and the Create project button.
The machine, the repository and the branch to merge into sit on one line above the goal box.
The conversation, the permission, the run mode and the sign-in are chips below the goal box.
The conversation chip offers a fresh conversation, or an earlier project's lead to continue.
Each earlier lead shows its project, that project's goal when the website knows it, its machine, when it was saved, and whether the machine is offline.
The dialog has no Cancel button, because its close button and Escape close it.
The website uses the composer for New project.
The ideas below would behave the same in every deployment mode with a server.

- **The goal of an earlier project from the server** (idea, 2026-12-19). A saved checkpoint names its project, machine and time. The website adds the goal only when it still knows that project, so the checkpoint record could carry the goal itself.
- **The sample dialog as a composer** (idea, 2026-12-19). The separate sample mode was retired on 2026-12-21.

## Team workers keep their place through a repair

The owner decided on 2026-12-20 that an import uses the same worker lifecycle as other projects.
The import wizard presents the workflow's choices.
Each team numbers its active builders, test writers and reviewers separately.
The Agents tab keeps ended sessions under Archived workers.
A stopped worker with an unfinished task stays visible until the task is reassigned or closed.
A task's history opens its worker by identifier even after the number has been reused.

The original builder keeps the work through review.
When the reviewer asks for a repair, Studio tries to return the corrected submission to that reviewer.
Each submission needs a new assignment, current evidence and its own verdict.
Studio starts a fresh reviewer if the earlier session is unavailable or no longer eligible.
Two consecutive requests for changes by the same reviewer also bring in a fresh reviewer.
Unrelated tasks get separate conversations when a number is reused.

Personal and server deployments use the same rules.
The sample website groups its example workers locally and starts no processes.

## The desktop starts only what the choice needs

State: Built with a change to switching installations. The owner agreed to the startup sequence on 2026-12-20.
A first launch without a configured profile or role waits for the person to choose Personal or Connect.
Personal starts the bundled server and runner by default.
Connect opens a running server. Approval enrolls the local runner.
The original proposal stopped the local server when switching to Connect.
As of 2026-12-28, switching the window leaves the other installation's services running.
The app remembers the choice for the next launch.
See [the design](specs/2026-12-20-desktop-startup-sequence.md), which lists the decisions still open and the behavior in each deployment mode.

## Update a harness beside Add account

On 2026-12-22 the owner chose to put Update harness beside Add account on the Harnesses page.
The button is available for a supported harness on a connected machine that runs agents.
On 2026-12-31, the owner chose to update all qualifying machines at once in every deployment mode.
Each machine downloads the bundle and checks the models.
It then restarts agents on the previous version one at a time between tool calls.
Each agent resumes the same conversation.
The owner can retry a machine that errored.
Close hides the window while the update continues.
Done appears when the update ends.
OpenCode keeps its separate setup on each machine.
The runner verifies its pinned bundle and reports the available models again.
An update preserves saved accounts, settings and separate installations.
A newer bundle becomes available through a newer Studio runner.

## Share the window of an application in the live preview

State: **idea** (2026-12-24), not built.
The live preview shows a website that a project serves.
It cannot show the window of a desktop application or of a phone simulator.
A person would open such a window in the same place, with the same rules for sharing and for the end of a preview.
The entries above on Android emulators and Apple simulators describe how the device itself is offered.

## Keep the exact edit of a suggestion

State: **idea** (2026-12-24), not built.
Studio would keep the edit that each version made, with its position and with the removed text.
The page could then follow every suggestion, also with equal texts and with removed text.
A withdrawal could prepare its edit in every case.
Issue 2584 describes the limits of the comparison by text.

## Who may start work and end an import

State: Agreed on 2026-12-25. The server and Import center implement these controls.

In every deployment mode, only read-only explorers and the Architecture agent may start during Define.
The owner approves work before builders can take tasks or agents can change registered assets.
A reviewer needs a review subject.
The owner can use **End import** in the Import center to see the remaining work before confirming.
Only that confirmation lets the lead report a Partial result for the current session.
The Import center shows when Studio is waiting for the report.
A quota refusal cannot restart a lead that the owner stopped or whose import the owner ended.
Studio records a report if the lead is unavailable.
The lead can report Complete once Studio verifies every selected part.

Stopping, archiving or ending the import cancels its own map job and chat.
The map keeps running through a lead restart, a change of mode or a sign-in renewal.
When the runner accepts a resume after a stop, Studio queues the interrupted map again.
Studio keeps a finished map.
Archiving or deleting the last unfinished import allows another import when there is no delivered setup.
Work on earlier branches stays in place.
A declined or blocked publication returns to Delivery with the verified commit.
The owner can retry publication or keep the work on the branch when manual delivery is available.

## Import a repository with many screens, refresh it, and decide after a refusal of previews

State: Implemented on 2026-12-25. As of 2026-12-28, the first real trial of importing a repository and drawing its interface is still in progress.
These rules are the same in Personal and in Connect.

An import can hold up to 512 screens and 1,024 interface components.
An agent records them in parts, and Studio combines the parts into one record.
A part above the limits is refused with its reason, and nothing of it is saved.
An agent declares the states of the interface in one call, and it reads the saved states back in pages of at most 128.
All states of one screen are on the same page.
The reviewer of an assignment gets the whole declared interface, grouped by path, commit and source file.
A long one is read in pages of one version, and the review text names its totals and its digest.
Each route names the agreed screens that it shows.
The delivery and the end of the import compare the agreed screens with the captured routes.
An agreed screen without a captured route stays open, and Studio names it.
Only a route of an application that the agreed inventory names for the screen counts.
Studio refuses a route that names a screen of another application, and it names the expected path.
Each state of an agreed screen in the mockups also needs a captured and checked state of the application.
A state with another name in the application names the agreed state that it shows.
One captured state counts for at most one agreed state of a screen.
A correction of the mockups does not remove an agreed state from this comparison.
An agent can give an agreed state a new name in the mockups, and the agreement then follows the new name.
An agreed state stays open, and Studio names it, until it is captured and checked or until the owner drops the proposal to import it.

Every capture belongs to the commit whose source it shows.
When a repository changes outside Studio, the next start of the import drops the captures of the affected parts.
The assignments that own these parts open again, and new captures use the new commit.
The drawings stay in the design file, and the captures of the other parts stay valid.
A capture counts only when its application was started from a worktree that contains this commit.
Studio stops an application that was started before the refresh when an agent asks for its preview again.
A component or a route leaves the import only when it is gone from the source file that Studio recorded for it.
Only the screens that show it or link to it lose their checks.

An owner can select an interface for now and then skip the previews.
The Import center then says which parts are still selected, and it offers two choices.
Import the interface later moves these parts to As you go, and the import can become complete.
The refusal stays then, and no agent can ask about the previews again.
Change the selection opens the interface choices in Extras again, and Studio asks for the preview permission again if a part stays on Now.
The confirmed choices about tests stay as they are.
A partial import that is resumed for this decision alone keeps its finished stages.
When an interface is selected again after a delivery, the next delivery starts from the delivered commit and writes a new setup file.
After a merge on GitHub it starts from the merge commit, which Studio fetches into the repository without changing a branch or a file of the owner.
The Import lead merges this commit into the import branch, and the import is verified only when the branch contains it.
A runner that is too old for this fetch does not get it, and the delivery waits and names the reason until the runner is updated.

## The design editor as a part of the desktop app

The [live design editing proposal](specs/2026-12-29-live-design-editing.md) records the direction discussed on 2026-12-29.
The desktop would draw the canvas locally. The runner would keep the shared document alive after the desktop closes.
The design lead would coordinate agents through the board and ask about unresolved changes that break the design.
The proposed trial starts with two editing agents per document.
An optional OpenPencil helper runs on the runner with the desktop closed.
It can serve two agent identities working in the same authorized checkout.
The runner prepares the edit and saves it after Studio rechecks permission.
The live desktop connection and the scheduling limit remain planned.

The [import layout](specs/2026-12-29-tidy-design-files.md#what-the-importer-and-the-organizer-now-do) groups screen states in named sections on area pages.
The offline organizer exports smaller drawings and a searchable list of connections between files.
The registered drawing remains the editable source in Studio.

What OpenPencil offers was compared on 2026-12-29 with version 0.19.0, which is 986 commits newer than the previous Studio pin.

- `@open-pencil/embed` opens a file in a framed editor and hands each save to the page around it, so a bundled editor needs no server.
- Pages, named sections and the `arrange` tool can keep a file tidy, and an agent can use them without additions by Studio.
- A script of the Plugin API can change a whole file in one run, from the command line and without an open editor.
- One file can publish its components as a library, and other files can use it.
- The 599 components of the first import were refused as a library, because they pass its size limit.
- The command line cannot place a library component in a file; the open editor can.
- The size of a file decides how fast it opens: the study reported similar read times for 0.19.0 and the previous version on the first import.
- OpenPencil has no click-through prototypes, and a proposal from 2026-12-28 (number 3178) would only keep and copy the links.
- OpenPencil has connector lines, which stay visible, and `arrange` can place sections along them.
- A draft proposal (number 3061) would compare and merge two versions of a design file by layer.

## An idle agent gives its process back

Studio releases idle processes in every deployment mode as of 2026-12-30.

After 15 quiet minutes, a lead or a worker gives its process back to the machine.
An open turn, a waiting message or notice, a running tool, a test, an action or an open question keeps the process alive.
An interactive agent or an agent whose harness cannot resume a session keeps its process.
A reviewer whose permission covers only one start also keeps its process.
A chat still closes after an hour.

The agent stays idle on screen.
It keeps its session, task, folder, team membership, model assignment and place in the machine’s capacity limit.
The release ends the harness process and any background programs that a Codex agent left in its process group.
It also ends the browser connection that forwards a development site through that start.
A message, a post, an answer, a compaction or a request for a closing report starts the same session again.
For example, an import lead can wait for hours and wake when a worker posts its result.
Studio saves waiting work across a server restart and sends it once the runner confirms the start.
A paused project waits for the owner to resume it.
An existing session can use the last 10 percent of the account’s allowance.
If the machine or account is temporarily unavailable, Studio keeps the work queued and tries again.
A post can wait for an offline machine to reconnect.
The owner can send a message only when the machine is online.
If the saved session cannot start, Studio shows the failure and retains the owner’s messages for the next start.

## A private network for each preview

State: **agreed** (2026-12-31), not started.
Every team can start its website on the same port, and no team has to choose a free one.
Studio gives each preview a network of its own and connects the viewer to the right one.
On a Mac, which has no such networks, Studio chooses a free port and passes it to the program.
A later step gives each preview a local name, so that one preview can reach another.
See [the design](specs/2026-12-31-preview-networks.md), which lists the steps, the checks and the open questions.
It resolves issue 2890 for the previews that Studio starts.

## An answer that stops an agent

State: **built** (2027-01-01).
A lead sometimes asks the owner to stop an agent that the lead cannot stop itself.
Before this change the answer was only a message, so the owner also had to find the agent and stop it by hand.

An option of `ask_owner` can name one agent in `stop_agent_id`.
When the owner chooses that option, Studio stops the agent in the same write as the answer, in the way of the owner's Stop button.
Accepting a recommendation that equals the option does the same.
Any other option, and an answer in the owner's own words, stops nothing.

Studio writes the label of the option from its own records, such as "Stop Builder 3 of Team lead 11".
The label names the agent and the lead that started it, because several agents can share a name.
The option keeps the description of the lead that asks.
Only the project's lead or a team lead can offer a stop.
In an import only the import lead asks the owner.
Studio refuses an agent of another project, the asking lead itself, the project's lead, and an agent that has ended.

The answer tells the lead that Studio is stopping the agent, and another message tells it when the agent has ended.
An agent that ended before the answer is not stopped again, and the lead reads that it had already ended.
An agent that got a new start since the question is still the same agent, so it stops.
Another agent that took over its name keeps running.
An agent that waits to start again after a restart of its machine is not stopped, and the lead reads that.
The same is true of the owner's Stop button.

A lead can also stop what an earlier lead left behind, so most of these questions are not needed.
A team lead stops the workers of the ended team leads that were started for a sprint of its team.
The project's lead stops the workers of every ended team lead.
The workers of a lead that runs, or that starts again by itself, stay with that lead.
The lead that took over cannot read, answer or assign those workers.
When such a worker has ended, its task is free for another worker.

Single node local mode and single node remote mode have one runner, so the agent and the lead share a machine.
In multi node local mode and multi node remote mode the agent can run on another machine than the lead.
When that machine is not connected, the lead reads that the agent is not stopped yet, and Studio stops it when the machine connects.
The rules are otherwise the same in all four deployment modes.

The stop is in `src/server/internal/agents/stop_choice.go`, and the option is in `src/server/internal/requests/stop_option.go`.

## The owner can override a mistaken import finding

The owner agreed to this feature on 2027-01-01.
Only the owner can override a finding in the independent review of a saved import.
The website asks for a reason and records the original finding and the time of the decision.
Every other finding stays open.
The decision does not publish the import or grant approval for changed work.
The same rules apply in all four deployment modes.

## Parallel repairs after an import review

The owner agreed to this feature on 2027-01-01.
The runner groups findings about the same files and keeps each drawing with its component reuse findings.
Studio starts one builder per group on a private branch at the rejected commit as capacity allows.
Only the owner can replace a stopped builder by retrying delivery.
The lead receives one report when the group of builders finishes, including blocked work.
Only the authorized writer changes the shared drawing.
The lead integrates compatible repairs and checks the changed work before independent review.
A builder cannot approve a repair.
Submitting unchanged work leaves the findings open.
The same rules apply in all four deployment modes.
