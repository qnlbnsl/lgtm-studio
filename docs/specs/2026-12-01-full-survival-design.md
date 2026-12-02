# Full survival of a restart: part 1 of stage 1

This document is a design.
It is part 1 of stage 1 of the work after the move, in `.plans/epics/go-rewrite/epic.md`, "The work after the move".
It was written on 2026-12-01 against the code at commit `5cf792ad`, and it was not reviewed.
Four other parts of stage 1 are designed at the same time, each in a file of its own. Their contract changes are merged by the orchestrator, so every field number below is written as "next free".

It builds on `docs/specs/2026-11-27-running-an-agent-design.md`, called "the running-an-agent design" here, and on `docs/specs/2026-11-28-server-authority-on-history-design.md`, called "the history design".

## Why this part exists

The owner decided on 2026-12-01 that stage 1 makes LGTM Studio good enough to retire Herdr and Herdr Synapse.
The owner works on several projects at once, and LGTM Studio is updated while it builds itself.
Herdr's panes survive such an update today.
Survival is therefore the first part of stage 1.

## What happens today

These facts were read in the code at `5cf792ad`.

- **A restart of the server keeps the agents running.** The client keeps its numbered reports in its buffer on disk while the server is away, and they arrive once after the reconnect. This is check A8 of sprint 5.
- **A restart of the client ends every agent of the machine.** The client process holds the standard input and output of each adapter. The adapter speaks the Agent Client Protocol (ACP) over them. When the client exits, the supervisor of each agent sees its control pipe close and ends the agent's process group. `RunChanged` on the server then fails every agent of the older run with "client restarted".
- **A service manager's stop of the client kills the supervisors as well.** The systemd unit `deploy/lgtm-client.service` uses the default kill mode, which kills every process of the service's control group.
- **A restart of the machine ends every agent.** The next client proves each recorded group gone and reports it ended with "client restarted".
- **An ended agent waits for the owner's "Resume".** Sprint 9 names the lost agents on the bell for 24 hours.
- **`deploy/stack-service.sh update` restarts the client.** Sprint 10 made the update cover the client, and the command says that the running agents end.

## What the owner observes when this part is done

- The owner runs `deploy/stack-service.sh update` while leads and workers work. The server and the client are replaced. No agent ends. A turn that was running goes on, its output arrives once and in order, and the threads show no note of a restart.
- The owner restarts the client's service by itself, or the client crashes. The same holds.
- Shortly after an update, each agent moves onto the new client program when its current turn has ended. The owner sees no note and no change of state for this.
- The owner restarts the computer. When the client is back, each agent that was working continues by itself, without "Resume". Its thread says that the machine restarted, and the agent's next turn begins with a fixed message from LGTM Studio. An agent that was idle is idle again, and its next message is answered in the same conversation.
- A message that the owner sent just before the restart of the computer, and that never reached the agent, reaches it after the automatic resume.
- The bell names an agent only when it could not be kept or resumed by itself, as in sprint 9.

## Decisions

| Date | Decision |
|---|---|
| 2026-12-01 | The owner ordered stage 1, with full survival of a restart as part 1. An update or a restart of the server, the client or the machine no longer ends an agent. Where a process cannot survive, the agent resumes by itself. |
| 2026-12-01 | The owner decided that a designer's additions are not approved by being in a design. The additions of this design are listed apart and are not in the work items. |

## The rules

### A keeper per agent holds the harness session, and it outlives the client

