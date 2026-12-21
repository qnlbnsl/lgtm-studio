# Bringing an existing project into Studio

> Replaced in part on 2026-12-20. See [the import wizard plan](2026-12-20-import-wizard/plan.md) and [the user interface import](2026-12-20-import-wizard/ui-import.md). This document records the earlier design.

Discussion draft, 2026-12-18.

Start with the [shared import workflow](2026-12-18-import-workflow.md) for the decisions from adding a repository through delivery.
This document explains what each part saves and how it resumes across machines.
The [design questionnaire](2026-12-18-import-questionnaire.md) records the differences between project types.

**The first milestone is a repository the owner can work on.**
Studio should know what the project does, where the code lives and how to work with it.
The owner should be able to ask for the first change.

## Each part of the import has its own result

Decision on 2026-12-18. Import is the name for everything Studio can bring in from a repository.
The import lead is the project lead for the import and coordinates its independent parts.
Studio [offers the import in repository chat](2026-12-18-import-workflow.md) without starting the repository agent.
Each part starts as soon as its own prerequisites are available.
For example, the architecture agent can map the code while the owner decides whether to import the user interface.
Skipping the interface leaves the map and test discovery available.
The owner can start a skipped part later from the repository conversation.

The following grouping is proposed.
Show only the parts relevant to this repository.
Keep separate results for different targets of the same application.

| Part | What counts as done |
| --- | --- |
| Repository setup | Studio can reopen the saved configuration and explain the project. |
| Architecture | The map explains responsibilities and connections. A folder listing alone leaves analysis incomplete. |
| Development environment | Import saves the portable requirements. On first use, verify dependency loading separately on the selected machine. |
| User interface | Each selected result has its own evidence. A supplied design can reopen even if comparison with the running app is waiting. |
| Tests | Studio documents suites, registers them by default and records a baseline only when requested. Verify registration separately from execution. |
| Native build and preview | Record the build result for each requested target. Verify launch separately on the selected simulator or device. |

Show the result first and put the evidence behind **Details**.
A part that is still working shows its current activity.
A part that cannot proceed names the missing prerequisite and what it prevents.
Group related checks under one explanation when they need the same machine.
Keep a skipped choice distinct from an unavailable capability or a failed check.
Release waiting agents and preserve their progress.

## When the owner can start a project

Decision on 2026-12-18. Make the repository usable before the import finishes.
Prioritize the repository guide and the architecture overview while independent teams work in parallel.
Save the guide on the import branch and make a verified copy available to new projects and repository chat without launching an agent.
As soon as it explains the active code, entry points and architecture, show **Repository ready** and enable **New project**.
Identify gaps in the guide and keep the detailed map, design reconstruction, mock data and test setup running independently.

New projects start from the selected base in separate worktrees.
They can read the guide without inheriting unfinished import changes.
Do not reserve the entire repository for the import.
If another project changes an input, refresh only the affected guide sections, assets and checks before merging.
Preserve unrelated work from both branches.

Decision on 2026-12-18. Merge a full or targeted import as soon as the allowed work for this run has passed verification.
Use the repository's normal merge process and respect branch protections.
Keep deferred results visible in the merged setup so they can be completed later.
A missing platform can defer its own checks.
A failed import check on an available target still needs a repair.
Never defer a failure just to make the import appear complete.

## How Studio finds work that can resume

Decision on 2026-12-18. Check saved setup in software when Studio adds or clones a repository.
Do not launch an agent, spend model tokens or reopen the wizard to check an existing setup.
Give each product, import part and target a stable identifier, a status and a reason where needed.
The following example proposes a record inside `.lgtm/studio.json`.

```json
{
  "product": "catalog",
  "part": "interactive_preview",
  "target": "iphone",
  "status": "deferred",
  "reason": "requires_platform",
  "requires": { "os": { "type": "Darwin" }, "tools": ["xcode", "ios_simulator"] }
}
```

