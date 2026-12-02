# Website feature checklist

This file lists everything a person can do on the website, so that no feature is forgotten during the Go rewrite.
The owner asked for it on 2026-11-27.
A line is ticked when the feature works against the Go server, or when it needs no server at all.

## How this list is kept

- The list was made on 2026-11-27 by reading the source of the website in `src/frontend/src/`. It had 248 lines. Ten lines for the features of sprints 6 to 10 were added on 2026-12-01, so it has 258.
- "When" names the sprint that made a line real. The sprints are in the design [Running an agent](specs/2026-11-27-running-an-agent-design.md), in the order of 2026-11-30.
- A line with two sprints is ticked when its last part is real.
- "After the move" names the part of the work after the move into LGTM Studio that makes the rest of a line real. The ten parts and their order are in the section "The work after the move" of `.plans/epics/go-rewrite/epic.md`.
- "After sprint 10" names a later design that the design for running an agent lists, and that no part after the move holds yet.
- "Not assigned yet" means that no design names the feature. Such a line needs a decision of the owner before it can be planned.
- "Old engine only" means that only the mode of the old TypeScript engine reaches the feature.
- When a sprint passes its checks, its lines are ticked in the commit that closes the sprint.
- When a feature is added to the website, a line is added here.

## Counts on 2026-12-02

Sprints 4 to 10 are built, with the selection registry and Codex beside Claude Code, through commit 7d69b609.
Every line that waited for one of these sprints is now ticked, or names the part after the move that it waits for.
Twenty unticked lines say which of their parts is already real.
On 2026-12-02, seven lines of part 3 were ticked for the website of stage 1 through commit 690f8925 and item s1-web-after.
On 2026-12-02, five lines of part 5 were ticked for tracking, set-up and GitHub accounts, item s1-repo-W3.
On 2026-12-02, eight lines of part 2 were ticked for requests, answers, standing rules and the lead's level, item s1-perm-X1.
A line is counted under the last part after the move that it names.
On 2026-12-01 the owner sorted the 82 lines that no design named: 80 are kept and 2 wait for later. A kept line goes to the part after the move that it builds on, and otherwise to the rest of the website.

| State | Lines |
|---|---:|
| Real today | 52 |
| Works in the browser, needs no server | 24 |
| Sample mode only, by design | 3 |
| Ticked | 79 |
| **Stage 1, retire Herdr** | |
| 1. Full survival of a restart | 0 |
| 2. Permissions | 10 |
| 3. Teams, tasks and the build loop | 36 |
| 4. Usage of each account | 6 |
| 5. Repositories in full | 9 |
| **Stage 2, the product** | |
| 6. The sign-in that the server holds | 12 |
| 7. Cursor and Gemini | 0 |
| 8. Conversation extras | 4 |
| 9. The rest of the website | 87 |
| 10. Guardrail files and harness settings | 5 |
| Later, by the owner's decision of 2026-12-01 | 2 |
| Old engine only | 8 |
| Total | 258 |

Stage 1 holds 61 lines and stage 2 holds 108. The order of the parts is in `.plans/epics/go-rewrite/epic.md`, "The work after the move" (2026-12-01).

## Signing in and connecting to the server

- [x] Connect to a server, see validation and connection errors, and retry the probe.
      Where: Connect to a server. When: real today.
- [x] Use sample data through the in-page server.
      Where: Connect to a server. When: sample mode only, by design.
- [x] Change the remembered server on a build that allows an address choice.
      Where: Sign in to the server. When: works in the browser, needs no server.
- [x] Sign in with the server password and see rejection, expiration, or service availability.
      Where: Sign in to the server. When: real today.
- [x] Show or hide the password and see caps-lock and insecure-connection warnings.
      Where: Sign in to the server. When: works in the browser, needs no server.
- [x] Log out and return to the sign-in screen.
      Where: Navigation. When: real today.
- [x] See the connected server and the connection state as the machine watch runs or retries.
      Where: Navigation, Connection. When: real today.
- [ ] Mark the connection as restored from the connection menu.
      Where: Connection. When: Later, by the owner's decision of 2026-12-01.

## Sidebar and navigation

- [x] Open Home, All projects, Usage, and Settings from the sidebar.
      Where: Navigation. When: works in the browser, needs no server.
- [ ] Open a repository, project, team, or agent from the expandable tree and see its stage, status, or request count.
      Where: Navigation → Repositories. When: sprint 4 for repositories, sprint 5 for projects and leads, sprint 7 for workers. The sprint 4 part is real since 2026-11-28. The sprint 5 part is real since 2026-11-29. The workers of a lead are real since 2026-12-01 (sprint 7, commits 0fad1de1 and 9cba192e). After the move: permissions, for the request counts. Teams with leads of their own wait for a later design, with teams.
- [ ] Limit the tree to projects with requests you can answer.
      Where: Navigation → Repositories. When: After the move: permissions.
- [x] Pin or unpin projects for quick access in the folded sidebar.
      Where: Navigation → Repositories, Pinned projects. When: works in the browser, needs no server.
- [x] Fold, resize, or peek at the sidebar, or open navigation as a drawer on a phone.
      Where: Navigation. When: works in the browser, needs no server.
