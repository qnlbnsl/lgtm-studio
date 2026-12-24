# Running an agent in the Go rewrite: the sprints of wave 2, and the first four in detail

This document is a design.
It cuts the first unit of wave 2, running an agent, into seven sprints of slowly rising difficulty.
It designs sprints 4 to 7 in enough detail to build them: a repository on a machine, the first agent, resuming an interrupted day, and a lead with its own team of workers.
Each later sprint gets a section of its own in this document before it is built.
Sprints 4 to 9 are built (2026-12-01). Sprint 10 is designed below.

It follows the foundation design, `docs/specs/2026-11-25-go-rewrite-foundation-design.md`.
The rules of that document's section "Rules that every later part follows" are called rule 1 to rule 11 here.

This is the fourth draft.
The first three drafts were each reviewed twice on 2026-11-27, and every review asked for a revision.
The reviews are in `.plans/designs/running-an-agent/`.
The build loop allows three review rounds, so this draft holds the repairs of the third round and was not reviewed again.
The plan of each sprint is reviewed on its own, and the closing lists "For the plans" of both reviews of the third round go into those plans.
The sections of sprints 6 and 7 were added on 2026-11-30 and were not reviewed.

## What exists before this design

Waves 0 and 1 are built on the branch `sprint-0`.
A machine joins a server, the owner approves it, and the machine stays connected over one link.
The link carries five kinds of message, and none of them concerns an agent.
The contract for the website covers sign-in, machines, the map and previews.

The website is deployed in its sample mode.
It loads sample repositories, projects, agents and conversations into the browser, and a simulation in the browser plays the agents.
Only sign-in and machines come from the server.
The deployed website therefore shows sample projects that name machines the server does not have, and its "New project" dialog simulates a lead.

The owner talks to a project lead in a column that stands beside every view of the project.
A new project opens on the view "End result", with that column at its side.
The tab "Chat" exists only in the mode of the old engine, and this design does not use it.

## Decisions of the owner

| Date | Decision |
|---|---|
| 2026-11-02 | A security problem does not stop the build. It is recorded, and the owner reviews the list later. |
| 2026-11-25 | Version one drives every harness through the Agent Client Protocol (ACP) only. |
| 2026-11-25 | A message to a running agent steers its turn, whether the owner or another agent sent it. |
| 2026-11-25 | The owner signs in to a harness account once, and the server gives each client what it needs. |
| 2026-11-25 | One user on a machine is a convenience for now. Later the client runs as a user of its own, apart from the agents. |
| 2026-11-25 | The owner tells the server when a machine is gone for good. Its agents start again on another machine, each with a report of what happened before. |
| 2026-11-26 | The Go rewrite carries the five permission levels, with automatic review as the level of a new agent. See `docs/features.md`, "The automatic-review permission mode in the Go rewrite". |
| 2026-11-27 | Wave 2 is cut into several sprints, and each sprint adds a little difficulty to the one before. |
| 2026-11-27 | The first agent is shown on the website in the same sprint that builds it. |
| 2026-11-27 | An agent starts through the "New project" dialog as it is. The project lead runs in the folder of the repository itself, and the goal is its first message. |
| 2026-11-27 | A repository on a machine and the first agent are two sprints, not one. |
| 2026-11-27 | The owner approved this design, and the four visible changes of sprint 4 that its section lists. |
| 2026-11-27 | A machine whose saved event history is behind the server's shows the status "Out of sync" on the Machines page, with one line of reason in its opened row: "This machine's saved history is older than the server's." The page gives no instruction. The existing action "Remove machine" is the way out on the website. This is a fifth visible change of sprint 4. |
| 2026-11-27 | The owner approved the seventeen refusal sentences that the contract of sprint 4 fixes, as the text that the "Add repository" dialog shows when the server refuses a folder. Each states what happened and gives no instruction. The list is in the plan `go-s4-web-repositories`, in the table of website text. |
| 2026-11-28 | The owner approved the five visible changes of sprint 5 that its section "The website in sprint 5" lists. |
| 2026-11-28 | The server is the authority on a machine's saved history. The status "Out of sync" of the decision of 2026-11-27 above leaves the website. The design is `docs/specs/2026-11-28-server-authority-on-history-design.md`. |
| 2026-11-30 | The sprints are reordered by what is needed to build LGTM Studio from inside LGTM Studio. Sprint 6 resumes an interrupted day. Sprint 7 lets a lead run its own team of workers. Sprint 8 adds Codex. Sprint 9 adds a worktree for every worker and a notice of an agent lost in a client restart. Sprint 10 makes the Go stack the everyday service. Compaction, context usage and model changes leave sprint 6. |
| 2026-11-30 | The checks of a sprint are a few end-to-end checks for each visible outcome, and unit tests for new code. |
| 2026-11-30 | Work items are built straight from the design, without separate plans or plan reviews. Each builder writes the tests its item needs first, and one reviewer of the other vendor checks the result. |

## The sprints

| Sprint | What it adds | What the owner can see at its end |
|---|---|---|
| 4 | A repository on a machine. With a real server, the website shows real repositories and no sample project. Link revision 2. | The owner adds a repository on a machine from the website. |
| 5 | The first agent, on Claude Code. It starts through "New project", answers the goal, takes further messages while it is idle, and can be cancelled and stopped. A new repository by name. Link revision 3. | The lead's column shows a real agent that answers. |
| 6 | Resume an interrupted day. A message steers a running turn. "Resume" continues the saved conversation. Each tool call shows its kind and a preview, and long output opens in full. Older items load in pages. An end names its real reason. A failed start can be resumed once its account is ready. Link revision 4, shared with sprint 7. | The owner stops a lead in the middle of its work, presses "Resume", and the lead carries on in the same conversation. A message sent while the lead works changes what it does. |
| 7 | A lead runs its own team of workers. LGTM Studio's own tools let a lead start, message, read and stop a worker, with no harness approval. The lead hears when a worker finishes, stops or stalls. Role instructions reach each agent at its start, and files replace them. Link revision 4, shared with sprint 6. | A lead starts a builder and a reviewer. Both appear under the project with their own threads, and the lead reports their results after it heard that they finished. |
| 8 | Codex beside Claude Code. | An agent runs on Codex. |
| 9 | A worktree for every worker, and a notice of an agent lost in a client restart. | Two workers of one lead work in separate worktrees. An agent that a client restart ended is named to the owner and to its lead. |
| 10 | The Go stack becomes the everyday service. | The owner builds LGTM Studio from inside LGTM Studio on the Go server and client. |

The owner reordered sprints 6 to 10 on 2026-11-30, by what is needed to build LGTM Studio from inside LGTM Studio.
Sprints 6 and 7 are built side by side.
Compaction, context usage and a change of model and effort left sprint 6.
The earlier order of 2026-11-27 and 2026-11-29 is in the history of this file.
A sprint of penetration testing follows the move into LGTM Studio, once, before anything ships.

These come after sprint 10, each with a design of its own: a permission request that the owner answers on the website, and a change of the level of a living agent; compaction, context usage, and a change of model and effort; Cursor and Gemini; the sign-in that the server holds, unless the owner places it earlier; a conversation that survives a restart of the client without "Resume"; a clone for each project, a machine chosen by the server, and a machine that the owner declares gone; tasks and the build loop; memories; the secrets of tools; terminals; files and images attached to a message; the agent of a repository; following a repository by its remote; the views Files and Git; and the investigation agent.

## Rules that every sprint of this document follows

### Four identifiers keep late answers away from the wrong thing

| Identifier | Who makes it | What it is for |
|---|---|---|
| Run | The client, once at each start of its process. | Telling the agents of an older client process from those of the current one. |
| Start | The server. It is the identifier that the link gives the stored command `StartAgent`. | Tying the client's report of a start to the one start that the server asked for. |
| Turn | The server. It is the number of the thread item that began the turn. | Tying a cancellation, an end of turn and a result to the one turn they mean. |
| Operation | The server, when a call of the website first arrives with its request key. | Finding the same folder operation again after a lost reply. |

The server keeps all four in the database, as rule 7 demands.
A report or a result that names another start or another turn than the stored one changes nothing.
A report is applied only when the machine that sent it is the machine of the record.
Every report of an agent carries the run of the client process that produced it, also when a later process sends it from the buffer.

### Changes of the link's Go interface on the server

Sprint 4 gives the Link part four things. Each later rule of this document rests on them.

1. **Storing a command returns its identifier.**
2. **Every write that stores a command takes the lock of the machine first,** before it locks any other row. The Machines part does this today. Commands then get their numbers in the order in which they are committed, and the stream cannot pass one by.
3. **A part can register to be called** when one of its commands is settled, when a report of its kind is applied, when a stream of a machine is admitted, when the run of a machine changes, and when a machine is removed. Each call happens inside the database write that does the thing. This is the Go interface that rule 3 asks for.
4. **A result waits for the events before it.** The client writes on each result the number of the last event it had put into its buffer, and keeps that number in its receipt, so a repeated result carries the same number. The server settles the result only after it has applied all events up to that number.

A result that arrives early is stored with its command at once. From then on the command is not sent again and not swept, and it is settled in the write that applies the awaited event.
A receipt that revision 1 wrote counts as the number zero.
An `interrupted` result carries the number of the last event of the process that died.

Point 4 means that when a result is settled, every report that the client made before it is already applied.
The outcome tables below rest on that.

### What an outcome proves, and the clocks of the link

The link settles a stored command once.

| Outcome | What it proves |
|---|---|
| Done | The client did what the command's row below calls done. |
| Failed | The client refused the command. Each command's row says what is left behind. |
| Expired, unsupported | The client received the command and declined it. A client whose clock is far wrong can decline a command that it ran earlier, so this outcome alone never proves that nothing runs. |
| Interrupted | The client process died while it ran the command. What it did is unknown. |
| Timed out | The server got no result in time. What happened is unknown. |
| Removed | The owner removed the machine. |

Revisions 2 and 3 keep the clocks of revision 1.
The server offers a command until 23 hours after its expiry, so that the client can decline it.
The client keeps the receipt of a command until 24 hours after its expiry.
The server's sweep runs every hour, and settles a command without a result as timed out 24 hours after its expiry.

### Nothing is sent to a client process before its past is known

A client that starts may hold events of its previous process in its buffer on disk.

- When the client opens the link, it names its run and the number of the first event that this run will send.
- The server sends that stream no command until it has applied all events below that number. It checks this when it admits the stream and each time it applies an event. Commands that wait keep their place, and a stream that waits holds no shared send permit.
- When the check passes for a run that is new to the server, the server notes the run as the machine's current run, in one write. The parts that registered are called in that write.
- A command that the older process began and did not finish is answered with `interrupted` by the new process.

A lost connection without a restart keeps the run. The check passes at once, and nothing else happens.

### Every message of the link has a size budget

One message of the link is at most 64 kibibytes.
Every command and every event of this document is at most 48 kibibytes when encoded.
The server checks a command before it stores it. The client checks an event before it numbers it, so an event that is too large never blocks the buffer.

| Field | Limit | When the value is longer |
|---|---|---|
| A goal or a message | 32 kibibytes | The call of the website is refused. |
| A path that the owner typed | 4 kibibytes | The call of the website is refused. |
| A resolved path | 8 kibibytes | The client answers with the reason "path not usable". |
| The address of a remote | 2 kibibytes | The client leaves it out and marks it as left out. |
| The text in one `ThreadOutput` | 16 kibibytes | The runner sends the rest in the next event. |
| The title of a tool call | 512 bytes | The runner shortens it and ends it with an ellipsis. |
| A note | 1 kibibyte | The runner shortens it. |
| A label of a model, an effort or a mode | 128 bytes | The runner shortens it. |
| An identifier of a model, an effort or a mode | 128 bytes | The runner leaves the entry out. An identifier is never shortened. |
| The description of a harness as a whole | 32 kibibytes | The runner adds models in the harness's order, the default first, until the limit, and marks the list as cut. |

### What leaves a machine passes one filter

The owner decided on 2026-11-25 that the client and the harness run as one user for now.
An agent can therefore read the files of the client and of the harness, among them the client's key and the harness's sign-in.
This design does not prevent that. It keeps such a value from travelling to the server through the client.

- Every text that the client puts into its buffer or its log passes one filter first.
- The filter knows the client's key and the token of its connection, in every form in which the client holds them.
- The filter knows the values in the file in which Claude Code keeps its sign-in, where that is a file the client can read. It reads the file when an agent starts and when the file changes.
- The filter works on the stream, not on single pieces. It holds back the end of a text until it knows that no secret continues across the cut.
- **A text for display is masked:** the agent's text, the title of a tool call, a note and a label.
- **A value that is used as a key is never changed:** a path, an identifier, the name of a branch and the address of a remote. When the filter finds a secret in such a value, the client refuses the folder with the reason "path not usable", or leaves the entry out.
- A remote address loses any user name and password it carries, before it is compared or sent.
- The text of a failure never comes from the harness. The client sends a reason from a fixed list, and the server chooses the sentence.
- The standard error output of a harness stays on the machine.

On macOS, Claude Code keeps its sign-in in the keychain, where the client cannot read it without a question to the user.
The filter does not know that value. An agent that prints it sends it to the owner's own server.
This gap is issue 1670 in `docs/issues.md` and is on the owner's list of security work. It does not stop the build, by the decision of 2026-11-02.
Sprint 9 gives the filter the sign-ins that the server hands out. A later design gives it the secrets of tools, and answers the foundation design's question about the sandbox of Claude Code.

## Sprint 4: a repository on a machine

### Link revision 2

Revision 2 adds fields and messages, and changes no existing field.

- The first message of the client on `Open` gains the run and the number of the run's first event.
- `CommandResult` gains the number of the last buffered event.
- `Command.action` gains `LookAtFolder`, and `Event.report` gains `FolderSeen`, with new field numbers. Both messages are declared in a new file of the same package, `folders.proto`.
- The contract states that the server sends one acknowledgement for each event. The client hands over at most 32 events without one, and relies on it.
- Both declarations of the revision in `link.proto` become 2, and so do the two constants in the programs and the sentence in the contract's readme.
- The record of frozen revisions keeps its entry for revision 1 at its place and gains an entry for revision 2. The freeze of revision 2 is checked against the base of revision 1 during the review of the contract, and the base moves to revision 2 after that review.

A server of sprint 4 speaks revision 2 only.
It refuses a client of revision 1 on the existing call with the existing code `link_revision_mismatch`, and the owner installs the newer client with the installer of sprint 3.
The newer client keeps the buffer and the receipts that a client of revision 1 left on disk.

Rule 2 holds: the contract of a sprint, for the website and for the link, is written and reviewed before any code of that sprint.

### The parts

| Part | Folder | Contract file | What it owns |
|---|---|---|---|
| Projects, on the server | `src/server/internal/projects/` | `lgtm/v1/projects.proto` | Repositories, the folder of each repository on each machine, folder operations, and from sprint 5 projects. |
| Folders, on the client | `src/client/internal/folders/` | the link's `folders.proto` | Looking at a folder, and from sprint 5 making a repository. |

The Projects part keeps its database changes in its own folder of numbered changes.

### `ProjectService` in sprint 4

| Call | What it does |
|---|---|
| `WatchRepositories` | Sends every repository with its folders, then each change. It is served through the shared `watch` folder, as rule 5 demands. |
| `InspectFolder` | Takes a machine and a path. Returns what the client found there. It stores no repository. |
| `AddRepository` | Takes a machine, a path, and optionally a repository that is already known. It stores the folder when the client found a git repository there. |

`AddRepository` without a known repository stores a new repository, named after the folder.
`AddRepository` with a known repository attaches one more folder to it. This is the dialog's action "Add to a machine".
The folder may have another name than the repository. It must be the same repository:

- When the folder and the repository both have a remote, the two addresses must be equal in one normal form.
- When one of them has no remote, both must hold the same first commit.
- Any other folder is refused with a sentence that says so.

Adding a folder that is already stored for the same repository returns the stored row.
Adding it for another repository is refused with `already_exists`.

### A folder operation outlives the call that began it

Both calls that ask a machine carry a request key, and both work the same way.

1. In one short write under the lock of the machine, the server stores an operation and a command for the machine that expires after 20 seconds. The store's receipt for the request key holds only the identifier of the operation.
2. The call then waits for the operation to finish, for at most 25 seconds, outside any database write. It reads the operation from the database, so a restart of the server in between loses nothing.
3. The client answers with the event `FolderSeen`, which names the operation and the command. The server finishes the operation when it applies that event. For `AddRepository` it stores the repository and its folder in the same write, whether or not the call still waits. For `InspectFolder` it stores only the result.
4. A call that waited in vain returns `deadline_exceeded` with the sentence that the machine has not answered. A second call with the same request key finds the same operation, and waits for it or returns its result.

The report finishes an operation once. The outcome of the command changes only an operation that is still open.

