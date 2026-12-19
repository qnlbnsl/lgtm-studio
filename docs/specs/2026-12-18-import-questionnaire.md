# How should Studio import an existing project?

Discussion worksheet, 2026-12-18. Scope — **Importing existing projects**.
The [shared import workflow](2026-12-18-import-workflow.md) brings these decisions together.
See the [web case](2026-12-18-web-import.md) and [service case](2026-12-18-service-import.md) for detailed examples.

This is our design interview guide.
The person adding a repository should never have to fill out this form.
During an import, Studio should inspect the checkout and reuse prior decisions.
It should ask only about unresolved choices that affect the result, permissions or cost.

## Start each discussion with the Studio feature list

Pick one [sample repository](2026-12-18-import-examples.md).
Show the following groups first.
For each relevant part, record what starts automatically, what the owner chooses and what proves it finished.
Record which other parts, if any, need its result.
Keep **Undecided** until we settle the answer.
Carry shared decisions forward and discuss only differences on later projects.

| Studio area | Features to consider | What should this import leave behind? |
| --- | --- | --- |
| Repository setup | Add or clone, local folders, saved setup, instructions, main branch and worktrees | Which existing files, settings and local changes must Studio preserve? |
| Machines | Personal, Connect, client selection, platform support and storage | Which machine owns the checkout and which can run each target? |
| Development environment | Tool versions, project packages, services and environment settings | What must install and work automatically on a clean machine? |
| Repository agent | Survey, read-up, first message, repository chat and handoff | What should a new chat know without scanning again? |
| Agents and accounts | Harnesses, subscriptions, models, permissions, skills and context | Which defaults should Studio reuse? Which capabilities are missing? |
| Home and Command center | Project activity, Needs attention, widgets and notifications | What should the owner see during work and on completion? |
| Project workflow | Define, End result, Deliverables, Board, tasks, acceptance and reviews | What needs a team and what can Studio finish directly? |
| Coordination | Leads, workers, Chats, Questions, Messages, Status and stall detection | Who handles a blocker and how does work resume? |
| Source and execution | Files, Terminal, Actions, test definitions and Tests | What should Studio discover, prepare or actually execute? |
| Version control | Git, branches, commits, pull requests and publishing | What may Studio change locally and what requires a separate decision? |
| Design sources | Design file, supporting sources, OpenPencil, tokens and flows | What can Studio link directly? What would need to be created? |
| Interactive mockups | Screens, states, Components, Data, Changes, comments and approval | Which real components and sample journeys must work? |
| Service design | Application programming interface (API) Playground, documentation in Browser and Database Explorer | Which sample request can the owner try and what relationship or stored result should they see? |
| Shared sample data | Environment selector, built-in datasets and saved examples | Which fixtures can Studio reuse across interactive mockups, requests, database rows and tests? |
| Running product | Browser, inspection, element selection and Previews | Where can someone try the product safely? |
| Architecture | Source map and architecture agent | When does mapping start and how does the owner see the result? |
| Integrations | Connections, add-ons, workflow overrides and agent tools | Which existing integrations can be reused without expanding access? |
| Support | Global chat, Super chat, usage, logs and debug settings | What status and diagnostics should be available if setup fails? |
| Continuity | Session reports, recommendations, portable settings and backup | What travels with the repository and what stays on this installation? |

Availability can vary by installation.
This list includes proposed setup work and optional features.
It does not imply that every feature already runs during import.

## Ask one question at a time

Read the scenario, give one suggested answer and name what it would change.
Wait for the answer before moving to the next question.
Record the decision once, with its date, in the case notes.
If the answer applies to every case, record it as a shared default instead.
A later decision replaces the earlier one explicitly.

### 1. What makes the repository usable?

**What should you be able to do immediately after import?**

Pick one visible action for this example.
Separate what must work before the first change from what may continue in the background.
A required task that continues in the background keeps its own visible status.
Calling the repository usable must never close unfinished agreed work.

### 2. What should Studio figure out by itself?

- Which folders are active products, supporting packages, examples or retired code?
- What evidence identifies the entry points, supported platforms and commands?
- What can Studio recover from a previous import, and how should it handle stale paths?
- Which remaining uncertainty would actually change the outcome?

### 3. What should install automatically?

