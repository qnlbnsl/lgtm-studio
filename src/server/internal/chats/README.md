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

A repository chat normally takes only a repository identifier.
An owner who chooses a writable workspace in Studio chat also supplies a machine and a managed account.
The server checks the repository agent's machine and effective permission level.
The choice cannot grant a higher permission level or redirect the checkout.
Super chat runs through the authenticated machine terminal service.
The native assistant keeps its session on that machine.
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

The scoped chats inherit the parent's machine and permissions.
They inherit its agent choices unless the owner picked a workspace account.
The initial message and its opening context must fit in 32,768 bytes together.
The owner message is stored separately from the opening context.
A rename changes only the title on the chat record.

## Reading and resuming a conversation

The list normally covers one scope and includes closed chats.
The floating history can also include repository chats in the global list.
Architecture and project chats keep their own lists.
The website follows each agent for its thread and live status.
The website sends a message through `AgentService.SendMessage` on an open chat.
It uses `AgentService.ResumeAgent` with the next message on a closed chat.

The server checks for idle repository and project chats every 30 seconds.
After an idle hour, the runtime checks the current start and any pending work under the machine lock.
A waiting promotion keeps the chat available.
The overall chat has no automatic idle deadline.

## The conversation of the Architecture page

On 2026-12-15 the owner decided that Architecture owns one dedicated agent and conversation for each repository.
The conversation is an overall chat whose record names the repository in `architecture_repository_id`.
The list of the overall chats leaves these conversations out.
A list of the overall scope that names the repository returns only the conversations of that repository.
The lists of the repository scope and of the project scope never return them.
Since 2026-12-26, other agents can describe shares of the map beside the dedicated agent.
Each of them has a conversation of its own, which no list shows.

The Architecture part starts a conversation through `chats.NewArchitectureConversations`, which needs no web session.
A start ends every earlier live conversation of the same repository, and the earlier ones stay readable as history.
The agent is an overall chat agent with the mark `architecture_chat`.
Its start carries the Architecture tool set, and a resume carries it again.
The tool route admits only agents with this mark to the Architecture tools, and admits them to no other tool.
A message of the Architecture part reaches the agent as a message of the owner does.
The conversation cannot become a project, because only a repository chat can.
The conversation has no automatic idle deadline.

A repository that is deleted takes its conversations along.
The sweep of every 30 seconds stops the agent of a repository that was deleted or removed.
The server applies these rules in all four deployment modes.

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

## Reviewing a GitHub pull request

On 2026-12-15 the owner chose an isolated review from the repository command center.
Personal and Connect use the same flow.
The server lists open pull requests using the account for the stored GitHub remote.
The owner opens Review to preview the changes before sending them to a reviewer.

The server makes a temporary sparse checkout in memory.
It checks both commits before and after fetching changes.
It takes complete patches from the first 100 files and verifies the Git object hash of each included source file.
It requests up to 12 changed blobs and limits the combined evidence to 28 kibibytes.
The preview reports how many files it includes.
It skips known sensitive paths and likely secrets.
The owner should check the preview for private material before sending.

The reviewer uses an isolated, read-only overall chat on a selected runner.
It receives the snapshot as text.
It has no GitHub connection or repository tools.
Studio saves the conversation with a label for the repository, pull number and exact pair of commits.
The widget shows reviews of that version.
Older reviews remain in the overall chat history.

The owner can edit a draft or use the latest reply.
A separate confirmation names the repository, pull number and commit.
The server reserves the request key and rechecks both commits before posting to GitHub.
A repeated key cannot send a second review.
After an uncertain network failure, check GitHub before trying again.
