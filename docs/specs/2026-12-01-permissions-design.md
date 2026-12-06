# Permissions: part 2 of stage 1 after the move

This document is a design.
It designs part 2 of stage 1, permissions, in the style of the sections of sprints 9 and 10 of `docs/specs/2026-11-27-running-an-agent-design.md`.
It was written on 2026-12-01 against the code at commit `5cf792ad`, and it was not reviewed.

The owner decided on 2026-12-01 that stage 1 makes LGTM Studio good enough to retire Herdr and Herdr Synapse.
The owner works on several projects at once, and today approves the agents' prompts in Herdr's panes.
This part replaces that: an agent's request for permission waits on the website, the owner answers it there, and standing rules answer later requests.

Four other designers write parts 1, 3, 4 and 5 at the same time.
The places where this part meets them are named in the section "Where this part meets the other parts".

## What exists before this part

- Each agent runs at one of five permission levels: Read only, Ask before every change, Edit without asking, Automatic review and Full access. The level decides the mode of the harness, and the harness decides by itself what it does without asking.
- On Claude Code the levels are the modes `plan`, `default`, `acceptEdits`, `auto` and `bypassPermissions`. On Codex they are `read-only` twice, `workspace-write`, `agent` and `agent-full-access` (sprint 8).
- The runner answers every Agent Client Protocol (ACP) request `session/request_permission` itself. It allows a call of a tool of LGTM Studio's own Model Context Protocol (MCP) server `lgtm`, and it refuses every other request. A refused request leaves the note "permission refused" in the thread.
- A worker's level is at most its lead's. A worker without a level gets "Automatic review", or the lead's level when that is narrower (sprint 7).
- New project offers the five levels, with "Automatic review" as the default (sprint 10).
- The website has screens for questions and approvals, request cards in a thread, a Waiting dock, Needs attention on Home, and the bell. They work in sample mode only.

## What the owner observes when the part is done

- A Claude Code or Codex agent asks before a command, a change of files, a fetch or a tool call. The request appears on the website at once: in the agent's thread as a card, on the bell, in the project's Questions view, in Needs attention and in the lead's Waiting dock. The tree counts the project's open requests.
- The card shows what the agent wants to do: the command and its folder, the files, the host or the tool. The owner copies the command or the folder from it.
- The owner allows it once or denies it once. The agent continues at once.
- The owner allows or denies it "always for this project". The rule answers every later request of the project that it matches, from the lead and from every worker, on either harness. The rule also answers the other requests of the project that wait at that moment.
- A worker never gets more than its lead. A request that the agent's level, or its lead's level, does not allow is refused without asking the owner, and its card says so. A request to leave plan mode offers only the modes that the agent's level allows.
- The owner changes the level of a project's lead in Project Settings. Lowering the lead lowers each living worker above the new level.
- A harness's own question, such as Claude Code's tool that asks the user, waits on the website in the same way. The owner answers it with a suggested choice or with text.
- The owner turns standing rules off in Settings. Every request then waits for the owner.
- The owner sets the default level of a new lead and of a worker that its lead names no level for, in Settings → Defaults.

## The rules

### A request travels as an event, and its answer as a command

- The runner holds the adapter's request and reports it with the event `RequestAsked`. The event is numbered with the agent's output, so the card sits at its place in the thread, after the tool call that it is about.
- The server decides the request in the write that applies the event. It answers at once through the level or a rule, or it stores the request as open.
- An answer travels with the command `AnswerRequest`. The runner writes the answer to the adapter, and the command is done.
- The runner answers a request without the server only for the tools of the server `lgtm`, as today, and for a request that it cannot hold (see "What the runner refuses by itself").
- A request waits without a time limit while its turn runs. The agent waits with it, as it waits in a Herdr pane today.

### The level decides which requests reach the owner

Each request has one action, which the runner reads from the adapter's request.

| Action | What it covers |
|---|---|
| Read | Reading or searching files. |
| Edit | Changing, deleting or moving files. |
| Execute | Running a command. |
| Fetch | Reaching a network host. |
| Tool | Calling a named tool of the harness or of a tool server. |
| Mode | Changing the session's mode, such as leaving plan mode. |
| Sandbox | Widening the harness's own sandbox, which Codex asks for. |

| The agent's level | Refused without asking | Asked of the owner or answered by a rule |
|---|---|---|
| Read only | Edit, Execute, Sandbox, and Mode to any level above Read only | Read, Fetch, Tool |
| Ask before every change, Edit without asking, Automatic review, Full access | Mode to a level above the agent's | Every other action |

- The server judges a request by the agent's **effective level**: the lowest of the agent's level, a lowered level that waits to be applied, and, for a worker, the same two of its lead.
- A refusal by the level is stored as a closed request with the outcome "refused by the level". The card shows it, and the owner is not asked.
- This makes the level "Read only" exact on Codex, where sprint 8 noted that an approved request would be able to write.

### A worker never gets more than its lead