- [x] Find and open a repository, project, agent, or page by keyboard or search.
      Where: Find project or agent. When: real today, since 2026-11-29.
- [x] Navigate through breadcrumbs and use Skip to content to move keyboard focus.
      Where: Where you are, Skip to content. When: works in the browser, needs no server.
- [x] Open recent destinations through the browser’s back and forward controls, including older addresses that redirect.
      Where: Project views, Home, Harnesses. When: works in the browser, needs no server.
- [ ] See the oldest answerable requests and jump to one from the bell.
      Where: Open requests. When: After the move: permissions.
- [x] See on the bell the agents that a client restart ended in the last 24 hours, open their project’s lead, and see the entry leave once they are resumed.
      Where: Open requests (the bell). When: sprint 9, real since 2026-12-01 (commit d3870dca).
- [x] Hide, show, or resize the right-hand list in supported views.
      Where: Questions, Message board, Files, Git. When: works in the browser, needs no server.
- [x] Recover from an unknown page or a missing project, repository, team, sprint, task, or agent by following its return link.
      Where: This page does not exist, other missing-item views. When: works in the browser, needs no server.

## Machines

- [x] See registered machines, their role, online count, connection state, address, and last contact.
      Where: Settings → Machines. When: real today.
- [x] See central processing unit load, memory use, hardware, workspace, and client version.
      Where: Settings → Machines → This machine. When: real today.
- [x] See scanned harness availability and versions.
      Where: Settings → Machines → Harnesses. When: real today.
- [ ] See how many sample accounts are signed in on a machine.
      Where: Settings → Machines → Harnesses. When: After the move: the sign-in that the server holds. Since sprint 8 (commit 9cba192e), the machine's details name each harness with its version and whether it is signed in.
- [ ] See sample repository checkouts, project worktrees, and running agents for a machine.
      Where: Settings → Machines → Repositories, Worktrees and agents. When: sprint 4 for folders, sprint 5 for running agents. The sprint 4 part is real since 2026-11-28. The sprint 5 part is real since 2026-11-29. After the move: repositories in full, for clones and worktrees. The worktrees of workers from sprint 9 are not shown on this page.
- [x] See how many sample agents run on a machine and whether it is at capacity.
      Where: Settings → Machines. When: real today, since 2026-11-29.
- [ ] Change the displayed machine’s agent limit.
      Where: Settings → Machines → This machine. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [x] Pair a machine using an expiring one-use code and confirm its identity and display name.
      Where: Add a machine. When: real today.
- [x] Cancel pairing and revoke its unused code.
      Where: Add a machine. When: real today.
- [x] Approve a machine that the installer joined under a name, or remove it while it waits.
      Where: Settings → Machines → Waiting for approval. When: sprint 10, real since 2026-12-01 (commit e7a05624).
- [x] Rename a registered machine.
      Where: Settings → Machines → Rename. When: real today.
- [x] Request another harness scan.
      Where: Settings → Machines → Scan harnesses again. When: real today.
- [x] Request a reconnect for an offline machine and see any refusal.
      Where: Settings → Machines → Try to reconnect. When: real today.
- [x] See a harness scan or a restart that did not finish because the machine's history was restored, and ask for it again.
      Where: Open requests (the bell). When: real today, since 2026-11-28.
- [x] Remove a worker machine after reviewing the affected projects, agents, and accounts.
      Where: Remove machine. When: real today.

## Harnesses, subscriptions, and usage

- [ ] See supported harnesses, installation status, version, executable path, and available models.
      Where: Settings → Harnesses → Program. When: sprint 8 for the harnesses of each machine with their sign-in, version, adapter, models and efforts, real since 2026-12-01 (commit 9cba192e). The executable path is not shown. After the move: guardrail files and harness settings, for the executable path.
- [ ] Check the harness inventory again or add a supported harness with its installation instructions.
      Where: Settings → Harnesses, Add harness. When: After the move: guardrail files and harness settings, kept by the owner's decision of 2026-12-01.
- [ ] Set the starting harness, model, and effort for new project leads.
      Where: Settings → Harnesses → Defaults for new project leads. When: After the move: guardrail files and harness settings.
- [ ] Set the run mode and default model and effort for a harness.
      Where: Settings → Harnesses → Defaults for this harness. When: After the move: guardrail files and harness settings.
- [ ] Add an account with a name and login folder and see installation and sign-in instructions.
      Where: Add account. When: After the move: the sign-in that the server holds.
- [ ] Open the account sign-in terminal, see its output, and send input.
      Where: Add account, Sign in. When: After the move: the sign-in that the server holds.
- [ ] Sign an account in or out, or check whether it is still signed in.
      Where: Settings → Harnesses → Accounts, Sign in. When: After the move: the sign-in that the server holds. Since sprint 8 (commit 9cba192e), the Harnesses page shows whether each harness is signed in on each machine, and a scan checks it again.
- [ ] Enable or disable an account for starting agents.
      Where: Settings → Harnesses → Accounts. When: After the move: the sign-in that the server holds.
- [ ] Choose the account preferred for new agents on its machine.
      Where: Settings → Harnesses → Accounts. When: After the move: the sign-in that the server holds.
- [ ] Choose an account’s model for new agents.
      Where: Settings → Harnesses → Accounts. When: After the move: the sign-in that the server holds.