| Outcome of the command | What an open operation becomes |
|---|---|
| Done, failed | Failed with the reason "no answer". The client reported nothing. |
| Expired, unsupported | Failed: the machine did not take the command. |
| Interrupted, timed out | Failed with the reason "unknown". Looking at a folder changes nothing on the machine, so nothing is left behind. |
| Removed | Failed with the reason "machine removed". |

An operation of a machine that stays away stays open until the machine returns and declines the command, or until the link's sweep settles the command.
A call for it returns `deadline_exceeded` each time. The command is never run late, because the client declines a command past its expiry.

### What the client does with a folder

`LookAtFolder` accepts an absolute path, or a path that begins with `~` for the home folder.
The client resolves the path to the top folder of the git repository, with every link in the path followed.
It answers with these facts, or with one reason: not a folder, not a git repository, not readable, or path not usable.

| Fact | Meaning |
|---|---|
| Resolved path | The top folder of the repository, without links. |
| Name | The last part of the resolved path. |
| Main branch | The branch that the remote calls its head, when the folder knows it. Else the branch that is checked out. Else `main`. |
| Checked-out branch | The branch that is checked out, or none when the checkout is detached. |
| Remote | The address of the remote `origin`, without a user name or a password. |
| First commit | The identifier of the repository's first commit, or none. |
| Clean | Whether the working tree has no uncommitted change. |

The server stores the resolved path. One machine cannot hold the same resolved path twice, so two spellings of one folder give one row.

### What the removal of a machine does

The owner can remove a machine today. From sprint 4 a removal has more to end.
The Projects part is called in the write of the removal, and names what changed, so that open pages follow.

- The folders of the machine are removed from their repositories.
- Every open folder operation of the machine is failed with the reason "machine removed".
- A repository that is left without a folder and without a project is removed.

### The website in sprint 4

**With a real server that has `ProjectService`, the website shows no sample record below a machine.**
`GetServer` already tells the website whether the server holds only sample data. It gains a list of the services that the server has.
The revision of the contract stays as it is, because the website accepts only its own revision, and the sample and mock servers must keep working with the same build.
With a real server that lists `ProjectService`, the website loads no sample repository, project, agent, thread, task, team or request, and its simulation does not run.
With the in-page sample server, with the mock server, and with a real server of an older build, the website stays as it is. The sample therefore remains the reference for the design of the screens.

- The tree of repositories follows `WatchRepositories`, in the way the Machines page follows `WatchClients`. The website waits for both before it shows the workspace.
- "Add repository" calls `InspectFolder` while the owner types, and fills its rows "Base branch", "Remote" and "Status" from the answer. It uses an answer only when the machine and the path in the dialog are still the ones that were asked.
- Its button calls `AddRepository`, and returns to the dialog that opened it with the stored repository selected and the goal kept.
- Both dialogs start on the machine that opened them, or on the first machine that is online. They no longer name a sample machine.
- Each call carries a request key that the website keeps for every retry of the same intent.
- A sign-out, an expired session and a change of server end every watch of this sprint and clear its records, as they clear the machines.

Four things on these screens change what the owner sees. The owner approved them on 2026-11-27.

1. "Add repository" says today, for every folder, that the working tree is clean. With real data, a repository with uncommitted changes needs a second sentence.
2. "New project" cannot start an agent before sprint 5. In sprint 4 its button is on without a lead choice, and answers that projects are not connected to this server yet, in the way the views Files and Terminal already answer in the mode of the old engine.
3. The sidebar plus menu offers "Create a new repository" and "Import an existing repository". All imports use the same wizard.
4. A server without a machine has no machine to choose. Both dialogs then show an empty choice, and their buttons are off.

### How sprint 4 is proven done

Tests of the server run against a real PostgreSQL, and tests of the link use the real client against the real server in one process, as rule 10 demands.

| Check | What is observed |
|---|---|
| R1 | `InspectFolder` on a repository with uncommitted changes, a checked-out branch that is not the main branch, and a remote. The answer holds all of them, through the real link. No repository row and no folder row exist afterwards. |
| R2 | `AddRepository` stores the repository and its folder under the chosen machine, and the stored path is the resolved one, not the typed one. A folder that is no git repository stores nothing and returns the reason. |
| R3 | A link and a subfolder that resolve to one checkout are added at the same moment. One folder row exists, and both calls return it. |
| R4 | `AddRepository` with a known repository attaches a folder of another name on a second machine. A folder with another remote and the same first commit is refused, and nothing is stored. |
| R5 | The server restarts while a call waits. The same request key returns the result, and the client looked at the folder once. |
| R6 | The client dies after it buffered `FolderSeen` and before it finished its receipt. After its restart the operation is a success, and stays one after the `interrupted` result. |
| R7 | The machine disconnects before it takes the command. The call returns `deadline_exceeded` after 25 seconds. The machine reconnects after the expiry and declines the command, and the operation is failed. The client never looked at the folder. |
| R8 | Two calls for one machine store their commands at the same moment, one of them slower to commit. Both commands reach the client. |
| R9 | A client restarts with events of its old process in its buffer, while a command waits. The server applies the old events first, and then sends the command on the same stream. The same holds when no old event is left. |
| R10 | A result arrives before the event it waits for, and the server restarts. The command is not sent again, and it is settled once when the event is applied. |
| R11 | A client of revision 1 is refused with `link_revision_mismatch`. A client of revision 2 starts on a buffer and receipts that revision 1 wrote: the server applies the buffered event once, and a command that revision 1 completed is answered from its receipt and not run again. |
| R12 | The owner removes a machine. An open page loses its folders, a repository without another folder is gone, and an open operation is failed. |
| R13 | One build of the website opens the in-page sample, the mock server and the real server. Only with the real server are the sample projects absent. |
| R14 | On the deployed stack, with a real machine, the owner opens "Add repository" from the sidebar and from the Machines page, reads the three rows, adds the repository, and sees it in the tree after a reload. |

## Sprint 5: the first agent

### What the owner does and sees

The owner opens "New project", writes a goal, picks a machine and a repository, and picks Claude Code.
The website opens the new project on "End result", with the lead's column at its side.
The column shows the goal, then the answer as it is written, then the lead as idle.
The owner sends another message, and the lead answers again.
The owner can cancel a running answer and can stop the lead.
After a reload of the page, the column is as it was.

The view "End result" shows the goal and "Not written", because a lead of sprint 5 cannot write an end result yet.

### Link revision 3

Revision 3 adds the commands and events of the tables below to the two envelopes, with new field numbers, and their messages in a new file `agents.proto`. It adds `MakeRepository` and `RepositoryMade` to `folders.proto`.
It follows the steps of revision 2. A server of sprint 5 speaks revision 3 only.

### The parts

| Part | Folder | Contract file | What it owns |
|---|---|---|---|
| Projects, on the server | as in sprint 4 | `lgtm/v1/projects.proto` | It gains projects, and the reservation of a folder. |
| Agents, on the server | `src/server/internal/agents/` | `lgtm/v1/agents.proto` | Agents, their states, the items of their threads, and what each harness offers on each machine. |
| Runner, on the client | `src/client/internal/runner/` | the link's `agents.proto` | The harness processes, their ACP sessions, and the translation of their output. |

```text
Website                      Server                          Client                Harness
  CreateProject  ───────────▶ projects ─▶ agents
                               stores project, agent, goal
                               stores command StartAgent ───▶ runner ── starts ──▶ Claude Code
  WatchThread    ◀─────────── agents ◀── events ◀──────────── runner ◀── ACP ──── output
  SendMessage    ───────────▶ agents: stores item, command Prompt ─▶ runner ─────▶ prompt
```

### The contract for the website in sprint 5

`GetServer` lists `AgentService` beside `ProjectService`. `ProjectService` gains three calls.

| Call | What it does |
|---|---|
| `WatchProjects` | Sends every project, then each change. |
| `CreateRepository` | Takes a machine, a name and an optional setup. The runner checks or creates the folder. A completed creation returns the repository and its folder. It is a folder operation, as in sprint 4. |
| `CreateProject` | Takes a goal, a machine, a repository, and the lead's harness, model, effort and permission level. It stores the project and its lead, starts the lead, and returns both identifiers. |

`AgentService`, in `agents.proto`:

| Call | What it does |
|---|---|
| `WatchAgents` | Sends every agent, then each change. |
| `WatchThread` | Takes an agent. Sends the newest items of its thread, then each new or changed item. |
| `WatchHarnessChoices` | Sends, for each machine and harness, what the harness offers there, then each change. |
| `SendMessage` | Takes an agent and a text. It stores the message as an item of the thread and sends it to the agent. |
| `CancelReply` | Takes an agent and a turn. It cancels that turn. |
| `StopAgent` | Takes an agent. It ends the harness process. |

Every `Watch` call is served through the shared `watch` folder. Every call that changes something carries a request key and uses the store's receipt, so a repeated call returns the first reply.

`CreateProject` is one write under the lock of the machine.
It stores the project and the reservation of the folder, calls the Agents part's Go interface to store the lead and the first item, stores the command `StartAgent`, and gives its identifier to the Agents part as the start.
Either all of it is stored or none. The reply holds the identifiers of the project and of the lead, so a repeated call returns the same two.

`CreateProject` refuses a machine that already has as many agents as its limit. An agent counts until it is final and its folder is free. The Machines page shows the same count.

The server gives a project its name, from the first words of the goal.
A project of sprint 5 is in the stage "Define". Its folder is the folder of the repository, and its branch is the branch that the client found checked out when it started the lead.

`WatchThread` first sends at most the newest 500 items and at most 2 mebibytes of text, and says whether older items exist. Sprint 6 adds pages for them.

### A folder holds one lead until the client confirms that the lead is gone

A lead of sprint 5 works in the main checkout. Two leads in one folder would write the same files.

`CreateProject` reserves the resolved folder for its lead, and refuses a folder that is reserved.
The reservation ends in two cases only:

- The client's report `AgentEnded` or `AgentStartFailed` for that lead is applied. The client sends either only when no process of the lead is left, and after it has noted on disk that it refuses any later start of that lead.
- The owner removes the machine, and its folders with it.

No outcome of a command and no clock ends a reservation.
Whenever the server fails a lead without one of the two reports, it asks the client to stop the lead, and repeats the request until the client confirms.
A lead that is shown as failed can therefore still hold its folder. The state of the lead says what the owner sees. The reservation says what may run.
A folder on a machine that never returns stays reserved until the owner removes the machine.

A report that ends a reservation is sent only after the client has seen the process group gone and has durably refused later use of that start.
This holds for a failed start, for an ended lead and for a confirmed stop.
The runner starts a lead in the exact folder that was reserved, and it refuses a start while a process it manages still owns the same folder on disk.

### The client reports the starts it holds after every connect

Settled on 2026-11-28, in the review of the contract plan of sprint 5.
The rule follows from the history design: a server whose database is older than the machine must learn what the machine still runs.

- After the retained events are replayed on each usable approved Welcome, the client sends one fresh report of the starts it holds, beside Facts and HarnessesFound. A stream that waits for approval sends it on approval. Each entry names the agent, the start, the producing run and whether the process group lives.
- The server stores and offers no start for the machine before it has applied the report of the current stream.
- The server stops a held start that it does not know. The folder stays unavailable until the client confirms the cleanup, also when the server lost the reservation.
- When the server holds a living lead whose start is absent from the report, it fails the lead and ends its active turn with a note. The reservation ends only by the client's confirmation or by removal of the machine.
- A result that the server already recorded keeps its outcome. A finished prompt or cancellation never proves that the turn has ended.

### What a failed command of sprint 5 shows after a restore

The history design fails a command that was handed to an older state of the client and has no result.
The list of failed commands on a machine keeps its two kinds, the harness scan and the restart, and the bell shows only those.
A failed command of sprint 5 shows where it happened, from records the website already watches.

| Command | What the owner sees |
|---|---|
| Start a lead | The reason on the project's lead. A new project can be created once the folder is free. |
| Send a message | A note beside the sent message that its outcome is unknown. |
| Cancel a reply | A note on that reply. "Stop this reply" stays available while the reply is active. |
| Stop a lead | The lead stays "Stopping" while the server keeps trying. |
| Make a repository | The dialog keeps the entered name and says that the outcome is unknown. |

This placement was proposed to the owner on 2026-11-28 and is built as proposed. It waits for the owner's answer.

### An agent, as the website receives it

| Field | Meaning |
|---|---|
| Identifier, project, machine, role, name | The role of sprint 5 is always project lead. |
| Harness, model, effort | What the session reported. Before the session reports, what the owner chose, or nothing for the harness's default. |
| Permission level | One of the five levels. |
| State | `starting`, `working`, `idle`, `stopped` or `failed`. |
| Active turn | The turn that runs, if one runs. |
| Stopping | Whether the owner asked to stop the agent and the client has not confirmed it. |
| Failure | A reason from a fixed list, and whether the agent failed before or after its start. |
| Thread revision | The revision of the agent's thread at the last change of its state. |
| Started at, last output at | Times of the server. |

The fixed reasons are: adapter missing, signed out, choice refused, start timed out, start not delivered, start interrupted, folder missing, folder changed, process ended, cancel ignored, client restarted, machine did not answer, machine removed, and other.

### An item of a thread

| Kind | What it holds |
|---|---|
| `user` | A message of the owner. |
| `agent` | Text that the agent wrote. It grows while the agent writes. |
| `tools` | One tool call: its title and its status. Sprint 6 adds its details. |
| `note` | One sentence with a fixed kind, such as a cancelled reply, a refused request, no usage left, or a stopped agent. A refused request also holds what the agent asked for, as masked text. |

Each item has a number that rises within its thread, the turn it belongs to, and the time it began.
The server gives the number. An item of the runner gets its number when the server applies the first event that names it.
Each way a turn can end, other than finishing, leaves a note, so the reason stays in the thread.

Each thread has a revision that rises with every change of one of its items, and every change that `WatchThread` sends carries it.
The lead's column shows a change of the lead's state only after its watch of the thread has reached the revision that the agent carries.
The column therefore never shows the lead as idle before the end of its answer.

### The states of an agent

| From | What happens | To |
|---|---|---|
| none | `CreateProject` stores the agent and the command `StartAgent`. | `starting` |
| `starting` | The event `AgentStarted` of this start is applied. | `working`, with turn 1 active, in the run that the event names |
| `starting` | The event `AgentStartFailed` of this start is applied. | `failed`. The folder is free. |
| `starting` | The command `StartAgent` is settled with another outcome than done. | `failed`, and a stop is asked |
| `starting` | Eight minutes pass since the project was created. | `failed`, with the reason "start timed out", and a stop is asked |
| `working` | The event `TurnEnded` of the active turn is applied. | `idle` |
| `idle` | `SendMessage` stores the item and the command `Prompt`. | `working`, with that turn active |
| `working` | The command `Prompt` of the active turn is settled as failed, expired or unsupported. | `idle`, with a note that the message did not reach the agent |
| `working` | The command `Prompt` of the active turn is settled as timed out. | `failed`, with the reason "machine did not answer", and a stop is asked |
| `starting`, `working`, `idle` | The event `AgentEnded` is applied. | `stopped` when the owner asked for the stop, else `failed`. The folder is free. |
| `working`, `idle` | The run of the machine changes, and the agent belongs to an older run. | `failed`, with the reason "client restarted", and a stop is asked |
| any but `stopped` | The owner removes the machine. | `failed`, with the reason "machine removed" |

`stopped` and `failed` are final in sprint 5. No report and no outcome moves an agent out of them.
A report `AgentEnded` for a final agent only frees its folder and ends the repeated stop.
Output for a final agent is still stored, because it was written before the end.

The server changes the state in the same write that stores the command, applies the report, or settles the command.
A sweep of the Agents part runs every 30 seconds, and reads the agents from the database each time. It applies the rule of eight minutes, and it repeats stops.
A machine that goes offline does not change the state of its agents. The website already shows that the machine is offline.

A `starting` agent belongs to no run, and a change of run does not touch it. The outcome of its start decides:

- The old process never received the command. The new process starts the lead.
- The old process began the start and died. The new process answers `interrupted`, the lead is failed, and the stop that follows confirms that nothing runs.
- The old process finished the start. Its buffered `AgentStarted` names the old run, so the lead is `working` in the old run when the run changes, and is failed with the others.

`SendMessage` is refused while a turn runs, while the agent starts, while it is stopping, when the agent is final, and while the machine is not connected.
`CancelReply` is refused while the machine is not connected.
`StopAgent` is accepted at any time before the agent is final, also while the machine is away.

### Commands of sprint 5 and what each outcome does

Every command goes through the link's stored commands, as rule 6 demands.

**`StartAgent`** carries the agent, the harness, the folder and its first commit, the permission level, the model, the effort, and the goal. It expires after 5 minutes.

| Outcome | What the server does |
|---|---|
| Done | Nothing. `AgentStarted` was applied before. |
| Failed | Nothing when `AgentStartFailed` was applied before. Else the agent is failed with the reason "other", and a stop is asked. |
| Expired, unsupported | The agent is failed with "start not delivered", and a stop is asked. |
| Interrupted | The agent is failed with "start interrupted", and a stop is asked. |
| Timed out | The agent was failed by the rule of eight minutes. The stop is still asked. |

