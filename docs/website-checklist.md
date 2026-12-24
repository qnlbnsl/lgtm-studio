# Website feature checklist

This file lists everything a person can do on the website, so that no feature is forgotten during the Go rewrite.
The owner asked for it on 2026-11-27.
A line is ticked when the feature works against the Go server, or when it needs no server at all.

## How this list is kept

- The list was made on 2026-11-27 by reading the source of the website in `src/client/ui/src/`. It had 248 lines. Ten lines for the features of sprints 6 to 10 were added on 2026-12-01, and three lines for features of stage 1 on 2026-12-02, bringing it to 261. Stage 2 added 33 lines on 2026-12-03, bringing it to 294.
- "When" names the sprint or design that made a line real. The sprints are in the design [Running an agent](specs/2026-11-27-running-an-agent-design.md), in the order of 2026-11-30.
- A line with two sprints is ticked when its last part is real.
- "After the move" names the part of the work after the move into LGTM Studio that makes the rest of a line real. The twelve parts and their order are in the section "The work after the move" of `.plans/epics/go-rewrite/epic.md`.
- "After sprint 10" names a later design that the design for running an agent lists, and that no part after the move holds yet.
- "Left by the design" names a line, or the rest of a line, that a design of stage 1 did not make real, with the reason. No part after the move holds it yet, so it needs a decision of the owner.
- A line that waits for a fault of a part that is built names its issue, and is counted under that part.
- "Not assigned yet" means that no design names the feature. Such a line needs a decision of the owner before it can be planned.
- "Old engine only" means that only the mode of the old TypeScript engine reaches the feature.
- When a sprint passes its checks, its lines are ticked in the commit that closes the sprint.
- When a feature is added to the website, a line is added here.

## Counts on 2026-12-03

Sprints 4 to 10 are built, with the selection registry and Codex beside Claude Code, through commit 7d69b609.
Stage 1, parts 1 to 5, was built on 2026-12-01 and 2026-12-02, through commit f41cf1e7.
On 2026-12-02, seven lines of part 3 were ticked for the website of stage 1 through commit 690f8925 and item s1-web-after.
On 2026-12-02, five lines of part 5 were ticked for tracking, set-up and GitHub accounts, item s1-repo-W3.
On 2026-12-02, eight lines of part 2 were ticked for requests, answers, standing rules and the lead's level, item s1-perm-X1.
On 2026-12-02, every unticked line that named a part of stage 1 or a sprint was checked against the website and the server, and against the browser specs of stage 1 (item s1-retick). Thirty-eight lines were ticked, and three lines were added for features of stage 1 that the list lacked.
On 2026-12-02 the six lines of part 3 that waited for issue 1881 were ticked (item s1-fix-1881). Nine lines still waited for a design at the end of stage 1.
Stage 2, parts 6 to 12, was built on 2026-12-02 and 2026-12-03 through commit bf496be9.
The first pass on 2026-12-03 ticked 106 existing lines and added 33 ticked lines after reading the website, the Go server, the browser specifications, and the paired checks (commit 77e71a1b).
The next pass on 2026-12-03 reviewed the 29 open lines through commits e3178820 and 1b25bb1a. All 29 lines remain open.
On 2026-12-03, twelve lines of part 9 were ticked for the bot identity, the GitHub delivery of a merge review, saved settings and live views, through commit a93b0603. Two lines were ticked as sample mode by design. Fifteen lines remain open.
On 2026-12-05 three lines were added and ticked: the installer command of "Add a machine", the removal of a repository with a folder, and the purge of a post. The table below was not taken again (issue 1952).
On 2026-12-05 a fourth line was added and ticked: the dialog of an interactive agent’s program (issue 1931). The table below was not taken again (issue 1952).
On 2026-12-06, two lines were added and ticked for website updates over plain Hypertext Transfer Protocol (HTTP) on the local network and guided harness sign-in. The counts below are the historical snapshot.
On 2026-12-15 the section of the architecture map was replaced by the section Architecture. Two ticked lines of the older map were removed, seventeen open lines were added for the page that opens on demand, and one ticked line was added under Files for a link to a line. The table below was not taken again (issue 1952).
No line is marked "Not assigned yet".
A line is counted under the last part after the move that it names.
On 2026-12-01 the owner sorted the 82 lines that no design named: 80 are kept and 2 wait for later. A kept line goes to the part after the move that it builds on, and otherwise to the rest of the website.

| State | Lines |
|---|---:|
| Real today | 238 |
| Works in the browser, needs no server | 24 |
| Sample mode only, by design | 3 |
| Ticked | 265 |
| **Stage 1, retire Herdr** | |
| 1. Full survival of a restart | 0 |
| 2. Permissions | 0 |
| 3. Teams, tasks and the build loop | 0 |
| 4. Usage of each account | 0 |
| 5. Repositories in full | 0 |
| Left by the designs of stage 1, in no part yet | 0 |
| **Stage 2, the product** | |
| 6. The sign-in that the server holds | 0 |
| 7. Cursor and Gemini | 0 |
| 8. Conversation extras | 1 |
| 9. The rest of the website | 15 |
| 10. Guardrail files and harness settings | 1 |
| 11. The testing client | 0 |
| 12. Isolation of agents | 0 |
| After sprint 10: memories | 1 |
| Later, by the owner’s decision of 2026-12-01 | 2 |
| Later, by the owner’s decision of 2026-12-02 | 1 |
| Not assigned yet | 0 |
| Old engine only | 8 |
| Total | 294 |

Stage 1 has no unticked lines of its own. Stage 2 holds 17 unticked lines. The order of the parts is in `.plans/epics/go-rewrite/epic.md`, "The work after the move" (2026-12-01).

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
- [x] Receive live machine updates on a signed-in page opened over plain HTTP at the stack’s local-network address.
      Where: Navigation, Connection, and Settings → Machines. When: real since 2026-12-06. The shared stream preserves the host of the request that started each watch. The paired check in `src/linktest/lan_http_test.go` covers the initial machine list and its online and offline updates at that address.
- [x] Mark the connection as restored from the connection menu.
      Where: Connection. When: Real since 2026-12-04. Reconnect now restores the connection after fresh authenticated snapshots arrive.

## Sidebar and navigation

- [x] Open Home, All projects, Usage, and Settings from the sidebar.
      Where: Navigation. When: works in the browser, needs no server.
- [x] Open a repository, project, team, or agent from the expandable tree and see its stage, status, or request count.
      Where: Navigation → Repositories. When: sprint 4 for repositories, sprint 5 for projects and leads, sprint 7 for workers, and part 2, permissions, for the request counts. Repositories are real since 2026-11-28, projects and leads since 2026-11-29, and workers since 2026-12-01 (sprint 7, commits 0fad1de1 and 9cba192e). The request counts are real since 2026-12-01 (commit 690f8925, item s1-perm-W2). The repository agent and team leads show as agents under their repository and project since 2026-12-02 (commits 690f8925 and 292f57bf). Each team of a team lead has a row with its request count, and its lead and the lead's workers under it, since 2026-12-02 (issue 1881, item s1-fix-1881).
- [x] Limit the tree to projects with requests you can answer.
      Where: Navigation → Repositories. When: After the move: permissions. Real since 2026-12-01 (commit 690f8925, item s1-perm-W2).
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
- [x] See the oldest answerable requests and jump to one from the bell.
      Where: Open requests. When: After the move: permissions. Real since 2026-12-01 (commit 690f8925, item s1-perm-W2).
- [x] See on the bell the agents that a runner restart ended in the last 24 hours, open their project’s lead, and see the entry leave once they are resumed.
      Where: Open requests (the bell). When: sprint 9, real since 2026-12-01 (commit d3870dca).
- [x] Hide, show, or resize the right-hand list in supported views.
      Where: Questions, Message board, Files, Git. When: works in the browser, needs no server.
- [x] Recover from an unknown page or a missing project, repository, team, sprint, task, or agent by following its return link.
      Where: This page does not exist, other missing-item views. When: works in the browser, needs no server.

## Machines

- [x] See registered machines, their role, online count, connection state, address, and last contact.
      Where: Settings → Machines. When: real today.
- [x] See central processing unit load, memory use, hardware, workspace, and runner version.
      Where: Settings → Machines → This machine. When: real today.
- [x] See scanned harness availability and versions.
      Where: Settings → Machines → Harnesses. When: real today. Since 2026-12-06, Harnesses and machine details identify a missing program. The website marks its sign-in as “Not checked” and omits the sign-in check for that machine.