- [ ] Rename or remove an account after seeing its affected agents.
      Where: Settings → Harnesses → Accounts. When: After the move: the sign-in that the server holds.
- [ ] Clear an account’s reported usage restriction.
      Where: Settings → Harnesses → Accounts. When: old engine only, no place in the rewrite yet.
- [ ] See account identity, machine, sign-in state, limits, and agents using the account.
      Where: Settings → Harnesses → Accounts. When: After the move: the sign-in that the server holds. Since sprint 8 (commit 9cba192e), the sign-in state of each harness on each machine is real.
- [ ] See usage totals and estimated application programming interface prices by time period.
      Where: Usage. When: After the move: usage of each account. Placed by the order of 2026-12-01.
- [ ] See account usage shares and limit reset times.
      Where: Usage → Accounts. When: After the move: usage of each account. Placed by the order of 2026-12-01.
- [ ] Drill into usage by project, stage, account, or agent.
      Where: Usage → Breakdown. When: After the move: usage of each account. Placed by the order of 2026-12-01.
- [ ] Inspect a usage finding, its cause, and the breakdown behind it.
      Where: Usage → Findings. When: After the move: usage of each account. Placed by the order of 2026-12-01.
- [ ] Apply a proposed usage guardrail to one repository or all repositories.
      Where: Usage → Findings → Guardrail. When: After the move: usage of each account. Placed by the order of 2026-12-01.
- [ ] Dismiss, list, or reopen handled usage findings.
      Where: Usage → Findings. When: After the move: usage of each account. Placed by the order of 2026-12-01.

## Repositories

- [x] Browse and search repositories from connected GitHub accounts, including public and private entries.
      Where: Add a repository. When: After the move: repositories in full. Real since 2026-12-02 (item s1-repo-W3).
- [x] Track a repository by selecting it or pasting a Hypertext Transfer Protocol Secure (HTTPS) or Secure Shell (SSH) link.
      Where: Add a repository. When: After the move: repositories in full. Real since 2026-12-02 (item s1-repo-W3).
- [x] Add a repository folder on an online machine after seeing what the machine found in it.
      Where: Add repository, Add to a machine. When: sprint 4, real since 2026-11-28.
- [x] Set up a tracked repository on a machine and get a repository agent.
      Where: Repository setup. When: After the move: repositories in full. Placed by the order of 2026-12-01. Real since 2026-12-02 (item s1-repo-W3).
- [x] Stop tracking a repository that has yet to be set up.
      Where: Repository setup. When: After the move: repositories in full. Real since 2026-12-02 (item s1-repo-W3).
- [ ] Talk to the repository agent beside the main checkout’s views.
      Where: Repository agent. When: After the move: repositories in full. Placed by the order of 2026-12-01.
- [ ] See projects, open requests, checkouts, and base-branch activity for a repository.
      Where: Repository → Command center. When: After the move: repositories in full, kept by the owner's decision of 2026-12-01.
- [ ] See the repository plan and start a project from an open goal.
      Where: Repository → Command center → Plan. When: After the move: repositories in full. Placed by the order of 2026-12-01.
- [ ] See repository trends for merged sprints, full runs, and usage by project.
      Where: Repository → Command center. When: After the move: repositories in full, kept by the owner's decision of 2026-12-01.

## Projects and the Define stage

- [ ] Search, filter, and open projects, including projects with open requests and archived projects.
      Where: All projects. When: After the move: repositories in full, kept by the owner's decision of 2026-12-01.
- [ ] See each project’s stage, activity, and open-request status.
      Where: All projects. When: After the move: repositories in full, kept by the owner's decision of 2026-12-01.
- [x] Create a project from a goal on a chosen machine and use an existing checkout or name a new repository.
      Where: New project. When: real today, since 2026-11-29, with an existing folder or a new repository by name.
- [x] Choose Claude Code or Codex as the lead’s harness.
      Where: New project → Project lead. When: sprint 8, real since 2026-12-01 (commits 0a85fca9 and 9cba192e).
- [x] Choose the lead’s permission level, with Automatic review as the default.
      Where: New project → Permission. When: sprint 10, real since 2026-12-01 (commit e7a05624).
- [ ] Choose the lead’s account, model, and effort before starting the project.
      Where: New project → Project lead. When: sprint 5 for model and effort. The sprint 5 part is real since 2026-11-29. After the move: the sign-in that the server holds, for the account.
- [ ] See the project get a name, branch, worktree, and initial reply.
      Where: End result, Project lead. When: sprint 5 for the name and the first reply. The sprint 5 part is real since 2026-11-29. After the move: repositories in full, for a branch and a worktree of the project's own.
- [ ] Discuss the goal and see the lead turn replies into a draft with questions, statements, and next steps.
      Where: End result, Project lead. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] Agree to the draft and continue to design or planning.
      Where: End result. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] See open requests and active agents with links to their work.
      Where: Project → Command center. When: sprint 7 for the active agents. Since 2026-12-01 (sprint 7, commits 0fad1de1 and 9cba192e), the Command center of a real project lists the lead's workers, and each one opens the worker's page. The lead is reached through its column and the sidebar. After the move: permissions, for open requests.
- [x] See phase progress, active sprints, and completed-task throughput.
      Where: Project → Command center. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 690f8925).
