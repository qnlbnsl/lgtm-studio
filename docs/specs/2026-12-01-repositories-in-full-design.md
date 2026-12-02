# Repositories in full, with the agent of a repository: part 5 of stage 1

This document is a design.
It designs part 5 of stage 1 of the work after the move, in `.plans/epics/go-rewrite/epic.md`, "The work after the move".
The owner decided on 2026-12-01 that stage 1 makes LGTM Studio good enough to retire Herdr and Herdr Synapse.
Part 5 lets several projects run on one repository at once, and gives each repository an agent that coordinates them.
The agent of a repository does what the orchestrator does in Herdr today, and the leads of the projects do what its sub-orchestrators do.

It was written on 2026-12-01 against the code at commit `5cf792ad`, and it was not reviewed.
It follows the style of the sections of sprints 9 and 10 in `docs/specs/2026-11-27-running-an-agent-design.md`, which this document calls the running-an-agent design.
Four other parts of stage 1 are designed at the same time, each in its own file.
Field numbers are written as "next free". The orchestrator merges the contract changes of all five parts and numbers them.
Nothing has shipped, so link revision 4 and the public interface are amended in place.

## What exists before this part

- A repository has folders on machines. A folder is a checkout that the owner added, or a repository that a machine made by name.
- `CreateProject` reserves the selected folder for the project's lead. The lead works in that folder itself. A second project on the same folder is refused while the first lead holds it.
- A worker works in a worktree of its own, on a branch that the lead named or that the server chose (sprint 9). The runner makes the worktree in the folder `worktrees/<agent>` of the client's workspace, from the commit that the lead's checkout holds.
- A worker's worktree is removed when a start of the worker ends and the worktree holds no change. A kept worktree stays.
- The choice 6 of sprint 10 says that a clone holds one project at a time, and that a second project at the same time needs a second clone until this part.
- The website draws a repository page with an agent column, a command center, a plan, "Add a repository" with GitHub accounts, and "Repository setup", all on sample data.

## What the owner observes when the part is done

- The owner starts two projects on the same repository and the same machine. Each lead works in a worktree of its own, on a branch of its own, made from the project's merge target. The repository's checkout stays as it was.
- The New project dialog shows the project's branch and worktree once the lead has started, and the owner can choose the merge target.
- A repository has an agent. The owner talks to it in the column beside the repository's views. It works in the repository's main checkout.
- The owner asks the repository agent for work. The repository agent starts projects, each with its own lead, and it hears when a lead finishes, stops, fails or stalls, without asking. It reads a project, messages its lead, and stops it.
- The repository agent merges a finished project's branch into its merge target. A merge into a working branch happens at once. A merge into the repository's base branch waits on the repository's command center until the owner approves it.
- A merge that conflicts is undone. The repository agent hears which files conflict, and asks the project's lead to bring its branch up to date.
- The owner pastes a Hypertext Transfer Protocol Secure (HTTPS) or Secure Shell (SSH) link, and the repository is tracked, on no machine yet. "Set up" clones it on a chosen machine and starts its repository agent. A tracked repository that is not set up can be untracked.
- The owner connects a GitHub account, browses and searches its repositories, and tracks one from the list.
- The repository's command center shows its projects, the merges that wait for the owner, its checkouts and worktrees, the latest commits of its base branch, and its plan. An open line of the plan starts a new project with that line as the goal.
- All projects lists every project of every repository, with its stage, its activity and whether something waits for the owner. A finished project can be archived, and archived projects stay findable.

## The rules

### The agent of a repository is the lead of the repository's own project

The owner decided on 2026-11-23 that a repository is equal to a project.
This design takes that literally.

- A repository can have one project of the kind "repository". Its lead is the repository agent.
- Every other project is of the kind "work". Every project that exists today is of the kind "work".
- The repository project's folder is the repository's **main checkout**. The repository agent holds that folder, as a lead of sprint 5 held its folder.
- The repository project carries the repository's name. Its lead is named "Repository agent".
- The server stores the repository agent with the role of a lead. The public interface shows it with the role `AGENT_ROLE_REPOSITORY_AGENT`, from the kind of its project.
- Everything a lead has works for the repository agent without new code: its thread, its messages, steering, resume, stop, its workers, the notices of its workers, and the selection registry.
- A repository project is not listed in All projects, and the tree shows the repository agent under the repository, not as a project.
- A second repository project for the same repository is refused while the first is not archived. A stopped repository agent is resumed, not replaced.

`CreateProject` with the kind "repository" starts the repository agent on a folder that the repository already has on the chosen machine, with the owner's first message as its goal.
"Set up" starts it after a clone, with the server's setup message as its goal.

### A project works in its own worktree and on its own branch

- `CreateProject` of the kind "work" no longer reserves the folder. It chooses a branch for the project, and the lead starts in a new worktree on that branch.
- The server chooses the branch in the form `lgtm/<words>-<six characters>`. The words are the first four words of the project's name, in lower case, with every character other than a letter or a digit replaced by a dash, at most 40 bytes, or `project` when nothing is left. The six characters are the last six hexadecimal digits of the project's identifier.
- The server stores the branch on the project at creation, so the website shows it at once.
- The project has a **merge target**: a branch that the owner chose in New project, or the repository's main branch.
- The lead's `StartAgent` names the selected folder in `resolved_path`, the project's branch in `worktree_branch`, and the merge target in the new field `worktree_start_point`.
- The runner makes the worktree as for a worker of sprint 9. When the branch does not exist, the runner creates it from the head of the local branch that `worktree_start_point` names. When that branch does not exist in the checkout, the start fails with "worktree refused".
- The runner opens the selected folder without claiming it, as it already does for a worker's worktree. The repository agent's claim on the main checkout therefore does not stop a project from starting.
- The selected folder is the main checkout when the repository project's folder is on the chosen machine. Otherwise it is the folder with the lowest identifier on that machine, as today.
- A project that exists before this part keeps working in its folder. Its lead has no worktree, and a resume reopens the folder as today.
- The machine of a project is fixed. Its worktree and its branch live on that machine.