- A worker's level stays at most its lead's, as in sprint 7.
- A worker's request is judged by its effective level, which is never above its lead's.
- A request to change the mode offers only the choices whose level is at most the agent's effective level. The runner leaves out the others before it reports the request, and the server refuses an answer that names a choice above the level.
- The runner never selects an option of the kind `allow_always` or `reject_always`, and never a Codex option that grants for the session. On Claude Code these options carry rules that the adapter writes into the session or into the owner's or the repository's settings files. On Codex they widen the session's sandbox or its command policy. Either would escape LGTM Studio's rules and the ceiling.
- When the session reports a mode above the agent's effective level, the runner sets the mode back and reports the note "mode set back". This is the old engine's unit 6a.

### Standing rules

- A rule belongs to one project. It answers the requests of every agent of that project, on every harness.
- A rule allows or denies. A denying rule wins over an allowing rule.
- A rule never answers a request of the action Mode or Sandbox, and never a question.
- The owner makes a rule only by answering a request "always for this project". The server offers the rule's choices with the request:

| Action | Choices for "always" |
|---|---|
| Execute | This exact command. Commands that start with the same first two words, when the command has three words or more. |
| Read, Edit | The folder of the files, inside the agent's folder. The whole of the agent's folder. |
| Fetch | This host. |
| Tool | This tool of this tool server. |

- **A command rule** compares the command text as the harness shows it. A prefix rule matches only a simple command: words with the quoting of the shell, and no unquoted `;`, `&`, `|`, `<`, `>`, `$`, a backquote or a line break. An exact rule matches only the same text.
- **A folder rule** is stored relative to the agent's folder: the lead's checkout or the worker's worktree. It matches when every file of the request resolves inside that folder of the requesting agent. A path that leaves the agent's folder, or that the runner could not resolve, is never answered by a rule.
- A rule made from an answer also answers, in the same write, every open request of the project that it matches.
- The setting "Standing rules answer requests" is on by default. When it is off, no rule answers a request, and the rules are kept.

### What the runner refuses by itself

The runner answers these requests at once with an option of the kind `reject_once`, and leaves the existing note "permission refused" in the thread:

- a request that offers no option of the kind `allow_once`;
- a request beyond the sixteenth that waits for one agent;
- a request whose shape the runner does not know;
- a request of the action Mode after the runner left out every allowing choice.

### How an answer reaches the harness

| Answer | Option that the runner selects |
|---|---|
| Allow, by the owner or a rule | The first option of the kind `allow_once`. On Codex's request for more sandbox permissions, the option that grants them for this turn only. |
| Deny, by the owner, a rule or the level | The option of the kind `reject_once` that lets the turn continue: Codex's `decline` before its `cancel`. Otherwise the first option of the kind `reject_once`. |
| A choice of a Mode request | The option that the choice names. |
| A question | The answers, in the form of the adapter's question. |

### When a request stops waiting

| Event | What closes |
|---|---|
| The adapter withdraws the request | The runner reports `RequestClosed`, and the request closes as "withdrawn". |
| The turn ends, for example by a cancellation | The server closes every open request of that turn, in the write of `TurnEnded`, as "turn ended". The runner has answered the adapter with the outcome `cancelled`, as ACP requires. |
| The start ends, or the machine is removed | The server closes every open request of the start as "agent ended". |
| The client restarts | The server closes every open request of the old run as "client restarted", in the write of `RunChanged`. |
| `AnswerRequest` fails, expires or is unsupported | The request closes as "not delivered", unless it closed already. |

An answer to a closed request is refused.
A request of the current start that names no active turn is denied by the server at once.

### The level of a living agent

- The owner sets the level of any agent. Project Settings → Agents → Permissions sets the level of the project's lead.
- A level above the lead's is refused for a worker.
- For a living agent, the server stores the requested level and sends the command `SetLevel`. The runner sets the session's mode, and the command is done. The level then becomes the agent's level.
- Lowering a lead lowers, in the same write, every living worker of that lead whose level is above the new level.
- A lowering that fails, expires, is unsupported or times out stops the agent, with the thread note "the level could not be lowered". A raising that fails keeps the old level, with the note "the level could not be raised".
- For a stopped or failed agent, the server stores the level, and the next start uses it.

### The stall of a worker

A worker with an open request is not stalled.
The sweep of sprint 7 skips it, so the lead gets no notice that its worker wrote nothing while it waits for the owner.

### Questions of a harness

- The runner announces the ACP capability of a form elicitation. Claude Code's tool that asks the user then reaches the runner as `elicitation/create` with a form.
- The runner accepts a form of at most four questions. Each question is one choice among at most eight options, several choices among them, or free text, and a choice may allow text of the owner's own.
- The runner reports the form with `RequestAsked`, and answers with the owner's answers.
- The runner declines any other elicitation, also one from a tool server.
- A question has no level gate and no rule.

### Request shapes of the pinned adapters

The shapes below were read from earlier releases of both adapters, Claude Code's adapter 0.99.1 and Codex's adapter 2.6.0, in a local package store.
The builders of items s1-perm-C1 and s1-perm-C2 confirm them on the pinned releases 0.113.0 and 2.12.1 before they write the classification, and record any difference in this section.
Item s1-perm-C1 confirmed the permission requests on 2026-12-01; the differences follow the table.