- [ ] See checks, usage, and recent commits.
      Where: Project → Command center. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [x] Hide, reorder, resize, and restore the project or repository command-center widgets.
      Where: Command center → Widgets. When: works in the browser, needs no server.

## Conversation with an agent

- [x] Show, hide, or resize the conversation, and switch between it and the selected view on narrow screens.
      Where: Project lead, Repository agent. When: works in the browser, needs no server.
- [x] Switch between the project lead and another team lead, or return from another agent’s conversation.
      Where: Project lead, Agent thread. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (item s1-web-after, on the switch of commit 690f8925).
- [ ] See messages, attributed replies, collapsed activity and tool output, request cards, and work in progress.
      Where: Project lead, Agent thread. When: sprint 5 for messages, replies and tool calls, sprint 6 for tool output. The sprint 5 part is real since 2026-11-29. Since 2026-11-29 a real lead also folds a run of tool calls into one line, and shows day headings, a clock on each message and the working mark. Since 2026-11-30, one component draws the lead's column and Chat, the fold counts errored calls, and every tool call in flight reaches the website, not only eight. Since 2026-12-01 (sprint 6, commits 0a85fca9 and fb78e60c), a tool call shows its kind and a preview, and opening it fetches the whole output. After the move: permissions, for request cards.
- [x] Open oversized tool output and jump to the latest conversation activity.
      Where: Agent thread. When: sprint 6, real since 2026-12-01 (commits 0a85fca9 and fb78e60c). The button "Latest" is real on a real lead's column since 2026-11-29.
- [x] Send a message and receive a reply.
      Where: Project lead, Repository agent, Agent thread. When: real today, since 2026-11-29.
- [x] Send a message while the agent works, so that it joins the running turn.
      Where: Project lead, Agent thread. When: sprint 6, real since 2026-12-01 (commits 0a85fca9 and fb78e60c).
- [x] Scroll to the top of a long conversation to load its older items in pages.
      Where: Project lead, Agent thread. When: sprint 6, real since 2026-12-01 (commits 0a85fca9 and fb78e60c).
- [x] See which harness, model, effort and permission level an agent runs.
      Where: Project lead, Agent thread. When: sprints 7 and 8, real since 2026-12-01 (commit 9cba192e).
- [x] See a worker’s finish or stop as a short notice in the lead’s conversation, and open the worker’s answer.
      Where: Project lead. When: sprint 7, real since 2026-12-01 (commits 0fad1de1 and 9cba192e).
- [x] Keep a text draft while switching conversations or reloading.
      Where: Message composer. When: works in the browser, needs no server.
- [ ] Add or remove task and file references for a message.
      Where: Message composer → Add a task or a file. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] Attach files or images, choose an original or smaller image, and open a sent image.
      Where: Message composer, Agent thread. When: After the move: conversation extras.
- [ ] Change the conversation’s subscription, model, and effort and see context usage.
      Where: Message composer. When: After the move: conversation extras.
- [x] Stop a reply in progress.
      Where: Message composer. When: real today, since 2026-11-29.
- [x] Stop an agent or resume a stopped agent.
      Where: Message composer, Agent actions. When: sprint 5 to stop, real since 2026-11-29, and sprint 6 to resume, real since 2026-12-01 (commits 0a85fca9 and fb78e60c).
- [ ] Read a worker’s conversation and go to its lead when direct replies are disabled.
      Where: Agent thread. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] Open the standalone Chat view and see the agent’s task, configuration, or peers.
      Where: Chat. When: old engine only, no place in the rewrite yet.
- [ ] Compact an agent’s conversation context.
      Where: Chat → Agent actions. When: After the move: conversation extras, for compaction by hand. The old view itself has no place in the rewrite yet.

## Questions and requests

- [ ] Search, filter, and sort requests by type, project, repository, and waiting or answered state.
      Where: Home → Needs attention. When: After the move: permissions, kept by the owner's decision of 2026-12-01.
- [x] See waiting and answered questions and approvals for a project.
      Where: Questions. When: After the move: permissions, kept by the owner's decision of 2026-12-01. Real since 2026-12-02 (commits 8e9755e5, 4b1b4bd3 and 4363cc16), proven by the paired checks of item s1-perm-X1.
- [ ] Accept a recommendation from its request card or open the full question to choose a different answer.
      Where: Needs attention, Agent thread. When: After the move: permissions, kept by the owner's decision of 2026-12-01.
- [ ] See the recommendation, evidence, source, and work a question or approval blocks.
      Where: Questions, Needs attention. When: After the move: permissions, kept by the owner's decision of 2026-12-01.
- [x] Answer a question with suggested choices, your own text, or a supporting note where offered.
      Where: Questions, Waiting, Needs attention. When: After the move: permissions, kept by the owner's decision of 2026-12-01. Real since 2026-12-02 (commits 8e9755e5, 4b1b4bd3 and 4363cc16), proven by the paired checks of item s1-perm-X1.
- [x] Allow or deny an approval once and inspect or copy the command and folder.
      Where: Questions, Waiting, Needs attention. When: After the move: permissions. Real since 2026-12-02 (commits 8e9755e5, 4b1b4bd3 and 4363cc16), proven by the paired checks of item s1-perm-X1.