`StartAgent` carries the goal, so that the start and the first turn cannot arrive in the wrong order.
The reply of ACP to a prompt arrives when the turn ends. The start therefore ends when the goal is written to the harness, and the end of the turn is an event of its own.

**`Prompt`** carries the agent, the turn, and the text. It expires after 2 minutes. The server sends it only to an idle agent, so one agent never has two prompts on the way.

| Outcome | What the server does |
|---|---|
| Done | Nothing. The text is written to the harness, and the end of the turn is an event. |
| Failed, expired, unsupported | The agent is `idle` again, with a note. |
| Interrupted | Nothing. The run has changed by then, and the agent is failed. |
| Timed out | The agent is failed with "machine did not answer", and a stop is asked. |

A write to the harness that fails half way leaves the session unusable. The runner then ends the process and reports `AgentEnded`, and answers the command as done.

**`CancelTurn`** carries the agent and the turn. It expires after 2 minutes.

| Outcome | What the server does |
|---|---|
| Done | Nothing. The harness was told to cancel that turn, or the runner withheld a prompt of that turn that it had not yet written, or that turn had ended. The end of the turn is an event. |
| Failed, expired, unsupported, timed out | The thread gets a note that the cancellation did not reach the agent. The turn stays active. |
| Interrupted | Nothing. The run has changed by then. |

**`StopAgent`** carries the agent. It expires after 2 minutes.

| Outcome | What the server does |
|---|---|
| Done | Nothing. `AgentEnded` was applied before. |
| Any other | Nothing. The stop is still asked, and is sent again. |

A stop that is asked stays asked until `AgentEnded` is applied or the machine is removed.
While it is asked and the machine is connected, the server keeps one command `StopAgent` on the way for that agent.
It stores one when the stop is asked, when a stream of the machine is admitted, and from the sweep when the last one was settled without the confirmation.

**`DescribeHarness`** carries a harness. It expires after 5 minutes. Done means that the event `HarnessDescribed` is in the buffer. Any other outcome leaves the stored description as it was.

**`MakeRepository`** carries a name of letters, digits, dots, dashes and underscores, which is not `.` and not `..`. It expires after 20 seconds.
The runner uses the selected parent, the configured workspace or the repository root on that machine.
It initializes Git with the main branch `main`.
It refuses an existing entry unless it can verify that the same creation already produced it.
Its operation follows the table of sprint 4, with one difference: after `interrupted` or `timed out` the folder may exist.
The call then says that the outcome is unknown, and "New project" keeps its fields. The owner adds the folder with the dialog's existing action "Add to", if it is there.
A report `RepositoryMade` that arrives later still completes the operation.

### How the plus menu creates a repository

The decision of 2026-12-21 separates repository creation from starting a project.
In Personal, the local runner can supply the default location.
In Connect, the machine selection identifies the runner that owns the folder.
In both modes, the browser keeps the draft in the current tab when the machine goes offline.
The destination check resolves the parent on that machine.
The runner publishes the new directory with a rename that refuses to replace another entry.

The decision of 2026-12-24 keeps a clean start empty until the first work project starts.
The runner then creates one empty commit on the unborn branch.
The project form, an accepted chat proposal, a repository agent and a workflow share this step.
The runner checks the folder and creates the commit under one lock, so concurrent starts share the commit.
An import requires an existing commit.
If a commit already exists, the runner uses it.
If there are files and no commit, the owner must commit or move the files before starting the project.
A boilerplate start allows a discussion with the Studio agent.
The conversation includes the name, goal, chosen starter and list of paths.
The agent can propose a complete set of files through a tool.
The preview shows additions, changes and removals.
Accepting the proposal updates only the draft.
The owner reviews the starter files and the ignore rules before the runner writes them.
The runner writes those files before it initializes Git.
It records them together in one local commit.
Neither choice needs a hosting account or an add-on.

The owner can also select a GitHub account, an owner and a visibility.
The first approval creates an empty remote and links it as `origin`.
A separate publication approval lets the runner push that same commit.
The description on GitHub includes the creation identifier so a lost response can be reconciled.
The server clears its temporary description after it stores the numeric identifier.
A different remote with the requested name stops the operation.
A failed push leaves the local repository registered.
The owner can retry the push or keep the local repository.
The runner verifies the original folder receipt before retrying publication.
It rebuilds the reviewed commit in a private directory, so later edits stay local.
A failed retry leaves the saved result available.

Canceling stops the browser request and checks the original operation.
Work already dispatched can finish.
The status shows the confirmed folder, remote, publication and Studio record.
A retry uses the same request key and checks the local directory and the remote before continuing.
A completed request returns the saved record.
A refusal leaves the setup editable.
An empty status after an outage restores the fields and reviewed files.
The setup names any remote that was created before a local refusal.
An edited draft uses a new request key.
A new operation can take the remote identifier only if the earlier operation has no folder or saved repository.
The server transfers the identifier in the same transaction that starts the new operation.

### How the runner keeps order for one agent

The runner handles the commands of one agent in the order in which they arrive, with one exception.
A stop or a cancellation is acted on at once, also while a start or a prompt of that agent is still in progress.

- A stop that arrives while a start still runs ends the start, and no process is left.
- A cancellation of a turn whose prompt is not yet written withholds the prompt, and the turn ends as cancelled.
- A client that gets `StopAgent` for an agent it does not run notes the agent on disk, refuses a later `StartAgent` for it, and reports `AgentEnded`.
- Before a start, the runner looks at the folder again. A folder that is gone fails the start with "folder missing". A folder whose first commit differs fails it with "folder changed".
- After a cancellation is sent to the harness, the runner waits 10 seconds for the turn to end. If it does not end, the runner ends the process, and the agent is `failed` with the reason "cancel ignored".

All reports of one agent leave through one ordered sender.
The runner holds every report of the first turn until `AgentStarted` has its number in the buffer.
It sends everything it holds for a turn before it reports the end of that turn, and everything it holds for an agent before it reports the end of that agent.
It puts a report into the buffer before it answers the command that the report belongs to.

### Events of sprint 5

| Event | What it carries |
|---|---|
| `RepositoryMade` | The operation, the command, and the facts of the new folder, or a reason. |
| `HarnessDescribed` | The command it answers, the harness, and either a reason from a fixed list, or the adapter's version, whether the harness is signed in, the modes, the efforts of the harness's default model, and the models, each with its efforts. Each entry has an identifier and a label. |
| `AgentStarted` | The start, the agent, the run, the session's identifier, the branch that is checked out, and the model, effort and mode that the session reports. |
| `AgentStartFailed` | The start, the agent, and a reason from the fixed list. |
| `ThreadOutput` | The agent, the turn, the item, its kind, and one of three: the position where new text begins and the new text; the title, the revision and the status of a tool call; or the kind and the subject of a note. |
| `TurnEnded` | The agent, the turn, and how it ended: finished, cancelled, refused, no usage left, signed out, or failed. |
| `AgentEnded` | The agent, and a reason from the fixed list. |

Events are numbered and acknowledged by the link of wave 1, so each is applied once and in order.
The server stores a description of a harness only when it answers the newest `DescribeHarness` for that machine and harness. A description with a reason replaces an older usable one.
The Agents part and the Projects part register for the reports of their kinds. A test of each sprint proves that a report changed the stored record, not only that it was acknowledged.

### How output travels

- The runner gives each item an identifier of its own.
- A position is a count of bytes of the text after the filter. An item begins at position zero.
- The runner gathers the text of an item for 300 milliseconds before it sends it. It cuts only between two characters.
- An item of text is closed before a character would take it past 32 kibibytes, and the text continues in a new item with a new identifier.
- A tool call carries a revision that rises with each change. The server keeps the highest.

The position is a check, not the mechanism. The link already applies each event once.
A piece that lies wholly inside the stored text and equals it is ignored.
Any other piece whose position is not the length of the stored text is not applied, and the server adds the note "Some output of the agent is missing here."

The website receives the whole item on each change, as the shared `Watch` shape demands. A slow watch may receive several growth steps as one.

### What sprint 5 guarantees about output, and what it does not

- The link never waits for the runner. It keeps sending, acknowledging and reconnecting while the runner waits for room in the buffer.
- When the buffer has no room, the runner stops reading the output of the harness until there is room. It keeps at most 64 kibibytes of each agent in memory meanwhile. Text that the runner has read is never dropped while the client lives.
- A harness whose output is not read stands still. So does a permission request behind that output. This lasts as long as the server is away and the buffer is full.
- A stop ends the process at once, whatever the buffer holds. Text that the runner had read is sent before `AgentEnded`, when there is room. Text that the harness had written and the runner had not read is lost, and the note of the stop says that output may be missing.
- A client that dies loses the text that was not yet in the buffer. The agent is failed by the change of run, and the thread says "client restarted".

Sprint 8 looks at these limits again.

### The runner and Claude Code

**The adapter.** Claude Code speaks ACP through an adapter program.
The public registry of ACP lists the adapter as one self-contained program for Linux and for macOS.
The client's source names one version of the adapter and the SHA-256 hash of its program for each platform.
`DescribeHarness` downloads the adapter into the client's state folder when it is absent, and checks the hash. A program whose hash differs is never started.
`StartAgent` does not download. Without the adapter it fails with the reason "adapter missing".

The plan of the runner checks one fact before any code is written: whether the self-contained adapter works with the Claude Code that is installed and signed in on a machine, when the client runs as a service.
If it does not, the client runs the adapter from its package instead, and the machine then needs Node.

**Describing the harness.** For `DescribeHarness` the runner opens a session, reads its modes, its efforts and its models, selects each model in turn to read its efforts, and closes the session. It sends no prompt.
A harness that answers that it needs a sign-in is reported as signed out. A harness that cannot be described is reported with a reason.
The server sends `DescribeHarness` after each scan that finds Claude Code. The owner's existing action "Scan harnesses" on the Machines page therefore refreshes the description, for example after a sign-in on the machine.

**One process for one agent, under a guard.** The runner starts each adapter under a small guard, which is the client's own program in another role.
The guard leads a process group of its own, and holds one end of a pipe to the client.
Before it starts the adapter, the guard writes a record of itself into the client's state folder: the agent, its process identifier and its start time. It removes the record when its group is gone.
When the pipe closes, because the client stopped or died, the guard ends its whole process group.

A client that starts reads the records before it opens the link.
It waits until every recorded guard is gone, ends any that still lives after a few seconds, and then reports `AgentEnded` for each recorded agent.
A harness process therefore does not outlive its client, and the new process can confirm it, on Linux and on macOS, at any moment of a start.
A process that leaves the group on purpose is not covered. This is issue 1671 in `docs/issues.md`.

A client that learns that its machine was removed ends every agent process. A machine that was offline at the removal learns it at its next attempt to connect.

The adapter runs in the folder of the repository, with a short list of environment variables: the search path, the home folder, the user, the shell, the language settings, the terminal type, the temporary folder and the time zone.

The runner then opens one ACP session, sets the mode, the model and the effort, and writes the goal.
It allows 120 seconds from the start of the process to the written goal.
A value that the session does not offer is a failed start with the reason "choice refused". A model or an effort that the owner did not choose is left to the harness.

The agent uses the sign-in that Claude Code already has for that user on that machine. The server stores no sign-in before sprint 9.

**The five permission levels on Claude Code.**

| Level | Mode of Claude Code |
|---|---|
| Read only | `plan` |
| Ask before every change | `default` |
| Edit files without asking | `acceptEdits` |
| Automatic review | `auto` |
| Full access | `bypassPermissions` |

A new agent gets the level that the dialog sends: the choice for a lead that the browser has saved, as today, or "Automatic review" without one.
In sprint 5 the runner answers every permission request itself: with the option that refuses once, or with a cancellation when the harness offers no such option.
It writes a note that names what the agent asked for.
At the levels "Automatic review" and "Full access" Claude Code rarely asks. At the three narrower levels an agent of sprint 5 cannot do what it must ask for, and the note says so.

**What the runner sends on.**

| Output of the harness | Item |
|---|---|
| Text of the agent | An `agent` item, which grows. |
| A tool call and its updates | A `tools` item with the title and the latest status. |
| A permission request | A `note` item, and a refusal to the harness. |
| The agent's thoughts, plans and every other update | Nothing in sprint 5. |

### The website in sprint 5

The data layer of the website gains `WatchProjects`, `WatchAgents`, `WatchHarnessChoices`, and one `WatchThread` for the lead whose column is shown.
The lead's column reads the browser's store, so the data layer writes the thread there.

A project is shown only when its repository and its lead are in the store.
The website waits for machines, repositories, projects and agents before it shows the workspace.
After `CreateProject` returns, the dialog keeps its state "Creating…" until the project and its lead have arrived, and opens the project then.
A reload of a project's address waits in the same way.
A sign-out, an expired session and a change of server end every watch, and clear the records, the threads, the choices and the drafts of actions that wait.

The data layer gives a real project what the screens read beside the server's fields:
the stage "Define", the goal as the Goal block of "End result" with the status "Not written", no assignment that waits for approval, and for the lead a subscription made of its machine and harness.

**"New project".**

- Its lead choice wants a subscription. The server has none before sprint 9. The data layer derives one entry for each machine and harness that is described, with an identifier made of both, and the name of the harness. It stands for the sign-in that Claude Code has on that machine.
- An entry is usable when the description says "signed in". When it says "signed out", when it holds a reason, or when no description exists yet, the entry is not usable, and the dialog's existing sentence asks for a signed-in subscription.
- Its lists of models, and of efforts for the chosen model, come from `WatchHarnessChoices`. "Harness default" sends no model, and offers the efforts of the default model.
- The permission level is the choice for a lead that the browser has saved, or "Automatic review". The dialog has no control for it, as today.
- Its button calls `CreateRepository` for a new name, then `CreateProject`. Each call keeps its request key over retries, and the second keeps the repository that the first returned. A failed call leaves the dialog and its fields as they were.

**The lead's column.**

| Control | In sprint 5 |
|---|---|
| The message box, Send, Enter | Calls `SendMessage`. A refused message stays in the box, and the refusal is shown as the website shows other failed actions. |
| "Stop this reply" | Shown while the lead has an active turn. Calls `CancelReply` with that turn. |
| "Stop agent" | A menu in the head of the lead's column holds it, as the column of another agent already has one. It calls `StopAgent`, in every state before the final ones, also while the machine is offline. While the lead is stopping, its line says "Stopping" and the entry is off. |
| The context percentage | Shows a dash. No value exists before sprint 6. |
| The menus Subscription, Model and Effort | Each shows the current value as its only entry. Choosing it does nothing. A change comes in sprint 9. |
| "Context", and typing an at sign | Opens the picker, which finds nothing, because a project of sprint 5 has no tasks. |
| Attaching, dropping and pasting a file | Refused before anything is attached, with the sentence that the mode of the old engine already uses. |
| "Paste in terminal", under a shell command in an answer | Not shown. The command is shown as text. Terminals come after sprint 10. |
| "Resume", on a stopped or failed lead | Answers that it is not connected yet. It comes in sprint 6. |
| "Sign in on" a machine, on a failed lead | Answers that it is not connected yet. It comes in sprint 9. |

A lead that failed before its start is shown by the existing failed composer, with the sentence of its reason.
A lead that failed after its start is shown by the existing stopped composer, with the sentence of its reason as its line.
The counters of turns and tokens, which the sample invents, are not shown for a real lead.

**The other views of a real project, and of a real repository.**
The tabs Questions, Status, Actions, Design, Files, Git and Settings stay.
Each shows its existing empty state where it has one that is true, such as "No questions".
A view that would show sample data, or would let the owner change a record that the server does not hold, shows the existing "not connected" page.
This also holds for the page of a repository that lost its last folder, whose actions "Set up" and "Stop tracking" are simulated today.
The plan of the website lists every view with the one or the other, and checks the lead's column on a narrow screen. The owner sees that list before the build.

Five things in sprint 5 change what the owner sees. The owner approved all five on 2026-11-28:

1. The head of the lead's column gains a menu with "Stop agent". Today an idle lead cannot be stopped from that column.
2. "Resume" and "Sign in on" answer that they are not connected yet.
3. The stopped composer says today that "Resume continues from its last turn". That is true from sprint 6.
4. "Paste in terminal" is not shown.
5. Some views of a real project show "not connected".

### What the removal of a machine does from sprint 5

The Agents part is called in the write of the removal, beside the Projects part.

- Every agent of the machine that is not `stopped` becomes `failed`, with the reason "machine removed".
- The folders of the machine go, and the reservations with them.
- A project of that machine stays, with its repository, its failed lead and its thread, and cannot run. Sprint 10 gives it a new start on another machine.
- The dialog that confirms the removal says that the agents end when the machine next reaches the server, not that they have ended.

### How the server keeps its data