- **The supervisor of sprint 9 becomes the keeper.** The client already starts it as a leader of a process group of its own. From this part on, the keeper holds the standard input and output of the adapter, runs the agent's ACP session, and owns everything the runner does inside one session: turns, steering, cancellation, the output items and their positions, the details of tool calls, the fetch of the role instructions, and the local socket of LGTM Studio's tools.
- **The client keeps everything that spans agents or needs the link.** It keeps the claims on folders, the making and removal of worktrees, the order of worktree operations of one repository, the machine's limit of agents, the receipts of commands, the numbering of events, and the calls beside the stream.
- **The keeper no longer ends its agent when the client goes away.** It waits for a client to attach. It ends its agent as a stop does only after one hour without any client, so that an agent never runs on for ever after the client was removed.
- **The keeper and the client speak the keeper protocol** over a Unix socket in the client's state folder. The socket's folder is readable only by the user. The client proves itself with a secret that the keeper wrote into its journal, which only the user can read.
- **The keeper numbers nothing.** It keeps its reports in memory in order, each with a sequence number of its own, until a client says that it has written them into its buffer. It keeps at most 16 mebibytes of reports. When that is full, it stops reading the adapter's output, as the runner does today when the buffer is full. The agent then stands still, and no output is lost.
- **The client numbers the keeper's reports** into its event buffer with its own run. It writes the keeper's sequence number of the last report it took into the same write of its history file. A client that dies between the two therefore never takes a report twice.
- **The client writes `AgentEnded` and `AgentStartFailed` itself.** The keeper reports that the agent's process group is gone, with the reason. The client then removes a clean worktree, releases the claim, and numbers the report, as sprint 9 does.
- **The filter runs in the keeper.** The client gives the keeper its current list of secrets when it attaches and whenever the list changes. Text that the keeper takes while no client is attached is filtered with the list it last received.
- **The client's own end detaches.** A client that stops, by a signal or by its service manager, closes its keeper sockets and exits. It no longer ends any agent.
- **A deliberate end of every agent stays possible.** The owner's "Stop" on the website ends an agent. The removal of the client by `deploy/install-client.sh --remove` ends every agent of the machine through the client program's new role `end-agents`, before it removes the service.

### Commands across a restart of the client are answered once

The link's rule is that a new client process answers `interrupted` for a command that the older process began and did not finish.
For a command of an agent, the new process now asks the agent's keeper first.

- The client hands a command of an agent to its keeper only after its receipt says that the command began.
- The keeper remembers every command that it took during its life, with its outcome once it has one. It names them when a client attaches.
- **A command that the keeper took** is answered with the keeper's outcome. When the keeper has no outcome yet, the client waits for it, as it would have without the restart.
- **A command that the keeper never took** is handed to it now, because it never reached the agent. The receipt keeps it from running twice.
- **A command of an agent whose keeper is gone** is answered `interrupted`, as today.
- A result still waits for the events before it. The keeper sends a command's outcome after the reports that the command caused, on the same socket, so the order of the link holds.

### What the server does when the client process changes

- **`RunChanged` no longer fails the agents of the older run.** The inventory of held starts decides instead, in the write that applies it.
- **The inventory names a kept start.** A start whose keeper outlived the older client process, and which the reporting process has attached, is reported with `kept` set and with the reporting process's run.
- **The server adopts a kept start.** When the inventory reports a start of a `working` or `idle` agent as kept and living, with the run of the current stream, the server makes that run the agent's run. The agent's state, its active turn and its waiting messages stay as they are.
- **A start that is neither kept nor reported ends as today.** The client's recovery reports `AgentEnded` with "client restarted" for a keeper that is gone. The inventory fails a living agent whose start is absent with "process not reported".
- **The client sends the inventory before any report of a kept start.** The new process numbers `AgentStarts` before it takes the first report from any keeper, so every report of a kept start arrives with a run that the server has already adopted.
- **A notice waits while its lead belongs to an older run of the machine.** It is sent once the inventory adopts the lead, or after the lead's resume when the lead was lost. This replaces the order inside `RunChanged` that sprint 9 relied on.

### LGTM Studio's tools across each restart