**Start with a fresh checkout on a machine that has none of the project's packages.**

| Layer | Design question | Suggested starting point |
| --- | --- | --- |
| Development tools | What if the required runtime or compiler is missing? | Reuse a compatible installation or obtain a supported version in Studio's own tool directory. |
| Project dependencies | Which package manager, version, workspace root and lockfile should Studio use? | Restore automatically from the project's declared versions in an isolated working directory. Keep tracked files unchanged. |
| Installation scripts | What if a dependency needs to compile native code or run setup hooks? | Use the approved isolated environment. Identify the exact missing permission if a script needs more access. |
| Private packages | What if a package needs an authenticated registry? | Reuse a permitted connection. Ask once for missing access. Keep secrets out of chat, logs and portable files. |
| Supporting services | Does the first useful action need a database, worker or external account? | Prefer disposable sample services. Keep production accounts and data out of the example. |
| Platform prerequisites | What if a simulator, device, system library or licensed tool is absent? | Find a capable client first. Report the remaining platform gap without stopping unrelated work. |
| Recovery | What happens when the network drops, space runs low or a lockfile is inconsistent? | Preserve completed steps. Retry only recoverable failures. Explain the specific blocker and resume from it. |

The initial survey reads files only.
On first use, apply the execution machine's **Automatic**, **Ask first** or **Manual** preference.
Use the selected client's existing permissions and download preferences.
Do not add a confirmation for every package.
An administrator install, license acceptance or access to a new private service is a separate boundary.

**What proves setup worked?** Use a small action that loads an actual dependency.
Record the tool versions, package inputs, machine and result.
A successful download alone proves very little.
Keep discovery of the general test suites separate from running them.

### 4. Which Studio features apply here?

Take the feature list from the top in small groups.
For each applicable feature, ask what Studio can **reuse**, what it should **create** and what proves **success**.
Start with the features needed for the first useful action.
For a service without a user interface, skip visual design questions. Still check for service contracts and database schemas.
For a shared component, decide once which project owns it and which projects consume it.

### 5. What work needs agents?

- Which steps follow deterministic rules that Studio can execute and verify itself?
- Which uncertain decisions need a lead, and which changes can independent workers make in parallel?
- What should an independent reviewer challenge that the software cannot determine?
- What can the team repair without the owner, and when does a genuine owner decision appear?

### 6. What should survive?

- Which files can the import create, and which existing files must remain untouched?
- What should a second machine recover from Git without repeating the entire conversation?
- What stays in Studio's database, on the original client or in protected account storage?
- What does a second import do when nothing changed? What happens when one dependency or one screen changed?

### 7. How will we know the design works?

Use the matching sample repository and a clean client.
Write one success case, one deliberate failure and one recovery case.
Specify the visible outcome, allowed changes and maximum owner interruptions.
A decision is ready for implementation when a repeatable example can prove or disprove it.

## Keep a short record for each case

| Record | Answer |
| --- | --- |
| Case and date | Undecided |
| First useful action | Undecided |
| Required before use | Undecided |
| Background work, on-demand work and exclusions | Undecided |
| Automatic installations and exceptions | Undecided |
| Genuine owner questions | Undecided |
| Saved files, server records and machine state | Undecided |
| Success, failure and recovery checks | Undecided |
| Next open question | Undecided |

## Case 01 — Web application, 2026-12-18

The [web walkthrough](2026-12-18-web-import.md) separates the decisions below from implementation proposals.

