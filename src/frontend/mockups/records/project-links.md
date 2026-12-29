# The project screens and their links

This inventory covers 38 screens and 162 saved states rebuilt for task 4.8.
The state and address inventories come from `captures/project-keys.json` and `captures/project-links.json`.
The page files are relative to `src/frontend/mockups/site/`.
The product sources and component paths are relative to `src/client/ui/src/`.
The component lists below come from reading each screen renderer, its rendered helper functions, and the fixture branches for its saved states.
This is a source audit, supplemented by the specific preview observations recorded at the end of this document.
It does not claim that every component was inspected in every state in the browser.
A state qualifier limits a component to the saved branch that renders it.
The per-screen lists describe the main view, and the following common shell list applies separately.
Components reachable only through another imported view are omitted.
The common application shell is `app.tsx`, which supplies the project and repository navigation, the lead conversation, and the settings tabs.
The common shell shows `Tabs`, `Avatar`, `Menu`, and `Icon`.
Desktop layouts also show the lead thread and its `Composer` and `Resizer` when the conversation pane is open.
A retained project-lead thread in column layout can include `WaitingDock` (`thread.tsx`) and its `ServerRequestCard` components for the project’s open requests, even when its message history is empty or loading.
Question cards use `QuestionForm`, `Avatar`, and `Rich`.
This conditional waiting-card rule applies to the common lead pane on the project screens, in addition to any thread rendered inside the main view.
The phone layout shows one pane at a time, and the Lead button switches panes.
The drawing captures and saved design records are maintained by the team lead and the capture builders.
This inventory does not change those records.

## shared-files: Files

The product source is `screens/files.tsx`, through `ServerFilesTab`.
The audit follows `ServerFilesTab`, `ServerFiles`, `ServerTree`, `EntryPath`, `CommitServerFile`, and `ScratchArchive`.
The main view uses `Icon`, `Menu`, and `ListResizer` on desktop.
The text-file and unsaved states use `CodeEditor` (`editor.tsx`).
The phone file detail uses the native back button.
The desktop open-file header calls `Back`, which displays its control only after following a link with a return destination.
The empty file pane has no file header and does not call `Back`.
The commit-dialog, new-entry-dialog, and archive-dialog states use `Dialog`.
The tree rows and label tags are the local `ServerTree` and `LabelTags` composites.

| State | Page file |
| --- | --- |
| text-file | shared-files.html |
| tree | shared-files-tree.html |
| unsaved | shared-files-unsaved.html |
| commit-dialog | shared-files-commit-dialog.html |
| new-entry-dialog | shared-files-new-entry-dialog.html |
| archive-dialog | shared-files-archive-dialog.html |
| no-file-open | shared-files-no-file-open.html |
| offline | shared-files-offline.html |
| reading | shared-files-reading.html |

The files navigation control opens `/p/console/files`, saved as `shared-files-tree.html`.

The common project navigation links below remain available from this screen.


The Git tab opens `shared-git.html`, and the Actions tab opens `shared-actions.html`.

## shared-git: Git

The product source is `screens/git.tsx`, through `GitTab`.
The audit follows `GitTab`, `Changes`, `History`, `Author`, `Conflicts`, `ServerIntegrate`, and `ServerMergeReview`.
The main view uses `Icon`, `Back`, and `Menu` for checkout navigation.
The history state uses `Avatar` or `OwnerAvatar` through `Author` for its author portraits.
The changes, split, and history layouts use `ListResizer` on desktop.
The clean, no-commits, no-worktrees, reading, and error branches use `Empty` for their messages.
The file and commit views use the local `Diff`, `FileHead`, `FileRow`, and `History` composites.
The conflict state uses the local `Conflicts` composite.
The merge-review-dialog state uses `Dialog` and `MergeFacts` from `ui.tsx`.

| State | Page file |
| --- | --- |
| changes | shared-git.html |
| split | shared-git-split.html |
| history | shared-git-history.html |
| conflict | shared-git-conflict.html |
| clean | shared-git-clean.html |
| no-commits | shared-git-no-commits.html |
| no-worktrees | shared-git-no-worktrees.html |
| offline | shared-git-offline.html |
| error | shared-git-error.html |
| reading | shared-git-reading.html |
| merge-review-dialog | shared-git-merge-review-dialog.html |

The git navigation control opens `/p/console/git`, saved as `shared-git.html`.

The common project navigation links below remain available from this screen.


The Files tab opens `shared-files-tree.html`.
The merge-review fixture says No full run, so it does not show a workflow-evidence link to Actions.

## shared-terminal: Terminal

The product source is `screens/terminal.tsx`, through `ServerTerminalPanel`.
The audit follows `ServerTerminalPanel`, `ServerTerminals`, and `ServerTerminalWhere`.
The open, ended, and offline states use `Icon`, `Menu`, and the local `ServerScreen` terminal surface.
The where-dialog state uses `Dialog` and `Icon` for the destination picker.
The launch control uses `TerminalLaunch` (`terminal-launch.tsx`).

| State | Page file |
| --- | --- |
| open | shared-terminal.html |
| ended | shared-terminal-ended.html |
| offline | shared-terminal-offline.html |
| where-dialog | shared-terminal-where-dialog.html |

The open, ended, and offline states retain the common project navigation.
The where-dialog state is drawn over Home at `/home`, so the project tabs are not present behind that dialog.

## project-board: Project board

The product source is `screens/project.tsx`, through `Board`.
The audit follows `Board`, `BoardView`, `SprintCard`, `TableView`, and `RoadmapView`.
The board, table, roadmap, and empty layouts use `Icon` and `Menu` for the board toolbar.
The board cards use `AcceptanceLink` (`screens/acceptance.tsx`) and the local `Priority` and `ServerCardFoot` composites.
The table state uses `WorkLabel` (`work-label.tsx`) and `AcceptanceLink`.
The roadmap state also uses `AcceptanceLink`.
The archived state uses `Empty`.
The empty board keeps its lanes and does not use an empty-state component.
The board cards do not render `Avatar`.

| State | Page file |
| --- | --- |
| board | project-board.html |
| table | project-board-table.html |
| roadmap | project-board-roadmap.html |
| empty | project-board-empty.html |
| archived | project-board-archived.html |

The board navigation control opens `/p/console/board`, saved as `project-board.html`.

The common project navigation links below remain available from this screen.


The Thread view sprint card opens `project-sprint-requests.html`.
Its Tasks tab opens `project-sprint.html`, and its first task row opens `project-task.html`.

## project-sprint: Sprint

The product source is `screens/project.tsx`, through `SprintPage`.
The audit follows `SprintPage`, its phase menu, `AddTaskForm`, and the task table.
The sprint frame uses `Icon`, `Back`, and `Menu` for the Build phase control.
The tasks state uses `WorkLabel`, `Avatar`, and `AcceptanceLink`.
The requests state uses `ServerRequestCard` (`thread.tsx`), which renders `Avatar`, `QuestionForm`, and its request text through `Rich`.
The acceptance state uses `AcceptanceList` (`screens/acceptance.tsx`).
The sprint aside uses `RequirementText` (`screens/requirement-text.tsx`) for its goal in every loaded sprint state without an open task.
The not-found state returns before that aside is rendered.
The aside is visible when the sprint container is wider than 600 pixels and hidden at narrower widths.
At 600 pixels and narrower, the header uses `RequirementText` for the same goal, including when a task is open.
The plan body uses native headings and preformatted text, rather than `RequirementText`.
The add-task state uses `AddTaskForm` in `screens/project.tsx`.
The not-found state uses `Empty`.

