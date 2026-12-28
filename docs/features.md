# LGTM Studio: the feature list

Status: **draft, not approved.** The foundation is merged into `master`, so
clients reach the built features through the web page, the command-line tool
and the client API. The owner lifted the development freeze on 2026-11-08
for the website build.

Each feature has a short name, one paragraph saying what it does, and a state:
**idea** (written down, not agreed), **agreed** (the owner wants it), or
**built** (merged and working).

The state **built in the engine** dates from when the engine had its own
branch, and that code is now on `master`. A feature is **partly built** when
only some of what its paragraph describes is merged; the note after it says
which part. The states were last compared with the code on 2026-11-07 by
searching for the matching source, not by running each feature.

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
- **Visual comparison disagreements** (idea, 2026-12-20). Give reviewers the affected image regions and each comparison result. Group repeated discrepancies so the reviewer can decide once.
- **Scrollable widgets** (agreed, 2026-12-19). Keep the header and controls visible when the Workers list grows. Scroll long content inside each widget so the rest of the dashboard stays in place.
- **Interactive canvases beside chat** (idea, 2026-12-19). Let a person reopen a dashboard or report and request updates without losing selections. An import dashboard could filter teams by status and open evidence for a blocked check.

## Stabilize Studio after importing its repository

- **Tablet and phone browser tests** (agreed, 2026-12-27). Restore routine tablet and phone runs when their layouts are designed.
  Until then, run the desktop project and check sorting, keyboard focus and channel selection in narrow windows.
  Set `LGTM_TEST_PHONE=1` to include the phone project in `pnpm test:browser`.

- **[Candidate installation](candidate.md)** (agreed, 2026-12-22). Studio can test a changed checkout in a separate installation while keeping the task.

On 2026-12-18, the owner chose to use Studio to review its own backlog after import.
Check the [open issues](issues.md) against the development branch.
Link duplicates and record evidence for verified fixes in the [closed register](issues-closed.md).
Start with sandbox and credential risks.
Then restore the test suite and investigate delays in agent startup and message delivery.
Rank remaining issues by their effect on people using Studio.
This project and the feature proposals above apply in [all deployment modes](modes.md).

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

- **Built-in add-ons start enabled** (agreed, 2026-12-14).
  The Default tab on Home has Needs attention, Agents waiting on you, Coming up and Recommendations.
  The Activity dashboard groups Working now, Workflow runs and Usage.
  Each widget can be turned off separately.
  Studio keeps the person's choices and layout across restarts.
- **Install a dashboard or widget** (agreed, 2026-12-14).
  The server reads the catalog and verifies the published package before installation.
  People can also choose a public Git repository or a folder on an approved client.
  The client can create a template for either kind of add-on.
  These add-ons describe a view of Studio data.
  They cannot run a program or contact another service.
- **Read project and agent status** (agreed, 2026-12-14).
  The Studio Model Context Protocol service starts with no callers.
  Each caller needs its own token and explicit read permissions.
  The owner chooses which projects the caller can see.

In desktop mode the local server saves the catalog and layouts in SQLite.
In a shared installation the server saves them in PostgreSQL for the connected clients.
Only the selected client reads a local source folder.
The server keeps the approved view so the folder does not have to remain online.

## Desktop diagnostics