| Table | Part | What a row is |
|---|---|---|
| `repositories` | Projects | A repository: name, main branch, remote, first commit. |
| `repository_folders` | Projects | The resolved folder of one repository on one machine, and the lead that holds it. |
| `folder_operations` | Projects | One operation: its request key, its command, its state and its result. |
| `projects` | Projects | A project: repository, folder, machine, name, goal, lead. |
| `harness_choices` | Agents | What one harness offers on one machine, and the newest command that asked. |
| `agents` | Agents | An agent: its state, its start, its active turn, its run, its session, and whether a stop is asked and by whom. |
| `thread_items` | Agents | One item of one thread, with the runner's identifier of it. |

Each write names what changed, so that the change feed serves the `Watch` calls.
The Agents part ends a reservation by calling the Projects part's Go interface, in the write that applies the client's report.

### Refusals and their codes

Rule 8 demands a Connect code and one sentence for each error.

| Refusal | Code |
|---|---|
| The machine is not connected. | `unavailable` |
| The folder is not a folder, not a git repository, not readable, not usable, or not the same repository. | `failed_precondition` |
| The folder belongs to another repository, holds a lead, or the name exists. | `already_exists` |
| A name, a path or a text breaks a limit or a rule. | `invalid_argument` |
| A turn runs, the agent starts, it is stopping, or it is final. | `failed_precondition` |
| The machine has as many agents as its limit. | `resource_exhausted` |
| The machine did not answer in time, or the outcome is unknown. | `deadline_exceeded` |
| The same request key arrives with another request. | The code that the store uses today. |
| An agent, a project or a repository is unknown. | `not_found` |

### How sprint 5 is proven done

Sprint 5 keeps the fixtures of sprint 4: a real PostgreSQL, and the real client against the real server in one process.
Its tests use a stand-in for the harness: a small Go program that speaks the agent's side of ACP and follows a script.
It can write slowly, answer at once, pause before it reads, ask for a permission, start a child process, ignore a cancellation, end by itself, and write a planted secret.

| Check | What is observed |
|---|---|
| A1 | `CreateProject` with a goal that no other test uses. The stand-in receives that exact goal once, in the chosen folder, in the chosen mode, with the chosen model and effort. A watch of the thread receives the goal and at least two growth steps of the answer, and the lead is `idle` afterwards. |
| A2 | A stand-in that answers and ends its turn the moment it reads the goal. The lead is `idle` afterwards, with the whole answer. |
| A3 | A second message to the idle lead is answered. A message during a turn is refused, the stand-in received exactly the two accepted messages, and the thread holds exactly those two. The same request key after the turn returns the first reply and starts no turn. |
| A4 | `CancelReply` ends the named turn at the stand-in, the thread holds a note, and the next message runs in the same session. A cancellation of the first turn that arrives while the second runs changes nothing. A cancellation that arrives while the prompt is held before its write withholds the prompt. |
| A5 | A stand-in that ignores a cancellation is ended after 10 seconds with its child. The lead is `failed` with the reason, and the folder is free only after both processes are gone. |
| A6 | `StopAgent` ends the stand-in and a child that it started. The lead is `stopped` only after both are gone. A stop during a start that is held leaves no process. A stop asked while the machine is away takes effect when it returns. |
| A7 | A stop command expires on a connected stream before the client takes it. The server sends another, and the process ends. |
| A8 | The server restarts after it stored a piece of an answer whose acknowledgement the client did not get. Client and stand-in stay alive. A new watch shows the same items with the exact text once. |
| A9 | The client is killed without warning: while the stand-in and its child run, in the middle of a start before `AgentStarted` is buffered, and right after it is buffered. Each time every process of the agent is gone before the new client opens the link. After the restart the lead is `failed`, and its folder is free. |
| A10 | A project is created just before the client is killed, and its start was not yet sent. The new process starts the lead once, and the folder stays reserved for it throughout. |
| A11 | The machine goes away right after the project is created, and stays away. The lead is `starting`, and after eight minutes `failed` with "start timed out". The folder stays reserved, and a second project for it is refused. The machine returns, declines the start and confirms the stop, and the folder is free. |
| A12 | As A11, but the start ran and its report waits in the buffer when the link drops. After the machine returns, the late report does not revive the lead, the stop ends the process, and only then is the folder free. |
| A13 | A permission request of the stand-in gets the refusing option, and a cancellation when no such option is offered. The thread holds the note with what was asked. The mode was set before the goal was written. A project created without a chosen level runs in the mode `auto`. |
| A14 | An adapter whose hash differs is not run: a marker that it would write is absent. An adapter with the right hash runs, started as the client's service starts it. |
| A15 | The stand-in writes the client's token, cut across two pieces, and once in the title of a tool call, and a value planted in a stand-in for the sign-in file of the harness. A watch of the thread, the stored items and the logs of client and server hold none of them. A folder whose path holds the planted value is refused, and no agent can start in it. |
| A16 | The server is away while the stand-in writes more than a small buffer holds. After it returns, the thread holds every byte that the stand-in wrote, in order. A stop asked then ends the process, and the thread ends with the note of the stop. |
| A17 | `CreateRepository` makes a repository whose main branch is `main`, inside the folder for repositories. A name that exists, a name that leaves that folder, and a name that is a link out of it are refused and make nothing. The client dies between making the folder and its report: the call says that the outcome is unknown, and "Add to" stores the folder. |
| A18 | A harness with more models than the budget holds is described with a cut list and stays usable. A harness that cannot be described has an entry that is not usable. |
| A19 | A machine at its limit of agents refuses a project, and takes one after a lead is stopped. |
| A20 | In the browser, the watch of the thread is held back at the end of a turn. The column shows the lead as working until the end of the answer has arrived. |
| A21 | The owner removes a machine with a working lead. The lead is `failed`, and the client ends the process when it learns of the removal. |
| A22 | On the deployed stack, with a real machine and the real Claude Code, the owner creates a project with "New project" for a repository that was added in the browser. The lead's column shows the goal and a growing answer of the real session. The owner sends a second message, cancels a reply, reloads the same address and sees the same content, and stops the idle lead from the column's menu. |

## Sprints 6 and 7 share one contract

The owner decided on 2026-11-30 that sprint 6 resumes an interrupted day and sprint 7 lets a lead run its own team of workers.
Both sprints are built side by side.
They therefore share one link revision, revision 4, and one change of the website's contract.
The Contract team writes both, and they are reviewed and frozen before any code of either sprint.
The website's contract is the public interface of the server, in the package `lgtm.v1`. This document names its changes in each sprint's section.

Revision 4 follows the steps of revision 2.
A server of sprint 6 speaks revision 4 only, and so does a client of sprint 6.
Revision 3 reserved the numbers 24 to 31 of both envelopes for sprint 6, and 32 to 39 for sprint 7. Revision 4 uses them in that way.
Nothing has shipped, so revision 4 brings no handling of an older server or client.

### Two calls beside the stream

Revision 4 adds the first two calls beside the stream, which `link.proto` has foreseen since revision 1.
Each is a unary call of `LinkService`. Each presents the connection token of the machine's current stream in the header `Lgtm-Link-Token`.

| Call | Sprint | What it does |
|---|---|---|
| `GetStartInstructions` | 7 | Takes an agent and a start. Returns the composed role instructions of that start. |
| `CallTool` | 7 | Takes an agent, a start, a run, a call identifier and one typed request of LGTM Studio's tools. Returns one typed result or a refusal. |

The server answers a call beside the stream only while the token belongs to the machine's current stream, and only for an agent of that machine whose current start and run the call names.
A call that names a start whose `AgentStarted` the server has not yet applied gets `unavailable`, and the client tries again.
A call beside the stream is not a command. The history rule of 2026-11-28 does not touch it, and no outcome of the link's ledger applies to it.
A request and a reply are each at most 64 kibibytes, like every message of the link.

Both calls are declared in revision 4 so that the Contract team writes the link once.
Sprint 6 builds the server's routing of both calls and the client's caller, with no tool behind them. Sprint 7 adds the tools and the instructions.

## Sprint 6: resume an interrupted day

### What the owner sees at the end of sprint 6

- While the lead answers, the owner writes a message and sends it. The message enters the running turn, and the lead's next steps follow it. The answer does not stop and begin again.
- The owner stops a lead, or the client restarts under it. The lead's column offers "Resume". The owner presses it, with or without a message in the box. The lead continues the same conversation and knows what it did before.
- A lead that failed before its start, for example because Claude Code was signed out on the machine, can be resumed once the machine's description says that the harness is signed in. It then starts with its original goal.
- Each tool call in the thread shows its kind, such as a read, an edit or a command, and a preview of a few lines. A tool call whose output is longer than its preview has an action that opens the whole output.
- When the owner scrolls to the top of a long thread, older items load in pages.
- An agent that ended names its real reason, also when its folder changed or its adapter went missing. This closes issue 1815.

### How a message steers a running turn

This answers open question 3.

The pinned adapter of Claude Code advertises steering in its answer to `initialize`, under `_meta.steering.supported`.
It offers the method `_session/steering`, which puts a message into the running turn instead of queuing a new turn.
With the option `idleBehavior` set to `promptRequired`, the adapter answers that a prompt is required when no turn runs, and it leaves the message unwritten.
The scout of 2026-11-27 read this in the adapter's code and did not call it. The builder of item C6-1 calls it once on the pinned version before writing the code.

The server keeps one rule: **a message to a working agent belongs to its active turn until the client says otherwise.**

1. `SendMessage` to a `working` agent stores the message as a `user` item of the active turn, and stores the command `Steer` with the agent, the start, the turn, the number of the message's item, and the text. The agent stays `working`.
2. The runner receives `Steer`. When the named turn still runs and the harness offers steering, it calls the steering method. When the adapter answers that the message entered the turn, the runner reports `MessageDelivered` with the outcome "steered".
3. When the named turn has ended, or the adapter answers that a prompt is required, the runner writes the message as an ordinary prompt. The message's item then begins a new turn, whose number is the number of that item. The runner reports `MessageDelivered` with the outcome "began a turn" before any output of the new turn.
   When several messages wait in this way, the runner writes them one after another, each as its own turn, in the order of their items.
4. **A harness that offers no steering** holds the message in the runner until the running turn ends, and then writes it as an ordinary prompt, as in step 3. Several held messages are written one after another, each as its own turn. Claude Code offers steering. Codex advertises it too. The rule is there for a harness of a later sprint that does not.
5. A cancellation never drops a message. A message that waits for the end of a cancelled turn begins the next turn.
6. When the agent ends before a message was written, the runner reports `MessageDelivered` with the outcome "withheld". The server adds the note that the message did not reach the agent.

The runner sends `TurnEnded` of a turn before `MessageDelivered` of a message that began the next turn, because all reports of one agent leave through one ordered sender.
When the server applies `TurnEnded` of the active turn while a message of that turn has no `MessageDelivered` yet, that message will begin the next turn.
The server then keeps the agent `working`, makes the oldest such message's item the active turn, and moves that item into its own turn in the same write.
The lead's column therefore never shows the lead as idle while a message waits to be written.

An agent holds at most eight messages without `MessageDelivered`. A ninth is refused.

**`Steer`** expires after 2 minutes.

| Outcome | What the server does |
|---|---|
| Done | Nothing. `MessageDelivered` was applied before. |
| Failed, expired, unsupported | The message gets the note that it did not reach the agent. When the message was the active turn of its own, the agent becomes `idle`. |
| Interrupted | Nothing. The run has changed by then, and the agent is failed. |
| Timed out | The message gets the same note. When it was the active turn of its own, the agent is failed with "machine did not answer", and a stop is asked. |

`SendMessage` is still refused while the agent starts, while it is stopping, when it is final and while the machine is not connected.
It is no longer refused while a turn runs.

### How "Resume" continues the saved conversation

A resume is a new start of the same agent.
It reuses the machinery of sprint 5: the stored command `StartAgent`, the reservation of the folder, the guard, the held-start report and the eight-minute rule.

`StartAgent` gains an optional session identifier to resume.
With it, the runner resumes that session instead of opening a new one, and the field that held the goal holds the message that opens the first turn of this start.
The pinned adapter advertises both `session/resume` and `session/load`.
The runner uses `session/resume` when the adapter advertises it, because it replays nothing.
Otherwise it uses `session/load` and discards every update that arrives before the load returns, because the server already holds the thread.
An adapter that offers neither fails the start with the reason "other".
An adapter that cannot find the session fails the start with the new reason "session missing".
The runner then sets the mode, the model and the effort, writes the message, and reports `AgentStarted` with the session's identifier, within the 120 seconds of sprint 5.

**`ResumeAgent`** is a new call of `AgentService`. It takes an agent and an optional message.
In one write under the lock of the machine it stores a new start, the command `StartAgent`, a note that the agent was resumed, and the message as a `user` item.
That item begins the first turn of the new start.
When the owner sent no message, the server stores a fixed carry-on message in its place, with the origin "LGTM Studio". Its text is proposed in the list at the end of this section.
The agent becomes `starting`. Its failure and its stop are cleared, and it belongs to no run until `AgentStarted` of the new start is applied.

| What the agent was | What the new start does |
|---|---|
| `stopped`, or `failed` after its start | It resumes the saved session. |
| `failed` before its start | It opens a new session. The message is the original goal, followed by the owner's message when there is one. |
| `failed` with "session missing" | It opens a new session with the original goal and the owner's message. The thread holds the earlier conversation, and the new session does not. |

`ResumeAgent` refuses an agent that is not final, an agent whose machine was removed, and a machine that is not connected.
It refuses while the folder is held, by this agent's earlier start or by another lead.
It refuses while the machine's description of the harness does not say "signed in". This is how a failed start waits until its account is ready.
The website receives whether an agent can be resumed as a field of the agent, so the button is off while it cannot.

`stopped` and `failed` stay final for every report and every outcome, as in sprint 5. Only `ResumeAgent` moves an agent out of them.
A report of an earlier start changes nothing, because a resume is refused until the earlier start's cleanup was applied.

### The reservation of a folder from sprint 6

Sprint 5 kept the lead that holds a folder on the folder's row.
Sprint 6 moves the reservation into a table of holds: one row for each start that holds a folder.
A folder is free when it has no hold.
A resume adds a hold for its new start. The client's report `AgentEnded` or `AgentStartFailed` of a start removes the hold of that start.
Sprint 7 adds holds of workers to the same table, and the rule stays the same.

### Tool calls with their kind, a preview and the whole output

ACP gives each tool call a kind, its content and its raw output.
The runner turns them into three things.

- **A kind**, one of read, edit, delete, move, search, execute, think, fetch and other.
- **A preview** of at most 2 kibibytes of masked text. For a command it is the command line and the last 8 lines of output. For an edit it is the path and the first 12 lines of the change. For any other kind it is the place or the query and the first 8 lines of the content.
- **The whole output**, at most 1 mebibyte for each tool call, after the filter. A change is sent as a unified diff. The runner sends it in pieces of at most 16 kibibytes, each with its position, in the same way as the text of an agent. It sends every piece before the tool's final status. An output that is longer is cut, and the tool call says so.

The server stores the whole output apart from the thread item.
The thread item carries the kind, the preview, the size of the whole output and whether it was cut.
The website reads the whole output with the new call `GetToolOutput`, only when the owner opens it.

### Older items in pages

`WatchThread` keeps its window of sprint 5: the newest 500 items and at most 2 mebibytes.
The new call `ListThreadItems` takes an agent and an item number, and returns the items before that number, at most 200 items and at most 1 mebibyte, and whether still older items exist.
Its items are the stored items. A later change of one of them arrives on the watch as well. For an item older than the window, the website takes only the change's revision and keeps the page as it was read (repair of 2026-12-01, so that Send does not stay disabled after a tool outside the window). A tool call of an older page that is still running is unlikely, and the website reads it again when the owner opens it.

### Link revision 4 in sprint 6

| Change | What it carries |
|---|---|
| Command `Steer` | The agent, the start, the turn, the number of the message's item, and the text of at most 32 kibibytes. |
| Event `MessageDelivered` | The agent, the start, the run, the number of the message's item, and one of three outcomes: steered into its turn, began a turn, withheld. |
| `StartAgent` gains the session to resume | An optional session identifier of at most 256 bytes. |
| `OutputTool` gains the details | The kind, the preview, the size of the whole output, and whether it was cut. |
| `ThreadOutput` gains a fourth part | A piece of a tool call's whole output: its position and at most 16 kibibytes of text. |
| `AgentReportReason` | An end may use the reasons "folder changed" and "adapter missing". This is issue 1815. The new reason "session missing" fails a start. |
| `LinkService` | The two calls beside the stream, as declared above. |

### The public interface in sprint 6

| Change | What it does |
|---|---|
| `SendMessage` | Accepted while a turn runs. Its reply names the turn the message joined. |
| `ResumeAgent`, new | Takes an agent and an optional message. Returns the turn that the message begins. It carries a request key. |
| `ListThreadItems`, new | Takes an agent and an item number. Returns a page of older items. |
| `GetToolOutput`, new | Takes an agent and an item number. Returns the whole output of that tool call, and whether it was cut. |
| `Agent` gains | Whether it can be resumed, and whether a resume opens a new session. |
| `ThreadItem` gains | For a message, its origin (the owner, or LGTM Studio for the carry-on message) and its delivery (sent, steered, began a turn, not delivered). |
| `ThreadTool` gains | The kind, the preview, the size of the whole output, and whether it was cut. |
| `AgentFailureReason` gains | Session missing. Folder changed and adapter missing become possible after the start. |
| `ThreadNoteKind` gains | The agent was resumed. |