| Topic | Direction |
| --- | --- |
| Entry | Studio checks setup automatically and posts the result in repository chat. It prepares the same branch for either setup choice. |
| Skip | Store the decision in the Studio database and write a basic `.lgtm/studio.json`. Start no import project. Revisit per-person preferences when teams arrive. |
| Version control | Commit and push to `lgtm-studio-import`. Merge verified import work immediately through the repository's normal process. Keep the merge choice for basic setup after a skip. |
| Repository agent | Start on the first owner message that needs a reply. Load the saved setup and guide. Allow a later conversation to start a skipped import. |
| Import lead | Start directly as the import project's lead using the high-complexity model order. Keep repository chat separate. |
| Discovery | Launch the Architecture agent and read-only workers for products, dependencies, interface design and tests in parallel. The import lead combines their findings and asks the owner about unresolved choices. |
| Architecture | Use the existing Architecture module to map the whole repository during full import. Show its normal view beside chat. Skip the depth question. |
| Dependencies | Save requirements during import. Prepare on first use under the selected client's preference. Share tools and isolate packages per working copy. |
| Import Command Center | Deferred on 2026-12-18. Keep the [future layout](../features.md) outside the first release and its acceptance checks. |
| Interface | Ask about external designs when the source is unknown. Offer upload, explicit reconstruction or deferral. |
| Integrations | The future Figma plugin adds connected files and version checks. Keep local import independent of it. |
| Mockups | Assess reuse before building. Recommend the existing frontend when feasible. Let the owner choose separate screens with shared or independent components. |
| Previews | Detect responsive layouts and offer desktop, tablet, phone and free resizing. Capture both light and dark appearances when supported. |
| Tests | Offer Discover only, Configure testing (default) or Configure and run. Recommend a separate project when discovery confirms there are no tests. |
| Sample projects | Prefer pinned open-source forks, one per case. |
| Completion | Track results independently. Keep a missing machine local to the affected checks. |
| Starting projects | Enable new projects once the repository guide and architecture overview are available. Keep the remaining import teams working in parallel. |
| Returning later | Check prerequisites in software on clone. Let the owner request one specific part at any time. |
| Subsequent projects | Design interface changes in OpenPencil. Convert them to code and preview them in Mocks before connecting application data and actions. Verify the result and refresh affected records. |
| Mockup approval | Default to **Significant changes**. Offer **Automatic** and **Always**. Verify the preview independently in every mode. |

### How does each part travel to another machine?

Apply the [shared decision and iPhone example](2026-12-18-existing-project-imports.md) from 2026-12-18 to every case.
For each part, name what can be restored from Git, what needs the same server and what the new machine must verify itself.
The [Studio database backup](2026-12-18-studio-memory-and-recovery.md) can restore the server's records on a fresh installation.
Only a push makes the import branch available from the project's remote.

| Requested result | What Studio can finish on Linux for an iPhone app |
| --- | --- |
| Understand the repository | Finish the setup once the map and selected source checks pass. Show that native execution is unverified. No machine request is needed. |
| Import an existing design | Record the supplied file and verify that it opens. Leave comparison to the running app pending if requested. |
| Verify the app launches | Save the outstanding check and show **Needs a Mac with Xcode**. Resume that part on request after verifying the current inputs. |

An absent machine is a scheduling condition.
Keep the repository usable and release idle agents.
Show a machine requirement in the status area without asking the same question every few minutes.
Decision on 2026-12-18. Merge verified work as soon as the allowed work on available targets finishes.
Save the missing prerequisite with each deferred part.
On a matching clone, offer a single optional action in the setup result.
Never prompt on startup or launch an agent to check capabilities.
The owner can request native testing later without repeating the rest of the import.

### What happens when an existing design differs from the website?

Decision on 2026-12-18. Use the running application's behavior as the reference for sample screens under every reuse choice.
Preserve the supplied design and group differences by shared cause.
Let the owner inspect the differences later unless one prevents the requested work.

**Deferred to the Figma plugin.** Decide when Studio should check for a newer version and how the owner reviews the changes.

**Decision on 2026-12-18.** Save refactoring as a [follow-up recommendation](2026-12-18-existing-project-imports.md).
Complete the remaining import work before offering a separate project.
Keep durable knowledge in a repository guide and store the recommendation on the server.

## Case 02 — Headless service, 2026-12-18

Decision on 2026-12-18. Include the API Playground and Database Explorer under Design.
Show a crow’s foot diagram of the database relationships.
The [service walkthrough](2026-12-18-service-import.md) proposes using the Browser for documentation and a shared sample environment for requests and rows.
Decision on 2026-12-18. Allow row edits and custom Structured Query Language (SQL) queries only in disposable development databases.
Use the same [dataset selector](2026-12-18-service-import.md) for web and service projects.
Decision on 2026-12-18. Provide these optional tools through plugins and show only the enabled controls relevant to the imported repository.
Store definitions and generators in `.lgtm/fixtures/`.
Support comma-separated values (CSV), JavaScript Object Notation (JSON) and database dumps as sample data sources.