### The workers of a lead that works in a worktree

- A worker's `StartAgent` names the lead's worktree in `resolved_path` when the lead has one, and the lead's folder otherwise. A worker's new branch therefore starts from the lead's commit, as sprint 9 decided.
- A worker "in the lead's checkout" shares the claim on the lead's worktree, with `shared_claim_agent_id` as today. The server stores no folder hold for it, because a worktree is no folder of a repository.
- The runner never removes a worktree that another start still claims. A lead's worktree is therefore kept while a worker works in it beside the lead.
- Apart from that rule, a lead's worktree follows the rules of sprint 9 for a worker's worktree. It is removed at the end of a start when it holds no change, its branch stays, and a resume makes it again at the same path.

### Several projects on one repository at once

- No folder reservation limits the number of projects on a repository. The machine's limit of agents does, and the repository agent counts toward it.
- Two projects never share a branch, because each branch carries six characters of its project's identifier.
- The runner already makes and removes the worktrees of one repository one at a time, keyed by the common Git folder (sprint 9). Worktrees of leads join the same order.

### What the repository agent may do with LGTM Studio's tools

The repository agent has the five tools of a lead for its own workers: `start_worker`, `message_worker`, `read_worker`, `stop_worker` and `list_workers`.
Its workers work in worktrees made from the main checkout, under the rules of sprints 7 and 9.

It also has tools for projects and for the plan. No other agent has them.

| Tool | What it takes | What it returns |
|---|---|---|
| `start_project` | A goal of at most 32 kibibytes, a harness, a complexity, and optionally a model, an effort, a permission level, a merge target and a line of the plan. | The project's identifier, name and branch, the lead's identifier, and the lead's model and effort. |
| `list_projects` | Nothing. | Each work project of the repository that is not archived: its identifier, name, the lead's state, its branch, its merge state, and whether the caller started it. |
| `read_project` | A project. | The lead's state, active turn and failure, the branch, the worktree, the merge target, the merge state with any conflicted files, the lead's last answer of at most 16 kibibytes, and a summary of each worker. |
| `message_project` | A project and a text of at most 32 kibibytes. | Whether the message steered the lead's running turn or began a turn. |
| `stop_project` | A project. | That the stop of the lead and of every living worker of the project is asked. |
| `merge_project` | A project, and optionally a message for the merge commit of at most 4 kibibytes. | Whether the merge was sent, waits for the owner, or was already done. |
| `archive_project` | A project. | That the project is archived. |
| `list_plan` | Nothing. | Every line of the repository's plan. |
| `set_plan_goal` | Optionally a line, a title of at most 256 bytes, a state (open or done), and optionally a note of at most 512 bytes. | The line's identifier. Without a line, a new line is added. |
| `remove_plan_goal` | A line. | That the line is removed. |

The server checks every call against its records, as in sprint 7.

- The caller is the repository agent of the repository, and it is `working`.
- A project that a call names is a work project of the same repository.
- A project that `start_project` starts runs on the caller's machine, and its worktree is made from the main checkout.
- The lead's permission level is at most the caller's. Without a choice it is "Automatic review", or the caller's level when that is narrower.
- The lead's model and effort come from the selection registry, by harness, the role "lead" and the complexity, unless the call names them. The registry gains entries for the role "lead".
- The lead's record names the repository agent as the agent that started it.
- `stop_project`, `archive_project` and `merge_project` act on every work project of the repository, also on one the owner started.
- A plan holds at most 100 lines.
- Each call carries a call identifier, and the server keeps a receipt, as for the worker tools.

The tools that read and list workers never return a project's lead, although the repository agent started it.

A project's lead keeps the five worker tools for its own workers, and nothing more. It reaches no other project.

### How the repository agent hears of its projects

The notices of sprint 7 reach the agent that started an agent.
A project lead that the repository agent started therefore sends the same notices to it: a finished turn with the first 4 kibibytes of the lead's answer, a turn that ended in another way, a stop or a failure, and a stall of 10 minutes.
The notice names the project as well as the lead.

The repository agent also hears of each merge of a project of its repository, whoever started the project.

| Event | Notice to the repository agent |
|---|---|
| The owner approves a merge | The owner approved the merge of the project into its target, and the merge has started. |
| The owner declines a merge | The owner declined the merge, with the owner's note when there is one. |
| A merge ends | The project was merged, with the merge commit; or the merge was refused, with the reason and up to 50 conflicted files. |

A notice about a merge names the project's lead as the agent it is about.

The shipped instructions of the repository agent are a new file of the role "repository".
They list its tools.
They say that it starts projects only for work the owner asked for, keeps the main checkout on the base branch, changes no project's worktree, and changes the base branch only through `merge_project`.

### Merging a project's branch into its merge target

The owner decided earlier that agents merge freely inside a team's own branches, and that a merge into the base branch needs the owner's approval.
This design keeps that rule.

- The base branch of a repository is its main branch.
- `merge_project` with a merge target other than the base branch sends the merge at once.
- `merge_project` with the base branch as the target stores a merge request that waits for the owner. The repository's command center shows it, and the owner approves or declines it there.
- The owner's approval sends the merge. An approval holds until the merge succeeds or the owner declines. A merge that was refused after the approval is sent again by the next `merge_project` without a new approval.
- The approval covers the project's branch as it is when the merge runs. Commits that the lead adds after the approval are merged with it.
- A merge needs a repository agent. Only a project whose worktree was made from the main checkout can be merged, because only that project's branch is in the main checkout's repository. Another project is refused with a sentence that says so.

**What the client does.** The server sends `MergeBranch` to the machine of the main checkout, as a folder operation of sprint 4 that expires after 20 seconds.