Every new call that changes something carries a request key and uses the store's receipt, as in sprint 5.
The numbers of new enum values are the next free ones when the contract is written, because other work adds values meanwhile.

### The server in sprint 6

- **The Link part** speaks revision 4. It delivers `Steer`'s outcome and the reports `MessageDelivered` and the new output part to the Agents part. It accepts the two new end reasons in `validAgentEnded`. It serves the two calls beside the stream: it checks the token, the machine, the agent, the start and the run, and hands the call to a part that registered for it. In sprint 6 no part registers, and each call is answered `unimplemented`.
- **The Agents part** steers. It gains the Go function `DeliverMessage`, which takes an agent, an origin and a text, and stores and sends a message by the rules above: as `Prompt` to an idle agent, as `Steer` to a working one. `SendMessage` calls it. Sprint 7 calls it for messages of agents and for notices.
- **The Agents part** resumes. It serves `ResumeAgent`, applies `AgentStarted` and `AgentStartFailed` of a resume, and computes whether an agent can be resumed.
- **The Agents part** stores tool details and whole outputs, and serves `ListThreadItems` and `GetToolOutput`.
- **The Projects part** keeps the table of holds, and gives the Agents part the Go functions to add a hold, to remove the hold of a start, and to ask whether a folder is held.

### The client in sprint 6

- **The link** speaks revision 4, numbers `MessageDelivered` and the new output part, and offers the runner a caller for the calls beside the stream.
- **The runner** reads whether the adapter offers steering, resume and load at `initialize`. It handles `Steer` by the rules above.
- **The runner** resumes a session, and reports "session missing" when the adapter cannot find it.
- **The runner** maps a tool call's kind, content and raw output to the kind, the preview and the whole output.
- **The runner** ends an agent with "folder changed" when its folder was replaced during a later turn, and with "adapter missing" when its adapter is gone.

### The website in sprint 6

- The message box of the lead's column stays on while the lead works. Send calls `SendMessage`. A message that has not reached the agent shows the existing note.
- "Resume" on the stopped and the failed composer calls `ResumeAgent` with the text of the box. It is off while the agent cannot be resumed and while the machine is offline. The sentence "Resume continues from its last turn" becomes true.
- A tool call shows its kind and its preview where the thread component already draws a tool call's details. An action opens the whole output in a panel, which calls `GetToolOutput`.
- When the top of the thread comes into view and older items exist, the website calls `ListThreadItems` and puts the page above, keeping the place of the owner's reading.
- The texts of the lead's column gain the sentences for "session missing", the resumed note, and the two end reasons of issue 1815.

### Work items of sprint 6

The owner decided on 2026-11-30 that these items are built straight from this design, without separate plans or plan reviews.
Each builder writes the few tests its item needs first, and one reviewer of the other vendor checks the result.
"Starts after" names the only items an item waits for. Every other item of sprints 6 and 7 runs side by side.

| Item | Team | What it builds | Files it may edit | Starts after |
|---|---|---|---|---|
| K-1 | Contract | Link revision 4 and the public interface of sprints 6 and 7, with the freeze of revision 4. | `src/contracts/` | Nothing |
| S-L | Server | The link at revision 4, for both sprints: the new command and reports delivered to their parts, the two end reasons, and the two calls beside the stream with a registration for parts. | `src/server/internal/link/` | K-1 |
| S6-1 | Server | Steering, `DeliverMessage`, `SendMessage` during a turn, and the end of a turn while messages wait. | `src/server/internal/agents/`: `actions.go`, `settlement.go`, the applying of `TurnEnded` in `reports.go`, a new `steer.go`, `migrations/0002_steering.sql` | K-1 |
| S6-2 | Server | `ResumeAgent`, the reports of a resumed start, and the table of holds. | `src/server/internal/agents/`: a new `resume.go`, `reports.go`, `lead.go`, `models.go`, `migrations/0004_resume.sql`. `src/server/internal/projects/`: a new `holds.go`, `lead_lifecycle.go`, `create_project.go`, `migrations/0003_holds.sql` | K-1, and S6-1 for `reports.go` |
| S6-3 | Server | Tool details, whole outputs, `ListThreadItems` and `GetToolOutput`. | `src/server/internal/agents/`: `output.go`, `thread.go`, a new `pages.go`, `migrations/0003_tool_output.sql` | K-1 |
| C-L | Client | The link at revision 4, for both sprints, with the caller for the calls beside the stream. | `src/client/internal/link/` | K-1 |
| C6-1 | Client | Steering in the runner, the capabilities read at `initialize`, and the two end reasons of issue 1815. | `src/client/internal/runner/`: `turn.go`, a new `steer.go`, the reading of `initialize` in `acp.go` | K-1 |
| C6-2 | Client | Resume in the runner. | `src/client/internal/runner/`: a new `acp_resume.go`, the opening of a session in `acp.go`, `runner.go` | C6-1, for `acp.go` |
| C6-3 | Client | Tool details and whole outputs in the runner. | `src/client/internal/runner/`: `output.go`, a new `tool_details.go` | K-1 |
| W6-1 | Website | Sending during a turn, "Resume", and the new sentences. | `src/frontend/src/project-lead.tsx`, `src/frontend/src/server/agent-actions.ts`, `src/frontend/src/server/agent-copy.ts`, `src/frontend/src/texts/en.json`, new files in `src/frontend/e2e/` | K-1 |
| W6-2 | Website | Kinds, previews, the panel of the whole output, and older pages. | `src/frontend/src/thread.tsx`, `src/frontend/src/server/agent-thread.ts`, a new `src/frontend/src/tool-output.tsx`, new files in `src/frontend/e2e/` | K-1 |
| X6-1 | Stack | The stand-in for the harness learns steering, resume, load and long tool output. The paired checks of sprint 6. | New files `src/linktest/sprint_six_*_test.go`, the stand-in in `src/linktest/` | K-1 |

Some items share a file and are ordered on purpose: S6-1 changes `reports.go` before S6-2; S6-2 changes `models.go` before S7-1; W6-1 changes `en.json` before W7-1.

### How sprint 6 is proven done

The owner's rule of 2026-11-30 holds: a few end-to-end checks for each visible outcome, and unit tests for new code.
The paired checks run the real server and the real client against a real PostgreSQL, with the stand-in for the harness.

| Check | Outcome | What is observed |
|---|---|---|
| M1 | A message steers a running turn | The stand-in writes slowly. A message sent during the turn reaches it through the steering method, within the same turn. The thread shows the message inside that turn, the turn ends once, and the lead is `idle` afterwards. |
| M2 | A message steers a running turn | A message sent as the turn ends begins a new turn and is answered. A stand-in without steering receives a message as the next prompt after its turn. In both, no message is lost or written twice. |
| M3 | Resume continues the conversation | The owner stops an idle lead and resumes it with a message. The stand-in receives a resume of the saved session in the same folder, then the message. The thread shows the resumed note and the answer. |
| M4 | Resume continues the conversation | The client is killed in the middle of a turn. After its restart the lead is `failed` with "client restarted". "Resume" with an empty box writes the carry-on message into the same session. |
| M5 | A failed start resumes once its account is ready | The stand-in is described as signed out, and the start fails. `ResumeAgent` is refused. After a scan describes it as signed in, the resume opens a new session with the original goal. A stand-in that cannot find a session fails the resume with "session missing", and the next resume opens a new session. |
| M6 | A tool call shows its kind, a preview and its whole output | The stand-in reports a command with 300 kibibytes of output that holds a planted secret. The thread shows the kind and the preview. `GetToolOutput` returns every byte in order, and the secret is absent. |
| M7 | Older items load in pages | A thread of 1,300 items. In the browser, the owner scrolls to the top until no older item is left, and every item appears once and in order. |
| M8 | An end names its real reason | The stand-in's folder is replaced during a later turn. The lead is `failed` with "folder changed", and the column shows its sentence. |
| M9 | All of them, for real | On the deployed stack with the real Claude Code, the owner sends a message to a working lead and sees it change the lead's work. The owner stops the lead, resumes it, and asks about a fact of the goal, which the lead still knows. The owner opens the whole output of a long command. |

M9 is the owner's own check, as A22 was.

### Choices of sprint 6 for the owner to confirm

1. The carry-on message that "Resume" sends with an empty box. Proposed text: "LGTM Studio resumed this conversation after it ended. Continue the work where it stopped."
2. A lead whose saved session is missing opens a new session with its original goal, without a report of the earlier conversation. A report built from the thread comes later.
3. "Resume" is the owner's action. Nothing resumes an agent by itself in sprint 6. Sprint 9 adds a notice of an agent lost in a client restart.
4. A message that waits for the end of a cancelled turn begins the next turn. A cancellation never drops it.
5. At most eight messages of one agent may wait for delivery. The ninth is refused with the sentence "Earlier messages have not reached the agent yet."
6. A preview is at most 2 kibibytes: a command with its last 8 lines, an edit with its first 12 lines, anything else with its first 8 lines. A whole output is kept up to 1 mebibyte for each tool call.
7. A page of older items holds at most 200 items and 1 mebibyte.
8. Five visible changes: the message box stays on while the lead works; "Resume" works; a tool call shows its kind and preview; a panel shows its whole output; older items load at the top. The new sentences are proposed copy, shown to the owner before the website is built.
9. The sign-in that the server holds for Claude Code was placed right after sprint 6 by the order of 2026-11-29. The order of 2026-11-30 does not name it. Nothing in sprints 6 and 7 depends on it, and this design leaves its place to the owner.

## Sprint 7: a lead runs its own team of workers

### What the owner sees at the end of sprint 7

- The owner gives a lead a goal that needs a builder and a reviewer. The lead starts both with LGTM Studio's own tools. No harness asks for approval of those tools.
- Each worker appears under its project in the tree and in the project's command center, with its role, its state and its task.
- The owner opens a worker's thread, reads it, and writes to the worker. The worker answers in the same way as a lead.
- A worker that was given a branch works in a worktree of its own on that branch. A worker without a branch works in its lead's folder.
- When a worker finishes a turn, stops, fails or stalls, the lead hears of it in its own thread, without asking. The owner sees the same notice in the lead's thread.
- Each agent starts with the instructions of its role: lead, builder, test writer or reviewer. A file on the server replaces the shipped instructions of a role.

### LGTM Studio's tools for an agent

| Tool | What it takes | What it returns |
|---|---|---|
| `start_worker` | A role (builder, test writer or reviewer), a task of at most 32 kibibytes, a harness, and optionally a model, an effort, a permission level and a branch. | The worker's identifier and name. |
| `message_worker` | A worker and a text of at most 32 kibibytes. | Whether the message steered a running turn or began a turn. |
| `read_worker` | A worker. | Its state, its active turn, its failure, its branch and folder, and its last answer: the text of its last finished turn, at most 16 kibibytes, and whether it was cut. |
| `stop_worker` | A worker. | That the stop is asked. |
| `list_workers` | Nothing. | Each worker of the caller: its identifier, name, role and state. |

In sprint 7 only a lead has these tools. A worker has none.
The server checks every call against the records, not against the caller's words.

- The caller is a lead, and it is `working`, because a tool is called inside a turn.
- A worker that a call names was started by the caller.
- A worker runs on the lead's machine, in the lead's repository. The machine's limit of agents counts workers.
- A worker's permission level is at most the lead's. Without a choice it is "Automatic review", or the lead's level when that is narrower. This is the ceiling of the old engine.
- The harness of sprint 7 is Claude Code. A model and an effort must be in the machine's latest description, as for `CreateProject`.
- A branch follows Git's rules for a branch name and is at most 255 bytes. A branch that a living worker's worktree already holds is refused.
- Each call carries a call identifier that the client makes. The server keeps a receipt for it, so a call repeated after a lost reply returns the first reply and starts no second worker.

A refusal returns one sentence that the server chooses. The agent reads it.

A worker is named after its role and a number within its project, such as "Builder 1" or "Reviewer 2". No agent gets a person's name.

### How the tools reach the agent: a tool server that the client runs beside each agent

Two ways were weighed.
In the first, the client runs a small tool server beside each agent, and relays each call to the server over the machine's link.
In the second, the server offers the tools itself, over the network, to every agent.
**This design takes the first.**

The old engine took the first way on one computer.
Its own program served the tools over the Model Context Protocol (MCP), as a server that the harness started as a child process with standard input and output.
That child reached the engine through a local socket with a token of the agent. See `docs/features.md`, section 1, "LGTM Studio's tools over MCP" and "A token for every agent".

The reasons for the first way:

1. **Every harness can use it.** ACP requires every agent to accept an MCP server that runs as a child process. A server reached over the network is an optional capability of ACP. Claude Code and Codex offer it today, and a later harness may not.
2. **The agent needs no way to the server.** The client already holds the server's pinned key and certificate. A harness that called the server itself would have to trust the server's certificate, which its system's list of authorities does not hold.
3. **No token of an agent travels or works elsewhere.** A token that the server gave an agent would work from any computer that read it. The relay accepts a call only through the client's local socket, and the server accepts it only on the machine's current link, for an agent and a start of that machine.
4. **The server keeps one channel to each machine.** The machine dials, the server never dials, and the link's proof of the machine covers every tool call.

The cost of the first way: a tool call fails while the link is down. It would fail with the server away in the second way too.

**How it works.**

- The client's program gains a third role, `tools`, beside the client and the guard.
- When the server offers tools to a start, `StartAgent` says so. The runner then gives the session one MCP server named `lgtm`: the client's own program in the role `tools`, with the address of a local socket in the client's state folder and a secret made for that start.
- The secret travels in the adapter's environment. The list of MCP servers names it by reference, because Claude Code passes that list on its command line, which any process of the same user can read. The old engine learned this in its issue 240.
- The tool process speaks MCP to the harness. For each call it sends the request with its secret to the client over the socket.
- The client finds the agent and the start of that secret, and sends `CallTool` to the server beside the stream. It returns the server's reply to the tool process.
- A call that gets `unavailable` is tried again for up to 30 seconds. After that the tool returns an error to the agent.

**No harness approval.** The runner gives Claude Code the rule that allows every tool of the MCP server `lgtm`, for that session only, through the session's options.
Claude Code still asks in its plan mode. The runner therefore answers a permission request with "allow once" when the adapter marks the tool as one of the server `lgtm` that the runner itself supplied. A title or a tool name alone never grants it.
Every other permission request is refused, as in sprint 5.

The same user runs the client and every agent, by the decision of 2026-11-25.
An agent can therefore read another agent's secret and call the tools in its name.
This is recorded on the owner's list of security work, and it does not stop the build, by the decision of 2026-11-02.

### How the lead hears of its workers without asking

The server watches each worker's records.
In the write that applies one of these changes, it stores a notice in the lead's thread:

| Change of the worker | Notice |
|---|---|
| A turn ends as finished | The worker finished its turn. The notice holds the first 4 kibibytes of the worker's last answer, and says whether more exists. |
| A turn ends in another way | The worker's turn ended, with the way it ended. |
| The worker is `stopped` or `failed` | The worker stopped, or failed with its reason. |
| The worker is `working` and has stored no output for 10 minutes | The worker has written nothing for 10 minutes. This happens once in each turn. The Agents part's sweep notices it. |

A notice is a message to the lead with the origin "notice", and it names the worker.
The server sends it with `DeliverMessage` of sprint 6. To a working lead it steers the turn. To an idle lead it begins a turn.
A notice for a lead that starts or stops waits, and the server sends it once the lead is `working` or `idle`.
A notice for a final lead is stored and sent after the lead is resumed.
The text of a notice is the server's own and fixed, with the worker's name and role. Only the worker's last answer comes from a harness, and it passed the client's filter.

### Role instructions at the start of each agent

The server ships four files of instructions: lead, builder, test writer and reviewer.
They are adapted from the old engine's files, which `docs/roles.md` describes. The text of the lead's file lists LGTM Studio's tools.
A file of the same name in a folder that the server's settings name replaces the shipped file of that role.
A replacing file must be a regular file of at most 24 kibibytes of UTF-8 text. A missing, unsafe or oversized file falls back to the shipped one, and the server logs one fixed line for an unsafe or oversized file.
The composed instructions are at most 32 kibibytes.

The server composes the instructions when it stores a start: for `CreateProject`, for a worker, and for a resume.
It stores the text with the start, and puts its SHA-256 into `StartAgent`.
The runner fetches the text with `GetStartInstructions`, and checks the hash. A start whose instructions cannot be fetched or do not match within the start's 120 seconds fails with the new reason "instructions missing".
The instructions travel beside the command because `StartAgent` already carries a goal of up to 32 kibibytes and a path of up to 8 kibibytes, and its budget is 48 kibibytes.