| Harness | Request | How the runner reads it |
|---|---|---|
| Both | `session/request_permission` with `toolCall` {`toolCallId`, `title`, `kind`, `rawInput`, `locations`, `content`} and `options`, each {`optionId`, `name`, `kind`} | The `kind` of the tool call decides the action: `read` and `search` are Read; `edit`, `delete` and `move` are Edit; `execute` is Execute; `fetch` is Fetch; `switch_mode` is Mode; any other is Tool. |
| Claude Code | A shell command: `rawInput.command`, with no folder | Execute. The command is the text. The folder is absent, because the shell may have changed its folder. |
| Claude Code | A file tool: `rawInput.file_path` and `locations` | Read or Edit, with the paths. |
| Claude Code | Leaving plan mode: kind `switch_mode`, options whose identifiers are modes, and a rejecting option | Mode. Each allowing option becomes a choice with the level of its mode. An option whose identifier is no known mode is left out. |
| Claude Code | A tool of a tool server: `_meta.claudeCode.mcpServer` {`name`} and the tool's name | Tool, with the server and the tool. |
| Claude Code | The tool that asks the user: `elicitation/create` with a form | A question. |
| Codex | A command: `rawInput` {`command`, `cwd`}, options `allow_once`, `allow_for_session`, `accept_execpolicy_amendment`, `decline`, `cancel` | Execute, with the command and its folder. A command given as a shell and a script names the script. |
| Codex | Network access: the title names the host, `rawInput.url` | Fetch, with the host. |
| Codex | A change of files: kind `edit`, `locations` | Edit, with the paths. |
| Codex | More sandbox permissions: options `allow_permissions_turn`, `allow_permissions_turn_strict_auto_review`, `allow_permissions_session`, `reject_permissions` | Sandbox. |
| Codex | A tool of a tool server: `_meta.is_mcp_tool_approval` | Tool, as sprint 8 reads it. A call of the server `lgtm` is allowed by the runner, as today. |

#### Differences on the pinned releases, confirmed by item s1-perm-C1

The runner announces the client capability of the JetBrains AIR client, and both pinned adapters change their requests for such a client.

Claude Code's adapter 0.113.0 differs in these ways:

- A request's `toolCall` has no `kind` and no tool name. It holds `toolCallId`, `title`, `rawInput`, and `_meta.claudeCode.mcpServer` for a tool of a tool server. The kind comes only in the earlier `tool_call` update of the same call.
- The runner therefore remembers the kind, the tool server and the tool of each tool call of the turn, by its identifier, and classifies a request without a kind by the call that it names. A request that names no known call and has no command is a shape the runner does not know.
- The options of a tool are `allow-once` of the kind `allow_once`, `allow-with-updates` of the kind `allow_always`, and `reject` of the kind `reject_once`.
- Leaving plan mode is titled "Ready to code?" and carries the plan in `rawInput.plan`. Its options are not mode names. They are `exit-plan-auto`, `exit-plan-bypass` or `exit-plan-accept-edits` of the kind `allow_always`, `exit-plan-default` of the kind `allow_once`, the options `exit-plan-clear-*`, and `reject`, which keeps planning.
- The runner maps each `exit-plan-` option to the mode that it names, and its level comes from that mode. It leaves out the options `exit-plan-clear-*`, because they also clear the conversation.
- Entering plan mode offers `allow-once` and `reject`. The runner reads it as Mode with one choice at the level of plan mode.
- The title of a tool of a tool server is "server: tool". The runner takes the tool's name from the title.

Codex's adapter 2.12.1 differs in these ways:

- A command that already started carries no `kind` in the request. The runner reads a request without a kind and with `rawInput.command` as Execute.
- `rawInput.command` is already the script, without the shell around it.
- Network access has the title "<protocol> network access to <host>" and `rawInput.url`. Its `rawInput.command` is the command that wants the network, and the runner reads the request as Fetch.
- A change of files that already started has no kind, only `locations`. The runner classifies it by the call that it names.
- More sandbox permissions arrive as a tool call named `request_permissions` of the kind `other`. A command with `rawInput.additionalPermissions` also asks for more sandbox permissions, and the runner reads it as Sandbox.
- A tool approval of a tool server names a call of the kind `execute` with no input, or has `rawInput.serverName` when it names no call. The runner takes the server and the tool from the earlier tool update of that call.
- The options come in the order `allow_once`, then `allow_always`, then the rejecting ones, with `decline` before `cancel`.

Both adapters withdraw a request with the notification `$/cancel_request` and the parameter `requestId`. The runner answers the withdrawn request with the outcome `cancelled` and reports `RequestClosed`.
The runner never selects an option of the kind `allow_always`, so no harness stores a standing permission of its own.

Every text of a request for display passes the client's filter and is masked.
A path and a folder are keys: they are never changed, and the runner leaves out a path that holds a secret, as the section "What leaves a machine passes one filter" of the running-an-agent design demands.
The runner resolves each path against the session's folder and follows links, so that a rule compares where a change really lands.

## Contract changes

