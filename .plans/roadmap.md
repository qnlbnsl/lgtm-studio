---
kind: roadmap
updated: 2026-12-18
---

# Roadmap

LGTM Studio is meant to let anyone install it, and set up and steer teams of coding agents from a phone, with every agent's conversation available as a thread.

The owner decided on 2026-11-24 that the engine is rewritten from scratch in Go, as a server and a client.
The voice add-ons use the rewritten server and website.
The work that was planned for the old engine is not continued there. What the product still needs from it returns in the later waves of the rewrite.

## Now

| Kind | Name | Overview |
|---|---|---|
| epic | [lead-voice](epics/lead-voice/epic.md) | A lead can explain progress aloud, show the source message and pass work to an existing chat. The first build needs a listening test. |
| epic | go-rewrite | A Go server on PostgreSQL and a Go client on each machine replace the TypeScript engine. The website stays. The first four sprints are built: a machine joins a server and stays connected. The second wave, in seven sprints, makes the stack do work: a repository on a machine, then an agent, its conversation, its permissions and its survival of a restart. Its first sprint, a repository on a machine, is built. A machine whose saved history does not fit the server's now heals without a person. The sprint of the first agent is planned and in the build. |

## Later

| Kind | Name | Overview |
|---|---|---|
| other | Desktop and phone apps | Native apps on the same contract as the website. |
| other | A Visual Studio Code extension | Threads and approvals in a side panel of Cursor or Visual Studio Code, on the same contract. |

## Done

| Kind | Name | Overview |
|---|---|---|
| epic | lgtm-foundation | The TypeScript engine, its client API, the message board and the foundry roles. The rewrite replaces it, and it stays in `packages/` as a reference. |
