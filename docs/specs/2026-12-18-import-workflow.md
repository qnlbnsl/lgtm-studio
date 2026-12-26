# From adding a repository to the first project

> Replaced in part on 2026-12-20. Adding a repository now starts nothing, there is no skip or basic setup, and the import runs as an import project with a wizard. See [the import wizard plan](2026-12-20-import-wizard/plan.md). This document records the earlier design.

Shared import workflow, 2026-12-18. This proposal applies to new imports across [all 20 cases](2026-12-18-import-questionnaire.md).
Keep an active import on the workflow, scope and delivery permissions it started with.

**Studio checks the repository before starting an agent.**
Studio restores an existing setup without spending model tokens.
For a repository with no setup, the owner chooses between importing the project and saving basic setup.
Both choices leave the original checkout available for normal work.

## What happens when the owner adds a repository

1. The owner clones a repository or opens a local checkout on a selected client.
2. The client identifies the repository, selected base and exact commit. It checks the committed `.lgtm/studio.json` and reports uncommitted changes separately.
3. The server matches that result to the repository's saved choices, active import and pending delivery. Another checkout on the same server must not create a second import.
4. The website shows the first matching result below. This check needs no model, sign-in to a harness, dependency installation or project execution.

| First matching condition | What the owner sees | What Studio does |
| --- | --- | --- |
| A setup job, import or delivery is already open. | The current activity or pending action. | Reconnect to the same work. Show its actual client and outstanding decision even if that client is offline. |
| The client cannot establish the commit or read the setup. | **Setup check interrupted** with the reason. | Retry the read when the client recovers. Preserve the last known result. |
| The committed setup is invalid or newer than Studio supports. | **Review setup** with the affected file. | Preserve the file. Offer recovery without replacing it or starting an import. |
| A supported setup references missing or changed assets. | **Review affected items** with the missing results. | Restore valid parts and offer a targeted repair. |
| A valid full or partial import exists. | Repository chat with the saved guide and results. | Restore the verified parts. A newer import supersedes an old skip. Offer newly possible work quietly on clone. |
| A previously imported base has lost its setup. | **Review setup** with the last known revision. | Check for a branch change or intentional removal before offering restoration. |
| A basic setup exists or the server remembers a skip. | **Repository ready · Basic setup** with access to **Start import**. | Restore basic mode. Show whether the setup is available in this installation only. |
| The selected commit has no setup and no earlier decision applies. | **Start import** or **Skip for now**. | Wait for the choice. A folder containing only `.lgtm/tests.json` takes this path. |

Only a confirmed missing file counts as absent.
An empty repository needs its first commit before setup can start.
A detached checkout can read an existing setup.
Ask for a base branch before writing from a detached checkout.
A valid newer import retires obsolete basic setup jobs and pending merge choices.
A partial source inventory can coexist with a conclusive setup check.
For example, a large repository can exceed the architecture scan budget while its saved configuration remains readable.
If the selected base changes before the owner acts, repeat the check against the new commit.
Ignore a late response for an earlier selection.

## What appears first in repository chat

Decision on 2026-12-18. Studio creates the first message from the setup check when the owner adds or clones a repository.
Label the message **Studio** and keep it in repository chat.
For a new repository, it offers the import directly.
For an existing repository, it summarizes the saved setup or links to the active work.
Update that message in place on a repeated check.
Opening the chat, reading the result and using its buttons consume no repository agent turns.

| Owner action | What starts |
| --- | --- |
| Open the repository or reconnect | Studio shows the saved result. No model starts. |
| Choose **Skip for now** | Studio writes the basic setup and offers the merge choice in repository chat. No model starts. |
| Choose **Start import** | Studio creates the import project and opens its chat. It starts the import project lead directly. |
| Send an ordinary message in repository chat | Studio starts or resumes the repository agent with the setup result, available guide and relevant import status. It sends the owner's message once. |
| Send a message in the import project | Studio routes it to the import project lead without involving the repository agent. |

If the owner asks a question before deciding, keep the invitation available.
If the owner asks the repository agent to start an import, use the same action as the button.
Save the owner's request and relevant decisions with the project.
Keep the repository conversation in its original scope.

### The first question for a new repository

Show the proposed import lead's harness name, account, model and client with **Change** when available.
Resolve the choice from saved settings and machine reports without starting a session.
Resolve missing access only when the requested action needs it.
Keep this invitation beside the repository chat composer until answered.