- The local socket of the tools moves from the client into the keeper. The tools process, which the harness started, therefore keeps its connection across a restart of the client.
- **The keeper holds a tool call while no client is attached.** It sends the call to the client once one attaches.
- **The client holds a tool call while the server is away.** The budget of a call rises from 30 seconds to 10 minutes, for both the keeper's relay and the client's call beside the stream. A call keeps its call identifier across every try, so the server's receipt answers a repeated call with its first reply, and no second worker starts.
- The runner sets each harness's own time limit for a call of the Model Context Protocol (MCP) server `lgtm` above 10 minutes, where the harness has such a setting. The builder checks this on the pinned versions of Claude Code and Codex first.
- `GetStartInstructions` keeps the 120 seconds of a start. A start cannot begin while the server is away, because its command arrives over the link.

### A restart of the machine resumes the agents by themselves

- **The keeper's journal already records the boot identity.** A client whose boot identity differs from a journal's knows that every process of that record is gone. It writes the proof itself and sends no signal.
- **The client reports the reason "machine restarted".** It reports `AgentEnded` for an agent that had started, and `AgentStartFailed` for a start that had not finished.
- **A worktree stays after a restart of the machine.** The client does not remove it, because the agent resumes in it. `worktree_removed` is false.
- **The server fails the agent with "machine restarted"** and marks it to be resumed. The note "The machine restarted." ends its active turn, or follows its last turn when none was active.
- **The server resumes every marked agent of the machine** in the write that applies the next inventory of that machine. By then every report of the recovery has been applied, and the start gate opens in that same write. It resumes leads first and then workers, each in the order of their identifiers.
- **An automatic resume follows the rules of `ResumeAgent`.** It is refused when the machine's description of the harness does not say "signed in", or when the folder is held by another lead. A refused automatic resume leaves the agent failed with its loss marked, and the bell names it as in sprint 9.
- **An agent that was working resumes with a turn.** Its first turn opens with the fixed message of a restart, with the origin "LGTM Studio". The turn that the restart cut stays ended.
- **An agent that was idle resumes without a turn.** `StartAgent` carries the session to resume and no message. The runner resumes the session and writes nothing. The agent becomes `idle` when `AgentStarted` is applied.
- **An agent that failed before its start** resumes as `ResumeAgent` resumes it: with a new session and its original goal.
- **Messages that were waiting for delivery are carried over.** A message without `MessageDelivered` is sent again after the opening message of the resumed start, in the order of its item. It is no longer marked as not delivered. A message that reached the session just before the restart may therefore arrive twice.
- **A lead hears no failure of a worker that resumes by itself.** The notice of the worker's end is not sent when the server marks the worker to be resumed. When the automatic resume of the worker is refused, the notice is sent as in sprint 9.
- **An automatic resume clears the mark of the loss,** as a resume by the owner does. The bell therefore names no agent that resumed by itself.

### An update moves each agent onto the new program at its next idle moment

An update replaces the client's program file by a rename. A keeper that runs keeps the program it started with.

- **The keeper names the SHA-256 of its program** when a client attaches. The client compares it with the hash of its own program.
- **A keeper of another build hands its agent over** when the client asks it to. It waits until no turn runs, no message waits, no tool call and no permission request is open. It then closes the adapter's input, waits until the agent's process group is gone, writes the proof, tells the client the session's identifier, and exits.
- **The client starts a keeper of its own build for the same start.** The new keeper resumes the same session without a turn, with the same folder, mode, model, effort, instructions and tools. It reports nothing to the server for this, because the start is the same.
- **Commands that arrive during a handover wait in the client** until the new keeper has attached.
- **A handover that fails ends the agent with the reason "client updated".** The server then resumes it by itself, as after a restart of the machine.

### A change of the keeper protocol

- The keeper protocol has a version of its own. The Contract team raises it when a frame of the protocol or a link message that a keeper sends changes in a way other than an added field.
- Every version keeps three things unchanged: the frame's length prefix, the version in the first frame of each side, and the frame `EndNow`.
- **A client that finds a keeper of another protocol version** sends `EndNow`. The keeper ends its agent at once, as a stop does, and writes the proof. The client reports `AgentEnded` with "client updated", and the server resumes the agent by itself. The turn that was running is cut, and the resumed turn opens with the fixed message of a restart.