## Case 03 — Command-line tool, 2026-12-18

Decision on 2026-12-18. Keep command-line interaction in the existing Terminal.
Limit import to discovering the setup, preparing authorized dependencies and documenting usage in the repository guide.
Do not add a separate command playground.

## Case 04 — Libraries and software development kits, 2026-12-18

Decision on 2026-12-18. Use the ordinary repository import.
The import lead records any public interfaces, examples and test suites it finds.
An application can export reusable code and still have its own entry point.
If the classification is uncertain, describe the evidence and continue the selected work.
The owner decides whether the import project should include any usage checks or test runs.
Do not create a consumer project, launch tests or require a verification decision by default.
Leaving these checks out does not block delivery or create outstanding work.

## Case 05 — Static website, 2026-12-18

Decision on 2026-12-18. Follow the [web import workflow](2026-12-18-web-import.md) with the existing preview provider.
Discover pages, assets, navigation and any build requirements.
Offer design and mockup import through the usual choices.
Skip irrelevant service, database and sample data setup.
Static sites need no separate workflow or plugin.

## Cases 06–08 — Native desktop applications, 2026-12-18

Decision on 2026-12-18. Use one desktop import workflow for macOS, Windows and Linux.
Map the application targets, entry points, windows, menus, design sources, dependencies and available tests from the checkout.
Identify shared code and any additional platform targets separately.
Use the existing rules for selecting a compatible client and deferring work.
The owner decides whether to build, preview or verify a target.
An unrequested check creates no outstanding work.
Keep native build and launch results separate from source discovery and any simulated previews.

Decision on 2026-12-18. Prefer native rendering when practical and offer a clearly labeled browser reconstruction as a fallback.
Support display capture and streaming on the client for applications such as Unity games.
Repository discovery must work without launching a simulator or installing a development environment.

### Proposed native preview path

1. Read the project files and identify the target without building it.
2. When the owner requests a preview, prefer a matching running app or existing build on a compatible client. Label an unknown or stale build and keep its evidence separate.
3. If a build is needed, check available tools, memory pressure and disk space on that client. Explain any missing installation before downloading it.
4. Run the desktop target directly on a compatible Mac, Windows or Linux client. Reserve simulator use for an explicitly selected target that needs one.
5. When the native target cannot run, offer an available browser reconstruction or the saved design. Leave native behavior unverified and keep independent work going.

### Proposed screen sharing

Expose a **Share window** action through a preview plugin inside Design → Previews.
Offer a selected display separately when a window cannot show the required interaction.
Never expand an existing window share to the desktop automatically.
For Unity, prefer the running game's window over streaming the whole editor.
Use the client's system capture permissions and show a visible stop control on both ends.
Start each session in viewing mode.
Stop the stream if the viewer disconnects, the selected window closes or permission is revoked.
Keep the user's own running application open.

### Testing a streamed application from Studio

Decision on 2026-12-18. **Take control** lets the owner send keyboard and mouse input to the running application from Design → Previews.
For example, the owner can hold a movement key in a Unity game, turn with the mouse and press another key to jump.
**Release control** returns to viewing the same stream.
Importing a repository never starts a control session.

Proposed behavior across all deployment modes

- Show the application, client and control state at both ends. Allow either end to release control immediately.
- Bind control to one authorized viewer and the selected application window. Sharing a display grants no desktop control or agent access.
- Forward key presses and releases, simultaneous keys, pointer movement, buttons, dragging and scrolling while the preview has focus.
- Map pointer coordinates to the displayed content after resizing. Ignore clicks in the margins. Support relative mouse movement for games where available.
- Reserve a visible release shortcut that works while the game captures the pointer. Keep ordinary game controls, including Escape, available to the app where supported.
- Release held keys, buttons and pointer capture on either end losing focus, disconnection or permission loss. The client must handle a lost connection even if the viewer cannot send a final release.
- Discard delayed input from ended sessions. Reconnect in viewing mode. If the client cannot confine input to the selected target, keep viewing available and explain the limitation.

### Proposed limits across projects

Coordinate resource use across all teams on each client.
Default to one heavy native preview job at a time on a constrained client.
Reuse compatible sessions, reduce stream quality under load and release Studio-owned idle resources.
If the machine is under sustained pressure, defer new builds and simulators.
Do not repeatedly restart a deferred job.

