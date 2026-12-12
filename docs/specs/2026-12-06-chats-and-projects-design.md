# Overall, repository and project chats

This document designs conversations that start with an empty context.
The owner approved the split into chats and projects on 2026-12-06.
The owner answered five choices on 2026-12-10, and this revision follows those answers.
The owner confirmed the read-up for every new chat on 2026-12-11.

## How the three scopes appear

On 2026-12-12, the owner added an overall chat and revised the navigation and titles.
These are design decisions for a future change.
The overall chat layout is provisional.

| Scope | Where the user opens it | What the conversation belongs to |
| --- | --- | --- |
| Overall | A floating circle at the bottom right opens a small chat. A clock with an arrow in the header opens earlier chats. | The conversation is about Studio itself. It has no repository or project. |
| Repository | New chat and the list of conversations sit under the repository agent. | Each session has its own context and receives the repository summary. |
| Project | The lead and regular chats appear within the project. Expandable teams show the agents running each stage. | A side conversation receives a short project brief and leaves the lead's conversation available for the work. |

Opening the overall chat from a repository page does not select that repository.
The tools, machine and information available to the overall chat remain open choices.
The folder and agent rules below cover repository and project chats only.

## What to call the work

Give every chat and project a short, meaningful, editable title.
Use the subject of the discussion or the intended outcome.
Use the same rule when the repository agent creates a project and when the owner creates one.
For example, a project about making tests run only for changed files might be called “Scoped test selection”.
Keep the complete goal separately.
Renaming a conversation should leave its history, agent role, account and project identity intact.
An automatic suggestion must preserve a title the owner chose.