### What happens to each thing in each kind of restart

| Thing | The server restarts | The client restarts or is updated | The machine restarts |
|---|---|---|---|
| A turn in flight | Goes on. Its reports wait in the client's buffer and arrive once. | Goes on in the keeper. Its reports wait in the keeper and arrive once. | Is cut. The note "The machine restarted." ends it. The resumed turn opens with the fixed message of a restart. |
| A command of the harness, such as a build or a test | Goes on. | Goes on, inside the agent's process group. | Is killed. The fixed message tells the agent to check what was running. |
| A call of LGTM Studio's tools | Held by the client for up to 10 minutes, then answered once. | Held by the keeper until a client attaches, then answered once. | Lost with the session. The resumed session starts a new tools process. |
| A message that steers | Waits on the server as a stored command and is sent after the reconnect. The website refuses a new message while the machine is not connected, as today. | Delivered once: by the keeper when it took the command, else by the new client. | Sent again after the resume when its delivery was never reported. |
| A permission request | Waits in the keeper. | Waits in the keeper. Part 2 of stage 1 adds the frames that carry it to the client. | Lost with the session. |
| The lead's tool server | Unchanged. | Keeps its connection, because the socket is the keeper's. | Starts again with the resumed session, with a new secret. |
| The agent's state on the website | Unchanged. The machine shows offline. | Unchanged. The machine shows offline for a moment. | `failed` for a moment, then `starting`, then `working` or `idle`. |

## Contract changes

Nothing has shipped, so link revision 4 and the public interface are amended in place, by the decision of 2026-11-28.
Every number below is the next free number when the orchestrator merges the five parts.

### Link revision 4

| Change | What it carries |
|---|---|
| `HeldAgentStart` gains `bool kept` | True when the start's keeper outlived an earlier client process and the reporting process has attached it. `run_id` then names the reporting process's run. |
| `AgentReportReason` gains `AGENT_REPORT_REASON_MACHINE_RESTARTED` | The client proved by the boot identity that the start's processes ended with a restart of the machine. Used by `AgentEnded` and `AgentStartFailed`. |
| `AgentReportReason` gains `AGENT_REPORT_REASON_CLIENT_UPDATED` | The agent was ended because a new client program could not keep it: a failed handover, or a keeper of another protocol version. Used by `AgentEnded`. |
| `StartAgent.goal` may be empty on a resume | With `resume_session_id` and an empty `goal`, the runner resumes the session and writes no message. `opening_turn` is then 0. A start without `resume_session_id` still needs a nonblank goal. |
| Comments | `AgentStarts` says that a kept start is reported with the current run, and that the client numbers it before any report of a kept start. The header says that a command of an agent is answered with its keeper's outcome after a restart of the client, and `interrupted` only when the keeper is gone. `AgentEnded` says that a worktree is not removed after "machine restarted". |

### The keeper protocol, a new file

The new file is `src/contracts/proto/lgtm/keeper/v1/keeper.proto`, in the package `lgtm.keeper.v1`.
It is a contract inside the client, between two processes of the same program that can be of different builds.
It lives in `src/contracts/` so that the Contract team's rules on changes apply to it.
Each frame is a 4-byte big-endian length followed by one `KeeperFrame`, at most 64 kibibytes, like every message of the link.