| State | Page file |
| --- | --- |
| tasks | project-sprint.html |
| requests | project-sprint-requests.html |
| acceptance | project-sprint-acceptance.html |
| plan | project-sprint-plan.html |
| no-tasks | project-sprint-no-tasks.html |
| add-task | project-sprint-add-task.html |
| not-found | project-sprint-not-found.html |

The sprint navigation control opens `/p/console/sprint/sp2`, saved as `project-sprint-requests.html`, with its initial route at `/p/console/sprint/sp2/requests`.

The common project navigation links below remain available from this screen.


The first task row opens `project-task.html`, and the Board control returns to `project-board.html`.

## project-task: Task

The product source is `screens/project.tsx`, through `SprintPage`.
The audit follows `SprintPage` with an open task, `ServerTaskDoc`, and `TaskEventLine`.
The enclosing sprint frame uses `Icon`, `Back`, and `Menu`.
The task document uses `AgentLine` from `ui.tsx` for the holder, with its nested `Avatar`.
The task document uses `AcceptanceList` (`screens/acceptance.tsx`).
The status and history rows use the local `ServerTaskWord` and `TaskEventLine` composites.
The main task table is replaced by the open document.
The sibling task rail remains visible beside that document when the sprint container is wider than 600 pixels.
Its rows use `WorkLabel` in all three saved task states.
At 600 pixels and narrower the rail is hidden, and the sprint header shows the goal through `RequirementText`, even with the task document open.

| State | Page file |
| --- | --- |
| claimed | project-task.html |
| review | project-task-review.html |
| done | project-task-done.html |

The task navigation control opens `/p/console/sprint/sp2/tasks/t18`, saved as `project-task.html`.

The common project navigation links below remain available from this screen.


The Message Builder 1 control opens `project-agent.html`.
The sprint Tasks tab returns to `project-sprint.html`.

## project-teams: Teams

The product source is `screens/project.tsx`, through `ServerTeams`.
The audit follows `ServerTeams`.
Both list and empty states use a native table, and the empty message is a table row.
The main view does not render `AgentLine`, `Avatar`, `Icon`, or `Empty`.
The common shell components listed above still apply.

| State | Page file |
| --- | --- |
| list | project-teams.html |
| empty | project-teams-empty.html |

The teams navigation control opens `/p/console/team`, saved as `project-teams.html`.

The common project navigation links below remain available from this screen.


The Threads team name opens `project-team.html`.

## project-team: Team details

The product source is `screens/project.tsx`, through `ServerTeamPage`.
The audit follows `ServerTeamPage`.
The team state uses `Back`, `Icon`, `AssignmentLabel`, `WorkLabel`, and `AcceptanceLink`.
The assignment labels come from `work-label.tsx`.
The not-found state uses `Empty`.
The table prints the lead name directly and does not render `AgentLine`.

| State | Page file |
| --- | --- |
| team | project-team.html |
| not-found | project-team-not-found.html |

The team navigation control opens `/p/console/team/console-threads`, saved as `project-team.html`.

The common project navigation links below remain available from this screen.


The Builder 1 agent link opens `project-agent.html`, and All teams in the not-found state opens `project-teams.html`.

## project-agents: Agent roster

The product source is `screens/messages.tsx`, through `AgentsTab`.
The audit follows `AgentsTab`, `LaneRow`, `RowActions`, and the roster filter branch.
The roster uses `Icon`, `Avatar`, `Menu`, and `AssignmentLabel` (`work-label.tsx`).
The assignment labels render `WorkLabel` for the linked task.
The saved empty state applies the Threads team filter automatically after the team feed arrives.
Its settled main view uses `Empty` with No agents in this team.
The roster state does not use `Empty`.
The local `RosterTeam`, `RosterPending`, and `Context` composites supply the team, waiting reason, and context meter.

| State | Page file |
| --- | --- |
| roster | project-agents.html |
| empty | project-agents-empty.html |

The agents navigation control opens `/p/console/agents`, saved as `project-agents.html`.

The common project navigation links below remain available from this screen.


The Builder 1 row opens `project-agent.html`.

## project-agent: Agent details

The product source is `screens/project.tsx`, through `AgentPage`.
The audit follows `AgentPage`, `TaskTable`, `AgentChanges`, and `ServerAgentChanges`.
The view uses `Avatar`, `Icon`, `WorkLabel`, and `AcceptanceLink`.
The changes section uses `AgentChanges` (`screens/git.tsx`) and its local diff rows.
The no-task state shows native muted `p.agp-none` text for the current assignment and task list.
It skips `TaskTable` when no tasks remain, so it does not render `Empty`.
The no-task state replaces both the current-task panel and the task table with muted messages.

| State | Page file |
| --- | --- |
| working | project-agent.html |
| no-task | project-agent-no-task.html |

The common project navigation links below remain available from this screen.


The Threads link opens `project-team.html`, and the current task link opens `project-task.html`.

## project-lead-chat: Lead conversation

The product source is `screens/chat.tsx`, through `RealAgentThread`.
The audit follows `RealAgentThread`, `ThreadView`, `ReplyBubble`, `ServerRequestCard`, and `Composer`.
The conversation header uses `Icon`, `Avatar`, `Menu`, and `ContextMeter`.
The thread uses `ThreadView` (`thread.tsx`) and `Rich` for message text.
The input area uses `Composer`, including its model and effort `Menu` controls.
The open-question state uses `ServerRequestCard` and `QuestionForm`.
The permission-request state uses `ServerRequestCard`, `RequestSubject`, `CodeBox`, and `PermissionAnswers` (`thread.tsx`).
The conversation state includes the local tool disclosure, whose expanded output uses `ToolOutput` (`tool-output.tsx`).
The fixture's typed Read tool uses its text output rather than the raw-tool fallback `ToolBody`.
The loading, empty, and machine-offline states retain the header and composer while changing the thread status.
This main-view thread receives a project and uses page layout, so its waiting cards come from its own pinned requests rather than the whole-project collection used by a shell column.
The empty fixture shows No messages without a waiting-card dock in this main view.

| State | Page file |
| --- | --- |
| conversation | project-lead-chat.html |
| open-question | project-lead-chat-open-question.html |
| permission-request | project-lead-chat-permission-request.html |
| loading | project-lead-chat-loading.html |
| empty | project-lead-chat-empty.html |
| machine-offline | project-lead-chat-machine-offline.html |

The common project navigation links below remain available from this screen.

The All teams link in the lead conversation opens `/p/console/team`, represented by `project-teams.html`.

## project-message-board: Message board

The product source is `screens/messages.tsx`, through `MessagesTab`.
The audit follows `MessagesTab`, `ChannelList`, `Post`, `Face`, `PostComposer`, and `ThreadPane`.
The view uses `Icon`, `Menu`, and `ListResizer` on desktop.
The post faces use `Avatar` for agents and `OwnerAvatar` for the owner reply.
The post body uses `Rich`.
The composer’s closed task selector is a `Menu` button showing No task in these saved states.
Its `WorkLabel` task choices render only after that menu is opened and are not included in the saved-state component list.
The thread state uses the local `ThreadPane` reply composite.
The no-posts and no-match branches use `Empty`.

| State | Page file |
| --- | --- |
| channel | project-message-board.html |
| thread | project-message-board-thread.html |
| open-posts | project-message-board-open-posts.html |
| no-posts | project-message-board-no-posts.html |
| no-match | project-message-board-no-match.html |
| loading | project-message-board-loading.html |