Nothing has shipped, so link revision 4 and the public interface are amended in place.
Field numbers are written as "next free". The orchestrator merges the contract changes of all five parts and numbers them.

### Link revision 4, amended

**A new file `src/contracts/proto/lgtm/link/v1/requests.proto`:**

```proto
// RequestAsked reports one request that an agent waits on. It must match the agent, start and
// producing run. The ordered sender numbers it after the ThreadOutput of the tool call it names.
// At most 49,152 bytes when encoded.
message RequestAsked {
  string agent_id = 1;
  string start_id = 2;
  string run_id = 3;          // the producing run, including on replay
  uint64 turn = 4;            // the turn in which the agent asked
  uint64 request = 5;         // the runner's number of the request within the start, from 1
  optional string item_id = 6; // the ThreadOutput item of the tool call it is about
  oneof body {
    PermissionAsked permission = 7;
    QuestionAsked question = 8;
  }
}

message PermissionAsked {
  RequestAction action = 1;
  string title = 2;               // masked, at most 512 bytes
  oneof subject {
    string command = 3;           // masked, at most 8,192 bytes
    RequestFiles files = 4;
    string host = 5;              // at most 255 bytes
    RequestTool tool = 6;
  }
  optional string folder = 7;     // a command's folder as the harness names it, at most 8,192 bytes
  string preview = 8;             // masked, at most 4,096 bytes: the tool's input or the plan
  bool cut = 9;                   // a text or a list above was shortened
  repeated RequestChoice choices = 10; // Mode only: at most 8, none above the agent's level
}

message RequestFiles {
  repeated string paths = 1;      // resolved, at most 32, each at most 1,024 bytes
  bool unresolved = 2;            // a path could not be resolved and was left out
}

message RequestTool {
  string server = 1;              // empty for a tool of the harness itself; at most 128 bytes
  string name = 2;                // at most 128 bytes
}

message RequestChoice {
  uint32 id = 1;                  // the runner's number of the adapter's option
  string label = 2;               // masked, at most 128 bytes
  bool allows = 3;
  PermissionLevel level = 4;      // the level of the mode that an allowing choice sets
}

message QuestionAsked {
  string message = 1;             // masked, at most 4,096 bytes
  repeated Question questions = 2; // 1 to 4
}

message Question {
  string header = 1;              // masked, at most 128 bytes
  string text = 2;                // masked, at most 2,048 bytes
  repeated QuestionOption options = 3; // at most 8
  bool multiple = 4;
  bool own_text = 5;              // the owner may write an answer of their own
}

message QuestionOption {
  string label = 1;               // masked, at most 256 bytes
  string description = 2;         // masked, at most 1,024 bytes
}

// RequestClosed reports that the adapter withdrew a waiting request.
message RequestClosed {
  string agent_id = 1;
  string start_id = 2;
  string run_id = 3;
  uint64 request = 4;
}

// AnswerRequest answers one waiting request. The command expires after 2 minutes.
// Done means the runner wrote the answer to the adapter. Failed means the request no longer waits.
message AnswerRequest {
  string agent_id = 1;
  string start_id = 2;
  uint64 request = 3;
  oneof answer {
    RequestDecision decision = 4;
    uint32 choice = 5;            // a RequestChoice.id of a Mode request
    QuestionAnswers answers = 6;
  }
}

enum RequestDecision {
  REQUEST_DECISION_UNSPECIFIED = 0;
  REQUEST_DECISION_ALLOW = 1;
  REQUEST_DECISION_DENY = 2;
}

message QuestionAnswers {
  repeated QuestionAnswer answers = 1; // one for each question, in order
}

message QuestionAnswer {
  repeated uint32 options = 1;    // indexes into Question.options
  optional string text = 2;       // at most 4,096 bytes
}

// SetLevel sets the mode of a living session to the level. The command expires after 2 minutes.
// Done means the adapter confirmed the mode.
message SetLevel {
  string agent_id = 1;
  string start_id = 2;
  PermissionLevel level = 3;
}

enum RequestAction {
  REQUEST_ACTION_UNSPECIFIED = 0;
  REQUEST_ACTION_READ = 1;
  REQUEST_ACTION_EDIT = 2;
  REQUEST_ACTION_EXECUTE = 3;
  REQUEST_ACTION_FETCH = 4;
  REQUEST_ACTION_TOOL = 5;
  REQUEST_ACTION_MODE = 6;
  REQUEST_ACTION_SANDBOX = 7;
}
```

| Change | What it carries |
|---|---|
| `Command.action` gains | `AnswerRequest answer_request` and `SetLevel set_level`, at the next free numbers. |
| `Event.report` gains | `RequestAsked request_asked` and `RequestClosed request_closed`, at the next free numbers. |
| `OutputNoteKind` gains | `OUTPUT_NOTE_KIND_MODE_SET_BACK`: the runner set back a mode above the agent's level. |
| Comments | `OUTPUT_NOTE_KIND_PERMISSION_REFUSED` says that the runner refused a request by itself. The header of `agents.proto` names the requests' filter rules. `TurnEnded` and `AgentEnded` say that they close the open requests of their turn and start. |