- [x] See how many sample accounts are signed in on a machine.
      Where: Settings → Machines → Harnesses. When: Stage 2, part 6, [The server holds every sign-in of a harness](specs/2026-12-02-server-holds-every-sign-in-design.md). The machine shows the number of working sign-ins for each harness.
- [x] See sample repository checkouts, project worktrees, and running agents for a machine.
      Where: Settings → Machines → Repositories, Worktrees and agents. When: sprint 4 for folders, real since 2026-11-28, sprint 5 for running agents, real since 2026-11-29, and after the move: repositories in full, for worktrees. Real since 2026-12-01 (commit 690f8925, item s1-repo-W2): the page lists the worktree of every agent of the machine, workers included.
- [x] See how many sample agents run on a machine and whether it is at capacity.
      Where: Settings → Machines. When: real today, since 2026-11-29.
- [x] Change the displayed machine’s agent limit.
      Where: Settings → Machines → This machine. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint B.
- [x] Pair a machine using an expiring one-use code and confirm its identity and display name.
      Where: Add a machine. When: real today.
- [x] Cancel pairing and revoke its unused code.
      Where: Add a machine. When: real today.
- [x] Copy the command that installs the runner from this server on a machine without a checkout.
      Where: Add a machine → step 1. When: issue 1661, real since 2026-12-05. The server checks in `src/server/internal/runnerinstall/runnerinstall_test.go` and the shell check `deploy/test/installer-served.sh` prove that the server hands out the installer and that it installs. The step shows the build from a checkout when the server carries no runner. On 2026-12-06, one install from the served line on Linux and one on macOS each ended with a joined, approved and online runner. The macOS install followed the `chmod` repair in `2f9a84be`. Issue 1950 holds the remaining whole image check on the host.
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
- [x] See each machine’s isolation probe, private network state, and current memory share for agents.
      Where: Settings → Machines → This machine. When: Stage 2, part 12, [Isolation of agents](specs/2026-12-02-isolation-of-agents-design.md).
- [x] See a refused start when isolation is unavailable and resume after the machine is ready.
      Where: New project, Agent thread. When: Stage 2, part 12, [Isolation of agents](specs/2026-12-02-isolation-of-agents-design.md).
- [x] Approve a machine for agents, tests, or both, and see a test runner’s tools, test slots, and memory cap status.
      Where: Settings → Machines. When: Stage 2, part 11, [The testing client](specs/2026-12-02-testing-client-design.md).

## Harnesses, subscriptions, and usage

- [x] See supported harnesses, installation status, version, executable path, and available models.
      Where: Settings → Harnesses → Program. When: Stage 2, part 10, [Guardrail files and harness settings](specs/2026-12-02-guardrail-files-design.md), sprint B.
- [x] Choose Gemini or Cursor as a harness for a lead and see them in the harness list, in machine details, and in search.
      Where: New project, Settings → Harnesses, Settings → Machines, Search. When: Stage 2, part 7, [Cursor and Gemini as harnesses](specs/2026-12-02-cursor-gemini-harnesses-design.md).
- [x] Check the harness inventory again or add a supported harness with its installation instructions.
      Where: Settings → Harnesses, Add harness. When: Stage 2, part 10, [Guardrail files and harness settings](specs/2026-12-02-guardrail-files-design.md), sprint B. The recipe is shown before the install. The output grows while it runs.
- [x] Preview the import of the owner’s harness settings after installation and approve the filtered import or skip it.
      Where: Settings → Harnesses → Install on. When: Stage 2, part 10, [Guardrail files and harness settings](specs/2026-12-02-guardrail-files-design.md), sprint B.
- [x] Set the starting harness, model, and effort for new project leads.
      Where: Settings → Harnesses → Defaults for new project leads. When: Stage 2, part 10, [Guardrail files and harness settings](specs/2026-12-02-guardrail-files-design.md), sprint B.
- [x] Set the run mode and default model and effort for a harness.
      Where: Settings → Harnesses → Defaults for this harness. When: Real since 2026-12-04. Interactive mode is available for Claude Code on a machine that reports support for its keeper.
- [x] Add an account with a name and login folder and see installation and sign-in instructions.
      Where: Add account. When: Stage 2, part 6, [The server holds every sign-in of a harness](specs/2026-12-02-server-holds-every-sign-in-design.md).
- [x] Open the account sign-in terminal, see its output, and send input.
      Where: Add account, Sign in. When: Stage 2, part 6, [The server holds every sign-in of a harness](specs/2026-12-02-server-holds-every-sign-in-design.md). Since 2026-12-06, Claude Code and Antigravity keep the program terminal under Show terminal, and Cursor opens its terminal by default. The browser draws the program’s screen and sends the displayed size to the runner. Codex gives a device code (issue 2083).
- [x] Open or copy the vendor’s sign-in address and finish with a code in a masked field.
      Where: Settings → Harnesses → Accounts → Sign in, for Claude Code and Antigravity. When: real since 2026-12-06. The runner reports the complete authorization address separately from the program’s terminal output.
- [x] Open the vendor’s device sign-in page with its code or cancel a pending attempt.
      Where: Settings → Harnesses → Codex → Sign in. When: Stage 2, part 6, [The server holds every sign-in of a harness](specs/2026-12-02-server-holds-every-sign-in-design.md).
- [x] Add a sign-in with a vendor key or choose a cloud platform and provide its credentials.
      Where: Settings → Harnesses → Add account. When: Stage 2, part 6, [The server holds every sign-in of a harness](specs/2026-12-02-server-holds-every-sign-in-design.md). The methods offered depend on the harness.
- [x] Start the Gemini or Cursor sign-in flow on a chosen machine or provide a sign-in that the harness already accepts.
      Where: Settings → Harnesses → Add account. When: Stage 2, part 7, [Cursor and Gemini as harnesses](specs/2026-12-02-cursor-gemini-harnesses-design.md).
- [x] Sign an account in or out, or check whether it is still signed in.
      Where: Settings → Harnesses → Accounts, Sign in. When: Stage 2, part 6, [The server holds every sign-in of a harness](specs/2026-12-02-server-holds-every-sign-in-design.md).
- [x] Enable or disable an account for starting agents.
      Where: Settings → Harnesses → Accounts. When: Stage 2, part 6, [The server holds every sign-in of a harness](specs/2026-12-02-server-holds-every-sign-in-design.md).
- [x] Choose the account preferred for new agents on its machine.
      Where: Settings → Harnesses → Accounts. When: Stage 2, part 6, [The server holds every sign-in of a harness](specs/2026-12-02-server-holds-every-sign-in-design.md).
- [x] Choose an account’s model for new agents.
      Where: Settings → Harnesses → Accounts. When: Stage 2, part 6, [The server holds every sign-in of a harness](specs/2026-12-02-server-holds-every-sign-in-design.md).
- [x] Rename or remove an account after seeing its affected agents.
      Where: Settings → Harnesses → Accounts. When: Stage 2, part 6, [The server holds every sign-in of a harness](specs/2026-12-02-server-holds-every-sign-in-design.md).
- [x] Clear an account’s reported usage restriction.
      Where: Settings → Harnesses → Accounts. When: Real since 2026-12-04. The owner can clear the restriction that the page shows for the account.
- [x] See account identity, machine, sign-in state, limits, and agents using the account.
      Where: Settings → Harnesses → Accounts. When: Stage 2, part 6, [The server holds every sign-in of a harness](specs/2026-12-02-server-holds-every-sign-in-design.md). The limits are shown where the sign-in reports them.
- [x] Reorder sign-ins for new agents or replace a sign-in’s credentials.
      Where: Settings → Harnesses → Accounts. When: Stage 2, part 6, [The server holds every sign-in of a harness](specs/2026-12-02-server-holds-every-sign-in-design.md).
- [x] See when renewed credentials reach an agent or when the sign-in it used was removed.
      Where: Agent thread. When: Stage 2, part 6, [The server holds every sign-in of a harness](specs/2026-12-02-server-holds-every-sign-in-design.md).
- [x] See usage totals and estimated application programming interface prices by time period.
      Where: Usage. When: After the move: usage of each account. Real since 2026-12-01 (commit 9ee234a0, item s1-usage-web; the findings since commit a799eb22), proven by the paired checks of item s1-usage-paired.
