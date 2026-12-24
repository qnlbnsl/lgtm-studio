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

## How a repository's definition becomes active

The server reads the `.lgtm` folder at a commit when a repository is imported and when the owner selects **Read files**.
Each definition that differs from the approved version becomes a proposed version.
A proposed version does nothing until the owner approves it on the Workflows page, which shows the difference.
A file that is not committed is never proposed.

A save of a repository's definition on the Workflows page writes the files into its main checkout and commits nothing.
The owner's save is also the approval, so later runs use that version.
The save is refused when the files there differ from the version that the owner opened.

## Which workflow a project uses

A project uses the workflow that the owner chose for it, or else the one that its repository chose, or else `build-loop`.
A project without a repository can use any workflow that needs none, such as `one-writer`.
The run of a project keeps the version of the workflow and of every profile with which it began.

## What decides an agent's authority

Every call of a Studio tool is checked against the agent's current place in its run.
The profile must hold the tool and its permission, and the workflow must allow the target.
The label of a profile grants nothing.
A grant that the owner restricts for an agent applies on top of the workflow, and can only take away.

A revocation ends the authority of a version at once and stops the agents that work under it.
Their branches and checkouts stay.
A stop that was already on its way to the machine without that decision may have removed a clean worktree first.

## Limits and waiting starts

A workflow can set the number of agents of a run and of each of its places.
Without a number, the server's defaults apply.
The machine has its own limit.
A start that finds no free place waits, shows its reason on the project's Status page, and begins by itself when a place is free.

## A step that its agent cannot do

A step names the actions that it needs.
The editor names each action that the agent's profile lacks, and the server checks again before it starts the agent.
Only that step is blocked.
