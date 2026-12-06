# Teams, tasks and the build loop: part 3 of stage 1

This document is a design.
It was written on 2026-12-01 against the code at commit `5cf792ad`, and it was not reviewed.
The owner decided on 2026-12-06 (issue 1635) that work is sized low, medium or high by a task's complexity, that a task has no points and a lead has no cap of points, and that the reviewer's role holds the table of what a grade means; where this document describes points of a task or a cap, it records what was true before that decision.
It is part 3 of stage 1 of the work after the move, as `.plans/epics/go-rewrite/epic.md` orders it in "The work after the move".
Four other designs of stage 1 were written at the same time: full survival, permissions, usage of each account, and repositories in full.

The part encodes the owner's own way of working into LGTM Studio.
The source of truth for that way of working is the build loop of 2026-11-05, in `docs/specs/2026-11-05-build-loop-design.md` and its chart.
The second source is how the Go rewrite is run today, in `.foundry/go-rewrite/`: task files, result files, watchers that wake the orchestrator, a run log, and one review of the other vendor for each change.

The part is built in three sprints, called A, B and C here.
**Sprint A retires the board of Herdr Synapse.**
Sprints B and C make the build loop the default workflow that LGTM Studio runs.

## Decisions this design builds on

| Date | Decision |
|---|---|
| 2026-11-05 | The build loop is the owner's workflow. LGTM Studio ships it as the default workflow, and a person can override it. |
| 2026-11-05 | The order of overrides is the repository's folder, then the user's folder, then the copy that ships with LGTM Studio. Agents can read a workflow and cannot edit it. |
| 2026-11-05 | A review that keeps finding the same problem stops and asks the owner. A statement is stuck at 12 points and 30% of a round, or after a major or a blocker in 3 rounds. |
| 2026-11-10 | Agents are named by their role and a number, never by a person's name. |
| 2026-11-11 | From round 6 of a review on, each round waits for the owner's approval. There is no hard limit. |
| 2026-11-14 | A review grades the work on a scale of 0 to 10, with the flags of the model ledger. |
| 2026-11-28 | Claude Code and Codex are paired across vendors for each work item. |
| 2026-11-30 | The work to the move is built from the design with one review of the other vendor, and without plans or plan reviews. |
| 2026-12-01 | A lead starts every agent through `start_worker`, and the selection registry turns the complexity into a model and an effort. |
| 2026-12-01 | Stage 1 makes LGTM Studio good enough to retire Herdr and Herdr Synapse. Part 3 replaces the board of Herdr Synapse. |
| 2026-12-01 | A designer's addition is not approved by being in a design. Additions wait for the owner's yes. |

## What exists before this design

Sprints 4 to 10 are built, with the selection registry, through commit `5cf792ad`.

- A project has one lead. The lead starts workers with five tools of the Model Context Protocol (MCP) server `lgtm`: `start_worker`, `message_worker`, `read_worker`, `stop_worker` and `list_workers`. Only a lead has tools.
- A worker is a builder, a test writer or a reviewer. It works in a worktree of its own, on a branch that the lead named or the server chose.
- The lead hears without asking when a worker finishes a turn, stops, fails, or writes nothing for 10 minutes. The server stores a notice in the lead's thread and delivers it as a message.
- Each agent starts with the instructions of its role. A file in a folder that the server's settings name replaces the shipped file of a role.
- `start_worker` takes a harness, a role and a complexity. The server's registry, `src/server/internal/teams/selection/registry.json`, chooses the model and the effort.
- The website shows workers under their project, in the Command center and on their own page. The Board, the Message board, the Team page, the End result and the Status views still show sample data only.

## What Herdr Synapse and the foundry do today, and what replaces each

| Today | In LGTM Studio after this part |
|---|---|
| A task file with a nonce, which stands alone as the worker's brief. | A task on the board: its title, brief, the files it may edit, its "done when" checks and its dependencies. The worker receives the brief as its first message. The task's identifier replaces the nonce. |
| A result file with the status `complete`, `blocked` or `handoff`. | `finish_task` with the same three outcomes, a summary and the commit. The website shows it on the task. |
| A watcher that wakes the orchestrator when a result appears, or when a worker stops without a result. | The notice of sprint 7, which now names the task that the worker finished, or the task that it holds unfinished. |
| The run log: each seat with its harness, model, effort, task and result. | The history of each task: who held it, on which harness, model and effort, and with which outcome and commit. |
| Synapse's `work next`, `work claim` and `work done`. | `claim_task` and `finish_task`. |
| Synapse's `post`, `board --new` and the kinds note, request, handoff, done, blocked, question and answer. | `post` and `read_posts`, with the same kinds, on the project's Message board. |
| A question to the human that blocks the asker. | A post to the owner that needs a reply. The agent ends its turn, and the owner's reply begins its next turn. |
| One review of the other vendor for each change, launched by hand. | A review task that the server adds when a build or test task finishes. The server chooses a harness of the other vendor through the registry. |
| An orchestrator with a sub-orchestrator for each area. | A project lead with a team lead for each sprint, in sprint B. Several projects on one repository belong to part 5, repositories in full. |

## The three sprints

| Sprint | What it adds | What the owner observes at its end |
|---|---|---|
| A | Sprints and tasks on a board, claims, finishing a task with an outcome, posts between agents and the owner, tools for workers, and the workflow file with its phases. | A lead plans a sprint of tasks. Workers take the tasks, post questions, and finish them. The owner follows the work on the Board and the Message board, without Herdr Synapse. |
| B | The build loop as the default workflow: gates on the moves between phases, the steps of each phase sent to the lead, the end result with numbered statements, team leads, reviews of the other vendor through the registry, and the rule that a test writer never builds its own tests' item. | A project moves through Define, Plan, Build, Verify, Review and Hand over on the Status page. The owner agrees the end result there. Every finished change gets a review from the other vendor without the lead asking for one. |
| C | Review rounds with points for each statement, the stuck rule, the owner's keep, change or drop, and the owner's approval of late rounds. | A review that keeps raising one statement stops and asks the owner. The owner's answer changes the end result, and the review continues. |

## Sprint A: tasks and the board

### What the owner observes at the end of sprint A

- The lead plans a sprint with tasks. The Board shows the sprint in its lane, and the sprint's page lists its tasks with their state, holder and points.
- The lead starts a worker on a task. The worker's first message is the task. A second worker takes the next ready task by itself.
- A worker finishes its task as complete, blocked or handed over. The task shows the outcome, the summary and the commit. The lead hears of it in the notice of the worker's turn.
- A worker asks its lead a question with a post. The lead's turn begins, and the lead's reply begins the worker's next turn.
- A worker asks the owner a question. The Message board shows it under "Waiting for a reply". The owner's reply begins the worker's next turn.
- The owner moves a sprint to another phase on the Board, reorders the cards of a lane, and adds a task to an open sprint. The lead hears of each.
- The owner writes a message to an agent that names a task. The agent receives the task's title and state with the message.

### Rules of sprint A

**Sprints and tasks.**

- A sprint belongs to one project. It has a number within its project, a name, a goal, an optional epic name, a priority, its dependencies on other sprints, and an optional plan.
- A plan is text of at most 32 kibibytes, or the path of a file in the repository, or both. A longer plan stays in the repository, and the sprint records its path.
- A task belongs to one sprint. Its label is the sprint's number and its own number, such as "3.2".
- A task has a title, a brief of at most 16 kibibytes, a kind, the files it may edit, its dependencies on other tasks, its "done when" checks, its points, its complexity, and optionally the section of the plan that it builds.
- The kinds of a task are build, tests, review and other. A build task is taken by a builder, a tests task by a test writer, and a review task by a reviewer. A task of the kind other is taken by any worker.
- The states of a task are queued, claimed, review, blocked, done and dropped.
- A task is ready when it is queued, every task it depends on is done, and no claimed task of the same sprint names a file that it names. This is the build loop's rule of one writer for each set of files.
- A dropped task stays visible. A task can be dropped only while it is queued or blocked.

**Claims.**

- A worker holds at most one claimed task at a time.
- The lead gives a task in one of two ways. `start_worker` with a task starts a new worker on it. `assign_task` gives it to a living worker that holds no task, and delivers its brief as a message.
- A worker that holds no task takes one with `claim_task`. Without a named task, it takes the oldest ready task of its lead's sprints whose kind matches its role.
- A claim records the holder, and the harness, model and effort that the holder runs on.
- A claim stays with its holder when the holder stops or fails. The task then shows that its holder ended. The lead gives it to another worker with `assign_task`, or the owner resumes the holder. `claim_task` takes such a task only when it names the task.

**Finishing a task.**

- The holder finishes its task with `finish_task`: the outcome, a summary of at most 20 kibibytes, and optionally the commit and the list of changed files.
- "Complete" makes the task done. From sprint B on, a complete build or tests task goes to review first.
- "Blocked" makes the task blocked. The holder keeps it, and the lead decides.
- "Handoff" returns the task to queued, with the summary as the note for the next holder. The holder releases it.
- The summary and the commit stay on the task. The website shows them, and `read_task` returns them.

**The workflow file in sprint A.**

- The server ships one workflow, the build loop, as a file of JSON (JavaScript Object Notation) of at most 192 kibibytes.
- A workflow has phases, moves between phases, and settings. Each phase has an identifier, a name, a scope (the project or a sprint), a lane of the Board, and the text of its steps. Each move has a phase it leaves, a phase it enters, who makes it (the lead or the owner), an optional gate and a label.
- The lanes are planned, in progress, review and done. The Board shows a sprint in the lane of its phase.
- The shipped file holds the phases and moves of the build loop design, and its step lines as the text of each phase. The sprint phases are 3 Plan, 4 Build, 5 Verify, 6 Review, 7 Hand over, and Done. The project phases are 1 Define, 2 Design and teams, and 8 Keep running.
- The settings of the shipped file are the build loop's: tests on, agent review on, plan review on, a review by the other vendor when one is available, tests written first, no cap of points, and the numbers of the stuck rule and of the review rounds.
- The server's settings may name a folder of workflow files. A file `build-loop.json` in that folder replaces the shipped workflow for the whole server. A file `repositories/<repository identifier>.json` replaces it for the projects of one repository. The first valid file in the order repository, server, shipped is the project's effective workflow.
- A file that is not valid falls back to the next one in that order. The server logs one fixed line, and `GetWorkflow` names the file and the reason.
- A new sprint keeps a copy of the effective workflow of the moment it was planned. A change of a file applies to the sprints planned after it.
- In sprint A a move needs no gate. The lead makes the moves that the workflow gives the lead, and the owner makes any move of the workflow. Sprint B adds the gates.