| Saved reason | What Studio does |
| --- | --- |
| The owner declined this part. | Keep it available on request. A machine change never reverses the choice. |
| The platform was unavailable. | Compare the required operating system with the client's reported capabilities. Identify any remaining tool or runtime requirements. |
| An authorized job lost its client. | Recover the same assignment when it reconnects. Never start a second copy. |
| The reason is unknown or outdated. | Preserve the record. Show the uncertainty in the import details without guessing or running anything. |

On a matching clone, show one quiet option in the repository's setup result.
Group eligible parts together and let the owner choose a subset.
For example, show **This Mac can help with iPhone previews and tests** and **Review setup**.
Show missing tools before calling a target ready.
Ordinary startup, adding a client and reconnecting must never generate a new invitation.
Refresh availability silently from client reports.
Deduplicate the offer on the server by repository, product, part, target and newly possible work across repeated clones.
Keep dismissed suggestions available in Settings and through the repository lead.

An explicit request for testing can start just the testing import years later.
Resolve the current base revision and check whether the target and its prerequisites still exist.
Reuse valid evidence and refresh only affected inputs.
Start a new targeted run from the current base if the original import has merged.
Never restart unrelated imports or infer permission from the saved file.

## What the next agent should know

Decision on 2026-12-18. Build repository memory as the import discovers the project.
Keep a readable guide in `.lgtm/` and update it as lasting facts change.
New agents should be able to get oriented without repeating the survey.

Proposed filename — `.lgtm/repository.md`.
The guide answers four questions in a few short sections.

| Question | What to save |
| --- | --- |
| What does this product do? | Describe the product, its users and the main journeys. |
| Where does the work happen? | Name the active parts, their entry points, the connections between them and any retired alternatives. Link to relevant indexes. |
| How do I work on it? | Identify the tool versions, setup instructions, sample data, preview commands and test definitions. Distinguish discovered commands from verified ones. |
| What should I know before changing it? | Record lasting decisions, constraints, workarounds and known gaps with evidence and the source revision checked. |

### Keep the guide current without repeating the import

The import lead collects verified findings from each team.
Studio updates the guide through one writer and saves it with the portable setup.
The proposed setup format references the guide from `.lgtm/studio.json`.
Derive the short chat summary from the guide so that the two accounts stay consistent.
Keep large indexes separate and retrieve only the sections relevant to an assignment.
Preserve owner edits and reconcile concurrent changes before writing.

After a project changes an entry point, command or durable decision, refresh the affected sections with its changes.
Decision on 2026-12-18. Each project maintains the parts of the import it changes.
Refresh affected architecture connections and verify the [design, components and mockups](2026-12-18-web-import.md) alongside the product change.
Keep unrelated results intact.
On an external update, compare the current revision with the inputs behind those sections.
Flag stale claims and check only the affected sources.
Agents use the guide as background and verify the relevant code before modifying it.
Keep credentials, private paths, chat transcripts and live assignment details out of the project's repository guide.

## How an import becomes a recommendation

Decision on 2026-12-18. Product refactoring belongs in a separate project.
The lead saves a recommendation when it discovers the constraint.
Finish the remaining import work and bring the recommendation to the owner afterward.

### Existing product defects become recommendations

Decision on 2026-12-18. Automatically record verified defects in the original product as recommendations.
Examples include clipped layouts, inaccessible controls, missing design tokens and inconsistent component behavior.
Use evidence gathered during selected import work without starting a separate product audit.
Keep production code unchanged.

Group findings by demonstrated cause and order the groups by severity.
Explain the impact in ordinary language and link every affected screen, component or state to its evidence.
If a shared cause is uncertain, keep the findings separate until verified.
For example, one shared menu defect across twelve screens produces one recommendation with twelve affected screens.

After delivery, Studio includes findings in the [completion message](2026-12-18-import-workflow.md) in repository chat without starting a model.
Show the number of distinct issues, the most serious impacts and a link to **Recommendations**.
The repository agent can discuss the findings on demand.
Only the owner can start a follow-up project.

### How the lead saves a finding