### The public interface

**A new file `src/contracts/proto/lgtm/v1/requests.proto` with a new service:**

```proto
service RequestService {
  // WatchRequests sends every open request and the newest 500 closed ones, then each change.
  rpc WatchRequests(WatchRequestsRequest) returns (stream WatchRequestsResponse);
  // AnswerRequest requires Lgtm-Request-Key. In one write it stores the answer, the command
  // AnswerRequest and, with a rule option, the rule, and answers the project's other open
  // requests that the new rule matches.
  // A closed request returns `failed_precondition` with "The request is no longer waiting."
  // An offline machine returns `unavailable` with "The machine is not connected."
  // An answer that the request does not offer, a choice above the agent's level, or a rule option
  // on a Mode, Sandbox or question request returns `invalid_argument` with
  // "The answer is not one the request offers."
  rpc AnswerRequest(AnswerRequestRequest) returns (AnswerRequestResponse);
  rpc WatchPermissionSettings(WatchPermissionSettingsRequest) returns (stream WatchPermissionSettingsResponse);
  // SetPermissionSettings requires Lgtm-Request-Key.
  rpc SetPermissionSettings(SetPermissionSettingsRequest) returns (SetPermissionSettingsResponse);
}

message Request {
  string id = 1;
  string agent_id = 2;
  string project_id = 3;
  string client_id = 4;
  uint64 thread_item = 5;         // the thread item that shows the card
  uint64 turn = 6;
  google.protobuf.Timestamp asked_at = 7;
  RequestState state = 8;         // open or closed
  oneof body {
    lgtm.link.v1.PermissionAsked permission = 9;  // or a copy in lgtm.v1, as the Contract team prefers
    lgtm.link.v1.QuestionAsked question = 10;
  }
  repeated RuleOption rule_options = 11;          // empty for Mode, Sandbox and questions
  RequestOutcome outcome = 12;    // unspecified while open
  optional google.protobuf.Timestamp closed_at = 13;
  optional RequestAnswer answer = 14;             // what the owner, a rule or the level answered
  optional PermissionRule rule = 15;              // the rule that answered it, or that the answer made
}

enum RequestOutcome {
  REQUEST_OUTCOME_UNSPECIFIED = 0;
  REQUEST_OUTCOME_ALLOWED = 1;            // by the owner, once
  REQUEST_OUTCOME_DENIED = 2;             // by the owner, once
  REQUEST_OUTCOME_ALLOWED_BY_RULE = 3;
  REQUEST_OUTCOME_DENIED_BY_RULE = 4;
  REQUEST_OUTCOME_REFUSED_BY_LEVEL = 5;
  REQUEST_OUTCOME_CHOSEN = 6;             // a choice of a Mode request
  REQUEST_OUTCOME_ANSWERED = 7;           // a question
  REQUEST_OUTCOME_WITHDRAWN = 8;
  REQUEST_OUTCOME_TURN_ENDED = 9;
  REQUEST_OUTCOME_AGENT_ENDED = 10;
  REQUEST_OUTCOME_CLIENT_RESTARTED = 11;
  REQUEST_OUTCOME_NOT_DELIVERED = 12;
  REQUEST_OUTCOME_NO_ACTIVE_TURN = 13;
}

message RuleOption {
  uint32 id = 1;
  RuleMatch match = 2;
}

message RuleMatch {
  lgtm.link.v1.RequestAction action = 1;
  oneof match {
    string command = 2;           // the exact command
    string command_prefix = 3;    // the first two words, joined by one space
    string folder = 4;            // relative to the agent's folder; empty is the whole folder
    string host = 5;
    lgtm.link.v1.RequestTool tool = 6;
  }
}

message PermissionRule {
  string id = 1;
  string project_id = 2;
  bool allow = 3;
  RuleMatch match = 4;
  google.protobuf.Timestamp created_at = 5;
  string from_request_id = 6;
}

message AnswerRequestRequest {
  string request_id = 1;
  oneof answer {
    lgtm.link.v1.RequestDecision decision = 2;
    uint32 choice = 3;
    lgtm.link.v1.QuestionAnswers answers = 4;
  }
  optional uint32 rule_option = 5; // with a decision only: also store this rule; its effect follows the decision
}

message PermissionSettings {
  PermissionLevel lead_level = 1;   // preselected in New project, and used when CreateProject names none
  PermissionLevel worker_level = 2; // for a worker whose lead names no level, capped by the lead's
  bool rules_answer = 3;            // standing rules answer requests
}
```

The messages `WatchRequestsRequest`, `WatchRequestsResponse` (all, saved, removed, position), `RequestState`, `RequestAnswer` (the decision, choice or answers, and who answered: the owner, a rule or the level), `AnswerRequestResponse`, and the settings' watch and set messages follow the shapes of `AgentService`.
The defaults of `PermissionSettings` are Automatic review, Automatic review and on.