> **Import this repository into Studio?**
>
> Studio will map the code and write a guide. You choose what else to set up.
> Studio will merge the verified work into the selected base when it finishes.
>
> Skipping saves only the basic configuration. You choose who merges it.
>
> **Start import** · **Skip for now**

Show the actual base and destination next to the choice.
Explain that either choice creates `lgtm-studio-import` and pushes its changes when a remote is configured.
Closing the window without choosing leaves the repository unchanged.

The server accepts one answer against the open invitation, repository, client, base, commit and displayed destination.
Record the verified destination repository identity or an explicit local-only choice.
Recheck it before creating the worktree, pushing or merging.
A remote added after a local choice or redirected to another repository needs a new delivery choice.
Keep the existing work while that decision is pending.
It saves that choice and a resumable assignment together before starting work.
Studio owns setup and delivery even when the repository agent has never started.
A double click, a second window or a restart must return the saved choice and the same branch.
If a second window sends a different answer, show the recorded choice there and discard the stale answer.
If an agent fails to start, resume from that assignment after recovery.

## Every import has its own Git worktree

Decision on 2026-12-18. Always create a separate worktree for `lgtm-studio-import`, even for a clean checkout or a fresh clone.
Apply this to basic setup, full imports and later targeted imports in every deployment mode.
Restoring an existing setup alone creates no worktree.

Start from the latest commit on the selected base and record that commit with the assignment.
Use that same revision for discovery, including the guide, architecture map and dependency definitions.
Leave staged changes, unstaged edits and untracked files in the original checkout, including local edits to `.lgtm/`.
Never stash those changes, copy them into the import or switch the owner's branch.
If there are local changes, show a notice without requiring a reply.

> Studio is importing the last commit on **dev**. Your uncommitted changes will stay in your working folder.

Use the actual base name in the notice.
On resume, reuse the recorded worktree after checking its branch and history.
If Studio cannot prepare the worktree, preserve the assignment and report the cause.
Never fall back to running the import in the original checkout.

## Skip for now saves only basic setup

Decision on 2026-12-18. Store **skipped** in the Studio database against the repository.
All clients of the same Studio installation share that decision.
Another installation with its own database evaluates the checkout independently.
Revisit the scope of a skip when Studio supports multiple owners or teams.
Create the missing `.lgtm` directory in the import worktree even on skip.
Studio creates a minimal `.lgtm/studio.json` on the import branch.
The proposed basic format records the schema version, source revision and a basic setup status.
The file records the available setup. The database remembers the owner's decision and any pending merge.
Preserve existing test settings, workflow files and unrelated edits.
Read the new setup back from the commit and verify that only the intended configuration changed.
Push that commit when the repository has a writable remote and ask who should merge the basic setup.
This path launches no import project, architecture agent, installation or mockup work.

A fresh clone that includes the basic configuration opens directly in basic mode.
An explicit request to the repository agent starts the full wizard later.
Reuse the known unmerged branch if it still matches the recorded tip.
If the basic change has merged, start from the updated base.
Upgrade the basic file after checking that it has not changed unexpectedly.
Retire the old basic merge question when the owner starts the full import.
The full import follows its own delivery rules.
A valid full setup takes precedence over a remembered skip.

## Start import creates one project

Studio creates the import project from the saved assignment.
The import lead is the project lead of that import project.
Start it directly in the project worktree with the selected revision, setup result, client and saved decisions.
Its first task is to start parallel discovery.
Do not start a repository survey agent or promote a repository chat into the project.
Never ask a second time whether to create the project.
Keep a link to the project in repository chat.
Save verified findings and the final outcome for the repository agent to read on demand.
Updating that context never wakes the repository agent.

### How the import project lead gets its model

Decision on 2026-12-18. Use the configured **High** complexity model order for import leadership.
The repository chat model has no effect on this choice.
Each worker and reviewer still uses the settings for its own assignment.

Proposed mapping — inherit the model order from **Planning → High**.
Check each candidate in order for project lead coordination capability, execution mode and an eligible signed-in account on the selected client.
Keep the project lead's tools and permissions.
Use each choice's configured reasoning effort.
If no choice can run, show the reason and **Change model** on the same project.
Resume that assignment without repeating the setup question.