| Message | Direction | Fields |
|---|---|---|
| `KeeperFrame` | Both | `oneof frame` over every message below. |
| `Attach` | Client to keeper | `uint32 protocol_version = 1` (never renumbered); `bytes secret`; `string client_run_id`; `bytes client_program_sha256`; `uint64 reports_taken`, the sequence of the last report this client's history file holds; `FilterSecrets secrets`. |
| `Attached` | Keeper to client | `uint32 protocol_version = 1` (never renumbered); `bytes keeper_program_sha256`; `string agent_id`; `string start_id`; `optional string session_id`; `bool idle`; `repeated TakenCommand commands`. |
| `TakenCommand` | Keeper to client | `string command_id`; `optional lgtm.link.v1.CommandOutcome outcome`, absent while the command runs. |
| `AgentCommand` | Client to keeper | `string command_id`; `oneof command` of `lgtm.link.v1.Prompt`, `Steer`, `CancelTurn` and `StopAgent`. |
| `CommandDone` | Keeper to client | `string command_id`; `lgtm.link.v1.CommandOutcome outcome`. |
| `Report` | Keeper to client | `uint64 sequence`; `oneof report` of `lgtm.link.v1.AgentStarted`, `ThreadOutput`, `TurnEnded` and `MessageDelivered`. |
| `ReportsTaken` | Client to keeper | `uint64 through_sequence`. |
| `ToolCall` | Keeper to client | `string call_id`; the typed request of `lgtm.link.v1` tools. |
| `ToolAnswer` | Client to keeper | `string call_id`; the typed result, a refusal, or `unavailable`. |
| `GetInstructions`, `Instructions` | Keeper to client, and back | The start's instructions, as `GetStartInstructions` returns them. |
| `FilterSecrets` | Client to keeper | The secrets of the filter, in every form the client holds them. |
| `HandOver` | Client to keeper | Nothing. Asks the keeper to end at its next idle moment with the session saved. |
| `HandedOver` | Keeper to client | `string session_id`. Sent after the proof that the group is gone. |
| `GroupGone` | Keeper to client | `lgtm.link.v1.AgentReportReason reason`; `bool before_started`. Sent after the proof that the group is gone, for every end except a handover. |
| `EndNow` | Client to keeper | Nothing. Never changes. Ends the agent at once, as a stop does. |

The protocol's first version is 1.
The tools process's frames on the keeper's tools socket are covered by the same version.
Part 2 of stage 1 adds the frames of a permission request to version 1 before it is frozen.

### The public interface

| Change | What it does |
|---|---|
| `AgentFailureReason` gains `AGENT_FAILURE_REASON_MACHINE_RESTARTED` | The machine restarted under the agent. Shown for the moment before the automatic resume, and for good when the resume was refused. |
| `AgentFailureReason` gains `AGENT_FAILURE_REASON_CLIENT_UPDATED` | A new client program could not keep the agent. Shown in the same way. |
| `ThreadNoteKind` gains `THREAD_NOTE_KIND_MACHINE_RESTARTED` | The note "The machine restarted." on the turn that the restart cut, or after the last turn. |
| `ThreadNoteKind` gains `THREAD_NOTE_KIND_CLIENT_UPDATED` | The note that a new client program could not keep the agent. |
| `Agent.lost_at` | Also set for "machine restarted" and "client updated". An automatic resume clears it. |

No call is added.
The fixed message of a restart is a thread item with the origin "LGTM Studio", which exists.

## Work items

The rule of 2026-11-30 holds: each item is built from this design, its builder writes the few tests it needs first, and one reviewer of the other vendor checks it.
"Starts after" names the only items that an item waits for.