Proposed tool — `record_recommendation`.
Studio derives the repository and originating project from the calling agent.
Save the finding immediately and return a stable identifier.
Reuse that identifier on retries and combine new evidence for the same issue.
Keep the record independent of the original chat and session report cleanup.

The following example shows the information passed to the next lead.

| Field | Example |
| --- | --- |
| Title | Make live order updates replaceable |
| Finding | The orders screen opens a fixed production WebSocket connection. |
| Effect | The preview cannot replay live updates with sample orders. |
| Evidence | Link the affected component, checked revision and isolated trial result. |
| What the import did | The owner chose a separate order screen. The rest of the preview uses the application frontend. |
| Proposed change | Let the application supply the order event source and provide a local sample source. |
| How to verify | Show an order update and a reconnect in the real screen with sample data. Check that normal production behavior stays intact. |

Use the repository's Recommendations view and include a short link in the import summary.
Offer **Start project**, **Discuss**, **Later** and **Dismiss**.
Only **Start project** creates a project and opens Define with the saved evidence.
If a project already exists, offer **Open project** and resume the same work.
The new lead rechecks the finding against the current revision before changing code.
After verification, update the recommendation and the affected guide entry.

A recommendation never counts as proof that an import check passed.
If the owner chose a working alternative, verify it against that choice.
If a required result remains impossible, report the gap and continue independent work.
Ask for a scope change only if needed to close that result.

### What survives a change of machine

In every deployment mode, clients on the same server share the recommendation and its project link.
Resuming on another client recovers the decision and the next unfinished action.
A fresh installation with a different database can restore the guide and its documented limitations from Git.
It cannot infer private decisions or active projects from the guide.
The proposed [Studio data backup](2026-12-18-studio-memory-and-recovery.md) also restores private decisions, recommendations and agent handoffs when the owner recovers the server.
Recheck any remaining limitation before suggesting new work.
Never start a project from repository text alone.

### What Studio can reuse