1. The client opens the main checkout with the checks of sprint 5.
2. When the target is checked out in the main checkout, the client merges there, and it refuses when the checkout holds a change. When the target is checked out in another worktree, the client refuses. Otherwise it makes a temporary worktree of the target in the folder `merges/<operation>` of its workspace, and merges there.
3. It refuses when the target or the branch does not exist in the repository.
4. It runs Git's merge without fast-forward and with the given message, or a fixed message that names the project's branch. Git runs no hook of the repository during the merge.
5. On a conflict it lists the conflicted files and undoes the merge, so the checkout is as it was.
6. It removes a temporary worktree in every case, without force.
7. A merge that takes longer than 60 seconds is undone and refused.
8. It never pushes. Pushing the target stays the repository agent's ordinary Git work.

The report `BranchMerged` gives the merge commit and the branch's head, or a fixed refusal.
When the branch's head is already in the target, the report says so, and nothing is merged.
A conflicted path is a value used as a key: a path that the client's filter finds unsafe is left out, and the report says that the list is cut.

| Outcome of the command without a report | What the merge becomes |
|---|---|
| Done, failed | Refused, with the reason "failed". |
| Expired, unsupported | Refused: the machine did not take the merge. |
| Interrupted, timed out | Refused, with the reason "unknown". The repository agent checks the main checkout. |
| Removed | Refused, with the reason "machine removed". |

### Tracking a repository by its link, and setting it up

- **Track.** The owner pastes an HTTPS or SSH link. The server compares it with the stored remotes under the existing rules of normal form. An equal remote returns the stored repository and marks it tracked. Otherwise the server stores a new repository, named after the last part of the link without `.git`, with no folder.
- The server keeps the link as the **clone link**, with its user name, because an SSH link to a hosting service needs it. A link that holds a password is refused.
- A tracked repository stays when its last folder is removed. A repository that is not tracked is removed with its last folder and project, as today.
- **Stop tracking** removes a tracked repository that has no folder and no project. A repository with either is refused.
- **Set up** takes a tracked repository, a machine, and the repository agent's harness, model, effort and level. It is refused when the repository already has a folder on that machine, or already has a repository agent.
- Set up stores an operation and the command `CloneRepository` under the lock of the machine, and returns at once. The repository's record shows the machine and the state "cloning".
- The client clones the clone link into a folder named after the repository in its repository folder, as `MakeRepository` uses it. It refuses a name that exists.
- The client clones into a temporary folder beside the target, and renames it into place when the clone is whole. It notes the temporary folder in its state folder, and removes that exact folder at its next start when a clone was cut off.
- The client clones with its own Git settings and keys. Git never asks a question during the clone. A clone that takes longer than 30 minutes is stopped and refused.
- The standard error output of Git stays on the machine. The client sends a fixed reason.
- When the report `RepositoryCloned` is applied, the server stores the folder, clears the state, and stores the repository project, the repository agent, its first item and `StartAgent`, all in one write under the lock of the machine.
- The repository agent's first message is the server's setup message. It asks the agent to read the repository and its instructions file, find how it is built and tested, run its tests when that is safe, and report what it found, without changing a file.
- A clone that failed leaves the repository tracked, with the state "failed" and the reason, until the owner sets it up again.

`CloneRepository` follows the clocks of a folder operation, except that the client may run it for 30 minutes after it took it.
The outcomes without a report are those of `MakeRepository`.

### GitHub accounts

- The owner connects a GitHub account by pasting a personal access token on Settings → Connections.
- The server checks the token with GitHub's application programming interface (API), names the account after its login, and keeps the token in OpenBao. The token never reaches a client, an agent, a log or a reply.
- The owner removes an account, and the server deletes its token.
- "Add a repository" searches the repositories that the connected accounts can reach, with their visibility, description, default branch and both links. The server asks GitHub at the moment of the search, and keeps no copy.
- Tracking a repository from the list uses its SSH link.
- The token is used only to list. A clone uses the machine's own Git settings and keys, until the server holds every sign-in (stage 2, part 6).

### The command center, the plan and All projects

- **Projects and requests.** The repository's command center lists its work projects from `WatchProjects`, and the merges that wait for the owner, with "Approve" and "Decline". The permission requests of part 2 join this list.
- **Checkouts.** It lists the repository's folders and the worktrees of its agents, from records the website already watches.
- **Base-branch activity.** `ReadBaseBranch` asks the machine of the main checkout for the latest 20 commits of the base branch, as a folder operation that waits at most 25 seconds. The subject and the author are display text, masked by the client's filter.
- **The plan.** The repository's record carries its plan. A line is open or done. A line that a project carries shows that project. An open line without a project offers "New project", which opens the New project dialog with the line as the goal and links the project to the line.
- **Trends.** The website counts merged projects by week from the projects it watches. Merged sprints, full runs and usage by project come from the records of parts 3 and 4.
- **All projects.** It lists every work project, with the lead's state and last output as its activity, its stage, and whether a merge or a request waits for the owner. A filter shows archived projects.
- **Archive.** The owner or the repository agent archives a work project whose agents are all final. An archived project leaves the tree. Its agents cannot be resumed. A repository project is never archived.
- **Settings → Machines** lists the worktree of every agent of the machine, leads and workers.
- **Project Settings → General → Code** shows the project's branch, worktree and machine, and lets the owner change its merge target. The machine is shown and not chosen.

### What a restart and a removal do

- A restart of the client ends the leads and the repository agent as it ends any agent. The bell names them, and "Resume" continues each, as sprint 9 built.
- A merge or a clone that a restart cut off is refused with the reason "unknown". A merge in the main checkout may be left half done. The repository agent hears of it and checks the checkout.
- The removal of a machine removes its folders. The repository agent of a main checkout on that machine fails with "machine removed". A tracked repository stays, and can be set up again on another machine.