The message board navigation control opens `/p/console/message-board`, saved as `project-message-board.html`, with its initial route at `/p/console/message-board/ch-console-leads`.

The common project navigation links below remain available from this screen.

## project-questions: Questions

The product source is `screens/questions.tsx`, through `QuestionsTab`.
The audit follows `QuestionsTab`, `QuestionDoc`, `Points`, `RequestSubject`, and `PermissionAnswers`.
The list uses `Icon`, `Avatar`, and `WorkLabel`.
The desktop layout uses `Back` and `ListResizer`.
The phone detail has a native Questions back link.
The empty state uses `Empty`.
The open question uses `QuestionForm`.
The open, answered, and cancelled question details use `Cited` for their background and impact text.
The permission-request state uses `RequestSubject`, `CodeBox` for the command and folder, and `PermissionAnswers` for Allow and Deny.
The permission fixture has no rule options, so `PermissionAnswers` does not render its optional `Menu` arrows.
The common shell `Menu` remains available, but it is not a permission control in this saved state.

| State | Page file |
| --- | --- |
| open | project-questions.html |
| permission-request | project-questions-permission-request.html |
| answered | project-questions-answered.html |
| cancelled | project-questions-cancelled.html |
| empty | project-questions-empty.html |

The questions navigation control opens `/p/console/questions`, saved as `project-questions.html`.

The common project navigation links below remain available from this screen.


The question row opens its detail, and Discuss opens the lead conversation represented by `project-lead-chat.html`.

## shared-chats: Project chats

The product source is `screens/scoped-chat.tsx`, through `ChatsPage`.
The audit follows `ChatsPage`, `ProjectTeams`, `ChatConversation`, `ChatHeader`, and `NewChat`.
The list state shows the lead `RealAgentThread`, including `Avatar`, `Icon`, `Menu`, `ContextMeter`, `ThreadView`, `Rich`, and `Composer`.
The conversation state uses `ChatConversation` and `ChatHeader` (`screens/chat-controls.tsx`) around its `RealAgentThread`.
The new-chat state uses `NewChat` with a native textarea and a send button with `Icon`.
The empty, loading, and error chat-list states still retain the lead conversation because no separate chat is selected.
The list, empty, loading, and error states also show `WaitingDock`, `ServerRequestCard`, and `QuestionForm` in that lead thread for the two waiting questions.
Those cards use `Avatar` and `Rich`.
The separate conversation and new-chat states do not show that lead waiting dock in the main view.
The project chat list uses `ProjectTeams`, while the repository-only `RepositoryReadUp` is not part of these saved states.

| State | Page file |
| --- | --- |
| list | shared-chats.html |
| conversation | shared-chats-conversation.html |
| new-chat | shared-chats-new-chat.html |
| empty | shared-chats-empty.html |
| loading | shared-chats-loading.html |
| error | shared-chats-error.html |

The chats navigation control opens `/p/console/chats`, saved as `shared-chats.html`.

The common project navigation links below remain available from this screen.

## project-center: Project command center

The product source is `screens/center.tsx`, through `ProjectCenter`.
The audit follows `ProjectCenter`, `RepoWidgetGrid`, and the project branches of `RealRepoCenter`.
The widgets use `Icon`, `Avatar`, `AssignmentLabel`, `WorkLabel`, and `ProjectAcceptance` (`screens/acceptance.tsx`).
The widget toolbar uses `Menu` through `WidgetMenu`.
The local `RealNeeds`, `WorkersBody`, `SprintsBody`, `ChecksBody`, and `WaitingMerge` composites supply the visible request, workforce, progress, and merge panels.
Repository-only widgets are excluded from this list.

| State | Page file |
| --- | --- |
| active | project-center.html |
| waiting | project-center-waiting.html |
| no-widgets | project-center-no-widgets.html |
| merge-waiting | project-center-merge-waiting.html |
| loading | project-center-loading.html |

The center navigation control opens `/p/console/center`, saved as `project-center.html`.

The common project navigation links below remain available from this screen.

## project-end-result: End result

The product source is `screens/mission.tsx`, through `EndResultView`.
The audit follows `EndResultView`, `ServerEndResult`, `ResultRevision`, `ServerStatement`, and `ServerResultTeams`.
The view uses `Icon`, `GoalText`, and `RequirementText` (`screens/requirement-text.tsx`).
The team list uses `Avatar` through `ServerResultTeams` whenever a loaded state has a team to show, including both agreed and proposal.
The list is outside the statement and approval conditions, so adding a proposal does not hide the team portraits.
The proposal state uses the local `Proposal` decision composite.
It adds a statement rather than replacing one, so it does not render `WordingDiff`.
The requirement statements use the local `ServerStatement` composite.

| State | Page file |
| --- | --- |
| draft | project-end-result.html |
| agreed | project-end-result-agreed.html |
| proposal | project-end-result-proposal.html |
| loading | project-end-result-loading.html |
| empty | project-end-result-empty.html |

The end result navigation control opens `/p/console/end-result`, saved as `project-end-result-agreed.html`.

The common project navigation links below remain available from this screen.


Open the board opens `project-board.html`, and the linked Thread view sprint opens `project-sprint-requests.html`.

## project-status: Status overview

The product source is `screens/workflow.tsx`, through `ServerOverview`.
The audit follows `ServerStatusNav`, `RunView`, `ServerOverview`, `Agents`, and `GateList`.
The view uses `Icon`, `Avatar`, and `Menu` for the sprint move controls.
The phase row is the native `wf-strip` list in `ServerOverview`, rather than `WorkflowStepper`.
The local `ServerChecks`, `Agents`, `OutputLine`, and `GateList` composites supply the overview details.

| State | Page file |
| --- | --- |
| overview | project-status.html |
| loading | project-status-loading.html |

The status navigation control opens `/p/console/status`, saved as `project-status.html`.

The common project navigation links below remain available from this screen.


Reviews opens `project-review.html`, End result opens `project-end-result-agreed.html`, and Message board opens `project-message-board.html`.

## project-review: Review rounds

The product source is `screens/workflow.tsx`, through `ServerReviews`.
The audit follows `ServerStatusNav`, `ServerReviews`, `TaskReviewTable`, `ServerApprovalCard`, and `ServerStuckCard`.
The rounds state uses `WorkLabel` for task references and `Icon` for its controls.
Sprint references are native links.
The stuck state uses the local `StuckChoice` decision controls.
The empty and loading states use the native status text in `ServerReviews`.
An agent's name in these review rows is text, not an `Avatar` component.

| State | Page file |
| --- | --- |
| rounds | project-review.html |
| stuck | project-review-stuck.html |
| empty | project-review-empty.html |
| loading | project-review-loading.html |

The review navigation control opens `/p/console/status/review`, saved as `project-review.html`.

The common project navigation links below remain available from this screen.


Overview returns to `project-status.html`, and End result opens `project-end-result-agreed.html`.

## project-finished: Finished project

The product source is `screens/workflow.tsx`, through `ServerFinished`.
The audit follows `ServerStatusNav` and `ServerFinished`.
The view uses `Icon`, `WorkLabel`, and the local `StepIcon` composite.
The merged and unresolved states differ in their delivery and open-item facts.

| State | Page file |
| --- | --- |
| merged | project-finished.html |
| unresolved | project-finished-unresolved.html |

The common project navigation links below remain available from this screen.


Runs opens Actions, and Rounds opens the project review view for Phone companion.