- [x] Choose an always-allow or always-deny decision for a project approval.
      Where: Questions, Waiting, Needs attention. When: After the move: permissions, kept by the owner's decision of 2026-12-01. Real since 2026-12-02 (commits 8e9755e5, 4b1b4bd3 and 4363cc16), proven by the paired checks of item s1-perm-X1.
- [x] Open the asking agent’s thread to discuss a question or approval.
      Where: Questions, Needs attention. When: After the move: permissions, kept by the owner's decision of 2026-12-01. Real since 2026-12-02 (commits 8e9755e5, 4b1b4bd3 and 4363cc16), proven by the paired checks of item s1-perm-X1.
- [x] See open items in the lead’s Waiting dock and see held or answered items in the transcript.
      Where: Project lead → Waiting. When: After the move: permissions. Real since 2026-12-02 (commits 8e9755e5, 4b1b4bd3 and 4363cc16), proven by the paired checks of item s1-perm-X1.
- [ ] See evidence for a merge request and approve it or send it back with a note.
      Where: Review merge, Needs attention, Git. When: After the move: permissions, kept by the owner's decision of 2026-12-01.
- [ ] See a failed start, run the sign-in flow, or resume once the account is ready.
      Where: Needs attention, Agent thread, Sign in. When: sprint 5 to see the failed start, real since 2026-11-29, and sprint 6 to resume once the harness is ready, real since 2026-12-01 (commits 0a85fca9 and fb78e60c). After the move: the sign-in that the server holds, for the sign-in flow.

## Teams and other agents

- [x] See teams, their branch and lead, and their agents and assignments.
      Where: Team. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 690f8925, with the team leads of item s1-web-after).
- [ ] See an agent’s current work, team, tasks, uncommitted changes, and commits.
      Where: Agent conversation → Working on, Team, Tasks. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [x] See working, waiting, and idle agents and open their conversations from the activity list.
      Where: Status → Overview → Agents. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 690f8925).
- [x] Open Git or the terminal from another agent’s actions menu.
      Where: Agent thread → Agent actions. When: works in the browser, needs no server.
- [x] See the workers that a lead started, under the project in the sidebar and in the Command center, with their role, harness, state, task and branch.
      Where: Navigation → Repositories, Project → Command center → Workers. When: sprint 7, and sprint 9 for the branch, real since 2026-12-01 (commits 0fad1de1, 9cba192e and d3870dca).
- [x] Open a worker’s own page, read its conversation, message it, stop its reply, stop it, and resume it.
      Where: Agent thread. When: sprint 7, real since 2026-12-01 (commits 0fad1de1 and 9cba192e).
- [ ] Compare agents by situation or table and filter by team.
      Where: Agents. When: old engine only, no place in the rewrite yet.
- [ ] Nudge an agent to ask for a status update.
      Where: Agents. When: old engine only, no place in the rewrite yet.
- [ ] Change an agent’s permission or model from the agent roster.
      Where: Agents. When: old engine only, no place in the rewrite yet.

## Tasks and the board

- [ ] See sprints as a board, sortable table, or dependency roadmap.
      Where: Project or repository → Board. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] Filter sprints by text and epic or by repository project.
      Where: Board. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] See sprint priority, phase, team, task progress, and lane requirements.
      Where: Board. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] Reorder sprint cards or move them between lanes when requirements allow.
      Where: Board. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [x] Put the board in focus mode to use the full window.
      Where: Board. When: works in the browser, needs no server.
- [ ] See a sprint’s goal, team, dependencies, linked statements, and evidence.
      Where: Sprint → About this sprint. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] See and act on outstanding requests attached to a sprint.
      Where: Sprint → Requests. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] Move a sprint from its detail page and confirm any override of unmet requirements or team shutdown.
      Where: Sprint. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] Read the sprint plan and jump from a task to its part of the plan.
      Where: Sprint → Plan, Tasks. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] See task status, assignment, and points.
      Where: Sprint → Tasks. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] Add a task to an open sprint.
      Where: Sprint → Tasks. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] Read a task’s work and handoff history and open its changed files or related commits.
      Where: Sprint → Tasks → Task. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.

## End result and statements

- [ ] See the goal, draft or agreement state, numbered statements, exclusions, and next steps.
      Where: End result. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] Inspect a statement’s previous wording, delivery status, evidence, and related questions when available.
      Where: End result → Statements. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] Reply to the lead about a specific statement.
      Where: End result → Statements, Project lead. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] See active teams for the end result and follow their work.
      Where: End result → Teams. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [x] Open the finished-page or pull-request shortcut from the Hand over phase.
      Where: Status → Overview → Hand over. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 690f8925).
- [ ] See the finished-page deliverables, evidence, open items, and pull request.
      Where: Status → Hand over → Finished page. When: old engine only, no place in the rewrite yet.

## Status, Actions, and workflows

- [x] See build-loop phases, timing, and outputs for each phase.
      Where: Status → Overview. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 690f8925).
- [ ] See current checks, workflow gates, and fix sprints with their reasons and progress.
      Where: Status → Overview. When: After the move: teams, tasks and the build loop, and the Actions of part 9 for the checks. The workflow gates and the fix sprints are real since 2026-12-02 (commit 690f8925).