## Contract changes

Every new number below is the next free one. A new command is a folder operation with the request key and the receipt of sprint 4.

### Link revision 4, amended in place

| File | Change |
|---|---|
| `agents.proto` | `StartAgent` gains `optional string worktree_start_point = <next free>`: the local branch whose head a new worktree branch starts from, at most 255 bytes. Absent: the checkout's current commit, as in sprint 7. Ignored when the branch exists. The comment of `StartAgent` says that the runner never removes a worktree that another start claims. |
| `folders.proto` | `CloneRepository { string operation_id = 1; string clone_link = 2; string name = 3; string expected_root = 4; }`. The clone link is at most 2 kibibytes. The name follows the rules of `MakeRepository`. |
| `folders.proto` | `RepositoryCloned { string operation_id = 1; string command_id = 2; oneof result { FolderFacts facts = 3; CloneRefusal refusal = 4; } }`. |
| `folders.proto` | `enum CloneRefusal { CLONE_REFUSAL_UNSPECIFIED = 0; CLONE_REFUSAL_NAME_EXISTS = 1; CLONE_REFUSAL_PATH_NOT_USABLE = 2; CLONE_REFUSAL_NOT_READABLE = 3; CLONE_REFUSAL_CLONE_FAILED = 4; CLONE_REFUSAL_TIMED_OUT = 5; }`. |
| `folders.proto` | `MergeBranch { string operation_id = 1; string resolved_path = 2; optional string first_commit = 3; string target = 4; string branch = 5; string message = 6; }`. Both branches are at most 255 bytes, and the message at most 4 kibibytes. |
| `folders.proto` | `BranchMerged { string operation_id = 1; string command_id = 2; oneof result { MergeDone merged = 3; MergeRefusal refusal = 4; } repeated string conflicted_paths = 5; bool conflicted_paths_cut = 6; }`, with `MergeDone { string merge_commit = 1; string branch_head = 2; bool already_merged = 3; }`. At most 50 conflicted paths, within the event's budget. |
| `folders.proto` | `enum MergeRefusal { MERGE_REFUSAL_UNSPECIFIED = 0; MERGE_REFUSAL_FOLDER_MISSING = 1; MERGE_REFUSAL_FOLDER_CHANGED = 2; MERGE_REFUSAL_TARGET_MISSING = 3; MERGE_REFUSAL_BRANCH_MISSING = 4; MERGE_REFUSAL_TARGET_BUSY = 5; MERGE_REFUSAL_NOT_CLEAN = 6; MERGE_REFUSAL_CONFLICT = 7; MERGE_REFUSAL_TIMED_OUT = 8; MERGE_REFUSAL_FAILED = 9; }`. |
| `folders.proto` | `ReadBranchLog { string operation_id = 1; string resolved_path = 2; optional string first_commit = 3; string branch = 4; uint32 limit = 5; }`. The limit is at most 50. |
| `folders.proto` | `BranchLogSeen { string operation_id = 1; string command_id = 2; oneof result { BranchLog log = 3; FolderRefusal refusal = 4; } }`, with `BranchLog { repeated BranchCommit commits = 1; bool branch_missing = 2; }` and `BranchCommit { string commit = 1; string subject = 2; string author = 3; int64 committed_unix = 4; }`. A subject is at most 256 bytes, and an author at most 128. |
| `commands.proto` | `Command.action` gains `CloneRepository clone_repository`, `MergeBranch merge_branch` and `ReadBranchLog read_branch_log`, each with the next free number. |
| `events.proto` | `Event.report` gains `RepositoryCloned repository_cloned`, `BranchMerged branch_merged` and `BranchLogSeen branch_log_seen`, each with the next free number. |
| `tools.proto` | `CallToolRequest` and `CallToolResponse` gain one arm each for the ten tools of the repository agent, below. |
| `tools.proto` | `ToolRefusalKind` gains `NOT_A_REPOSITORY_AGENT`, `UNKNOWN_PROJECT`, `PROJECT_LIVING`, `MERGE_UNAVAILABLE`, `PLAN_FULL` and `UNKNOWN_PLAN_GOAL`. The comment of `NOT_A_LEAD` says that a repository agent counts as a lead. |
| `tools.proto` | The header names the repository agent's tools and their checks. |

The messages of the tools in `tools.proto`:

```proto
message StartProjectRequest {
  string goal = 1;
  string harness = 2;
  optional string model_id = 3;
  optional string effort_id = 4;
  optional PermissionLevel permission_level = 5;
  WorkerComplexity complexity = 6;
  optional string merge_target = 7;
  optional string plan_goal_id = 8;
}
message StartProjectResult {
  string project_id = 1;
  string name = 2;
  string lead_id = 3;
  string branch = 4;
  string model_id = 5;
  string effort_id = 6;
}
message ListProjectsRequest {}
message ListProjectsResult { repeated ProjectSummary projects = 1; }
message ProjectSummary {
  string project_id = 1;
  string name = 2;
  WorkerState lead_state = 3;
  string branch = 4;
  ProjectMergeState merge_state = 5;
  bool started_by_caller = 6;
}
message ReadProjectRequest { string project_id = 1; }
message ReadProjectResult {
  string name = 1;
  WorkerState lead_state = 2;
  optional uint64 active_turn = 3;
  optional string failure = 4;
  string branch = 5;
  string folder = 6;
  string merge_target = 7;
  ProjectMergeState merge_state = 8;
  optional string merge_commit = 9;
  repeated string conflicted_paths = 10;
  string last_answer = 11;
  bool last_answer_cut = 12;
  repeated WorkerSummary workers = 13;
}
message MessageProjectRequest { string project_id = 1; string text = 2; }
message MessageProjectResult { MessageWorkerDelivery delivery = 1; uint64 turn = 2; }
message StopProjectRequest { string project_id = 1; }
message StopProjectResult {}
message MergeProjectRequest { string project_id = 1; optional string message = 2; }
message MergeProjectResult { MergeProjectOutcome outcome = 1; }
enum MergeProjectOutcome {
  MERGE_PROJECT_OUTCOME_UNSPECIFIED = 0;
  MERGE_PROJECT_OUTCOME_SENT = 1;
  MERGE_PROJECT_OUTCOME_WAITING_FOR_OWNER = 2;
  MERGE_PROJECT_OUTCOME_ALREADY_MERGED = 3;
}
enum ProjectMergeState {
  PROJECT_MERGE_STATE_UNSPECIFIED = 0;  // No merge was asked.
  PROJECT_MERGE_STATE_WAITING_FOR_OWNER = 1;
  PROJECT_MERGE_STATE_MERGING = 2;
  PROJECT_MERGE_STATE_MERGED = 3;
  PROJECT_MERGE_STATE_REFUSED = 4;
  PROJECT_MERGE_STATE_DECLINED = 5;
}
message ArchiveProjectRequest { string project_id = 1; }
message ArchiveProjectResult {}
message ListPlanRequest {}
message ListPlanResult { repeated PlanLine lines = 1; }
message PlanLine {
  string goal_id = 1;
  string title = 2;
  PlanGoalState state = 3;
  optional string project_id = 4;
  optional string note = 5;
}
enum PlanGoalState {
  PLAN_GOAL_STATE_UNSPECIFIED = 0;
  PLAN_GOAL_STATE_OPEN = 1;
  PLAN_GOAL_STATE_DONE = 2;
}
message SetPlanGoalRequest {
  optional string goal_id = 1;
  string title = 2;
  PlanGoalState state = 3;
  optional string note = 4;
}
message SetPlanGoalResult { string goal_id = 1; }
message RemovePlanGoalRequest { string goal_id = 1; }
message RemovePlanGoalResult {}
```

### The public interface

`projects.proto`:

| Change | What it carries |
|---|---|
| `Project` gains `ProjectKind kind` | `PROJECT_KIND_WORK` or `PROJECT_KIND_REPOSITORY`. |
| `Project` gains `string merge_target` | The branch that the project merges into. Empty for a repository project. |
| `Project` gains `optional ProjectMerge merge` | Absent until a merge is asked. |
| `Project` gains `bool archived` | True once archived. |
| `Project` gains `optional string started_by_agent_id` | The repository agent that started the project, absent when the owner started it. |
| `Project` gains `optional string plan_goal_id` | The line of the plan that the project carries. |
| `Project.branch` | Its comment says that a work project's branch is set at creation. |
| `enum ProjectKind` | `PROJECT_KIND_UNSPECIFIED = 0; PROJECT_KIND_WORK = 1; PROJECT_KIND_REPOSITORY = 2;` |
| `message ProjectMerge` | `ProjectMergeState state = 1; string target = 2; bool approved = 3; google.protobuf.Timestamp requested_at = 4; optional google.protobuf.Timestamp decided_at = 5; optional string merge_commit = 6; optional google.protobuf.Timestamp merged_at = 7; MergeRefusalReason refusal = 8; repeated string conflicted_paths = 9; bool conflicted_paths_cut = 10; optional string decline_note = 11;` |
| `enum ProjectMergeState` | The values of the link's enum of the same name, with the prefix `PROJECT_MERGE_STATE_`. |
| `enum MergeRefusalReason` | The link's `MergeRefusal` values, and `UNKNOWN`, `NOT_TAKEN` and `MACHINE_REMOVED`, with the prefix `MERGE_REFUSAL_REASON_`. The website chooses the sentence. |
| `Repository` gains `bool tracked` | True when the owner tracks the repository by its link. |
| `Repository` gains `optional string clone_link` | The link that the owner tracked, with its user name and without a password. |
| `Repository` gains `optional RepositorySetup setup` | Present while a set-up clones or after it failed. |
| `Repository` gains `repeated PlanGoal plan` | The plan, in its order. |
| `message RepositorySetup` | `string client_id = 1; RepositorySetupState state = 2; CloneFailureReason failure = 3; google.protobuf.Timestamp started_at = 4;` with `RepositorySetupState` cloning or failed, and `CloneFailureReason` holding the link's `CloneRefusal` values and `UNKNOWN`, `NOT_TAKEN` and `MACHINE_REMOVED`. |
| `message PlanGoal` | `string id = 1; string title = 2; PlanGoalState state = 3; optional string project_id = 4; optional string note = 5; google.protobuf.Timestamp updated_at = 6;` |
| `CreateProjectRequest` gains | `ProjectKind kind`, where unspecified means work; `optional string merge_target`; `optional string plan_goal_id`. |
| `CreateProject` | A work project no longer reserves the folder. A repository project reserves it as before, and is refused with `already_exists` and the sentence "The repository already has an agent." when one exists that is not archived. |

New calls of `ProjectService`, each with a request key:

| Call | Request | Reply | Refusals beyond the existing ones |
|---|---|---|---|
| `TrackRepository` | `string link` | `Repository repository` | The link is no HTTPS or SSH link to a repository, or holds a password: `invalid_argument`. |
| `UntrackRepository` | `string repository_id` | empty | The repository has a folder or a project: `failed_precondition`. |
| `SetUpRepository` | `string repository_id; string client_id; string harness; optional string model_id; optional string effort_id; optional PermissionLevel permission_level` | `string operation_id` | The repository has a folder on the machine, or has an agent: `already_exists`. The machine has no repository folder: `failed_precondition`. |
| `UpdateProject` | `string project_id; string merge_target` | `Project project` | The branch name is invalid: `invalid_argument`. |
| `ArchiveProject` | `string project_id` | `Project project` | An agent of the project is not final: `failed_precondition`. The project is a repository project: `invalid_argument`. |
| `ApproveMerge` | `string project_id` | `Project project` | No merge waits for the owner: `failed_precondition`. |
| `DeclineMerge` | `string project_id; optional string note` | `Project project` | No merge waits for the owner: `failed_precondition`. The note is longer than 1 kibibyte: `invalid_argument`. |
| `ReadBaseBranch` | `string repository_id` | `repeated BaseBranchCommit commits; bool branch_missing` | The repository has no main checkout: `failed_precondition`. The folder operation refusals of sprint 4. |