- [x] See account usage shares and limit reset times.
      Where: Usage → Accounts. When: After the move: usage of each account. Real since 2026-12-01 (commit 9ee234a0, item s1-usage-web; the findings since commit a799eb22), proven by the paired checks of item s1-usage-paired.
- [x] Drill into usage by project, stage, account, or agent.
      Where: Usage → Breakdown. When: After the move: usage of each account. Real since 2026-12-01 (commit 9ee234a0, item s1-usage-web; the findings since commit a799eb22), proven by the paired checks of item s1-usage-paired.
- [x] Inspect a usage finding, its cause, and the breakdown behind it.
      Where: Usage → Findings. When: After the move: usage of each account. Real since 2026-12-01 (commit 9ee234a0, item s1-usage-web; the findings since commit a799eb22), proven by the paired checks of item s1-usage-paired.
- [x] Apply a proposed usage guardrail to one repository or all repositories.
      Where: Usage → Findings → Guardrail. When: After the move: usage of each account. Real since 2026-12-01 (commit 9ee234a0, item s1-usage-web; the findings since commit a799eb22), proven by the paired checks of item s1-usage-paired.
- [x] Dismiss, list, or reopen handled usage findings.
      Where: Usage → Findings. When: After the move: usage of each account. Real since 2026-12-01 (commit 9ee234a0, item s1-usage-web; the findings since commit a799eb22), proven by the paired checks of item s1-usage-paired.
- [x] See on the bell an account that is near one of its limits, until a lower reading arrives.
      Where: Open requests (the bell), Usage. When: After the move: usage of each account. Real since 2026-12-01 (commit 9ee234a0, item s1-usage-web).
- [x] Open a proposed test definition or the owner’s failed test run from the bell.
      Where: Open requests (the bell). When: Stage 2, part 11, [The testing client](specs/2026-12-02-testing-client-design.md).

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
- [x] Remove a tracked or local repository after a confirmation that states what happens, and see the server's refusal.
      Where: Repository → Settings → Remove repository. When: tracked repositories since 2026-12-05 (issues 1537 and 1936), and local repositories since 2026-12-06 (issue 2055). The server checks `TestUntrackRepositoryStopsAndRetiresItsAgent` and `TestUntrackRepositoryRefusedWhileSomethingRuns` cover the tracked case. The browser spec `repository-removal.spec.ts` covers the screen against the mock server. Removing a local repository detaches its folders, leaves the files on their machines and keeps its projects in All projects → Archived. It also works after the last machine is removed.
- [x] Approve a project's merge into the base branch, or decline it with a note.
      Where: Repository → Command center. When: After the move: repositories in full. Real since 2026-12-01 (commit 690f8925, item s1-repo-W2).
- [x] Talk to the repository agent beside the main checkout’s views.
      Where: Repository agent. When: After the move: repositories in full. Real since 2026-12-01 (commit 690f8925, item s1-repo-W2).
- [x] See projects, open requests, checkouts, and base-branch activity for a repository.
      Where: Repository → Command center. When: After the move: repositories in full, kept by the owner's decision of 2026-12-01. Real since 2026-12-01 (commit 690f8925, items s1-repo-W2 and s1-perm-W2).
- [x] See the repository plan and start a project from an open goal.
      Where: Repository → Command center → Plan. When: After the move: repositories in full. Real since 2026-12-01 (commit 690f8925, item s1-repo-W2).
- [x] See repository trends for merged sprints, full runs, and usage by project.
      Where: Repository → Command center. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint F. Real since commit a93b0603, checked by the paired checks and the real-server browser checks on 2026-12-03.

## Projects and the Define stage

- [x] Search, filter, and open projects, including projects with open requests and archived projects.
      Where: All projects. When: After the move: repositories in full, kept by the owner's decision of 2026-12-01. Real since 2026-12-01 (commit 690f8925, item s1-repo-W1).
- [x] See each project’s stage, activity, and open-request status.
      Where: All projects. When: After the move: repositories in full, kept by the owner's decision of 2026-12-01. Real since 2026-12-01 (commit 690f8925, items s1-repo-W1 and s1-perm-W2).
- [x] Create a project from a goal on a chosen machine and use an existing checkout or name a new repository.
      Where: New project. When: real today, since 2026-11-29, with an existing folder or a new repository by name.
- [x] Choose Claude Code or Codex as the lead’s harness.
      Where: New project → Project lead. When: sprint 8, real since 2026-12-01 (commits 0a85fca9 and 9cba192e).
- [x] Choose a new lead’s run mode, starting with the chosen harness’s saved mode.
      Where: New project → Run mode, and Start repository agent → Run mode. When: [The interactive parity design](specs/2026-12-04-interactive-parity-design.md), item X5. The browser spec checks the default, an explicit choice, and whether the selected machine offers Interactive.
- [x] Choose the lead’s permission level, with Automatic review as the default.
      Where: New project → Permission. When: sprint 10, real since 2026-12-01 (commit e7a05624).
- [x] Choose the lead’s account, model, and effort before starting the project.
      Where: New project → Project lead. When: Stage 2, part 6, [The server holds every sign-in of a harness](specs/2026-12-02-server-holds-every-sign-in-design.md). Sprint 5 supplied the model and effort. New project now offers the eligible sign-ins and selects the preferred one.
- [x] See the project get a name, branch, worktree, and initial reply.
      Where: End result, Project lead. When: sprint 5 for the name and the first reply, real since 2026-11-29, and after the move: repositories in full, for a branch and a worktree of the project's own, real since 2026-12-01 (commit 690f8925, item s1-repo-W1).
- [x] Discuss the goal and see the lead turn replies into a draft with questions, statements, and next steps.
      Where: End result, Project lead. When: After the move: teams, tasks and the build loop. Real since 2026-12-01 (commit 690f8925, item s1-loop-B-W1): the lead writes a draft with numbered statements, exclusions and next steps. The lead's questions reach the owner as requests of part 2, not inside the draft.
- [x] Agree to the draft and continue to design or planning.
      Where: End result. When: After the move: teams, tasks and the build loop. Real since 2026-12-01 (commit 690f8925, item s1-loop-B-W1).
- [x] See open requests and active agents with links to their work.
      Where: Project → Command center. When: sprint 7 for the active agents, real since 2026-12-01 (commits 0fad1de1 and 9cba192e), and after the move: permissions, for open requests, real since 2026-12-01 (commit 690f8925, item s1-perm-W2).
- [x] See phase progress, active sprints, and completed-task throughput.
      Where: Project → Command center. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 690f8925).
- [x] See checks, usage, and recent commits.
      Where: Project → Command center. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint F. Real since commit a93b0603, checked by the paired checks and the real-server browser checks on 2026-12-03.
- [x] Hide, reorder, resize, and restore the project or repository command-center widgets.
      Where: Command center → Widgets. When: works in the browser, needs no server.

## Conversation with an agent

- [x] Show, hide, or resize the conversation, and switch between it and the selected view on narrow screens.
      Where: Project lead, Repository agent. When: works in the browser, needs no server.
- [x] Switch between the project lead and another team lead, or return from another agent’s conversation.
      Where: Project lead, Agent thread. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (item s1-web-after, on the switch of commit 690f8925).
- [x] See messages, attributed replies, collapsed activity and tool output, request cards, and work in progress.
      Where: Project lead, Agent thread. When: sprint 5 for messages, replies and tool calls, sprint 6 for tool output. The sprint 5 part is real since 2026-11-29. Since 2026-11-29 a real lead also folds a run of tool calls into one line, and shows day headings, a clock on each message and the working mark. Since 2026-11-30, one component draws the lead's column and Chat, the fold counts errored calls, and every tool call in flight reaches the website, not only eight. Since 2026-12-01 (sprint 6, commits 0a85fca9 and fb78e60c), a tool call shows its kind and a preview, and opening it fetches the whole output. Request cards are real since 2026-12-01 (commit 690f8925, item s1-perm-W2), for part 2, permissions.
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
- [x] Read an interactive agent’s thread and reported settings, and open its terminal.
      Where: Agent thread. When: [The interactive parity design](specs/2026-12-04-interactive-parity-design.md), item X5. The browser spec checks the Interactive label, the reported settings, and the terminal button. The composer and compaction control are absent.