| Item | Side | What it builds | Files it may edit | Starts after |
|---|---|---|---|---|
| s1-surv-K1 | Contract | The amendment of link revision 4, the new keeper protocol, and the public interface's values, with the generated code. | `src/contracts/proto/lgtm/link/v1/agents.proto`, a new `src/contracts/proto/lgtm/keeper/v1/keeper.proto`, `src/contracts/proto/lgtm/v1/agents.proto`, the generated code under `src/contracts/gen/`, the generation list in `scripts/` when a new package needs it | Nothing |
| s1-surv-C1 | Client | The keeper: the supervisor holds the adapter's input and output and runs the session, serves the keeper protocol on its socket, keeps its reports and the commands it took, filters, waits up to one hour for a client, and ends at once on `EndNow`. The tools socket moves into the keeper. The client starts each agent in a keeper, attaches to the keepers that live in its recovery, takes their reports into the buffer with the keeper's sequence in the same write, writes `AgentEnded` and `AgentStartFailed` from `GroupGone`, and detaches on its own end. The new role `end-agents`. | `src/client/internal/runner/guard.go`, `src/client/internal/runner/guard_journal.go`, `src/client/internal/runner/guard_linux.go`, `src/client/internal/runner/guard_darwin.go`, `src/client/internal/runner/runner.go`, `src/client/internal/runner/tools_socket.go`, new files `src/client/internal/runner/keeper*.go`, the sender of reports in `src/client/internal/runner/turn.go` and `src/client/internal/runner/output.go`, the shutdown in `src/client/internal/app/client.go`, the roles in `src/client/cmd/lgtm-client/main.go`, and their tests | s1-surv-K1 |
| s1-surv-C2 | Client | The link side: a command of an agent is answered from its keeper after a restart, or handed to it when the keeper never took it; `AgentStarts` names kept starts and is numbered before any report of a kept start; the budget of a tool call rises to 10 minutes; the harness's own limit of a call of `lgtm` is set above it. | `src/client/internal/link/receipts.go`, `src/client/internal/link/replay.go`, `src/client/internal/link/calls.go`, `src/client/internal/link/session.go`, the building of `AgentStarts` in `src/client/internal/runner/runner.go`, the MCP server's settings in `src/client/internal/runner/codex_tools.go` and `src/client/internal/runner/tools.go`, and their tests | s1-surv-C1 |
| s1-surv-C3 | Client | A restart of the machine and an update: the reason "machine restarted" from the boot identity, the worktree kept after it, the resume of a session without a turn, the handover at the next idle moment to a keeper of the current build, and "client updated" for a failed handover and for another protocol version. | `src/client/internal/runner/acp_resume.go`, the recovery in `src/client/internal/runner/runner.go`, the removal at release in `src/client/internal/runner/worktree.go`, `src/client/internal/runner/keeper*.go`, and their tests | s1-surv-C1 |
| s1-surv-S1 | Server | The adoption of a kept start: `RunChanged` fails nothing, the inventory adopts a kept and living start into the current run, and a notice waits while its lead belongs to an older run. | In `src/server/internal/agents/reports.go`, `RunChanged`; in `src/server/internal/agents/inventory.go`, `reconcileAgentStarts`; in `src/server/internal/agents/sweep.go`, `SendNotice`, `sendWaitingNotices` and `noticeWaits`; and their tests | s1-surv-K1 |
| s1-surv-S2 | Server | The automatic resume: the two new reasons, the mark to resume, the resumes in the write of the next inventory with leads first, the resume without a turn and its `idle` state, the fixed message of a restart, the carried messages, the notice of a worker that is not sent, and the cleared loss. | In `src/server/internal/agents/reports.go`, `ApplyAgentStarted`, `ApplyAgentEnded`, `ApplyAgentStartFailed`, `startFailureReason` and `leadEndReason`; in `src/server/internal/agents/inventory.go`, `AgentStartsApplied`; `src/server/internal/agents/resume.go`; in `src/server/internal/agents/steer.go`, `withholdWaitingMessages`; in `src/server/internal/agents/workers.go`, `workerChanged`; a new `src/server/internal/agents/migrations/0009_auto_resume.sql`; and their tests | s1-surv-S1 |
| s1-surv-W1 | Website | The sentences of the two failure reasons and the two notes. | `src/frontend/src/texts/en.json`, `src/frontend/src/server/agent-copy.ts`, `src/frontend/src/server/agent-records.ts`, new files in `src/frontend/e2e/` | s1-surv-K1 |
| s1-surv-X1 | Stack | The services keep the keepers: `KillMode=process` in the systemd unit, `AbandonProcessGroup` in the launch agent, `--remove` ends the agents with `end-agents` first, and `update` no longer says that the agents end. | `deploy/lgtm-client.service`, `deploy/dev.lgtmstudio.client.plist`, `deploy/install-client.sh`, `deploy/stack-service.sh`, `deploy/README.md`, `deploy/test/installer.sh`, new files under `deploy/test/` | s1-surv-C1, for the role `end-agents` |
| s1-surv-X2 | Stack | The paired checks of this part, and the checks of earlier sprints that expected a restart of the client to end the agents: M4 of sprint 6, N4 and N6 of sprint 9, and the restart cases of sprint 5. Each of them now kills the keeper with the client, or checks that the agent survives. | New files `src/linktest/survival_*_test.go`, the stand-in in `src/linktest/`, `src/linktest/sprint_six_resume_test.go`, `src/linktest/sprint_nine_restart_test.go`, `src/linktest/sprint_five_lifecycle_test.go`, `src/linktest/sprint_five_held_starts_test.go`, `src/linktest/sprint_five_history_test.go` | s1-surv-C2, s1-surv-C3, s1-surv-S2 |

