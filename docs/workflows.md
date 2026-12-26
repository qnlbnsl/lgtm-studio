# Agent profiles and workflows

An agent profile says what one agent is for: its purpose, its prompt, its Studio tools and its permissions.
A workflow names the agents of a project, gives each one a profile, and says what each may start, give work to, receive and approve.
Both are data with versions, since 2026-12-24.
Personal and self-hosted installations behave alike.

## Where a definition comes from

| Place | Who writes it | What it holds |
| --- | --- | --- |
| Shipped | A release of LGTM Studio | The [profiles](../src/server/internal/workflow/profiles.go) and the [workflows](../src/server/internal/workflow/shipped/) that every installation has |
| Global | The owner, on the Workflows page | Versions in the server's database |
| Repository | A commit in the repository | `.lgtm/agents/<id>/agent.yaml` with `prompt.md`, and `.lgtm/workflows/<id>.json` |

A repository's definition comes before a global one with the same identifier, and a global one comes before a shipped one.
A global definition is never written into a repository.
A repository has no version of the global chat's profile or of the starter chat's profile, because these chats belong to no repository, so Studio refuses such a save and names such a committed file as not valid.

## How a repository's definition becomes active

One rule holds for every change of a repository's definition, since 2026-12-24.
Studio keeps the change as a proposed version, a person commits its files, and the owner approves the version of that commit.
Until then the version before it stays active, for new runs, for waiting starts and for event triggers.
A run that is open keeps its versions in any case.
The rule covers a save in an editor, a copy, a new definition, a suggestion, its withdrawal and the return to an earlier version.
A global definition has no commit, so its save takes effect for later runs at once.

A save in an editor writes the files into the repository's main checkout and commits nothing.
The next save replaces the proposed version, and never the active one.
Every save names the version that it is based on, with its scope and its checksum.
That is the global or the shipped version while a repository has no version of its own.
A save is refused when that version is no longer the one to start from, for example because another tab saved a version.
A suggestion, its withdrawal and the unchanged return to an earlier version write no file by themselves.
The page of such a version has **Write files**, which puts its files into the main checkout.
An ordinary edit that removes or rewords the text that a suggestion added ends that suggestion.

Before a save or **Write files**, the page names each file that Studio will write and shows its edit.
The code that writes the files also computes this list.
Studio writes a file only when its content changes, and it creates a file that is missing.
A file without a change keeps the form that a person gave it, with its comments.
Studio replaces only a file whose exact bytes it knows from a commit that it read or from an own save.
A file with an edit by hand refuses the write when the version changes that file, and a file that somebody emptied counts as such an edit.

The request carries a checksum of every file of the definition as the page showed it, with the files that stay the same.
When one of them changed since then, Studio writes no file and saves no version, and the page shows the new list.
This check runs once, before the first write.
One server at a time uses a database, and it handles its saves one after the other.
Another program can still change a file between the check and the write of that file.
The runner therefore exchanges its new file with the old one in one step, and then looks at the file that came out.
It deletes that file only when it holds the expected bytes.
Otherwise the runner exchanges the two files back, and Studio saves no version.
Another edit can land between the two exchanges.
The runner then leaves that newest edit in a file beside the target, named after the target with the ending `.lgtm-save-` and a random part, and the page names it.
Studio never deletes such a file, also after a crash between the steps.
This promise covers edits that are saved under the file's own name.
A program that still has the old file open, or that writes into the runner's own temporary file, is outside of it.
A file system without such an exchange has a small gap: the runner compares the file directly before it replaces it, and an edit in between is lost.
A file that Studio wrote before a refused one stays written.
The page says which files were written, and the next save from a new list brings the files and the version together.
A rejected version leaves its files in the checkout, because Git is the place to undo them.

The server reads the `.lgtm` folder at the commit of the main checkout when the owner selects **Read files**, and at the commit that an import takes.
Each definition that differs from the active version becomes a proposed version of that commit, whatever branch the commit is on.
A file that is not committed is never proposed.
A file that is too large or not valid is named, and the others are still read.
A proposed version of an earlier commit ends when the newly read commit does not have it, for example after a branch switch or when a commit was rewritten without the change.
It is proposed again when a commit has it again, and so is a commit that returns to an older text.
A version that waits for its commit is still there after a reading that finds the active version.

The page of a proposed version shows the active version, the commit or that none has the version yet, and the difference.
It compares a first version of a repository with the global or the shipped version that the repository uses until then, so new permissions are visible.
An approval and a rejection name the proposed version, its commit, the checksum of its files, and the version that it replaces.
Each is refused when one of these changed since the page showed them, also when the new commit has the same meaning in other bytes.
The page then shows the new commit and the new comparison.
No decision is possible while the page has unsaved edits, and a decision never replaces text that somebody typed meanwhile.

A workflow and the profiles that it names are approved together when they changed in one commit.
The page names the other versions, and one approval puts all of them in force in one write.
An approval of a workflow looks at the files of its commit for every profile that the workflow names.
When one of these files is not the version in force, because it was rejected, still waits or is not valid, the workflow waits too.
The page names that profile and its state, and a later commit without a change of the profile does not lift this.
When the commit has no file for a profile, the workflow goes on with the version in force, and the page names that version.
A rejected first version opens in the editor as the start of a new proposal.