| Change elsewhere | What it does |
|---|---|
| `AgentService` gains `rpc SetAgentLevel(SetAgentLevelRequest) returns (SetAgentLevelResponse)` | Requires Lgtm-Request-Key. It takes an agent and a level. A level above the lead's returns `failed_precondition` with "The level is above the lead's." A living agent gets the command `SetLevel`; a lowered lead lowers its living workers above the level in the same write. A final agent stores the level for its next start. |
| `Agent` gains `optional PermissionLevel requested_level` | The level that a `SetLevel` command waits to apply. Absent otherwise. |
| `ThreadItemKind` gains `THREAD_ITEM_KIND_REQUEST`, and `ThreadItem` gains `optional string request_id` | The card of a request has its place in the thread. Its content comes from `WatchRequests`. |
| `ThreadNoteKind` gains `LEVEL_CHANGED`, `LEVEL_NOT_LOWERED`, `LEVEL_NOT_RAISED` and `MODE_SET_BACK` | The notes of a change of level and of a mode that the runner set back. |
| Comments | `Agent.permission_level` says that it is the applied level. `CreateProjectRequest.permission_level` says that an omitted level uses `PermissionSettings.lead_level`. `StartWorkerRequest.permission_level` in `tools.proto` says that an omitted level uses `PermissionSettings.worker_level`, capped by the lead's. |

## Where this part meets the other parts

- **Part 1, full survival.** Until part 1 lands, a client restart closes every open request as "client restarted". When agents outlive a restart of the client, the runner that holds an adapter's request after the restart reports it again in its inventory of held starts, and the server keeps the request open. Part 1's designer owns that change of `AgentStarts`.
- **Part 3, teams, tasks and the build loop.** A question that an agent asks through LGTM Studio's tools, with a recommendation and evidence, and the review of a merge use the record `Request` and the same screens. Part 3 adds those kinds. The lines of `docs/website-checklist.md` on a recommendation and on a merge request wait for part 3.
- **Part 4, usage of each account.** No overlap.
- **Part 5, repositories in full.** A folder rule is relative to the agent's folder, so it keeps working when each project gets its own worktree.

## Work items

Each item is built from this design. Its builder writes the few tests it needs first, and one reviewer of the other vendor checks it.
"Starts after" names the only items that an item waits for.