- [x] See a stuck statement and decide whether to keep, change, or drop it.
      Where: Status → Overview, Reviews. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 064a3761). The paired check TestPartThreeCStuck proves it.
- [x] Choose a plan or product review and see its verdict and reviewer scores across rounds.
      Where: Status → Reviews. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 064a3761). The paired checks TestPartThreeCRounds and TestPartThreeCStuck prove it.
- [x] See the findings in a review round, their points and outcomes, and references to statements or evidence.
      Where: Status → Reviews. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 064a3761). The paired check TestPartThreeCStuck proves it.
- [ ] See the failed-full-run indicator and filter or select past runs by action.
      Where: Actions. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Run a check, build, or full test action and see it progress.
      Where: Actions → Run action. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Inspect run outcomes, commit, timing, test counts, jobs, steps, and logs.
      Where: Actions → Run. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Open an action definition in Files.
      Where: Actions → Actions. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Browse workflow definitions, their scope, and their phase and block diagrams.
      Where: Settings → Workflows. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Clone a workflow as a repository or service-wide override.
      Where: Workflows → Clone workflow. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Add, rename, reorder, or remove phases and blocks, and set each block’s role and steps.
      Where: Workflows → Phase, Block. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Add or remove moves and their conditions between workflow blocks.
      Where: Workflows → Moves from this block, Add a move. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Edit a workflow’s settings and see validation errors before saving.
      Where: Workflows → Settings. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Save a workflow version, discard edits, or restore a past version.
      Where: Workflows → History. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Delete a workflow override.
      Where: Workflows. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.

## Design, mockups, and previews

- [ ] See mockup thumbnails, revisions, approval status, and unseen changes.
      Where: Design → Screens. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] See which projects are changing a screen in the repository’s main design.
      Where: Repository → Design → Screens. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Open a mockup, step through screens, and compare phone and desktop views.
      Where: Design → Screens → Screen. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [x] Pan, zoom, or fit a mockup, flow, or design sheet on the canvas.
      Where: Design → Screens, Design file. When: works in the browser, needs no server.
- [ ] Read comments and send feedback on a mockup or the whole design.
      Where: Design → Comments, Request changes. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Approve a screen or approve the whole design and advance to planning.
      Where: Design → Screens. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Open a mockup or the repository design file in OpenPencil.
      Where: Design → Screen, Design file. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Compare previous and revised mockups and mark changes as seen.
      Where: Design → Changes. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] See mockup components, their visual examples, and the screens that use them.
      Where: Design → Components. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Filter mockup fields by schema match and see sample values and usage.
      Where: Design → Data. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Create a repository design file and see its path and last change.
      Where: Design → Design file. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Browse screen flows and inspect frames for different product states.
      Where: Design → Design file → Screens. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Browse component variants and compare design values with the website’s palette, type, space, shape, motion, and icons.
      Where: Design → Design file → Components, Palette. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Choose a preview and see its state, command, branch, machine, port, or error.
      Where: Design → Browser. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Start or stop a product preview.
      Where: Design → Browser. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] View a running preview in a frame, reload it, or open it in a new tab when available.
      Where: Design → Browser. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [x] Switch the preview between Phone, Tablet, and Full sizes.
      Where: Design → Browser. When: works in the browser, needs no server.
- [x] Toggle the element picker.
      Where: Design → Browser → Pick an element. When: works in the browser, needs no server.
- [ ] Refresh or open a recorded design and its editor.
      Where: Design → Refresh the design, Edit design. When: old engine only, no place in the rewrite yet.

## Files

- [ ] Choose a worktree and browse or search its files and folders.
      Where: Project or repository → Files. When: After the move: the rest of the website.
- [ ] See changed, unsaved, read-only, and offline states for files.
      Where: Files. When: After the move: the rest of the website.
- [ ] Open text or images and see file metadata or the binary-file notice.
      Where: Files → Open file. When: After the move: the rest of the website.
- [ ] Edit and save a text file in a writable checkout.
      Where: Files → Open file. When: After the move: the rest of the website.
- [ ] Commit a saved changed file with a commit message.
      Where: Files → Commit. When: After the move: the rest of the website.
- [x] Wrap long lines or copy a file’s path.
      Where: Files → More. When: works in the browser, needs no server.
- [x] Go from a changed file to Git.
      Where: Files → Open in Git. When: works in the browser, needs no server.
- [ ] Request a file download.
      Where: Files → More → Download. When: After the move: the rest of the website.

## Git

- [ ] Choose a checkout and see its branch, machine, owner, and ahead or behind counts.
      Where: Project or repository → Git. When: After the move: the rest of the website.
- [ ] See whether a project branch is merged and how the merge was delivered.
      Where: Git. When: After the move: the rest of the website.
- [ ] See staged and unstaged changes, file status, and line counts.
      Where: Git → Changes. When: After the move: the rest of the website.
- [ ] Read changed lines in unified or split view.
      Where: Git → Changes, History. When: After the move: the rest of the website.
- [ ] Stage or unstage one file or all files.
      Where: Git → Changes. When: After the move: the rest of the website.
- [ ] Discard one file’s unstaged changes or all unstaged changes.
      Where: Git → Changes. When: After the move: the rest of the website.
