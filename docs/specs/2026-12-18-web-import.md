# Importing an existing web application

> Replaced in part on 2026-12-20. The user interface part of an import now copies the running product into the design file in OpenPencil. See [the user interface import](2026-12-20-import-wizard/ui-import.md). This document records the earlier design.

Design discussion, 2026-12-18. Case 01 of the [import questionnaire](2026-12-18-import-questionnaire.md).

Use the [shared import workflow](2026-12-18-import-workflow.md) for the setup check, basic setup, parallel assignments, recovery and delivery.
The following walkthrough starts when the owner chooses **Start import** for a web application.

## What starts together for a website

The import lead starts the Architecture agent alongside read-only workers for products, dependencies, interface design and tests.
It combines their findings to identify the active frontend, backend, shared libraries and retired examples.
It saves the [repository guide and architecture overview](2026-12-18-existing-project-imports.md) first.
Enable **New project** as soon as the verified guide is available to the repository lead.
Keep the import branch separate from any new project branches.
It uses Studio's tasks and team channels to split work and track blockers.

| Work | Starts when | Visible result |
| --- | --- | --- |
| Architecture | The owner starts the import. | The dedicated architecture agent builds the map alongside chat. Show the initial scan first and refine it as analysis progresses. |
| Environment | Studio knows the workspace roots and eligible machines. | The owner sees what is installed and what would need downloading. |
| Design discovery | The checkout is readable. | Studio lists design files, links, routes and reusable components. The owner can supply a link or upload a file. |
| Interactive mockups | The owner selects interactive mockups. | The mockups lead assesses reuse while design discovery continues. Workers build the selected approach after the owner chooses it. |
| Tests | Discovery runs with the survey. | A separate team registers suites when selected. Only **Configure and run** starts the baseline. |

Decision on 2026-12-18. Use Studio's existing built-in Architecture module for the whole repository.
Full import starts its dedicated agent automatically or joins the matching analysis already in progress.
Reuse a current map for the same checkout and revision.
Show the existing Architecture view beside the conversation, with its progress, coverage gaps and drill-down controls.
The owner can explore the same saved map later in Design → Architecture.
There is no choice of analysis depth or separate import diagram.
Basic setup skips the analysis.
The import lead can continue other work while it builds.

Proposed recovery when the agent cannot read the scan or submit a plan.
Show **Folder map available · Analysis incomplete** and the failed operation.
Keep the scan and retry only the analysis once the cause is resolved.
A folder map alone does not prove that the agent identified the responsibilities and connections.

Ask one question at a time beside the composer.
Each answer changes the underlying assignment or permission immediately.
Show the chosen scope in Deliverables without a second routine confirmation.
Ask again only when the requested outcome changes or new access is needed.
Each part has its own acceptance checks and can finish independently.
Show which parts are ready even when a selected part still needs a machine.
Unselected work never blocks completion.

## Static sites use the same web import

Decision on 2026-12-18. Map pages, links and assets alongside the repository guide.
For a site that can be served directly, use the existing web preview and skip installation prompts.
For a site that needs a generator, discover its build command and output folder.
Apply the normal installation and execution choices before generating a preview.
Keep design and interactive mockup import optional in both cases.
Only offer service, database or sample data setup when the project actually uses it.

## Preparing a website on first use

Use the [shared first-use rules](2026-12-18-import-workflow.md) whenever a requested action needs the website to run.
The following prompts illustrate **Ask first** on the selected client.

Read manifests, lockfiles, package manager settings and workspace boundaries before executing project code.
Check which compatible tools are already available on the actual client.
Honor the declared package manager, including Yarn or pnpm.
If declarations conflict, resolve them using project instructions and known build commands before asking for help.

In Personal mode, use the local client.
In Connect, show a machine selector with the checkout machine preselected and explain which machine must stay awake.
Offer compatible alternatives when present.
If a different client is chosen, verify the same source revision there before installing.

> **Install the missing dependencies on this machine?**
>
> Studio found Node.js. It needs pnpm and the packages listed in the lockfile to run this application.
>
> **Install dependencies** · **Continue without installing**

Show only the actual missing items.
A single approval covers the listed tools and package restore for this checkout on this machine.
Reuse compatible tools and install missing versions in Studio-managed storage.
Restore packages in isolation and preserve the lockfile.
Use disposable services and sample data for local previews.
Surface a separate decision for additional privileges, credentials or an external service when genuinely needed.