`BaseBranchCommit` is `string commit = 1; string subject = 2; string author = 3; google.protobuf.Timestamp committed_at = 4;`.
Each refusal has one fixed sentence, chosen by the server, as for the existing calls. The sentences are proposed copy.

`agents.proto`:

| Change | What it carries |
|---|---|
| `AgentRole` gains `AGENT_ROLE_REPOSITORY_AGENT` | The lead of a repository project. |
| `ResumeAgent` | Refused with `failed_precondition` for an agent of an archived project. |
| Comments | `ThreadItem.origin_agent_id` names, for a notice, the worker or the project's lead that it is about. `MESSAGE_ORIGIN_NOTICE` covers notices about a project and a merge. |

A new file `connections.proto` with `ConnectionService`:

| Call | Request | Reply |
|---|---|---|
| `ListGitHubAccounts` | empty | `repeated GitHubAccount accounts` |
| `ConnectGitHub`, with a request key | `string token` | `GitHubAccount account` |
| `DisconnectGitHub`, with a request key | `string login` | empty |
| `SearchGitHubRepositories` | `optional string login; string query; optional string page_token` | `repeated GitHubRepository repositories; optional string next_page_token` |

`GitHubAccount` is `string login = 1; google.protobuf.Timestamp connected_at = 2; bool refused = 3;`, where `refused` says that GitHub refused the token at the last search.
`GitHubRepository` is `string login = 1; string full_name = 2; bool private = 3; string description = 4; string default_branch = 5; string https_link = 6; string ssh_link = 7; google.protobuf.Timestamp pushed_at = 8; optional string repository_id = 9;`, where `repository_id` names the stored repository with an equal remote.
A token is at most 1 kibibyte, a query at most 256 bytes, and a description at most 512 bytes.
`GetServer` lists `lgtm.v1.ConnectionService` when the server has it.

## Work items

The rule of 2026-11-30 holds: each item is built from this design, its builder writes the few tests it needs first, and one reviewer of the other vendor checks it.
"Starts after" names the only items that an item waits for.
The numbered database changes of the Projects part are named with letters here, and the orchestrator gives them the next free numbers in the order a, b, c, d.