Every version with a cause keeps that cause, the version that it is based on and the profile before it.

## Which workflow a project uses

A project uses the workflow that the owner chose for it, or else the one that its repository chose, or else `build-loop`.
A project without a repository can use any workflow that needs none, such as `one-writer`.
The run of a project keeps the version of the workflow and of every profile with which it began.

## What decides an agent's authority

Every call of a Studio tool is checked against the agent's current place in its run.
The profile must hold the tool and its permission, and the workflow must allow the target.
The run must be open, and the agent's own attempt of its step must be the one that works now.
An agent whose step or run is over can only save its session report and its handoff.
The label of a profile grants nothing.
A grant that the owner restricts for an agent applies on top of the workflow, and can only take away.

The level that the owner chooses for a project is the most that an agent of its run gets.
Each agent works at the lower one of that level and the level that its profile permits.
An agent whose profile may not change files stays at the level "Read only", and the menu offers no higher one.
The later agents of the run, and the helpers of such an agent, can still get the owner's level.
A project at the level "Read only" is refused when one of its steps must change files.

An agent whose profile may not read the repository works in an empty folder of its own.
Its result reaches the later steps, and they start from the newest work in the project's own folder.
It can start helpers that read the repository, and each of them gets a checkout of the project's folder.
A workflow for a repository cannot begin with such an agent.

A revocation ends the authority of a version at once and stops the agents that work under it.
Their branches and checkouts stay.
Nobody can accept a result or a decision for a run whose workflow is revoked.
A stop that was already on its way to the machine without that decision may have removed a clean worktree first.

## How an agent gets help

On 2026-12-24, Studio restricted delegation to its own tools in all four [deployment modes](modes.md).
An agent with permission to use `start_worker` requests a worker through Studio.
The workflow decides which agents it can start.
Each worker gets its own assignment, model selection and permissions.
The server can then apply the limits below and keep communication on the board.

The runner applies the following rules when it opens or resumes a session.

| Harness | How the runner blocks built-in helpers |
| --- | --- |
| Claude Code 2.1.355 | The adapter and the interactive terminal deny `Agent`, its alias `Task`, `Workflow`, `TeamCreate` and `SendMessage`. The runner removes `context: fork` from the installed copy of a managed skill so that it runs in the current conversation. Three unusual spellings still pass, as [issue 2678](issues.md) describes. The saved skill stays unchanged. |
| Codex 0.172.0 | The adapter disables agents, both versions of the built-in delegation tools and dynamic delegation tools. |
| OpenCode 1.19.6 | The runner denies `task` and sets the maximum depth of nested agents to zero. |

Only Claude Code supports Studio's interactive terminal among these three harnesses.
The restrictions leave the assignment's shell permissions in place.
They cover built-in delegation within the managed session.
They cannot prevent arbitrary programs launched through an unrestricted shell from communicating.

The agent's thread records a **Built-in helper request** with its tool result.
A request alone does not prove a helper ran.
When the harness reports a child, the thread records **Built-in helper started**.
A **Built-in workflow started** record means Claude Code reported a workflow.
It may omit the individual helper starts.
The agent continues working.
This record gives the helper no Studio permissions or reservation.
A helper that the harness never reports can escape detection.

## Limits and waiting starts

A workflow can set the number of agents of a run and of each of its places.
Without a number, the server's defaults apply.
The machine has its own limit.
A start that finds no free place waits, shows its reason on the project's Status page, and begins by itself when a place is free.
The first start of a new project waits in the same way.
A start that waits for one machine does not hold back a start on another machine.
Archiving a project ends all of its waiting starts.
When a run ends, the server stops its idle agents, so their places are free.
The server also stops the idle agent of a finished step, and the idle helpers that worked for that step.
A helper that still works finishes its turn first.
Their branches and their checkouts stay until the run ends, with the files that Git ignores.
After the run, each kept checkout is given back when it has no uncommitted work.
A deleted project counts as ended, also when its run was still open.
An agent that the owner starts again after the end of its run stays until the owner stops it.
The lead of the project is stopped only when a start of the run could begin now and the full machine is the only thing that holds it back.
A decision of the owner, or a start that is no longer allowed, does not stop the lead.
An agent that waits for the owner's answer is not stopped.
It also stays while it has a message of the owner to answer.
The start that waits for its place shows that reason, and it goes on after the answer and the turn that follows it.
An agent that owes its [closing report](features.md#every-eligible-session-closes-with-a-report-or-a-reason) files it first.
After that turn the server checks again whether a start still needs the place.
A new agent then does the next step, also when the workflow gives both steps to the same place.
The lead of a workflow with phases is never stopped for a place.

## A step that its agent cannot do

A step names the actions that it needs.
The editor names each action that the agent's profile lacks, and the server checks again before it starts the agent.
Only that step is blocked.
The message names the step, the profile, the missing action, its target and who can change it.

## A step that begins again

The owner can begin a step again when it is blocked, or when its agent ended without a result.
A refused result also takes back every later step that was built on it, and their waiting decisions.
A result or a decision that belongs to an earlier attempt is refused.

## An agent that the server cannot start again

The server starts agents again after a restart of the machine, a crash, a new sign-in and a change of the run mode.
It checks the step of each agent again before that start.
An agent that is refused stays failed or stopped, and the reason is shown in its thread and at its step.
The other agents of the machine start as usual.
