---
kind: roadmap
updated: 2026-12-30
---

# Roadmap

LGTM Studio is meant to let anyone install it, and set up and steer teams of coding agents, with every agent's conversation available as a thread.

The owner decided on 2026-11-24 that the engine is rewritten from scratch in Go, as a server and a runner.
The voice add-ons use the rewritten server and website.
The work that was planned for the old engine is not continued there. What the product still needs from it returns in the later waves of the rewrite.

## Now

| Kind | Name | Overview |
|---|---|---|
| plan | [Incremental imports](plans/incremental-imports/plan.md) | Studio keeps independent component checks, redraws short text changes and reuses verified browser observations for unchanged states. |
| plan | [Saved preview checks and recovery](plans/import-script-reuse/plan.md) | Studio keeps checks for unused messages and can finish an interrupted setup save. |
| epic | [lead-voice](epics/lead-voice/epic.md) | A lead can explain progress aloud, show the source message and pass work to an existing chat. The first build needs a listening test. |
| epic | [go-rewrite](epics/go-rewrite/epic.md) | A Go server and a Go runner on each machine replace the TypeScript engine. All sprints of the epic and the two stages of the work after the move were built by 2026-12-03. Since 2026-12-23, the desktop app is the client and carries the interface, and the server serves no page. The work now makes agent profiles, workflows and limits complete. |

## Later

| Kind | Name | Overview |
|---|---|---|
| other | A phone app | A native app on the same contract as the desktop. |
| other | A Visual Studio Code extension | Threads and approvals in a side panel of Cursor or Visual Studio Code, on the same contract. |

## Done

| Kind | Name | Overview |
|---|---|---|
| epic | lgtm-foundation | The TypeScript engine, its client API, the message board and the foundry roles. The rewrite replaced it, and the project removed it on 2026-12-21. Its code is in Git history at `6581dded7`. |