- [x] See an interactive agent that waits at a dialog of its program as a question, read the dialog’s text on its chat page, and open its terminal from the bell.
      Where: Open requests (the bell), Agent thread, Messages, the project tree, the command center, End result. When: [The interactive parity design](specs/2026-12-04-interactive-parity-design.md), rule 18, real since 2026-12-05 (issue 1931). The browser spec `terminal-dialog.spec.ts` checks the bell’s entry, the statement on the chat page and the word Question on each list, and the paired check `TestInteractiveWorkerWaitsAtItsDialog` checks them against the Go server.
- [x] See whether a permission request was allowed or denied in the program's terminal.
      Where: Agent thread. When: real since 2026-12-06 (issue 1969).
- [x] See a worker’s finish or stop as a short notice in the lead’s conversation, and open the worker’s answer.
      Where: Project lead. When: sprint 7, real since 2026-12-01 (commits 0fad1de1 and 9cba192e).
- [x] Keep a text draft while switching conversations or reloading.
      Where: Message composer. When: works in the browser, needs no server.
- [x] Add or remove task and file references for a message.
      Where: Message composer → Add a task or a file. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A, and the [final gaps design](specs/2026-12-04-final-gaps-design.md) for files. The composer adds and removes task, statement and file references. A file reference points into the receiving agent's checkout. Real since 2026-12-04, checked by the paired check G9 and the real-server browser check of files and memory.
- [x] Attach files or images, choose an original or smaller image, and open a sent image.
      Where: Message composer, Agent thread. When: Stage 2, part 8, [Extras of a conversation](specs/2026-12-02-conversation-extras-design.md).
- [x] Change the conversation’s subscription, model, and effort and see context usage.
      Where: Message composer. When: Stage 2, part 8, [Extras of a conversation](specs/2026-12-02-conversation-extras-design.md). Sign-ins come from part 6. A running turn keeps its choices until it ends.
- [x] Stop a reply in progress.
      Where: Message composer. When: real today, since 2026-11-29.
- [x] Use Send now while an idle agent's account is out of usage.
      Where: Message composer. When: real since 2026-12-06 (issue 1944). When usage returns, the server delivers Send now messages in their arrival order ahead of ordinary queued messages.
- [x] Stop an agent or resume a stopped agent.
      Where: Message composer, Agent actions. When: sprint 5 to stop, real since 2026-11-29, and sprint 6 to resume, real since 2026-12-01 (commits 0a85fca9 and fb78e60c).
- [x] Read a worker’s conversation and go to its lead when direct replies are disabled.
      Where: Agent thread. When: sample mode only, by design. The owner keeps direct replies to workers, so the disabled state stays in sample mode (decided 2026-12-03).
- [x] Open the standalone Chat view and see the agent’s task, configuration, or peers.
      Where: Chat. When: the [final gaps design](specs/2026-12-04-final-gaps-design.md) retired the separate view. An old Chat address opens the agent's conversation, which shows its task, configuration and team. Real since 2026-12-04, checked by the real-server browser check of the roster (G2).
- [x] Compact an agent’s conversation context.
      Where: Project lead, Agent thread → Agent actions. When: Stage 2, part 8, [Extras of a conversation](specs/2026-12-02-conversation-extras-design.md). The action is in the live agent menu when the agent is idle and its harness offers compaction. Since 2026-12-06, the interactive Claude Code keeper runs the program’s own compaction and reads its result from the transcript (issue 2070).
- [x] See a compaction notice when the harness compacts the conversation on its own.
      Where: Agent thread. When: Stage 2, part 8, [Extras of a conversation](specs/2026-12-02-conversation-extras-design.md). Since 2026-12-06, running `/compact` in the interactive Claude Code terminal produces its own notice (issue 2071).

## Questions and requests

- [x] Search, filter, and sort requests by type, project, repository, and waiting or answered state.
      Where: Home → Needs attention. When: After the move: permissions, kept by the owner's decision of 2026-12-01. Real since 2026-12-01 (commit 690f8925, items s1-perm-W1 and s1-perm-W2).
- [x] See waiting and answered questions and approvals for a project.
      Where: Questions. When: After the move: permissions, kept by the owner's decision of 2026-12-01. Real since 2026-12-02 (commits 8e9755e5, 4b1b4bd3 and 4363cc16), proven by the paired checks of item s1-perm-X1.
- [x] Accept a recommendation from its request card or open the full question to choose a different answer.
      Where: Needs attention, Agent thread. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint I. The Accept button uses the recommendation of a question that carries one.
- [x] See the recommendation, evidence, source, and work a question or approval blocks.
      Where: Questions, Needs attention. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint I. A question sent through the asking tool can carry these details.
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
- [x] See evidence for a merge request and approve it or send it back with a note.
      Where: Git → Review merge, Repository → Command center. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint F. Git shows the evidence and approves the merge. A decline with a note is on the repository’s Command center.
- [x] See an errored start, run the sign-in flow, or resume once the account is ready.
      Where: Needs attention, Agent thread, Sign in. When: Stage 2, part 6, [The server holds every sign-in of a harness](specs/2026-12-02-server-holds-every-sign-in-design.md).
- [x] Allow or deny a request for a Personal file and see its path before deciding.
      Where: Open requests (the bell), Questions. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint J.

## Teams and other agents

- [x] See teams, their branch and lead, and their agents and assignments.
      Where: Team. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 690f8925, with the team leads of item s1-web-after).
- [x] See an agent’s current work, team, tasks, uncommitted changes, and commits.
      Where: Agent conversation → Working on, Team, Tasks. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A. Real since commit a93b0603, checked by the paired checks and the real-server browser checks on 2026-12-03.
- [x] See working, waiting, and idle agents and open their conversations from the activity list.
      Where: Status → Overview → Agents. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 690f8925).
- [x] Open Git or the terminal from another agent’s actions menu.
      Where: Agent thread → Agent actions. When: works in the browser, needs no server.
- [x] See the workers that a lead started, under the project in the sidebar and in the Command center, with their role, harness, state, task and branch.
      Where: Navigation → Repositories, Project → Command center → Workers. When: sprint 7, and sprint 9 for the branch, real since 2026-12-01 (commits 0fad1de1, 9cba192e and d3870dca).
- [x] Open a worker’s own page, read its conversation, message it, stop its reply, stop it, and resume it.
      Where: Agent thread. When: sprint 7, real since 2026-12-01 (commits 0fad1de1 and 9cba192e).
- [x] Compare agents by situation or table and filter by team.
      Where: Agents. When: the [final gaps design](specs/2026-12-04-final-gaps-design.md). Real since 2026-12-04, checked by the real-server browser check of the roster (G2).
- [x] Nudge an agent to ask for a status update.
      Where: Agents. When: the [final gaps design](specs/2026-12-04-final-gaps-design.md). A nudge is the owner's status question as a post. It joins a running turn and does not cancel it, and it wakes an idle agent. Real since 2026-12-04, checked by the paired check of the roster nudge and the real-server browser check of the roster (G3).
- [x] Change an agent’s permission or model from the agent roster.
      Where: Agents. When: the [final gaps design](specs/2026-12-04-final-gaps-design.md). A model applies from the agent's next turn. Real since 2026-12-04, checked by the real-server browser check of the roster (G3).

## Tasks and the board

- [x] See sprints as a board, sortable table, or dependency roadmap.
      Where: Project or repository → Board. When: After the move: teams, tasks and the build loop. Real since 2026-12-01 (commit 9ee234a0, item s1-loop-A-W1).
- [x] Filter sprints by text and epic or by repository project.
      Where: Board. When: After the move: teams, tasks and the build loop. Real since 2026-12-01 (commit 9ee234a0, item s1-loop-A-W1).
- [x] See sprint priority, phase, team, task progress, and lane requirements.
      Where: Board. When: Priority, phase and task progress are real since 2026-12-01 (commit 9ee234a0, item s1-loop-A-W1). A card's team and the table's column of teams are real since 2026-12-02, and a lane names the server's sentence of the unmet gate that keeps a dragged card out (issue 1881, item s1-fix-1881).
- [x] Reorder sprint cards or move them between lanes when requirements allow.
      Where: Board. When: After the move: teams, tasks and the build loop. Real since 2026-12-01 (commit 9ee234a0, item s1-loop-A-W1): a card takes its place in its lane, or makes its workflow's move into another lane, and the server refuses a move whose gate is unmet.
- [x] Put the board in focus mode to use the full window.
      Where: Board. When: works in the browser, needs no server.