**Posts and channels.**

- Each project has a Message board. A post belongs to one channel.
- Each lead's team has a channel: the lead, its workers and the owner. A direct channel holds two agents, or one agent and the owner. Sprint B adds the Leads channel of a project's leads.
- A post has an author, its addressees, a kind, a text of at most 8 kibibytes, and whether it needs a reply. It may answer another post and name a task.
- The kinds are note, question, request, handoff, blocked, done, decision and answer, as on the board of Herdr Synapse.
- A worker posts to its lead, to its team, to another worker of its team, and to the owner. A lead posts to its team, to any of its workers, and to the owner. The owner posts in any channel.
- **Only a post that needs a reply wakes its agent addressees.** The server delivers it as a message from an agent, with `DeliverMessage` of sprint 6. It steers a working agent's turn, or begins a turn of an idle agent. This is the wake rule that the old engine built, because every wake costs a full turn.
- A post that needs no reply is stored, and its addressees read it with `read_posts`.
- A reply from an addressee answers the post that it replies to. The owner may mark a post answered, and reopen a post that the owner closed.
- An agent has at most 16 open posts that need a reply.
- The server keeps, for each agent and for the owner, the last post of each channel that they read. The website shows the owner's unread posts and the posts waiting for a reply.
- A post to the owner that needs a reply does not end the agent's turn by itself. The shipped instructions tell the agent to end its turn after such a question. The owner's reply begins its next turn.

**What the lead hears.**

- The notice of a worker's finished turn gains one line when the worker finished a task in that turn: the task's label, title and outcome.
- When a worker's turn finishes while it holds a task that it did not finish, the notice says so. This replaces the watcher's report of a worker that stopped without a result.
- A post to the lead that needs a reply wakes the lead, as every such post does.
- When the owner moves a sprint or adds a task, the server sends the lead a message from LGTM Studio that says what changed.

**A message from the owner that names a task.**

- `SendMessage` takes up to 16 references to tasks of the agent's project.
- The server adds a fixed block to the delivered text, with each task's label, title, state and holder. The thread item keeps the references, so the website shows them as links.

### LGTM Studio's tools in sprint A

The five tools of sprint 7 stay. These tools are added.

| Tool | Who has it | What it takes | What it returns |
|---|---|---|---|
| `plan_sprint` | A lead | A name, a goal, an optional epic, a priority, the sprints it depends on, and an optional plan or plan path. | The sprint's identifier, label and phase. |
| `update_sprint` | A lead | A sprint, and the fields to change. | The sprint as it is now. |
| `move_sprint` | A lead | A sprint, the phase to enter, and an optional output of at most 4 kibibytes with an optional link. | The phase and the lane. |
| `add_tasks` | A lead | A sprint, and up to 16 tasks of at most 61,440 bytes together. A task may depend on a task of the same call by its place in the call. | Each task's identifier and label. |
| `update_task` | A lead | A task, the fields to change, or its drop. | The task as it is now. |
| `assign_task` | A lead | A task and a living worker of the lead that holds no task. | How the brief was delivered, and the turn it joined or began. |
| `list_tasks` | Every agent with tools | Optionally a sprint and states. | Up to 128 tasks: label, title, kind, state, holder and points, and whether more exist. |
| `read_task` | Every agent with tools | A task. | The whole task with its last summary, its handoff note and its holder. |
| `claim_task` | A worker | Optionally a task. | The task it now holds. |
| `finish_task` | A worker | Its task, the outcome, the summary, and optionally the commit and the changed files. | The task's new state. |
| `post` | Every agent with tools | The addressees, the kind, the text, whether it needs a reply, and optionally the post it answers and a task. | The post's identifier and the agents that it woke. |
| `read_posts` | Every agent with tools | Whether to include posts already read, and a limit of at most 32. | The posts for the caller, oldest first, until the next would pass 60 kibibytes, and whether more exist. It marks the returned posts read. |

- `start_worker` gains an optional task. The worker holds the task from its start, and its first message is the task's brief, composed by the server with the label, the title, the files, the dependencies and the "done when" checks.
- **A worker now has tools.** The server offers a worker the set of a worker: `list_tasks`, `read_task`, `claim_task`, `finish_task`, `post` and `read_posts`. A lead has the set of a lead: every tool above except `claim_task` and `finish_task`.
- A tool of the other set is refused with the kind "not a lead" or "not a worker".
- Every rule of the tools of sprint 7 holds: the server checks each call against its records, keeps a receipt of each call identifier, and refuses with one sentence that the agent reads.
- Every request and reply stays within the link's 65,536 bytes. The limits of the fields below are chosen for it, and a reply that lists records stops before 60 kibibytes and says that more exist.
- The runner gives a Codex agent the same approval of every tool of the server `lgtm` that it gives a lead today.
- The shipped instructions of the four roles describe the new tools: the lead plans on the board and gives tasks; a worker reads its task, posts its questions, and finishes its task with an outcome.

### Contract changes of sprint A

Nothing has shipped, so link revision 4 and the public interface are amended in place.
"Next free" stands for a field number that the orchestrator assigns when it merges the contract changes of the five parts.

**Link revision 4, `src/contracts/proto/lgtm/link/v1/agents.proto`.**

| Change | What it carries |
|---|---|
| `StartAgent.offers_tools` is replaced by `AgentToolSet tool_set` (next free). | Which tools the start offers. The runner lists only the tools of that set. |
| A new enum `AgentToolSet` | `AGENT_TOOL_SET_UNSPECIFIED = 0` for no tools, `AGENT_TOOL_SET_LEAD = 1`, `AGENT_TOOL_SET_WORKER = 2`. |

**Link revision 4, `src/contracts/proto/lgtm/link/v1/tools.proto`.**