The runner gives the instructions to Claude Code as an addition to the session's system prompt, through the session's options, on a new session and on a resume.
They then survive a compaction and do not show as a message of the owner.
The builder of item C7-1 checks on the pinned adapter that it passes this option. If it does not, the runner puts them before the first message of each start in a marked block, as the old engine did.

### A worker's folder

| The lead's call | Where the worker runs | What holds a folder |
|---|---|---|
| No branch | In the lead's folder. | The worker's start holds the lead's folder, beside the lead. |
| A branch | In a new worktree on that branch. | The worktree is the worker's alone. The lead's folder gets no hold. |

**A worker without a branch** shares the lead's checkout. `StartAgent` names the lead as the agent whose claim the start may share.
The runner then accepts the start in a checkout that the lead holds, and refuses it for any other claim.
A new project is refused while any start holds the folder.
A lead that is resumed shares its folder with its own living workers. It is still refused while another lead holds the folder.

**A worker with a branch** gets a worktree.
`StartAgent` carries the branch. The runner makes the worktree in the client's workspace, in a folder named after the agent.
When the branch exists and no other worktree holds it, the worktree checks it out. When it does not exist, the runner creates it from the commit that the lead's checkout holds at that moment.
`AgentStarted` reports the worktree's resolved path, and the server stores it with the worker.
A resume of that worker runs in the stored worktree.
A worktree stays after its worker ends. Removing finished worktrees belongs to sprint 9.

### Link revision 4 in sprint 7

| Change | What it carries |
|---|---|
| `StartAgent` gains | Whether the start offers LGTM Studio's tools; the SHA-256 of the start's instructions; an optional branch for a worktree; an optional agent whose claim the start may share. |
| `AgentStarted` gains | The resolved path of a worktree that the start made. |
| `AgentReportReason` gains | Instructions missing, and worktree refused. |
| A new file `tools.proto` | The typed requests and results of the five tools, and the fixed refusal kinds, used by `CallTool`. |
| `LinkService` | `GetStartInstructions` and `CallTool`, declared with sprint 6. |

`StartAgent` stays within its budget: the new fields add less than 400 bytes.

### The public interface in sprint 7

The owner does not start workers from the website in sprint 7. Every existing call of `AgentService` works for a worker as it does for a lead: `WatchThread`, `SendMessage`, `CancelReply`, `StopAgent` and `ResumeAgent`.

| Change | What it does |
|---|---|
| `AgentRole` gains | Builder, test writer and reviewer. |
| `Agent` gains | The agent that started it; its task; its branch; the resolved path of its worktree. |
| `ThreadItem` gains | The origins "agent" and "notice", and the agent that a message came from or that a notice is about. |
| `AgentFailureReason` gains | Instructions missing, and worktree refused. |

The comments of `AgentService` that say "lead" say "agent" from sprint 7.

### The server in sprint 7

- **The Agents part** holds workers: their role, the agent that started them, their task, their branch and their worktree. It gains the Go function `StartWorker`, which stores the worker, its first item, its start, its hold and the command `StartAgent` in one write under the lock of the machine. It calls a registered function in the write of each change of a worker, for the notices.
- **A new part, Teams,** in `src/server/internal/teams/`, owns the tools, the notices and the role instructions. It registers for `CallTool` and `GetStartInstructions` with the Link part.
- **The Projects part** stores the instructions' hash in the lead's `StartAgent` of `CreateProject`.

### The client in sprint 7

- **The program** gains the role `tools`.
- **The runner** listens on the local socket of the tools, keeps the secret of each start, and relays calls with the caller of sprint 6.
- **The runner** supplies the MCP server `lgtm` and the rule that allows its tools when `StartAgent` offers tools, and answers the matching permission requests.
- **The runner** fetches and checks the instructions, and supplies them to the session.
- **The runner** makes a worktree for a branch, and shares a claim with the named lead.

### The website in sprint 7

- The tree shows each worker under its project, after the lead, with its state.
- The project's command center lists the workers with their role, state, task and branch.
- A worker opens on the existing page of an agent's thread, with the existing composer. The owner can send, stop a reply, stop the worker and resume it.
- The lead's thread shows a notice as one line that names the worker and what happened. A notice with an answer opens to show it.
- A message from an agent shows its sender.

### Work items of sprint 7

| Item | Team | What it builds | Files it may edit | Starts after |
|---|---|---|---|---|
| S7-1 | Server | Workers in the Agents part: their fields, `StartWorker`, the registered function for changes, and the count against the machine's limit. | `src/server/internal/agents/`: a new `workers.go`, `models.go`, `collection_watch.go`, `migrations/0005_workers.sql` | K-1, and S6-2 for `models.go` |
| S7-2 | Server | The Teams part's tools: the five tools, the checks, the receipts of calls, and the part's wiring into the server. | A new `src/server/internal/teams/` without `notices.go`, `stall.go` and `roles/`; `src/server/internal/app/` | S7-1, S-L |
| S7-3 | Server | Notices: the changes of workers, the stall, and their delivery. | `src/server/internal/teams/`: `notices.go`, `stall.go`; `src/server/internal/agents/sweep.go` | S7-1, S6-1 |
| S7-4 | Server | Role instructions: the four shipped files, the replacing folder, the composition, `GetStartInstructions`, and the hash in every `StartAgent`. | `src/server/internal/teams/roles/`; `src/server/internal/projects/create_project.go`; the composing of `StartAgent` in `src/server/internal/agents/resume.go` | K-1, and S6-2 for both shared files |
| C7-1 | Client | The role `tools`, the local socket, the relay, the MCP server in the session, the approval of its tools, and the instructions in the session's options. | `src/client/cmd/lgtm-client/`; `src/client/internal/runner/`: a new `tools.go`, a new `tools_socket.go`, the session's options in `acp.go` | C-L, and C6-2 for `acp.go` |
| C7-2 | Client | Fetching and checking the instructions at the start, worktrees, and a shared claim. | `src/client/internal/runner/`: a new `instructions.go`, a new `worktree.go`, `claims.go` | C-L |
| W7-1 | Website | Workers in the tree, in the command center and on the page of an agent's thread; notices and senders in a thread. | `src/frontend/src/app.tsx`, `src/frontend/src/screens/center.tsx`, `src/frontend/src/screens/chat.tsx`, `src/frontend/src/server/agent-records.ts`, `src/frontend/src/server/sync.ts`, `src/frontend/src/texts/en.json`, new files in `src/frontend/e2e/` | K-1, and W6-1 for `en.json` |
| X7-1 | Stack | The stand-in learns to call the MCP server it is given, to report a branch's worktree, and to stall. The paired checks of sprint 7. | New files `src/linktest/sprint_seven_*_test.go`, the stand-in in `src/linktest/` | K-1, and X6-1 for the stand-in |

The shared files are ordered on purpose. S6-2 lands before S7-1 and S7-4. C6-2 lands before C7-1. W6-1 lands before W7-1. X6-1 lands before X7-1.
S7-3 calls `DeliverMessage` of S6-1, which is the one place where sprint 7 waits for the code of sprint 6.

### How sprint 7 is proven done

| Check | Outcome | What is observed |
|---|---|---|
| T1 | A lead starts a worker with LGTM Studio's tools | A stand-in lead calls `start_worker` through the real tool process. A worker stand-in starts in the lead's folder, with the task as its first message, the builder's instructions in its session, and the chosen model, effort and level. No permission request reaches the runner's refusal. The worker appears in `WatchAgents` with its role and its lead. |
| T2 | A worker with a branch works in its own worktree | `start_worker` with a new branch starts the worker in a worktree on that branch, made from the lead's commit. `AgentStarted` reports the path. A second worker with the same branch is refused while the first lives. |
| T3 | The lead hears of its workers without asking | A worker finishes while the lead works: the notice steers the lead's turn. A worker finishes while the lead is idle: the notice begins a turn. `read_worker` returns the same last answer. |
| T4 | The lead hears of its workers without asking | A worker stand-in that stops writing gets one notice after 10 minutes on the server's clock, and no second one in that turn. A worker that is stopped with `stop_worker` gets the notice that it stopped. |
| T5 | The server enforces the tools' rules | A lead cannot act on another lead's worker. A level above the lead's is refused. A call with the secret of an ended start, and a call on a link that is not current, are refused. A repeated call identifier returns the first reply, and only one worker exists. A worker's session has no MCP server `lgtm`. |
| T6 | A role file replaces the shipped instructions | A builder file in the replacing folder reaches the next builder's session. An oversized file and a link in its place fall back to the shipped text. |
| T7 | The owner sees and talks to each worker | In the browser, each worker appears under its project in the tree and in the command center. The owner opens a worker's thread, sends a message, and the answer appears. |
| T8 | All of them, for real | On the deployed stack with the real Claude Code, the owner gives a lead a goal that asks for one builder on a new branch and one reviewer. Both appear and work. The lead reports their results after it heard that they finished. |

T8 is the owner's own check.

### Room for sprints 8 to 10

- **Sprint 8, Codex.** The tool server is a child process with standard input and output, which every harness of ACP accepts. Sprint 8 checks how Codex's adapter receives it and how Codex allows its tools. Codex advertises steering, and the runner's rule for a harness without steering stays for any harness that lacks it.
- **Sprint 9, a worktree per worker.** Every worker gets a worktree, with or without a branch from its lead, and finished worktrees are removed. The table of holds and the shared claim of sprint 7 remain for a worker that reads the lead's checkout. **A notice of an agent lost in a client restart** uses the notices of sprint 7 for a lead, and the bell for the owner.
- **Sprint 10, the everyday service.** The tools, the notices and the role files are what the owner needs to build LGTM Studio from inside it. Sprint 10 adds no part of this design.

### Choices of sprint 7 for the owner to confirm

1. The tool server runs beside each agent, started by the harness from the client's program, and relays to the server over the link. The server offers no tool server over the network.
2. Only a lead has LGTM Studio's tools in sprint 7. A worker has none, and talks to its lead only through its answers and the notices.
3. Five tools: `start_worker`, `message_worker`, `read_worker`, `stop_worker` and `list_workers`.
4. A worker runs on its lead's machine and in its lead's repository.
5. A worker's level is at most its lead's, and "Automatic review" when the lead names none.
6. A notice of a finished turn carries the first 4 kibibytes of the worker's answer.
7. A worker stalls after 10 minutes without output in a turn, and the lead hears of it once in that turn. The stall watch of the old engine also woke the worker; sprint 7 does not.
8. The role files live in a folder that the server's settings name. A role file replaces the shipped file whole. Composed instructions are at most 32 kibibytes.
9. Instructions reach Claude Code as an addition to its system prompt, and not as part of the first message.
10. A worker without a branch shares its lead's checkout. A worktree stays after its worker ends, until sprint 9.
11. Workers are named "Builder 1", "Test writer 1", "Reviewer 1", counted within a project.
12. Five visible changes: workers in the tree; workers in the command center; a worker's thread with a composer; notices in the lead's thread; the sender of a message from an agent. The sentences are proposed copy, shown to the owner before the website is built.

## Sprint 8: Codex beside Claude Code

The owner decided on 2026-11-30 to build Codex before the other harnesses, and without a plan document.
Steering, "Resume" and a permission request from Codex are not part of this step.

### Codex

**The adapter.** The ACP adapter for Codex is published by the Agent Client Protocol project as `codex-acp`.
Its newest release on 2026-11-30 is 2.12.1, of 2026-11-26.
It is published only as an npm package, which holds one JavaScript file and no program for any platform.
That file needs Node, and it needs a Codex program.

The client therefore pins three archives, and it checks each archive and the one file it uses by its SHA-256 hash:

| Part | Release | Source |
|---|---|---|
| The adapter | `codex-acp` 2.12.1 | The npm registry |
| Codex | 0.172.0, the version that the adapter requires | OpenAI's release page of Codex |
| Node | 26.13.1, the newest long-term support release that is at least two weeks old | The download site of Node |

Pins exist for Linux on amd64 and on arm64 with the GNU C Library, and for macOS on arm64.
Linux with only musl and macOS on Intel have no pin, because Node publishes no official build for musl, and because the owner named these three platforms.
Node runs the adapter's file, and the adapter runs the pinned Codex through the variable `CODEX_PATH`.
The client never runs a Codex from the machine's search path.
`DescribeHarness` installs all three parts, and `StartAgent` only finds them, as for Claude Code.

**Describing Codex.** The runner reads Codex's modes, models and efforts as for Claude Code.
The description keeps only the four modes of the table below.
Permission profiles from the owner's Codex configuration are not offered.
A description that is signed in must offer the mode `agent`, which is the level "Automatic review".

**The five permission levels on Codex.**

| Level | Mode of Codex | Exact |
|---|---|---|
| Read only | `read-only` | No |
| Ask before every change | `read-only` | Yes |
| Edit files without asking | `workspace-write` | No |
| Automatic review | `agent` | Yes |
| Full access | `agent-full-access` | Yes |

Codex has no mode that refuses a change without asking.
Its mode `read-only` asks before every change, so it serves the level "Ask before every change" exactly.
For the level "Read only" it is not exact: the runner refuses every request until sprint 7, so a lead is read only today, but an approved request will be able to write.
The mode `workspace-write` writes files in the repository without asking, as `acceptEdits` does.
It is not exact, because Codex also runs commands inside its sandbox without asking, where Claude Code asks.

**The proof of a turn.** The adapter of Claude Code reports the folder, the tool servers, the plugins and the skills at the start of every turn, and the runner checks that report.
The adapter of Codex sends no such report.
A turn of Codex is therefore proved when its prompt is written.
The runner cannot confirm from Codex itself that a session runs in the held folder or that it is clean.
It relies on the folder that `session/new` names and on the guard's working directory.

**A clean session.** The client controls these:

- `session/new` names no tool server.
- The adapter gets the short list of environment variables of every adapter, and three more: `CODEX_PATH`, `NO_BROWSER` and `CODEX_CONFIG`. No key of an application programming interface (API) from the client's environment reaches it.
- `CODEX_CONFIG` sets `notify` to an empty list, so no command of the owner runs after a turn.
- `CODEX_CONFIG` sets `project_doc_max_bytes` to 0, so Codex reads no `AGENTS.md` of the repository, as Claude Code reads no `CLAUDE.md`.

The client cannot control these, as long as Codex uses the owner's own Codex folder, which holds the sign-in:

- Codex reads the owner's configuration file. It merges its tables key by key, so an override cannot remove the owner's tool servers, hooks, skills or permission profiles.
- Codex reads the owner's own `AGENTS.md` in that folder.
- Codex writes the session's history into that folder, so the session appears in the owner's list of Codex sessions.

A private Codex folder for the client would remove all three, and it would also remove the sign-in.
A copy of the sign-in would drift from the original when Codex renews its token.
This choice waits for the owner. The sign-in that the server holds, first in the work after the move (order of 2026-11-30), is the natural moment to make it.

## Sprint 9: several workers at once

The owner decided on 2026-11-30 that sprint 9's goal is this: several workers build at once, and no agent is lost without the thread saying so.
This section was written on 2026-12-01 against the code of sprints 6 to 8 as built, and it was not reviewed.
The sign-in that the server holds is not part of sprint 9. The order of 2026-11-30 places it first in the work after the move.

### What the owner sees at the end of sprint 9

- A lead starts two builders in the same turn. Each works in a worktree of its own, on a branch of its own, and neither sees the other's uncommitted files. The lead's checkout stays as it was.
- A lead that names no branch gets a branch that the server chose, and the tool's answer names it.
- A lead can still ask for a worker that works in its own checkout, beside it, as in sprint 7.
- When a worker stops or fails, its worktree folder is removed when it holds no uncommitted change. Its branch and its commits stay. A worktree with uncommitted changes stays where it is.
- When a restart of the client ends agents, the bell names them, one entry for each project, for 24 hours or until they are resumed. Each lost agent's thread says that the client restarted, as in sprint 5.
- When the owner resumes a lead that the restart ended, the lead first hears which of its workers the restart ended.
- A kill of the client's whole process group no longer leaves the machine unable to reconnect. This closes issue 1804.

### A worktree for every worker

The rules build on "A worker's folder" of sprint 7, and they change its first row.

| The lead's call | Where the worker runs | What holds a folder |
|---|---|---|
| A branch | In a new worktree on that branch, as in sprint 7. | The worktree is the worker's alone. |
| No branch | In a new worktree on a branch that the server chooses. | The worktree is the worker's alone. |
| The lead's checkout | In the lead's folder, beside the lead, as a worker without a branch did in sprint 7. | The worker's start holds the lead's folder beside the lead, in the table of holds, with the shared claim of sprint 7. |