- [x] See a sprint’s goal, team, dependencies, linked statements, and evidence.
      Where: Sprint → About this sprint. When: The goal, the dependencies, the statements that the sprint delivers, and the outputs of its moves as evidence are real since 2026-12-01 (commits 9ee234a0 and 690f8925). The team, with a link to its page, is real since 2026-12-02 (issue 1881, item s1-fix-1881).
- [x] See and act on outstanding requests attached to a sprint.
      Where: Sprint → Requests. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint I. A request appears if it names the sprint or a task in it.
- [x] Move a sprint from its detail page and confirm any override of unmet requirements or team shutdown.
      Where: Sprint. When: The move from the sprint's page is real since 2026-12-01 (commit 9ee234a0). The override of an unmet gate is real on Status → Overview since 2026-12-01 (commit 690f8925, item s1-loop-B-W2). The sprint's page lists the gate of each next move, and asks before it overrides an unmet gate, since 2026-12-02 (issue 1881, item s1-fix-1881). The design of part 3 stops no team on a move of a sprint, so the Go server has no team shutdown to confirm.
- [x] Read the sprint plan and jump from a task to its part of the plan.
      Where: Sprint → Plan, Tasks. When: The plan, as text or as its path, and each task's section of the plan by name are real since 2026-12-01 (commit 9ee234a0). A task opens the part of the plan whose Markdown heading names its section since 2026-12-02 (issue 1881, item s1-fix-1881). A plan without such a heading, or a plan that is only a path, has no part to open.
- [x] See task status, assignment, and size.
      Where: Sprint → Tasks. When: After the move: teams, tasks and the build loop. Real since 2026-12-01 (commit 9ee234a0, item s1-loop-A-W1). Since 2026-12-06, every task has a size of low, medium or high (issue 1635).
- [x] Add a task to an open sprint.
      Where: Sprint → Tasks. When: After the move: teams, tasks and the build loop. Real since 2026-12-01 (commit 9ee234a0, item s1-loop-A-W1).
- [x] Read a task’s work and handoff history and open its changed files or related commits.
      Where: Sprint → Tasks → Task. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A. Real since commit a93b0603, checked by the paired checks and the real-server browser checks on 2026-12-03.

## End result and statements

- [x] See the goal, draft or agreement state, numbered statements, exclusions, and next steps.
      Where: End result. When: After the move: teams, tasks and the build loop. Real since 2026-12-01 (commit 690f8925, item s1-loop-B-W1).
- [x] Inspect a statement’s previous wording, delivery status, evidence, and related questions when available.
      Where: End result → Statements. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint I. The end result now links the requests that name that statement.
- [x] Reply to the lead about a specific statement.
      Where: End result → Statements, Project lead. When: After the move: teams, tasks and the build loop. Real since 2026-12-01 (commit 690f8925, item s1-loop-B-W1).
- [x] See active teams for the end result and follow their work.
      Where: End result → Teams. When: Each statement names the sprints that deliver it, with their phase, since 2026-12-01 (commit 690f8925). The teams of team leads, each with its lead's state or its open requests and a link to its page, are real since 2026-12-02 (issue 1881, item s1-fix-1881).
- [x] Open the finished-page or pull-request shortcut from the Hand over phase.
      Where: Status → Overview → Hand over. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 690f8925).
- [x] See the finished-page deliverables, evidence, open items, and pull request.
      Where: Status → Hand over → Finished page. When: The real-server browser check on 2026-12-04 showed the completed sprint, evidence for the delivered commit, an outstanding statement, and a recorded pull request. The merge state updated on the open page.

## Status, Actions, and workflows

- [x] See build-loop phases, timing, and outputs for each phase.
      Where: Status → Overview. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 690f8925).
- [x] See current checks, workflow gates, and fix sprints with their reasons and progress.
      Where: Status → Overview. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint F. Status adds the newest recorded check and full run to the gates and fix sprints of stage 1.
- [x] See a stuck statement and decide whether to keep, change, or drop it.
      Where: Status → Overview, Reviews. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 064a3761). The paired check TestPartThreeCStuck proves it.
- [x] Choose a plan or product review and see its verdict and reviewer scores across rounds.
      Where: Status → Reviews. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 064a3761). The paired checks TestPartThreeCRounds and TestPartThreeCStuck prove it.
- [x] See the findings in a review round, their points and outcomes, and references to statements or evidence.
      Where: Status → Reviews. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 064a3761). The paired check TestPartThreeCStuck proves it.
- [x] Approve a review round past the workflow's limit of rounds, or stop the review.
      Where: Status → Reviews, Open requests (the bell). When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 03d56e2a, item s1-loop-C-W1).
- [x] See the test time and wall time beside a build task’s review verdict.
      Where: Status → Reviews. When: Stage 2, part 11, [The testing client](specs/2026-12-02-testing-client-design.md).
- [x] See the failed-full-run indicator and filter or select past runs by action.
      Where: Actions. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint F.
- [x] Run a check, build, or full test action and see it progress.
      Where: Actions → Run action. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint F.
- [x] Inspect run outcomes, commit, timing, test counts, jobs, steps, and logs.
      Where: Actions → Run. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint F.
- [x] See who or what started an Actions run.
      Where: Actions → Run. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint F.
- [x] Follow an agent’s test run and see when the agent is waiting for tests.
      Where: Actions → Test runs, Agent thread. When: Stage 2, part 11, [The testing client](specs/2026-12-02-testing-client-design.md).
- [x] Inspect the suites and parts of a test run, their machines, durations, test counts, and failures.
      Where: Actions → Test runs, Repository → Tests. When: Stage 2, part 11, [The testing client](specs/2026-12-02-testing-client-design.md). The run marks uncommitted changes, missing runners, and tests that pass when rerun alone.
- [x] Open an action definition in Files.
      Where: Actions → Actions. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint F.
- [x] Browse workflow definitions, their scope, and their phase and block diagrams.
      Where: Settings → Workflows. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint D.
- [ ] See the server's shipped default build loop in sample mode.
      Where: Settings → Workflows. When: open since 2026-12-06 (issue 2056).
- [x] Copy a workflow or an agent profile as a global one or as a repository's own.
      Where: Workflows → Copy to…. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint D.
- [x] Add, rename, reorder, or remove phases and blocks, and set each block’s agent and steps.
      Where: Workflows → Phase, Block. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint D.
- [x] Add or remove moves and their conditions between workflow blocks.
      Where: Workflows → Moves from this block, Add a move. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint D.
- [x] Edit a workflow’s settings and see validation errors before saving.
      Where: Workflows → Settings. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint D.
- [x] Save a workflow version, discard edits, or restore a past version.
      Where: Workflows → History. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint D.
- [x] Retire a workflow or an agent profile, so that new runs use the version before it.
      Where: Workflows. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint D.
- [x] Add and edit an agent profile: its purpose, prompt, tools and permissions.
      Where: Workflows → Agents. Since 2026-12-24.
- [x] Approve or reject a definition that a repository's commit changes, with the difference shown.
      Where: Workflows → Waiting for you. Since 2026-12-24.
- [x] Revoke a version, with the number of agents that stop shown first.
      Where: Workflows → History. Since 2026-12-24.
- [x] Set the agents of a workflow, what each may start, delegate, receive and approve, and its limits.
      Where: Workflows → Agents tab. Since 2026-12-24.
- [x] Set the steps of a workflow and the actions that each needs, and see which step its agent cannot do.
      Where: Workflows → Steps tab. Since 2026-12-24.
- [x] See a project's run: its steps, its agents against their limits, and the starts that wait with their reasons.
      Where: Project → Status. Since 2026-12-24.
- [x] Accept or refuse a step, start it again, and cancel a waiting start.
      Where: Project → Status. Since 2026-12-24.
- [x] Create a project without a repository and choose its workflow.
      Where: New project. Since 2026-12-24.

## Design, mockups, and previews

- [x] See mockup thumbnails, revisions, approval status, and unseen changes.
      Where: Design → Screens. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint H.
- [x] See which projects are changing a screen in the repository’s main design.
      Where: Repository → Design → Screens. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint H.
- [x] Open a mockup, step through screens, and compare phone and desktop views.
      Where: Design → Screens → Screen. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint H.
- [x] Pan, zoom, or fit a mockup, flow, or design sheet on the canvas.
      Where: Design → Screens, Design file. When: works in the browser, needs no server.