A decline leaves downloads, package scripts and service startup off.
The architecture scan, design file registration and test discovery can continue.
A later request for a live preview can introduce a new prerequisite.
Explain it once and offer **Install and run**, **Use design files only** or **Skip interface work**.
If everything is already installed, avoid an unnecessary installation question.
Keep execution permission distinct from the presence of a dependency.
Record what the selected action allows.

### What each machine shares

Decision on 2026-12-18. Share development tools on each execution machine.
Keep writable project packages separate for each working copy.
Every Studio shell and agent working in the same project directory should see the same selected versions.

The following implementation is proposed.
Use one environment resolver for project commands in terminals, agents, Actions, Tests and Previews.
Keep the agent program's own runtime independent of the project runtime.
During discovery, report missing tools without downloading them or blocking the survey.
Apply the same rule when a lead resumes after the owner declined installation.

For a web application with a Python service, the installation question could read as follows.

> **Set up this app on the build machine?**
>
> Studio can reuse Node.js and Python.
> It will download pnpm once and install the website and service packages in this working copy.
> Your usual shell settings will stay the same.
>
> **Set up on this machine** · **Change machine** · **Continue without installing**

Hide **Change machine** when there is only one client.
List the downloads, estimated additional storage and any setup scripts under **Details**.
Keep ordinary setup inside this decision when the import lead delegates work.

| Scope | What belongs there |
| --- | --- |
| Execution machine | Reuse compatible trusted tools with read-only access. Store missing versions side by side in Studio's directory. Keep the owner's shell settings and defaults intact. |
| Working copy | Give each independent application its own writable installation and build output. Keep packages that share a workspace lockfile together. |
| Running job | Give installation scripts and applications a sandbox with private temporary storage, scoped network access and disposable services. Keep host credentials and other projects out of reach. |

### How Studio chooses an installation

Find dependency roots from manifests, workspace declarations and lockfiles.
For example, a repository can have a web workspace and a separate Python service.
When a requested action needs both, resolve them together before presenting one installation decision.

| Evidence | Action after approval |
| --- | --- |
| A Node Version Manager file (`.nvmrc`) and a JavaScript workspace | Select the requested Node.js version for that workspace. Use the declared package manager and the matching lockfile. Preserve the repository's installation layout. |
| A Python service with only `requirements.txt` | Create a private virtual environment with the selected Python interpreter. Use that environment's `python -m pip` to install the requirements. |
| An existing managed environment | Follow the declared tool and lockfile inside the isolated working copy. Preserve any environment the owner already uses. |
| Only setup instructions | Read the documented commands and the automated build. Translate an unambiguous recipe into isolated steps. Flag unpinned packages and record the resolved versions. |
| No usable recipe | Leave this part pending and ask for the setup command only when selected work needs it. Never infer package names from imports alone. |

Read version files as data.
Resolve a supported moving alias to a concrete release and record that choice for subsequent launches.
If a version reference is ambiguous, identify the exact file and value before requesting clarification.
Leave the owner's version manager and shell startup files untouched.

Start with Node.js and Python support.
Add other package managers through the same steps of detection, installation, verification and cleanup.
Verify each part by loading a dependency through the same environment the application will use.
Check the combined application with one small interaction.

### How Studio limits disk use and host changes

Share verified downloads through a cache that project scripts cannot modify.
Scope private downloads to the permitted account.
Prepare each installation once and let concurrent workers wait for it.
Give separate working copies independent writes through copy-on-write storage when available.
Recheck the package inputs, tool versions, installation options, operating system and processor before reuse.
Keep the working environment intact until its replacement passes verification.
When one team changes a lockfile, rebuild only the affected workspace in that team's working copy.
Release the team's disposable packages when Studio removes that working copy.
The portable configuration records how to prepare the application.
Keep local paths, credentials, package contents and caches out of the import commit.

Show the expected additional storage and available space before a large download.
Reclaim unused, reproducible files under a machine budget.
Keep active environments and user files intact.
Offer another eligible machine when space is tight.

A language environment separates packages.
The sandbox restricts what installation scripts can do.
Use a container when a project needs a particular operating system environment or an isolated service.
If a supported sandbox is unavailable, keep discovery available and explain what execution needs.
Never fall back to an unrestricted host install.

### What happens when a platform is missing