## project-import-discover: Import discover

The product source is `screens/import-center/discover.tsx`, through `DiscoverStep`.
The audit follows `ImportCenter`, `DiscoverStep`, `DiscoveryPart`, and `DiscoveryMap`.
The view uses `Icon`, the local `ProgressBar`, and `DiscoveryPart` for the scan facts.
The map is `DiscoveryMap` (`screens/import-center/discover-map.tsx`), which renders `BoardView` from `screens/architecture/board/view.tsx`.
Every saved Discover state shows `ReviewDeliverables` (`screens/import-center/review-deliverables.tsx`) in its footer.
The button remains disabled until its readiness condition holds.
The stopped and incomplete branches retain their native Resume and decision controls.

| State | Page file |
| --- | --- |
| running | project-import-discover.html |
| part-needs-decision | project-import-discover-part-needs-decision.html |
| incomplete | project-import-discover-incomplete.html |
| done | project-import-discover-done.html |
| lead-stopped | project-import-discover-lead-stopped.html |

The common import navigation links below remain available from this screen.


Choose products opens `project-import-products.html`.

## project-import-products: Import products

The product source is `screens/import-center/products.tsx`, through `ProductsStep`.
The audit follows `ProductsStep`, `ProductQuestion`, `ProductCard`, and `ClosedChecklist`.
The choose state uses `Icon` and the local `ProductCard` checklist.
The map area uses `ProductsMap` (`screens/import-center/products-map.tsx`) when its graph is ready.
The closed state uses the native message and button in `ClosedChecklist` rather than a question form.

| State | Page file |
| --- | --- |
| choose | project-import-products.html |
| closed | project-import-products-closed.html |

The common import navigation links below remain available from this screen.


Continue with 2 products opens `project-import-extras.html`.

## project-import-extras: Import extras

The product source is `screens/import-center/extras.tsx`, through `ExtrasStep`.
The audit follows `ImportCenter`, `ExtrasStep`, `ExtrasGrid`, `CellPanel`, and `Summary`.
The view uses `Icon`, the local `BasicImport` composite, and `ExtrasGrid` (`screens/import-center/extras-grid.tsx`).
The choose, cell-panel, settled, and preview-refused states use `CellPanel` and `Summary` (`screens/import-center/extras-parts.tsx`).
The summary includes `WorkflowStepper` (`screens/workflows/stepper.tsx`).
The suite details use `Suite` and `Commands` in `extras-parts.tsx` when the selected extra has test suites.
The preview-refused state also uses `PreviewDecision` (`screens/import-center/preview-decision.tsx`) in the import shell.
The reading and failed states replace the unavailable grid with native status text.

| State | Page file |
| --- | --- |
| choose | project-import-extras.html |
| cell-panel | project-import-extras-cell-panel.html |
| reading | project-import-extras-reading.html |
| failed | project-import-extras-failed.html |
| settled | project-import-extras-settled.html |
| preview-refused | project-import-extras-preview-refused.html |

The common import navigation links below remain available from this screen.


Import progress in settled opens `project-import-progress.html`.

## project-import-progress: Import progress

The product source is `screens/import-center/progress.tsx`, through `ProgressStep`.
The audit follows `ImportCenter`, `ProgressStep`, `OverallCard`, `Group`, `InterfaceItem`, and `Item`.
The progress view uses `Icon` and `ReviewDeliverables` (`screens/import-center/review-deliverables.tsx`).
The counted work uses the local `OverallCard`, `InterfaceItem`, `StepTable`, and `Measure` composites.
The waiting-owner state shows the lead `RealAgentThread` with `ThreadView`, `WaitingDock`, `ServerRequestCard`, `QuestionForm`, `Avatar`, `Menu`, `ContextMeter`, `Rich`, and `Composer` when its conversation is open.
The end-dialog state uses `Dialog` from the import end confirmation.
The preview-failure state uses `PreviewFailures` (`screens/import-center/preview-failures.tsx`) in the import shell.

| State | Page file |
| --- | --- |
| running | project-import-progress.html |
| waiting-owner | project-import-progress-waiting-owner.html |
| ending | project-import-progress-ending.html |
| end-dialog | project-import-progress-end-dialog.html |
| complete | project-import-progress-complete.html |
| partial | project-import-progress-partial.html |
| needs-refresh | project-import-progress-needs-refresh.html |
| preview-failure | project-import-progress-preview-failure.html |
| loading | project-import-progress-loading.html |
| empty | project-import-progress-empty.html |

The common import navigation links below remain available from this screen.


The main Import progress view renders a Review deliverables button inside `.ic-review`.
The lead conversation also renders a Review deliverables button inside `.chat-ready .ic-review`, through `screens/chat.tsx`.
On `project-import-progress.html`, both buttons match the Progress entry in `host/links.ts`, whose selector requires the fourth import step and `.ic-review > button` anywhere in the document.
A plain enabled click on either button opens `project-deliverables-approved.html` at `/p/importlgtm/deliverables`.
The same entry lists all ten Progress sample pages.
It has no separate entry for the lead conversation on other sample pages, where the product handler keeps its behavior.
The Discover and Products controls open `project-import-discover-done.html` and `project-import-products.html`.
The Extras control opens `project-import-extras-settled.html`.

## project-deliverables: Import deliverables

The product source is `screens/mission.tsx`, through `EndResultView`.
The audit follows `EndResultView`, `ResultRevision`, `ServerStatement`, and the import retry branch.
The view uses `Icon`, `GoalText`, and `RequirementText` (`screens/requirement-text.tsx`).
The approved and retry-decision states use `ProjectAcceptance` (`screens/acceptance.tsx`).
The retry-decision state uses the local retry request and decision controls.
The requirement statement body is the local `ServerStatement` composite.

| State | Page file |
| --- | --- |
| waiting-approval | project-deliverables.html |
| approved | project-deliverables-approved.html |
| retry-decision | project-deliverables-retry-decision.html |

The deliverables navigation control opens `/p/importlgtm/deliverables`, saved as `project-deliverables.html`.

The common import navigation links below remain available from this screen.


Open the board opens the import project board.
The Import center tab returns to the current import step.

## repo-center: Repository command center

The product source is `screens/center.tsx`, through `RepoCenter`.
The audit follows `RepoCenter`, `RepoWidgetGrid`, and the repository branches of `RealRepoCenter`.
The widgets use `Icon`, `Avatar`, `AssignmentLabel`, `WorkLabel`, and `MainBranch` (`screens/main-branch.tsx`).
The widget toolbar uses `Menu` through `WidgetMenu`.
The repository view includes `PullRequests` (`screens/pull-requests.tsx`) and `Recommendations` (`screens/recommendations.tsx`).
The pull-request-dialog state uses `Dialog` for the review form and `StudioSetup` (`screens/global-chat.tsx`) for its new review conversation form.
The start-import state uses `StartImportGate` and its `RealPanel` (`screens/start-import.tsx`).
The finish-setup branch of `StartImportGate` shows a native finish note and a repository setup link above the widgets, without `RealPanel`.
The start-import form includes `ImportLeadField` (`screens/import-lead.tsx`) and staged `StudioTriggers` (`screens/studio-triggers.tsx`).
The local `RealProjects`, `RealNeeds`, `WorkersBody`, `RepositoryHealth`, `BaseActivity`, and `Checkouts` composites supply the repository panels.