- [x] Read comments and send feedback on a mockup or the whole design.
      Where: Design → Comments, Request changes. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint H.
- [x] Approve a screen or approve the whole design and advance to planning.
      Where: Design → Screens. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint H. Since 2026-12-06, the shipped workflow requires the lead to record whether screens change before planning a sprint (issue 2030). If screens change, planning waits for the owner's approval of the design.
- [x] Open a mockup or the repository design file in OpenPencil.
      Where: Design → Screen, Design file. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint H. A project’s editor needs a design file in the recorded mockups.
- [x] Compare previous and revised mockups and mark changes as seen.
      Where: Design → Changes. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint H.
- [x] See mockup components, their visual examples, and the screens that use them.
      Where: Design → Components. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint H.
- [x] Filter mockup fields by schema match and see sample values and usage.
      Where: Design → Data. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint H.
- [x] Create a repository design file and see its path and last change.
      Where: Design → Design file. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint H. The button asks the repository agent to create, commit and record the file.
- [x] Browse screen flows and inspect frames for different product states.
      Where: Design → Design file → Screens. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint H. Real since commit a93b0603, checked by the paired checks and the real-server browser checks on 2026-12-03.
- [x] Browse component variants and compare design values with the website’s palette, type, space, shape, motion, and icons.
      Where: Design → Design file → Components, Palette. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint H.
- [x] Choose a preview and see its state, command, branch, machine, port, or error.
      Where: Design → Browser. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint G.
- [x] Start or stop a product preview.
      Where: Design → Browser. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint G.
- [x] View a running preview in a frame, reload it, or open it in a new tab when available.
      Where: Design → Browser. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint G.
- [x] Switch the preview between Phone, Tablet, and Full sizes.
      Where: Design → Browser. When: works in the browser, needs no server.
- [x] Toggle the element picker.
      Where: Design → Browser → Pick an element. When: works in the browser, needs no server.
- [x] Refresh or open a recorded design and its editor.
      Where: Design → Refresh the design, Edit design. When: The real-server browser check on 2026-12-04 read a newer recorded revision after refresh. The packaged OpenPencil check opened the editor, saved changes, and displayed the refusal of a stale save.

## Files

- [x] Choose a worktree and browse or search its files and folders.
      Where: Project or repository → Files. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] See changed, unsaved, read-only, and offline states for files.
      Where: Files. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] Open text or images and see file metadata or the binary-file notice.
      Where: Files → Open file. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] Open a file at a line from a link, with the line scrolled into view and marked.
      Where: Files, by the address `files?checkout=<checkout>&f=<path>&line=<number>`. When: Architecture, 2026-12-15. Works in the browser on top of the line above, and needs no new call. The unit test `src/client/ui/test/files-line.test.ts` and the specification `src/client/ui/e2e/architecture-graph.spec.ts` check it.
- [x] Edit and save a text file in a writable checkout.
      Where: Files → Open file. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] Commit a saved changed file with a commit message.
      Where: Files → Commit. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] Create a file or folder, rename or move it, or delete it in a writable checkout.
      Where: Files → More. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] See both versions when a file save is refused because the file changed after it was opened.
      Where: Files → Open file. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] Wrap long lines or copy a file’s path.
      Where: Files → More. When: works in the browser, needs no server.
- [x] Go from a changed file to Git.
      Where: Files → Open in Git. When: works in the browser, needs no server.
- [x] Request a file download.
      Where: Files → More → Download. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] Set or remove a Personal or Scratch label on a file or folder and see it across the repository’s checkouts.
      Where: Files → More. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint J. A tracked path shows its Git warning.
- [x] Browse archived Scratch files by checkout and restore one to its original path.
      Where: Files → Scratch archive. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint J.

## Git

- [x] Choose a checkout and see its branch, machine, owner, and ahead or behind counts.
      Where: Project or repository → Git. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] See whether a project branch is merged and how the merge was delivered.
      Where: Git. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A. Real since commit a93b0603, checked by the paired checks and the real-server browser checks on 2026-12-03.
- [x] See staged and unstaged changes, file status, and line counts.
      Where: Git → Changes. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] Read changed lines in unified or split view.
      Where: Git → Changes, History. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] Stage or unstage one file or all files.
      Where: Git → Changes. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] Discard one file’s unstaged changes or all unstaged changes.
      Where: Git → Changes. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] Generate a commit message from staged changes or enter one yourself, then commit.
      Where: Git → Changes. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprints A and B. Sprint A commits the staged change. Sprint B generates the message.
- [x] Inspect commit history, authors, refs, changed files, and diffs.
      Where: Git → History. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] Copy a commit hash.
      Where: Git → History. When: works in the browser, needs no server.
- [x] Update a worktree from its base branch.
      Where: Git → Update from base. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] Integrate a team branch into its parent and see any blockers.
      Where: Git → Integrate. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] See conflicted files and compare your version, the base, their version, and the result.
      Where: Git → Conflicts. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] Choose a resolution for a conflict, mark a file resolved, then continue or abort the merge.
      Where: Git → Conflicts. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint A.
- [x] Prepare a project merge review with test, review, and change evidence.
      Where: Git → Review merge. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint F.
- [x] Refresh Git data or fetch, pull, and push a worktree.
      Where: Git. When: Real since 2026-12-04. The worktree controls refresh local data and run Git on the machine with its own credentials. The paired checks `TestFinalGapsG6GitMachineBrowser`, `TestFinalGapsG6GitRemote` and `TestFinalGapsG6GitRemoteConfiguredLocalFetch` passed with the real runner and server. The browser pushed to a remote whose hook refused the branch, and the page showed the remote's message.

## Terminals

- [x] Open or close a terminal beside the project or repository, or choose a repository or machine elsewhere.
      Where: Navigation → Terminal, Open a terminal in. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint C.
- [x] Create, switch, rename, or close terminal sessions in available worktrees.
      Where: Terminal → Terminal sessions. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint C.
- [x] See the shell prompt, directory, branch, running command, and output.
      Where: Terminal. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint C. The terminal displays the shell prompt and output. The status bar shows the directory, branch, and running command when the shell reports them. The paired check `TestFinalGapsG11OwnerTerminalBrowser` passed on 2026-12-04 with the real runner, server, Bash and browser.
- [x] Run sample shell, file, Git, harness, and test commands and interrupt a running command.
      Where: Terminal. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint C. The panel runs the machine’s real shell. Available commands depend on that machine.
- [x] Use command history, completion, clipboard input, and phone keys.
      Where: Terminal → Extra keys. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint C. History and completion come from the machine’s shell.
- [x] Open and edit a sample file in the simulated terminal editor.
      Where: Terminal. When: sample mode only, by design. A real terminal runs the machine’s installed editors, so the simulated editor stays in sample mode (decided 2026-12-03).
- [x] Paste a command from an agent’s message into the project terminal.
      Where: Project lead, Agent thread, Terminal. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint C.
- [x] Change terminal text size, copy output, or clear scrollback.
      Where: Terminal. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint C.
- [x] Reconnect to an owner-opened shell, or take over its input from another page.
      Where: Terminal. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint C. The owner-shell browser spec checks the claim and reconnection.
- [x] Type into an agent’s terminal as soon as it attaches and see a refusal on its error line.
      Where: Terminal, on an agent’s session. When: [The interactive parity design](specs/2026-12-04-interactive-parity-design.md), item X5. The browser spec checks direct input and the refusal. Since 2026-12-06, the interactive terminal pauses before the final Return of a batch of text or text followed by edit keys, so the line submits (issue 2072).
- [x] Change an agent’s run mode and see the progress or the cause of an error.
      Where: Terminal → Agent sessions, or the bar of the agent’s terminal. When: [The interactive parity design](specs/2026-12-04-interactive-parity-design.md), item X5. The browser spec checks both confirmations, the changing state, and the retry after an error.

## Messages and posts

- [x] Browse lead and team channels and direct messages, including unread, private, and waiting indicators.
      Where: Status → Message board → Channels. When: After the move: teams, tasks and the build loop. Real since 2026-12-01 (commit 9ee234a0, item s1-loop-A-W2). A private mark has no case on a server, since need-to-know visibility is left for the owner (see Project Settings).
- [x] See posts across channels that are still waiting for a reply.
      Where: Message board → Waiting for a reply. When: After the move: teams, tasks and the build loop. Real since 2026-12-01 (commit 9ee234a0, item s1-loop-A-W2).