By reading the development branch at `27bbb4268`, the [portable setup](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/client/internal/checkout/studio_import.go#L21-L35) carries a summary.
The [restore operation](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/server/internal/checkouts/import.go#L109-L145) saves it for [new repository chats](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/server/internal/chats/context.go#L34-L65).
The [session report service](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/server/internal/settings/recommendations.go#L26-L88) already groups suggestions by repository.
Keep session report approval separate from explicitly starting a project.

## How an iPhone import looks on Linux

Proposed wording for an import with a supplied design and a requested simulator check.

> **Repository ready · Two checks need a Mac**
>
> Studio saved the architecture map, opened the design file and found the test suites.
> You can keep working here.
>
> Building the iPhone app and opening it in Simulator require a Mac with Xcode and the matching simulator runtime.
> Connect a Mac to run those checks while Studio stays on Linux.
>
> **Connect a Mac** · **Continue on a Mac later**

**Connect a Mac** opens **Machines → Add a client** with a return link to this import.
If a compatible Mac is already connected, show **Use this Mac** with its name.
If the Mac is offline, show which machine needs to reconnect.
If it lacks a required tool, name the tool and offer setup on that Mac.
Check the selected source revision and existing permissions before dispatch.
Apply the Mac's [first-use setup preference](2026-12-18-import-workflow.md) when the owner requests the outstanding work.
Keep the current Studio window and the rest of the work on their original machines.

**Continue on a Mac later** records the missing checks and lets the current run finish.
Studio commits the portable configuration and verified assets to `lgtm-studio-import`.
When a remote is configured, Studio pushes the branch and verifies its tip.
After the merge, a new Mac can clone the normal base branch.
While a merge is pending, offer **Copy branch link** on request.
For an existing clone, offer to open the matching revision without overwriting local changes.
Without a remote, explain how to transfer the saved branch locally.
Never show a successful push when the remote refused it.

On the same server, a Mac selected during an active import joins that import.
On a separate installation, restore the portable records and check their inputs before reuse.
The saved setup names pending targets so that a fresh installation can offer the unfinished work.
An installation never inherits permission to install or execute code from a Git file.
Keep local machine results and credentials on their original installation.

Report **Repository ready** while selected teams are still working.
After merging, summarize the outcome as **Import merged · Two checks need a Mac**.
Reserve **Import complete** for a result with no outstanding selected checks.
If the owner skipped native work, omit the request to connect a Mac.

## How one import lead coordinates several products

Decision on 2026-12-18. The import lead plans one import around the products the owner selected.
Use the repository guide and architecture map to show where those products share code, services and data.
Record each shared dependency once and link it to the products that use it.
Preparing a shared library for the website does not select every application that uses the library.

Assign each shared result to one team.
For example, only that team edits a shared design file.
Product teams work in parallel in separate worktrees within the available machines' memory, processor and storage limits.
Team leads post shared results, revisions and blockers on the message board.
Only work that needs a missing result waits for it.

Track progress and evidence by product, import part and target.
If a shared input changes, repeat only the checks that depend on it.
Before merging, verify the selected results together on the import branch, including their references to shared assets.
Apply the same merge and deferral rules as for a single product.
When the owner adds a product later, reuse verified shared results whose inputs still match.

## What is in the repository?

The survey describes each runnable or reusable part in ordinary language.
It records the platforms separately.
The owner can correct the summary without filling out a classification form.

| Kind of project | What Studio should find first |
| --- | --- |
| Web application or website | Find the entry pages, routes, components and data sources. |
| Desktop application | Find the windows, native integrations and targets for macOS, Windows or Linux. |
| Mobile application | Find the screens, navigation and targets for iOS, iPadOS or Android. |
| Service or background process | Find the interfaces, jobs, data stores and external dependencies. |
| Command-line tool | Identify setup and usage commands for the repository guide. Use the existing Terminal. |
| Library or software development kit | Record the public interface, examples, supported environments and existing tests. Leave usage verification to the owner. |
| Extension or plugin | Find the host application, entry points and permissions. |
| Infrastructure | Identify declared resources, environments, dependencies and configuration files. Show the Infrastructure tab inside Architecture when definitions are present. |
| Data pipeline | Trace inputs, processing steps and outputs on the existing Architecture map. Keep tab visibility unchanged by pipeline detection. |
| Machine learning | Identify the models, datasets, training and inference entry points and hardware requirements from the checkout. |
| Embedded firmware | Identify target boards, toolchains and hardware interfaces from the checkout. Document how to build, flash and debug the firmware. |
| Game | Identify the engine and version, scenes, scripts, assets and dependencies. Map gameplay systems and identify interface elements separately. |

A repository can contain several of these.
Decision on 2026-12-18. A possible project type guides discovery only.
Finding a package manifest or exported functions must never suppress application discovery or add verification tasks to the import.
For example, a desktop shell can host a web application that talks to a service.
Studio should link the three parts and reuse the shared screens.
It should identify a shared library once even when several applications use it.
Unknown projects can still get a basic import.

### How plugins extend discovery

Decision on 2026-12-18. Every project type can use the shared import workflow without a specialized plugin.
The import lead uses the checkout and project documentation to prepare the guide and identify available work.
An enabled plugin can add discovery rules, dependency setup, previews or checks for a particular framework, platform or host.
Show only the relevant actions within existing views.
Keep specialized execution optional and subject to the same machine permissions as other import work.
When a plugin becomes available later, offer its capabilities on request without repeating the original import.

## What changes across machines?

In all [four deployment modes](../modes.md), the client with the checkout reads the project.
The server keeps the result.
On a single local computer, both depend on that computer staying available.
With a remote server, the saved summary remains available when the client disconnects.
In Personal mode, offer the saved branch for another installation.
In Connect with a single client, offer to add a client when the server supports it.
In either multi-node mode, check the connected clients before suggesting another one.
If a suitable machine is unavailable, Studio identifies which checks remain unverified.
Reading a mobile project on a server does not prove it launched on a device.

## How to check the shared workflow

Use the [20 sample repositories](2026-12-18-import-examples.md) to test discovery, setup and recovery.
Use the combined repository to check that teams can work independently and deliver a consistent result together.