| State | Page file |
| --- | --- |
| widgets | repo-center.html |
| finish-setup | repo-center-finish-setup.html |
| importing | repo-center-importing.html |
| no-agent | repo-center-no-agent.html |
| no-widgets | repo-center-no-widgets.html |
| pull-request-dialog | repo-center-pull-request-dialog.html |
| reading | repo-center-reading.html |
| scan-failed | repo-center-scan-failed.html |
| start-import | repo-center-start-import.html |

The center navigation control opens `/r/lgtm/center`, saved as `repo-center.html`, with its initial route at `/r/lgtm`.

The common repository navigation links below remain available from this screen.


The Board, Tests, Actions, and Settings tabs open the repository views.
Open the import in importing opens the import center, with the corrected project name.

## repo-board: Repository board

The product source is `screens/project.tsx`, through `RepoBoard`.
The audit follows `RepoBoard`, `BoardView`, `SprintCard`, `TableView`, and `RoadmapView`.
The main view uses `Icon` and `Menu` for the project filter.
The cards use `AcceptanceLink` and the local `Priority` and `ServerCardFoot` composites.
The table state uses `WorkLabel` and `AcceptanceLink`.
The roadmap state uses `AcceptanceLink`.
The empty board retains its lanes and does not use `Empty`.
The cards do not render `Avatar`.

| State | Page file |
| --- | --- |
| board | repo-board.html |
| empty | repo-board-empty.html |
| table | repo-board-table.html |
| roadmap | repo-board-roadmap.html |

The board navigation control opens `/r/lgtm/board`, saved as `repo-board.html`.

The common repository navigation links below remain available from this screen.

## repo-tests: Repository tests

The product source is `screens/tests.tsx`, through `RepoTests`.
The audit follows `RepoTests`, `RunsView`, `RunDetail`, `LegDetail`, `Results`, `SuiteBudget`, and `SuiteTrend`.
The view uses `Icon` and the local run, result, budget, and trend composites.
The runs and run-detail states render `RunDetail` and its `LegDetail` facts.
The run-detail state includes the failed result output through `Results`.
The proposals-budgets state shows the native definition proposal in `RepoTests` and the `SuiteBudget` form.
Its fixture sets no proposedSuiteBudgetSeconds, so it does not render `ProposedBudget`.
The empty and reading states use native messages rather than `Empty`.

| State | Page file |
| --- | --- |
| runs | repo-tests.html |
| empty | repo-tests-empty.html |
| proposals-budgets | repo-tests-proposals-budgets.html |
| reading | repo-tests-reading.html |
| run-detail | repo-tests-run-detail.html |

The tests navigation control opens `/r/lgtm/tests`, saved as `repo-tests.html`.

The common repository navigation links below remain available from this screen.

## repo-settings-models: Repository model settings

The product source is `screens/model-defaults.tsx`, through `ModelsPage`.
The audit follows `ModelsPage` and its initial unselected matrix branch.
The saved state uses `ModelsMatrix` (`screens/models/matrix.tsx`) and `HarnessTag` (`screens/models/model-menu.tsx`).
The matrix uses native table cells and buttons.
The selection panel, context dialog, and model menu are not in this saved state.

| State | Page file |
| --- | --- |
| models | repo-settings-models.html |

The settings models navigation control opens `/r/lgtm/settings/models`, saved as `repo-settings-models.html`.

The common repository navigation links below remain available from this screen.

## repo-settings-agent-files: Repository agent files

The product source is `agent-files.tsx`, through `AgentFilesPage`.
The audit follows `AgentFilesPage`, `TextPart`, `DocumentPart`, `SkillsPart`, and `RepositoryFilePart`.
The view uses `Icon` in its header and skills controls.
The main composites are `TextPart`, `DocumentPart`, `SkillsPart`, and `RepositoryFilePart` in `agent-files.tsx`.
The Skills chat launcher is `SkillsChat` (`skills-chat.tsx`), with its chat panel closed in these saved states.
The empty fixture still supplies a level, so it renders the empty editors rather than the missing-level `Empty` branch.
History and skill editor dialogs are not part of these two saved states.

| State | Page file |
| --- | --- |
| agent-files | repo-settings-agent-files.html |
| empty | repo-settings-agent-files-empty.html |

The settings agent files navigation control opens `/r/lgtm/settings/agent-files`, saved as `repo-settings-agent-files.html`.

The common repository navigation links below remain available from this screen.

## repo-setup: Repository setup

The product source is `screens/repository-import.tsx`, through `RepositorySetupSettings`.
The audit follows `RepositorySetupSettings`, `ImportPanel`, and the repository settings wrapper in `screens/repo.tsx`.
The saved-scan state uses `StudioTriggers` (`screens/studio-triggers.tsx`).
The repository wrapper supplies the Remove repository control and its `Icon`.
The remove-dialog state uses `Dialog`.
The error and reading states render native status text instead of the scan form.

| State | Page file |
| --- | --- |
| saved-scan | repo-setup.html |
| error | repo-setup-error.html |
| reading | repo-setup-reading.html |
| remove-dialog | repo-setup-remove-dialog.html |

The setup navigation control opens `/r/lgtm/settings/import`, saved as `repo-setup.html`.

The common repository navigation links below remain available from this screen.

## shared-actions: Actions

The product source is `screens/workflow.tsx`, through `ActionsTab`.
The audit follows `ActionsTab`, `ServerRuns`, `ServerRunDetail`, `WorkflowFile`, and `DispatchDialog`.
The action view uses `Icon`, `Back`, and `Menu` for its list, return control, and Run action choices.
The local `ServerRunDetail`, `StepIcon`, and `StepLog` composites supply the jobs, steps, and log output.
The approval state uses `CodeEditor` (`editor.tsx`) inside `WorkflowFile`.
The run-dialog, triggers-dialog, and withdraw-dialog states use `Dialog`.
The triggers-dialog state uses `StudioTriggers` (`screens/studio-triggers.tsx`).
The test-run subview is not selected in these saved states.

| State | Page file |
| --- | --- |
| runs | shared-actions.html |
| approval | shared-actions-approval.html |
| empty | shared-actions-empty.html |
| error | shared-actions-error.html |
| log | shared-actions-log.html |
| run-dialog | shared-actions-run-dialog.html |
| run-failed | shared-actions-run-failed.html |
| triggers-dialog | shared-actions-triggers-dialog.html |
| withdraw-dialog | shared-actions-withdraw-dialog.html |

The actions navigation control opens `/p/console/actions`, saved as `shared-actions.html`.

The common project navigation links below remain available from this screen.


The workflow path opens Files with `.github/workflows/check.yml`.
The repository Studio triggers control opens `shared-actions-triggers-dialog.html`.

## project-settings-general: Project settings: general

The product source is `screens/service.tsx`, through `ServerProjectGeneral`.
The audit follows `ServerProjectGeneral`, `ProjectSettingRow`, `ServerRunsOn`, `ServerReadOnlyFolders`, and `ProjectCode`.
The view uses `Icon`, `SettingHelp`, and the local `Section` settings groups.
The General wrapper in `app.tsx` supplies `ProjectCode` from `dialogs.tsx`.
The delete-dialog and code-dialog states use `Dialog`.
The code-dialog uses the same `ProjectCode` facts and merge-target form.

| State | Page file |
| --- | --- |
| default | project-settings-general.html |
| delete-dialog | project-settings-general-delete-dialog.html |
| code-dialog | project-settings-general-code-dialog.html |

The settings general navigation control opens `/p/console/settings`, saved as `project-settings-general.html`.

The default and delete-dialog states retain the common project navigation.
The code-dialog state is drawn over All projects at `/projects`, rather than over the project settings page.