- [ ] Generate a commit message from staged changes or enter one yourself, then commit.
      Where: Git → Changes. When: After the move: the rest of the website.
- [ ] Inspect commit history, authors, refs, changed files, and diffs.
      Where: Git → History. When: After the move: the rest of the website.
- [x] Copy a commit hash.
      Where: Git → History. When: works in the browser, needs no server.
- [ ] Update a worktree from its base branch.
      Where: Git → Update from base. When: After the move: the rest of the website.
- [ ] Integrate a team branch into its parent and see any blockers.
      Where: Git → Integrate. When: After the move: the rest of the website.
- [ ] See conflicted files and compare your version, the base, their version, and the result.
      Where: Git → Conflicts. When: After the move: the rest of the website.
- [ ] Choose a resolution for a conflict, mark a file resolved, then continue or abort the merge.
      Where: Git → Conflicts. When: After the move: the rest of the website.
- [ ] Prepare a project merge review with test, review, and change evidence.
      Where: Git → Review merge. When: After the move: the rest of the website.
- [ ] Refresh Git data or fetch, pull, and push a worktree.
      Where: Git. When: old engine only, no place in the rewrite yet.

## Terminals

- [ ] Open or close a terminal beside the project or repository, or choose a repository or machine elsewhere.
      Where: Navigation → Terminal, Open a terminal in. When: After the move: the rest of the website. Placed by the order of 2026-12-01.
- [ ] Create, switch, rename, or close terminal sessions in available worktrees.
      Where: Terminal → Terminal sessions. When: After the move: the rest of the website. Placed by the order of 2026-12-01.
- [ ] See the shell prompt, directory, branch, running command, and output.
      Where: Terminal. When: After the move: the rest of the website. Placed by the order of 2026-12-01.
- [ ] Run sample shell, file, Git, harness, and test commands and interrupt a running command.
      Where: Terminal. When: After the move: the rest of the website. Placed by the order of 2026-12-01.
- [ ] Use command history, completion, clipboard input, and phone keys.
      Where: Terminal → Extra keys. When: After the move: the rest of the website. Placed by the order of 2026-12-01.
- [ ] Open and edit a sample file in the simulated terminal editor.
      Where: Terminal. When: After the move: the rest of the website. Placed by the order of 2026-12-01.
- [ ] Paste a command from an agent’s message into the project terminal.
      Where: Project lead, Agent thread, Terminal. When: After the move: the rest of the website. Placed by the order of 2026-12-01.
- [ ] Change terminal text size, copy output, or clear scrollback.
      Where: Terminal. When: After the move: the rest of the website. Placed by the order of 2026-12-01.
- [ ] Watch a read-only session, take it over, or reconnect a lost session.
      Where: Terminal. When: After the move: the rest of the website. Placed by the order of 2026-12-01.

## Messages and posts

- [ ] Browse lead and team channels and direct messages, including unread, private, and waiting indicators.
      Where: Status → Message board → Channels. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] See posts across channels that are still waiting for a reply.
      Where: Message board → Waiting for a reply. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] See channel membership and open a member’s conversation.
      Where: Message board → Channel. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] Search posts and filter by kind or author.
      Where: Message board. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] Read a post’s recipients, status, and linked task or request, or open its author’s conversation.
      Where: Message board → Post. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] Write a post, select a kind and recipients, and say whether it needs a reply.
      Where: Message board → Post. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] Open a post’s thread, write a reply, and follow direct links to posts.
      Where: Message board → Thread. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] Mark a post answered or reopen a manually closed post.
      Where: Message board → Post. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.

## The architecture map

- [ ] See the current codebase diagram, build time, and any loading or failure state.
      Where: Project or repository → Design → Architecture. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Draw the initial diagram or update the existing one.
      Where: Design → Architecture. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [x] Focus on the diagram and leave focus mode with Escape.
      Where: Design → Architecture. When: works in the browser, needs no server.

## Memories

- [ ] See a sample memory-file edit in the lead’s tool output.
      Where: Project lead → Tool output. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.

## Project and service settings

- [x] Change theme, match the operating system theme, or change density and see the preview.
      Where: Settings → Appearance. When: works in the browser, needs no server.
- [ ] Set the default workspace folder, permissions, and message visibility for new agents and teams.
      Where: Settings → Defaults. When: After the move: permissions, kept by the owner's decision of 2026-12-01.
- [ ] Set the default policy for removing agent credits from merges.
      Where: Settings → Defaults. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Configure the web page, listening port, and connection check-in interval.
      Where: Settings → Remote access. When: Later, by the owner's decision of 2026-12-01.
- [ ] Set a public address behind a secure proxy or see port-forwarding instructions.
      Where: Settings → Remote access. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Set the project terminal preference for the service.
      Where: Settings → Remote access. When: After the move: the rest of the website. Placed by the order of 2026-12-01.
- [ ] Enable stall detection and set when assigned work, workers, or leads count as stalled.
      Where: Settings → Stall watch. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Set automatic nudges and the number of stalls before replacing a worker.
      Where: Settings → Stall watch. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Set capacity wait and retry limits, crash retries, and idle-team shutdown.
      Where: Settings → Stall watch. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [x] Set whether standing permission rules can answer future approvals.
      Where: Settings → Stall watch. When: After the move: permissions, kept by the owner's decision of 2026-12-01. Real since 2026-12-02 (commits 8e9755e5, 4b1b4bd3 and 4363cc16), proven by the paired checks of item s1-perm-X1.
