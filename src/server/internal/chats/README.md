# How a conversation keeps its identity

The [chat design](../../../../docs/specs/2026-12-06-chats-and-projects-design.md) was updated on 2026-12-12.
The server applies the same scope rules in all four [deployment modes](../../../../docs/modes.md).
The website discovers these calls through `lgtm.v1.ChatService`.

## Starting a conversation

An overall chat takes an explicit machine, harness and managed sign-in.
It has no parent.
The agent runtime is responsible for the isolated scratch folder and the read-only session.
The opening text is guidance for the agent.
The isolation check belongs to the runtime.

A repository chat takes only a repository identifier.
The first opening saves a seed from up to eight recent owner and agent messages in the repository agent's thread.
The primary repository agent and its repository chats can save a lasting summary through `set_read_up`.
The server derives the repository from the caller and only accepts a running turn.
An owner can replace or clear the summary.
A cleared summary stays empty until another edit.
Each new repository chat receives the current summary.

A project chat takes only a project identifier.
Its brief uses the goal, phase, task states and worker names.
Long briefs preserve space for each section and list unfinished work first.
The brief does not read the lead's thread.

The scoped chats inherit the parent's machine and agent settings.
The initial message and its opening context must fit in 32,768 bytes together.
The owner message is stored separately from the opening context.
A rename changes only the title on the chat record.

## Reading and resuming a conversation

The list covers one scope and includes closed chats.
The website follows each agent for its thread and live status.
The website sends a message through `AgentService.SendMessage` on an open chat.
It uses `AgentService.ResumeAgent` with the next message on a closed chat.

The server checks for idle repository and project chats every 30 seconds.
After an idle hour, the runtime checks the current start and any pending work under the machine lock.
A waiting promotion keeps the chat available.
The overall chat has no automatic idle deadline.

## Approving a project

A repository chat can propose a goal through `propose_promotion`.
The owner can also start a proposal from the menu.
The pending request belongs to the source chat.
The owner answers its exact identifier and can supply a replacement goal.

The service locks the proposal before calling the project's promotion operation.
A failed operation rolls back the answer.
Denial clears the proposal and keeps the chat.
Success hides the source chat and returns the new project and lead identifiers.
A retry with the same request key returns the saved reply.