By reading the [assignment mapping](https://github.com/qnlbnsl/lgtm-studio/blob/ea06b7aba/src/server/internal/modelpolicy/assignment.go#L27-L39) and [model keys](https://github.com/qnlbnsl/lgtm-studio/blob/ea06b7aba/src/server/modeldefaults/types.go#L67-L86) at `ea06b7aba`, lead roles have no complexity setting.
The import workflow needs an explicit rule to inherit the high-complexity choices while retaining the [coordination requirement](https://github.com/qnlbnsl/lgtm-studio/blob/ea06b7aba/src/server/modeldefaults/resolve.go#L133-L145).

### Discovery runs in parallel during Define

Decision on 2026-12-18. The import project lead starts the dedicated Architecture agent and read-only discovery workers together for a full import.
Start independent assignments as soon as the client has capacity, even for a small repository.
The lead can split a large assignment by product without repeating discovery of shared code.
For a targeted import, start only the discovery needed for the requested work.

The client shares one inventory of tracked paths at the selected commit.
Each worker receives the relevant paths and reads the source needed to verify its findings.
Discovery workers cannot edit files, install packages, run the product or execute tests.

| Assignment | What it returns to the lead |
| --- | --- |
| Products | Identify active products, entry points, shared workspaces, repository instructions and retired examples. |
| Architecture | Map responsibilities and connections. Reuse a current map or join the matching analysis. A folder map alone leaves analysis incomplete. |
| Dependencies | Identify tool versions, package managers, lockfiles, services and missing prerequisites on eligible clients. |
| Interface and design | Find screens, routes, reusable components, sample data and design sources. Flag uncertainty about external designs. |
| Tests | Identify suites, commands, platforms and prerequisites. Distinguish configured suites from those found only in source. |

Workers post findings to the import lead through Studio with the commit, supporting paths and any gaps.
The lead resolves conflicting findings against the source and combines related questions before asking the owner.
For example, if previews and tests need the same packages, record one shared requirement for that workspace.
Show each assignment's progress as results arrive.
If a worker disconnects, retain completed findings and resume only the unfinished assignment.
An incomplete search cannot establish that a feature is absent.

### When a discovery worker needs a stronger model

Decision on 2026-12-18. Start product, dependency, interface and test discovery workers at **Medium** complexity.
The import project lead and the dedicated Architecture agent use **High** complexity from the start.
Each role keeps its configured model order and reasoning effort for the selected complexity.

The lead can move one unresolved assignment to **High** without asking the owner.
For example, a dependency worker may find conflicting build instructions across several nested workspaces.
Pass along the exact question, source revision, paths already checked and verified findings.
Keep the assignment read-only and record the reason for the change in its activity.
Leave other workers and completed results alone.

An offline client, missing permission or unreadable file needs recovery.
Changing models cannot resolve those conditions.
If the stronger model still cannot settle the question, preserve the uncertainty and continue independent work.
Ask the owner only when their decision is needed for a selected result.

### How the lead uses early results

The lead starts the repository guide from the product findings and architecture overview.
Verify that the guide explains the active code and its entry points before enabling **New project**.
Do not wait for the detailed map, design search or test inventory to finish.
Add later findings to the guide as they are verified.

### Which products should Studio import?

Decision on 2026-12-18. Skip the product question for a single product.
Shared packages, examples and multiple build targets for the same product do not trigger it.
When discovery finds several products, show one checklist beside the import chat composer.
Preselect active products and leave deprecated or retired products unchecked.
Keep examples out of the default selection.

| Product | Selected | Why |
| --- | --- | --- |
| Website | Yes | The release workflow publishes it. |
| Administration dashboard | Yes | The deployment settings list it as a separate application. |
| Legacy dashboard | No | The migration guide says the administration dashboard replaced it. |

Give each product a short reason with a link to the evidence.
A folder name or the age of the last commit alone cannot establish retirement.
If the evidence conflicts, mark the product **Uncertain** and let the owner decide in the same checklist.
The owner can override any suggested selection.

Continue repository discovery while the choice is open.
Start product teams only for selected products.
Include required shared dependencies once without selecting other products that use them.
Leave excluded products available for a later targeted import.
Reuse the selection on resume.

### How the lead presents the selected work

The lead plans the split and shows a short list of deliverables with the expected results.
Show the full acceptance checks under **Details**.
Keep worker instructions out of task titles.
There is no separate plan approval.
On 2026-12-26, the owner decided how this rule applies to an import with Extras.
Saving Extras approves everything inside that choice, and the button says that it starts the import.
The lead then writes the requirements and confirms the scope with `write_end_result`.
Each requirement declares what it covers as data in the field `scope`.
A scope names the repository guide, the original design, or pairs of a component of the saved inventory and an extra, which is the user interface or the tests.
An exclusion declares no scope, and a proposal may declare one.
The server compares only this data with the saved choice, and it does not judge the text of a requirement.
The tool refuses a missing scope, an unknown component, a missing guide and a part set to Now that no requirement covers.
The refusal gives the exact reason, so the lead corrects the draft itself and nothing waits for the owner.
When no requirement is a proposal and every declared part is set to Now, the same write agrees the revision and the project enters Import.
The record says that the agreement came from the saved Extras.
The owner still decides about each proposal and each declared part that is not set to Now.
The tool returns these findings to the lead, and the Deliverables tab shows them beside the approval.
The lead sends everything beyond the saved Extras as a proposal, such as a product change or another preview strategy.

The saved Extras are the limit of the work, whatever a requirement says.
The briefs of the teams and of the reviewers carry the saved choice as data, and they say that it wins over the text of a requirement.
Work beyond the choice stays undone, and a team reports it to its lead.
The approval gives no permission.
Studio checks the owner's preview decision at each start of a preview and at each installation that it runs.
Studio accepts one test run, from the import lead, with exactly the chosen suites on the baseline commit.
Only the delivery of the import merges its branch, because the merge tool refuses a direct import.
A command that an agent runs in its own shell is limited by its permission level and by the requests of that level, and not by the saved Extras.
The owner can reopen the requirements during the phase Import, and then the next approval is the owner's own.
Studio refuses to reopen them after that phase, because it can approve no later revision then.
The rule is the same in every [deployment mode](../modes.md), on PostgreSQL and on SQLite, and it needs no open website.

New projects start on their own branches from the selected base.
They can read the verified guide through Studio while detailed analysis and other imports continue.

### What the owner decides as discoveries arrive

Offer one relevant decision at a time beside the composer.
Apply the answer to the actual Studio setting or assignment before telling the team to proceed.
Keep independent teams running while a decision is open.
Do not turn generated settings, routine repairs or test discovery into proposals.

| Discovery | Choice and effect |
| --- | --- |
| Missing tools or packages | Save the requirements. Apply the selected machine's installation preference when an action needs them. |
| A visible or uncertain interface | Show the deliverable checklist and the coverage options together. Default to Complete and offer Essential or Custom. Keep the Figma upload and skip action visible. A clear headless project skips this choice. |
| The owner wants design work and no source is confirmed | Ask about external designs before offering reconstruction. Preserve supplied originals. Allow deferral. |
| Interactive previews are wanted | The mockups lead checks feasibility first. Recommend reuse when feasible. Let the owner choose the existing frontend, separate screens using shared components or an independent recreation. |
| Test suites exist | Offer three testing choices with **Configure testing** preselected. Only **Configure and run** requests a baseline. |
| A requested target needs another machine | Offer a compatible client or defer just that target. Show the missing prerequisite once. |
| A product change would be needed | Explain the limitation, offer viable alternatives and save a recommendation. Leave refactoring to a separate project. |

See the [web choices and isolated setup](2026-12-18-web-import.md) and the [optional service plugins](2026-12-18-service-import.md).
The [case notes](2026-12-18-import-questionnaire.md) describe other targets.
Discovering a project type never adds a mandatory usage test.

## What to do with existing tests

Decision on 2026-12-18. Show one choice for the selected products when discovery finds existing suites.
List the suite names and platforms with commands and prerequisites under **Details**.

| Choice | What Studio does | Evidence |
| --- | --- | --- |
| **Discover only** | Document the suites and commands in the repository guide. Leave runner settings unchanged. | Link each suite to its source definition. |
| **Configure testing** (default) | Register the suites with Studio's test runner and describe their environments. Leave execution for later. | Read back the effective settings and show **Configured · Not run**. |
| **Configure and run** | Configure the suites and run them through Studio to establish a baseline. | Link each suite and platform to its recorded outcome and diagnostics. |

Discovery is read-only.
For either configuration choice, the testing team checks the selected revision, working directories, commands, platforms and environment requirements.
Reuse matching settings and preserve unrelated suites.
If the checkout and Studio disagree, show the difference with the choice and bind the answer to that exact definition.
Verify the runner received the selected settings before reporting success or starting a run.
Never substitute a stale definition or repeat an approval for unchanged settings.

Keep proposed settings and baseline runs private to the import candidate and its definition digest.
Promote matching settings only after confirming the merge.
Cancellation leaves the base runner and ordinary projects unchanged.
Configuration alone triggers no installation or test execution.
An authorized run uses the execution client's first-use setup rules.
Keep independent import work moving while the testing team waits for results.

### How to interpret a baseline

Record the source revision, effective settings, run identifier and pass, fail and skip counts for each suite and platform.
An executed suite can establish a baseline even when tests fail.
Group verified existing failures into [recommendations](2026-12-18-existing-project-imports.md) without blocking delivery or changing product code or tests.
Keep runner faults, timeouts and missing machines separate from product failures.
For example, if preparation fails before the first test starts, show **Not run** with the diagnostic.
Preserve completed results and resume only the affected work when its prerequisite recovers.
Zero discovered tests and an entirely skipped suite both count as **Not run**.
A timeout after some cases ran counts as **Partial**.
Keep completed counts and diagnostics in each case.
For a persistent preparation error, offer to defer the affected suite or retry after the prerequisite changes.
Never claim a complete baseline for unexecuted suites.

If discovery confirms there are no tests, skip the testing question.
After import, offer a separate project to add tests through Recommendations.
An incomplete scan leaves test coverage unknown.
No follow-up project starts automatically.

## Prepare the environment on first use

Decision on 2026-12-18. Import records the environment definition in `.lgtm/`.
Cloning, opening a project and connecting a machine never trigger installation.
The first requested action that needs an environment triggers preparation on the client that will run it.
For example, a live preview requested during import can trigger setup while reading the guide cannot.

Record each workspace's tool versions, package manager, manifest and lockfile paths, required services and platform constraints.
Refer to existing project definitions by repository-relative paths.
Keep trust decisions, credentials, installed packages and local paths on the installation that owns them.

### How a machine prepares the requested work

1. Check the selected revision and the saved inputs for the requested product and target. Refresh only changed requirements. A move to another machine alone needs no agent survey.
2. Reuse a compatible environment where possible. Otherwise calculate the missing tools, packages, services and additional disk space.
3. Apply the destination machine's preference below. An import file cannot authorize its own installation.
4. Prepare only what the requested action needs. Concurrent requests for the same working copy and inputs share one setup job.
5. Verify that the dependency loads in the environment the action will use. Record the result against this machine and revision, then continue the authorized action.

| Machine preference | When preparation is needed |
| --- | --- |
| **Automatic** | Prepare trusted repositories within the machine's granted permissions. For an untrusted repository, ask before installing. |
| **Ask first** | Show the missing items, setup scripts and estimated storage together. Remember the answer for the approved work on this machine. |
| **Manual** | Show what is missing and how to prepare it. Leave installation to the owner. Recheck when the owner requests it. |

Respect an earlier decline for the same work.
Extra privileges, new credentials and license acceptance remain separate decisions.
A blocked setup pauses only the work that needs it.

### Which repositories can install automatically

Decision on 2026-12-18. Studio stores installation trust in its server database, outside the repository.
Clients connected to the same Studio server share these choices in all four deployment modes.
Each client still applies its own machine preference.
Only **Automatic** uses trust to skip an installation prompt.

When an Automatic client first needs to install dependencies without a matching decision, include these choices in the installation prompt.
Show the actual repository and owner names.

| Choice | Effect |
| --- | --- |
| **Trust this repository** | Allow future preparation for this repository on Automatic clients of this installation. |
| **Trust repositories owned by this GitHub account or organization** | Allow future preparation for repositories verified as belonging to the named owner. |
| **Ask every time** | Ask once per new installation job for this repository, even if its owner is trusted. Reusing an existing environment needs no prompt. |

Apply a repository choice before an owner choice.
Save the choice only when the owner approves setup.
Let the owner review or revoke it in Settings.
Declining setup leaves the job unstarted and grants no trust.

Proposed identity checks for automatic preparation

- Match a hosted repository and its current owner by verified identities. A name, remote address or file in the checkout cannot establish trust.
- Evaluate a fork under its own identity and owner. A pull request from an untrusted fork cannot borrow the destination's trust.
- Recheck ownership after a transfer. Discard grants tied to the prior owner. If verification fails, ask before installing.
- For a local-only repository, limit trust to the registered checkout. Hide the GitHub owner choice.

Trust covers dependency preparation within the existing isolation and access rules.
It grants no extra permission to run the application, publish changes or access credentials.

### What preparation may run

Recheck trust, scope and machine capabilities at dispatch.
Apply product restrictions to setup hooks, dependencies, child processes and test services.
An install or test choice never authorizes deployment, device flashing, training or automatic model and engine downloads.
When isolation cannot enforce those limits, defer the affected job and explain why.
Continue independent jobs.

### How Studio chooses where to run

| Requirement | Preferred environment |
| --- | --- |
| Ordinary language packages | Share managed tool versions on the client and isolate writable packages by working copy. |
| A database or supporting service | Start a disposable container with sample data. Reuse a compatible project Docker Compose definition within the authorized scope. |
| A specific Linux environment | Use a development container when the project needs it. |
| A native build or preview | Select a compatible client with the required platform tools. Keep unavailable targets deferred. |

When disk space runs low, reclaim only unused Studio-managed environments that can be recreated.
Preserve active work, owner-managed installations and persistent data.
Recreate reclaimed environments on the next request under the current machine preference.
See the [web setup examples](2026-12-18-web-import.md) for isolation and storage details.

## How independent work reaches completion

The import lead assigns one team per independent body of work and one writer per shared result.
A team lead divides substantial work into board tasks and launches workers in separate worktrees as capacity permits.
Teams share dependencies, results and blockers through the message board.
Start each task when its own prerequisites are ready.

| Event | What Studio does next |
| --- | --- |
| The owner selects a result. | Save the product, part, target, acceptance checks and exclusions. Show the selection in Deliverables. |
| A team submits work. | Integrate its local commits on the import branch. Reconcile the combined inventory with the selected scope and run the relevant checks. |
| A required import result is missing or broken. | Return the affected items to their team with the evidence. Preserve unrelated results. |
| The original product already has a defect. | Verify the source behavior independently and save a [recommendation](2026-12-18-existing-project-imports.md). Continue without changing production code or asking for a repair decision. |
| The software checks pass or only paired source comparisons remain. | Give an independent reviewer the agreed checks, owner decisions and saved evidence at the candidate revision. Include the tools needed to reproduce the result. |
| A reviewer discovers an omission. | Add the missing check within the agreed scope and reopen the affected tasks. Ask about a scope change only for genuinely new work. |
| Review finishes. | Save the verdict and wake the responsible lead. Release dependent work after a pass. Reject stale evidence if its inputs changed. |
| A client or service fails. | Preserve progress and resume on recovery. Stop repeated attempts with the same cause. Infrastructure interruptions consume no repair rounds. |
| The repair allowance runs out. | Pause that result. Offer one more repair round beside the composer with the defect and a link to details. Keep requirements unchanged. |

Store each decision with its effect against the run, product, part, target, action and relevant inputs.
Reviewers can read that record directly.
Reuse it across restarts and reject stale answers.
Save a verdict and its lead notification in one transaction.
Give assignments and notifications stable identifiers.
On recovery, reconcile missing receipts and redeliver pending events once per identifier.
A replacement lead inherits the work, elapsed time and attempts for each unresolved cause.
Polling, repeated errors and a busy browser do not count as progress.
When the progress deadline expires, stop the affected operation and report the last useful result.
Resume only after a relevant change or an explicit retry.

A team waiting for a tool result yields until Studio receives a result or detects a failure.
Show the active task, last progress and next dependency even when the lead is idle.
Only label a result **Waiting on you** when the owner has a specific action.
Keep that action visible after reconnecting.
See [how Studio checks saved mockups](2026-12-18-mockup-verification.md) for a worked example.

Before delivery, reconcile all selected outcomes with the integrated revision.
Resolve outstanding scope decisions before merging.
An explicit skip contributes no required checks.
A deferred target carries its missing prerequisite forward.
Verified existing product defects do not block delivery.
An import defect on an available target blocks delivery until repaired or the owner changes the scope.
Studio writes the portable setup and checks that a fresh checkout can restore it.

## What ready means

| Owner-facing status | Evidence |
| --- | --- |
| **Repository ready** | The owner can start projects with the saved guide and architecture overview while the other teams work. Basic setup allows work without the guide. |
| **Import merged · Checks deferred** | The available work passed verification. The saved setup lists outstanding targets and their requirements. |
| **Import complete** | All selected items passed, the setup can be restored and Git confirms delivery or no changes were needed. List skipped items separately. |
| **Runs on this machine** | Studio launched the selected revision with the intended environment and verified the agreed first action here. |

These statuses answer separate questions.
A skipped wizard can show **Repository ready · Basic setup**.
An imported application can show **Import complete · Dependencies needed on this Mac**.
A running application can show **Preview ready · Design import in progress**.
Changing machines invalidates local runtime claims.
A new commit triggers a comparison of relevant inputs before reusing evidence.

## What travels to another installation

Use the [shared import design](2026-12-18-existing-project-imports.md) for transfers between machines.
Keep a small versioned manifest with a summary, source revision, selected scope and references to repository-relative inventories.
Identify verified parts, skipped choices and outstanding targets separately.
Check that every saved reference resolves before publishing a partial result.
Store large screen, state, component, sample data and design indexes separately.
Validate their versions, paths and contents before reuse.
Resolve each reference inside the committed tree without following symbolic links.
Compare content digests even when names and counts match.
A missing or changed asset invalidates only the dependent results.
Show **Restored** for intact assets without matching verification evidence on this server.
Restoration alone never proves behavior or starts an agent.
A saved index can reconstruct assets. The receiving server independently checks their presence and freshness.
Keep credentials, installation permissions, execution paths, conversations and machine-specific results out of Git.
Preserve older valid setups and migrate explicitly on a subsequent save.
A legacy record can restore the assets it lists without claiming complete interaction coverage.

## How Studio delivers an import

Decision on 2026-12-18. Put all repository changes belonging to the import on `lgtm-studio-import`.
Studio commits automatically and pushes this branch when the repository has a configured remote.
Starting an import authorizes the merge of its verified scope once the work for this run finishes.
Deferred targets travel with the configuration and remain unverified.
For a skipped wizard, Studio asks who should merge the basic setup in repository chat.
The same rule applies in Personal and Connect.

The proposed handoff to another machine can happen before the merge.
Save the verified parts together on the import branch when the rest needs another client.
Keep a single writer for that branch.
Confirm the receiving client has the saved commit before resuming dependent work.
The sender can keep running independent work.
Reconcile any later results against the current inputs before delivery.

1. Integrate reviewed team changes into the import worktree. Compare the selected base with the recorded starting commit and recheck affected results if it moved.
2. For a basic setup, verify the configuration alone. For a full import, verify the agreed work, the combined files and the portable setup. Check the final diff against the import scope. Keep sign-ins, machine settings and local databases out of Git.
3. If a remote is configured, push the verified commit and confirm the remote branch points to that commit. For a fork, use the fork as the destination and target its own base branch.
4. For a full or targeted import, merge the verified commit through the normal repository process. Open or reuse a pull request where required. Wait for required checks and reviews. Surface genuine blockers without requesting another routine approval.
5. Confirm the result from Git before reporting a merge. Summarize completed work and deferred targets. A later targeted import starts from the current base.

### How the merge protects work in progress

For a remote repository, merge into the selected remote base without pulling the result into the owner's working folder.
Local edits do not delay that merge.
Before any push, check whether publishing the branch would include unrelated local commits.
If so, regenerate the import from the remote base and verify the result there first.
If a requested result depends on unpublished work, keep it local and explain what prevents delivery.

For a local-only repository, merge into the selected local base.
If that branch is checked out, update it through a normal merge only when the checkout is clean and no local files would be overwritten.
Otherwise, leave the verified result on the import branch and show **Verified locally · Merge pending** with the reason.
Resume the merge when the checkout is safe and the verified inputs still match.
Keep the worktree available until delivery is confirmed or the owner takes over.

### Who merges a skipped wizard's basic setup

Studio prepares the message directly from the verified commit, target branch, changed files and evidence.
Present one decision by the chat composer and link to the diff.

Example for a repository whose base branch is `dev`

> **Who should merge the basic setup into dev?**
>
> I pushed `lgtm-studio-import`. It adds only `.lgtm/studio.json`.
> You can start the full import later.
>
> **Merge for me** · **I’ll merge it** · **View changes** · **Later**

Generate this summary from the actual diff.
**Merge for me** authorizes Studio to use the repository's normal merge process for the reviewed commit.
On GitHub, open or reuse a pull request when required and follow the branch rules.
**I’ll merge it** leaves the merge to the owner and provides the branch comparison or existing pull request.
Studio leaves that basic setup commit for the owner to merge.
For a local-only repository, compare the local branches and offer the same choices without requiring a remote.
If a remote exists but a push fails, surface the delivery problem instead of assuming a local-only repository.
**View changes** leaves the decision open.
**Later** does not reopen the import or repeat the prompt on every launch.
Bind the decision to the repository, base and verified branch tip.
If the tip changes, invalidate the old approval and recheck the candidate.

### Delivery recovery for either path

At merge time require both the verified candidate and the expected base.
Use a conditional update or a provider check bound to both revisions.
If either moved, revalidate affected results before trying again.
Record the delivery identity before submission.
After a lost reply, check the provider merge record against both revisions and the destination.
This also covers a squash merge followed by branch deletion.
If confirmation is unavailable, leave delivery pending without submitting another merge.
Retire an owned branch only while its tip still matches the delivered candidate.
Preserve any later edits when another import needs the same branch name.

| Situation | Recovery |
| --- | --- |
| The import has no changes. | Record the checks and finish without an empty commit or a merge prompt. |
| A push succeeded but its acknowledgement was lost. | Compare the remote tip with the verified commit. Reuse the existing handoff and decision. |
| The branch already exists. | Resume only a recognized import with matching history. Preserve unrelated work and report a conflict instead of force-pushing. |
| The configured remote refuses the push. | Keep the local commit. Show **Verified locally · Push pending** and resume delivery when access returns. |
| Repository chat is closed. | Persist the result. Restore any pending basic setup decision without starting an agent. |
| Branch rules require additional checks. | Show the pull request and outstanding checks. Never bypass branch rules. |

## What appears in repository chat after delivery

Decision on 2026-12-18. Studio posts one completion message per full or targeted import.
Generate it from the saved results and Git confirmation without starting the repository agent.
Keep the message available when the owner returns on another client of the same server.
Replaying a delivery event updates the same message.
Basic setup keeps its separate merge choice.

Example for a web application with two deferred native checks

> **Import merged · Two checks need a Mac**
>
> - Architecture · 42 components mapped
> - Design · 38 screens and 112 states
> - Mockups · 38 interactive screens verified
> - Tests · 3 suites configured, none run
> - Git · Merged into `dev`
>
> The iPhone build and simulator launch are deferred.
> The most serious of 4 recommendations concerns a menu that hides actions on phones.
>
> **View report** · **Start project**

Use **Import complete** only when no selected checks remain outstanding.
Keep a pending push or merge visible as work in progress.
If Git confirms there were no changes, say so in the Git row.
Omit irrelevant rows and count each screen once across themes and layouts.
For a targeted import, show what this run added or refreshed.

**View report** opens the saved results for that run.
**Start project** opens the normal project creation flow.
Neither delivery nor viewing the report starts follow-up work.

| Report section | What the owner can inspect |
| --- | --- |
| Scope and discoveries | The selected products, targets, coverage, detected assets and explicit exclusions. |
| Verified results | The evidence for each deliverable, including the source revision, reviews and links to saved assets or test runs. |
| Skipped and deferred work | Separate owner choices from missing prerequisites. Show the reason and how to resume each deferred item. |
| Recommendations | Group existing problems by cause, order them by severity and link to the affected examples. |
| Delivery | The base branch, resulting commit, changed files and pull request when applicable. |
| Duration and resource usage | Elapsed time, time spent waiting and available measurements such as model tokens and storage used on each client. |

Measure elapsed time from the start of the run to confirmed delivery.
Overlapping team activity counts once toward elapsed time.
Label missing measurements as unavailable and partial totals as partial.
Keep the original report tied to its run when a later import finishes deferred work.

## Returning later

On a matching clone, offer newly possible work once without starting an agent.
Opening Studio, reconnecting or attaching a machine refreshes availability silently.
An explicit request starts only the named work and its missing prerequisites.
Join an active import where appropriate.
After a merge, use the current base and recheck affected inputs.
Reuse earlier evidence only while its inputs still match.

See the [repository guide, recovery rules and machine examples](2026-12-18-existing-project-imports.md).
The client with the checkout performs the check in all [four deployment modes](../modes.md).
In Personal mode the server and client pause together when that computer sleeps.
In single node remote mode the server retains the status when its client disconnects.
In both multi node modes other clients continue independent assignments.
Closing a viewing window leaves jobs on other machines running.

## How to verify the first release

Start with the [sample repositories](2026-12-18-import-examples.md).
Check add, restore, skip, resume and interrupted delivery independently of product type.
Then exercise the selected products' own checks.
Keep the results of these Studio tests separate from the owner's import requirements.