- `start_worker` gains the choice "in the lead's checkout". A call that names a branch and this choice is refused, because a worker in the lead's checkout makes no worktree.
- The server chooses a branch of the form `lgtm/<role>-<number>-<six characters>`, for example `lgtm/builder-1-3fa9c2`. The role and the number come from the worker's name. The six characters are the last six hexadecimal digits of the worker's identifier, so two projects on one repository never choose the same branch.
- The server stores the chosen branch as the worker's branch. From then on it is treated as a branch that the lead gave: it is checked against the branches of living workers, it reaches `StartAgent.worktree_branch`, and `read_worker` returns it.
- `start_worker` answers with the worker's branch, so the lead knows where the work will be.
- The runner makes the worktree as in sprint 7, from the commit that the lead's checkout holds at that moment. The worktree's folder is named after the agent, so a later start of the same worker finds the same path.
- **The runner makes and removes the worktrees of one repository one at a time.** Git's own locks would otherwise refuse one of two calls that run together, and the start would fail with "worktree refused". The runner keys this order by the repository's common Git folder.

### A finished worktree is removed

- The runner removes a worker's worktree when a start of that worker ends: by a stop, by a failure, or in the recovery after a restart of the client. It also removes a worktree that a start made before that start failed.
- It removes the worktree after the agent's process group is proven gone, and before it numbers the start's report `AgentEnded` or `AgentStartFailed`, so the report can say what happened. The start's claim on the worktree lasts until then, so no other start can claim the folder during the removal.
- The runner removes only a folder that is its own: the folder `worktrees/<agent>` in the client's workspace, and only when Git lists it as a worktree of the same repository.
- It runs Git's removal of a worktree without the option that forces it. Git then refuses a worktree with a changed or an untracked file, and the worktree stays. Files that the repository ignores, such as installed packages and build output, do not keep a worktree.
- The runner never deletes a branch. The worker's commits stay on its branch after its folder is gone.
- A removal that takes longer than 30 seconds is abandoned, and the worktree is treated as kept.
- The report says whether the worktree was removed. The server then clears the worker's worktree path. A kept worktree keeps its path, so the website and `read_worker` show where it is.
- A worker whose worktree was removed can be resumed. The server finds no stored worktree path and sends `StartAgent.worktree_branch` with the stored branch, as `resumeFolder` already does for a worker whose first start reported no worktree. The runner makes the worktree again at the same path, on the branch, which now exists. Claude Code finds its saved session again, because it keys a session by the folder in which it ran.
- A kept worktree stays until a later start of the same worker ends with a clean worktree. Removing kept worktrees by hand waits for the views Files and Git.

### An agent lost in a restart of the client

A restart of the client ends every agent of the machine. Sprint 5 already fails each of them with "client restarted", and puts a note into its thread.
Sprint 7 already tells a lead of a worker that failed.
Sprint 9 makes three things true that were only true by chance or not at all.

**The lead hears of each lost worker after it is resumed.**
The restart ends the lead together with its workers, because a worker runs on its lead's machine.
The notice of a worker therefore finds a lead that is final, and it waits, as sprint 7 decided, until the owner resumes the lead.
The danger is the order inside the write of `RunChanged`. A notice that reached a lead that was still `working` in that write would be stored as a message of the old start, and then be withheld when the lead fails a moment later. The lead would never hear it.
Today this does not happen only because a lead's identifier sorts before its workers' identifiers.
**Rule: `RunChanged` fails every lost agent of the machine first, and only then passes the changes of the workers to the notices.** A notice then always finds its lead final, and waits.
When the owner resumes the lead, the waiting notices are delivered after the carry-on message, in the order in which they were stored, as in sprint 7.

**The owner sees the lost agents on the bell.**
The server marks the time at which a restart ended an agent.
An agent counts as lost in a restart when the server fails it with "client restarted", or when its start fails with "start interrupted", because a start is interrupted only when the client's process died.
A resume clears the mark.
The website lists on the bell every agent with this mark from the last 24 hours, one entry for each project.
The entry names the machine, the project and how many agents it lost, and selecting it opens the project's lead column.
The entry leaves the bell when every agent of the project that it names was resumed, or after 24 hours. There is no call to dismiss it.

**A kill of the client's whole process group leaves the machine able to reconnect.** This is issue 1804.

### Issue 1804: the supervisor of a guard leaves the client's process group

Today the client starts each agent's supervisor in its own process group, the client's.
The supervisor starts the guard in a new process group, and the guard starts the adapter.
A signal to the client's whole group kills the supervisor with the client, and the guard and the agent live on.
The next client finds the guard's record with no proof that the group ended, refuses to connect, and exits.

The design keeps the rule that only the supervisor signals the group that it started.

1. **The supervisor runs in a process group of its own.** The client starts it as a leader of a new group, as it already starts the guard. A signal to the client's group then no longer reaches it.
2. **The supervisor already ends the agent when its client dies.** The client's end of the control pipe closes, the supervisor sees the pipe close, ends the guard's group, writes the proof that the group is gone, and releases the lease. The next client then finds the proof and reports the start as ended with "client restarted".
3. **The next client may prove a group gone by counting its members.** When the guard's leader is gone and no process of the machine belongs to the recorded group any more, the next client writes the proof itself. This covers a kill of every process at once, such as a service manager's kill of the whole service. A group whose number a new process reused still has members, so it is never taken as gone. The next client never sends a signal.
4. **What is left is named in the client's output.** When the supervisor is gone and the recorded group still has a member, the client writes one line before it exits: an earlier agent of this machine still runs, with the agent, the start and the number of the process group. The client then exits as today, and the folder stays held. This happens only when the supervisor alone was killed, for example by a person.

### Link revision 4 in sprint 9

Nothing has shipped, so revision 4 is amended in place, as it was for `StartAgent.opening_turn`.

| Change | What it carries |
|---|---|
| `AgentEnded` gains `bool worktree_removed = 6` | True when the runner removed the worktree of this start's agent before this report. False when the start had no worktree of its own, or when the worktree was kept. |
| `AgentStartFailed` gains `bool worktree_removed = 6` | The same, for a worktree that the start made before it failed. |
| `StartWorkerRequest` in `tools.proto` gains `bool in_lead_checkout = 8` | True for a worker that works in its lead's checkout with the lead's claim. It may not be combined with `branch`. When it is false and no branch is named, the server chooses a branch. |
| `StartWorkerResult` in `tools.proto` gains `optional string branch = 3` | The branch of the worker's worktree, whether the lead named it or the server chose it. Absent for a worker in the lead's checkout. |
| Comments | `StartAgent` says that every worker start, except one in the lead's checkout, carries `worktree_branch` or names a stored worktree. `ReadWorkerResult.folder` is empty when the worker's worktree was removed. The header of `tools.proto` names the server's branch. |

The numbers are the next free ones today. If other work takes one first, the Contract team takes the next free number.

### The public interface in sprint 9

| Change | What it does |
|---|---|
| `Agent` gains `optional google.protobuf.Timestamp lost_at = 24` | The server time at which a restart of the client ended the agent. Absent otherwise. A resume clears it. |

No call is added.
`Agent.branch` now holds the server's branch as well. `Agent.worktree_path` is absent once the worktree was removed.

### The server in sprint 9

- **The Agents part** chooses a branch for a worker without one, accepts the choice "in the lead's checkout", and answers `start_worker` with the branch. It applies `worktree_removed` of both reports, and clears the stored worktree path. `read_worker` returns an empty folder for a worker without a worktree path, instead of the lead's folder.
- **The Agents part** keeps the time of a loss: it sets it in `RunChanged` and when a start's outcome is "interrupted", clears it in `ResumeAgent`, and publishes it on the agents watch. `RunChanged` fails every lost agent before it passes any change of a worker.
- **The Teams part** passes the new field of `start_worker` and returns the branch. The shipped instructions of the lead say that each worker gets its own worktree and branch, and when to ask for the lead's checkout.
- **The Link part** needs no change. The two new fields of the reports travel inside the reports that it already delivers to the Agents part.

### The client in sprint 9

- **The runner** offers the choice "in the lead's checkout" in the schema of the tool `start_worker`, and returns the branch in the tool's answer.
- **The runner** makes and removes the worktrees of one repository one at a time.
- **The runner** removes a worker's worktree at the end of each of its starts, also in the recovery after a restart, and says so in the report.
- **The guard** starts the supervisor in a process group of its own. The recovery proves a group gone by counting its members, and names a group that still runs in the client's output.

### The website in sprint 9

- The bell lists the agents lost in a restart, one entry for each project, above the failed requests of sprint 4. Selecting the entry opens the project's lead column.
- The command center and the page of a worker show no worktree path once the worktree was removed. They already show the branch.

The bell's sentences are proposed copy, and they are shown to the owner before the website is built.

### Work items of sprint 9

The rule of 2026-11-30 holds: each item is built from this design, its builder writes the few tests it needs first, and one reviewer of the other vendor checks it.
"Starts after" names the only items that an item waits for.

| Item | Side | What it builds | Files it may edit | Starts after |
|---|---|---|---|---|
| K-9 | Contract | The amendment of link revision 4 and the field of the public interface, with the generated code. | `src/contracts/proto/lgtm/link/v1/agents.proto`, `src/contracts/proto/lgtm/link/v1/tools.proto`, `src/contracts/proto/lgtm/v1/agents.proto`, the generated code under `src/contracts/gen/` | Nothing |
| S9-1 | Server | A worktree for every worker: the server's branch, the lead's checkout on request, the branch in the answer, the applying of `worktree_removed`, the empty folder of `read_worker`, and the lead's instructions. | `src/server/internal/agents/workers.go`; in `src/server/internal/agents/reports.go`, `ApplyAgentEnded` and `ApplyAgentStartFailed`; `src/server/internal/teams/tools.go`; the lead's file in `src/server/internal/teams/roles/shipped/` | K-9 |
| S9-2 | Server | The time of a loss and the order inside `RunChanged`. | In `src/server/internal/agents/reports.go`, `RunChanged`; `src/server/internal/agents/settlement.go`; `src/server/internal/agents/resume.go`; `src/server/internal/agents/collection_watch.go`; a new `src/server/internal/agents/migrations/0008_lost_at.sql` | K-9, and S9-1 for `reports.go` |
| C9-1 | Client | Worktrees in the runner: the tool's new choice and its answer, the order of worktree operations, and the removal at the end of a start and in the recovery. | `src/client/internal/runner/worktree.go`, `src/client/internal/runner/tools.go`, the release and `Recover` in `src/client/internal/runner/runner.go` | K-9 |
| C9-2 | Client | Issue 1804: the supervisor's own process group, the proof by counting, and the line in the client's output. The issue moves to `docs/issues-closed.md`. | `src/client/internal/runner/guard.go`, `src/client/internal/runner/guard_journal.go`, `src/client/internal/runner/guard_census.go`, `src/client/internal/runner/guard_linux.go`, `src/client/internal/runner/guard_darwin.go`, the error that `Recover` returns in `src/client/internal/runner/runner.go`, the call of `Runner.Recover` in `src/client/internal/link/session.go`, `docs/issues.md`, `docs/issues-closed.md` | C9-1, for `runner.go` |
| W9-1 | Website | The lost agents on the bell, and no worktree path after its removal. | `src/frontend/src/app.tsx`, `src/frontend/src/server/agent-records.ts`, `src/frontend/src/server/sync.ts`, `src/frontend/src/texts/en.json`, new files in `src/frontend/e2e/` | K-9 |
| X9-1 | Stack | The paired checks of sprint 9. Check T1 of sprint 7 asks for the lead's checkout, because a worker without a branch now gets a worktree. | New files `src/linktest/sprint_nine_*_test.go`; in `src/linktest/sprint_seven_tools_test.go`, the arguments of check T1; the stand-in in `src/linktest/` | K-9 |

No item edits the routes, the hooks of `src/server/internal/app/`, or the Link part. `RunChanged`, the settlement of `StartAgent` and the agents watch are already registered, and sprint 9 changes only what they do.

### How sprint 9 is proven done

The paired checks run the real server and the real client against a real PostgreSQL, with the stand-in for the harness and a real Git.

| Check | Outcome | What is observed |
|---|---|---|
| N1 | Several workers build at once | A stand-in lead calls `start_worker` twice in one turn, without a branch. Both workers start, each in its own worktree on a branch of the form `lgtm/builder-<number>-<six characters>`, made from the lead's commit, and each answer names its branch. Each worker writes a file of the same name with different text. Each worktree holds only its own file, and the lead's checkout holds neither. |
| N2 | Several workers build at once | A worker with `in_lead_checkout` starts in the lead's folder and shares the lead's claim. A call with both a branch and `in_lead_checkout` is refused. |
| N3 | A finished worktree is removed | A worker that committed its work is stopped. Its worktree folder is gone, its branch holds the commit, and `Agent.worktree_path` is absent. The owner resumes it, and the stand-in receives a resume of its session in a worktree at the same path. A second worker that leaves an untracked file is stopped, and its worktree and path stay. |
| N4 | A lost agent is named | The client is killed in the middle of a turn of a lead with two workers. After the restart all three are `failed` with "client restarted" and carry `lost_at`. Before the resume, the lead's session receives nothing. After "Resume", the lead's session receives the carry-on message, and then one notice for each worker, in order, and no notice is marked as not delivered. The clean worktrees are removed in the recovery. |
| N5 | A lost agent is named | In the browser, the bell shows one entry for the project after the restart. Selecting it opens the lead's column. After the lead and both workers are resumed, the entry is gone. |
| N6 | A kill of the client's process group leaves the machine able to reconnect | The client's whole process group is killed with SIGKILL while a worker runs. The agent's group ends within the supervisor's cleanup budget, the next client connects, and the agents are `failed` with "client restarted". When every process of the client and of the agent is killed at once, the next client proves the group gone by counting, and connects. When only the supervisor and the client are killed, the next client writes the line that names the agent, the start and the group, and exits. |
| N7 | All of them, for real | On the deployed stack with the real Claude Code, the owner gives a lead a goal that needs two builders at once. Both work in their own worktrees. The owner restarts the client service in the middle of their work. The bell names the lost agents. The owner resumes the lead, which reports which workers the restart ended. |

N7 is the owner's own check.

### Choices of sprint 9 for the owner to confirm

1. A worker works in its own worktree unless the lead asks for its checkout. The lead's checkout is the exception, not the default.
2. The server chooses a branch for a worker without one, of the form `lgtm/<role>-<number>-<six characters>`.
3. A worktree is removed when a start of its worker ends, and only when it holds no changed or untracked file. The removal is never forced, and no branch is ever deleted. A kept worktree stays until a later start of the same worker ends clean.
4. A resume of a worker whose worktree was removed makes the worktree again at the same path, on its branch.
5. An agent counts as lost in a restart when it failed with "client restarted" or "start interrupted".
6. The bell shows lost agents for 24 hours, one entry for each project, until they are resumed. There is no action to dismiss an entry.
7. The lead hears of its lost workers after the owner resumes it. The lead gets no tool to resume a worker in sprint 9. It starts a new worker, or the owner resumes the old one.
8. For issue 1804, the supervisor moves into a process group of its own, and the next client may prove a group gone by counting its members. The next client never signals a group that it did not start. When the group still runs, the client names it in its output and exits, as today.
9. One visible change: the lost agents on the bell. Its sentences are proposed copy, shown to the owner before the website is built.

## Sprint 10: the everyday service

The owner decided on 2026-11-30 that sprint 10's goal is the move: the owner builds LGTM Studio from inside LGTM Studio, on the Go server and the Go client.
This section was written on 2026-12-01 against the code at commit `d3870dca`, and it was not reviewed.
It walks the owner's day on this repository in order, and it keeps only the gaps that block that day or seriously hurt it.
Every other gap goes to the list "After the move" at the end of this section, under the part of the work after the move that it belongs to.

### What already carries the day

These parts exist at commit `d3870dca`, and sprint 10 does not change them.

- `deploy/stack-service.sh` installs the stack as a systemd user service, updates it with a backup first, takes a backup, restores one, and installs the client. The stack and the client start with the computer.
- The website is reached from a laptop over a Secure Shell (SSH) port forward of the stack's two loopback ports. The second port serves Hypertext Transfer Protocol Secure (HTTPS) with HTTP/2, so several tabs keep all their watches.
- A project starts with a Claude Code or a Codex lead. The lead starts workers with LGTM Studio's tools, each in its own worktree on its own branch, and it hears when they finish.
- The owner reads each worker's thread, writes to it, stops it and resumes it. A message steers a running turn.
- A restart of the server keeps the agents running, and their output arrives once (check A8 of sprint 5). A restart of the client or of the computer ends the agents, the bell names them, and "Resume" continues each conversation (sprint 9).
- The shipped instructions of the lead tell it to read the repository's own instructions file first. The agents of this repository therefore follow `AGENTS.md`, although the runner gives Claude Code no setting source and gives Codex no project file.

### The gaps that block the day

The day was walked through the code, the deploy scripts, `docs/website-checklist.md` and the open issues.