In both single-client modes, run every supported step on that client.
In both multi-client modes, match each step to the capabilities of the authorized clients.
The server's location has no effect.
On first use, the selected client prepares dependencies for the same source revision under its own installation preference.

A Linux client can map a repository that contains an iPhone app and a Windows application.
Run a supported cross-build where possible.
Route simulator checks to a compatible Mac with Xcode and Windows desktop checks to a Windows client.
If no client qualifies, show **Needs a Mac** or **Needs Windows** on that check.
Continue unrelated work and make deferred checks available on request when an eligible client connects.
Resume an interrupted authorized job only when its inputs and permissions still match.
Only a successful native check counts as native verification.

### What the current client can reuse

These observations come from reading the development branch at `27bbb4268` on 2026-12-18.

- The [tool installer](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/client/internal/toolsets/README.md#L3-L24) already stores versioned tools on each client.
  A Linux worker on a Windows computer needs a separate capability check before assigning Windows desktop work.
- The [resolver](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/client/internal/devenv/resolve.go#L135-L187) can install missing tools or return an error when installation is disabled.
  Discovery needs a third outcome that lists missing tools and permits a read-only survey.
- [Agents](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/client/internal/runner/start_development.go#L34-L41), [Actions](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/client/internal/actions/isolation.go#L47-L59) and [Tests](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/client/internal/testrun/job.go#L215-L224) already resolve tools for their checkout.
  Check the same versions in [terminals](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/client/internal/terminal/shell.go#L348-L361) and [previews](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/client/internal/previews/run.go#L282-L294), which build their environments separately.

## Importing the user interface

Decision on 2026-12-18. A missing file in the checkout leaves the design source unknown.
Look for saved sources, design files and links in project documentation.
Show any candidate with its origin and let the owner choose a different source.
Offer **Upload existing Figma file** alongside the interface choices.
Decision on 2026-12-18. Connected Figma access belongs to a future plugin under **Integrations**.
Offer **Paste Figma link** when that plugin is available.
Until then, explain how to supply a local export or defer the design.

Decision on 2026-12-18. Show the checklist directly beside the composer with applicable items preselected.
Show time and resource estimates when Studio has enough information to make them useful.

> **What would you like to import?**
>
> - [x] Editable designs in OpenPencil
> - [x] Interactive mockups
> - [x] Component library
> - [x] Sample data
> - [x] Application previews
>
> **Coverage** · **Complete** (selected) · Essential · Custom
>
> **Upload existing Figma file**
>
> **Continue** · **Skip interface import**

Show required dependencies inline as selections change.
For example, keep sample data selected while interactive mockups need it and explain why.
Reuse compatible sample data when available.
Only **Continue** starts the selected interface work.

### How much of the interface to import

Decision on 2026-12-18. Show coverage alongside the deliverable checklist with **Complete** preselected.
The checklist determines what Studio produces.
Coverage determines how much of the selected products each deliverable covers.

| Coverage | What Studio includes |
| --- | --- |
| **Complete** | Every discovered screen, component, interaction and meaningful state in the selected products and targets. |
| **Essential** | The primary screens, shared components and main user journeys. Show the proposed journeys and their screens before the owner continues. |
| **Custom** | The screens or areas the owner selects, with the components and states needed to support them. |

Update the estimated workload as the owner changes the selection.
Show known counts of screens, components and interactions, and mark partial counts as provisional.
For example, Essential might include signing in, creating a task and completing it while leaving account administration for later.
Let the owner switch to Custom to adjust that list.
Save the selection with its exclusions so a later import can extend coverage and reuse current evidence.
Coverage never enables an unchecked deliverable or adds a product.

### When to ask for a design source

Supplying a source leaves the interface choice open.
Ask about an external source once if the owner selects editable designs and no source is confirmed.

> **Do you already have a design for this app?**
>
> It can live in Figma, even if there’s no design file in the repository.
>
> **Upload .fig file** · **No design, recreate from app** · **I’ll add it later**

The proposed choices name their consequences.
A private link that Studio cannot open remains a supplied source.
Offer to upload an export or defer access.
With the future integration, also offer to connect Figma.
Never interpret a failed read, a dismissal or silence as permission to reconstruct the design.
If the owner defers, continue component discovery and any selected sample screens that can use the app directly.
Keep design comparison pending and remember the answer across restarts.
When the source arrives, compare it with the existing work without repeating the import.
Preserve the original file and its revision.
Show unsupported content or unreadable files explicitly.

| Source | Team assignment |
| --- | --- |
| Existing Figma or OpenPencil design | Reuse the source. Match frames, components, tokens and states to the running application. Report differences before making design changes. |
| The owner chose reconstruction and the app can run | Use the running app and its source to reconstruct editable components, styles, frames and flows in OpenPencil. Verify the saved drawing reopens and renders. |
| A design file but the app cannot run | Register the file and mark visual comparison pending or excluded according to the owner's choice. |
| No visible interface | Skip visual work. Ask once if the repository contains ambiguous interface evidence. |

## Choosing how to build interactive mockups

Use the [shared dataset selector](2026-12-18-service-import.md) to switch sample states across the project's tools.
For a frontend with no service, supply the selected dataset through local fixtures.

Decision on 2026-12-18. The mockups lead investigates reuse before assigning the build.
The import lead presents the findings and lets the owner choose.
Prefer the existing frontend when it can show realistic sample states safely.
Keep this choice independent of whether Studio has an editable design file.

### What the mockups lead checks

Trace how representative screens receive data, including sign-in, navigation, shared state and live updates.
Check whether the application already supports sample data or a configurable backend.
Use the existing installation and execution permissions for a small trial in an isolated working copy.
Test a screen that depends on the hardest data source as well as a simple screen.
Prove a visible interaction changes the expected sample record without contacting production.
If the trial cannot run, report what remains unverified and why.

For example, a component may open a WebSocket directly.
First try pointing the preview at a local service that sends sample events.
Check the initial state, a live update and a reconnect.
If the component always contacts the production service, keep it isolated and explain which code would have to change.
Identify whether other components can still run independently.

### What the owner decides

Send the import lead the working options, exceptions, evidence and expected maintenance for each option.
Ask one question beside the composer for the whole application.
Group exceptions by shared cause and put technical details behind **Details**.
The following example assumes the trial succeeded.

> **How should Studio build the interactive mockups?**
>
> The existing screens worked with sample data, including live order updates.
> Reusing them keeps previews in step with the website.
>
> **Reuse the frontend (recommended)** · **Build separate screens** · **Skip mockups**

If the owner chooses separate screens, ask how much code to share.

| Choice | What follows changes to the product |
| --- | --- |
| Reuse the frontend | The preview runs the actual screens and components against isolated sample services. |
| Rebuild screens with existing components | Shared components follow the product. The mockups team maintains separate layouts, navigation and sample state. |
| Rebuild screens and components | The mockups team maintains an independent implementation and checks for drift against the running application. |

If the trial rules out a choice, explain why and recommend the closest viable option.
When only one independent option works, explain it in the first question and omit the follow-up.
If one screen needs a different approach, propose that exception in the same decision.
Record the choice and exceptions so teams and resumed imports reuse them.
Keep unrelated parts of the import moving while the owner decides.

### When reuse requires product changes

Decision on 2026-12-18. Keep production refactoring outside the import.
If reuse requires a refactor, explain its purpose, affected components and independent alternatives.
Save a [repository recommendation](2026-12-18-existing-project-imports.md) immediately and finish the remaining work.
Offer a separate project after import with the evidence and proposed acceptance checks already attached.
Choosing reuse alone never authorizes a production change.
If a new constraint appears during the build, reopen only the affected choice.

### How every option is verified

Use a disposable sample database or fixture service.
Map sample values to the application contract.
Use example states such as empty, populated, error and restricted access.
Record each component's source, demo and screen references.
Identify which screens and components are reused and which are independent copies.
Compare the running application and the saved demo with the same fixture, route, viewport and active theme.
The design file supplies intent. The running product supplies implemented behavior.
A disagreement is a finding to resolve, never a reason to silently rewrite either source.

## What appears in Previews

Offer a source switch between **Running app** and **Sample data** when both exist.
Offer **Desktop**, **Tablet**, **Phone** and a freely resizable viewport for web targets.
Keep the selected route and sample state when changing size or theme.
Use the same saved sample pages in Design and Previews.
Keep links to the source component, design frame and verification findings.

### Responsive layouts and themes

Decision on 2026-12-18. Use the application's breakpoints to choose a representative width for each distinct layout.
When Studio cannot identify the intended widths, use 1,440 pixels for desktop, 768 pixels for tablet and 390 pixels for phone.
Resizing changes the viewport so the application can reflow.

Automatically capture **Light** and **Dark** when the application supports both.
Use the application's theme control or its response to the operating system's appearance setting.
Keep the preview setting independent of Studio's own appearance.
For a single-theme application, preserve its appearance and omit the switch.
Group themes and sizes under the same screen so the screen count stays accurate.
Include the additional checks in the workload estimate.

Verify each distinct layout in each supported theme within the [selected coverage](2026-12-18-mockup-verification.md).
Save verified existing layout defects as [recommendations](2026-12-18-existing-project-imports.md) without blocking the import.
Leave the product unchanged and send differences introduced by the import back to the team.

### Native targets and preview providers

For native applications, prefer a compatible client that can run the target directly.
Follow the [native preview rules](2026-12-18-import-questionnaire.md) for streaming, resource limits and fallback.
For mobile targets, distinguish an emulator or simulator session from a reconstructed browser demonstration.
Physical phone and tablet support is deferred.
Label a reconstruction **Simulated preview** and identify unavailable behaviors.
A browser recreation cannot certify a native build.
A library without an interface skips these controls.

Start with a bundled web preview plugin that contributes controls inside Previews.
Follow the [project-specific plugin rules](2026-12-18-service-import.md) for sample data and service tools.
A later provider can declare the project formats it recognizes, machine requirements, supported targets, rendering method and checks it can prove.
Prefer a provider for a framework or runtime, since a language alone does not identify the interface.
For example, a Storyboard importer and a SwiftUI importer may need different rendering strategies.
Design the provider contract from the first two real cases before opening it to third-party code.
Keep installation, execution permissions, isolation and evidence under Studio's control.

## Tests are a separate choice

Use the [shared testing choices](2026-12-18-import-workflow.md).
For example, a website with unit and browser suites defaults to **Configure testing**.
Register both suites without installing a browser or executing either suite.
The owner can choose **Discover only** or request a baseline with **Configure and run**.
The visual import continues independently.
A failing application test cannot turn into repeated mockup reviews.

## How to avoid a thousand approvals

**Proposed default.** Automatically verify agreed behavior and ask the owner only to resolve meaningful conflicts.
The [verification design](2026-12-18-mockup-verification.md) describes the software checks and independent review.

1. Compare equivalent data, routes, viewport sizes and themes. Record expected and actual behavior alongside visual differences.
2. Send broken controls, missing screens, blank states and wrong sample data directly to the responsible team for repair.
3. Group remaining differences by shared cause. Keep every affected screen linked to the group.
4. Ask the owner about a genuine design choice with one representative comparison, the affected count, exceptions and a way to inspect all examples.
5. Apply the answer only to matching instances. Rerun the impacted checks. Keep exceptions open.

For example, 80 screens might use a compact button while Figma shows a larger button.
One decision can establish which size to reproduce for that shared component.
A separate screen where the button opens the wrong dialog still fails automatically.
Routine verification does not grant aesthetic approval or authorize changing the product.
Retain an optional gallery for reviewing the entire result.

## How projects maintain the imported design

Decision on 2026-12-18. An initial import documents the application that exists.
For subsequent interface changes, the team starts in OpenPencil.
The following example adds a way to reopen a completed task.

| Order | What the team does | What Studio verifies |
| --- | --- | --- |
| 1. Design in OpenPencil | Update the task row, its Reopen action and the pending, success and error states. | The editable design reopens and links to the affected screens and component variants. |
| 2. Convert to code | Update the existing task row component. Add a new component only if needed. | The component renders the intended states and retains its existing behavior elsewhere. |
| 3. Preview in Mocks | Run that component with two sample tasks. Reopen the second task and exercise a failed request. | Only the selected task changes. An error leaves it completed and offers a retry. No action reaches a live service. |
| 4. Wire the application | Connect the previewed component to the application's data, permissions and actions. | In an isolated test environment, the change survives a reload and the same error and retry behavior works. |

Use the same component implementation in Mocks and in the product wherever supported.
Keep the sample data available after wiring so the team can reproduce each state later.
If the owner chose a separate mockup implementation, run equivalent checks against both versions.
If design import was deferred, establish an editable design for the affected area before changing it.
Preserve supplied originals and avoid repeating the whole import.

### What must stay current before delivery

Link each changed design revision to its component source, mock states and integrated checks.
Include every affected use of a shared component, even on a screen whose own source did not change.
Remove obsolete links when a screen is retired.
Compare the saved mock and the wired screen against the same expected behavior.
The [independent reviewer](2026-12-18-mockup-verification.md) checks for missing states and stale results.
An edit after preview invalidates only the evidence that depends on it.
Refresh affected architecture links and repository guidance with the change.
Changes without a visible effect skip the visual steps.

When a project starts during import, use the latest verified inputs for the affected area.
Coordinate edits to the same design through a single writer.
Prevent an older import result from replacing newer project work.
The [deployment modes](../modes.md) use the same sequence.
On another client, verify that the design, component and checks refer to the same revisions.

### When the owner reviews a mockup

Decision on 2026-12-18. Default to **Significant changes** for interface changes after import.
Apply the selected mode after verifying the interactive mockup and before wiring it to the application.

| Mode | When Studio asks for visual approval |
| --- | --- |
| **Automatic** | Independent verification can approve a mockup that matches the agreed design without asking the owner. |
| **Significant changes** | Ask for new screens, layout changes and new interaction patterns. Continue automatically for routine changes that follow established patterns. |
| **Always** | Ask the owner to approve every visual change. |

For example, adding Reopen to an existing actions menu follows the established interaction.
Moving those actions into a new side panel changes the layout and needs approval under the default mode.
Show one comparison for a shared change, with links to all affected screens.
Record the decision against the reviewed revision.
Send failed checks back to the team for repair in every mode.
Keep unresolved scope decisions and release permissions separate from visual approval.

By reading the [build workflow](https://github.com/qnlbnsl/lgtm-studio/blob/ea06b7aba/src/server/internal/workflow/build-loop.json#L13-L18) and its [default settings](https://github.com/qnlbnsl/lgtm-studio/blob/ea06b7aba/src/server/internal/workflow/build-loop.json#L173-L178), the owner reviews mockups before planning.
The agreed design replaces that single switch with the three modes above.

## What to exercise with a fork

Use a pinned [web example](2026-12-18-import-examples.md) with no prior setup.
Test both choices, later upgrade, duplicate clicks, a setup folder with only tests, and restoration on a second machine.
Test a refused install followed by a request for a running preview.
Compare imports with and without a supplied design.
Inject a shared design difference and one genuine interaction defect.
Verify that only the design choice reaches the owner.
Restore a project with more than 64 screens without losing identities, states or components.

In single node local mode, a sleeping machine pauses both server and client.
In multi node local mode, show the selected client and keep independent work available on the others.
In single node remote mode, keep the server's records when the execution client disconnects.
In multi node remote mode, resume each assignment on a compatible machine with matching inputs.
Closing a viewing window alone must never cancel work on another computer.

## What the development branch supports

By reading the development branch at `27bbb4268`, these are the boundaries the proposal changes.

- The [setup reader](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/client/internal/checkout/studio_import.go#L21-L89) accepts version 1, up to 64 screen paths and a document up to 32 kibibytes. The [writer](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/client/internal/checkout/studio_import.go#L126-L148) protects existing files. A new outcome or inventory reference needs explicit format support. The [current publication check](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/client/internal/checkout/studio_import.go#L169-L186) accepts only a new setup file. Upgrading basic setup needs a separate checked update path.
- The [restore path](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/server/internal/mockups/tools.go#L314-L340) creates desktop screen references from paths. Restoring complete states and component links needs richer data.
- The [workflow](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/server/internal/workflow/repository-import.json#L5-L11) excludes architecture and test work. The [lead instructions](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/server/internal/teams/roles/shipped/import-lead.md#L19-L27) also exclude them. Both need to change together for new imports.
- The [architecture service](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/server/internal/architecture/jobs.go#L145-L180) already recognizes a running repository analysis.
- The [existing viewer](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/frontend/src/screens/architecture/page.tsx#L94-L110) watches the repository's saved state. The [scanner](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/client/internal/architecture/scan.go#L40-L64) can skip files or hit limits. A partial result must identify missing coverage.
- The [current delivery workflow](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/server/internal/workflow/repository-import.json#L58-L61) and [server transition](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/server/internal/board/import.go#L251-L301) require an owner action to publish. The revised design automates delivery for new imports. Keep existing active imports on their original agreement.
- The [preview service](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/contracts/proto/lgtm/v1/preview.proto#L10-L40) describes a running product on a client. The [add-on validator](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/internal/addonpkg/semantics.go#L16-L22) permits declarative widgets and dashboards. Executable preview providers require a new capability.