## project-settings-agents: Project settings: agents

The product source is `screens/service.tsx`, through `RealProjectSettings`.
The audit follows `RealProjectSettings`, `ProjectSettingRow`, `ServerLeadGrants`, `ProjectStandingRules`, and the settings team table.
The view uses `Icon`, `SettingHelp`, `Switch`, and the local `Section` composite.
The lead model and permission controls are native selects in `screens/service.tsx`.
The settings team table is the local `ServerTeams` in `screens/service.tsx`, not the project team-list screen.

| State | Page file |
| --- | --- |
| default | project-settings-agents.html |

The settings agents navigation control opens `/p/console/settings/agents`, saved as `project-settings-agents.html`.

The common project navigation links below remain available from this screen.

## project-settings-models: Project settings: models

The product source is `screens/model-defaults.tsx`, through `ModelsPage`.
The audit follows `ModelsPage` and its initial unselected matrix branch.
The saved state uses `ModelsMatrix` (`screens/models/matrix.tsx`) and `HarnessTag` (`screens/models/model-menu.tsx`).
The selection panel, context dialog, and model menu are not in this saved state.

| State | Page file |
| --- | --- |
| default | project-settings-models.html |

The settings models navigation control opens `/p/console/settings/models`, saved as `project-settings-models.html`.

The common project navigation links below remain available from this screen.

## project-settings-workflow: Project settings: workflow

The product source is `screens/workflow.tsx`, through `WorkflowSettings`.
The audit follows `WorkflowSettings`, `ServerWorkflowSettings`, and `ServerTestSettings`.
The view uses `Icon` and `SettingHelp` from the common controls.
The settings groups use `Section` and `Switch` from `screens/service.tsx`.
The review round and stuck-point counters use `WorkflowStepper` (`screens/workflows/stepper.tsx`).
The workflow name Build loop uses the native select in `ProjectWorkflow`.
The test workflow choices are native selects in `ServerTestSettings`.

| State | Page file |
| --- | --- |
| default | project-settings-workflow.html |

The settings workflow navigation control opens `/p/console/settings/workflow`, saved as `project-settings-workflow.html`.

The common project navigation links below remain available from this screen.

## project-settings-previews: Project settings: previews

The product source is `screens/browser.tsx`, through `PreviewSettings`.
The audit follows `PreviewSettings`, `PreviewSettingsView`, and `PreviewRow`.
The view uses `Section` (`screens/service.tsx`) and the local `PreviewRow` form.
Both default and empty states use `Icon` in the Add preview button.
The default state also uses `Icon` for the existing preview’s remove control.
The empty state still shows the native Add preview form.

| State | Page file |
| --- | --- |
| default | project-settings-previews.html |
| empty | project-settings-previews-empty.html |

The settings previews navigation control opens `/p/console/settings/previews`, saved as `project-settings-previews.html`.

The common project navigation links below remain available from this screen.

## project-settings-agent-files: Project settings: agent files

The product source is `agent-files.tsx`, through `AgentFilesPage`.
The audit follows `AgentFilesPage`, `TextPart`, `DocumentPart`, `SkillsPart`, and `RepositoryFilePart`.
The view uses `Icon` in its header and skills controls.
The main composites are `TextPart`, `DocumentPart`, `SkillsPart`, and `RepositoryFilePart` in `agent-files.tsx`.
The Skills chat launcher is `SkillsChat` (`skills-chat.tsx`), with its chat panel closed in these states.
The empty fixture supplies an empty level and still renders the editors.
The global-only secrets and role editors are excluded.

| State | Page file |
| --- | --- |
| default | project-settings-agent-files.html |
| empty | project-settings-agent-files-empty.html |

The settings agent files navigation control opens `/p/console/settings/agent-files`, saved as `project-settings-agent-files.html`.

The common project navigation links below remain available from this screen.

## repo-not-set-up: Repository clone setup

The product source is `screens/service.tsx`, through `RepoSetup`.
The audit follows `RepoSetup` and `RealRepoSetup`.
The form uses `MainBranch` (`screens/main-branch.tsx`) for its branch display and change control.
The setup buttons and machine selector are native controls in `screens/service.tsx`.
The failed and setting-up states use the local clone failure and progress text.
The unknown-repository state uses its native not-found message.

| State | Page file |
| --- | --- |
| form | repo-not-set-up.html |
| failed | repo-not-set-up-failed.html |
| setting-up | repo-not-set-up-setting-up.html |
| unknown-repository | repo-not-set-up-unknown-repository.html |

## The main navigation controls

The project navigation tabs open Command center, Chats, Board, Questions, Status, Agents, Files, Git, Actions, Messages, and Settings.
Team is reached through the team links, and End result is a status sub-tab.
The repository navigation tabs open Command center, Board, Files, Git, Tests, Actions, and Settings.
The repository settings tabs open Models, Agent files, and Import.
The project settings tabs open General, Agents, Models, Workflow, Previews, and Agent files.

| Opening control | Destination | Saved page |
| --- | --- | --- |
| Command center tab | /p/console/center | project-center.html |
| Chats tab | /p/console/chats | shared-chats.html |
| Board tab | /p/console/board | project-board.html |
| Questions tab | /p/console/questions | project-questions.html |
| Status tab | /p/console/status | project-status.html |
| Reviews status tab | /p/console/status/review | project-review.html |
| Agents tab | /p/console/agents | project-agents.html |
| All teams link | /p/console/team | project-teams.html |
| Threads team row | /p/console/team/console-threads | project-team.html |
| Git tab | /p/console/git | shared-git.html |
| First task row on the sprint Tasks tab | /p/console/sprint/sp2/tasks/t18 | project-task.html |
| Deliverables tab | /p/importlgtm/deliverables | project-deliverables.html |
| Repository Board tab | /r/lgtm/board | repo-board.html |
| Repository Tests tab | /r/lgtm/tests | repo-tests.html |
| Models repository settings tab | /r/lgtm/settings/models | repo-settings-models.html |
| Agent files repository settings tab | /r/lgtm/settings/agent-files | repo-settings-agent-files.html |
| Repository setup settings tab | /r/lgtm/settings/import | repo-setup.html |
| Files tab | /p/console/files | shared-files-tree.html |
| End result status tab | /p/console/end-result | project-end-result-agreed.html |
| Actions tab | /p/console/actions | shared-actions.html |
| Settings tab, then General | /p/console/settings | project-settings-general.html |
| Agents project settings tab | /p/console/settings/agents | project-settings-agents.html |
| Models project settings tab | /p/console/settings/models | project-settings-models.html |
| Workflow project settings tab | /p/console/settings/workflow | project-settings-workflow.html |
| Previews project settings tab | /p/console/settings/previews | project-settings-previews.html |
| Agent files project settings tab | /p/console/settings/agent-files | project-settings-agent-files.html |
| Repository Command center tab | /r/lgtm/center | repo-center.html |
| Thread view sprint card | /p/console/sprint/sp2 | project-sprint-requests.html |
| Messages tab or Message board status tab | /p/console/message-board | project-message-board.html |