| Item | Side | What it builds | Files it may edit | Starts after |
|---|---|---|---|---|
| s1-perm-K1 | Contract | The amendment of link revision 4, the new public service and fields, and the generated code. | `src/contracts/proto/lgtm/link/v1/requests.proto` (new), `src/contracts/proto/lgtm/link/v1/commands.proto`, `src/contracts/proto/lgtm/link/v1/events.proto`, `src/contracts/proto/lgtm/link/v1/agents.proto`, `src/contracts/proto/lgtm/link/v1/tools.proto` (comments only), `src/contracts/proto/lgtm/v1/requests.proto` (new), `src/contracts/proto/lgtm/v1/agents.proto`, `src/contracts/proto/lgtm/v1/projects.proto` (comments only), the generated code under `src/contracts/gen/`, a new `src/contracts/permissions_test.go` | Nothing |
| s1-perm-S1 | Server | The Link part checks and routes the two new events, and stores and sends the two new commands within their budget. | `src/server/internal/link/inbox.go`, `src/server/internal/link/parts.go`, `src/server/internal/link/agent_actions.go`, and their tests | s1-perm-K1 |
| s1-perm-S2 | Server | The Agents part: the thread item of a request; the Go functions that the Requests part calls and the hooks it registers for a turn's end, a start's end and `RunChanged`; `SetAgentLevel` with `SetLevel`, its settlement, the lowering of workers and the notes; the skip of a waiting worker in the stall sweep; the worker's default level from the settings. | `src/server/internal/agents/`: a new `levels.go`, a new `request_hooks.go`, `thread.go`, `reports.go` (the calls of the hooks in `ApplyTurnEnded`, `ApplyAgentEnded` and `RunChanged`), `sweep.go`, `workers.go`, `service.go`, `collection_watch.go`, a new `migrations/0009_levels.sql`, and their tests | s1-perm-K1 |
| s1-perm-S3 | Server | A new Requests part: its store, the level gate, the matching of rules with the parser of shell words, the applying of `RequestAsked` and `RequestClosed`, `AnswerRequest` with its rule and the answering of other open requests, the settlement of the command `AnswerRequest`, the closing of requests, `WatchRequests`, the permission settings, and the part's wiring into the server. | A new `src/server/internal/requests/` with its migrations; a new `src/server/internal/app/requests_hooks.go`; `src/server/internal/app/start.go` | s1-perm-S1, s1-perm-S2 |
| s1-perm-S4 | Server | `CreateProject` uses the settings' lead level when the request names none. | `src/server/internal/projects/create_project.go` and its test | s1-perm-S3 |
| s1-perm-C1 | Client | The runner holds and reports permission requests: the classification by action, the subjects and their limits, the resolved paths, the choices of a Mode request within the level, the answer as an option, the refusals by itself, the closing on a withdrawal and at a turn's end, and the admission of `AnswerRequest`. It first confirms the shapes of both pinned adapters and records any difference in this design. | `src/client/internal/runner/acp_wire.go` (`acpPermission`, `readPermission`, `answerPermission`), `src/client/internal/runner/acp_decode.go`, a new `src/client/internal/runner/requests.go`, a new `src/client/internal/runner/requests_classify.go`, `src/client/internal/runner/harness_profile.go`, `src/client/internal/runner/turn.go` (the answers at a turn's end), `src/client/internal/runner/runner.go` (`Admit`), `src/client/internal/link/runner_commands.go`, `docs/specs/2026-12-01-permissions-design.md` (the section on shapes only), and their tests | s1-perm-K1 |
| s1-perm-C2 | Client | Questions of a harness: the capability of a form elicitation, the accepted form, its report and its answer, and the decline of every other elicitation. | `src/client/internal/runner/acp.go` (the capabilities of `initialize`), a new `src/client/internal/runner/elicitation.go`, the routing of `elicitation/create` in `src/client/internal/runner/acp_wire.go`, and their tests | s1-perm-C1 |
| s1-perm-C3 | Client | `SetLevel` on a living session, and the mode set back when the session reports a mode above the level. | A new `src/client/internal/runner/level.go`, `src/client/internal/runner/acp.go` (the use of `setConfig`), `src/client/internal/link/runner_commands.go`, `src/client/internal/runner/runner.go` (`Admit`), and their tests | s1-perm-C2 |
| s1-perm-W1 | Website | Requests from the server: the watch, the records that the screens already read, the answer and the level actions, and the request item in a thread. | A new `src/frontend/src/server/requests.ts`, `src/frontend/src/server/sync.ts`, `src/frontend/src/server/agent-thread.ts`, `src/frontend/src/server/agent-actions.ts`, `src/frontend/src/actions.ts` (`answerRequest` and `setAgentConfig` for the server), new files in `src/frontend/e2e/` | s1-perm-K1 |
| s1-perm-W2 | Website | The screens with real requests: the card in a thread with allow once, deny once, always for this project with its rule choices, the choices of a Mode request and the question form; the bell; the Questions view; Needs attention; the Waiting dock; open requests in the Command center; the tree's counts and its filter. | `src/frontend/src/thread.tsx`, `src/frontend/src/screens/questions.tsx`, `src/frontend/src/screens/home.tsx`, `src/frontend/src/screens/center.tsx`, `src/frontend/src/project-lead.tsx`, `src/frontend/src/app.tsx`, `src/frontend/src/texts/en.json`, new files in `src/frontend/e2e/` | s1-perm-W1 |
| s1-perm-W3 | Website | The settings: the default levels and the switch of standing rules in Settings, the lead's level in Project Settings, and the default level in New project. The lines that this part makes real are ticked in the checklist. | `src/frontend/src/screens/service.tsx`, `src/frontend/src/dialogs.tsx`, `src/frontend/src/texts/en.json`, new files in `src/frontend/e2e/`, `docs/website-checklist.md` | s1-perm-W2 |
| s1-perm-X1 | Stack | The stand-in asks for permission in the shapes of both pinned adapters, withdraws a request, sends a form elicitation, offers only options of the kind `allow_always`, and accepts a change of mode during a turn. The paired checks P1 to P6. | New files `src/linktest/stage_one_permissions_*_test.go`, the stand-in in `src/linktest/testdata/stand-in/` | s1-perm-K1 |

The shared files are ordered on purpose. s1-perm-C1, s1-perm-C2 and s1-perm-C3 share the runner's files and run one after another. s1-perm-W1, s1-perm-W2 and s1-perm-W3 share `en.json` and run one after another.
The other parts' items that edit `src/frontend/src/app.tsx`, `src/frontend/src/texts/en.json`, `src/server/internal/agents/reports.go`, `src/server/internal/link/inbox.go` or the stand-in need an order that the orchestrator sets when it merges the five parts.

## How the part is proven done

The paired checks run the real server and the real client against a real PostgreSQL, with the stand-in for the harness.

