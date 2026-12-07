# Chats beside projects

This document designs conversations that start with an empty context.
The owner approved the split into chats and projects on 2026-12-06.
The choices in the last section still wait for the owner.

## The problem

An agent has one thread for its whole life.
A repository has one repository agent, so its thread grows without an end.
A project has a lead, and the lead's thread holds the whole piece of work.
A one-off question therefore lands in a thread that already holds several hundred thousand tokens of context.
The answer is slow, it costs the tokens of the whole context, and it pushes the work of that thread out of view.

## The two kinds of conversation

| | Chat | Project |
| --- | --- | --- |
| It is for | a question, a look, a small change | a piece of work |
| Its context | starts empty | starts empty and grows with the work |
| Its folder | a folder that already exists | its own branch and worktree |
| Its agents | one agent, no team | a lead, with workers when needed |
| Its end | the owner closes it, and it stays readable | it is merged or archived |

A chat is one agent session with its own thread.
A closed chat holds no running program and no context.
The owner can open a closed chat again; the harness then resumes that session.

## Where a chat can start

### A chat of a repository

The repository page offers "New chat".
The chat's agent works in the repository's own folder, on the branch that the folder has.
It has the repository role, so it can also do the set-up work that the repository agent does today.
The one endless thread of the repository agent goes away.
What that thread holds today becomes the first chat of the repository, so that no row is lost.

### A chat of a project

A project's page offers "New chat" beside the lead's thread.
This is the split thread for a question about the project.
The chat's agent starts with an empty context and gets a short brief as its first input: the project's goal, its current phase, the plan's tasks with their states, and the names of the workers.
It reads the project's checkout and the project's records through the same tools as a worker.
It does not get the lead's thread as context, because that would bring the whole context back.

A chat of a project changes no file of the project's checkout.
The lead and its workers own that checkout, and a second writer would break their work.
The chat's thread has the action "Send to the lead", which puts a message of the owner's choice into the lead's thread.
That is how an answer from a chat becomes an instruction for the project.

## A chat becomes a project

A chat of a repository has the action "Start a project from this chat".
The dialog for a new project opens with a goal that the chat's agent has written from the conversation.
The owner edits the goal and starts the project.
The project records which chat it came from, and the chat shows a link to the project.
The lead does not get the chat's thread as context; it gets the goal.

## What the screens show

- The sidebar lists a repository's open chats above its projects, the newest first.
- Closed chats are behind one row, "Earlier chats", on the repository page.
- A project's chats are listed on the project's page, not in the sidebar.
- A chat's thread is the same thread component as an agent's thread, with the same composer, requests and terminal.
- A chat's row shows its first message, shortened, as its title. The owner can rename it.

## What it means for the parts

- **The contract.** A chat is a new kind of project record or a new record of its own; the builder decides after reading the code. It names its repository, an optional parent project, its agent, its title and its state (open or closed).
- **The server.** It creates a chat with one agent, closes it by stopping the agent, and opens it again by resuming the agent. A chat of a project gets the brief as its opening input. A migration turns each repository agent's thread into the repository's first chat.
- **The client.** Nothing new for a chat of a repository: it is an agent in a folder. A chat of a project runs in the project's checkout with a read-only view, which the isolation already can give.
- **The website.** The actions and lists above.

## What stays as it is

A long thread of a lead is not solved by a chat.
It is solved by compaction, which works in both run modes since 2026-12-06, or by a fresh session of the same lead that reads the project's records.

## Choices that wait for the owner

1. **The permission level of a chat of a repository.** Recommended: it asks before every change, and the owner can raise it for one chat.
2. **A chat of a project is read-only.** Recommended: yes, with "Send to the lead" as the way to act.
3. **The model of a chat.** Recommended: the repository's default model, with the usual choice in the composer.
4. **How many chats run at once.** Recommended: a chat counts against the machine's agent limit only while its program runs; a chat that has been idle for a set time is closed by itself and opens again on the next message.
5. **The name on the screen.** Recommended: "Chat".