The [current project naming function](../../src/server/internal/projects/create_project.go#L682) shortens the first sentence and applies a byte limit.
That can still produce a long title.
The [project settings service](../../src/server/internal/projects/project_settings.go#L367) already saves an edited name independently of the goal.
Reuse that ability for existing projects.
The [repository agent](../../src/server/internal/projects/agent_tools.go#L65) uses the same project creation path.

## What a tab action should do

[Draw Architecture](../../src/server/internal/maps/service.go#L299) currently sends the request to the repository agent or project lead.
The new scopes allow a dedicated conversation for the action.
The owner has not chosen a default destination.
Opening the tab should continue to display the existing diagram without starting a conversation.

## The problem

An agent has one thread for its whole life.
A repository has one repository agent, so its thread grows without an end.
A project has a lead, and the lead's thread holds the whole piece of work.
A one-off question therefore lands in a thread that already holds several hundred thousand tokens of context.
The answer is slow, it costs the tokens of the whole context, and it pushes the work of that thread out of view.

## How a repository chat differs from a project

| | Chat | Project |
| --- | --- | --- |
| It is for | a question, a look, a small change | a piece of work |
| Its context | starts empty, with a read-up | starts empty and grows with the work |
| Its folder | a folder that already exists | its own branch and worktree |
| Its agents | one agent, no team | a lead, with workers when needed |
| Its end | it closes when idle and opens again on a message | it is merged or archived |

A chat is one agent session with its own thread.
A closed repository or project chat holds no running program and no live context.
A message to a closed chat opens it again; the harness then resumes that session.

## A chat of a repository is a conversation with the repository agent

The owner decided on 2026-12-10 that the repository agent is the chat.
The repository page offers "New chat".
Each chat is a new session of the repository agent.
It works in the repository's own folder, on the branch that the folder has.
It has the repository role, the repository agent's tools and the repository agent's permission level.
Its job is small work: a question, a look, a small change, and the set-up work of the repository.

### The read-up

A new chat starts with an empty context, so it does not know what earlier chats learned.
The repository therefore keeps a read-up: a short text about the repository that every new chat gets as the first part of its opening input. The owner confirmed on 2026-12-11 that every new chat gets it, not only the first.
The read-up says what the repository is, how it is set up for LGTM Studio, and what earlier chats decided that a later chat must know.
The repository agent writes it and keeps it: a chat that changes the set-up or learns a lasting fact updates the read-up before it closes.
The owner can read and edit the read-up on the repository page.

The first read-up of a repository that already has a repository agent is written from that agent's existing thread.
That thread stays readable as it is.
It is not turned into a chat, and nothing in it is moved or deleted.

### A chat becomes a project

A chat can grow beyond small work.
The owner decided on 2026-12-10 that the conversion to a project happens on a question to the owner.
The repository agent has a tool that proposes the conversion with a goal that it has written from the conversation.
The owner sees the proposal as a request, edits the goal, and allows or denies it.
The owner can also start the conversion from the chat's menu.

After approval, replace the chat entry under the repository agent with the new project entry.
Opening that project shows the original conversation as the lead's thread.
A cancelled or failed conversion must leave a single recoverable conversation.
The worktree lead needs to demonstrate that the move preserves unrelated changes from the owner or another chat.

- The project gets its branch and worktree as every project does.
- Only the chat's own uncommitted changes move to the project's worktree. Leave other edits in the repository folder. If edits overlap and ownership is uncertain, pause the move and show the conflict.
- The chat's thread moves under the project and is the beginning of the lead's thread.
- The lead continues the same harness session in the new worktree when the harness can resume a session in another folder. When it cannot, the lead starts a fresh session with a hand-over that the chat's agent writes, and it can read the moved thread.

The builder finds out for each harness which of the two ways applies and says so in the result.

## A chat of a project

A project's page offers "New chat" beside the lead's thread.
It is the split thread for a question or a small change that should not interrupt the lead.

- **Context.** The chat starts empty and gets a brief as its opening input: the project's goal, its current phase, the plan's tasks with their states, and the names of the workers. It does not get the lead's thread.
- **Level and model.** The owner decided on 2026-12-10 that the chat has the lead's permission level and the lead's model.
- **Tools.** It has fewer tools than the lead. It reads the project's records and reads and changes files in the project's worktrees. It has no tool that plans a sprint, starts or stops a worker, assigns a task or moves the project to another phase.
- **Small changes.** It may make a small change in a worktree of the project, related to the project's work or not. Each change it makes is reported to the lead's thread as a short notice with the changed paths, so that the lead does not find files that changed without a cause.
- **Bigger work.** When the request is bigger than a small change, the chat does not do it. It offers one of two ways and the owner chooses: a new project, when the work is outside the project's scope, or a message to the lead that asks to add the work to the project's pipeline, when it is inside.

## Idle repository and project chats close by themselves

The owner decided on 2026-12-10 that this holds for both kinds of chat.
A chat counts against the machine's agent limit only while its program runs.
A repository or project chat closes after one idle hour. The idle policy for the overall chat is undecided.
It stays in its list and opens again on the next message, with its conversation.

## What the screens show

- The sidebar lists the open chats under the repository agent, newest first.
- Closed chats are behind one row, "Earlier chats", on the repository page.
- A project's chats are listed on the project's page, not in the sidebar.
- A chat's thread is the same thread component as an agent's thread, with the same composer, requests and terminal.
- A chat's row shows its editable title. A project contains expandable teams and separate entries for the lead and side chats.
- The repository page shows the read-up with an Edit action.

## What it means for the parts

- **The contract.** A chat records its scope, agent, title and state. An overall chat has no parent. A repository chat identifies its repository. A project chat identifies its project. The read-up is a text of the repository. A proposal to convert is a new kind of request.
- **The server.** It creates a chat with one agent, closes an idle chat by stopping the agent, and opens it again by resuming the agent. It supplies the repository summary or project brief only for the corresponding scope. It carries out a conversion: project, worktree, the move of uncommitted changes, the move of the thread.
- **The client.** A chat of a repository is an agent in a folder, as the repository agent is today. A chat of a project is an agent in the project's worktrees with the lead's level. The move of uncommitted changes into a new worktree is a new command.
- **The website.** The actions and lists above.

## The deployment modes

A chat behaves the same in the four deployment modes of [the modes page](../modes.md).
An overall chat has no checkout. A repository or project chat uses the client that holds its folder or worktree.
In the modes with several clients, a chat of a project runs on the machine of the lead's worktree.

## What stays as it is

A long thread of a lead is not solved by a chat.
It is solved by compaction, which works in both run modes since 2026-12-06, or by a fresh session of the same lead that reads the project's records.

## Changes inside a project still pass the gates

A chat of a project that changes a file changes the tree of the worktree.
A test run of the earlier tree no longer satisfies a gate, so the change is tested and reviewed like a builder's change.
The design of [scoped tests and gates that the server holds](2026-12-11-scoped-tests-and-held-gates-design.md) describes the gates.