| Change | What it carries |
|---|---|
| `CallToolRequest.tool` gains | `PlanSprintRequest plan_sprint`, `UpdateSprintRequest update_sprint`, `MoveSprintRequest move_sprint`, `AddTasksRequest add_tasks`, `UpdateTaskRequest update_task`, `AssignTaskRequest assign_task`, `ListTasksRequest list_tasks`, `ReadTaskRequest read_task`, `ClaimTaskRequest claim_task`, `FinishTaskRequest finish_task`, `PostRequest post`, `ReadPostsRequest read_posts`, each next free. |
| `CallToolResponse.result` gains | The twelve matching results, each next free. |
| `StartWorkerRequest` gains | `optional string task_id` (next free). |
| `StartWorkerResult` gains | `optional string task_label` (next free). |
| `ToolRefusalKind` gains | `NOT_A_WORKER`, `SPRINT_UNKNOWN`, `TASK_UNKNOWN`, `TASK_NOT_READY` (a dependency is not done), `TASK_FILES_HELD` (a claimed task of the sprint names one of its files), `TASK_HELD` (another worker holds it), `TASK_ROLE_MISMATCH`, `TASK_ALREADY_HELD_BY_CALLER` (the caller holds another task), `NO_TASK_READY`, `TASK_STATE` (the change is not allowed in the task's state), `MOVE_UNKNOWN` (the workflow has no such move from the phase), `MOVE_BY_OWNER`, `POST_UNREACHABLE` (an addressee is not reachable from the caller), `TOO_MANY_OPEN_POSTS`, each next free. |

The new messages, with the limits of their fields:

```proto
message PlanSprintRequest {
  string name = 1;                          // Nonblank, at most 256 bytes.
  string goal = 2;                          // Nonblank, at most 4,096 bytes.
  optional string epic = 3;                 // At most 128 bytes.
  SprintPriority priority = 4;              // Unspecified means normal.
  repeated string depends_on_sprint_ids = 5;// At most 32, of the same project.
  string plan = 6;                          // At most 32,768 bytes, may be empty.
  optional string plan_path = 7;            // A path in the repository, at most 1,024 bytes.
}
message PlanSprintResult { string sprint_id = 1; string label = 2; string phase_id = 3; }

message UpdateSprintRequest {
  string sprint_id = 1;
  optional string name = 2; optional string goal = 3; optional string epic = 4;
  optional SprintPriority priority = 5; optional string plan = 6; optional string plan_path = 7;
  optional SprintIds depends_on = 8;        // Replaces the whole list when present.
}
message SprintIds { repeated string ids = 1; }
message UpdateSprintResult { SprintSummary sprint = 1; }

message MoveSprintRequest {
  string sprint_id = 1;
  string to_phase_id = 2;                   // At most 64 bytes.
  string output = 3;                        // At most 4,096 bytes, may be empty.
  optional string output_url = 4;           // An https link, at most 2,048 bytes.
}
message MoveSprintResult { string phase_id = 1; SprintLane lane = 2; }

message TaskSpec {
  string title = 1;                         // Nonblank, at most 256 bytes.
  string brief = 2;                         // Nonblank, at most 16,384 bytes.
  TaskKind kind = 3;
  repeated string files = 4;                // At most 64 paths, at most 8,192 bytes together.
  repeated string depends_on = 5;           // At most 32: task identifiers, or "#n" for the n-th task of the same call.
  string done_when = 6;                     // At most 4,096 bytes.
  uint32 points = 7;                        // At most 100.
  WorkerComplexity complexity = 8;
  optional string plan_section = 9;         // At most 256 bytes.
}
message AddTasksRequest { string sprint_id = 1; repeated TaskSpec tasks = 2; } // At most 16 tasks, at most 61,440 bytes together.
message AddTasksResult { repeated TaskRef tasks = 1; }
message TaskRef { string task_id = 1; string label = 2; }

message UpdateTaskRequest {
  string task_id = 1;
  optional string title = 2; optional string brief = 3; optional string done_when = 4;
  optional uint32 points = 5; optional WorkerComplexity complexity = 6; optional string plan_section = 7;
  optional TaskPaths files = 8;             // Replaces the whole list when present.
  optional TaskIds depends_on = 9;          // Replaces the whole list when present.
  bool drop = 10;                           // Drops a queued or blocked task.
}
message TaskPaths { repeated string paths = 1; }
message TaskIds { repeated string ids = 1; }
message UpdateTaskResult { TaskSummary task = 1; }

message AssignTaskRequest { string task_id = 1; string worker_id = 2; }
message AssignTaskResult { MessageWorkerDelivery delivery = 1; uint64 turn = 2; }

message ListTasksRequest { optional string sprint_id = 1; repeated TaskState states = 2; }
message ListTasksResult { repeated TaskSummary tasks = 1; bool more = 2; } // At most 128, and at most 61,440 bytes.
message TaskSummary {
  string task_id = 1; string label = 2; string title = 3; TaskKind kind = 4; TaskState state = 5;
  optional string holder_agent_id = 6; string holder_name = 7; bool holder_ended = 8; uint32 points = 9;
}

message ReadTaskRequest { string task_id = 1; }
message ReadTaskResult {
  TaskSummary task = 1;
  string sprint_label = 2; string brief = 3; repeated string files = 4; repeated TaskRef depends_on = 5;
  string done_when = 6; optional string plan_section = 7;
  optional TaskOutcome outcome = 8;         // The last outcome.
  string summary = 9;                       // The last summary, at most 20,480 bytes.
  optional string commit = 10;
  string handoff_note = 11;                 // The summary of the last handoff, cut to 4,096 bytes.
}

message ClaimTaskRequest { optional string task_id = 1; }
message ClaimTaskResult { ReadTaskResult task = 1; }

message FinishTaskRequest {
  string task_id = 1;
  TaskOutcome outcome = 2;
  string summary = 3;                       // Nonblank, at most 20,480 bytes.
  optional string commit = 4;               // 40 or 64 lowercase hexadecimal characters.
  repeated string files_changed = 5;        // At most 256 paths, at most 8,192 bytes together.
}
message FinishTaskResult { TaskState state = 1; }

message PostRequest {
  repeated string to_agent_ids = 1;         // At most 16.
  bool to_lead = 2;                         // The caller's lead.
  bool to_team = 3;                         // The caller's team channel.
  bool to_owner = 4;
  PostKind kind = 5;
  string text = 6;                          // Nonblank, at most 8,192 bytes.
  bool needs_reply = 7;
  optional string reply_to_post_id = 8;
  optional string task_id = 9;
}
message PostResult { string post_id = 1; repeated string woken_agent_ids = 2; }

message ReadPostsRequest { bool include_read = 1; uint32 limit = 2; } // Limit 1 to 32, 0 means 32.
message ReadPostsResult { repeated PostView posts = 1; bool more = 2; }
message PostView {
  string post_id = 1; string channel_name = 2;
  optional string author_agent_id = 3; string author_name = 4; bool from_owner = 5;
  PostKind kind = 6; string text = 7; bool needs_reply = 8;
  optional string reply_to_post_id = 9; optional string task_id = 10;
  google.protobuf.Timestamp sent_at = 11;
}

enum TaskKind { TASK_KIND_UNSPECIFIED = 0; TASK_KIND_BUILD = 1; TASK_KIND_TESTS = 2; TASK_KIND_REVIEW = 3; TASK_KIND_OTHER = 4; }
enum TaskState { TASK_STATE_UNSPECIFIED = 0; TASK_STATE_QUEUED = 1; TASK_STATE_CLAIMED = 2; TASK_STATE_REVIEW = 3; TASK_STATE_BLOCKED = 4; TASK_STATE_DONE = 5; TASK_STATE_DROPPED = 6; }
enum TaskOutcome { TASK_OUTCOME_UNSPECIFIED = 0; TASK_OUTCOME_COMPLETE = 1; TASK_OUTCOME_BLOCKED = 2; TASK_OUTCOME_HANDOFF = 3; }
enum PostKind { POST_KIND_UNSPECIFIED = 0; POST_KIND_NOTE = 1; POST_KIND_QUESTION = 2; POST_KIND_REQUEST = 3; POST_KIND_HANDOFF = 4; POST_KIND_BLOCKED = 5; POST_KIND_DONE = 6; POST_KIND_DECISION = 7; POST_KIND_ANSWER = 8; }
enum SprintPriority { SPRINT_PRIORITY_UNSPECIFIED = 0; SPRINT_PRIORITY_LOW = 1; SPRINT_PRIORITY_NORMAL = 2; SPRINT_PRIORITY_HIGH = 3; }
enum SprintLane { SPRINT_LANE_UNSPECIFIED = 0; SPRINT_LANE_PLANNED = 1; SPRINT_LANE_IN_PROGRESS = 2; SPRINT_LANE_REVIEW = 3; SPRINT_LANE_DONE = 4; }
```

`SprintSummary` holds a sprint's identifier, label, name, phase, lane and the counts of its tasks by state.
The public file below shares `TaskKind`, `TaskState`, `TaskOutcome`, `PostKind`, `SprintPriority` and `SprintLane` by declaring its own copies in package `lgtm.v1`, as `AgentRole` and `WorkerRole` are kept apart today.

**The public interface: a new file `src/contracts/proto/lgtm/v1/work.proto` with `WorkService`.**

| Call | What it does |
|---|---|
| `WatchSprints(project_id or repository_id)` | Every sprint of a project, or of every project of a repository, and its changes. It follows the shared shape of a Watch call. |
| `WatchTasks(project_id)` | Every task of a project and its changes. |
| `WatchChannels(project_id)` | Every channel of a project, with the owner's unread count and the count of posts that wait for a reply. |
| `WatchPosts(project_id)` | Every open post that needs a reply, and the newest 500 posts of the project, and their changes. |
| `ListPosts(project_id, channel_id, before_sequence, limit)` | Older posts of a channel, at most 200 at a time. |
| `CreatePost(project_id, channel_id or to_agent_ids, kind, text, needs_reply, reply_to_post_id, task_id)` | The owner writes a post. It wakes the agent addressees by the same rule as an agent's post. |
| `SetPostAnswered(post_id, answered)` | The owner marks a post answered, or reopens it. |
| `MarkChannelRead(channel_id, sequence)` | The owner's read mark of a channel. |
| `MoveSprint(sprint_id, to_phase_id)` | The owner moves a sprint by any move of its workflow. |
| `RankSprint(sprint_id, before_sprint_id)` | The owner orders a card within its lane. An absent `before_sprint_id` puts it last. |
| `AddTask(sprint_id, TaskSpec)` | The owner adds a task to a sprint whose lane is not done. |
| `GetWorkflow(project_id)` | The project's effective workflow, the file it came from, its SHA-256, and the reason of any override that was not valid. |

The records:

```proto
message Sprint {
  string id = 1; string project_id = 2; uint32 number = 3; string label = 4;
  string name = 5; string goal = 6; optional string epic = 7; SprintPriority priority = 8;
  string phase_id = 9; SprintLane lane = 10; int64 rank = 11;
  repeated string depends_on_sprint_ids = 12;
  string plan = 13; optional string plan_path = 14;
  repeated PhaseOutput outputs = 15;        // One for each move that carried an output.
  TaskCounts task_counts = 16; uint32 points_total = 17; uint32 points_done = 18;
  google.protobuf.Timestamp created_at = 19; google.protobuf.Timestamp phase_entered_at = 20;
  bytes workflow_sha256 = 21;               // The copy of the workflow that the sprint keeps.
}
message PhaseOutput { string phase_id = 1; string text = 2; optional string url = 3; google.protobuf.Timestamp at = 4; bool by_owner = 5; }
message TaskCounts { uint32 queued = 1; uint32 claimed = 2; uint32 review = 3; uint32 blocked = 4; uint32 done = 5; uint32 dropped = 6; }

message Task {
  string id = 1; string project_id = 2; string sprint_id = 3; uint32 number = 4; string label = 5;
  string title = 6; string brief = 7; TaskKind kind = 8; repeated string files = 9;
  repeated string depends_on_task_ids = 10; string done_when = 11; uint32 points = 12;
  WorkerComplexity complexity = 13; optional string plan_section = 14;
  TaskState state = 15; optional string holder_agent_id = 16; bool holder_ended = 17;
  optional TaskOutcome outcome = 18; string summary = 19; optional string commit = 20;
  repeated string files_changed = 21; string handoff_note = 22;
  repeated TaskEvent history = 23;          // At most 128; the oldest are dropped first.
  bool added_by_owner = 24;
}
message TaskEvent {
  google.protobuf.Timestamp at = 1; TaskEventKind kind = 2;
  optional string agent_id = 3; bool by_owner = 4;
  string harness = 5; string model_id = 6; string effort_id = 7; // Of the holder, at a claim.
  optional TaskOutcome outcome = 8; optional string commit = 9; string note = 10; // At most 1,024 bytes.
}
enum TaskEventKind { TASK_EVENT_KIND_UNSPECIFIED = 0; TASK_EVENT_KIND_ADDED = 1; TASK_EVENT_KIND_EDITED = 2; TASK_EVENT_KIND_CLAIMED = 3; TASK_EVENT_KIND_ASSIGNED = 4; TASK_EVENT_KIND_FINISHED = 5; TASK_EVENT_KIND_HOLDER_ENDED = 6; TASK_EVENT_KIND_DROPPED = 7; TASK_EVENT_KIND_REVIEWED = 8; }

message Channel {
  string id = 1; string project_id = 2; ChannelKind kind = 3; string name = 4;
  optional string lead_agent_id = 5;        // The lead of a team channel.
  repeated string member_agent_ids = 6;     // The owner is a member of every channel.
  uint32 owner_unread = 7; uint32 waiting = 8; optional google.protobuf.Timestamp last_post_at = 9;
  bool archived = 10;
}
enum ChannelKind { CHANNEL_KIND_UNSPECIFIED = 0; CHANNEL_KIND_TEAM = 1; CHANNEL_KIND_DIRECT = 2; CHANNEL_KIND_LEADS = 3; }

message Post {
  string id = 1; string project_id = 2; string channel_id = 3; uint64 sequence = 4;
  optional string author_agent_id = 5; bool from_owner = 6;
  PostKind kind = 7; string text = 8;
  repeated string to_agent_ids = 9; bool to_owner = 10;
  bool needs_reply = 11; PostStatus status = 12;
  optional string reply_to_post_id = 13; optional string task_id = 14;
  google.protobuf.Timestamp sent_at = 15; optional google.protobuf.Timestamp answered_at = 16;
}
enum PostStatus { POST_STATUS_UNSPECIFIED = 0; POST_STATUS_NO_REPLY_NEEDED = 1; POST_STATUS_OPEN = 2; POST_STATUS_ANSWERED = 3; POST_STATUS_CLOSED_BY_OWNER = 4; }

message Workflow {
  uint32 version = 1; string name = 2;
  repeated WorkflowPhase phases = 3; repeated WorkflowMove moves = 4; WorkflowSettings settings = 5;
}
message WorkflowPhase { string id = 1; string name = 2; PhaseScope scope = 3; SprintLane lane = 4; string steps = 5; bool first = 6; }
message WorkflowMove { string from_phase_id = 1; string to_phase_id = 2; MoveActor by = 3; string gate = 4; string label = 5; }
message WorkflowSettings {
  bool tests = 1; bool agent_review = 2; bool plan_review = 3; ReviewVendorRule review_vendor = 4;
  bool tests_first = 5; uint32 lead_cap_points = 6;
  uint32 stuck_points = 7; uint32 stuck_share_percent = 8; uint32 stuck_rounds = 9;
  uint32 full_rounds = 10; uint32 approval_from_round = 11;
}
enum PhaseScope { PHASE_SCOPE_UNSPECIFIED = 0; PHASE_SCOPE_PROJECT = 1; PHASE_SCOPE_SPRINT = 2; }
enum MoveActor { MOVE_ACTOR_UNSPECIFIED = 0; MOVE_ACTOR_LEAD = 1; MOVE_ACTOR_OWNER = 2; }
enum ReviewVendorRule { REVIEW_VENDOR_RULE_UNSPECIFIED = 0; REVIEW_VENDOR_RULE_OTHER_PREFERRED = 1; REVIEW_VENDOR_RULE_OTHER_REQUIRED = 2; REVIEW_VENDOR_RULE_ANY = 3; }
enum WorkflowSource { WORKFLOW_SOURCE_UNSPECIFIED = 0; WORKFLOW_SOURCE_SHIPPED = 1; WORKFLOW_SOURCE_SERVER = 2; WORKFLOW_SOURCE_REPOSITORY = 3; }
```

The JSON file uses the same names as `Workflow`.
The gate of a move is a word from a fixed list that the server knows. Sprint B defines the list. A file that names another word is not valid.
The settings of the stuck rule and of the rounds are used from sprint C on.

**The public interface, `src/contracts/proto/lgtm/v1/agents.proto`.**

| Change | What it does |
|---|---|
| `SendMessageRequest` gains `repeated MessageReference references` (next free). | Up to 16 references. Sprint A allows tasks of the agent's project. |
| A new message `MessageReference` | `oneof target { string task_id = 1; }`. Sprint B adds a statement. |
| `ThreadItem` gains `repeated MessageReference references` (next free). | The references of a message. |
| `ThreadItem` gains `optional string post_id` (next free). | The post that a delivered message carries. |

### Work items of sprint A

The rule of 2026-11-30 holds: each item is built from this design, its builder writes the few tests it needs first, and one reviewer of the other vendor checks it.
"Starts after" names the only items that an item waits for.

| Item | Side | What it builds | Files it may edit | Starts after |
|---|---|---|---|---|
| s1-loop-A-K1 | Contract | The amendment of link revision 4, the new `work.proto`, the references of a message, and the generated code. | `src/contracts/proto/lgtm/link/v1/tools.proto`, `src/contracts/proto/lgtm/link/v1/agents.proto`, a new `src/contracts/proto/lgtm/v1/work.proto`, `src/contracts/proto/lgtm/v1/agents.proto`, the generated code under `src/contracts/gen/` | Nothing |
| s1-loop-A-S1 | Server | The Workflow part: the shipped `build-loop.json` with the phases, moves, steps and settings of the build loop, the checks of a valid file, the order of overrides, the copy that a sprint keeps, and `GetWorkflow`. | A new `src/server/internal/workflow/` | s1-loop-A-K1 |
| s1-loop-A-S2 | Server | The Board part: sprints, tasks, readiness, claims, finishing, the history of a task, the moves of the workflow without gates, `WatchSprints`, `WatchTasks`, `MoveSprint`, `RankSprint` and `AddTask`, and the mounting of `WorkService`. | A new `src/server/internal/board/` without `posts.go`, `channels.go` and `migrations/0002_posts.sql`; in `src/server/internal/api/server.go`, the mounting of `WorkService`; in `src/server/internal/app/start.go`, the wiring of the Board and Workflow parts | s1-loop-A-S1 |
| s1-loop-A-S3 | Server | Posts and channels: the channels of a team and the direct channels, the wake rule, the read marks, `WatchChannels`, `WatchPosts`, `ListPosts`, `CreatePost`, `SetPostAnswered` and `MarkChannelRead`. | `src/server/internal/board/posts.go`, `src/server/internal/board/channels.go`, `src/server/internal/board/migrations/0002_posts.sql` | s1-loop-A-S2 |
| s1-loop-A-S4 | Server | The tools: the twelve new tools in the Teams part, the tool set of each start, a worker started on a task, the lines of the notices, the references of `SendMessage`, and the four shipped role files. | `src/server/internal/teams/tools.go`, `src/server/internal/teams/notices.go`, `src/server/internal/teams/roles/shipped/`; in `src/server/internal/agents/`, `workers.go`, `worker_tools.go`, the composing of `StartAgent` in `resume.go`, and `SendMessage` in `actions.go`; in `src/server/internal/projects/create_project.go`, the tool set of a lead's `StartAgent` | s1-loop-A-S3 |
| s1-loop-A-C1 | Client | The tool set of a start: the runner passes it to the tool process, the tool process lists only its tools, the twelve new tools' schemas and requests, and the approval of the new names for Codex. | `src/client/internal/runner/tools.go`, `src/client/internal/runner/tools_socket.go`, `src/client/internal/runner/codex_tools.go`, the reading of `tool_set` in `src/client/internal/runner/runner.go` | s1-loop-A-K1 |
| s1-loop-A-W1 | Website | The Board of a project and of a repository from the server: board, table and roadmap, the filters, the cards with priority, phase, progress and points, moving and ordering cards, the sprint's page with its goal, plan and tasks, the task's page with its history, and Add task. | A new `src/frontend/src/server/work-records.ts`, `src/frontend/src/server/sync.ts`, `src/frontend/src/screens/project.tsx`, `src/frontend/src/texts/en.json`, new files in `src/frontend/e2e/` | s1-loop-A-K1 |
| s1-loop-A-W2 | Website | The Message board from the server: channels with unread and waiting marks, members, search and filters, a post with its recipients, status and task, writing a post and a reply, marking answered, and the references of a task in the composer. | `src/frontend/src/screens/messages.tsx`, the composer in `src/frontend/src/ui.tsx`, `src/frontend/src/server/work-records.ts`, `src/frontend/src/server/sync.ts`, `src/frontend/src/texts/en.json`, new files in `src/frontend/e2e/` | s1-loop-A-W1, for the shared files |
| s1-loop-A-X1 | Stack | The stand-in learns the new tools and the tool sets. The paired checks of sprint A. | New files `src/linktest/part_three_a_*_test.go`, the stand-in in `src/linktest/` | s1-loop-A-K1 |

### How sprint A is proven done

The paired checks run the real server and the real client against a real PostgreSQL, with the stand-in for the harness and a real Git.

| Check | Outcome | What is observed |
|---|---|---|
| LA1 | A lead plans on the board | A stand-in lead calls `plan_sprint` and `add_tasks` with three tasks, one depending on another. `WatchSprints` and `WatchTasks` show the sprint in 3 Plan, in the lane "planned", and the tasks with labels 1.1 to 1.3. With a repository file in the server's workflow folder, a new sprint of that repository gets the file's first phase. |
| LA2 | Workers take tasks | `start_worker` with task 1.1 starts a builder whose first message is the task's brief. The task is claimed, and its history names the harness, model and effort. A second builder's `claim_task` takes the ready task and not the one whose dependency is open. A task that names a file of a claimed task is not ready. A lead's `claim_task` is refused as "not a worker". |
| LA3 | A worker finishes its task | The builder finishes 1.1 as complete with a commit. The task is done, and the lead's notice of that turn names the task and the outcome. A worker that ends its turn holding a task makes a notice that says so. A handoff returns the task to queued with its note, and the next holder's `read_task` shows the note. A stopped holder keeps its claim, and `assign_task` moves the task to another worker. |
| LA4 | Agents post and message each other | A worker posts a question to its lead with a reply needed: the lead's turn begins with it. The lead's reply begins the worker's next turn, and the question is answered. A team note without a reply wakes no agent, and `read_posts` returns it once. |
| LA5 | The owner follows and moves the work | In the browser against a real server, the Board shows the sprint and its tasks. The owner moves the sprint to 4 Build and orders two cards. The owner adds a task, and the lead's thread receives the message about it. The task's page shows its history and summary. |
| LA6 | The owner answers on the Message board | In the browser, a worker's question to the owner shows under "Waiting for a reply" with an unread mark. The owner replies, the worker's turn begins, and the post shows as answered. A message to an agent that names a task shows the task as a link, and the agent receives its title and state. |
| LA7 | All of them, for real | On the everyday stack, the owner gives a real lead a goal. The lead plans a sprint, starts workers on its tasks, and the workers finish them with outcomes. The owner follows the work on the Board and the Message board, and answers a question there. The owner does not open Herdr Synapse. |

LA7 is the owner's own check.
**When LA7 passes, the board of Herdr Synapse is retired.**

## Sprint B: the build loop as the default workflow

### What the owner observes at the end of sprint B

- A new project starts in 1 Define. The lead writes the end result as numbered statements, and the owner reads it on the End result view.
- The owner agrees the end result, and the project moves to 2 Design and teams. Until then, the lead plans no sprint.
- The end result is agreed before any mockup is made. 1 Define writes the end-result page and the owner reads it, and 2 Design and teams makes the mockups of the agreed page first, when screens change. The owner decided this order on 2026-11-20 and confirmed it on 2026-12-05 (issue 1545).
- Each time a sprint enters a phase, the lead receives the steps of that phase from the project's workflow. A workflow file of the owner's changes those steps.
- A move whose condition is not met is refused. A sprint leaves 4 Build only when its tasks are done. Only the owner approves 7 Hand over, except for a fix sprint whose change no person using the product would notice.
- The project lead starts a team lead for a sprint. The team lead runs its own workers. The Team view shows each team with its lead, branch, agents and tasks.
- When a build or tests task finishes, a review task appears. The lead starts a reviewer for it without naming a harness, and the server chooses a harness of the other vendor. The reviewer works on the builder's commit. A pass makes the task done, and a request for changes returns it to its builder.
- The Status view shows the phases with their timing and outputs, the conditions of the next moves, the fix sprints with their reasons, and the agents that work, wait or idle.

### Rules of sprint B

**The gates of a move.**

The gate of a move is one of these words.
The server checks it when the lead or the owner makes the move.

| Gate | Met when |
|---|---|
| `end_result_agreed` | The owner agreed the project's end result. |
| `tasks_done` | Every task of the sprint is done or dropped. |
| `review_closed` | No task of the sprint is in review. From sprint C on, also: the sprint's product review has no open blocker or major, and no stuck statement waits for the owner. |
| `fix_users_cannot_see` | The sprint is a fix sprint, and the lead states with the move that no person using the product would notice the change. |

- A move without a gate is always allowed to its actor.
- The lead's move with an unmet gate is refused with the kind "gate not met" and the server's sentence.
- The owner may make a move whose gate is not met. The website asks the owner to confirm it, and the sprint's output records that the owner overrode the gate.
- The shipped build loop sets these gates: 1 Define to 2 Design and teams by the owner with `end_result_agreed`; 4 Build to 5 Verify by the lead with `tasks_done`; 6 Review to 7 Hand over by the lead with `review_closed`; 7 Hand over to Done by the owner; and 7 Hand over to Done by the lead with `fix_users_cannot_see`.
- The moves back of the build loop need no gate: "plan wrong", "failure report", "fix, re-verify" and "design wrong" by the lead, and "small change" and "big change" by the owner.

**The steps of a phase reach the lead.**

- When a sprint or the project enters a phase, the server sends the lead of the sprint's team a message from LGTM Studio. It holds the phase's name, the phase's steps, the settings that apply, and the moves out of the phase with their gates.
- The text is the copy of the workflow that the sprint keeps. It is at most 32 kibibytes.
- **This is how LGTM Studio runs the workflow.** The lead carries out the steps. The server holds the gates, the claims, the reviews and, from sprint C on, the rounds and the stuck rule. These are the steps that the build loop marks as steps that an agent must not control.

**The end result.**

- Each project has one end result: its goal, a draft or agreed state, numbered statements, exclusions, and next steps of at most 4 kibibytes.
- The lead writes it with `write_end_result`. A new statement gets the next number. A statement keeps its number when its text changes. The server keeps each earlier wording with the revision it belonged to.
- The owner agrees the end result on the website, which makes the move from 1 Define to 2 Design and teams.
- The shipped steps make no mockup in 1 Define. 2 Design and teams first asks whether screens change. When they do, the mockups are made from the agreed end-result page, and the owner opens them before the teams are planned. When they do not, the step goes on to the tests without mockups. The user-flow tests use the mockups when they exist.
- After the owner agreed, the lead's `write_end_result` is refused. The owner reopens the end result to make it a draft again. From sprint C on, the owner's decision about a stuck statement also changes a statement.
- `plan_sprint` is refused while the project is in 1 Define.
- A sprint names the statements that it delivers. The End result view shows, for each statement, the sprints that deliver it and their phase.
- A message to the lead may name statements as references. The lead receives their number and text.

**Team leads.**

- A team lead is a new role. Only the project lead starts one, with `start_worker`, the role "team lead" and a sprint.
- The team lead gets the tools of a lead. It plans no sprint. It adds tasks, gives tasks, moves the phases and starts workers for the sprints of its team only.
- A team lead cannot start a team lead. A project has at most two levels below its project lead.
- A team lead works in its own worktree on a branch of its own. The server chooses `lgtm/team-<number>-<six characters>` when the project lead names none. Its workers' worktrees are made from the team lead's commit, by the rule of sprint 9.
- A team lead's permission level is at most the project lead's, and its workers' levels are at most its own.
- A team lead's workers send their notices to the team lead. The team lead's own turns send notices to the project lead, as for any worker.
- Each lead has a team record: its name, its lead, its branch and its sprints. The project lead's team is named after the project. A team lead's team is named "Team 1", "Team 2", and so on.
- Each team has a channel. The project lead and its team leads share the project's Leads channel.
- The owner deletes a team when its agents have ended and none of its tasks is queued or claimed. The team's channel is archived, and its posts stay readable.

**Reviews of the other vendor, through the registry.**

- The registry file gains the vendor of each model choice, and the default vendor of each harness: Anthropic for Claude Code, and OpenAI for Codex.
- When a build or tests task finishes as complete and agent review is on, the task goes to review. The server adds a review task to the same sprint: its subject is the finished task, its title is "Review" and the subject's label, its complexity is the subject's, and its brief is composed by the server from the subject's brief, "done when" checks, summary and commit. The server cuts the summary so that the brief stays within 16 kibibytes, and the reviewer reads the rest with `read_task`.
- The lead starts a reviewer on the review task with `start_worker`. The harness may now be left out.
- **The server chooses the reviewer's harness.** It takes the harnesses of the registry in the order of the file, keeps those that are signed in on the machine, and picks the first whose vendor differs from the vendor of the subject's holder. Part 4, usage of each account, also drops a harness that is nearly out of usage.
- When no harness of another vendor is available, the workflow's rule decides. "Other preferred" picks the same vendor, and the answer and the review task say so. "Other required" refuses the call. "Any" picks the lead's harness.
- A harness that the lead names is checked by the same rule.
- The holder of a subject never holds its review.
- The reviewer's worktree is made on a branch that the server chooses, from the subject's commit. A subject without a commit gives the head of its holder's branch.
- The reviewer finishes the review task with a verdict, pass or changes, a grade from 0 to 10, and the flags of the model ledger: unverified claim, instruction breach, test gaming, scope creep and stub.
- A pass makes the subject done. A request for changes returns the subject to claimed by its last holder. When that holder is living, the server delivers the review's summary to it as a message. The lead hears both through the notice.
- The model and the effort of a reviewer come from the registry by its role and complexity, as for every worker.

**Tests first.**

- A build task may name the tests task of the same item. It then depends on that tests task.
- With tests written first, the agent that finished the tests task never claims, and is never given, the build task. The refusal names the rule.

**Fix sprints.**

- The lead plans a fix sprint with `plan_sprint` and a reason. The Board and the Status view mark it and show its reason.

**The points of a lead.**

- When the workflow sets a cap of points, a claim is refused while the claimed tasks of the team would hold more points than the cap. The shipped build loop sets no cap.

**What the lead still does with its own shell in stage 1.**

These steps of the build loop stay in the steps text that the lead receives, and the server does not enforce them in stage 1:
the full-run report of the starting commit, the test runner's narrow runs, the merge through a passing report with a temporary branch, the script that fails a changed frozen test, the risky tests broken on a temporary branch, the user-flow tests of 2 Design and teams, the full suite of 5 Verify, the comparison of the plans of several teams, the check of a plan's citations, the evaluation round and the model ledger, and the nightly run of 8 Keep running.
A check that LGTM Studio runs belongs to the Actions of part 9, the rest of the website.

### Tools in sprint B

| Change | What it does |
|---|---|
| `write_end_result`, a new tool of the project lead | It takes statements, each with an optional number and a text of at most 2,048 bytes and whether it is an exclusion; the numbers to remove; and the next steps. It returns the revision and every statement's number. |
| `start_worker` | The role "team lead" with a sprint. The harness may be empty. The answer says whether a review runs on the same vendor. |
| `plan_sprint` and `update_sprint` | The statements that the sprint delivers, at most 128. Whether it is a fix sprint, and its reason of at most 1,024 bytes. |
| `add_tasks` and `update_task` | A build task's tests task. |
| `move_sprint` | Whether the lead states that no person using the product would notice the change. |
| `finish_task` | For a review task: the verdict, the grade and the flags. |
| `move_project` | The project lead moves the project between the project's phases by the moves that the workflow gives the lead. |

### Contract changes of sprint B

**Link revision 4, `src/contracts/proto/lgtm/link/v1/agents.proto`.**

| Change | What it carries |
|---|---|
| `StartAgent` gains `optional string worktree_start_point` (next free). | A commit or a branch, at most 255 bytes, from which the runner creates `worktree_branch` when the branch does not exist. Absent means the lead's commit, as in sprint 9. |

**Link revision 4, `src/contracts/proto/lgtm/link/v1/tools.proto`.**

| Change | What it carries |
|---|---|
| `WorkerRole` gains `WORKER_ROLE_TEAM_LEAD` (next free). | A team lead. |
| `StartWorkerRequest` gains `optional string sprint_id` (next free). | The sprint of a team lead. |
| `StartWorkerRequest.harness` | May be empty: the server chooses, by the rule of reviews for a review task, and the lead's harness otherwise. |
| `StartWorkerResult` gains `string harness` and `bool same_vendor` (next free). | The harness that the worker starts on, and whether a review runs on the subject's vendor. |
| `PlanSprintRequest` and `UpdateSprintRequest` gain `repeated uint32 statements`, `bool fix` and `optional string fix_reason` (next free). | The statements a sprint delivers, and a fix sprint. |
| `TaskSpec` and `UpdateTaskRequest` gain `optional string tests_task_id` (next free). | The tests task of a build task. |
| `MoveSprintRequest` gains `bool users_cannot_see` (next free). | The lead's statement for the gate `fix_users_cannot_see`. |
| `FinishTaskRequest` gains `ReviewVerdict verdict`, `optional uint32 grade` and `repeated LedgerFlag flags` (next free). | The result of a review task. |
| `CallToolRequest.tool` gains `WriteEndResultRequest write_end_result` and `MoveProjectRequest move_project`; `CallToolResponse.result` gains their results (next free). | The two new tools. |
| `ToolRefusalKind` gains `GATE_NOT_MET`, `END_RESULT_AGREED`, `PROJECT_IN_DEFINE`, `NOT_PROJECT_LEAD`, `NO_OTHER_VENDOR`, `TESTS_AUTHOR` and `POINTS_CAP`, each next free. | The new refusals. |

```proto
message WriteEndResultRequest {
  repeated StatementSpec statements = 1;    // At most 128.
  repeated uint32 remove_numbers = 2;
  optional string next_steps = 3;           // At most 4,096 bytes.
}
message StatementSpec { optional uint32 number = 1; string text = 2; bool exclusion = 3; } // Text at most 2,048 bytes.
message WriteEndResultResult { uint32 revision = 1; repeated uint32 numbers = 2; }
message MoveProjectRequest { string to_phase_id = 1; string output = 2; optional string output_url = 3; }
message MoveProjectResult { string phase_id = 1; }
enum ReviewVerdict { REVIEW_VERDICT_UNSPECIFIED = 0; REVIEW_VERDICT_PASS = 1; REVIEW_VERDICT_CHANGES = 2; }
enum LedgerFlag { LEDGER_FLAG_UNSPECIFIED = 0; LEDGER_FLAG_UNVERIFIED_CLAIM = 1; LEDGER_FLAG_INSTRUCTION_BREACH = 2; LEDGER_FLAG_TEST_GAMING = 3; LEDGER_FLAG_SCOPE_CREEP = 4; LEDGER_FLAG_STUB = 5; }
```

**The public interface.**

| Change | What it does |
|---|---|
| `AgentRole` in `agents.proto` gains `AGENT_ROLE_TEAM_LEAD` (next free). | A team lead. |
| `Agent` gains `optional string team_id` (next free). | The team that the agent belongs to. |
| `MessageReference.target` gains `uint32 statement_number` (next free). | A statement of the project's end result. |
| `WorkService` gains `WatchTeams(project_id)` and `DeleteTeam(team_id)`. | The teams of a project, and the owner's deletion of a team. |
| `WorkService` gains `WatchProjectStages(project_id or nothing)`, `AgreeEndResult(project_id, revision)`, `ReopenEndResult(project_id)` and `MoveProject(project_id, to_phase_id)`. | The project's phase and end result, and the owner's actions on them. `AgreeEndResult` refuses a revision that is not the newest. |
| `Sprint` gains `string team_id`, `repeated uint32 statements`, `bool fix`, `optional string fix_reason` and `repeated GateState next_moves` (next free). | The team, the statements, the fix sprint, and each move out of the current phase with whether its gate is met and the server's sentence. |
| `Task` gains `optional string tests_task_id`, `optional string subject_task_id`, `repeated string review_task_ids`, `optional ReviewVerdict verdict`, `optional uint32 grade`, `repeated LedgerFlag flags`, `bool same_vendor` and `string holder_vendor` (next free). | The links between tests, builds and reviews, and the result of a review. |
| `PhaseOutput` gains `bool gate_overridden` (next free). | The owner moved past an unmet gate. |
| `ChannelKind` | `CHANNEL_KIND_LEADS` is used from sprint B. |

```proto
message Team {
  string id = 1; string project_id = 2; string name = 3; string lead_agent_id = 4;
  optional string branch = 5; repeated string sprint_ids = 6; bool deleted = 7;
  google.protobuf.Timestamp created_at = 8;
}
message ProjectStage {
  string id = 1;                            // The project's identifier.
  string phase_id = 2; google.protobuf.Timestamp phase_entered_at = 3;
  repeated PhaseOutput outputs = 4;
  EndResult end_result = 5;
}
message EndResult {
  string goal = 1; uint32 revision = 2; bool agreed = 3; optional uint32 agreed_revision = 4;
  optional google.protobuf.Timestamp agreed_at = 5;
  repeated Statement statements = 6; string next_steps = 7;
}
message Statement {
  uint32 number = 1; string text = 2; bool exclusion = 3; bool removed = 4;
  repeated EarlierWording earlier = 5;      // At most 16, newest first.
}
message EarlierWording { uint32 revision = 1; string text = 2; google.protobuf.Timestamp until = 3; }
message GateState { string to_phase_id = 1; MoveActor by = 2; string gate = 3; bool met = 4; string sentence = 5; }
```

`MoveSprint` gains `bool override_gate` (next free). Without it, an unmet gate is refused with `failed_precondition` and the server's sentence.

### Work items of sprint B

| Item | Side | What it builds | Files it may edit | Starts after |
|---|---|---|---|---|
| s1-loop-B-K1 | Contract | The amendment of link revision 4 and of `work.proto` and `agents.proto` for sprint B, with the generated code. | `src/contracts/proto/lgtm/link/v1/tools.proto`, `src/contracts/proto/lgtm/link/v1/agents.proto`, `src/contracts/proto/lgtm/v1/work.proto`, `src/contracts/proto/lgtm/v1/agents.proto`, the generated code under `src/contracts/gen/` | Sprint A |
| s1-loop-B-S1 | Server | Gates and phases: the gate words, the checks of a move by the lead and the owner, the owner's override, the project's phase, `move_project` and `MoveProject`, the message of a phase's steps to the lead, and the shipped file's gates. | `src/server/internal/workflow/`, the moves in `src/server/internal/board/sprints.go`, a new `src/server/internal/board/stages.go`, a new `src/server/internal/board/migrations/0003_stages.sql` | s1-loop-B-K1 |
| s1-loop-B-S2 | Server | The end result: `write_end_result`, the earlier wordings, `WatchProjectStages`, `AgreeEndResult`, `ReopenEndResult`, the refusal of planning in 1 Define, the statements of a sprint, and the statement references of `SendMessage`. | A new `src/server/internal/board/end_result.go`; `src/server/internal/board/stages.go`; `SendMessage` in `src/server/internal/agents/actions.go` | s1-loop-B-S1 |
| s1-loop-B-S3 | Server | Team leads: the role, its tools' scope, the depth, the ceiling, the team branch, the team records, `WatchTeams`, `DeleteTeam`, the Leads channel, and the shipped file `team-lead.md`. | `src/server/internal/agents/workers.go`, `src/server/internal/agents/models.go`, a new `src/server/internal/agents/migrations/` file for the team, `src/server/internal/teams/tools.go`, `src/server/internal/teams/roles/` with a new `shipped/team-lead.md`, a new `src/server/internal/board/teams.go`, `src/server/internal/board/channels.go` | s1-loop-B-K1 |
| s1-loop-B-S4 | Server | Reviews of the other vendor: the vendors in the registry, the choice of a harness, the review task that the server adds, the reviewer's start point, the verdict and its effects, tests first, and the cap of points. | `src/server/internal/teams/selection/`, a new `src/server/internal/board/reviews.go`, `src/server/internal/board/tasks.go`, `src/server/internal/agents/workers.go`, the shipped role files of the lead, the builder and the reviewer | s1-loop-B-S3, for `workers.go` and `tools.go`; and the item of part 4 that edits `selection/registry.go` |
| s1-loop-B-C1 | Client | The start point of a worktree, and the schemas of the new tools and fields. | `src/client/internal/runner/worktree.go`, `src/client/internal/runner/tools.go`, `src/client/internal/runner/codex_tools.go` | s1-loop-B-K1 |
| s1-loop-B-W1 | Website | The End result view from the server: the draft and agreed states, the statements with their earlier wordings, sprints and evidence, Agree and Reopen, and the statement references in the composer. | `src/frontend/src/screens/mission.tsx`, the composer in `src/frontend/src/ui.tsx`, `src/frontend/src/server/work-records.ts`, `src/frontend/src/server/sync.ts`, `src/frontend/src/texts/en.json`, new files in `src/frontend/e2e/` | s1-loop-B-K1 |
| s1-loop-B-W2 | Website | The Status view's Overview: the phases with their timing and outputs, the next moves with their gates, the fix sprints, the agents that work, wait or idle; the owner's move with an override; the Team page and the switch between leads; the Command center's phase progress, active sprints and finished tasks; and the hand-over link. | `src/frontend/src/screens/workflow.tsx`, `src/frontend/src/screens/project.tsx`, `src/frontend/src/screens/center.tsx`, `src/frontend/src/app.tsx`, `src/frontend/src/server/work-records.ts`, `src/frontend/src/server/sync.ts`, `src/frontend/src/texts/en.json`, new files in `src/frontend/e2e/` | s1-loop-B-W1, for the shared files |
| s1-loop-B-X1 | Stack | The stand-in learns the new tools and reports the start point. The paired checks of sprint B. | New files `src/linktest/part_three_b_*_test.go`, the stand-in in `src/linktest/` | s1-loop-B-K1 |

### How sprint B is proven done

| Check | Outcome | What is observed |
|---|---|---|
| LB1 | The project moves through the phases | A stand-in lead's `move_sprint` from 4 Build to 5 Verify is refused while a task is claimed, and allowed when every task is done. Its move from 7 Hand over to Done is refused. A fix sprint makes that move with `users_cannot_see`. The owner's `MoveSprint` past an unmet gate needs `override_gate`, and the output records the override. |
| LB2 | The steps of a phase reach the lead | A sprint that enters 4 Build gives the lead a message with the build steps of the shipped file. With a server file whose build steps differ, a new sprint's lead receives those steps. An old sprint keeps its copy. |
| LB3 | The owner agrees the end result | `plan_sprint` is refused in 1 Define. The lead writes three statements and changes one. In the browser, the End result view shows the draft with the earlier wording. The owner agrees, the project enters 2 Design and teams, and the lead's next `write_end_result` is refused. Reopen makes it a draft again. |
| LB4 | A team lead runs its team | The project lead starts a team lead for a sprint. The team lead starts a builder, whose worktree is made from the team lead's commit. The team lead's `start_worker` with the role "team lead" is refused. The builder's notice reaches the team lead, and the team lead's notice reaches the project lead. The Team page shows both teams. |
| LB5 | Every change gets a review of the other vendor | A Claude Code builder finishes a build task with a commit. A review task appears. `start_worker` for it without a harness starts the reviewer on Codex, in a worktree made from the builder's commit. A pass makes the build task done. A request for changes returns it to the builder, and the builder's turn begins with the review's summary. |
| LB6 | Every change gets a review of the other vendor | On a machine with only Claude Code signed in, the review starts on Claude Code with `same_vendor` under "other preferred", and is refused under "other required". The builder of a task cannot hold its review. |
| LB7 | A test writer never builds its own tests' item | The test writer that finished a tests task is refused the build task that names it, by `claim_task` and by `assign_task`. |
| LB8 | All of them, for real | On the everyday stack, the owner starts a project, agrees the end result, and watches a sprint go from 3 Plan to 7 Hand over. A Claude Code builder's work is reviewed by a Codex reviewer, and the reverse. The owner approves the hand-over on the Status view. |

LB8 is the owner's own check.

## Sprint C: review rounds and stuck statements

### What the owner observes at the end of sprint C

- The lead opens a review round of a sprint's plan or of its finished product. Reviewers finish with findings that name a statement and a severity.
- The Status view's Reviews show each review with its rounds, its verdict, the points of each statement in each round, and each reviewer's grade.
- When a statement is stuck, the review stops. The bell and the Status view show the statement with its points. The owner keeps, changes or drops it.
- A changed or dropped statement of the end result shows its earlier wording. The lead receives the owner's decision, and the review continues.
- From round 5 on, the next round waits for the owner's approval. The owner approves it, or tells the lead to stop reviewing and go on with the work.

### Rules of sprint C

- A review series belongs to one sprint and is of one kind: a plan review in 3 Plan, or a product review in 6 Review. A plan review exists only when the workflow's plan review is on.
- The lead opens each round with `start_review_round`. Its reviewers are review tasks of that round, started with `start_worker` as in sprint B. The lead names the lens of each reviewer in its brief.
- **A statement** is a numbered line that a finding names: `E` and a number for the end result, `P` and a number for a line of the sprint's plan, or `O` and a number for an answer of the owner in the series. The reviewer picks it from the list that its brief holds. A finding without a statement counts no points.
- A plan review's finding has a severity: minor, major or blocker. A product review's finding has a risk score, and the server turns it into a severity: under 150 is minor, 150 to 399 is major, and 400 or more is a blocker.
- A minor is 1 point, a major 3 and a blocker 9.
- The lead closes a round with `close_review_round`, naming the findings that repeat another. The server merges them, and adds up the points of each statement.
- **A statement is stuck** when, in one round, it has at least 12 points and at least 30% of the round's points, or when it has drawn a major or a blocker in 3 rounds of the series. The numbers come from the workflow's settings.
- A stuck statement stops the series. Every stuck statement of the round goes to the owner at once, as one entry on the bell and on the Status view. `start_review_round` is refused while one waits.
- The owner keeps, changes or drops each stuck statement, with an optional note. A change of an `E` statement changes the end result and keeps its earlier wording. A drop of an `E` statement makes it an exclusion. The server sends the lead the decision, to write into the plan. The statement's count starts again.
- **Rounds.** Rounds 1 to 3 are full reviews. After round 3, a round opens only while a blocker or a major is open, and it looks only for those. From round 5 on, a round opens only after the owner approved it. The owner may instead tell the lead to stop reviewing and go on, and the series then ends as accepted.
- A change of the plan's scope by the owner starts the count again for the changed part. The lead opens such a round with the scope's reason, and it is a full review.
- The gate `review_closed` from sprint C also needs the sprint's product review to be clean or accepted, with no stuck statement waiting.
- Each review task keeps its grade and flags, as in sprint B. The Reviews view shows them for each reviewer and round.

### Contract changes of sprint C

**Link revision 4, `src/contracts/proto/lgtm/link/v1/tools.proto`.**

| Change | What it carries |
|---|---|
| `CallToolRequest.tool` gains `StartReviewRoundRequest start_review_round` and `CloseReviewRoundRequest close_review_round`; `CallToolResponse.result` gains their results (next free). | The two new tools of a lead. |
| `FinishTaskRequest` gains `repeated Finding findings` (next free). | At most 48 findings of a review task of a round. |
| `ToolRefusalKind` gains `REVIEW_CLEAN`, `ROUND_NEEDS_APPROVAL`, `STATEMENT_STUCK`, `PLAN_REVIEW_OFF` and `SERIES_UNKNOWN`, each next free. | The new refusals. |

```proto
message StartReviewRoundRequest {
  string sprint_id = 1; ReviewSeriesKind kind = 2;
  optional string scope_change = 3;         // At most 1,024 bytes. Starts the count again for a changed part.
}
message StartReviewRoundResult { string series_id = 1; uint32 round = 2; ReviewRoundMode mode = 3; }
message CloseReviewRoundRequest { string series_id = 1; uint32 round = 2; repeated FindingGroup repeats = 3; }
message FindingGroup { repeated string finding_ids = 1; } // The first is kept, and the others repeat it.
message CloseReviewRoundResult { ReviewSeriesState state = 1; repeated StatementScore scores = 2; }
message Finding {
  string statement = 1;                     // Such as E3, P12 or O1, at most 16 bytes. Empty for none.
  FindingSeverity severity = 2;             // For a plan review.
  optional uint32 risk_score = 3;           // For a product review.
  string text = 4;                          // Nonblank, at most 384 bytes.
}
message StatementScore { string statement = 1; uint32 points = 2; uint32 share_percent = 3; bool stuck = 4; }
enum ReviewSeriesKind { REVIEW_SERIES_KIND_UNSPECIFIED = 0; REVIEW_SERIES_KIND_PLAN = 1; REVIEW_SERIES_KIND_PRODUCT = 2; }
enum ReviewRoundMode { REVIEW_ROUND_MODE_UNSPECIFIED = 0; REVIEW_ROUND_MODE_FULL = 1; REVIEW_ROUND_MODE_BLOCKERS_AND_MAJORS = 2; }
enum ReviewSeriesState { REVIEW_SERIES_STATE_UNSPECIFIED = 0; OPEN = 1; CLEAN = 2; STUCK = 3; WAITING_FOR_APPROVAL = 4; ACCEPTED = 5; }
enum FindingSeverity { FINDING_SEVERITY_UNSPECIFIED = 0; MINOR = 1; MAJOR = 2; BLOCKER = 3; }
```

`StartWorkerRequest` for a review task of a round needs no new field: the review task names its series and round.

**The public interface, `work.proto`.**

| Change | What it does |
|---|---|
| `WatchReviews(project_id)` | Every review series of a project, with its rounds, findings, scores, stuck statements and the owner's decisions. |
| `DecideStatement(series_id, statement, decision, text, note)` | The owner keeps, changes or drops a stuck statement. The decision is keep, change or drop. A change carries the new text. |
| `ApproveReviewRound(series_id, round, approve, note)` | The owner approves the next round, or ends the series as accepted. |
| `Task` gains `optional string series_id` and `optional uint32 round` (next free). | A review task of a round. |

```proto
message ReviewSeries {
  string id = 1; string project_id = 2; string sprint_id = 3; ReviewSeriesKind kind = 4;
  ReviewSeriesState state = 5; repeated ReviewRound rounds = 6; repeated StuckStatement stuck = 7;
}
message ReviewRound {
  uint32 number = 1; ReviewRoundMode mode = 2; bool approved_by_owner = 3; optional string scope_change = 4;
  repeated FindingRecord findings = 5; repeated StatementScore scores = 6;
  google.protobuf.Timestamp opened_at = 7; optional google.protobuf.Timestamp closed_at = 8;
}
message FindingRecord {
  string id = 1; string review_task_id = 2; Finding finding = 3; FindingSeverity settled = 4;
  optional string repeats_finding_id = 5;
}
message StuckStatement {
  string statement = 1; string text = 2; uint32 round = 3; string reason = 4;
  optional StatementDecision decision = 5; optional string new_text = 6; string note = 7;
  optional google.protobuf.Timestamp decided_at = 8;
}
enum StatementDecision { STATEMENT_DECISION_UNSPECIFIED = 0; KEEP = 1; CHANGE = 2; DROP = 3; }
```

The enum values are written short here. In the file each carries the prefix of its enum, as every enum of the contract does.

### Work items of sprint C

| Item | Side | What it builds | Files it may edit | Starts after |
|---|---|---|---|---|
| s1-loop-C-K1 | Contract | The amendment of link revision 4 and of `work.proto` for sprint C, with the generated code. | `src/contracts/proto/lgtm/link/v1/tools.proto`, `src/contracts/proto/lgtm/v1/work.proto`, the generated code under `src/contracts/gen/` | Sprint B |
| s1-loop-C-S1 | Server | The Reviews part: series, rounds, findings, the merge of repeats, the points, the stuck rule, the rules of rounds, `WatchReviews`, `DecideStatement`, `ApproveReviewRound`, the change of the end result, the bell entry, and the gate `review_closed` with series. | A new `src/server/internal/reviews/`; `src/server/internal/teams/tools.go`; `src/server/internal/board/end_result.go`; the gate in `src/server/internal/workflow/`; the mounting in `src/server/internal/api/server.go` and `src/server/internal/app/start.go` | s1-loop-C-K1 |
| s1-loop-C-C1 | Client | The schemas of the two new tools and of the findings. | `src/client/internal/runner/tools.go`, `src/client/internal/runner/codex_tools.go` | s1-loop-C-K1 |
| s1-loop-C-W1 | Website | The Reviews of the Status view, the stuck card with keep, change and drop on the Overview and the bell, and the approval of a round. | `src/frontend/src/screens/workflow.tsx`, `src/frontend/src/app.tsx`, `src/frontend/src/server/work-records.ts`, `src/frontend/src/server/sync.ts`, `src/frontend/src/texts/en.json`, new files in `src/frontend/e2e/` | s1-loop-C-K1 |
| s1-loop-C-X1 | Stack | The paired checks of sprint C. | New files `src/linktest/part_three_c_*_test.go`, the stand-in in `src/linktest/` | s1-loop-C-K1 |

### How sprint C is proven done

| Check | Outcome | What is observed |
|---|---|---|
| LC1 | Rounds follow the build loop | Rounds 1 to 3 open as full reviews. Round 4 is refused while no blocker or major is open, and opens for blockers and majors when one is. Round 5 is refused until the owner approves it. The owner's "stop and go on" ends the series as accepted, and `review_closed` is met. |
| LC2 | A stuck statement stops the review | Three reviewers of one round give statement E2 one blocker and one major, 12 points of 30. The round closes as stuck, and `start_review_round` is refused. A statement with a major in three rounds is stuck as well. Two findings marked as repeats count once. |
| LC3 | The owner decides a stuck statement | In the browser, the bell and the Overview show the stuck statement with its points. The owner changes its text. The End result shows the new text and the earlier wording. The lead receives the decision, the count starts again, and the next round opens. |
| LC4 | The owner reads the reviews | In the browser, the Reviews view shows a plan review's three rounds, each reviewer's grade and flags, and the findings with their points and outcomes. |
| LC5 | All of them, for real | On the everyday stack, with plan review on, a real lead runs a plan review with reviewers of both vendors. The owner answers a stuck statement or approves a late round on the website. |

LC5 is the owner's own check.

## The lines of the website checklist

These are the lines of `docs/website-checklist.md` that name this part.
"Left" names a line, or a part of a line, that this design does not make real, with the reason.

| Line | Sprint |
|---|---|
| Discuss the goal and see the lead turn replies into a draft with statements and next steps. | B |
| Agree to the draft and continue to design or planning. | B |
| See phase progress, active sprints and completed-task throughput. | B |
| See checks, usage and recent commits. | Left: checks wait for the Actions of part 9, usage for part 4, and commits for the Git view. |
| Switch between the project lead and another team lead. | B |
| Add or remove task and file references for a message. | A for tasks, B for statements. Left: files wait for the Files view of part 9. |
| Read a worker's conversation and go to its lead when direct replies are disabled. | Left: no setting disables direct replies in the Go rewrite. The owner can write to every worker today. |
| See teams, their branch and lead, and their agents and assignments. | B |
| See an agent's current work, team, tasks, uncommitted changes and commits. | A for tasks, B for the team. Left: uncommitted changes and commits wait for the Git view. |
| See working, waiting and idle agents and open their conversations from the activity list. | B |
| The eleven lines of "Tasks and the board" that name this part. | A, and B for the team, the statements and the conditions of a lane. Left: requests attached to a sprint wait for part 2, permissions. Opening a task's changed files or commits waits for the Files and Git views. |
| See the goal, the state, the numbered statements, exclusions and next steps. | B |
| Inspect a statement's earlier wording, delivery status, evidence and related questions. | B. Left: related questions wait for part 2's questions. |
| Reply to the lead about a specific statement. | B |
| See active teams for the end result and follow their work. | B |
| Open the finished-page or pull-request link from Hand over. | B, as the output of the move into 7 Hand over. |
| See build-loop phases, timing and outputs. | B |
| See current checks, workflow gates and fix sprints. | B. Left: checks wait for the Actions of part 9. |
| See a stuck statement and decide whether to keep, change or drop it. | C |
| Choose a plan or product review and see its verdict and reviewer scores across rounds. | C |
| See the findings of a round, their points and outcomes, and their statements. | C |
| The eight lines of "Messages and posts". | A |
| See a sample memory-file edit in the lead's tool output. | Left: memories have no part yet. |
| Set when the lead may plan or start work, and see or withdraw a grant. | Left: in the build loop the owner's agreement of the end result gates the planning. A separate grant belongs to part 2, permissions, if the owner wants it. |
| Delete a team after its agents stop and its tasks move away. | B |
| Set team-specific need-to-know message visibility. | Left: every agent of a team reads its team's channel, and no agent reads another team's channel. A finer rule waits for the owner. |

The workflow editor's lines (browse, clone, edit, version, delete a workflow) belong to part 9, the rest of the website.
This part gives the editor its file format, the order of overrides, and `GetWorkflow`.
Until part 9, the owner edits an override file on the server's disk.

## Where this part meets the other four parts of stage 1

- **Part 1, full survival.** Sprints, tasks, claims and posts live on the server, so a restart keeps them. A claim stays with a holder that a restart ended, and the resumed holder keeps its task. A post's delivery is a message, and it follows survival's rules for messages.
- **Part 2, permissions.** A team lead's level is at most the project lead's, by the same ceiling as a worker's. A post to the owner that needs a reply is the Message board's form of an agent's question. If part 2 adds a record for an agent's question to the owner, such a post is shown through it as well; the orchestrator decides at the merge.
- **Part 4, usage of each account.** The choice of a reviewer's harness drops a harness that part 4 marks as nearly out. Both parts edit `src/server/internal/teams/selection/`, so part 4's item lands first.
- **Part 5, repositories in full.** This part works inside one project. Several projects on one repository, and the agent of a repository that coordinates them, belong to part 5. The Board of a repository shows the sprints of all its projects through `WatchSprints` with a repository.
- **Shared files.** `src/server/internal/teams/tools.go`, `src/server/internal/agents/workers.go`, `src/server/internal/api/server.go`, `src/server/internal/app/start.go`, `src/client/internal/runner/tools.go`, `src/frontend/src/server/sync.ts` and `src/frontend/src/texts/en.json` are likely edited by other parts too. The orchestrator orders those items.

## What the owner asked for, and what this design adds

### What the owner asked for

- On 2026-12-01, stage 1's part 3: a lead plans on a board, workers claim tasks, agents post and message each other, the build loop runs as the overridable default workflow, and reviews of the other vendor are chosen through the selection registry. This replaces the board of Herdr Synapse.
- On 2026-11-05, the build loop as the default workflow, the order of overrides, the stuck rule, and the rule that agents cannot edit a workflow.
- On 2026-11-11, the rounds that wait for the owner's approval.
- On 2026-11-14, the grades of reviews on the ledger's scale.
- On 2026-11-28 and 2026-11-30, one review of the other vendor for each change.
- On 2026-12-01, the selection registry as the way a lead starts agents.
- The website's existing views that the checklist places in this part: the Board, the Message board, the Team page, the End result, and the Status view's Overview and Reviews.

### Additions for the owner's yes

None of these is in the work items.

1. **The runner checks a finished task's commit.** Before it relays `finish_task` with a commit, the runner checks that the worker's folder holds that commit, and refuses the call with one sentence otherwise. Reason: a result that names a commit that does not exist is the ledger's flag "unverified claim", and the runner can catch it for free.
2. **A bell entry for a post to the owner that waits for a reply.** Reason: the owner works from a phone, and the Message board's waiting list is one screen deeper than the bell.
3. **An evaluation round after each phase, and a registry that reads the model ledger.** Reason: the build loop asks for it, but it is a second feature of its own, and stage 1 does not need it to retire Herdr.
4. **The check and the merge through a passing report as server steps.** Reason: the build loop runs them through LGTM Studio's own commands. The Actions of part 9 hold them today, and stage 1 could take them earlier.
5. **A worker that waits for a ready task.** A worker whose `claim_task` finds no ready task would wait for one instead of being refused. Reason: it saves the lead a call, at the cost of an idle worker that holds a slot of the machine.

## Choices for the owner, with the default taken

1. Sprint A retires the board of Herdr Synapse. Sprints B and C finish the build loop in stage 1. **Default:** all three sprints are in stage 1.
2. A workflow override lives on the server's disk, for the whole server or for one repository, and not in the repository's `.lgtm` folder. The decision of 2026-11-05 put the repository's folder first. In the Go rewrite the repository lives on a client's machine, and the website's editor stores its overrides on the server. **Default:** the server's disk, until the editor of part 9.
3. A sprint keeps the copy of the workflow of the moment it was planned. **Default:** a change of a file applies to new sprints only.
4. Only a post that needs a reply wakes an agent. **Default:** as the old engine built it.
5. A worker's claim stays with it after it stops or fails, until the lead gives the task to another worker or the owner resumes the worker. **Default:** the claim stays.
6. One writer for each set of files: a task that names a file of a claimed task of the same sprint waits. **Default:** checked within a sprint, by the paths that the tasks name.
7. A review prefers another vendor, and falls back to the same vendor with a visible mark when no other vendor is available. **Default:** "other preferred" in the shipped file, because Codex's usage runs out for days at a time.
8. The server adds a review task for every finished build or tests task while agent review is on. **Default:** yes, which is the rule of one review of the other vendor for each change.
9. After the owner agreed the end result, only the owner changes it, by reopening it or by deciding a stuck statement. **Default:** yes.
10. A project has at most two levels below its project lead: team leads and their workers. **Default:** two levels.
11. The light way of working of 2026-11-30, with no plan and no plan review, is the build loop with plan review off. **Default:** the shipped file keeps plan review on. The owner writes, or approves, a server file for this repository with plan review off, for as long as the decision of 2026-11-30 holds.
12. The steps that the server does not enforce in stage 1 stay in the lead's steps text. **Default:** as listed in sprint B's rules.
13. A worker now has six tools, and a lead has nineteen by sprint C. A team lead sees the same list, and the server refuses it the project lead's own tools. **Default:** one MCP server `lgtm` with the set of the agent's role.
14. Visible changes: the Board, the Message board, the Team page, the End result, and the Status view's Overview and Reviews show the server's records, and the bell shows a stuck statement and a round that waits for approval. **Default:** the sentences are proposed copy, shown to the owner before each website item is built.