| Item | Side | What | Files it may edit | Starts after |
|---|---|---|---|---|
| s1-repo-K1 | Contract | Every contract change of this document, with the generated code. | `src/contracts/proto/lgtm/link/v1/agents.proto`, `src/contracts/proto/lgtm/link/v1/folders.proto`, `src/contracts/proto/lgtm/link/v1/commands.proto`, `src/contracts/proto/lgtm/link/v1/events.proto`, `src/contracts/proto/lgtm/link/v1/tools.proto`, `src/contracts/proto/lgtm/v1/projects.proto`, `src/contracts/proto/lgtm/v1/agents.proto`, a new `src/contracts/proto/lgtm/v1/connections.proto`, the generated code under `src/contracts/gen/` | Nothing |
| s1-repo-S1 | Server | Projects in worktrees: the two kinds, no reservation for a work project, the server's branch, the merge target and the start point, the link to a plan line, one repository project per repository, `UpdateProject`, `ArchiveProject`, and the new fields on the projects watch. | `src/server/internal/projects/create_project.go`, `src/server/internal/projects/holds.go`, `src/server/internal/projects/project_watch.go`, a new `src/server/internal/projects/project_settings.go`, a new `src/server/internal/projects/migrations/` change a | s1-repo-K1 |
| s1-repo-S2 | Server | The Agents part for leads in worktrees and the repository agent: a worker starts from the lead's worktree, a worker in a worktree lead's checkout gets no folder hold, the worker queries leave out project leads, the role `AGENT_ROLE_REPOSITORY_AGENT` on the watch, the refusal to resume in an archived project, and `stop_project` for a lead with its workers. | `src/server/internal/agents/workers.go`, `src/server/internal/agents/worker_tools.go`, `src/server/internal/agents/models.go`, `src/server/internal/agents/collection_watch.go`, `src/server/internal/agents/resume.go` | s1-repo-K1 |
| s1-repo-S3 | Server | Tracking and set-up: `TrackRepository`, `UntrackRepository`, `SetUpRepository` with its clone operation, the applying of `RepositoryCloned` with the repository agent and the setup message, the set-up state on the watch, and tracked repositories that survive a removal. | New files `src/server/internal/projects/track.go` and `src/server/internal/projects/setup.go`; `src/server/internal/projects/repositories.go`, `src/server/internal/projects/watch.go`, `src/server/internal/projects/removal.go`, `src/server/internal/projects/repository_reports.go`; a new change b in `src/server/internal/projects/migrations/` | s1-repo-S1 |
| s1-repo-S4 | Server | Merges and the base branch: the merge request, `ApproveMerge`, `DeclineMerge`, the command `MergeBranch` and the applying of `BranchMerged`, the outcomes without a report, and `ReadBaseBranch`. | New files `src/server/internal/projects/merge.go` and `src/server/internal/projects/branch_log.go`; `src/server/internal/projects/operations.go`, `src/server/internal/projects/repository_settlement.go`; a new change c in `src/server/internal/projects/migrations/` | s1-repo-S1 |
| s1-repo-S5 | Server | The plan: its lines, their limits, the link of a project to a line, and the plan on the repositories watch. | A new `src/server/internal/projects/plan.go`; a new change d in `src/server/internal/projects/migrations/`; the plan's part of `src/server/internal/projects/watch.go` | s1-repo-S3, for `watch.go` |
| s1-repo-S6 | Server | The Teams part: the ten tools of the repository agent and its use of the worker tools, the notices of project leads and of merges, the shipped file of the role "repository", the lead's role entries in the registry, and the wiring of the new calls of `ProjectService`, the new reports and the new settlements. | `src/server/internal/teams/tools.go`, a new `src/server/internal/teams/project_tools.go`, `src/server/internal/teams/notices.go`, `src/server/internal/teams/roles/roles.go`, a new `src/server/internal/teams/roles/shipped/repository.md`, the registry file in `src/server/internal/teams/selection/`, `src/server/internal/app/projects_hooks.go`, `src/server/internal/app/start.go`, `src/server/internal/api/server.go` | s1-repo-S2, s1-repo-S4, s1-repo-S5, and s1-repo-S7 for `start.go` and `server.go` |
| s1-repo-S7 | Server | GitHub accounts: `ConnectionService`, the token in OpenBao, the calls to GitHub's API, its routes, and the service on `GetServer`. | A new `src/server/internal/connections/`; `src/server/internal/api/server.go`, `src/server/internal/app/start.go` | s1-repo-K1 |
| s1-repo-C1 | Client | The runner: the start point of a new worktree, and no removal of a worktree that another start claims. | `src/client/internal/runner/worktree.go`, `src/client/internal/runner/claims.go` | s1-repo-K1 |
| s1-repo-C2 | Client | The Folders part: the clone with its temporary folder and its cleanup at the next start, the merge with its temporary worktree, and the log of a branch. | New files `src/client/internal/folders/clone.go`, `src/client/internal/folders/merge.go` and `src/client/internal/folders/branch_log.go`; `src/client/internal/link/folder_command.go`, `src/client/internal/link/commands.go`; the start of the client in `src/client/internal/app/client.go` | s1-repo-K1 |
| s1-repo-C3 | Client | The tool server: the schemas of the ten tools for Claude Code and Codex. | `src/client/internal/runner/tools.go`, `src/client/internal/runner/codex_tools.go` | s1-repo-K1 |
| s1-repo-W1 | Website | Projects: the branch and worktree at creation, the merge target in New project and in Project Settings → General → Code, All projects with archived projects, activity and waiting state, and "Archive". | `src/frontend/src/dialogs.tsx`, `src/frontend/src/screens/home.tsx`, `src/frontend/src/server/sync.ts`, `src/frontend/src/texts/en.json`, new files in `src/frontend/e2e/` | s1-repo-K1 |
| s1-repo-W2 | Website | The repository page: the repository agent's column, its start on a folder, the command center with projects, waiting merges with "Approve" and "Decline", checkouts, base-branch activity and the plan; the repository agent in the tree; worktrees on Settings → Machines. | `src/frontend/src/screens/repo.tsx`, `src/frontend/src/screens/center.tsx`, `src/frontend/src/app.tsx`, `src/frontend/src/server/agent-records.ts`, `src/frontend/src/server/repositories.ts`, `src/frontend/src/texts/en.json`, new files in `src/frontend/e2e/` | s1-repo-W1, for `en.json` |
| s1-repo-W3 | Website | Tracking: "Add a repository" by link and from GitHub, "Repository setup" with "Set up" and "Stop tracking", and Settings → Connections. | `src/frontend/src/screens/service.tsx`, a new `src/frontend/src/server/connections.ts`, `src/frontend/src/server/repositories.ts`, `src/frontend/src/texts/en.json`, new files in `src/frontend/e2e/` | s1-repo-W2, for `repositories.ts` and `en.json` |
| s1-repo-W4 | Website | The trends of the command center. | `src/frontend/src/screens/center.tsx`, `src/frontend/src/texts/en.json` | s1-repo-W3, and the website items of parts 3 and 4 that give sprints, full runs and usage |
| s1-repo-X1 | Stack | The stand-in learns to call the repository agent's tools, and the paired checks of this part. | New files `src/linktest/s1_repo_*_test.go`; the stand-in in `src/linktest/` | s1-repo-S6, s1-repo-C1, s1-repo-C2, s1-repo-C3 |

The stand-in in `src/linktest/` and `src/frontend/src/texts/en.json` are shared with the other parts of stage 1, and the orchestrator orders their items.
The server's notices in `notices.go` and the registry may also be edited by part 3, and the orchestrator orders s1-repo-S6 with that part's items.

## Paired checks

The paired checks run the real server and the real client against a real PostgreSQL, with the stand-in for the harness and a real Git.
A test reaches a "remote" through Git's rewriting of a link in the client's own Git settings, which points an HTTPS link at a bare repository on the same disk.