The sprint row on the board opens `/p/console/sprint/sp2`, which selects Requests.
The Tasks tab opens `/p/console/sprint/sp2/tasks`, and the task row opens `/p/console/sprint/sp2/tasks/t18`.
The team row opens `/p/console/team/console-threads`, and its Builder 1 link opens `/p/console/conversation/threads-b1`.
A question opens its detail, and its conversation link opens the associated lead conversation.
The status tabs open `/p/console/status`, `/p/console/status/review`, and the project result route.
The import step controls open Discover, Products, Extras, and Progress under `/p/importlgtm/center/`.
Continue on Products opens Extras.
The Deliverables tab opens `/p/importlgtm/deliverables`, where Approve agrees to the requirements.
The workflow path on Actions opens Files with `.github/workflows/check.yml` selected.
The Files folder rows open `.github` and `.github/workflows`, where both workflow files are listed.
The first History commit, Start the console workspace, includes both workflow files.
The merge review keeps two commits and five files, with five added lines and four deleted lines.
The project Git view keeps five pending changes.
## The first-round observed links and fixture results

The running preview was checked after commit `fefce5f0e0e6fa9375d8957fcbf4e4907f135360`.
The checks used Studio Chromium with phone screenshots, because desktop screenshots exceeded the image budget.
The screenshot was used after the early text snapshot had settled.

| Starting page | Control | Observed destination or change |
| --- | --- | --- |
| project-center.html | Project tabs | Chats, Board, Questions, Status, Actions, Agents, Files, Git, and Settings open their views. |
| repo-center.html | Repository tabs | Board, Files, Git, Actions, Tests, and Settings open their views. |
| project-board.html | Thread view, Tasks, first task row | The sprint opens Requests, then Tasks opens, then task LS-A01-18 opens. |
| project-teams.html | Threads | The team opens with its agents and tasks. |
| project-team.html | Builder 1 | The agent page opens with five pending changes and five history commits. |
| project-questions.html | Project lead question, Discuss | The question opens, then its lead conversation opens. |
| project-questions.html | First answer, Send answer | The detail changes to ANSWERED and says Beside the page. |
| project-import-progress-waiting-owner.html | Local fixture, Send answer | The waiting question disappears and the lead becomes idle. |
| project-status.html | Reviews, End result, Message board | Each status link opens its own view. |
| project-settings-general.html | Settings tabs | Agents, Models, Workflow, Previews, and Agent files open. |
| repo-settings-models.html | Repository settings tabs | Agent files and Repository setup open. |
| project-import-products.html | Continue with 2 products | Extras opens without a gap. |
| project-deliverables.html | Approve requirements and start import | The requirements become Agreed. |
| shared-actions.html | Workflow path | Files opens check.yml and shows the Check workflow text. |
| project-center.html | Files, .github, workflows | The tree lists check.yml and publish.yml. |
| shared-git-history.html | Start the console workspace | The first commit lists six files, including both workflows. |
| shared-git-merge-review-dialog.html | Saved merge review | The dialog shows two commits, five files, and +5/−4. |
| repo-center-importing.html | Open the import | The repository notice, Projects list, and opened header all name lgtm-studio. |

Both rounds ran `flock src/frontend/mockups/host/build.mjs node src/frontend/mockups/host/build.mjs --team <folder>` for each folder below.

| Folder | Round one exit | Round two exit |
| --- | --- | --- |
| project-code | 0 | 0 |
| project-repo | 0 | 0 |
| project-import | 0 | 0 |
| project-work | 0 | 0 |
| project-talk | 0 | 0 |
| project-status | 0 | 0 |
| project-actions | 0 | 0 |

The Secure Hash Algorithm 256 manifests matched for all 359 generated files.
Those files occupy 4,729,212 bytes.
The build logs end with successful local import and HTML asset reference verification.
The command `node scripts/check-private.mjs` exited zero with no output.
No test suite was run.

The Import step on an unsettled Extras page remains disabled until the choices are approved.
The Import lead button hides the conversation on a phone to reveal the progress cards.
The saved Discover view has a phone layout limitation: its map heading can wrap almost one character per line.
This observation was reported without changing the frozen page assets.

## The correction-round checks

The renderer audit was repeated for all 38 screen entries after review 4.33.
The audit follows the rendering functions and their saved-state branches rather than the imports of a module.
The two boards do not render card avatars.
The Teams table does not render AgentLine or an Empty component.
The permission-request detail renders CodeBox for both the command and the folder.
Its fixture has no standing-rule options, so the optional permission Menu controls are absent.

The clean-master RepositorySetup replies now set `mainCheckout: true`.
The reading, failed, and importing replies do not set that field.
The project-repo and project-actions folders were each rebuilt twice with the assigned flock command.
All four commands exited zero.
The two Secure Hash Algorithm 256 manifests match across 107 files totaling 1,356,328 bytes.
The other five folders were not rebuilt in this correction round.

The running preview showed no clean-main lock notice on repo-setup.html or shared-actions-triggers-dialog.html.
On both pages, clicking Add trigger added an editable event and workflow row, its Remove button, the staged diff, and Commit triggers locally.
The saved remove-dialog page still opened its Remove lgtm-studio confirmation with Cancel and Remove repository.
The lead was told which controls changed for the pending component placements.

The correction preview also checked the Teams table, team detail, board table, task detail, permission request, and message-board thread.
The All teams link on project-lead-chat.html opened the Teams table.
The permission screenshot showed command and folder CodeBoxes and plain Allow and Deny buttons, without menu arrows.
The desktop history screenshot exceeded the image budget, so the ListResizer inventory is source evidence.

| Correction build folder | First exit | Second exit |
| --- | --- | --- |
| project-repo | 0 | 0 |
| project-actions | 0 | 0 |

Each correction build ended with successful local import and HTML asset verification.
The correction private-document check exited zero with no output.
No test suite ran in the correction round.

## The second correction-round checks

Review 4.34 was resolved by changes to this document only.
The five findings were checked against SprintPage, PostComposer, ChatsPage, ThreadView, and ResultRevision.
The side-pane and waiting-card conditions were also checked in the other screen renderers and their common shell.
The existing Files, Git, Questions, and message-board desktop pane entries remain applicable.
The model screen has no selected-work side panel in its initial saved state.
The import waiting-owner entry now explicitly names its WaitingDock and ServerRequestCard.

Managed preview reads used the same team preview as the preceding correction round.
At the desktop viewport, nav.tk-side.tk-list on project-task.html had computed display grid and width 224 pixels.
The sprint goal aside on project-sprint.html had the same computed display and width.
The source shows the WorkLabel rows in the first rail and RequirementText for the goal in the second aside.
Their desktop screenshots exceeded the image budget, so these are computed-style and source observations.
The phone screenshots for shared-chats.html, shared-chats-empty.html, shared-chats-loading.html, and shared-chats-error.html each showed two waiting question forms.
The proposal page listed its Teams section, and its team Avatar had computed display grid with width and height of 20 pixels.
The empty main lead-chat screenshot showed No messages without a waiting-card dock.
That differs from the retained lead column inside the empty Chats-list fixture.
No browser style error was returned for these checks.
No page asset, fixture, or capture record changed in this round.
No rebuild or test suite ran in this round.

## The third correction-round source checks

Review 4.36 required changes only to this document.
The proposal-budget, finish-setup, and no-task descriptions now follow the specific branches in RepoTests, StartImportGate, and AgentPage.
The other corrections distinguish the always-present Discover footer, the retry acceptance panel, the textarea-only NewChat form, and the return-link-only Back control in an open file header.
The sprint and task entries now include RequirementText in the narrow header as well as the wide sprint aside.
The review’s roster finding was checked and not followed because the saved empty-page script automatically selects Threads after the team feed arrives.
The initial Project lead lane is an intermediate state, while the settled Threads-filtered state renders `Empty`.
The preview settings entry includes the Add button Icon in both saved states.
The terminal destination and project Code dialogs name Home and All projects as their respective backgrounds.
The review entry limits WorkLabel to task references and names sprint references as native links.
No fixture, generated asset, capture record, or product file changed in this round.
No rebuild or test suite ran in this round.