In single node local mode, open the local app directly unless the owner requests an embedded preview.
In multi node local mode, offer a capable second client when the local machine is busy.
In single node remote mode, the connected client runs and captures the application.
In multi node remote mode, pin each share to its selected client and window.
A machine that cannot access a graphical session can still perform source discovery.

## Cases 09–10 — Android and iOS applications, 2026-12-18

Decision on 2026-12-18. Defer physical phone and tablet support to a later iteration.
The first release uses Android emulators and Apple simulators for requested native mobile previews.
Discover targets, screens, dependencies and available tests from the checkout.
Discovery never starts a virtual device or downloads a runtime.
When the owner requests a native preview, list compatible virtual devices and identify the client that would run each one.
Prefer an already running compatible instance.
Show any required downloads before starting a new virtual device.
Reuse the desktop resource limits and keep each requested target's evidence separate.
If none is available, let the owner defer the native preview or use a labeled browser reconstruction where supported.
Never prompt for a physical device or count its absence as unfinished work.

## Case 11 — Cross-platform applications, 2026-12-18

Decision on 2026-12-18. Use the existing import workflow and let plugins handle framework differences.
Discover the targets declared by the project and import shared code once.
Show shared modules and platform-specific components in one architecture map.
Reuse compatible designs and sample datasets across targets.
Track each target's dependencies, native previews and optional verification separately.
When the owner adds a target later, reuse current shared results and revisit only changed inputs.
Discovering a target alone never starts a build or creates a required check.

## Case 12 — Desktop shells with web interfaces, 2026-12-18

Decision on 2026-12-18. Combine the web and desktop import paths for applications such as Electron and Tauri projects.
Use LGTM Studio as the first real example.
Map the interface, desktop host and calls between them on one architecture map.
Identify web and native dependencies and test suites separately.
Reuse web design, mockup and browser preview support for the interface.
Label simulated native actions, such as a file picker that supplies a sample file.
Offer window streaming and **Take control** on a compatible client when the owner requests native execution.
Keep evidence from browser previews separate from checks of the actual desktop connection.

## Case 13 — Browser extensions, 2026-12-18

Decision on 2026-12-18. Use a browser extension plugin within the web import workflow.
Read the manifest and document requested permissions, build commands and existing tests.
Map messages between background workers, content scripts, extension views and web pages.
Offer the existing OpenPencil and mockup workflow for popups, settings and side panels.
Use the existing Design views without adding a tab.

Discovery can finish without loading the extension.
When the owner requests a live preview, use a disposable profile on a compatible client.
Keep the owner's normal browser profile untouched.
If the client cannot load the extension, keep the discovered information and report the limitation on that preview alone.

## Case 14 — Plugins for other applications, 2026-12-18

Decision on 2026-12-18. Use the shared import workflow even when Studio has no plugin for the host application.
Record the host, supported versions, entry points, commands, permissions, dependencies and tests where the source identifies them.
Document how to run the project and distinguish those instructions from a verified launch.
Offer the existing design workflow when the project includes an interface.
If the owner requests execution, a compatible Studio plugin can load the project in an isolated development host.
If no suitable host is available, keep the repository ready for projects and defer only the requested launch.

## Case 15 — Infrastructure, 2026-12-18

Decision on 2026-12-18. Use the shared import workflow for infrastructure and mixed application repositories.
Show **Design → Architecture → Infrastructure** only when the checkout contains infrastructure definitions.
Use generic icons and readable names so the map works without a provider plugin.
Document prerequisites, deployment commands and existing checks in the repository guide.
Import never provisions resources, deploys changes or modifies an environment.

### How the map works

Read declarations from sources such as Terraform, Kubernetes, Docker Compose and Ansible.
Use the contents of the files as evidence. A directory name or documentation mention alone is insufficient.
Label the view **Declared infrastructure** and show the source revision.
Build it from the checkout without cloud credentials or contact with a running environment.
Keep secret values out of the map.