- [x] See channel membership and open a member’s conversation.
      Where: Message board → Channel. When: After the move: teams, tasks and the build loop. Real since 2026-12-01 (commit 9ee234a0, item s1-loop-A-W2).
- [x] Search posts and filter by kind or author.
      Where: Message board. When: After the move: teams, tasks and the build loop. Real since 2026-12-01 (commit 9ee234a0, item s1-loop-A-W2).
- [x] Read a post’s recipients, status, and linked task or request, or open its author’s conversation.
      Where: Message board → Post. When: After the move: teams, tasks and the build loop. Real since 2026-12-01 (commit 9ee234a0, item s1-loop-A-W2).
- [x] Write a post, select a kind and recipients, and say whether it needs a reply.
      Where: Message board → Post. When: After the move: teams, tasks and the build loop. Real since 2026-12-01 (commit 9ee234a0, item s1-loop-A-W2).
- [x] Open a post’s thread, write a reply, and follow direct links to posts.
      Where: Message board → Thread. When: After the move: teams, tasks and the build loop. Real since 2026-12-01 (commit 9ee234a0, item s1-loop-A-W2).
- [x] Mark a post answered or reopen a manually closed post.
      Where: Message board → Post. When: After the move: teams, tasks and the build loop. Real since 2026-12-01 (commit 9ee234a0, item s1-loop-A-W2).
- [x] Purge a post's text after a confirmation, and see the purge on every open page.
      Where: Message board → Post → Purge post. When: issue 326, real since 2026-12-05. The paired check `TestPartThreeAPurgePost` proves the purge through the real server and runner. The text that an agent itself read stays in that agent's transcript (issue 326).

## Architecture

The owner decided on 2026-12-15 that Architecture is built into Studio and opens on demand.
The lines of this section replace the three lines of the older map, which drew a list of components from one scan.
The design is [Architecture opens on demand](specs/2026-12-15-architecture-agent.md).
The browser specifications `src/client/ui/e2e/architecture-start.spec.ts` and `src/client/ui/e2e/architecture-graph.spec.ts` walk each line that names them against the sample server, on desktop and at the width of a phone.
A line is ticked when the same walk passes against the Go server and a runner.

- [ ] Open Architecture and see, before anything starts, which checkout the analysis reads, how many files it holds and what it costs with and without the agent.
      Where: Project or repository → Design → Architecture. When: Architecture, 2026-12-15. No other page asks the server about Architecture, and opening the page only follows the saved state.
- [ ] Start an analysis with the agent or as a scan only, and follow its stages and the files read.
      Where: Design → Architecture → Start. When: Architecture, 2026-12-15. A reload returns to the same job, and a second Start is answered with the running job.
- [ ] Cancel a running analysis, read why an analysis failed, and try again.
      Where: Design → Architecture → Cancel or Retry. When: Architecture, 2026-12-15.
- [ ] Read the system view: the areas, the processes they run in, the stores and the outside services, and which links were observed, stated by the agent, or cross a process boundary.
      Where: Design → Architecture. When: Architecture, 2026-12-15. A saved graph opens again without a new job.
- [ ] Go from the system into an area, a folder, a file and its definitions, and back by the breadcrumbs and Up.
      Where: Design → Architecture → Card. When: Architecture, 2026-12-15. The address keeps the place through a reload.
- [ ] Use the board with the keyboard alone: move between cards, open one, read its details, go up, search and ask.
      Where: Design → Architecture. When: Architecture, 2026-12-15.
- [ ] Read the details of a card or of a link, with the evidence in the source for each statement.
      Where: Design → Architecture → Card or link. When: Architecture, 2026-12-15.
- [ ] Open a line of evidence in the Files view, at its line.
      Where: Design → Architecture → Details → Evidence. When: Architecture, 2026-12-15.
- [ ] Take the guided tour, and play a flow step by step, with the steps that cross a process boundary named.
      Where: Design → Architecture → Start here or Flows. When: Architecture, 2026-12-15.
- [ ] Search the map, filter the kinds of link and the statuses, and trace a path between two items.
      Where: Design → Architecture → Search, Filters or Flows. When: Architecture, 2026-12-15. The specifications walk the search. The filters and the traced path are checked in the tests of the sample server only.
- [ ] Open the lists of screens, entry points, recent changes, health findings, coverage, history and corrections.
      Where: Design → Architecture → Lists. When: Architecture, 2026-12-15. The specifications walk the recent changes and the health findings.
- [ ] Ask the Architecture agent a question in the dedicated conversation beside the board, and see its answer marked on the board.
      Where: Design → Architecture → Ask. When: Architecture, 2026-12-15. The conversation is not in the ordinary list of chats.
- [ ] See that the checkout changed since the graph was drawn, list the changed files, and refresh while the saved graph stays readable.
      Where: Design → Architecture → Refresh. When: Architecture, 2026-12-15.
- [ ] Keep reading the graph while the runner that holds the checkout is offline.
      Where: Design → Architecture. When: Architecture, 2026-12-15. The refresh says why it cannot start.
- [ ] Read a large area in pages of cards, with the users of a much-used item counted and not all drawn.
      Where: Design → Architecture → Card. When: Architecture, 2026-12-15.
- [ ] Rename, describe, move or annotate an item, and keep the correction through a refresh.
      Where: Design → Architecture → Details → Correct. When: Architecture, 2026-12-15. Not walked in a browser specification yet.
- [ ] Export the graph as a file.
      Where: Design → Architecture → Export. When: Architecture, 2026-12-15. Not walked in a browser specification yet.
- [x] Focus on the board and leave focus mode with Escape.
      Where: Design → Architecture. When: works in the browser, needs no server.

## Memories

- [x] See a sample memory-file edit in the lead’s tool output.
      Where: Project lead → Tool output. When: the [final gaps design](specs/2026-12-04-final-gaps-design.md). The memory is the repository file `notes/MEMORY.md` in the lead's worktree, and its edit opens in Files. Real since 2026-12-04, checked by the real-server browser check of files and memory (G10).

## Project and service settings

- [x] Change theme, match the operating system theme, or change density and see the preview.
      Where: Settings → Appearance. When: works in the browser, needs no server.
- [x] Set the default workspace folder, permissions, and message visibility for new agents and teams.
      Where: Settings → Defaults. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint I. Real since commit a93b0603, checked by the paired checks and the real-server browser checks on 2026-12-03.
- [x] Set the default policy for removing agent credits from merges.
      Where: Settings → Defaults. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint B.
- [x] Configure the web page, listening port, and connection check-in interval.
      Where: Settings → Remote access. When: Real since 2026-12-04. The website availability and listening port take effect at the next deployment start. The browser uses the new check-in interval when it receives the saved setting.
- [x] See the website's effective listening address and port.
      Where: Settings → Remote access. When: real since 2026-12-06 (issue 2043). The stack listens on loopback by default. The launcher can opt in to local network access.
- [x] Set a public address behind a secure proxy or see port-forwarding instructions.
      Where: Settings → Remote access. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint B.
- [x] Set the project terminal preference for the service.
      Where: Settings → Remote access. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint C.
- [x] Enable stall detection and set when assigned work, workers, or leads count as stalled.
      Where: Settings → Stall watch. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint D.
- [x] Set automatic nudges and the number of stalls before replacing a worker.
      Where: Settings → Stall watch. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint D.
- [x] Set capacity wait and retry limits, crash retries, and idle-team shutdown.
      Where: Settings → Stall watch. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint D. The wait and retries apply after a usage limit.
- [x] Set whether standing permission rules can answer future approvals.
      Where: Settings → Stall watch. When: After the move: permissions, kept by the owner's decision of 2026-12-01. Real since 2026-12-02 (commits 8e9755e5, 4b1b4bd3 and 4363cc16), proven by the paired checks of item s1-perm-X1.
- [x] Set default test-first work, agent review, and review rounds.
      Where: Settings → Workflow. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint D.
- [x] Connect or remove GitHub accounts and see their access and repositories.
      Where: Settings → Connections, Add a repository. When: After the move: repositories in full. Real since 2026-12-02 (item s1-repo-W3). Since 2026-12-06, the GitHub App callback uses the incoming request’s host to accept a continuation from the same plain HTTP website address.
- [x] Choose whose identity appears on pushes and pull requests, with a project override.
      Where: Settings → Connections, Project Settings → General. When: Stage 2, part 9, [The bot identity](specs/2026-12-03-bot-identity-design.md), sprint B. Real since commit e3178820 and a93b0603, checked by the paired checks and the real-server browser checks on 2026-12-03.