| Check | Outcome | What is observed |
|---|---|---|
| P1 | Several projects run on one repository | Two projects are created on one repository and machine, one after the other. Each lead starts in its own worktree, on a branch of the form `lgtm/<words>-<six characters>`, made from the head of the merge target. The main checkout's branch and files are unchanged. A third project with another merge target starts from that target's head. |
| P2 | Workers of a lead in a worktree | The lead of P1 starts a worker without a branch and one in its checkout. The first works in a worktree made from the lead's commit. The second shares the lead's worktree. The lead is stopped while the second worker runs, and the lead's worktree stays. |
| P3 | The repository agent coordinates projects | A stand-in repository agent calls `start_project`. The project's lead starts with the goal, the merge target and the registry's choice for a lead. The lead finishes a turn, and the repository agent receives the notice with the answer. `read_project`, `message_project` and `stop_project` act on the lead. A project lead's own `list_workers` holds no project, and a project lead's call of `start_project` is refused. |
| P4 | Merging a project's branch | `merge_project` into a working branch merges at once, without the main checkout's branch changing. `merge_project` into the base branch waits. `ApproveMerge` merges it, and the base branch holds the merge commit. A conflicting branch is refused with its files, and the target and the main checkout are as they were. The repository agent receives a notice for each. |
| P5 | Tracking and set-up | `TrackRepository` stores a repository with no folder. `UntrackRepository` removes it. A second tracked repository is set up on a machine: the clone appears in the repository folder, the folder is stored, and the repository agent starts in it with the setup message. `UntrackRepository` is then refused. A clone into an existing name is refused, and the repository stays tracked with the state "failed". |
| P6 | Base-branch activity and the plan | `ReadBaseBranch` returns the latest commits of the main checkout's base branch. The repository agent adds three lines to the plan. A project created from an open line links to it, and the line shows the project. |
| P7 | The owner's screens | In the browser against a real server, the owner starts the repository agent on a folder, talks to it, approves a waiting merge on the command center, sees the base-branch activity, starts a project from a plan line, archives a finished project, and finds it in All projects with the filter for archived projects. |
| P8 | GitHub accounts | Against a stand-in of GitHub's API, the owner connects a token, searches the repositories, tracks one by its SSH link, and removes the account. The token appears in no reply and no log line of the server. |
| P9 | All of it, for real | On the everyday stack with real harnesses, the owner asks the repository agent of this repository for two pieces of work. It starts two projects that build at once, hears that they finished, merges one into a working branch, and asks to merge into the base branch. The owner approves on the command center. |

P9 is the owner's own check.

## What the owner asked for, and what this design adds

### What the owner asked for

- Several projects run on one repository at once, each in its own worktree and on its own branch (owner, 2026-12-01).
- An agent of the repository coordinates them, as an orchestrator with sub-orchestrators does in Herdr today (owner, 2026-12-01).
- The fourteen lines of `docs/website-checklist.md` placed in this part: the tree with the repository agent; worktrees on Settings → Machines; tracking from GitHub and by link; set-up with a repository agent; stopping the tracking; talking to the repository agent; the command center's projects, requests, checkouts and base-branch activity; the plan with a project from an open line; trends; All projects with its search and states; the project's branch and worktree; GitHub accounts; and Project Settings → General → Code.
- Merging project branches into the base branch, and what the repository agent may do with the lead's tools (the task of 2026-12-01).
- The rule that a merge into the base branch needs the owner's approval comes from an earlier decision of the owner.

### What this design adds

These are needed to build the owner's asks, and are in the work items:

- The project of the kind "repository" as the home of the repository agent.
- The server's branch for a project, and the start point of a worktree.
- The rule that the runner never removes a worktree that another start claims.
- Merges by the client in a temporary worktree of the target, with hooks off, and the merge request on the command center.
- Ten tools of the repository agent, and its notices about projects and merges.
- The shipped instructions of the role "repository", and the setup message.
- The clone with its temporary folder, its limit of 30 minutes, and its cleanup.
- The tracked state, the clone link, and `ReadBaseBranch`.

### Additions for the owner's yes

None of these is in the work items.

1. **Removing a kept worktree by hand, also with its changes.** The list "After the move" of sprint 10 placed it here, but no line of the checklist and no decision of the owner asks for it.
2. **A pull request as the way a merge reaches the base branch.** The server would open it through GitHub's API. The repository agent can open one with its own tools today.
3. **A setting of a repository that lets its agent merge into the base branch without the owner.** It would replace the approval for a repository the owner trusts.
4. **An editor of the plan on the website.** Today only the repository agent changes the plan, when the owner asks it.
5. **Restoring an archived project.** No line asks for it.
6. **Choosing a project's machine for new runs.** The line of Project Settings names it, but a project's worktree and branch live on one machine, so a move needs its branch pushed and fetched first.
7. **A fetch of the remote before a project starts.** It would start each project from the remote's newest commit instead of the local branch.

## Choices for the owner

Each item is built as written until the owner answers.

1. The repository agent is the lead of a project of the kind "repository", one per repository, in the main checkout. Default taken.
2. Every new work project gets a worktree and a branch of its own. There is no choice to run a project in the folder itself. Default taken.
3. The server names a project's branch `lgtm/<words>-<six characters>`. The owner does not name it. Default taken.
4. A project's branch starts from the local head of its merge target, without a fetch. Default taken.
5. A merge into the repository's main branch waits for the owner's approval, and a merge into any other branch does not. Default taken, from the owner's earlier rule.
6. The approval covers the project's branch as it is when the merge runs, and it holds until the merge succeeds or the owner declines. Default taken.
7. The client merges without fast-forward and without the repository's hooks, undoes a conflict, and never pushes. Default taken.
8. Only a project whose worktree was made from the main checkout can be merged through LGTM Studio. Default taken.
9. The repository agent starts projects without asking the owner for each one, and its instructions limit it to work that the owner asked for. Default taken. The other choice is a request to the owner before each start.
10. The repository agent's project tools act on every work project of its repository, and it hears the notices only of the projects it started, and of every merge. Default taken.
11. The repository agent also has the worker tools for its own workers. Default taken.
12. The setup message asks the repository agent to report what it found and change no file. Default taken. The other choice is the idea of 2026-11-20, in which it writes LGTM Studio's settings for the repository into the main checkout and commits them.
13. A GitHub account is connected by a personal access token, used only to list repositories. A clone uses the machine's own Git settings and keys, and a repository from GitHub is tracked by its SSH link. Default taken.
14. A clone may take 30 minutes, a merge 60 seconds, and a plan holds 100 lines. Default taken.
15. Visible changes: the repository agent's column and its start; the command center's projects, waiting merges, checkouts, base-branch activity, plan and trends; "Add a repository" by link and from GitHub; "Repository setup"; Settings → Connections; All projects with archived projects; the merge target in New project and Project Settings; worktrees on Settings → Machines. The sentences are proposed copy, shown to the owner before the website is built.