| Step of the day | Gap | Why it blocks or hurts |
|---|---|---|
| 1. Install a client | The Machines page does not show a machine that the installer joined, so the owner cannot approve it (issues 1846 and 1817). | The installer's own guide cannot be followed. On 2026-11-30 the orchestrator approved the owner's machine through the server's interface instead. |
| 1. Update | `deploy/stack-service.sh update` replaces the server and the website, and leaves the client as it was. | Any change of the link makes the server refuse the older client, and the machine stays offline until the owner remembers a second command. Building LGTM Studio inside LGTM Studio changes the link often. |
| 1. Back up | A backup is taken only by hand, or before an update. | The records of the agents' work exist only in the stack. Nothing takes a backup on a day without an update. |
| 2. Reach from a phone | The web server answers only loopback names and refuses every other name with status 421. The server refuses to start when an HTTPS origin with another host is listed beside the plain loopback address. | A phone cannot use an SSH forward in practice, so the website cannot be reached from a phone at all, even through a proxy of the owner's. |
| 2. The website on a phone | With the Go server the sidebar shows Terminal and Usage, which have nothing behind them, and no link to Machines (issue 1847). | The owner looked for the machine on the phone on 2026-11-30 and did not find it. |
| 3. Start a project | The New project dialog sends the level "Automatic review" and offers no other. The runner refuses every permission request except the calls of LGTM Studio's own tools, and permissions come after the move. | A harness that asks before a command gets a refusal, and the turn goes on without the command. Which steps of this repository's work ask is not known yet. Codex's own sandbox in its mode `agent` is expected to keep a worker from the network, from Docker and from the common Git folder of its worktree. Then a Codex worker could not commit, run the Go tests against PostgreSQL in Docker, or push. A worker's level is at most its lead's, so the lead's level decides for the whole team. |
| 3. Build, test and push | An agent receives only the search path, the home folder, the user, the shell, the language, the terminal, the temporary folder and the time zone of the client's service. It gets no SSH agent socket, no runtime folder of the user and no session bus. | This repository's remote is reached over SSH. A key that lives in an SSH agent, and a GitHub sign-in kept in the system's keyring, are then out of an agent's reach. The lead cannot push its branch or open the pull request that ends its build loop. |
| 3. Several workers | The client's default limit is four agents on a machine. The setting `agent_limit` exists in the client's settings file, and neither the installer nor the guide names it. | A lead with a test writer, a builder and a reviewer fills the machine. A second builder is refused. |
| 3. The services under the agents | Nothing tells an agent that LGTM Studio's own services run its machine. An agent of this repository can run `deploy/stack-service.sh`, `deploy/install-client.sh` or a restart of a user service as part of a check. | The command would end the agent, its lead and its team, or install the owner's everyday stack from a worker's worktree. |

### What the owner sees at the end of sprint 10

- The owner installs or updates the stack and the client of this computer with one command.
- A machine that the installer joined appears on the Machines page, and the owner approves it there.
- The owner opens the website on a phone through a proxy on the same computer, signs in, and reads and steers the leads there. With the Go server, the sidebar links Machines and shows no item that has nothing behind it.
- The owner chooses the permission level of a project's lead in New project.
- An agent of this repository commits in its worktree, runs the Go tests against PostgreSQL in Docker, and pushes its branch, on a level that the owner chose.
- The owner's whole day on this repository runs inside LGTM Studio. That is the move.

### Rules of sprint 10

**A public name for the website.**

- The stack gains one setting, `LGTM_WEB_PUBLIC_ORIGIN`, in its settings file. It is an HTTPS origin, such as `https://studio.example.net`, with a host name and an optional port. It is empty by default.
- The stack still publishes its ports on the loopback address only. A proxy on the same computer, which the owner runs, ends the encryption toward the phone with a certificate that the phone trusts, and forwards to one of the two loopback ports.
- The web server accepts the public host name on both loopback listeners, as it accepts `127.0.0.1` today. Every other name is still refused with status 421.
- The server treats the public origin as an origin of the stack itself. A listed HTTPS origin with any host, beside the plain loopback address, gets the same secure cookie with the strict same-site rule that the HTTPS loopback origin gets today. An origin that is not listed is refused as today.
- The stack never asks for a public certificate, and it never publishes a port beyond loopback. Both stay the owner's proxy's work, by the decision of 2026-11-04 that the website supports only HTTPS and loopback, and that the owner sets up the HTTPS proxy.

**The permission level of a lead.**

- New project offers the five levels. The default stays "Automatic review".
- The agent's record on the website already carries its level. A worker's level stays at most its lead's, and "Automatic review" when the lead names none, as sprint 7 decided.

**What an agent's environment holds.**

- The runner adds `XDG_RUNTIME_DIR` and `DBUS_SESSION_BUS_ADDRESS` from the client's service, when the service has them. A systemd user service has both, and a keyring and a socket of the user live there.
- The client's settings file gains `agent_environment`, an object of names and values. The runner adds each pair to the environment of every agent.
- A name is refused when it is `PATH` or `HOME`, when it is the variable of the tools' secret, or when it starts with `LGTM_`, `CLAUDE_`, `CODEX_`, `ANTHROPIC_` or `OPENAI_`. The runner keeps the harness's own variables and keys of an application programming interface away from the agent on purpose, since sprint 5. A client whose settings hold a refused name does not start, and it says which name.
- At most 32 pairs are allowed. A value is at most 4 kibibytes and holds no NUL byte.
- The installer gains `--agent-env NAME`, which copies the value of `NAME` from the installing shell into the settings, and `--agent-limit N`, which writes `agent_limit`. An update keeps both.
- The value of an SSH agent socket in a remote shell disappears when that shell ends. The guide therefore names a socket that lasts, such as the SSH agent of the user's service manager, for `SSH_AUTH_SOCK`.

**One update for the stack and its client.**

- `deploy/stack-service.sh update` updates the installed client of this computer after the new server answers. `--no-client` leaves the client as it is.
- An update of the client restarts it. The restart ends every agent of the machine, the bell names them, and the owner resumes them, as sprint 9 built. The command prints this before it starts the client's update.

**No backup by a timer.**

- The owner decided on 2026-12-01 that no timer takes a backup. A backup is taken by hand, or before an update, as before sprint 10, and an old backup is removed by hand.
- An update or a removal of the stack disables and removes a backup timer that an earlier build of sprint 10 installed.

**One rule on the services in every role's instructions.**

The four shipped files of instructions gain one rule: LGTM Studio's own services run the machine of the agent. An agent never installs, updates, restarts or stops them, and asks its lead or the owner instead. A replacing role file of the owner's replaces this rule with the rest of the file.

### The contract in sprint 10

Sprint 10 changes neither the link nor the public interface.
The website approves a waiting machine with the existing `ApproveClient` and removes it with the existing `RemoveClient`. `WatchClients` already reports a waiting machine.
`CreateProjectRequest` already carries a permission level, and the server already accepts all five.

### Work items of sprint 10

The rule of 2026-11-30 holds: each item is built from this design, its builder writes the few tests it needs first, and one reviewer of the other vendor checks it.
"Starts after" names the only items that an item waits for.

| Item | Side | What it builds | Files it may edit | Starts after |
|---|---|---|---|---|
| S10-1 | Server | The public origin: a listed HTTPS origin with any host, beside the plain loopback address, is an origin of the stack, with the secure strict cookie. | `src/server/internal/auth/origin.go` and its tests in `src/server/internal/auth/` | Nothing |
| S10-2 | Server | The rule on the services in the four shipped files of instructions. | `src/server/internal/teams/roles/shipped/` | Nothing |
| C10-1 | Client | The agent's environment: the two variables of the service, the setting `agent_environment` with its refusals and limits. | `src/client/internal/config/config.go`, `guardEnvironment` in `src/client/internal/runner/guard.go`, `runnerEnvironment` in `src/client/internal/app/client.go`, and their tests | Nothing |
| W10-1 | Website | Waiting machines on the Machines page with their name, an approval that takes a name, and a removal; the sidebar of the Go server with Machines and without Terminal and Usage. Issues 1846, 1817 and 1847 move to `docs/issues-closed.md`. | `src/frontend/src/server/sync.ts`, `src/frontend/src/screens/service.tsx`, `src/frontend/src/app.tsx`, `src/frontend/src/texts/en.json`, new files in `src/frontend/e2e/`, `docs/issues.md`, `docs/issues-closed.md` | Nothing |
| W10-2 | Website | The permission level in New project. | `src/frontend/src/dialogs.tsx`, `src/frontend/src/project-lead.tsx`, `src/frontend/src/texts/en.json`, new files in `src/frontend/e2e/` | W10-1, for `en.json` |
| X10-1 | Stack | The public name: `LGTM_WEB_PUBLIC_ORIGIN`, its host on both loopback listeners, its origin in the server's list, and the guide's section on a phone. | `deploy/Caddyfile`, `deploy/compose.yaml`, `deploy/example.env`, the template of `stack.env` in `deploy/stack-service.sh`, `deploy/README.md`, new files under `deploy/test/` | S10-1, for its check |
| X10-2 | Stack | The update of the client in `update`, and the installer's `--agent-env` and `--agent-limit`. | `deploy/stack-service.sh`, `deploy/install-client.sh`, `deploy/README.md`, new files under `deploy/test/` | X10-1, for `deploy/stack-service.sh` and `deploy/README.md`; C10-1, for the setting's name |
| X10-3 | Stack | The paired check of the agent's environment with the stand-in. | New files `src/linktest/sprint_ten_*_test.go`, the stand-in in `src/linktest/` | C10-1 |

No item edits the Agents part, the Projects part, the Link part or the runner's handling of a session.

### How sprint 10 is proven done

| Check | Outcome | What is observed |
|---|---|---|
| E1 | A machine that the installer joined is approved on the website | In the browser against a real server, a client that joined with a token of `lgtm-server join-token` appears on the Machines page as waiting, with its name. The owner approves it under a name, and it comes online. A second waiting machine is removed, and it leaves the page. |
| E2 | The website is reached under a public name | On a private stack with `LGTM_WEB_PUBLIC_ORIGIN` set, a browser with the size of a phone reaches the public name through a stand-in proxy on the same computer. It signs in, receives the secure cookie, opens every watch and sends an action. A request with an unlisted host gets status 421. A request with an unlisted origin is refused. |
| E3 | The sidebar of the Go server | On the size of a phone and of a laptop, with the Go server, the sidebar links Machines and shows neither Terminal nor Usage. |
| E4 | The owner chooses the lead's level | New project with "Full access" starts a lead whose `StartAgent` carries that level. A worker that the lead starts without a level gets "Automatic review". |
| E5 | One update | On a private stack with an installed client, `update` replaces the server, the website and the client. The machine comes back online, and every project and agent record stays. |
| E6 | An agent's environment holds what the owner listed | The stand-in started by a real client sees `XDG_RUNTIME_DIR`, the session bus and a variable from `agent_environment`. It does not see a variable that is only in the service's environment. A client whose settings name `ANTHROPIC_API_KEY` does not start. |
| E7 | The work of this repository runs, for real | On a private stack, the orchestrator starts a real Claude Code lead and a real Codex lead on a clone of this repository, each at "Automatic review" and then at "Full access". Each starts a worker, and the worker commits in its worktree, runs `scripts/check-go.sh` and one package of the paired tests against PostgreSQL in Docker, and pushes its branch to a bare repository on the same disk. The result of each harness at each level is written into the guide. |
| E8 | The move | On the everyday stack, the owner installs and updates the stack and the client, approves the machine on the website, and opens the website from a laptop and from a phone. The owner adds a clone of this repository and starts a project. The lead starts workers that build at once in their worktrees, and the owner reads their threads, steers one, stops one and resumes it. The lead merges the workers' branches and opens a pull request. The owner restarts the server with an update, then the client, then the computer, and resumes what the bell names. |

E8 is the owner's own check. The owner's checks M9, T8 and N7 of sprints 6, 7 and 9 are part of it when they have not passed on their own.
Sprint 10 is done when E8 passes and the owner's work on this repository continues inside LGTM Studio.

### Choices of sprint 10 for the owner to confirm

1. A phone reaches the website through a proxy that the owner runs on the same computer. The stack accepts one public name and gets no public certificate of its own. Its ports stay on loopback.
2. New project offers all five levels, with "Automatic review" as the default. The recommendation for this repository is "Full access" for its leads until permissions and isolation exist, if check E7 shows that "Automatic review" stops a step of the day.
3. An agent receives the user's runtime folder and session bus. It receives any other variable only when the owner names it with `--agent-env`, such as `SSH_AUTH_SOCK` for a lasting SSH agent socket. The harness's own variables and keys of an application programming interface are refused.
4. `update` updates the client of this computer as well. The restart of the client ends the running agents, and the owner resumes them from the bell. Survival of a client restart comes with full survival after the move.
5. Decided on 2026-12-01: no timer takes a backup. A backup is taken by hand or before an update.
6. The repository in LGTM Studio is a clone of its own, in the client's repositories folder. It is neither the owner's working checkout nor the checkout of the stack's service. A clone holds one project at a time. A second project at the same time needs a second clone, until repositories in full.
7. The default limit of four agents on a machine stays. The installer's `--agent-limit` raises it for this computer.
8. The four shipped role files gain the rule that an agent never touches LGTM Studio's services.
9. Visible changes: waiting machines with their approval on the Machines page; Machines in the sidebar of the Go server, and no Terminal or Usage there; the level in New project. Their sentences are proposed copy, shown to the owner before the website is built.

### After the move

These gaps were found on the walk through the day. None blocks it. Each belongs to a part of the work after the move, in the order of 2026-11-30.

| Part after the move | Gap |
|---|---|
| 1. The sign-in that the server holds | A private Codex folder for the client, with issue 1850, items 1 and 3. Issue 1811, the sign-in to Claude Code on a Mac over a remote shell. |
| 2. Permissions | An approval on the website instead of the runner's refusal. Rules that always allow or always deny. A refused request shown as a request of the agent. |
| 3. Full survival | Agents that outlive an update or a restart of the client. The limits of the output buffer while the server is away. |
| 4. Cursor and Gemini | Both harnesses. |
| 5. Repositories in full | A clone made from the website. A worktree and a branch of a project's own, so that several projects share one clone. Following a repository by its remote. The removal of a kept worktree by hand. |
| 6. Extras of a conversation | Files and images in a message. Context usage, and a change of model, effort or account in a running conversation. Compaction by hand. |
| 7. The rest of the website | Home and Needs attention with the Go server. The views Files and Git, and a review of a merge. Usage and the owner's limits. A notice on the phone when a lead waits for the owner. A reload of an open tab after an update. The 73 lines of `docs/website-checklist.md` that no design names yet. |
| 8. The testing client | A client on a second computer, with the certificate pin away from loopback, which was never run. The client on macOS. |
| 9. Isolation | The agent's search path (issue 1841). An agent that can read another agent's secret of the tools. The values of `agent_environment`, which every agent of the machine receives. |
| 10. Guardrail files and harness settings | The repository's own instructions file and the harness settings as the harness reads them, in place of the lead's instruction to read the file. |

The open issues of tests that failed once (1823, 1838 to 1840, 1843 and 1848) do not touch the day, and they stay with the tests they name.


### The selection registry, added on 2026-12-01

The owner decided on 2026-12-01 that a lead launches every agent through one tool, with every detail in the call: which harness, which role, how demanding the task is, an optional model override, and the starting prompt. The tool is `start_worker`, and the server holds a registry that turns the complexity into a model and an effort.

- `StartWorkerRequest` gains `WorkerComplexity complexity = 9`, with the values low, medium and high. Unspecified means medium.
- When the lead names no model, the server chooses the model and the effort from the registry, by harness, role and complexity. It chooses only among the choices of the machine's latest description. When no entry of the registry is available on the machine, the adapter's default is used.
- A model or an effort that the lead names overrides the registry's choice of that part.
- `StartWorkerResult` gains `string model_id = 4` and `string effort_id = 5`: what the worker starts with, empty for the adapter's default.
- The registry ships as a file of the server, one ordered list of model and effort choices for each harness, role and complexity. Changing it from the website belongs to the later part on harness settings.
- Revision 4 is amended in place, because nothing has shipped.

## Open questions

1. Does the self-contained adapter work with the installed Claude Code and its sign-in, when the client runs as a service? The plan of the runner checks it first.
2. What becomes of a result that waits for an event when the client lost its buffer? The plan of the link for sprint 4 answers it before the contract is frozen.
3. Answered on 2026-11-30 by the section of sprint 6: a message to a working agent is steered into its turn through the adapter's steering method, and the runner holds it until the turn ends when a harness offers no steering.
4. The foundation design asks whether Claude Code applies its sandbox when it is driven through ACP. The design of the secrets of tools answers it.

## What waits for the owner

The owner approved the five visible changes of sprint 5 on 2026-11-28, so sprint 5 is planned.

One placement waits: whether a failed command of sprint 5 after a restore shows where it happened, as its section above proposes, or on the bell as well. The proposal is built until the owner answers.

The sections of sprints 6, 7, 9 and 10 each end with a list of choices for the owner to confirm. The items are built as proposed until the owner answers.
The fixed sentences of the new refusals and failures of sprint 5 are proposed copy and are shown to the owner before the website of sprint 5 is built.
