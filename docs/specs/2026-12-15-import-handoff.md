# An import starts with a survey

> Replaced in part on 2026-12-20. The Repository agent no longer turns into an Import agent, and Start importing creates the import project directly. See [the import wizard plan](2026-12-20-import-wizard/plan.md). This document records the earlier design.

Decision on 2026-12-15. The first repository message is editable. The survey checks the selected checkout for saved settings and summarizes remaining work. A valid saved setup can be restored when the owner starts the agent. The repository settings page holds scan details and recovery actions. The command center and the message form have no import panel.

The agent reports its findings first. Its last action should be a single question carrying an ordered list of deliverables. Only the explicit project choice may start an import. The server binds the new project to the question. When the project and its lead arrive, the window that submitted the answer opens Define. Other windows stay where they were.

The owner and the lead refine the requirements in Define. Approval starts ordered import work without a planning phase. Since 2026-12-26, the saved Extras are that approval, as [the import workflow](2026-12-18-import-workflow.md) describes. Each requirement declares its scope as data, and the owner approves only a proposal or a part outside the choice. A lead may delegate a large deliverable such as screen reconstruction. The main checkout must remain clean during the survey. Architecture has its own agent and starts only from its tab.

## Why a report may follow a question

Studio's ask_owner tool returns a request identifier as soon as the server records the question. The harness decides whether to send more text. A tool result cannot force a final turn across harnesses. Holding the tool open indefinitely would tie the decision to a running process and its transport timeout. It could also prevent the turn from ending while the answer waits in the next message.

The tool description and the initial survey ask for a report before the question. Studio preserves the order in the transcript. An unanswered decision stays by the composer even if another message follows. The durable question and the server-side approval check own the decision. A return from the tool does not imply consent.

In Personal mode the local server owns the question and project. In Connect mode the remote server owns them. Closing a window must neither answer a question nor launch another project. Reopening an existing project must not force navigation away from the owner's current work.

## What continues after approval

The project gets its own worktree and a new harness session.
The server preserves the source conversation and copies the visible history into the project.
It passes a bounded excerpt to the lead and lets the lead request earlier messages.
The original session can finish a late turn without competing for the project checkout.
A custom answer can refine the proposal but cannot authorize a project.
Choosing “Not now” leaves the repository available.

Each approved requirement becomes an assignment.
The lead can start one assignment at a time.
An assignment lead can delegate work such as reconstructing a large set of design screens.
The owner can inspect the evidence before accepting changes on the import branch.
The workflow does not merge, publish, or build an architecture map.