- [x] Choose the model for Git messages and see examples and title constraints.
      Where: Settings → Git messages. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint B. Real since commit a93b0603, checked by the paired checks and the real-server browser checks on 2026-12-03.
- [x] See service version, status, data folder, number of machines, and licence.
      Where: Settings → About. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint B.
- [x] Check for an update or request a service restart.
      Where: Settings → About. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint B.
- [x] Rename a project or change its goal.
      Where: Project Settings → General → Project. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint B.
- [x] See the project branch and folder, then choose its merge target or machine for new runs.
      Where: Project Settings → General → Code. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint I. Real since commit a93b0603, checked by the paired checks and the real-server browser checks on 2026-12-03.
- [x] Set the lead’s subscription, model, and effort.
      Where: Project Settings → Agents. When: Stage 2, part 8, [Extras of a conversation](specs/2026-12-02-conversation-extras-design.md). Real since commit a93b0603, checked by the paired checks and the real-server browser checks on 2026-12-03.
- [x] Change or approve the proposed harness, model, and effort for each kind of work.
      Where: Project Settings → Agents → Models. When: Stage 2, part 10, [Guardrail files and harness settings](specs/2026-12-02-guardrail-files-design.md), sprint B.
- [ ] Verify the approved Models matrix in the guided first run and in service, project and repository Settings.
      Where: Models. The approved design is `design/builds/models-page-handoff.md`, dated 2026-12-13. The coordinator accepted the eight visual corrections, the phone selector correction, and the restored guided heading. The test owner closed issue 2229’s original helper conflict in `0d189bdd`. The ninth browser run passed 47 checks, failed 11 checks, and skipped 16 checks. The sixth builder pass derives layouts directly from fixed width thresholds, retains column nodes during complexity switches, and preserves full model names in spanning Guide cells. Service Settings retains its window breakpoints. The full-screen modal sheet remains dismissible without discarding the draft. The leaving-draft walk must dismiss it before clicking Home, and the repository mark walk must select Low before its direct cell click. Issues 2228 and 2230 await browser verification. Typecheck, all seven frozen helper tests, and three browser-free probes pass on 2026-12-14. Guide cells remain plain content with evidence in their titles and accessible descriptions.
- [x] Edit guardrails, harness documents, and skills at the global, repository, or project level and see the settings supplied by LGTM Studio.
      Where: Settings, Repository settings, Project Settings → Agent files. When: Stage 2, part 10, [Guardrail files and harness settings](specs/2026-12-02-guardrail-files-design.md), sprint A.
- [x] Edit a role’s instructions and set or remove the secrets used by tool servers.
      Where: Settings → Agent files. When: Stage 2, part 10, [Guardrail files and harness settings](specs/2026-12-02-guardrail-files-design.md), sprint A.
- [x] Compare two revisions of an agent files level and restore a revision.
      Where: Agent files → History. When: Stage 2, part 10, [Guardrail files and harness settings](specs/2026-12-02-guardrail-files-design.md), sprint A.
- [x] Read the repository’s instruction file and its changes, then approve or reject the revision.
      Where: Agent files, Needs attention, Open requests (the bell). When: Stage 2, part 10, [Guardrail files and harness settings](specs/2026-12-02-guardrail-files-design.md), sprint A.
- [x] See what an agent received when it started and which settings have changed since then.
      Where: Agent thread → Setup. When: Stage 2, part 10, [Guardrail files and harness settings](specs/2026-12-02-guardrail-files-design.md), sprint A.
- [x] Ask to restart the agents whose setup has changed when they are next idle.
      Where: Agent files → Restart changed agents. When: Stage 2, part 10, [Guardrail files and harness settings](specs/2026-12-02-guardrail-files-design.md), sprint A.
- [x] Add or remove folders that the project’s agents can read.
      Where: Project Settings. When: Stage 2, part 12, [Isolation of agents](specs/2026-12-02-isolation-of-agents-design.md).
- [x] Set the project’s agent permission mode.
      Where: Project Settings → Agents → Permissions. When: After the move: permissions. Since sprint 10, the level of a new lead is chosen in New project, a line of its own. Real since 2026-12-02 (commits 8e9755e5, 4b1b4bd3 and 4363cc16), proven by the paired checks of item s1-perm-X1.
- [x] List a project's standing permission rules and remove one rule.
      Where: Project Settings → Agents → Standing rules. When: real since 2026-12-06 (issue 2028). Requests the rule already answered keep their answers.
- [x] Set when the lead may plan or start work, and see or withdraw an existing grant.
      Where: Project Settings → Agents → Permissions. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint I. Planning and starting work have separate grant settings.
- [x] Delete a team after its agents stop and its tasks move away.
      Where: Project Settings → Agents → Teams. When: After the move: teams, tasks and the build loop, real since 2026-12-02 (commit 690f8925). On a server, the button is on the team's own page under Team.
- [x] Set team-specific need-to-know message visibility.
      Where: Project Settings → Agents → Teams. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint I.
- [x] Archive a project or restore it to the active list.
      Where: Project Settings → General → Archive and delete, All projects. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint B. Stage 1 could archive a finished project. Sprint B adds restore.
- [x] Delete an archived project and its associated work from the visible lists.
      Where: Project Settings → General → Archive and delete. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint B.
- [x] Configure project tests and the commands used for a check and a full run.
      Where: Project Settings → Workflow → Tests. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint F. The check and full run are selected from the repository’s GitHub Actions files. Those files define their commands.
- [x] Schedule the full run at night when the project branch has changed.
      Where: Project Settings → Workflow → Tests. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint F.
- [x] See the approved test definition or the premade settings in use and approve or reject a proposed test definition.
      Where: Repository → Tests. When: Stage 2, part 11, [The testing client](specs/2026-12-02-testing-client-design.md).
- [x] Set a suite or test budget, add exceptions for named tests, or accept a budget proposed after a full run.
      Where: Repository → Tests. When: Stage 2, part 11, [The testing client](specs/2026-12-02-testing-client-design.md).
- [x] Run all tests on the base branch and see the trend of recent full runs by suite.
      Where: Repository → Tests. When: Stage 2, part 11, [The testing client](specs/2026-12-02-testing-client-design.md).
- [x] Configure project agent review and its round and point limits.
      Where: Project Settings → Workflow → Review. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint B.
- [x] Set whether eligible fix sprints merge automatically and whether merges remove agent credits.
      Where: Project Settings → Workflow → Merging. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint B.
- [x] See configured previews and open one in Browser.
      Where: Project Settings → Previews. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint G.
- [x] Add or edit a preview’s name, command, port, and machine.
      Where: Project Settings → Previews. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint G.
- [x] Remove a preview definition.
      Where: Project Settings → Previews. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint G.

## Notifications

- [x] Set up or enable phone notifications through ntfy, manage its token, and send a test.
      Where: Settings → Notifications → ntfy. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint E.
- [x] Set up or enable email notifications, manage mail credentials, and send a test.
      Where: Settings → Notifications → Email. When: Real since 2026-12-04. OpenBao holds the mail credentials. The configured Simple Mail Transfer Protocol server receives the test email.
- [x] Choose the events that trigger notifications.
      Where: Settings → Notifications → Events. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint E.
- [x] Set quiet hours and choose whether urgent alerts bypass them.
      Where: Settings → Notifications → Quiet hours. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint E.
- [x] Retry delivery of a failed notification.
      Where: Settings → Notifications → Recent notifications. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint E.
- [x] See notification delivery history and open related work or mark notifications read.
      Where: Settings → Notifications → Recent notifications. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint E.
- [x] Accept the invitation to set up phone alerts or dismiss it.
      Where: Home, Settings → Notifications. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint E.

## First-run setup and sample controls

- [x] See detected harnesses and sign in to an account or skip this setup step.
      Where: First run → Harnesses. When: Stage 2, part 6, [The server holds every sign-in of a harness](specs/2026-12-02-server-holds-every-sign-in-design.md).
- [x] Choose or enter the first repository folder and see its branch and remote.
      Where: First run → Repository. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint E.
- [x] Enter the first project goal and choose a model for Git messages.
      Where: First run → First project. When: Stage 2, part 9, [The rest of the website](specs/2026-12-02-rest-of-the-website-design.md), sprint E.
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