- [ ] Choose the workflow override folder and see repository override precedence.
      Where: Settings → Workflow. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Set default test-first work, agent review, and review rounds.
      Where: Settings → Workflow. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [x] Connect or remove GitHub accounts and see their access and repositories.
      Where: Settings → Connections, Add a repository. When: After the move: repositories in full. Real since 2026-12-02 (item s1-repo-W3).
- [ ] Choose whose identity appears on pushes and pull requests, with a project override.
      Where: Settings → Connections, Project Settings → General. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Choose the model for Git messages and see examples and title constraints.
      Where: Settings → Git messages. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] See service version, status, data folder, number of machines, and licence.
      Where: Settings → About. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Check for an update or request a service restart.
      Where: Settings → About. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Rename a project or change its goal.
      Where: Project Settings → General → Project. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] See the project branch and folder, then choose its merge target or machine for new runs.
      Where: Project Settings → General → Code. When: After the move: repositories in full.
- [ ] Set the lead’s subscription, model, and effort.
      Where: Project Settings → Agents. When: After the move: conversation extras.
- [ ] Change or approve the proposed harness, model, and effort for each kind of work.
      Where: Project Settings → Agents → Models. When: After the move: guardrail files and harness settings, kept by the owner's decision of 2026-12-01.
- [x] Set the project’s agent permission mode.
      Where: Project Settings → Agents → Permissions. When: After the move: permissions. Since sprint 10, the level of a new lead is chosen in New project, a line of its own. Real since 2026-12-02 (commits 8e9755e5, 4b1b4bd3 and 4363cc16), proven by the paired checks of item s1-perm-X1.
- [ ] Set when the lead may plan or start work, and see or withdraw an existing grant.
      Where: Project Settings → Agents → Permissions. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [x] Delete a team after its agents stop and its tasks move away.
      Where: Project Settings → Agents → Teams. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 690f8925). On a server, the button is on the team's own page under Team.
- [ ] Set team-specific need-to-know message visibility.
      Where: Project Settings → Agents → Teams. When: After the move: teams, tasks and the build loop. Placed by the order of 2026-12-01.
- [ ] Archive a project or restore it to the active list.
      Where: Project Settings → General → Archive and delete, All projects. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Delete an archived project and its associated work from the visible lists.
      Where: Project Settings → General → Archive and delete. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Configure project tests and the commands used for a check and a full run.
      Where: Project Settings → Workflow → Tests. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Configure project agent review and its round and point limits.
      Where: Project Settings → Workflow → Review. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Set whether eligible fix sprints merge automatically and whether merges remove agent credits.
      Where: Project Settings → Workflow → Merging. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] See configured previews and open one in Browser.
      Where: Project Settings → Previews. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Add or edit a preview’s name, command, port, and machine.
      Where: Project Settings → Previews. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Remove a preview definition.
      Where: Project Settings → Previews. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.

## Notifications

- [ ] Set up or enable phone notifications through ntfy, manage its token, and send a test.
      Where: Settings → Notifications → ntfy. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Set up or enable email notifications, manage mail credentials, and send a test.
      Where: Settings → Notifications → Email. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Choose the events that trigger notifications.
      Where: Settings → Notifications → Events. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Set quiet hours and choose whether urgent alerts bypass them.
      Where: Settings → Notifications → Quiet hours. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Retry delivery of a failed notification.
      Where: Settings → Notifications → Recent notifications. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] See notification delivery history and open related work or mark notifications read.
      Where: Settings → Notifications → Recent notifications. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Accept the invitation to set up phone alerts or dismiss it.
      Where: Home, Settings → Notifications. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.

## First-run setup and sample controls

- [ ] See detected harnesses and sign in to an account or skip this setup step.
      Where: First run → Harnesses. When: After the move: the sign-in that the server holds.
- [ ] Choose or enter the first repository folder and see its branch and remote.
      Where: First run → Repository. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [ ] Enter the first project goal and choose a model for Git messages.
      Where: First run → First project. When: After the move: the rest of the website, kept by the owner's decision of 2026-12-01.
- [x] Skip setup and continue to Home.
      Where: First run → Skip setup. When: works in the browser, needs no server.
- [x] Switch between sample connection and login states and open the first-run wizard.
      Where: Mock controls. When: sample mode only, by design.
- [x] Toggle whether the folded sidebar peeks on hover.
      Where: Mock controls. When: works in the browser, needs no server.
- [x] Reset the sample and reload the website.
      Where: Mock controls → Reset the sample. When: sample mode only, by design.

## Controls that are real today and promise more than they do

These were found while the list was made. They are recorded as issue 1675 in [issues.md](issues.md).

- "Reconnect now" in the connection menu changes the badge in the browser. The watch of the machines retries by itself.
- "Try to reconnect" is offered for an offline machine. The server refuses a restart of a machine that is not connected.
- "Scan harnesses again" reports that nothing changed. It does not compare with the scan that follows.
- The sign-in screen says that the owner returns to where they were after an expired session. The owner lands on Home.
- Logging out clears the browser's view also when the server did not confirm the logout.