No item edits the Link part of the server, the Projects part, or the routes.
The Link part already passes `HeldAgentStart` and the new reasons through to the Agents part.

Three items share files with other parts of stage 1, which the orchestrator orders.

- s1-surv-C1 moves the tools socket into the keeper. Part 3 adds tools in `src/client/internal/runner/tools.go`, and part 2 answers permission requests inside the session that the keeper now runs.
- s1-surv-C3 changes the removal at release in `src/client/internal/runner/worktree.go`, which part 5 may change as well.
- s1-surv-S2 changes `resume.go` and `workers.go`, which parts 3 and 5 may change as well.

The keeper runs the session code that already exists in the package `runner`. Moving it into a package of its own would touch every file of the session and every other part's work at once, so the code stays where it is.

## Paired checks

The paired checks run the real server and the real client against a real PostgreSQL, with the stand-in for the harness, as in sprints 5 to 10.

| Check | Outcome | What is observed |
|---|---|---|
| V1 | A restart of the client keeps the agent | The stand-in writes slowly in a turn of a lead with one worker. The client is ended with SIGTERM, and once with SIGKILL of its whole process group, and started again. Both agents stay `working`. The turn goes on, every piece of output is stored once and in order, the turn ends once, and no thread holds the note "client restarted". |
| V2 | A restart of the client keeps the agent | A `Steer` is handed to the keeper and the client is killed before its result. The message is delivered once, and the command is settled done. A `start_worker` call is in flight while the client is down for 20 seconds. Exactly one worker starts, and the lead's call returns its answer. |
| V3 | A restart of the server keeps the agent | The server is stopped for 60 seconds while a lead's tool call waits. The call returns once after the server is back, and the turn goes on. |
| V4 | An update moves the agent onto the new program | The client is replaced by a build with another program hash while the lead works. The lead stays `working` until its turn ends. Then the stand-in receives a resume of the same session without a message, in a process of the new build, and no thread item is added. A message after that is answered in the same session. |
| V5 | An update moves the agent onto the new program | A client whose keeper protocol has another version finds a working keeper. The agent ends with "client updated", is resumed by itself, and its new turn opens with the fixed message of a restart. |
| V6 | A restart of the machine resumes the agents | The client's boot identity is changed through the test hook, and every process of the client and its agents is killed. A working lead, an idle worker and a message that waited for delivery are left. After the start of the client, the lead is `working` in a resumed session whose first turn opens with the fixed message and then the waiting message. The worker is `idle` in its resumed session, with its worktree kept. The lead receives no notice of the worker's failure. No agent carries `lost_at`. |
| V7 | A restart of the machine resumes the agents | As V6, with the stand-in described as signed out. The automatic resume is refused, the agents are `failed` with "machine restarted" and carry `lost_at`, and the lead's notices wait for its resume, as in sprint 9. |
| V8 | The services keep the keepers | With the client installed as a systemd user service on Linux, and as a user launch agent on macOS, `restart` of the service keeps a working stand-in agent. `install-client.sh --remove` ends it. |
| V9 | All of them, for real | On the everyday stack with the real Claude Code and Codex, the owner runs `deploy/stack-service.sh update` while a lead and two workers work, and nothing ends. The owner then restarts the computer, and the agents continue by themselves. |