| Check | Outcome | What is observed |
|---|---|---|
| P1 | A request waits on the website, and the owner answers it once | A stand-in in Codex's shape asks to run a command in a folder. `WatchRequests` shows the request open with the command and the folder, and the thread holds its item after the tool call. Allow selects the option `allow_once`. A second request is denied, and the stand-in receives `decline`, not `cancel`, and its turn goes on. |
| P2 | Standing rules answer later requests | The owner allows `go test ./src/x` always, with the rule "starts with `go test`". A worker of the same project in Claude Code's shape then asks for `go test ./src/y`, which the rule allows without an open request. `go test ./src/y; rm -rf z` waits for the owner. A denying rule wins over the allowing one. With the switch off, the same request waits. A rule made while two matching requests wait answers both. |
| P3 | A worker never gets more than its lead | A worker at Read only asks to run a command, and the request closes as "refused by the level" without an open request. A request to leave plan mode reaches the website without the choices above the agent's level, and an answer that names such a choice is refused. The lead is lowered while a worker works: the worker's session receives the new mode, and both records show the new level. A lowering that the stand-in refuses stops the worker with its note. |
| P4 | The harness never keeps an "always" of its own | A request that offers `allow_always` and `allow_once` gets `allow_once`, also when the owner answers "always for this project". A request that offers only `allow_always` is refused by the runner with the note. A mode change of the session above the level is set back, with its note. |
| P5 | A harness's question waits on the website | The stand-in asks two questions with a form, one with several choices and one with text of the owner's own. The website shows both, and the stand-in receives the owner's answers. Another kind of elicitation is declined. |
| P6 | A request that stops waiting closes | A turn is cancelled while a request waits: the runner answers `cancelled`, the request closes as "turn ended", and a late `AnswerRequest` call is refused. The stand-in withdraws a request, and it closes as "withdrawn". A restart of the client closes the open requests as "client restarted". A waiting worker gets no stall notice. |
| P7 | The owner answers from every place on the website | In the browser against a real server, a request appears as a card in the thread, on the bell as the oldest, in Questions, in Needs attention, in the Waiting dock and in the Command center, and the tree counts it. The owner answers from the card and from Questions, copies the command and the folder, and the request leaves the open lists. The settings of the defaults and of the switch, the lead's level in Project Settings and the default in New project take effect. |
| P8 | All of them, for real | On the deployed stack, the owner starts a Claude Code lead and a Codex lead at "Ask before every change". Each starts a worker. The owner allows a command once, allows `go test` always for the project, and sees the next `go test` of a worker pass without a question. The owner lowers a lead and sees its worker's level follow. |

P8 is the owner's own check.

## What the owner asked for, and what this design adds

### What the owner asked for

- The owner decided on 2026-12-01 that permissions are part 2 of stage 1: an agent's request waits on the website, the owner answers it there once or always for the project, standing rules answer later requests, and a lead's worker never gets more than its lead.
- On 2026-12-01 the owner kept the lines of `docs/website-checklist.md` that this part makes real: the request counts and the filter of the tree; the oldest requests on the bell; open requests in the Command center; request cards in a thread; search, filter and sort of requests; waiting and answered questions and approvals of a project; answers with suggested choices or own text; allow or deny once with the command and the folder; always allow or always deny for a project; the asking agent's thread; the Waiting dock; the default permissions for new agents; the switch of standing rules; and the project's permission level.
- Every work item above builds one of these.

### Additions for the owner's yes

None of these is in the work items.

1. **A list of a project's rules, with a withdrawal of each rule**, in Project Settings, with the calls `WatchRules` and `RemoveRule`. Without it, only the switch of standing rules undoes a mistaken rule, and it turns off every rule.
2. **A lead answers its workers' requests** with a tool of LGTM Studio, and passes a request up to the owner. The old engine routed a request to the agent that started the asker; it keeps routine requests away from the owner.
3. **A notice in the lead's thread when a worker waits for the owner.** The lead would then know why the worker is silent.
4. **A note of the owner sent to the agent with a denial.** The agent would learn why, without a second message.
5. **A time limit after which a waiting request is denied.** A forgotten request would then not hold an agent for days.
6. **Rules for every project**, beside the rules of one project. One rule for `go test` would then serve every repository.
7. **A notice on the phone when a request waits.** The checklist places this notice with the rest of the website; it is named here because it would shorten the wait the most.

On 2026-12-06 the owner approved item 1, and it was built in Project Settings with `WatchRules` and `RemoveRule`.

## Choices for the owner

Each item is built as its default until the owner answers.

1. **A rule belongs to one project and serves every agent and harness of it.** Default: yes.
2. **The choices of "always"** are the exact command or its first two words; the files' folder or the agent's whole folder; the host; the tool. Default: the exact command and the files' folder are selected first.
3. **A prefix rule never matches a command with shell operators.** Default: yes, so `go test; rm -rf x` always waits.
4. **Read only refuses every change and command without asking.** The other four levels ask for whatever the harness asks. Default: yes. The alternative asks the owner about commands at Read only as well.
5. **A Mode or Sandbox request and a question are never answered by a rule.** Default: yes.
6. **A request waits without a time limit** while its turn runs. Default: yes (addition 5 is the alternative).
7. **A worker's request goes to the owner**, not to its lead. Default: yes (addition 2 is the alternative).
8. **The website refuses an answer while the machine is offline**, as it refuses a message. Default: yes.
9. **Lowering a lead lowers its living workers above the new level**, and a lowering that fails stops the agent. Default: yes.
10. **A deny lets the turn continue** where the harness offers that, which is Codex's `decline` before its `cancel`. Default: yes.
11. **A harness's own question is part of this part**, because the owner kept its checklist lines here on 2026-12-01. A question with a recommendation and evidence, and a merge review, wait for part 3. Default: yes.
12. **The watch of requests carries the open ones and the newest 500 closed ones.** Older answered requests are not shown. Default: yes.
13. **Visible changes.** The screens of requests exist in sample mode and become real. New on screen are the rule choices under "always", the choices of a Mode request, the outcome lines of a closed card, the notes of a level, the two default levels and the switch in Settings, and the lead's level in Project Settings. Their sentences are proposed copy, shown to the owner before the website is built.