- **Debug settings and a live log window** (agreed, 2026-12-13).
  A desktop user can inspect logs locally and optionally send new records to a paired collector.
  In each deployment mode, the window shows only the services the app runs on this machine.
  The standalone website has no control over desktop capture.
  See the [desktop instructions](../src/client/electron/README.md#debug-log-shipping).

## Studio memory and recovery

- **Recover a managed checkout** (agreed, 2026-12-19).
  In Personal and Connect modes, the client protects Git worktree registrations during cleanup.
  A project lead or a team lead can restore its own registration or a direct worker's on the same machine.
  A sandbox can update its own Git index and commit files.
  The shared worktree registry stays read-only in the sandbox, including entries added after launch.
  When a managed checkout fails the folder check, the chat offers "Repair and resume".
  The client checks the registration before starting the agent.
  Recovery preserves the working files and refuses a mismatch with the assigned branch.
- **Private Studio data repository** (agreed, 2026-12-18).
  Offer regular backups of the entire Studio server database to a dedicated private Git repository.
  Give the owner recovery codes during setup and encrypt each backup before upload.
  Leave OpenBao, the operating system keyring and client worktrees outside the backup.
- **Agent continuity across harnesses** (idea, 2026-12-18).
  Give the same lead its relevant Studio preferences, repository knowledge and unfinished work when the owner changes models or harnesses.
  See [Studio memory and recovery](specs/2026-12-18-studio-memory-and-recovery.md).

## Future add-on types

- **Harness** (idea, 2026-12-18).
  Let a plugin add support for the Agent Client Protocol (ACP), an interactive terminal session or both.
  Advertise and verify each supported mode separately on each client.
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
Opening the repository or completing a direct import spends no model turn.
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

- **Score import findings by impact** (implemented, 2026-12-20, [issue 2502](issues.md#2502-a-browser-diagnostic-can-stop-a-working-import)).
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

- **Repository memory** (agreed, 2026-12-18).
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
  The mockups lead checks whether the existing frontend can run on sample data.
  The import lead recommends a viable approach and asks the owner to choose before building.
  A separate preview can reuse components or recreate them independently.
  See the [web import choices](specs/2026-12-18-web-import.md).

- **Interface import checklist** (agreed, 2026-12-18).
  Show designs, interactive mockups, the component library, sample data and application previews directly in the import question.
  Preselect applicable items and explain dependencies as the owner changes the selection.
  Default to Complete coverage and offer Essential or Custom alongside the workload estimate.
  Independently verify the selected coverage and return omissions to the responsible team.

- **Responsive previews and themes** (agreed, 2026-12-18).
  Use the application's breakpoints and allow free resizing in web previews.
  Automatically capture and verify light and dark appearances when the application supports both.
  Keep the variants together under one screen.

- **Design sources outside the repository** (agreed, 2026-12-18).
  If the owner selects editable designs without a confirmed source, ask whether they have one elsewhere.
  Support repository files and manual uploads without a plugin.
  Offer a Figma link when the integration is available.

- **Import Command Center** (future feature, deferred on 2026-12-18).
  Give the import project a layout that shows which parts are running, finished, skipped or waiting.
  Show what each blocked part needs and link to the relevant action.
  Keep the first release of the import workflow independent of this layout.

- **Independent parts of an import** (agreed, 2026-12-18).
  Studio shows what finished, what the owner skipped and what each remaining part needs.
  A missing machine affects only the work that depends on it.
  The [iPhone example](specs/2026-12-18-existing-project-imports.md) shows how to connect a Mac or continue from the saved branch.

- **Combined repository import** (agreed, 2026-12-18).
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
  Match each requested native preview to a compatible client and keep verification optional.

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

- **Test integration during import** (agreed, 2026-12-18).
  Offer Discover only, Configure testing and Configure and run.
  Default to registering suites and their environment requirements without running them.
  Record existing failures as recommendations when the owner requests a baseline.
  If no tests exist, suggest a separate testing project after import.
  See the [shared testing choices](specs/2026-12-18-import-workflow.md).

- **Development tools and project packages** (agreed, 2026-12-18).
  Import saves the environment definition in `.lgtm/`.
  The execution client prepares the environment on first use under its Automatic, Ask first or Manual preference.
  Each machine shares installed tool versions across Studio launches.
  Each working copy keeps its own writable dependencies.
  Prefer disposable containers for supporting services and reuse compatible Docker Compose definitions.
  Reclaim unused, reproducible environments under disk pressure and restore them on demand.
  The [web import design](specs/2026-12-18-web-import.md) covers mixed-language projects and native checks on another machine.

- **Trust for automatic dependency installation** (agreed, 2026-12-18).
  Trust a single repository, trust a verified GitHub account or organization, or ask for each installation.
  Store trust on the Studio server and respect each machine's installation preference.
  See the [first-use workflow](specs/2026-12-18-import-workflow.md).

- **Parallel import discovery** (agreed, 2026-12-18).
  The import project lead starts the Architecture agent alongside read-only workers for products, dependencies, interface design and tests.
  The lead and Architecture agent use High complexity.
  Discovery workers start at Medium and can move to High individually.
  The lead uses early results to prepare the repository guide and combines duplicate questions.
  See the [parallel discovery checks](specs/2026-12-18-import-examples.md).

- **Repository chat on demand** (agreed, 2026-12-18).
  Studio posts the setup result or import invitation directly in repository chat.
  The repository agent starts when the owner sends a message that needs an agent.
  Starting an import launches its own project lead using the high-complexity model order.

- **Import delivery** (agreed, 2026-12-18). The database remembers a skipped wizard for the repository.
  Studio always prepares `lgtm-studio-import` in a separate Git worktree, even for a fresh clone.
  Basic setup, full imports and targeted imports use the selected base commit and exclude uncommitted changes.
  Skipping creates only the basic configuration.
  Studio commits and pushes the result.
  Studio merges a verified import as soon as the allowed work for this run finishes.
  Studio asks who should merge basic setup in repository chat after a skipped wizard.
  Existing imports keep their original delivery choice.

- **Import completion report** (agreed, 2026-12-18).
  Studio posts one concise summary in repository chat after delivery.
  The report links to verified results, discoveries, skipped work, deferred checks and recommendations.
  Include the Git outcome, elapsed time and available resource measurements.
  Offer **View report** and **Start project**.

- **[Shared import workflow](specs/2026-12-18-import-workflow.md) (proposal, 2026-12-18).**
  Studio checks for saved setup before starting an agent.
  It restores known work and offers the wizard once for a new repository.
  The [import lead](specs/2026-12-18-existing-project-imports.md) coordinates the selected products and independent teams.
  The [web walkthrough](specs/2026-12-18-web-import.md) shows how the owner chooses installation, interface work and test integration.
  Use the [design questionnaire](specs/2026-12-18-import-questionnaire.md) for each case.
  The [sample repositories](specs/2026-12-18-import-examples.md) cover automatic dependency installation and recovery.

- **[Automatic verification of saved mockups](specs/2026-12-18-mockup-verification.md) (idea, 2026-12-18).**
  Studio checks the saved screens and interactions in the background.
  It records what each control should do and what actually happened.
  An independent reviewer checks for omissions before delivery.

## The next piece: installation and configuration

- **A desktop app containing the Personal installation** (agreed, 2026-12-08, built).
  Single node local mode (SNLM) puts the server and its only client on the person's computer.
  The desktop app contains everything needed for that Personal installation.
  It starts the local server and client itself.
  It opens the website and uses the local server secret so the person needs no Studio password.
  Packaging covers macOS, Windows and Linux. [The desktop README](../src/client/electron/README.md) describes what it does today.
  The separate [desktop app design](specs/2026-12-08-snlm-desktop-app-design.md) defines the implementation.
  See [the deployment modes](modes.md) for the distinction from a server with separately joined clients.
- **Standalone installer and startup at login** (agreed, 2026-11-05).
  Install the `lgtm` command and let the owner start the service at login.
  The engine, board, and website run without Herdr.
  The optional plugin lives in `plugins/herdr` and calls the installed command.
  The installer and login integration are not built by the rename and split.
- **Project configuration in `.lgtm`** (agreed, 2026-11-05).
  Define the folder's contents and loading rules in the next piece.
  The owner decided on 2026-11-11 that `lgtm init`, run in a repository,
  creates the folder. It writes the template files, puts the project in setup
  mode, copies the global settings from `~/.lgtm` when LGTM Studio was set up
  globally before, and starts the setup conversation with the owner's
  preferred harness.
  Agents can read the folder, and changes require the owner through the
  existing settings protection.
- **An overridable default workflow** (agreed, 2026-11-05).
  LGTM Studio ships a default workflow.
  People can override its team definitions and instructions.

## 1. The foundry: roles and their lifecycle

- **Default role instructions** (built in s22). The engine ships twelve role files and three bases.
  It composes them for the first turn of a fresh session and for `roles.orient`.
  The owner can replace individual files under `~/.lgtm/roles`.
  See [the role instructions document](roles.md).
- **Repository role overrides** (idea). Decide whether a repository may supply agent instructions before adding repository override loading.
- **Role instruction editor and file commands** (idea). Add authenticated API actions to list, read and save role instruction files, and an editor that uses them.
- **Evidence before done** (idea). Check that a reported completion names an existing branch head and that required checks have finished.
- **No run notes in commits** (idea). Reject a team merge that adds run notes, reports or scratch files according to an owner-approved rule.

- **Repeat the roles stall check without the cache wait** (agreed,
  2026-11-05). The owner can run `pnpm live-check:roles --skip-timed-flush`
  to repeat the team collection and first stall without waiting for the
  cache timer. The report marks the timed flush as skipped. The run remains
  incomplete and exits with code 1, even when every remaining step passes.
- **LGTM Studio tools need no harness approval** (agreed, 2026-11-05). An agent
  can call LGTM Studio's own Model Context Protocol server in every permission
  mode on Claude, Codex, Gemini, and Cursor. The engine authenticates every
  call and checks the caller's existing rights. Other servers and native
  file and command tools continue following the selected mode. The settings
  belong to the managed session or process, not the owner's harness settings.
- **Orchestrator** (built). The top-level agent. It receives the owner's goal,
  decides which teams to staff, and talks to team leads, not to workers.
- **Team leads** (built). One per team. A lead plans its team's work, hands it
  to workers, and reports to the orchestrator.
- **Worker kinds** (idea). Workers have a kind, such as implementer,
  reviewer, or researcher, and a harness, such as Claude Code or Codex. The
  kind decides what the worker is told; the harness decides how it is run.
- **Start, stop, and reuse** (idea). The foundry starts agents, retires them,
  and reuses an idle worker instead of starting a new one when it can.
- **Two run modes for every harness** (agreed). Each harness has a run-mode
  setting, which the client API exposes, so it can be changed from a phone.
  - **ACP mode** (built first; partly built in the engine: unit 6a starts
    the agent, opens its session, sends prompts and turns its updates and
    permission requests into events; unit 6b pauses and returns agents for
    their accounts; unit 6c records crashes, sweeps leftover process groups
    and tells a signed-out account from one out of usage; unit 6d recovers
    agents after an engine restart: it reloads each one with a new token,
    scans the replayed history for delivery ids, then sends a carry-on or
    re-sends, returns paused agents, and supports `resume --fresh`; unit
    7a serves the website and password login during recovery, while authenticated data and socket requests report typed startup progress until recovery ends). LGTM Studio starts the agent as a child process
    and drives it through the Agent Client Protocol (ACP): it opens a
    session, sends prompts, and receives structured events (text, plan, tool
    calls, permission requests). Adding a harness means adding its ACP
    command, so Claude Code, Codex, Gemini CLI, OpenCode and the rest come
    almost for free. Claude Code and Codex need their adapters,
    `claude-agent-acp` and `codex-acp`.
  - **Interactive mode** (built second). LGTM Studio opens the harness's normal
    terminal program in a Herdr pane through the optional plugin, and the owner
    can watch it and type into it. Use this for Claude when the 5-hour limit
    matters: Claude in ACP mode runs through the Agent SDK, which T3 Code
    reports drains the 5-hour limit faster than interactive Claude Code.
  - **Agents' sessions in the terminal panel belong to the interactive mode**
    (decided 2026-12-03). An interactive agent's session is watched
    read-only. "Take over agent session" on an ACP agent cancels its turn,
    closes its ACP session, and opens the harness's own program resumed on
    the same conversation, where the owner works directly. "Give back" lets
    the running work end, closes the program, and resumes the agent over
    ACP; the owner may keep it interactive instead. Posts to the agent wait
    while the owner holds it. See
    [the agent terminal design](specs/2026-12-03-agent-terminal-design.md),
    rules 6 to 12.
  - **A shell tool of LGTM Studio's tool server** (idea, 2026-12-03, for
    later). The `lgtm` tool server offers a shell tool that runs each
    command in a pseudo-terminal held by a keeper on the client, and the
    harness's built-in shell is turned off for agents. Every agent's command
    then lives in the client, so the owner watches it live and takes over
    the same process, in the ACP mode and for every harness. It needs a
    check that each harness can turn off its built-in shell, and that agents
    work as well with this tool.
  - Both kinds of agent share one board, roster and thread view. An ACP agent
    receives a post as a prompt. Since 2026-12-06,
    the keeper pastes a post into an interactive agent's editor without a
    marker line. It holds the owner's keys while it sends the post and waits
    for a matching prompt hook. See the [interactive parity design](specs/2026-12-04-interactive-parity-design.md).
- **Several accounts for every harness** (agreed, 2026-11-01; partly built
  in the engine: unit 6b picks an account, reads its secrets, gives a second
  Codex account its own shadow home, pauses agents whose account signs out or
  runs out of usage, and returns them when the account is available again;
  unit 7a carries the accounts command over the API). The owner can
  set up more than one account for a harness, such as two ChatGPT accounts
  for Codex or three Cursor accounts, and LGTM Studio spreads agents across
  them. Each account is its own sign-in, kept apart by its own home
  directory (`CODEX_HOME` for Codex, `CLAUDE_CONFIG_DIR` for Claude Code) or
  by its own API key, plus any extra environment variables. Starting an agent
  names an account, or asks for any account of that harness. Secrets are
  stored as references and never written to the event log. The design is T3
  Code's "provider instances", including Codex's "shadow home", which lets
  two Codex accounts continue the same threads. See T3 Code's
  `docs/user/providers-codex.md`, `providers-claude.md` and `cursor.md`, and
  `packages/contracts/src/providerInstance.ts`, at commit `6fc9144`.
- **A token for every agent** (built in the engine: units 5a and 5b). When LGTM Studio starts an agent, it mints a
  private token for it and passes it in an environment variable. The agent
  proves who it is with that token, not with the pane's environment or the
  process tree, so Codex's sandbox and a backgrounded Claude stop breaking
  identity. Borrowed from T3 Code; see
  [research/t3-code.md](research/t3-code.md), item 1.
- **LGTM Studio's tools over MCP** (built). The board's verbs (post, read, finish
  work, ask the owner) are offered to agents through a Model Context Protocol
  (MCP) server on a loopback address, as well as through the command line.
  Every tool declares which roles may call it. See research item 1.
- **A permission ceiling** (built in the engine: units 5a, 5b and 6a; unit
  6a sets back a mode change made inside the agent). An agent that a lead starts, swaps or
  messages never runs with a broader permission mode than the lead. See
  research item 6.
- **Hand-offs built from records** (built). A replacement worker starts from a
  hand-off that LGTM Studio builds from the work brief, the worker's posts, the
  files it touched and the commands it ran, with no model turn spent. See
  research item 5.
- **Role rules enforced** (idea). The command handler refuses an action that a role's rules forbid, such as a worker starting an agent or asking the owner. It reads a role table that the team's definition supplies. Version 1 only advises and reports (roles decision row 10).
- **Return Claude Code to the session folder after commands** (2026-12-19). The Agent Client Protocol launch sets `CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR` to keep the next turn in the checkout. A command can still change folders while it runs. Standing rules must still verify a command's target separately (roles round 2, N5).

## 2. The message board

- **Channels and direct messages** (built). Each project starts with General and
  Leads channels for the owner and the project lead.
  General admits each active agent in the project once.
  Leads admits active agents with a lead role and a team group from that project.
  The engine preserves the owner's member removals.
  Each channel holds at most 64 members.
  A service post records each admission skipped because the channel is full.
  The owner can add a skipped agent manually after making room.
  The engine appends missing defaults for active projects on startup.
  It skips archived and archiving projects.
  Project creation requires the board to be enabled.
  Each team also has a channel.
  Leads can message the orchestrator directly.
  Workers can message each other.
- **Wake rules** (built). Each post says whether it needs an answer. Only a
  post that needs an answer wakes its recipient, because every wake costs a
  full agent turn.
- **System events in a log** (idea). Joins, exits, and status changes go to
  an event log, not onto the boards that agents read.
- **A mailbox per agent, with receipts** (partly built in the engine:
  units 4a and 5d deliver to ACP agents, with queued, sent and accepted
  steps and request receipts; the hook and typed-nudge paths for
  interactive agents are not built). Every post is stored before
  it is delivered, and something is always responsible for delivering it. A
  post to an idle agent wakes it, a post to a busy Claude is steered into its
  running turn through a hook, and anything else waits for the turn to end.
  Each delivery is recorded with when and how it landed, so a wake can never
  be silently lost. See research item 3.
- **Wake Claude without typing** (idea). Each Claude agent keeps one
  long-lived `Monitor` running an LGTM Studio command that prints a line only when
  a post needs it. Claude Code starts the turn by itself, and nothing is typed
  into the pane. Other agents keep a typed nudge that only fires when the
  agent is idle. See research item 2.
- **Wait results that say why** (built in the engine: unit 5d's
  waits end with a reason per member, and unit 7b's `lgtm wait` exits
  with the codes below). A wait or a collection ends early,
  with a reason, when the agent it waits on is stuck on a question or an
  approval. The command line exits with 0 for done, 1 for failed, and 2 for
  waiting on an answer. See research item 7.
- **Post kinds** (idea). A label on each post, such as question, blocked, hand-off, done or decision, for filtering and for the dashboard. It was left out of the board's first plan, because the wake rule needs only "needs a reply" (board decisions row 14).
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
  The Go server has no duty that it retries by itself yet, so the ruling applies to the first such duty.

## 3. Threads

- **One thread per agent conversation** (partly built in the engine: unit 6a
  writes each delivery's text, plan, tool calls and file changes as thread
  items; no client shows them yet). Every agent's conversation is
  visible as a thread, with its messages, approvals, and changed files, in the
  spirit of T3 Code.
- **Threads where the owner already works** (idea, 2026-11-01). The owner
  works in the terminal, with Herdr open inside Cursor and everything else
  hidden, and found T3 Code's separate chat window awkward to work beside.
  So threads should also be readable and answerable in two places besides
  the web page: a thread viewer that runs in a Herdr pane, and a Visual
  Studio Code extension, which Cursor can also run. Forking Visual Studio
  Code itself was considered and set aside, because keeping a fork of an
  editor current is a large, permanent job. Both views are clients of the
  same client API.
- **Steer a thread from any client** (idea). The owner can read, answer, and
  interrupt a thread from the web page, a desktop app, or a phone.

## 4. The client API

- **One authenticated API for every client** (idea; partly built in the
  engine: unit 7a serves an authenticated WebSocket API on a Unix socket in
  the owner-only state folder, for the owner, paired devices and agents; unit
  7b adds the client library). The web page, a future
  desktop app, and a future mobile app all use the same API.
- **Device pairing** (dropped for phones and browsers by the owner on
  2026-11-03, in favour of one password; a pairing code remains allowed for
  worker machines). A new device is added with a one-time pairing
  code, as described in [the earlier security design](https://github.com/qnlbnsl/lgtm-studio/blob/cb44c4bc4f17c8db336dd9eefc7a5efe653de5b0/SECURITY.md).
- **Live updates** (idea; partly built in the engine: unit 7a's `subscribe`
  streams events, and an agent sees only its own and its children's). Clients receive board posts, thread events, and
  agent states as a stream, not by polling.
- **Updates that survive a sleeping phone** (partly built in the engine:
  units 4a to 4c give request receipts, gapless subscriptions and
  snapshots, unit 7a serves them over the socket, and unit 7b's client library
  reconnects and resumes from its cursor). A client gets a snapshot
  and then only newer events, picks up where it left off after a reconnect,
  and every action carries a request id so a double tap acts once. See
  research item 9.
- **A browser terminal that cannot type into the agent** (idea). The page
  opens an agent's terminal read-only by default, and strips old terminal
  queries before replaying output, so the browser never answers them into the
  agent's input box. See research item 10.
- **Four phone alerts** (idea). The phone is alerted only for an owner
  question, an agent stuck on an approval, a stall that reached the owner, and
  a failed run. See research item 11.
- **Agents run in a sandbox** (agreed, 2026-11-05). Each agent runs inside
  bubblewrap, wrapped around the whole harness. Only its worktree is writable
  and `.lgtm` is mounted read-only. The owner's home folder, LGTM Studio's state
  folder and other processes are not visible. This replaces the earlier plan
  for LGTM Studio to run as its own Unix user, because bubblewrap needs no root
  access at install and leaves worktree files owned by the owner. Real Codex
  and Claude command-line runs worked this way on 2026-11-05, in a manual test.
  It is not built.
  A harness's login stays visible inside its sandbox, and how to hide it from
  the commands an agent runs is still open.
- **Agents use API keys without holding them** (idea, 2026-11-05). The
  engine runs a tool server such as Firecrawl's outside the sandbox with the
  key, and agents call the tool. A proxy that swaps a placeholder for the real
  key may follow for scripts. Trusted steps such as test commands run outside
  the agent's sandbox. It is not built.
- **macOS support for the ancestry check, engine and client** (agreed). Version
  1 runs on Linux only, so the client refuses to send the owner credential on
  any other system, and the engine refuses it too. The owner agreed on
  2026-11-01 ("yeah linux only for now. shoud be easy enought to port to
  macos") that macOS comes later, as a port after version 1. The port adds
  the `ps -o ppid=,lstart=` ancestry reader to the client and the engine, and
  a macOS reader for the leftover-process sweep. See issue 183 and issue 120
  in [issues.md](issues.md).
- **Filtered live updates** (idea). A subscription for phones that is filtered by agent and by event kind, with checkpoints that keep the cursor moving.
- **One password login** (built). The service reads the password from the environment variable `LGTM_WEB_PASSWORD`, and the dashboard asks for it. One person uses LGTM Studio, and a logged-in session is the owner. This replaces the device pairing entry above (client API rows 184 to 188).
- **Owner phone notification actions** (built, 2026-11-08). The owner can
  retry a failed notification through the configured service and send a real test
  notification. Retry validates the displayed generation and attempt, and records
  the next result and its time. A test creates no alert and stores no carrier
  response. Declining the first waiting request's phone notification offer is
  remembered across service restarts.
- **Phone alerts through one sender** (built). Phone alerts go through one sender interface, `AlertSender`, with ntfy as the first carrier. A later carrier, such as Expo's push service for the phone app, slots in behind it (client API row 83).
- **Mobile login** (later). Starts by looking at what Home Assistant does.
- **VS Code extension** (later). One of the last things, along with the mobile app, by the owner's answer of 2026-11-03.

## 5. The stall watch

The orchestrator and the owner lead the work. The stall watch is the part of
LGTM Studio's background service that keeps every agent moving without
spending their turns. It never decides what the work is; it only notices when
an agent has stopped and nudges it back, or tells its lead.

- **Stall detection** (built). The stall watch knows each agent's work state (off,
  assigned, working, waiting, done) and notices an agent that has stopped
  without finishing. It wakes the agent once, then tells its lead. A worker
  that stalls three times in a row on the same work is replaced. The rules
  come from Synapse-list items 23 and 24 (see
  [research/herdr-and-synapse.md](research/herdr-and-synapse.md)).
- **Usage-limit pauses are not stalls** (built). An agent stopped by a usage
  limit is resumed when the limit resets, and the pause never counts toward
  replacing it. See research item 8.
- **Stuck input boxes and approval dialogs** (idea). An agent whose input box
  has held the same text for a long time, or that is waiting on an approval
  dialog, is reported to its lead.
- **Compaction timed to the prompt cache** (built). An idle Claude agent with a
  large context is compacted two minutes before its prompt cache expires, not
  after, because a wake after the cache expires costs about 20 times more for
  the cached part. Posts that need an answer and can wait are delivered
  before the cache expires. See research item 4.
- **Replacement waits for the lead's team** (agreed, 2026-11-07). When a
  lead has not answered three nudges, the stall watch marks the lead as advised
  for replacement and tells the orchestrator. When the lead's workers have all
  finished, the stall watch tells the orchestrator that the lead is ready to
  replace. The new lead starts from the original order and the old lead's
  transcript, and it reaches the team's workers directly. Issue 520 holds the
  details.
- **Runaway work** (built). Work that runs far past its expected length is
  reported to the lead, and can continue in a fresh agent with a built
  hand-off.
- **Cache lifetime setting** (built). A per-harness `cacheLifetime` setting, five minutes or one hour, for timing compaction when the adapter does not report which cache lifetime it wrote (roles round 1).
- **"Compact me when I am next idle"** (idea). An agent asks the stall watch to compact it after its current turn. This replaces the Foundry's `want-<name>` file for the context-keeper.

## 6. Source control

- **Remove agent credits when merging** (agreed). A setting, off by default,
  that each project can override. When LGTM Studio merges a worker's or a team's
  work with a merge commit or a squash commit, it removes the lines that
  credit a coding agent from that commit's message: `Co-authored-by:`
  trailers for known agents, and footers such as "🤖 Generated with Claude
  Code". Human co-authors stay credited. The original commits are not
  rewritten. The client API exposes the setting, so it can be changed from a
  phone. The retired engine used [code from T3 Code](https://github.com/qnlbnsl/lgtm-studio/blob/6581dded7621bb56c8280b70ae7bc26027a066eb/third_party/t3code/README.md) under its original licence.

## 7. Repository, project, and team navigation

- **A workspace folder chosen at installation** (agreed, 2026-11-05).
  Installation asks which folder contains the owner's repositories.
  Repository setup stays on the host. The mock uses known sample paths.
- **Repositories contain projects** (agreed, 2026-11-05). Repositories are the top level of navigation.
  Each repository has a page listing its projects and an Add Project
  action. Multiple projects can work within the same repository.
- **Exactly one lead per project** (agreed, 2026-11-05; mocked). Selecting
  a project opens its sprint board, updated on 2026-11-06. A right chat
  panel opens the project lead alongside that board. Each project has its own
  goal, sprint board, teams, and messages. The owner's clarification
  replaces the earlier ambiguous request for multiple leads within a
  project. Multiple projects have separate leads.
- **Start a project through its lead** (agreed, 2026-11-05; mocked).
  Add Project creates a named project under a known repository and opens
  its lead conversation. A new project has no sprints or teams until its
  plan is shaped. Existing projects never reopen repository setup.
- **Dedicated project worktrees** (updated by the owner, 2026-11-09).
  Every project has its own worktree. Add Project has no worktree checkbox.
  A safe version of the name determines its branch and worktree folder.
  Numeric suffixes resolve existing names. The dialog always previews Branch
  and Folder before submission. The repository main checkout remains recorded
  for the owner’s review and approval.
- **Workspace settings** (agreed, 2026-11-06; mocked). A Settings tab beside
  Board, Chat, Terminal, and Git shows the assigned repository, branch,
  checkout type, folder, and machine. It stores a project-specific terminal
  shell preference in the preview. Service settings remain a global page.
  On 2026-11-14 the real page gained the lead's model and effort, a Teams
  table, and its own "Archive or restore" section. The mock's base branch,
  permission, three switches, assignment table, need-to-know, delete and task
  prefix still need engine support.
- **A project board of sprints** (agreed, 2026-11-05; mocked). The Kanban
  board shows Planned, In progress, Review, and Done. A sprint contains
  the plan's tasks and shows ownership, current phase, dependencies,
  blockers, and completion evidence. Team task lists and sprint details
  read the same assignments. The owner referenced the build-order roadmap of
  a private repository. No implementation code was copied.
- **Talk to the lead beside the board** (agreed, 2026-11-06; mocked).
  The navigation tree has no separate Board row. The board has a right
  chat panel with its single lead and a working sample composer. It
  shares messages, drafts, and reading position with the full conversation.
  The panel can be collapsed. On smaller screens it opens as a drawer
  with contained keyboard focus and Escape to close.
- **The project states its assigned branch** (agreed, 2026-11-06; mocked).
  The sidebar shows it under the project name beside the lead. The board
  repeats it beside the title. The top-right picker says Viewing and only
  changes inspected code context. It leaves the project assignment intact.
- **Completion reflects evidence** (mock behavior, 2026-11-05). A completed
  sprint records verification and merge evidence. Release status is
  separate. Completed sprints do not accept new tasks. Moving a card is
  not offered as a substitute for verification or merging.
- **Teams and individual conversations** (agreed, 2026-11-05; mocked).
  Teams appear under their project. Each team has Chat, Tasks, and Changes.
  Each agent also has a direct conversation. Disclosure controls expand
  the tree independently of navigation. Senders identify their coding tool.
- **Conversation continuity** (agreed, 2026-11-05; mocked). Each conversation
  keeps its draft and reading position while navigating. A team remembers
  its last view. Messages and these preferences remain in memory until
  refresh. Sample replies can be stopped and are explicitly labelled.
- **Branches and workspaces in the context menu** (agreed, 2026-11-05;
  mocked). The menu lists the selected repository's branches, workspace
  paths, ownership, and activity. The mock treats selection as inspection:
  it changes the viewed code context and Changes view. It never changes
  the repository or redirects an agent's assigned workspace.
- **Project leads surface team requests** (agreed, 2026-11-05; mocked).
  Sage can point to Rowan's design question. The project and requesting
  agent are highlighted, and the affected sprint shows its dependency.
  Selecting the request opens Rowan's conversation at the exact question.
  Answering clears every indicator. Viewing alone does not resolve it.
- **Compact chat composition** (agreed, 2026-11-05; mocked). The header
  combines identity and navigation. User messages have a restrained
  treatment. Agent replies use readable text with grouped tool details.
  The composer grows when needed and retains its recipient label.

### Existing page capabilities the redesign must retain

Agreed on 2026-11-06 and represented in the browser mock. These are existing
product capabilities, not permission to remove them during implementation.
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
These interactions are represented in the browser mock.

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

Requested on 2026-11-06. The project Terminal tab is connected as of 2026-11-14.
Machine coordination remains planned.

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
  Taking over an agent terminal remains planned.
  The standalone mock still runs only its pretend shell. The owner requested normal product copy without repeated mock
  disclaimers on 2026-11-06. Prototype boundaries remain in design documentation.
- Git combines a changed-file tree with unified and split diffs. Clicking a
  file directly opens its diff. Branch-aware commit history uses the same
  pane. There is no separate Diff tab or intermediate file preview.
  Live repository reads, Git mutations, and merge validation remain integration work.
- One computer runs the master process. Other computers pair through a
  connect mode and act as workers. The master assigns projects across
  machines. Pairing, availability, host identity, and project placement
  need authenticated coordination and recovery without duplicate work.
  The machine page is a preview and does not move running work.
- A Subscriptions page supports several named accounts for the same
  harness. Each entry has its own machine, enabled state, and sign-in.
  Additional subscriptions do not reuse the default Codex authentication.
  The engine's existing account/profile separation must be preserved.

### Global Home, machine choice, and screen density

Requested on 2026-11-06 and represented in the browser mock.

- Home is the initial global page. Needs attention combines unresolved
  questions, permissions, failed starts, and project merge reviews across
  all projects. All projects opens each project's board.
- Questions and Approvals have their own global lists with answered history.
  Search combines with repository, project, agent, machine, and status filters.
  Requests are single-line disclosures, collapsed initially. Their details
  expand directly underneath rather than in a split pane. The same toggle
  closes them and retains keyboard focus.
  Questions and permissions can be answered without leaving Home. Merge
  requests retain the explicit review step. Links open the source conversation
  or board, preserving drafts and the requesting team's branch context.
- Add Project chooses a machine through Run on before the project name.
  The preview shows that host's branch and folder. Offline hosts and hosts
  without the repository cannot start work. The owner approved a dedicated
  worktree for every project. New project has no worktree checkbox and always
  previews Branch and Folder. No host is silently substituted.
- Machines uses compact tables for machine status, role, agent slots,
  project counts, start actions, and future project placement. Future
  placement does not relabel running work or imply that a project moved.
- Cursor is the primary design reference. T3 Code remains secondary, with
  explicit discoverability and space usage requirements from the owner.
  These flows remain an isolated prototype; durable queues and machine
  execution require service integration.
- Sidebar boundaries separate Home/search, Projects, and service pages.
  New project belongs to Projects. Only projects needing you names the tree
  filter's effect. Repository names open their project lists; a second
  Repositories destination is unnecessary and has been removed.

## 8. The build loop

The full design is in
[specs/2026-11-05-build-loop-design.md](specs/2026-11-05-build-loop-design.md).

- **A default workflow as a parsable list** (agreed, 2026-11-05). The eight
  phases become a list of steps that LGTM Studio reads. LGTM Studio looks in the
  repository's `.lgtm` first, then `~/.lgtm`, then its built-in copy. The
  default install places a copy in `~/.lgtm`.
- **`.lgtm` is read-only to agents** (agreed, 2026-11-05). Agents can read
  it and cannot edit it.
- **Skill files for any agent** (agreed, 2026-11-05). LGTM Studio ships skill files
  that let any agent work with it.
- **A project setup agent** (agreed, 2026-11-05). It tells the owner what the
  project is made of, asks for the general direction, talks through testing,
  and produces a local `.lgtm` folder with a config file. How that reaches a
  folder agents cannot edit is open.
- **Optional testing** (agreed, 2026-11-05). The owner can turn tests off, and
  can also turn agent review off. They can turn tests on later through their
  main agent.
- **Scored stops on stuck statements** (agreed, 2026-11-05). A script scores
  review findings by the statement they come from. A stuck statement pings the
  owner, who keeps, changes or drops it.
- **A limit on review rounds** (agreed, 2026-11-05). Past round 3, another
  review runs only for blockers and majors. Rounds 5 and 6 need the owner's
  approval, and 6 is the limit.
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
- **The design file is the source of truth** (decided by the owner, 2026-11-07;
  not designed). A project's design lives in a Figma-format `.fig` file. LGTM Studio
  runs OpenPencil, the open-source editor from openpencil.dev, on the same
  computer and shows it inside its page. OpenPencil opens only while someone is
  designing, looking at components, or weighing an edit. Mocks that are only
  looked at are built from the project's real code, so what the owner sees is
  what users get, and any gap between the mock and the design gets fixed.
  Since 2026-11-08 the web mock shows OpenPencil's web editor in a frame, built
  from source in `design/openpencil/`. It opens a
  repository's design file. The live Mocks tab now accepts the editor's exported file
  through Save changes from editor. The owner selects the export, and the engine
  replaces only the registered design file. Exports are limited to 512 kibibytes.
  Saving records a new design revision and mock revision. It returns the project
  to Design and clears approval and seen marks for the new version.
- **Team names that describe the work** (agreed, 2026-12-19).
  The project lead gives each team a short name when assigning the work.
  Studio uses the sprint title when the lead omits the name.
  A replacement lead inherits the team name.
  Individual agents keep a role and a number.
  An explorer inspects the repository and reports its findings.
- **Teams named for their stage** (requested by the owner, 2026-11-07; not
  designed). A project moves through a Design team, a Planning team, a Build
  team and a Review team, in place of hand-picked names. The project page shows
  which stage the project is in.
- **Mocks made by the Design team** (requested by the owner, 2026-11-07; not
  designed). A project with user interface work gets a Mocks tab. The mocks use
  the project's real components and realistic, invented data, as the mocks of
  the owner's private app did. While designing, the team records the fields the screens need and supplies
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
- **A Reverse Fig skill** (requested by the owner, 2026-11-07; not designed).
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

## 9. Client mode

- **LGTM Studio in client mode** (requested by the owner, 2026-11-06; not designed).
  One main LGTM Studio holds the event log, the board and the website. Other machines
  run LGTM Studio in client mode and take their commands from the main one, so a
  project's load spreads across machines. How a client machine proves who it is
  needs the owner's word, because the login rule is one user, one password and no
  pairing.
- **The server does no machine work itself** (the owner's direction, 2026-11-14;
  not designed). The owner described the split in more detail.
  - The server holds the event log, the board and the website. It runs no agent
    and no command on a machine.
  - A client is the program that runs agents, shells and Git commands on one
    machine.
  - A client opens the connection to the server and takes its commands over it.
    The client knows the server's address. The server does not need to know
    where a client is, so it can run in the cloud.
  - On one machine, starting the server in client mode also starts a client, so
    a single-machine setup still needs one command.
  - More machines are added by starting more clients.
  - Still to decide: how a client proves who it is to the server, what a client
    may refuse, and what happens to its agents when the connection drops.
  - The owner sees this as a project to run inside LGTM Studio.

## 10. Design and mock modes

- **Design mode and mock mode** (requested by the owner, 2026-11-07; not
  designed). The website gains an integrated design mode and a mock mode, so
  the owner can use it to design and update the mocks of projects and apps.
  Each project lists all of its mocks. For example, the owner could open the
  website, go to the mocks of a private project, and see every one of them there. The owner is
  adding this to the website mock first.

- **Recorded mock previews and OpenPencil** (decided by the owner,
  2026-11-09; implementation pending). The engine renders a project's recorded
  mocks itself instead of starting a separate mock web server. The screen preview
  and OpenPencil stay in sandboxed frames. Both frames use one hostname other than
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
  2026-11-12 the owner asked for the full rename. The command is `lgtm`, the
  packages are `@lgtm/...`, the environment variables start with `LGTM_`, and
  the state folder is `~/.local/state/lgtm`. The configuration folders are
  `.lgtm` and `~/.lgtm`. The GitHub repository is `qnlbnsl/lgtm-studio`. The
  owner chose to start fresh, so nothing reads earlier names, and every
  record in the repository uses the new name.
- **The public site is `lgtmstudio.dev`** (2026-11-11). It is the product's
  public website. It is not the address where the owner's own instance runs,
  which stays out of this repository.
- **LGTM Studio product website** (2026-11-11). The owner selected LGTM Studio
  as the new public name and requested a separate product website.
  On 2026-11-12 the owner moved the website out of this repository.
  It is no longer kept here.
  This change does not rename the engine packages, commands, or state folders.

- **Language: TypeScript** (2026-10-30). One language for the backend, the
  web page and the future apps, so the client API's types are written once.
  See [AGENTS.md](../AGENTS.md), "Language".
- **How agents are run: both ACP mode and interactive mode, ACP first**
  (2026-10-30). This answers the earlier question "panes, a structured
  protocol, or both?". ACP mode is built first, because it is the quickest
  start and gives every harness at once. Interactive mode follows, chosen per
  harness in its settings. See section 1, "Two run modes for every harness".
  The T3 Code research's rule that every agent stays a visible session now
  applies only to agents in interactive mode.
- **The engine is built first, and it is finished when the Foundry needs
  nothing else from it** (2026-10-31). The software-foundry skill's Steps 3
  to 5 and 8 give eleven capabilities, all offered through one API that
  agents and the owner's phone both use:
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
- **The engine is one service with an event log** (2026-11-01). One
  background service owns every agent. Everything that happens is written to
  an append-only, numbered log in SQLite before anything acts on it, and
  threads, states, waits and the live stream are read from that log. T3 Code's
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
  copied with credit instead of rebuilt. LGTM Studio pins the same Effect
  version as the T3 Code commit it copies from, so the copied code compiles
  unchanged.
- **LGTM Studio runs on Node.js 26** (2026-11-01). Node.js 26 is the current
  long-term support line, and the repository's `.nvmrc` says `26`. A single
  file compiled with Bun was considered and not chosen: T3 Code's SQLite
  code uses Node.js's own `node:sqlite`, and the Claude Code ACP adapter
  needs Node.js anyway.


## The real browser check

`pnpm live-check:web` exercises a private engine with a real Codex agent and
Chromium. It verifies streamed replies, prompts, command permission answers,
reload, stop, resume and safe startup failures. It also creates a real project
and worktree through first-run setup, has its actual lead create a linked
sprint, task and question with supported tools, answers from the board, and
checks the durable result and exact receipt again after service restart. It remains separate from
`pnpm check` because it consumes the signed-in account's allowance.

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

The owner asked for this on 2026-11-11, and it is agreed for the mock. It is not
built in the engine. When an agent asks the owner a question, it writes a short
brief of the question, one line of description, a short recommendation, what the
question is about, why it matters, why it recommends its answer, and the files it
cites. A thread shows the brief first, with Accept, Deny and Details, and the
full card opens from Details.
The engine's question records and the agents' instructions would need these fields.

## A file explorer in the Git view

The owner asked for this on 2026-11-11. It is agreed. It was built on the branch
`area/files-settings` on 2026-11-14, for worktrees on this computer only. A
project has a "Files" tab, beside its Git tab, that works like the file explorer of an
editor such as Visual Studio Code. It shows a folder tree of the inspected worktree, and
the open file beside it. References in questions, approvals and plans link to a file and
open it here.

### Where the files come from

The files live on whichever machine holds the worktree, such as Studio or Buildbox. The
web page and the phone app never reach that machine themselves. They ask the LGTM Studio
service through the client API, and the service asks the machine. The rules are these:

- The service lists one folder at a time, so a large repository does not load at once.
  Each entry carries its name, its size, whether it is a folder, and its Git status.
- The service returns one file at a time, as text. A file over 1 megabyte, or a binary
  file, is not returned as text. The client offers it as a download, which the service
  streams from the machine.
  As built, the limit is 512 kilobytes, because a reply must fit in one WebSocket message
  of 1 mebibyte. Downloads are not built yet. Both are recorded in
  [docs/issues.md](issues.md).
- Images, such as SVG and PNG files, are returned as images and shown as pictures.
- Every path is checked on the machine against the worktree's folder, after symbolic
  links are resolved, so a request cannot read a file outside the worktree.
- The owner can edit a text file, save it, and commit it. "Simple editing in the Files
  tab" below describes how.
- When the machine is offline, the tab keeps its structure and says so. It shows the
  files again when the machine reconnects.
- The tab follows the "Inspecting" choice in the top bar. A branch with no worktree yet
  shows the base branch, with a note that says so.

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
phone's web view. The mock uses it, from one bundle in
[third_party/codemirror/](../third_party/codemirror/README.md), because the mock has no
build step. The Pierre packages remain the choice for the diffs in the Git tab.

## Plans written as HTML pages

The owner decided this on 2026-11-11. It is agreed and not built. From now on,
every plan in LGTM Studio is an HTML page. Planner agents fill in one template, and the
page is written to get the point across to the owner in a human-friendly way. The
plans the agents work from keep their full detail. Each sprint has its own plan, shown on
the sprint page beside the sprint's tasks. The tasks are the short version of the plan,
and each task links to the part of the plan it carries out. The mock shows sprint LS-A01-7
with a real LGTM Studio plan converted to HTML. The template is not written yet.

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

The owner asked for this on 2026-11-11. It is agreed and not built in the engine. The
owner can send files and images to an agent with a message. They come from a paperclip
button in the message box, from a drop on the message box, or from a paste. Images show
as small pictures before sending and as larger pictures in the thread. Other files show
as a name and a size. The mock limits each file to 100 megabytes, and that limit is not
decided. The engine would need to store the files, pass them to the agent's harness, and
serve them back to every client through the client API.

Large photos are resized before they are sent, decided by the owner on 2026-11-11. A photo
from a phone can be 50 megabytes or more, and the models scale large images down anyway.
The rules the mock follows are these:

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

The service must apply the same rules to images that other clients send at full size. The
common server image library, sharp, cannot read HEIC in its standard build, so the service
needs a separate converter for it.

### Safety of uploaded files, required by the owner

The owner set this requirement on 2026-11-14.
An uploaded file is untrusted data, even from a signed-in owner page, because a page or a pasted file can carry a malicious payload.
The path of a file is: the page, then the server, then the client machine that runs the agent, then the agent's harness.
Every step on that path must be safe on its own.
The design must meet these points before any upload is built.

- The library that parses uploads on the server must be a well-maintained one with a record of security fixes. The choice and its reasons are written down before it is used.
- The server enforces a size limit and a count limit while the bytes arrive, not after.
- The server never trusts the file name, the folder path or the declared type that the page sends. It gives each file its own stored name. It finds the real type from the bytes.
- The server stores uploads outside every project folder and outside every folder it serves. It never runs an upload, and never unpacks an archive.
- The server and the client machine treat image decoding as dangerous. Decoding and converting run with tight limits on memory, time and image size, apart from the main service process if possible.
- A drawing in the Scalable Vector Graphics format can carry scripts. It is never shown as a live page element. It is shown as a flat picture or as a file.
- A file served back to a page is sent with headers that stop the browser from running it or guessing its type.
- The client machine checks a file again when the server forwards it: size, stored name and type. It does not rely on the server's checks alone.
- The agent's harness receives a file as data in a folder made for that message. The file never lands in the worktree unless the owner asks.
- Agents cannot upload through this path. Only the owner's signed-in page can.
- A security review with real malicious samples is part of the work, and SECURITY.md gains a section for it.

## Pushing a finished project and opening its pull request

The owner review flow was connected to GitHub.com on 2026-11-17.
Prepare pushes the registered project branch with the service user's signed-in GitHub CLI and creates or reuses an open pull request.
Approval requests a merge commit and conditionally fast-forwards the local base.
The existing review area shows the mode, provider link, state, and local update result.
Missing GitHub support keeps the explained local merge fallback.
Automatic push triggers and manual provider text editing below remain planned.
The pull request flow reads the live remote base independently of stored pull request metadata.
A fresh owner approval reconciles a confirmed remote merge after a lost receipt.
Refresh always reads Git state and pushes only a changed project head.
Hosted comparisons use the fetched live remote base even when the local base is dirty or behind.
Prepare also recognizes an exact-head request merged elsewhere after a previous refusal.
Reusing an open request refreshes its redacted description.

The owner raised this on 2026-11-12 and decided its shape the same day. It is
**agreed**, and it is not built in the engine or the mock. Agents merge their work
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
- **No remote.** A repository without a remote keeps the local merge that the mock
  shows today.

The fix-sprint exception in rule 7 of AGENTS.md could use the same path, with the pull
request merged automatically after a passing full test run.

## Simple editing in the Files tab

The owner raised this on 2026-11-12 and decided its shape the same day. It is
**agreed**, and the mock shows it. It was built on the branch `area/files-settings` on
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
  for the commit message, and it commits that one file as the owner. The message can be
  written by the cheap model, as in the Git tab.
- The base branch is read-only, because agents never edit it directly.
- When the worktree's agent is working, the tab says so above the file. After a save, that
  agent is told which file the owner changed.
- A save carries the version of the file that the owner opened. If an agent changed the
  file since then, the save is refused and the owner sees both versions. The mock does not
  show this case.
- Writes follow the same path check as reads, and nothing under `.git` can be written.
- Every action is a client API call, as rule 5 of AGENTS.md requires.

## A database tab with one keeper of migration numbers

The owner raised this on 2026-11-12 and decided its shape the same day. It is
**agreed**, and it is not built in the engine or the mock.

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
The mock and the live website now provide this page.
The old address opens Harnesses.
Harness defaults now live beside the accounts.

## A harness installer

The owner asked for this on 2026-11-13.
LGTM Studio installs a missing harness by itself.
The page shows the install script before it runs.
The engine now provides owner-only status, recipe, install, and local sign-in reads.
Gemini CLI has a pinned npm recipe with a dependency lockfile.
Automatic installs disable package scripts.
Claude Code and Cursor show their official commands for the owner to run manually.
The bundled Claude and Codex runtimes count as installed without separate command-line installations.
Codex has nothing to install separately.
The installer checks the staged manifests and installed package metadata before running a new executable.
The engine checks managed file hashes before running an installed harness.
Provider sign-in stays in the owner's terminal.

## Notifications with more than one kind of delivery

The owner asked for this on 2026-11-13.
The page and its navigation entry are named "Notifications".
Delivery kinds are added, starting with email and ntfy, and others may follow.
Email is sent through the user's own mail account, with the user's own credentials or key.
LGTM Studio's maker never sends the email.

The engine and website support independent email and ntfy delivery as of 2026-11-13.
Email uses the owner's Simple Mail Transfer Protocol (SMTP) server through Nodemailer.
The owner can remove its settings and store its password from the terminal.
Quiet hours expose a held state and allow an override for agent failures, account problems, and a web server outage.
Each configured carrier has an enable switch and a test action.
Tests report whether that carrier accepted the message.
Quiet hours use a start, an end, and a named time zone.
The owner can let failure alerts through during quiet hours.
Sprint completion events raise sprint alerts, which are off by default.
Opening an owner merge review raises a merge alert.
Passwords and access tokens stay in the owner's secret store.
Clients receive only whether a secret is set.


## A Workflows tab with a visual editor

The owner asked for this on 2026-11-13.
The build loop is shown in a "Workflows" tab.
A user sees the default workflow as a picture.
A user clones it and changes the copy in a visual editor.
A user can also make a workflow from nothing.
The definition store, typed API, terminal commands, and visual clone editor are implemented.
The format and storage rules are in [the workflow document](workflows.md).
The visual editor can add and remove every phase and block in a copy.
A separate creation action remains planned.
A step can start another workflow, and the limits of a run hold for every run below it (since 2026-12-24).
An action that starts another action, and a runner that asks another runner by itself, are not built.

## Model choices before an agent starts

The client application programming interface can discover a harness account's model choices.
The engine opens a temporary Agent Client Protocol session without sending a prompt.
The engine closes the harness before the request finishes.
The result keeps the exact model identifiers and the reported labels.
A separate reason explains an unavailable model list or effort list.
The engine remembers successful results for five minutes in memory.
A client can explicitly refresh a result.
A client can request a model's effort choices.
Reports remain separate for each account and selected model.
The live website uses these reports for its model choices.

Failures and empty reports are remembered for thirty seconds.
Concurrent requests for one report share a discovery session.
At most two discovery sessions run in the engine process at once.
Service settings shows each harness's report as it arrives.

## Discovery without persistent harness history

A future harness-specific discovery mode could disable session persistence through supported harness interfaces.
It must preserve the account's login and the owner's existing history.
The investigation and its limits are recorded in issue 719.


## Git actions after the website connection

The owner requested the remaining Git actions on 2026-11-13.
The local engine, client application programming interface, command-line program, and live website now support aborting a merge, reopening a resolved file, sending a main review back with a reason, updating from a registered parent, and integrating a registered builder worktree into its team.
The owner approves every merge into the base branch.
Sending a review back records a distinct outcome and addresses its reason to the project lead on the board.
Git text generation needs an owner-configured account and model with a bounded short-task execution boundary.
Hosted pull request editing now has a durable GitHub delivery record.
It still needs an authenticated provider text update action.
Those generation and editing controls remain refused until their prerequisites exist.
Remote-machine Git remains unavailable.

## Sign in to a harness from the page, with a login folder for each account

The owner asked for this on 2026-11-14.
"Add account" on the "Harnesses" page should run the harness's sign-in for the owner, in a terminal shown beside the dialog.
Each added account should get its own login folder under `~/.lgtm`, made by the service, so one harness can hold two sign-ins.
The builder `s7-signin` is building both.

## A choice between the bundled harness program and the one installed on the machine

The owner asked on 2026-11-14 whether agents should run the vendor's installed program and not the copy that arrives with the adapter package.
Today the engine runs the copy that the Agent Client Protocol adapter depends on, at the version the lockfile pins.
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
Today it holds login folders under `~/.lgtm/accounts/<harness>/<account id>` and workflow overrides.
The service's data lives elsewhere, in `~/.local/state/lgtm`.
The layout has not been designed as a whole.
The design should say what each folder holds, which files are secret, and what a backup must include.

## A better build loop

The owner said on 2026-11-14 that the current build loop is not good enough and needs a better way.
No replacement has been designed.
The owner wants the Terminal finished first.

## A full-size OpenPencil editor beside the chat

The owner asked for this on 2026-11-14.
In edit mode on the Mocks screen, the OpenPencil editor sits in a small area.
A maximize button should let the editor fill the page, with all of OpenPencil's own tools.
The chat stays open at the side while the editor is maximized.
The button returns the screen to its normal layout when it is pressed again.
This changes the look of an existing screen, so it needs the owner's approval of a mock first.

## Click an object in a mock to refer to it in the chat

The owner asked for this on 2026-11-14.
In view mode on the Mocks screen, the owner should be able to click one object in a mock.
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
The worktree and branch that the agent uses are undecided.
How the change is merged is undecided.
How the agent appears in the tree is undecided.
This feature is not built in unit s10-lead.

## The lead has two independent permissions, allowed by default.

Requested by the owner on 2026-11-15.
The owner decided that these settings are lead permissions, not approvals, and that each one says what it allows the lead to do.
The permission for project planning is allowed by default, because creating sprints, teams and tasks is the lead's main job.
The owner's concern was a lead that jumped straight to building before it understood the request.
The lead must first work with the owner to understand the request.
Both permissions are allowed by default.
The owner noted that the building permission need not depend on the end result, and accepted it as it is for now.
Each permission gets a dropdown with the options "Allowed", "Not allowed" and "Always ask for permission".

Unit s11-permissions builds this change.
"Lead permissions" replaces "Approvals" in Project settings.
"Project planning" says, "The lead can create sprints, teams and tasks."
"Starting work" says, "The lead can start workers and move tasks out of the queue."
Each dropdown offers "Allowed", "Not allowed" and "Always ask for permission", in that order.
Both permissions default to "Allowed" on new projects and existing projects without a recorded setting.
Only the owner can change a setting through the website, the command-line interface or the client application programming interface (API).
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

A new project still starts in Define.
The lead first works with the owner to understand the goal and agree the end result.
It asks an ordinary confirmation question before creating sprints, teams or tasks.
A permission allowed by default does not remove that conversation.
The opening instruction keeps the small-work and nitpick paths requested on 2026-11-14.
If an action is refused because a permission requires a request, the lead uses `ask` with `projectApproval`.
If an action is refused because the permission is off, the lead tells the owner and stops attempting that action.

## Project stages follow newly recorded planning and work.

Fixed after review of unit s11-permissions on 2026-11-15.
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


## Project settings controls awaiting engine support

Unit s14 hides unsupported settings on the website through its build-time replacement.
This is the orchestrator's choice for the owner's question about hiding controls or labelling them “Not built yet”.
The owner can overrule that choice.
The standalone mock keeps the complete sample design.

- The task label prefix needs a stored project prefix and task label allocation that uses it.
- The base branch is now a stored repository setting, implemented by unit s30.
  The owner command `project.repository.base.set` validates an existing local branch.
  It refuses an open review, an unfinished Git operation, an active merge, or an unfinished project creation.
  The website shows the recorded base through its existing branch display.
  A website control for changing the base branch remains unbuilt.
  The command line and client application programming interface can change it now.
  The main checkout must still have that base checked out for project creation and local review approval.
- The project permission picker needs an owner setting and a defined way to apply it across existing agents without exceeding their permission ceilings.
- Write tests first needs a stored project policy and enforcement by the build workflow.
- Agent review needs a stored project policy and enforcement when assigning reviewers and handing off work.
- Remove agent credits when merging needs a stored project policy and a merge path that applies it without rewriting unrelated commits.
- Assignment needs stored work-kind choices for the harness, model and effort.
  It needs owner approval, delivery of that approval to the lead, and enforcement when agents start.
  Its Approve action, Every row model picker and Apply action need that same engine support.
- The lead subscription picker needs a supported account reassignment command and defined handling for the running lead's session.
  The website keeps the current subscription as a read-only fact beside its working model and effort controls.
- Need-to-know needs a stored team policy and enforcement in the board's read and delivery rules.

The machine row already shows the registered machine as a read-only fact.
Changing project placement remains unavailable until machine pairing exists.

## Optional removal of a deleted project's worktree folder

Project deletion currently keeps all folders and branches on disk.
The engine has no public worktree removal operation.
The internal rollback for a refused worker allocation only removes its unchanged new checkout.
The website therefore has no removal checkbox.
A future removal path must prove that the engine created the exact worktree for that project.
It must verify the worktree's identity and refuse uncommitted changes.
It must never remove a branch or an externally registered folder.

## Automatic worker worktrees

State: Implemented in unit s23-worktrees, pending merge.

Starting a project worker allocates a registered child worktree and a safe worker branch.
The starter's current committed head supplies its starting point.
The owner can select a project through the client application programming interface.
The start command can select an existing registered worktree for a reviewer or another intentional reuse.
Leads keep their current checkout.
The existing website shows the worker in its Git, Files, and Terminal choices.
Resume and recovery reuse the stored folder.
Removal preserves worktrees and branches.
Agent callers use read-only permission when selecting another checkout.
The same rule applies when a lead's supplied folder resolves into another registered project checkout.
An owner can select a registered project checkout at any permission level.
Implicit owner project discovery applies only to worker roles.
Test runners receive their own writable worktree after the lead merges the builder's branch.
An agent that is not a lead must own the checkout it allocates from.
Resume refuses a checkout that now belongs to another agent.
Allocation accepts an uncommitted source and copies only its last commit.
An unchanged sessionless allocation can be reused after a harness start fails.
That retry keeps its worktree identifier and updates its owner.
Remote allocation waits for machine pairing.

The owner's decision of 2026-11-17 permits lead starts in registered worktrees inside home.
Only the starter's current project worktree, team worktrees and engine allocations grant that exception.
The home itself, state folder, plugin root, home dotdirectories and configured login folders remain protected.
Recovery and resume refresh the registration before spawning.

## Automatic permission defaults

State: Implemented in unit s26, under the owner's decision of 2026-11-17.

New harness defaults use `auto` for project leads.
A worker start without a permission level uses the lowest of `auto`, the saved harness default and its starter's level.
The ordered levels are `read-only`, `ask`, `edit`, `auto` and `full`.
Claude uses its `auto` mode.
Codex uses its `agent` automatic review mode.
An unsupported or historical mapping falls back to edit and reports that fact in harness status.
The website offers Automatic review alongside the existing choices.
Existing agents keep their levels.
Unrelated owner edits, custom permission mappings and non-ask harness defaults are kept.
Factory-identical permission mappings and reported modes receive automatic mode fields at read time, even when other fields were edited.
Every stored ask default reads as auto under the owner's decision of 2026-11-17.
The website never offered a control for that harness field.

## Reconciliation of interrupted worker allocations

State: Idea.

A durable allocation intent could reconcile a Git checkout created just before a hard service crash.
The recovery path would verify the original folder and branch identities before registering or removing anything.
See issue 1254 in `docs/issues.md`.

## Removal of finished worker checkouts

State: Idea.

An owner-directed command could remove a worker checkout after proving that its branch is merged into its parent and that its folder is clean.
See issue 1253 in `docs/issues.md`.

## Roster work descriptions from existing tasks and threads

State: Built in unit s25-smallfix.

The roster shows an active task title for a working agent when one is available.
Without an active task, it uses the latest mapped tool summary or delivered message from the thread it already reads.
The description preserves redaction and occupies one bounded line.
An idle or stopped agent retains its lifecycle description.
See issues s25-3 and s25-5 in `docs/issues.md`.

## A website control for a harness's default permission

State: Planned as an idea recorded in round 3 of unit s26.

The website does not offer a control for a harness's `defaultPermission` field.
The owner can currently choose a project lead permission in the existing Defaults editor.
A future harness control should let the owner choose that separate harness default.
It needs a stored indication of an explicit choice so a newly chosen ask default can survive the historical upgrade.
This unit adds no website control.

## A terminal view of each harness

State: Idea. Requested by the owner on 2026-11-17, to be added later.

The owner wants to see a harness's own terminal program from the website, as a view of an agent.
The "Terminal, Git, machines, and subscriptions" section above already plans a main conversation that can switch to a terminal, and taking over an agent's terminal.
An agent run in ACP (Agent Client Protocol) mode has no terminal program to show, so this view depends on the interactive run mode or on a rendering of the agent's session.
`SECURITY.md` governs who may read and type into such a terminal.

## Keyboard shortcuts for navigation

State: Idea. Requested by the owner on 2026-11-17, to be added later.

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
The client application programming interface (API) accepts the same optional lead selection for placement preview and project creation.
The engine validates the selection before allocating a project, and a retried creation keeps its recorded lead.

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

State: Idea. Requested by the owner on 2026-11-19, after using both issue 940 projects.
The layout and the interaction rules still need the owner's agreement.

The owner wants precise control while agreeing what a project will build.
The current question card contains the lead's whole proposal and can bundle several decisions into one answer.
The owner suggested a chat-centric Define view, with suggestions beside the conversation.
The end-result document should be a persistent draft that the lead's harness edits as the conversation develops.
The owner should be able to see the current proposed result without reconstructing it from older messages or cards.

The proposed direction is a main conversation beside the current end-result draft and its unresolved questions.
Each question would have its own answer, so accepting one suggestion would not accept unrelated choices.
Suggestions would identify the statement they change.
The draft would distinguish proposed wording from agreed wording and show subsequent changes.
Agreement on the end result would be separate from permission to plan or start work.
Small projects should be able to finish Define without inventing a sprint structure.

Whether this is a new tab or a different opening view of the existing project is undecided.
Direct owner editing, the treatment of conflicting edits, and the exact approval controls are also undecided.
The existing website remains the only website.
Any implementation must expose the same document and decision actions through the client application programming interface (API).
Issue 1464 records the observed question-card defect separately from this broader idea.

## A repository board with project prefixes on its tickets

State: Idea. Requested by the owner on 2026-11-19, to be changed later.

The owner wants the work board at the repository level.
Each ticket would show a prefix identifying its project.
The reason is that a separate board is mostly wasted space for a small project.
The repository board would make work across those projects visible together.

The ticket unit, the relationship to existing sprint and task records, and the prefix format are undecided.
Filtering the shared board to one project and any separate treatment for very large projects still need design.
This request concerns the work board shown on the website.
It does not decide changes to the agents' message-board channels, delivery rules or access boundaries.

## A "Where is your workspace?" setting in the Service settings

State: Built on 2026-11-20 in unit s32-workspacesetting.
The owner requested it on 2026-11-20.

The workspace folder is the one folder that must contain every repository that LGTM Studio may work in.
The owner can choose it in the first-run steps.
The Service settings screen now asks "Where is your workspace?" in Defaults.
The command `project.settings.set` remains available too.

It shows the current folder and lets the owner change it.
The engine validates the folder as an existing absolute directory.
The helper says, "LGTM Studio's Git commands work in every repository under this folder."
A change that excludes a registered repository is refused with the first excluded repository's name and path.
An unchanged folder skips containment validation so legacy installations can still save other settings.
A changed folder must contain every registered repository, location, workspace and common Git directory.
Repositories without projects still count.
Saving the folder preserves the other settings, including the lead defaults and the explicit permission marker.
The standalone mock uses Maya Okafor's sample path.

Issue 1466 records the fault that led to the request: a repository in a sibling folder could not be registered.
On 2026-11-20 the owner's own workspace folder was widened by command from one folder of projects to its parent.

## Website controls for repository worktree preparation

State: To build.
Recorded during unit s31 on 2026-11-20.

The owner can set copied path patterns, submodule initialization and agent instructions through the client application programming interface (API) command `project.repository.preparation.set`.
Repository reads include those settings.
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

State: Idea. Stated by the owner on 2026-11-20, a little after the entry above.

The owner is thinking of a vault that is built into LGTM Studio.
The server process holds the vault, and the vault is encrypted where it is stored.
The vault holds the environment variables of each repository and similar values.
When a project is launched, it is given access to the vault.

The owner also said that LGTM Studio will move from a single program to a server with a client website.
How the vault and the other parts are split between server and client is not decided; the owner will discuss it.

Undecided: what unlocks the vault when the server starts, and where its key lives.

The owner said on 2026-11-24 that OpenBao is launched and is where the secrets are held.
OpenBao is an open-source vault, forked from HashiCorp Vault.
This repository has no code or setting for OpenBao yet, so how the server reaches it is not written down.
The owner prefers a GitHub App for the server's access to GitHub, so that clients share one delegated access and the owner does not log in on each client.
The app's private key would be kept in OpenBao.
Decided by the owner on 2026-11-24: pushes and pull requests appear as the app's bot by default. The owner can choose to appear as themselves, for the whole service or for one project. Both settings are drawn on sample data in `src/client/ui/`. The engine has neither.
Undecided: whether a project receives the whole repository scope or named values only.
Undecided: how this relates to the existing stored account secrets.

## A repository agent that works in the main checkout and prepares a repository for projects

State: Idea. Requested by the owner on 2026-11-20.

The owner wants one agent per repository, at the repository level and above its projects.
It always works in the main checkout only.
The owner talks to it about one-off matters of that repository.

Its first job starts by itself when a repository is added.
Its automatic first prompt asks the agent to verify that the repository is ready to work.
The prompt points the agent to the relevant documents of LGTM Studio.
It asks the agent first to go through the repository and work out what it is.
The agent then fills in what LGTM Studio needs as configuration for that repository.
Examples are the base branch, the files to copy into new worktrees, submodules, setup instructions, environment variables and the test commands.
If the repository has tests, running them is part of that first run.
The result is saved to the main checkout.
After that, the repository is ready: the owner starts a new project, states the goal, and the work gets done.

This extends the earlier entry "A project setup agent", which would produce a `.lgtm` folder.
It depends on worktree preparation (issue 1469) and on the environment variables entry above.

Undecided: the agent's permission level in the main checkout, since agents never edit the base branch today.
Undecided: whether the saved configuration lives in the repository's `.lgtm` folder, in engine state, or both.
Undecided: how the agent appears in the navigation, and whether it stays running or starts on demand.

## A better Define phase

State: In design by the owner from 2026-11-20, with a separate design agent.

The owner finds the present Define phase poor and wants a much better user experience for it.
When a project starts with a goal, the Define agent must read the repository, run scripts where needed, ask questions, and then produce the end-result document.
The entry "A Define workspace with a conversation and an evolving end-result document" and issue 1464 record earlier observations.
The design is worked out in the mock first; nothing here is decided yet.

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
The open questions of a Define record do not yet count in the sidebar, the bell or Home.

## Bringing a repository's existing mocks into LGTM Studio, and support for other languages and tools

State: Idea. Stated by the owner on 2026-11-20, after registering a second repository.

### The problem the owner saw

The second repository is registered, but LGTM Studio shows no mocks for it.
That repository already has its own mock application, a separate package that runs the product's real components on sample data.
It also already has a design file in the Figma format.
LGTM Studio has no way to take either of them in.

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

State: Idea. Decided in direction by the owner on 2026-11-20. This corrects the entry "Bringing a repository's existing mocks into LGTM Studio, and support for other languages and tools".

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

State: Idea. Requested by the owner on 2026-11-20.

The owner wants to link an account at a repository hosting service to LGTM Studio.
With a linked account, the owner adds a repository directly from that service, without first cloning it by hand.
The owner named the largest services: GitHub, GitLab and Bitbucket.

Today a repository is added only by the path of a folder that already exists on the machine.
The pull request flow uses the `gh` command with whatever account it is signed in to, and supports GitHub only.

What this would add:

- A linked account per hosting service, shown in the settings beside the harness accounts.
- A list of the repositories that the account can reach, to choose from when adding a repository.
- A clone into the workspace folder, followed by the same registration as today, including the recorded base branch.
- The same linked account then serves pull request delivery for that repository.

Undecided: how each account is linked, for example a sign-in in the browser, a stored token, or the service's own command-line tool.
Undecided: where the credential is kept; the entry "A built-in vault in the server process" is the likely place.
Undecided: pull request delivery for GitLab and Bitbucket, which the present GitHub flow does not cover.
Undecided: self-hosted instances of these services.
`SECURITY.md` governs this, because a hosting credential can push code; accounts and secrets stay with the owner.

## A server, a client and a website as three separate pieces

State: Direction stated by the owner on 2026-11-20. Not designed.

The owner wants LGTM Studio split into a server, a client process on each working machine, and a website that can also be hosted by itself.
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
That choice sends report text to the selected client and its configured Small jobs model.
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

State: Idea. The owner will design it; agreed on 2026-11-20.

### What happens today

LGTM Studio composes an agent's purpose from the built-in role text, the owner's overrides and the per-repository note.
It sends that text inside the first message of the agent's session.
The owner's first message is therefore shown with the whole role text in front of it; issue 1542 records this.

An agent in a project also runs with the owner's ordinary harness settings.
It loads the repository's `CLAUDE.md` or `AGENTS.md`, the owner's memory notes and the owner's session-start hooks.
Issue 946 records this and waits for the owner's decision.

### What the owner wants decided

- How the purpose reaches the agent without appearing in the chat as the owner's message. The owner asked whether a session-start hook can inject it.
- Which settings, hooks and memory an agent in a project gets, and which of the owner's own it must not get.

### Notes for the design

- A session-start hook exists in Claude Code and can inject text. What other harnesses offer in the mode LGTM Studio drives them in has not been checked.
- The board, the roster and the thread view must not depend on the harness, so a hook cannot be the only way.
- Other ways to consider: a system prompt passed when the session is created, where the harness allows it; or keeping the first message and hiding the role text in the thread.
- A general rule belongs in the built-in role text; a repository's own facts belong in its `AGENTS.md`, `CLAUDE.md` or `.lgtm` folder. The owner said this on 2026-11-20 about the submodule note set for one repository.
- The entry "Environment variables that LGTM Studio gives to agents" is related: a hook can read such a variable and stay quiet inside a project.

## Watchers that LGTM Studio runs and manages, for stale agents and for waiting on work

State: Idea. Requested by the owner on 2026-11-22.

### The problem

An agent that waits for something starts its own watcher today.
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
Neither lets an agent say "wake me when this condition holds".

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
- How watches fit the direction for a server and clients on several machines.

## Executions: builds and tests as workflow files that LGTM Studio runs

State: Idea. Stated by the owner on 2026-11-23. The owner said the details wait until this is built.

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

LGTM Studio could support GitHub Actions itself, so that an existing workflow file drops in and works.
That would require support for GitHub Actions plugins as well.

Decided by the owner on 2026-11-23: a workflow is a GitHub Actions workflow file, used one to one.
The same workflow files give build workflows and test workflows.
The owner wants them as the managed way to test the software and to make builds.
The name of the screen is "Actions", not "Executions", as the owner decided on 2026-11-23.
The word "workflow" stays with the build loop and its replacements.
Undecided: which parts of GitHub Actions a first version runs, such as actions from the marketplace, runners and secrets.
Undecided: what "synced" means for uncommitted changes, and how secrets reach a run.
Undecided: how this joins the testing work that is being built now and the mockups module's per-language frameworks.
A rename of an existing tab is a change to an existing screen and needs the owner's approval when it is built.

## Automatic compaction, clearing and handover of long-running agent sessions

State: Idea. Stated by the owner on 2026-11-23.

### The problem

A project can stay open for months, so an agent's session can run for months.
The owner says that is not right.
LGTM Studio has no rule today for when a conversation is compacted or cleared; each harness compacts by its own rule when its context fills.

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

### What is undecided

Where the dollar prices come from is undecided; the mock's prices are invented.
Which limits each harness can report is undecided, and so is the form for a harness that reports neither a five-hour nor a weekly limit.
Which agent writes the findings, and when it runs, is undecided.
Where a guardrail is stored is not built or settled in detail; the section "Where a guardrail goes" below holds the owner's direction.
Whether a guardrail needs the owner's approval before it takes effect is undecided.
The engine's stored turn usage holds input and cache token counts; it holds no price and no stage, and the record read on 2026-11-20 had no output token count.
The engine and the client API have no usage read for the website yet, so the live website does not show this page.

### Where a guardrail goes

The owner said on 2026-11-20 that the agent that writes a finding could decide whether its guardrail is generic or specific to one repository.
The draft follows that: each guardrail arrives with a scope the agent chose, either the repository's name or "Every repository".
The owner can switch the scope in the guardrail box before adding it.
A guardrail for one repository would go into that repository's `.lgtm` folder.
A guardrail for every repository would go into `~/.lgtm`.
The designer's recommendation is that a guardrail never goes into `CLAUDE.md` or `AGENTS.md`.
It should attach to one step or one role of the workflow, so that only the agent doing that step reads it.
Where the engine can enforce a guardrail itself, such as a limit on review rounds, it should be a workflow rule and cost no context at all.
This recommendation awaits the owner's decision.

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
State: Suggested. The owner has decided none of them.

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
- How narrow Git and Files may get beside the conversation. See issue 1555 in `docs/issues.md`.
- A setting that flips the whole project: the conversation on the right, the view's list on the left, and the content in the middle. The owner named this on 2026-11-21. Cursor is laid out that way.
- Whether the lead may move the owner's screen by itself, or only offer a link. The mock offers a link. The engine needs a way for an agent to name a place in the website: a view, an agent, a message, a sprint or a file.
- Whether the two panel buttons stay in the row of views. Two other layouts were named: a close button in each panel's own header with a strip on the edge to reopen it, or one group of layout buttons in the top bar.

### A move on the board is gated, and it starts a team

The owner decided this on 2026-11-21, and the mock shows it. The engine does not have it.

- Each lane has needs. A sprint enters the lane only when they are met. The mock's needs are a first guess: In progress needs the sprints it depends on and an approved plan, Review needs every task done and a passing full run, and Done needs a clean review and the merge.
- The needs belong to the workflow, not to the website. A workflow override in `~/.lgtm` or in a repository's `.lgtm` should be able to change them.
- A move into Planned, In progress or Review starts that lane's team. The project lead is told and does not create the team.
- A forced move skips the needs. It is made from the sprint's page, after a question that lists what is skipped. The lead is told what was forced past.
- Not decided: what a move back does to a team that is working. The mock stops a team that was started for that sprint alone.
- Not decided: whether a forced move needs anything more than one question, such as a typed reason.

### Vercel's UI SDK and the lead's control of the website

The designer raised this on 2026-11-21, after the evaluation of the sprint page. Nothing is decided.

- UI SDK is a library of headless parts: menus, dialogs, tabs, selects and drag and drop, with their keyboard, focus and screen-reader behaviour. It is a 0.x beta under the Apache License 2.0.
- The mock's menu and dialog are its own small components. The evaluation found gaps in both that UI SDK's parts do not have. See issue 1561 in `docs/issues.md`.
- UI SDK also has a bridge that lets an agent read a page's controls by name and use them, with a rule for what needs a person. This is one way to build the owner's wish of 2026-11-21 that the project lead can take him to a place in the website.
- The mock has no build step and loads nothing from the network, and UI SDK has no Preact package. Its web components would be the way in. That is a change of foundation for the live website, so it needs the owner's decision and a small trial first.

### What "a customizable board" can mean

The owner asked on 2026-11-21 how the board could be customizable, since its lanes are the workflow.
The designer's answer has two layers.

- **The view is the owner's to change, and it changes nothing for the agents.** This covers the order of cards, grouping by epic or team, which lanes are folded, which fields a card shows, and saved filters.
- **The lanes are the workflow's stages.** Adding, removing or renaming a lane changes what the agents do. That belongs in a workflow override in `~/.lgtm` or in the repository's `.lgtm`, and the board then draws whatever stages the workflow names.

### What else the Questions view could hold

The Questions view of 2026-11-22 lists the questions that agents ask in a project. It is a prototype in the mock, and issue 1567 in `docs/issues.md` tracks it.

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

A repository has no conversation of its own today. Only a project has one, with its lead.

- **A repository chatbot.** The owner wants to talk to an agent about the whole repository, outside any project.

### The repository as the place for project management

The owner said the repository level is meant for project management.

- **The board moves up.** A repository shows the board of all its projects.
- **A project shows a filtered board.** The project's view is the same board with only its own sprints.
- **A roadmap.** The repository also shows a roadmap.

### The Design view inside a project

- **A project may change the design.** The owner asked whether the Design view also belongs in a project. It may clash with the Mocks view, which already shows a project's screens.

### A short and a detailed End result

- **Two forms of one document.** The owner asked whether the End result should have a concise view and a detailed view. The port now shows the concise one: each statement on one line.

## Environment groups that a project lead assigns to build teams

State: Idea. Stated by the owner on 2026-11-23.

A repository's environment values are grouped.
When a project lead assigns work to a build team, it also assigns the groups that team needs.
A team receives only its assigned groups.
A repository-level agent has all of the repository's environment values.

This answers which environment files an agent receives: none by default, and a named group by assignment.
Until it is built, the per-repository `copyPaths` setting is the only way, and it gives a copied file to every agent of the repository.

Related entries: "A built-in vault in the server process" would hold the values, and "Environment variables that LGTM Studio gives to agents" would deliver them.
"A repository agent that works in the main checkout and prepares a repository for projects" is the repository-level agent.

Undecided: who defines the groups, the owner or the repository agent with the owner's approval.
Undecided: whether a lead may assign any group by itself, or some groups need the owner's approval, for example production credentials.
Undecided: whether a group is delivered as files in the worktree, as variables in the agent's shell, or only to a run under "Executions".
Undecided: how a group is taken back when a team closes.
`SECURITY.md` governs this; accounts and secrets stay with the owner.

## A map of the codebase, so that an owner who does not read the code can follow changes

State: Partly built. The owner chose Floorplan on 2026-11-23. Unit s33-codemap adds the engine, client application programming interface (API) and command-line surface.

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

The owner can read map status with `project.map`.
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

The Map view is drawn in the website, `src/client/ui/`, since 2026-11-23, with its "Build map" and "Update map" buttons.
It reads the map through the new contract, `src/contracts/proto/lgtm/v1/map.proto`, from the mock server.
The live website and the engine's `project.map` commands are not joined to it. That is issue 1614.
Joining "Recent work" to project units remains unbuilt.

### How it could fit LGTM Studio

- A "Map" view per repository or per project, showing the map for that worktree.
- "Recent work" joined to a project's units and its review, so the owner sees which parts a unit touched.
- The repository agent builds the first map during onboarding; a build team's lead updates it when a unit closes.
- The blueprint mode, a map drawn from a specification, relates to the Define phase.

### Undecided

- Where the map is stored. Floorplan keeps it uncommitted in the checkout. A project has many worktrees, and the direction for a server keeps project data in the server.
- Who pays for the map: the first map of a large repository describes every file and uses the account's allowance.
- Whether its screen list fits repositories that are not web applications.

## The terminal as a panel, opened from the sidebar

State: Drawn in the port on 2026-11-23, by the owner's description.

The owner asked for the terminal to leave the row of views.
It opens under the view, as it does in VS Code, from a seventh item in the sidebar and with Control and the backtick key.
It opens in the project that is open.
What happens when the owner switches projects with the terminal open is not decided. That is issue 1594, item 2.

## A command center for a project and for a repository

State: drawn in `src/client/ui/` on sample data. The owner chose the grid for both on 2026-11-24, out of three layouts of each. Nothing is wired.

The owner decided on 2026-11-23 that a command center is the landing page, because the board is not the right landing page.
A command center is made of widgets.
A widget is like one of the views, except Files and Terminal, and shows a status, such as what agents are doing and the throughput.
On a repository, the widgets are closer to analytics.
A command center can later become a custom dashboard that a person builds.

- **A project's command center.** It is the first view of a project that is past Define. Its widgets are what waits for the owner, who works now, the progress through the phases, the sprints under way, the tasks finished, the checks, the usage and the latest commits.
- **A repository's command center.** It is the first view of a repository. Its widgets are the projects, the plan, what waits for the owner in any project, the sprints merged, the full runs, the usage by project, the base branch and the checkouts.
- **A grid of widgets.** Three layouts of each were drawn, and the owner chose the grid. The two that lost, a list of what waits and a wide panel of the current state, are described in [docs/research/2026-11-23-command-center-references.md](research/2026-11-23-command-center-references.md).
- **Custom dashboards, a first step.** The "Widgets" menu shows and hides widgets. "Arrange the widgets" moves a widget earlier or later and makes it one or two columns wide. The browser remembers it. Dragging a widget, more than one dashboard, and keeping the arrangement on the server are not built.
- **Add a repository by its link, or from GitHub.** Decided by the owner on 2026-11-24. The server tracks a repository by its link and clones nothing. "Set up" clones it on one client machine and starts its repository agent. A connected GitHub account lists its repositories. Drawn on sample data in `src/client/ui/`. The engine, the contract and the GitHub connection are not built. Other hosts than GitHub are an idea for later.
- **A terminal opens where the agent of the open place works.** Decided by the owner on 2026-11-24. A project's terminal opens in its worktree, a repository's in its main checkout, and any other page asks for the place. The server only passes the session on, so a machine that runs only the server gets no terminal. Drawn on sample data.

## A repository agent, and the repository's main checkout

State: drawn in `src/client/ui/` on sample data. The engine has no repository agent.

The owner decided on 2026-11-23 to add a repository agent, so that a repository is equal to a project.
The repository has its main checkout, and the Browser page and the other views work there.
The owner works with the repository agent on an overall list of what the owner wants.
The repository agent makes projects from that list.
It fills in epics and some tasks on the board, and the projects then fill in more.

- **What is drawn.** A repository opens like a project. The repository agent's conversation is on the left. The views are the command center, Board, Design, Files and Git. The Board holds the sprints of every project of the repository. Design holds the drawn screens of the main checkout, the design file, the Browser page and the architecture. Each view shows the main checkout on the base branch.
- **The plan.** The repository agent keeps a list of what the owner wants from the repository. A line is done, or it has a project, or it has none. A line with no project has a "New project" button, which opens the new project dialog with the line as the goal.
- **The contract.** A preview and a map can now belong to a repository's main checkout. `preview.proto` and `map.proto` have a `repository_id` for that.
- **What is not drawn.** The repository agent filling epics and tasks on a project's board. A board of the repository itself. Settings of a repository.

Questions that must be answered before it is built:

- Whether the repository agent may edit the main checkout. The Git view says today that agents never edit the base branch directly.
- Whether the repository agent makes a project by itself, or asks first. The owner said on 2026-11-14 that a lead creates no team unasked.
- What the repository agent may read of a project's conversation.

## Three parts: a website, a server and a client

State: Started on 2026-11-23, by the owner's decision. The website's side is being built. The server and the client are not started.

The owner wants the product split into three parts, so that each part can change without the others.
The owner will rewrite the server and the client in Go. The website stays in TypeScript.

- **The website** is `src/client/ui/`. When no address is set in its environment, it asks for the server's address: a name or an IP address, with a port unless the port is 443 or 80.
- **The server** holds the projects and answers the website. It lets the website make client tokens. Its own command `lgtm client add` makes one too.
- **The client** is a machine that joins a server with a token and runs agents.
- **The contract** between them is `src/contracts/`, in Protocol Buffers. The owner chose Protocol Buffers and gRPC on 2026-11-12.
- **The mock server** is `src/mock-server/`. It holds sample data and answers the contract, so the website is fully usable before the real server exists. A mock server that answers over remote procedure calls lets the owner rewrite the server and the client in Go.
- **The user interface parts** are to be a package of their own, so the owner can make other variants of the website. This is not started.

Built on 2026-11-23: the contract's first two services, the mock server, the screen that asks for the address, signing in, and the Machines page with client tokens.
The codebase map followed the same day, as a third service and the Map view.
What is left is issue 1613.

## The Design view: the drawn design, the running product and the architecture

The owner asked for this on 2026-11-23.
The Mocks view is renamed Design, and it shows a product in three ways.

- **What was drawn.** The screens, their changes, their components and their data, as before. The repository's design file is a page here too, on the same canvas as the repository's own Design page.
- **What runs.** A page named Browser shows the product as it runs. The owner wants to see any product as it runs, not only a web product.
- **How the code is built.** The codebase map is a page here, named Architecture. The owner chose the name Architecture over Map.

Built on 2026-11-23, in the website and the mock server only: the three groups, the contract `preview.proto`, and the Browser page on a sample product.

What the owner named, and where each stands:

- **A web product.** The machine runs the product's own command, such as `pnpm dev`, and the server passes its pages on. The contract covers this. The mock server shows one sample page for every preview.
- **A phone app built with Expo.** Its web build is a web product, so it is a second preview with its own command. The sample has one, named "Phone app".
- **A game built for the web,** for example with Unity. It is a web product too. A game needs WebGL, a pointer and a keyboard inside the frame, and that is not tried.
- **A product with no web build,** such as a desktop game. This needs the screen share below.

What is not decided:

- Whether an agent may also set a preview, or whether the command could be read from the repository. Since 2026-11-23 the owner sets the previews on the Previews page of the project's Settings.
- How a product that needs its own origin is shown. Issue 1618 records it.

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
Previews runs a configured command in a checkout and displays the product through the managed client connection.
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
- **A message to a build lead from any view.** Drawn on sample data on 2026-11-24: a menu beside the conversation's button chooses the project lead or a team lead, and a team lead takes a message. The picker needs a way to message a build lead from any view. The chat column beside a view holds only the project lead today.
- **A command center.** The owner suggested ideas for a command center of a project, a command center of the repository, and more on the Design view. This is not specified further.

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

## Client display capture and streaming

Agreed on 2026-12-18. Let the client capture and stream a running application such as a Unity game.
Offer **Take control** in Design → Previews so the owner can test the shared application with the keyboard and mouse.
Keep viewing available after **Release control**.
Prefer native rendering when the selected machine can support it.
Use the [native import proposal](specs/2026-12-18-import-questionnaire.md) for resource limits and fallback behavior.
The earlier options below describe possible implementations.

A client of LGTM Studio would start a local screen share, by Virtual Network Computing (VNC) or another way that is not chosen.
The LGTM Studio server passes the share on.
The owner could then watch the project as it runs without sitting at any of the machines.

- **What it is for.** A product that has no web build, such as a game that runs in its own window. Also a look at what an agent sees on a machine.
- **Where it would show.** As one more kind of preview on the Browser page, so the owner chooses "Website", "Phone app" or "Screen of Workstation" in one place.
- **How it could work.** The client captures one window or one screen and sends it to the server, and the server passes it to the website. VNC and Web Real-Time Communication (WebRTC) are the two usual ways. The owner also named a direct connection between the two machines, which WebRTC allows, with the server only setting it up.

The owner added on 2026-11-23, as an idea for later:

- **One program's window, not only a screen.** A person who builds a Unity game or a Windows program launches it, and the client captures that window and sends it on. The client captures the program's window when it is launched and forwards it to the remote session.
- **The codec follows the machine.** The client relays a stream in AV1, VP9, H.264 or H.265, whichever the machine can encode in hardware. Without hardware encoding, the page warns that the picture will be poor. So the client picks a codec that the machine can encode in hardware, and the page says so when there is none.
- **What it opens.** People who build games or desktop programs could build them in LGTM Studio and watch them run.

Questions that must be answered before it is built, because a screen share shows more than a product does:

- Whether the share is one window, or the whole screen. A whole screen shows passwords, mail and other projects.
- Whether the share is off until the owner turns it on for one machine, and how the machine shows that it is being watched.
- How the stream is kept from anyone without a session. `SECURITY.md` requires a session for every request, and a frame's address with its own key is an exception made for a page with no data.

## Versions of a workflow, kept beside its file

State: Decided by the owner on 2026-11-23. Drawn on sample data in `src/client/ui/` on 2026-11-24: the version number, the menu of kept versions, restoring by an ordinary save, and the refusal of a save that edited an older version. The engine keeps no versions yet, and the `.gitignore` file is not written.

This settles issues 728 and 729.

### What the owner decided

A workflow change writes no event and no receipt, so the event log is not filled with them.
The owner said that a person who makes their own workflows keeps their own backups.
The default workflow is not modified; a person clones it and changes the clone. The engine already refuses to save the default.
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

### Undecided

- The number of versions kept. Twenty is a proposal.
- Whether the engine adds its lines to an existing `.lgtm/.gitignore`, or leaves a file that a person wrote alone.
- What else the default `.gitignore` of the `.lgtm` folder ignores.
- The history does not say who made a change. That matters only if LGTM Studio gets more than one user.

## A new machine gets the harnesses and the sign-ins the server already knows

The owner described this on 2026-11-24, after the first-run step "Harnesses" was drawn. Nothing here is built.

- A harness that the owner installs is installed on the first client.
- The server keeps a note of every installed harness and of the credentials for each sign-in.
- When the owner installs a client on another machine, that client reads the server's note.
- The new client installs every harness the first client had, or that the server has a note of and credentials for.
- The new client signs in to each of them, so the owner does not sign in again on each machine.

### Undecided

- Where the credentials are kept. The owner decided earlier that secrets live in OpenBao.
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

After sprint 0 the contract is frozen, because two teams build against it.
The contract check could run `buf breaking` against the commit that merged sprint 0, and fail on a change that breaks a reader.
It is not part of sprint 0, because adding `go_package` to the existing files itself counts as a breaking change under the strictest rule set.

## Replacing the server's credential for the vault

Found on 2026-11-26, in the review of the plan for the vault.

Wave 1 gives the server one credential for OpenBao at the first start, and nothing replaces it.
A later wave could replace it on a schedule or on request, with a role for an operator that cannot read the stored secrets.

## The automatic-review permission mode in the Go rewrite

Recorded on 2026-11-26, when the owner asked whether the rewrite supports the automatic permission mode.

The old TypeScript engine has five permission levels: read only, ask, edit, automatic and full. The level `auto` maps to the harness's own automatic-review mode, in which the harness checks each action itself and asks only for the risky ones. A harness without such a mode uses its edit mode for `auto`, and the settings say so. The code is in `packages/contracts/src/permission.ts` and `packages/contracts/src/harnesses.ts`. The website already shows the five levels in the agent's permission menu, as "Automatic review".

The Go server and the Go client do not have this yet. Waves 0 and 1 cover sign-in, machines and the link, and they start no agent. The wave that starts agents through the Agent Client Protocol must carry the five levels, the mapping of `auto` for each harness, and the default of `auto` for a new agent.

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

Today the texts of the website stand inside the screen files, next to the layout that shows them.
A catalog holds every text in one file, each under a stable key, and a screen names the key.
A second language is then a second file with the same keys.
The catalog also gives one place to read and approve every text, and one file for the check that a text gives no instruction.
A text with a number in it, such as a count of tool calls, needs a singular and a plural form in the catalog.
A sentence that the server sends needs a code in the contract, so that the website picks the text and the server does not write it.
The first step is the English catalog alone, with every screen reading from it and no visible change.
A language switch and a second language follow only when the owner asks for them.
This is its own work item after sprint 5 closes, because it touches every screen file.

The first step was done on 2026-11-29.
The script `scripts/texts-extract.mjs` moved 3,067 texts from 44 files into `src/client/ui/src/texts/en.json`, and the screens read them through `t()` in `src/client/ui/src/texts/index.ts`.
The type check passes, and the whole browser suite passes with no test changed.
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

Idea of the owner on 2026-11-29.

A person can put a label on a file or a folder of a repository.
A label changes what an agent may do with the file and how long the file lives.
Two labels are named so far.

**Personal.** An agent cannot read a file with this label by itself.
The agent asks through a tool of the Model Context Protocol (MCP), the person sees the request on the website, and the agent gets the content only after the person approves.
A file is readable without a request only when the person named it in a message.

**Scratch.** A file with this label never goes into Git.
It is archived after 7 days and deleted after 30 days.
The two numbers are a first proposal of the owner, and the reading "archived at 7, deleted at 30" is the orchestrator's reading of that proposal.

What the design must settle:
- The label must hold against every way an agent reads a file, including a shell command. A rule in the instructions of the agent is not enough; the client must refuse the read in its own guard or sandbox, for every harness.
- The request to read is one more kind of permission request, so this builds on sprint 7.
- Where the labels are stored: on the server per repository, so that every machine and every clone gets the same labels.
- What a label means for a file that is already committed, and for a copy the agent made before the label was set.
- Where archived scratch files go, and whether the person can bring one back.
- Whether a person can define further labels.

No sprint is assigned. It fits after sprint 7 for the label personal, and with the views Files and Git for setting a label on the website.

## A test runner that the product owns

The owner raised this on 2026-11-29, after the tests of this rewrite and of another project of the owner had grown to hours for each change.

Today an agent decides how tests run: which command, how many at a time, against which database, and how long a test may wait.
Agents write correct tests and do not consider how long they take.
Nothing in the build loop measures the time, so a slow suite looks like work in progress.

The idea is that LGTM Studio owns how tests run, and an agent only writes them.

**A testing client.** A second kind of client beside the client that runs agents. A person joins a machine to the server only for testing, the way a machine is joined for agents today. Its one job is to run the tests of a repository in a prepared place and to report the result to the server.

The owner made the purpose precise on 2026-11-29: the server manages a pool of these test runners across machines.
- The server spreads one test run over every joined machine, so the load does not sit on the machine where the agents work.
- Each testing client reports what it is: its operating system, its processor type, its processors and memory, and the tools it has.
- A test names what it needs, and the server assigns it to a runner that fits. A test for macOS goes to a runner on macOS by itself, and no agent chooses the machine.
- When no joined runner fits a test, the run says so by name; the test is not skipped silently.

On 2026-12-06, the owner decided to set up a second Linux machine for the paired checks and browser suite after sign-in (issue 2066). The setup and the script that synchronises the tree are still to be built.

On one machine a testing client does the following.
- It runs tests side by side by default, as many at a time as the machine has processors.
- It gives each run a database in memory that never flushes to disk.
- It measures every test and reports the slowest ones with their time.
- It holds a time budget for a suite and for a single test. A run over the budget is reported as a failure of the budget, with the tests that caused it.
- It runs only the tests that a change can affect when it can tell, and the whole suite on request.

**What the build loop does with it.**
- A builder and a reviewer call the testing client and cannot replace it with a command of their own.
- The time of the suite is recorded after every build beside the verdict, and the website shows it and its trend.
- A test that waits on a real time limit of the product, or that cannot run beside other tests, is a finding of the review.
- The website tells waiting on tests apart from work by an agent, so that a person sees at once that a team is only waiting.

**A desktop client** was named in the same thought as a further kind of client. It is recorded here without a design.

What the design must settle:
- Whether the testing client is its own program or a role of the existing client. A role is less to install; its own program can run on a machine that holds no sign-in of a harness, which fits a machine joined only for testing.
- How the code under test reaches a runner on another machine: the exact commit, and the uncommitted changes of a builder that wants a check before it commits.
- How the server cuts a suite into parts for several runners, and how it uses the measured times of earlier runs to make the parts even.
- What a runner may reach. A machine that only tests needs no sign-in of a harness and no access to other repositories.
- How a repository tells the testing client what its tests are: a small file in the repository that names the commands, the budget and what a test may use.
- How premade settings for common stacks (Go, Node with Playwright, Python) ship, so that a new repository starts fast without an agent deciding anything.
- How the budget is set and who may raise it. The owner sets it; an agent may not.

A first step exists in this repository since 2026-11-29: `scripts/go-test-pool.sh` runs every Go test in its own process, many at a time, and the disposable PostgreSQL of the tests runs in memory.
No sprint is assigned.

## Guardrail files and harness settings

Added by the owner on 2026-12-01, for the work after the move.
State: idea, no design.

LGTM Studio manages, from the website, the files and settings that steer each harness:

- **The guardrail files**, such as `CLAUDE.md` and `AGENTS.md`, which tell an agent the rules of a repository.
- **The settings of each harness**, such as Claude Code's settings and Codex's configuration: models, permissions, tool servers, hooks and skills.

Both are managed at two levels:

- **Global**, for every project on every machine.
- **Per project**, which adds to or replaces the global level for that project.

Both levels exist for every harness that LGTM Studio runs, starting with Claude Code and Codex.

What the design must settle:

- Where each level is stored: on the server, in the repository, or both, and which one wins.
- How a setting reaches a session: through the client when a start opens, so that a session never depends on the owner's own harness folder. This meets the sign-in that the server holds, which already decides how much of the owner's Codex folder a session sees.
- How a change reaches an agent that is already running: at its next start, or never during a start.
- How the website shows what a session actually received, so that the owner can see why an agent behaved as it did.

## Filters and open panels in the address

Recorded on 2026-12-02 from issue 1595, fault 7.
A list's filter, an open phase of Status and the terminal panel are not part of a page's address.
A link therefore cannot open a page with a filter set, a phase open or the terminal shown.
The design must settle which of these belong in the address, and whether a change of one adds an entry to the browser's history or replaces the current one.

## Later items of the stage 2 designs, parts 9 to 12

Recorded on 2026-12-02 from the owner's answers to the stage 2 designs.
Each item is agreed for later, and its design names it in its additions list.

- **A full editor in Files** (agreed for later, part 9): replace the small CodeMirror editor of Files with a full editor built on Monaco.
- **More of the Actions tab** (agreed for later, part 9): pages of runs, stop and rerun, turning an action off, and a run summary, after a comparison with GitHub's tab (issue 1615).
- **Secrets and services of a run** (agreed for later, part 9): secrets of a run other than `GITHUB_TOKEN`, kept in OpenBao, and jobs that need containers or services.
- **More notification carriers** (agreed for later, part 9): carriers other than ntfy, email among them.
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

- **Unlocking the owner's GPG key from the website** (agreed for later): the owner types the passphrase of the GNU Privacy Guard (GPG) key on the website, and the client unlocks the key on the machine. Agents otherwise hang on a passphrase prompt in a terminal or a pinentry window, and the design makes such a signature fail instead.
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
In single-node mode, the desktop client creates this folder in the local user's home.
In multi-node mode, each client uses its own home folder.

## Server releases and explicit chat choices

On 2026-12-11, the owner chose the enrolled server as the authority for Studio client updates.
The desktop gets its local client from the server image in single node local mode.
An installed client in either multi node mode or in single node remote mode receives an update instruction when it connects to its server.
The instruction names the exact platform binary in that server release.
Each Studio release includes a snapshot of the Agent Client Protocol registry.

In every mode, an owner who explicitly selects a verified registry account for a new project or repository chat may use the harness's default model for that chat.
A lead that started this way keeps the account that the owner picked, until that account is removed.
When the owner picked only the harness, the server uses any account of the harness that works, at the start and at every Resume.
The server checks the selected account on the machine that will run the chat.
The server still applies its role policy when assigning work automatically.

## Continuing a Studio chat on another client

On 2026-12-11, the owner asked how settings and conversations could follow an agent between clients.
The proposed settings change lets the server identify the revision of the managed settings that each start receives.
A single-node installation can verify delivery to its local client.
A multi-node installation can compare the revision applied on each selected client.

The server already keeps the visible conversation.
The proposed handoff stops the source agent at a turn boundary and records the last completed turn.
The destination checks its checkout and selected account before it accepts the handoff.
A harness that can import its session can resume it on the destination.
Another harness can start a new session with the server's conversation history, with that choice visible to the owner.
A failed handoff must leave the history intact and allow the source to resume.
A test should ask the destination for a value from a previous turn without repeating it in the new message.

### Restore a native conversation from a server backup

On 2026-12-11 the owner chose to keep the live Studio transcript and periodically back up the harness session.
Each connected client checks for changed Claude and Codex session files every five minutes.
The server stores the encrypted session separately from the transcript.
In single-node mode, the owner can recover a saved conversation into a new project on the same machine.
In multi-node mode, the owner can select another client with the same repository and verified account.
Recovery opens a new checkout and leaves the source project in place.
Uncommitted files belong to the source checkout.

### Open a repository conversation after setup

On 2026-12-12, Studio added a shortcut to the repository conversation on the last setup screen.
The owner chooses a repository when several are available.
Home shows up to three recent repositories.
Opening the conversation leaves the decision to start an agent with the owner.

### Size each client’s agent limit from its memory

On 2026-12-12, the owner chose two agent slots per complete 256 mebibytes of memory after reserving one block.
The client advertises at least one slot and at most 8,192 slots.
It uses four slots if the system cannot report its memory.
A machine with 16 gibibytes of memory advertises 126 slots by default.
In single-node mode, the local client supplies the limit.
In multi-node mode, each client reports its own limit.
The existing client settings and server overrides still apply.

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
The owner can attach clients without changing storage.
A manual release workflow should publish desktop and server downloads from one revision.
The [deliverables](specs/2026-12-12-self-hosted-deliverables.md) distinguish future work from the current development stack.

## Keep work running when the desktop window closes

On 2026-12-12, the owner chose the [server module as the local background service](specs/2026-12-12-desktop-and-server.md#what-keeps-running-after-the-window-closes).
The local client also stays active after the last window closes.
A client-only machine runs no local server.
The macOS menu bar and Windows notification area show a single icon named `lgtm-studio` in single-node mode.
In multi-node mode the icon identifies the server, client or both.
Explicitly quitting handles active work before stopping the local services.

## Identify the server's storage and restore setup without credentials

On 2026-12-12, the owner chose to keep recovery credentials bound to the server computer.
The About screen reports the storage in use by the connected server.
A [local server](../src/server/local-runtime.md) uses SQLite and local secret storage even with several clients.
A dedicated server uses PostgreSQL and OpenBao.
A [portable setup file](../src/server/internal/settings/portable.go) can help the owner rebuild a workspace.
It carries a checklist of harnesses and repositories.
Restoring the checklist grants no access to an account or repository.
The owner still signs in and links each checkout.
The checklist is separate from the server's automatic conversation backups.

## Install the tools that a checkout requires

The owner requested automatic tool installation on 2026-12-13 after four local versions of Node failed to meet a checkout’s requirement.
On 2026-12-14, Studio adopted the [client tool installer](specs/2026-12-13-toolsets-design.md) in all four deployment modes.
The client looks for an existing compatible installation before it downloads a missing tool.
It keeps a verified copy in its own state directory and leaves the person’s version managers alone.
Set `LGTM_RUNNER_INSTALL_TOOLS=0` on a client to disable downloads.
Issues 2286 and 2287 cover slow installations and the selection of test machines.

## Choose the lead and a first message when a repository is added

The owner requested this on 2026-12-13.
After a repository is added, the screen asks which harness and model lead the repository.
It then shows a first message for the repository agent that is filled from a template.
The template tells the agent to read the repository, report what it found, propose the set-up for Studio and write the read-up.
The owner can change the text before sending it.

## Repository imports and chat starts

On 2026-12-14, the owner chose automatic import of the root `AGENTS.md` in every deployment mode.
Each start reads the current instructions and expands local imports once.
File size, encoding and checkout boundaries still apply.
Repository hooks and settings keep their own permissions.
A standalone `CLAUDE.md` still needs approval in the repository settings.

Setup queues repository clones on the selected machine.
The repository page offers one editable first message after cloning.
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
The same first message applies to a clone and a folder already on disk.
On a new repository agent start, the client checks the selected checkout for the workflow, test definition and portable setup.
The check only reports known file names.
In local mode it runs on the desktop.
In connected mode it runs on the machine that holds the checkout.

The template asks the agent to save a summary and propose only the remaining deliverables.
The owner decides whether to start a separate project for them.
A mockups project lets the owner review screens and their states with sample data.
The import lead refines requirements and works through the assignments without a planning phase.

An owner can start unrelated projects during a survey.
The survey agent cannot start an import project by itself.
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
The client that holds the checkout groups tracked source files and estimates dependencies from imports.
Select a component to see example files, dependencies and the components that use it.
Refresh to see local changes.
The scan is bounded and indicates partial results.
It does not execute the application or load a generated page.
Use “Ask in a new chat” to discuss a component in a separate conversation.
The same controls apply on the desktop and when connected to a server.
A remote checkout needs its client online for a fresh scan.

## The Architecture page with its dedicated agent, built on 2026-12-15

The page follows [the specification of the dedicated Architecture agent](specs/2026-12-15-architecture-agent.md).
Nothing analyses a repository until the person presses Start on the Architecture page.
An import, another page or an unopened tab starts no job.
The start panel says what the analysis reads, how long the scan should take and how many tokens the agent may spend.
The person chooses the client, the account and whether the agent reviews the boundaries.

- **The scan.** The client that holds the checkout reads only tracked files that are not private, and it runs no code of the repository. It reads Go, Protocol Buffers, SQL, TypeScript, JavaScript and Python closely, and several other languages lightly. A scan of this repository, about 6,500 files, takes about six seconds from start to graph.
- **The graph.** The server builds a versioned graph for each repository and revision. Connections that the scan observed stay apart from connections that the agent or the person stated. Each observed connection names its path and line. The coverage lists what the scan could not map.
- **The agent.** The dedicated agent is a read-only conversation of its own with tools that only read the graph and bounded source lines. It submits the nested boundaries, a tour and flows. When it cannot start or submits nothing, the boundaries follow the folders, and the page says so.
- **The board.** Cards, links, pan, zoom, fit, search, filters, keyboard movement, breadcrumbs, details and focus work on the desktop and on a phone. A question opens the dedicated conversation, and its answer is highlighted on the smallest board that holds it.
- **Freshness and history.** A saved graph stays readable while its client is offline. When the checkout changes, the page names the changed files, and Refresh reads only those again. Corrections of the person survive a refresh.
- **Exports.** A Markdown summary and a compact JSON document, version 2, which holds paths, names, lines and descriptions but no file content.

Personal and Connect behave the same way.
In Connect, the server holds the graphs and the conversation, and the client of the checkout must be online for a scan or a refresh.
An older client is told to update instead of scanning, and it refuses the agent, so the job ends with boundaries that follow the folders.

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

## Studio chat and Super chat on 17 December 2026

The owner decided that the floating chat should support repository fixes and deployment work.
In Personal mode the local client runs the session.
In Connect mode the selected client runs it.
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
- **Interactive mockups.** Import teams build demos of existing components with sample data before composing the screens.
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
Since 2026-12-27, the owner chooses in Extras how many builders and reviewers of the import work side by side.
The number goes from one to the agent limit of the machine, and without a choice it is four or that limit, whichever is smaller.
A start above the number waits in the queue and begins when an agent of the import submits its task or ends.
A builder whose task comes back from a review takes its place again at once, so for a moment the reviewer and the builder can both be at work.
An idle agent with an open task keeps its place for ten minutes, and a stopped or errored agent keeps none.
In an import, a further builder or team lead also waits while its start would take the last free place of the machine, because that place is kept for a reviewer.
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
In Personal, the task would run on the local client.
In Connect, the task would run on the client that holds the checkout.

## Route forms that neither Studio nor Floorplan reads

On 2026-12-19, the route recognition of the Architecture scan was compared with Floorplan 0.11.0, and these forms are read by neither tool.
Each is an idea for later, outside the parity checklist.
The scan runs on the client that holds the checkout, so each form would behave the same way in Personal and in Connect.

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
The service runs two checks concurrently and expires idle tabs after two minutes.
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
"Edit" at the top right lets the owner drag, size, add and remove the widgets.
A small widget shows one figure, and a Medium or Large one lists what it counts.
The list of workers has a ceiling, scrolls inside its widget and shows the running workers first.
The Widgets panel also offers the widgets that add-ons bring to Home, limited to the project's repository.
The sample mode keeps its earlier command center, because it has no server to read.
The ideas below would behave the same in every deployment mode with a server.

- **Keep the project layout on the server** (idea, 2026-12-19). The layout is kept in the browser today, so a second browser shows the usual layout. The server could keep it beside Home's command centers.
- **A layout for each project** (idea, 2026-12-19). One layout serves every project today. A project with many workers or no workflows might want its own.
- **The repository command center on the same grid** (idea, 2026-12-19). A repository's command center still uses the older fixed grid with its own widget menu.

## New project as a composer

On 2026-12-19, the owner chose to rebuild the New project dialog as a composer, the way coding agents start a task.
The goal box carries the project lead's harness, model and effort, and the Create project button.
The machine, the repository and the branch to merge into sit on one line above the goal box.
The conversation, the permission, the run mode and the sign-in are chips below the goal box.
The conversation chip offers a fresh conversation, or an earlier project's lead to continue.
Each earlier lead shows its project, that project's goal when the website knows it, its machine, when it was saved, and whether the machine is offline.
The dialog has no Cancel button, because its close button and Escape close it.
The sample mode keeps its earlier dialog, because it has no server to read.
The ideas below would behave the same in every deployment mode with a server.

- **The goal of an earlier project from the server** (idea, 2026-12-19). A saved checkpoint names its project, machine and time. The website adds the goal only when it still knows that project, so the checkpoint record could carry the goal itself.
- **The sample dialog as a composer** (idea, 2026-12-19). The sample mode still draws the older form with one setting per row.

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

State: **agreed** (2026-12-20), not built.
The desktop starts no server and no client until the person chooses Personal or Connect.
Personal starts the bundled server and client.
Connect stops a local server that the app started, enrolls a local client with the chosen server and shows that server in the main window.
The app remembers the choice for the next launch.
It stops only processes that it started.
See [the design](specs/2026-12-20-desktop-startup-sequence.md), which lists the decisions still open and the behavior in each deployment mode.

## Update a harness beside Add account

On 2026-12-22 the owner chose to put Update harness beside Add account on the Harnesses page.
The button is available for a supported harness on a connected machine that runs agents.
When several machines qualify, the owner chooses one.
The client verifies its pinned bundle and reports the available models again.
An update preserves saved accounts, settings and separate installations.
A newer bundle becomes available through a newer Studio client.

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

State: **agreed** on 2026-12-25.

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

State: **built** (2026-12-25).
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