Use generic icons for services, workers, gateways, networks, databases, queues and storage.
Give unknown resources a neutral icon and retain their declared type.
Label connections by what the configuration establishes, such as routing, mounting a volume or startup order.
A startup dependency alone cannot prove that one service sends requests to another.
Keep unresolved references visible and distinguish inferred connections.
Selecting a resource opens its declaration and links to the corresponding application component when known.

Reuse the existing Architecture canvas and navigation.
Let plugins add provider-specific icons, richer interpretation and optional validation.
In all deployment modes, the checkout client reads the definitions and the server saves the map.
Refresh affected resources when definitions change.
Hide the tab after a completed scan confirms the last definition is gone.
An offline client or incomplete scan preserves the last known map with its revision.

## Case 16 — Data pipelines, 2026-12-18

Decision on 2026-12-18. Keep pipeline relationships on the existing Architecture map.
Identify sources, transformations, scheduled jobs and destinations from the repository.
Explain the main path in the repository guide.
Pipeline detection alone adds, removes or rearranges no tabs.
Keep execution optional and use isolated sample data when requested.

Defer adapting the visible tabs to data flows.
Revisit this when people can discover available views and understand why a view appears in one repository and disappears in another.

## Case 17 — Machine learning projects, 2026-12-18

Decision on 2026-12-18. Use the shared import workflow and leave specialized capabilities to plugins.
Discover model and dataset references, dependencies, hardware requirements and training and inference entry points.
Map the processing pipeline in Architecture and document the available commands in the repository guide.
Distinguish referenced assets from those available on the selected client.
Discovery can finish without model weights, training data or specialized hardware.
Never download large models, reserve graphics processing resources or start training automatically.
Prepare only what the owner authorizes and keep execution optional.

## Case 18 — Embedded firmware, 2026-12-18

Decision on 2026-12-18. Use the shared import workflow without requiring a connected board.
Discover board definitions, toolchains and dependencies from the checkout.
Map firmware modules and hardware interfaces in Architecture.
Record build, flashing and debugging instructions in the repository guide.
Install dependencies only with the owner's permission.
Leave simulation and physical hardware interaction to future plugins.
Import never flashes a device.

## Case 19 — Games, 2026-12-18

Decision on 2026-12-18. Discover the engine, version, scenes, scripts, assets and dependencies from the checkout.
Use Architecture to map gameplay systems and their relationships.
Import never downloads or starts the engine automatically.
Prepare dependencies only with the owner's permission.
Leave engine-specific integrations to plugins.

When the owner selects design import, limit OpenPencil work to menus, settings, heads-up displays and other interface elements.
Exclude gameplay scene reconstruction.
For requested playtesting, use the native preview on a compatible client with streaming and **Take control**.
Keep discovery available when no client can run the game.

## Case 20 — Combined repositories and monorepos, 2026-12-18

Decision on 2026-12-18. One import lead plans the work for all selected products in one import project.
Show one checklist with active products selected and deprecated products unchecked.
The owner can correct the selection and add other products later.
Skip this question for a single product.
The lead identifies which teams can start together and which results other teams need first.
Show the owner a short summary of that split without requiring another approval.

The lead decides separately which design files, mockup collections and preview settings the products can share.
For example, a website and a desktop application can share a design and sample data while keeping separate previews.
A mobile application can have its own design and mockups while using the same sample service.
Where several products have distinct results, let the owner switch products in the existing view.
Ask only when the choice affects what the owner receives and the repository leaves it unclear.

See [how the lead coordinates teams](2026-12-18-existing-project-imports.md) and the [combined repository example](2026-12-18-import-examples.md).

## Sources for the feature list

The starting inventory comes from reading the development branch at `27bbb4268`.
The links identify where the features are grouped.
They do not establish end-to-end availability on any specific installation.

- [Repository navigation](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/frontend/src/screens/repo.tsx#L110-L120) and [project navigation](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/frontend/src/app.tsx#L872-L896).
- [Design views](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/frontend/src/screens/mocks.tsx#L852-L867) and [service settings](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/frontend/src/screens/service.tsx#L3439-L3466).
- [Client development tools](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/client/internal/toolsets/engine.go#L19-L56) and [the distinction between tools and packages](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/docs/specs/2026-12-13-toolsets-design.md#L15-L40).
- [Import stages](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/server/internal/workflow/repository-import.json#L5-L47) and the [four deployment modes](../modes.md).