Managed preview reads in this round checked proposals-budgets, finish-setup, the worker no-task state, the narrow task goal, New chat, the roster empty state, retry deliverables, and both dialog backgrounds.
The finish note, No task and No tasks messages, textarea-only chat form, Acceptance panel, Home background, and All projects background matched the corrected descriptions.
The early roster observation was superseded by a settled-state check of the automatic Threads filter.
The narrow task goal had computed display block on the phone viewport.
The source checks establish the distinction between a native definition proposal and ProposedBudget, whose optional fixture field is absent.
The preview settings Add button Icon, the task-only review WorkLabels, and the always-rendered Discover footer were read in their rendering functions.

The page scripts used in this round were read to identify automatic state-opening actions.
The roster empty-page script waits for the team feed, opens the team menu, and selects Threads.
A harmless click on `.agents-page:has(.ag-bar button.on[aria-label="Filter by team"]) > .empty` waited for that final state.
The settled screenshot showed Threads and No agents in this team.
The Code and terminal destination scripts open dialogs automatically.
A harmless click on each dialog heading confirmed the settled dialog over All projects and Home, respectively.
A harmless click on the definition proposal’s preformatted text confirmed one loaded proposal and the SuiteBudget form.
The other page scripts set their fixtures before rendering and do not perform a later menu or dialog transition.


## Import step button destinations

The entries in `host/links.ts` name each source page explicitly.
Each selector also requires the current numbered step button with `aria-current=step`.
The following groups abbreviate the source names only in this inventory.

| Group | Source pages, without `.html` |
| --- | --- |
| Discover | project-import-discover, project-import-discover-part-needs-decision, project-import-discover-incomplete, project-import-discover-done, project-import-discover-lead-stopped |
| Products | project-import-products, project-import-products-closed |
| Extras | project-import-extras, project-import-extras-cell-panel, project-import-extras-reading, project-import-extras-failed, project-import-extras-settled, project-import-extras-preview-refused |
| Progress | project-import-progress, project-import-progress-waiting-owner, project-import-progress-ending, project-import-progress-end-dialog, project-import-progress-complete, project-import-progress-partial, project-import-progress-needs-refresh, project-import-progress-preview-failure, project-import-progress-loading, project-import-progress-empty |

| Button | Source pages | Destination page |
| --- | --- | --- |
| Current numbered step | Every page in its own group | No entry, because the product stays on the current step and retains its state |
| Discover, step 1 | Products, Extras and Progress groups | project-import-discover-done |
| Products, step 2 | project-import-discover-done; Extras and Progress groups | project-import-products |
| Extras, step 3 | Progress group | project-import-extras-settled |
| Extras, step 3 | project-import-discover-done | project-import-extras |
| Import, step 4 | project-import-extras-settled, project-import-extras-preview-refused | project-import-progress |
| Choose products | project-import-discover-done | project-import-products |
| Continue with 2 products | project-import-products | project-import-extras |
| Import progress | project-import-extras-settled | project-import-progress |
| Review deliverables | Progress group | project-deliverables-approved |

Discover done is the closest completed discovery sample when returning from a later step.
Products uses the two-product checklist sample, because no answered checklist sample exists.
The closed sample represents a withdrawn question with a Reopen action, so it does not fit a saved selection.
Extras settled retains the saved choices and approved scope when returning from Progress.
The loading and empty Progress samples deliberately omit some work records, and still use the closest completed earlier-step samples.
These links use local destination fixtures rather than carrying the source records forward.

All Discover pages except done disable steps 2 through 4 and have no next-step button.
Discover done has an answered product choice, so it enables Products and Extras, but disables Import.
Both Products pages disable Extras and Import; the closed page has no Continue button.
All Extras pages enable Discover, Products and Extras.
Only settled and preview-refused Extras enable Import.
The other Extras pages disable Import, and their save actions are not navigation links.
Preview-refused Extras requires a new scope answer, so its primary action is not View progress.
Every Progress page enables all four steps.
The end-dialog sample overlays those controls with its confirmation dialog; dismiss the dialog before using a step control.

Review deliverables is disabled on every initial Discover sample.
The initial Products samples do not render it.
The initial Extras samples do not render it: settled shows Import progress, while preview-refused requires another answer.
All initial Progress samples enable it and have approved requirements, so they open the approved Deliverables sample.
If a draft were ready before approval, `project-deliverables` would be the matching Deliverables sample.
No initial sample in these four groups has that draft state or a skipped Products step.
Consequently no Discover-to-Extras shortcut or pre-approval Review entry is added.
A sample changed in place uses the product handler when its current step differs from the entry's step condition.
The Deliverables pages themselves do not show the numbered stepper.
None of these entries intercepts None of these, Retry, Skip, Resume, End import or a question answer.

### Observations for the import step links

The full build command was `flock src/frontend/mockups/host/build.mjs node src/frontend/mockups/host/build.mjs`.
It exited with code 0 after the final host edit.
The last lines of its output verify local imports, HTML asset references, and the shell dependency closure of 20 files.
An earlier full build also passed before the final source audit added Discover done's enabled Extras control.
No packages were installed and no test suites were run.

The desktop observations used the assigned team preview and the routes in `captures/project-keys.json`.
Each navigation click below was followed by a harmless click on destination content to wait for the new document to render.
The destination's computed display value was present, and the successful observations returned no browser errors.

| Source | Control | Observed destination content |
| --- | --- | --- |
| project-import-discover-done | Choose products | The two-product checklist, with Continue with 2 products |
| project-import-discover-done | Products step | The two-product checklist |
| project-import-discover-done | Extras step | The extras grid with the five Now choices |
| project-import-products | Continue with 2 products | The extras grid with Web app and Service |
| project-import-progress | Discover step | The completed discovery map with Selected products, Web app and Service |
| project-import-progress | Products step | The two-product checklist |
| project-import-progress | Extras step | The saved extras sample |
| project-import-extras-settled | Import step | The import progress groups and Review deliverables |
| project-import-extras-settled | Import progress | The import progress groups and Review deliverables |
| project-import-progress | Review deliverables | The approved requirements and sprint references |

For the in-place observation, `project-import-products-closed` reopened its checklist, answered None of these, and then clicked Discover.
All three actions completed without browser errors.
The resulting Discover view had no Selected products annotation, preserving the changed fixture instead of opening the Discover done sample with Web app and Service selected.
This exercises the step guard on that source page's Discover entry after the source has changed from Products to Extras.

On `project-import-discover`, clicking the disabled Import button's surrounding list item completed with no content change and no browser errors.
Clicking the disabled Review deliverables wrapper did the same.
Both observations retained the Discover button's current-step marker.
Studio refuses direct automation clicks on disabled controls, so these observations clicked their surrounding elements at the control location.
An initial Discover destination check used a nonexistent heading selector and was repeated with the actual `.dc-title h2` selector.
The corrected check passed.

A recursive search of capture JSON click fields found 160 nonempty click fields and zero selectors or labels targeting the listed import buttons.
The import capture list itself contains no click fields.
A source comparison confirmed that the existing button entries and all click code are unchanged.
`node scripts/check-private.mjs` and `git diff --check` both exited with code 0.
Only the assigned host list, README, this inventory and the generated site bootstrap changed.