V8 runs on the user's own service manager, by the decision of 2026-11-29 that checks of services use user-level services.
V9 is the owner's own check.

## What the owner asked for, and what this design adds

### What the owner asked for

On 2026-12-01 the owner asked that an update or a restart of the server, of the client, including `deploy/stack-service.sh update`, and of the machine no longer ends an agent, and that an agent resumes by itself where a process cannot survive.
Everything in the work items serves that request.
The keeper, the handover after an update, the automatic resume and the carried messages are the means. The limits of one hour, 16 mebibytes and 10 minutes are bounds of those means. The role `end-agents` exists so that the removal of the client still ends its agents. None of them is a separate feature.

### Additions for the owner's yes

None of these is in the work items.

1. **A note in the thread when the client restarted and the agent kept working.** It would show the owner that the restart happened, which the owner did not ask to see.
2. **A command for the owner to end every agent of a machine at once.** A stop of the client's service no longer does this, and today the website stops one agent at a time.
3. **An automatic resume after a keeper crashed or was killed on a machine that did not restart.** The owner asked for an automatic resume only where a process cannot survive. A crash may repeat, so this design leaves it to the bell and "Resume".
4. **A bell entry for an agent that was resumed by itself.** It would tell the owner which agents a restart of the computer touched.
5. **A raise of the event buffer's count limit from 10,000 to 100,000 events.** Four agents writing fast fill 10,000 events in about ten minutes of an outage of the server. They then stand still until the server is back, and nothing is lost.
6. **A mark on the Machines page of agents that still run on an older client program** after an update.

## Choices for the owner, each with the default taken

1. **A keeper per agent outlives the client**, and the client attaches to it again. Default: yes. The other way, a resume of every agent after every restart of the client, would cut every running turn at every update.
2. **After an update, an agent moves onto the new program at its next idle moment**, by a resume of its own session in the same start, with no note in the thread. Default: yes. Without it, an agent would run on the old program until it ends, and the keeper protocol would have to stay compatible across every update.
3. **A change of the keeper protocol ends the agents of older keepers at once**, and they resume by themselves with the fixed message of a restart. Default: yes, and the Contract team changes that protocol rarely.
4. **A keeper without a client ends its agent after one hour.** Default: one hour.
5. **An automatic resume happens only after a restart of the machine and after "client updated".** A keeper that crashed is left to the bell and "Resume", as in sprint 9. Default: yes.
6. **No time limit applies to an automatic resume.** A computer that was off for three days resumes its agents when it starts. Default: no limit.
7. **An idle agent resumes without a turn, and a working agent resumes with the fixed message of a restart.** Proposed text: "The machine restarted during your last turn, and LGTM Studio resumed this conversation. Commands and tool calls that were running then were stopped. Check their effects, then continue the work where it stopped." Default: one fixed text for every agent, without a list of the workers that resumed with a lead.
8. **A message that never reported its delivery is sent again after an automatic resume.** It may arrive twice when it reached the session just before the restart. Default: send it again, because a lost message of the owner is worse than a repeated one.
9. **`install-client.sh --remove` ends every agent of the machine.** Default: yes.
10. **The client's systemd unit uses `KillMode=process`.** systemd then writes one line about processes that were left over at the next start of the service. Default: yes. A scope of its own for each keeper would avoid the line, and it needs the user's session bus at every start of an agent.
11. **The new sentences are proposed copy**, shown to the owner before the website is built: the two failure reasons, the two notes, and the fixed message of a restart.
12. **No line of `docs/website-checklist.md` names this part.** The checklist counts 0 lines for part 1 today. The line of the bell from sprint 9 stays ticked and true. Default: no line is added.
