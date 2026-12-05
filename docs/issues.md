# LGTM Studio: problems found

This file lists the problems that are still open.
A problem found while working is added here in the same change that finds it, even if it is not fixed.
Closed entries are kept, word for word, in [issues-closed.md](issues-closed.md).
No entry is ever deleted.

## How this file is kept

A new entry takes the next number after the highest number in this file and in `issues-closed.md` together.
The highest number in use on 2026-11-24 was 1630.
An entry stays in this file while it is open, while it waits for the owner, or while its fix is not verified.
An entry is moved to `issues-closed.md` in a cleanup pass, after its "State:" line says where it was fixed.
The entries are in three groups: what blocks the move into LGTM Studio, what belongs to stage 2 and later, and what waits for the owner.
Each group is in number order.

Each entry uses this shape:

```
<two number signs> <number>. <what is wrong, in one line>

Found on <date> by <what>. State: <state>.
<What is wrong now, in two to five sentences.>
What must hold: <the expected behaviour>.
Where: <files, functions or documents>.
It blocks the move, or it does not block the move.
```

A dated note stays in an entry only when it holds a fact that a fixer needs and that the code does not show.
The history of an entry is in Git.

## Blocks the move

Nothing blocks the move.

## Stage 2 and later

Stage 2 is the work after the move, in parts 6 to 12 of `.plans/epics/go-rewrite/epic.md`.
Its designs are the files of 2026-12-02 in `docs/specs/`.

## 134. An out-of-usage account still sends work to its idle agents

Found on 2026-11-01 by the review of unit 6b of the old engine. State: open.
The owner ruled on 2026-11-25 that when one agent hits a usage limit, the idle agents on the same account pause too.
The Go server only refuses new workers on an exhausted account.
The account usage design leaves the agents that already run alone, so an idle agent on that account still takes its next message and spends a turn on the limit.
What must hold: once an account is known to be out of usage, its idle agents and their queued work wait until the account resets.
Where: `src/server/internal/usage/accounts.go`, `src/server/internal/usage/ledger.go`, and the delivery of messages in `src/server/internal/agents/`.
It does not block the move.

## 320. Another local user can hold the website's loopback port while the stack is down

Found on 2026-11-03 while the old client interface was planned. State: open, for the penetration testing sprint.
While the stack is down, another user of the same computer can listen on its loopback port.
A browser then shows that user's page as if it were LGTM Studio.
Hypertext Transfer Protocol Secure (HTTPS) with the server's own certificate would expose such a page, and plain loopback does not.
What must hold: the owner is told of this limit, or the website is reached only over HTTPS.
Where: the listen address in `deploy/Caddyfile` and `src/server/internal/config/`.
It does not block the move.

## 326. A board post cannot be purged

Found on 2026-11-03 while the board was planned. State: open.
A post's text stays on the server for good, also in the message that woke an agent.
A secret posted by mistake therefore cannot be removed.
The owner agreed on 2026-11-25 to a purge, and `docs/features.md` records it under "Purge a board post".
What must hold: the owner can purge a post, and the purge reaches every copy of its text that the server keeps.
Where: `src/server/internal/board/posts.go`.
It does not block the move.

## 516. Grok runs through Cursor only in its Fast mode

Found on 2026-11-06 while an advisory board was set up. State: open, an upstream limit.
Cursor's Agent Client Protocol (ACP) mode offers Grok 4.7 only with `fast=true`, and it refuses the model with Fast off.
The owner allows no fast mode of a model, so no Grok agent can run under LGTM Studio.
The design of part 7 keeps fast models away by its rule 39.
What must hold: a Grok agent runs without Fast, or LGTM Studio offers no Grok through Cursor.
Where: `docs/specs/2026-12-02-cursor-gemini-harnesses-design.md`.
It does not block the move.

## 614. The design file lags the website's tokens

Found on 2026-11-10 while the Design page was built. State: open.
`design/lgtm.fig` has 15 colour variables, and most of the colours it shares with the code were retuned in the code.
It has no type, space, density, shape or motion variables.
Its agent rows show a personal name, against the rule that agents are named by role.
The owner decided on 2026-12-02 that what the website shows is decided, so the file follows the code.
What must hold: the design file holds the website's tokens, and no agent in it has a personal name.
Where: `design/lgtm.fig`, `src/frontend/src/css/tokens.css`, and `FILE_COLORS` in `src/frontend/src/screens/design.tsx`.
It does not block the move.

## 942. The delay before a lead's first reply was never measured end to end

Found on 2026-11-14 by the owner, on the real service. State: open.
The owner's first messages to a Claude Code lead took long enough to look stuck.
On 2026-12-02 the website's share was measured with a loopback server: about 30 milliseconds from the agent's record to the Working row.
The page shows the word Working, a Working row and each tool call while the lead works.
The rest of the delay lies in the client and the harness, and it needs one run with a real Claude Code lead.
What must hold: the time from a sent message to the first visible sign of the answer is measured with a real lead, and a large share of it gets an issue of its own.
Where: the start of a turn in `src/client/internal/runner/`.
It does not block the move.

## 1173. A finished task is not tied to a tested branch head

Found before 2026-11-23, while the old engine's roles were built. State: open.
The Go server accepts a task's finish with an optional commit and checks only that it has the form of a commit hash.
It does not check that the commit is the head of the team's branch with passing checks.
It does not check that a merge leaves out run notes and scratch files.
The role texts ask agents to do both.
What must hold: a task finishes only with a commit that is the tested head of its branch, and a merge holds only product files.
Added on 2026-12-04: the first half is fixed in commit `e784dfb8` on the trial branch. The client names the tree of a finish's commit only when that commit is the head of the worker's checkout (`finishTree` in `src/client/internal/runner/tools_socket.go`), so the server's gate refuses a tested commit that has a later commit above it. The half about a merge that holds only product files is not built, and it waits for the owner's decision.
Where: the finish of a task in `src/server/internal/board/tasks.go`.
It does not block the move.

## 1537. A repository with a checkout cannot be removed

Found on 2026-11-20 in review round 1 of unit s32-workspacesetting. State: open.
`UntrackRepository` removes only a repository with no folder, no project and no running agent.
A repository whose checkout was added stays in the list after its last project is archived.
What must hold: the owner can remove a repository, together with its folders on the machines, once no project uses it.
Added on 2026-12-04: a server change for this entry is built on the branch `wt/ib-contract`, and it is neither committed nor merged. By its builder's report, it removes a repository together with its folder records once the repository has no project, and it leaves the files on the machines. It still refuses a repository that has its own project or a deleted project, it does not look at running previews, terminals, action runs or test runs, and the website has no control for it. The entry waits for two answers of the owner: what it means that no project uses a repository, and what happens to the repository's own project and its agent.
Where: `UntrackRepository` in `src/server/internal/projects/track.go`.
It does not block the move.

## 1547. `design/DESIGN.md` disagrees with the website

Found on 2026-11-20 by the screen reference research. State: open.
The research found thirteen places where `design/DESIGN.md` and the old mock disagree.
They are in the sidebar, the top bar, Home, the first run, New project, the Board, the sprint page, Git, the terminal, the thread, Machines, Service settings and Notifications.
The owner decided on 2026-12-02 that what the website shows is decided, so the document follows the website.
The places were measured against the retired mock, so each needs a look at `src/frontend/`.
What must hold: `design/DESIGN.md` describes what `src/frontend/` shows.
Where: `design/DESIGN.md`.
It does not block the move.

## 1618. The Browser page cannot open a plain address

Found on 2026-11-23 when the Browser page of the Design view was built. State: open.
The owner asked for the Browser page to load a plain address, with no command.
A preview still needs a command, a port and a machine, in the website and in section G of the design of part 9.
What must hold: the Browser page opens an address that the owner types.
Where: `src/frontend/src/screens/browser.tsx`; `docs/specs/2026-12-02-rest-of-the-website-design.md`.
It does not block the move.

## 1623. Adding a repository leaves five points open

Found on 2026-11-24 while adding a repository and the terminal's place were drawn. State: open.
The server reaches GitHub with a personal access token in OpenBao, while the owner preferred a GitHub App on 2026-11-24, and the identity "Me" needs that app's user token.
A link alone does not prove that the chosen machine can reach the repository, because a Secure Shell (SSH) link works only where a key is.
The plus of the folded sidebar still adds a project, and the contract has no word for a machine that only runs the server.
A repository on two machines offers one place for a terminal.
What must hold: GitHub is reached the way the owner chose, a link is checked from the chosen machine, and each repository and machine offers its own places.
Where: `src/contracts/proto/lgtm/v1/connections.proto`; `src/frontend/src/dialogs.tsx` and `app.tsx`.
It does not block the move.

## 1626. A project's screens are not tied to the screens of the main checkout

Found on 2026-11-24 when "Screens" was added to a repository's Design view. State: open, for part 9 of stage 2.
The sample keeps a project's screens and the repository's screens apart, and nothing says how a merge moves a screen from one list to the other.
"Changing in" matches a screen by its identifier, and the contract has no field that ties the two.
The tools above an open screen wrap to two rows at 1000 by 680 pixels.
What must hold: a project's screen names the screen of the main checkout that it changes, and a merge updates the repository's list.
Where: `src/frontend/src/screens/mocks.tsx` and `design.tsx`; the Design part of `docs/specs/2026-12-02-rest-of-the-website-design.md`.
It does not block the move.

## 1627. Repository letters and project codes are not in the contract

Found on 2026-11-24 when identifiers changed to the form "LS-A01-12". State: open.
An identifier holds the repository's letters, the project's code and a number.
The server gives the numbers of sprints and tasks, but the contract has no repository letters and no project code, so the website makes both.
A repository's own sprints and tasks, in the form "LS-12", are not drawn and not in the contract.
What must hold: the server gives each repository its letters and each project its code in order, and a repository can hold sprints of its own.
Where: `src/contracts/proto/lgtm/v1/projects.proto` and `work.proto`; `src/frontend/src/data.ts`.
It does not block the move.

## 1630. The list of harnesses and their install recipes live in the website

Found on 2026-11-24 when the first step of the first run was redrawn. State: open, for parts 6 and 7 of stage 2.
The first run and "Add account" list nine harnesses with install commands that no code runs.
The list belongs to the server, which reads the ACP registry and says what it may install.
Cursor's archive has no checksum and can still be installed.
An account row on the Harnesses page has a coloured left edge and a helper sentence, against the owner's standing rules.
What must hold: the server gives the list of harnesses and their recipes, nothing installs without a checksum, and the rows follow the standing rules.
Where: `src/frontend/src/screens/auth.tsx` and `service.tsx`; `src/frontend/src/harnesses.tsx`.
It does not block the move.

## 1632. Three points of the Go design are open

Found on 2026-11-25 while the design of the Go rewrite was written. State: open.
`WatchMap` and `WatchPreviews` send the whole record or list on each change, while every other `Watch` call sends everything first and then one change at a time.
A client on Windows has no terminal library.
The project has no security document, so nothing tells a person how to report a vulnerability, and the owner writes one when the design has settled.
What must hold: every watch has one shape, the Windows client has a terminal, and a security document exists.
Added on 2026-12-04: the previews watch has the shape of the other watches since commit `d3deafb9` on the trial branch. `WatchPreviews` sends every preview of a place once, and then one saved preview or one removed identifier at a time, each with its feed position. `WatchMap`, the terminal library on Windows and the security document stay open.
Where: `src/contracts/proto/lgtm/v1/map.proto` and `preview.proto`.
It does not block the move.

## 1639. Replacing the server's keys makes every machine join again

Found on 2026-11-26 while the contract of the Go rewrite was planned. State: open.
A machine keeps the server's signing key and the key of its certificate from the moment it joins.
Nothing replaces either key, so every machine has to join again after a change.
What must hold: the owner can replace either key, and the machines follow without joining again.
Where: `src/server/internal/machines/tokens.go`.
It does not block the move.

## 1642. Two live copies of one machine's state confuse the server

Found on 2026-11-26 in the third review round of the contract plan. State: open.
If a machine's state folder is copied and both copies run, both send events under the same numbers.
The server's acknowledgement of one copy's report can make the other copy forget a different report.
Nothing detects a second copy.
What must hold: an acknowledgement names the report itself, or the server detects a second copy.
Where: `src/server/internal/link/inbox.go`.
It does not block the move.

## 1646. Limits of the client's installer

Found on 2026-11-26 by the second review round of the plan `go-s3-stack-client`. State: open.
The installer cannot join a machine again after a removal, a changed port, a restore or another stack on the same port, so the owner does it by hand.
Two runs at the same time by one user can join twice, and both write the service file.
The installer checks no owner and no mode of the parent folders of the program, the service unit and the launch agent.
What must hold: the installer joins again by itself, runs once at a time, and checks the folders it writes into.
Added on 2026-12-04: two of the three points are fixed in commit `315ebb1b` on the trial branch. The installer takes a lock in the installing user's home folder, so one install or removal runs at a time, and it refuses an installation folder that is a link, belongs to another account or can be written by others. Joining again by itself stays open, and issue 1926 lists the limits of the new lock and of the new folder check.
Where: `deploy/install-client.sh`.
It does not block the move.

## 1653. The macOS installer has not run on a Mac

Found on 2026-11-26 by the review of item 3 of the plan `go-s3-stack-client`. State: open.
The macOS branch of the installer ran only on Linux with stand-ins, and its tests use only GNU tools.
The process type `Background` may slow the harnesses that the client starts, and `Standard` is the likely choice.
The installer does not wait for the old launch agent to stop before it loads the new one, which needs the behaviour of `launchctl bootout` on a Mac.
What must hold: the installer passes its checks on a real Mac.
Where: `deploy/install-client.sh`; `deploy/dev.lgtmstudio.client.plist`; `deploy/test/installer.sh`.
It does not block the move.

## 1661. "Add machine" shows a build from a checkout

Found on 2026-11-26 when Machines was opened against the Go server. State: open.
Step 1 of "Add machine" shows a `go build` command that needs a checkout of the repository, because no installer exists for another machine.
Step 2 shows the right `lgtm-client join` command.
What must hold: step 1 shows an installer that runs on a machine without a checkout.
Where: `src/frontend/src/screens/service.tsx`; `deploy/install-client.sh`.
It does not block the move.

## 1670. The output filter does not know a Claude Code sign-in in the macOS keychain

Found on 2026-11-27 in the second review round of the design for running an agent. State: open, for part 6 of stage 2.
The client's output filter knows the client's own secrets and the sign-in files of Claude Code and Codex in the home folder.
On macOS Claude Code keeps its sign-in in the keychain, which the filter does not read.
An agent that prints that value sends it into the thread on the owner's server.
Part 6 gives the filter every token that the server hands out, but not the owner's own keychain value.
What must hold: no sign-in value of a harness leaves the machine.
Where: `runnerSignInSource` in `src/client/internal/app/client.go`; `src/client/internal/link/filter.go`.
It does not block the move.

## 1671. A harness process that leaves its process group outlives the agent

Found on 2026-11-27 while the design for running an agent was rewritten. State: open, for part 12 of stage 2.
The client ends an agent's whole process group, and a process that moves into another group or session is not ended.
The client's service units leave an agent's processes running at a stop, by the survival design, so the service manager does not help.
A process namespace of the agent's own would end such a process on Linux, and macOS has none.
What must hold: ending an agent ends every process it started.
Where: `src/client/internal/runner/guard.go`; `docs/specs/2026-12-02-isolation-of-agents-design.md`.
It does not block the move.

## 1677. A path typed into "Add repository" is stored before any filter sees it

Found on 2026-11-27 in the review of the plan `go-s4-server-projects`. State: open, a security limit.
The website sends the path to the server, which stores it in the folder operation and the waiting command before the client's filter sees it.
A credential pasted into the field by mistake stays until the operation is retired, one day after it settles.
What must hold: such a credential is kept no longer than the operation needs it, and never reaches a log or a watch.
Where: `src/server/internal/projects/operations.go`.
It does not block the move.

## 1685. Git can read outside a checkout while the client checks it

Found on 2026-11-27 in the reviews of items 4 and 5 of the plan `go-s4-client-folders`. State: open, a security limit.
The client checks a checkout's object folder before Git runs, so a change between the check and Git's reads is not seen.
A checkout that changes while Git compares its tracked files can make Git read a file that was not checked.
A Git folder that a checkout names is checked against its main repository only for a linked worktree, and not for a `.git` link, a separate Git folder or a submodule.
One repair covers all of this: Git reads a private copy that the client filled, or runs inside a boundary of the operating system, as part 12 plans.
What must hold: the client and its Git processes read no file outside a checkout and its own Git folders.
Where: `checkObjectFolder`, `checkoutView.prepare` and `checkoutDirectories` in `src/client/internal/folders/checkout.go`; `src/client/internal/folders/status.go`.
It does not block the move.
Note: what proves that a Git folder belongs to a checkout is a choice. Git writes a link back only for a linked worktree and for a submodule that `git submodule add` made, so a check by that link would refuse `git init --separate-git-dir` and the status fixture `statusSubmodule`.

## 1715. Nothing says what a machine shows when its event numbers are used up

Found on 2026-11-28 in the fold of the plan `go-hist-contract`. State: open.
The highest event number is 2^63 − 1, and a client that reaches it stops.
Honest work does not reach it, but a raised mark can.
The website gives such a machine no state.
What must hold: the website says what happened to such a machine, and removing and joining it again stays the way out.
Where: `src/client/internal/link/`; the Machines page.
It does not block the move.

## 1717. Two limits of the server's history reset

Found on 2026-11-28 in the fold of the plan `go-hist-server`. State: open.
The log line of a reset is written after the write is confirmed, so when the database commits and its answer is lost, the line is missing for good.
A watch that resumes from an earlier position gets a machine's failed-request list as it is now.
An entry that came and went while a page was away is never shown on that page.
What must hold: a reset can be found afterwards from the command records that ended as `history_restored`.
Where: `src/server/internal/link/handshake.go`; the machine record in `src/server/internal/machines/`.
It does not block the move.

## 1718. A folder replaced at the same path is not noticed before a lead starts

Found on 2026-11-28 in the review of the plan `go-s5-contract`. State: open.
The client keeps no record of an attachment, and a start carries only the resolved path and the first commit.
A folder deleted and made again at the same path from a clone with the same first commit passes.
A device and inode number do not prove identity, because a file system can give them to a new folder.
What must hold: a lead starts only in the folder that was attached, or the start is refused because the folder changed.
Where: `FolderFacts` and `StartAgent` in `src/contracts/proto/lgtm/link/v1/`; `src/client/internal/folders/`; `src/client/internal/runner/`.
It does not block the move.

## 1772. Some server sentences still instruct the person

Found on 2026-11-28 by the review of items 4 and 6 of the plan `go-s5-server-agents`. State: open.
Screen texts are statements, by the owner's decision of 2026-11-20.
"The change feed is unavailable, try again." and "The watch authorization check is unavailable, try again." still instruct, and so does "The server could not issue a session, retry sign-in."
Four refusals of Join end with "Make a new one." or "Make a new token."
"Sign in to continue." is used in about a dozen places and waits for one decision of the owner.
What must hold: every sentence of the server is a statement.
Where: `src/server/internal/store/read_feed.go`; `src/server/internal/watch/watch.go`; `src/server/internal/api/session_check.go`; `src/server/internal/auth/sessions.go`; `src/server/internal/machines/join.go`.
It does not block the move.

## 1811. A Mac's client cannot use a Claude Code sign-in made over a remote shell

Found on 2026-11-29 by the adapter preflight on the macOS host. State: open, for part 6 of stage 2.
A sign-in made over a remote shell writes a credentials file, while Claude Code under the client's LaunchAgent reads the keychain.
A lead on that Mac therefore ends signed out.
A sign-in works when the login keychain is unlocked first in the same shell with `security unlock-keychain`.
Part 6 has the server hand each machine its sign-in, which ends this.
What must hold: a lead on a Mac runs without a sign-in made on that Mac.
Where: `deploy/README.md`; `docs/specs/2026-12-02-server-holds-every-sign-in-design.md`.
It does not block the move.

## 1813. 654 texts are not in the text catalog

Found on 2026-11-29 by the first run of `scripts/texts-extract.mjs`. State: open.
Every text is right on screen, but a second language would leave these texts in English.
They are about 550 single words and grouped strings, 39 messages of thrown errors, 36 server sentences that the website compares, 18 texts with two counts or plurals, and 88 entries with a leading or trailing space.
`node scripts/texts-extract.mjs --dry-run --report <file>` lists each with its file and line.
What must hold: before a second language starts, every text that a person reads is in the catalog, and the website picks a server's sentence by a reason code.
Where: `src/frontend/src/texts/`; `src/frontend/src/server/agent-copy.ts`.
It does not block the move.

## 1827. On macOS, a process of the same agent can rejoin its group after the proof that the group is gone

Found on 2026-11-30 by the third review of the macOS guard. State: open, for part 12 of stage 2 and the penetration testing sprint.
Each agent runs in a keeper that leads a session of its own, so no process of the client or of another agent can join the agent's group.
A process of the same agent that left its group can still call `setpgid` to join it while it has a member.
If the last member is reaped in between, the probe can find the group gone, and the pending join then puts a live process into it after the proof.
What must hold: the proof that a group is gone rests on an answer after which no process can join it.
Where: `terminateAfterReap` in `src/client/internal/runner/guard.go`.
It does not block the move.

## 1840. A termination case of the paired checks timed out once under load

Found on 2026-11-30 in one of three runs of the smoke check C12. State: open, not examined.
`TestSprintFiveTermination/CancelIgnoredWhileFull` failed once after 55.5 seconds, waiting for the marker `prefix-written`.
Another pool ran on the same machine at the time.
By the owner's rule of 2026-11-30, a single failure under load is recorded and not chased.
What must hold: a second failure of this case is examined, and its cause gets an issue of its own.
Added on 2026-12-04: another case of the same test, `TestSprintFiveTermination/StopOffline`, timed out once while the load average of the host was above 100. By the same rule it was recorded and not examined.
Where: `src/linktest/sprint_five_lifecycle_test.go`.
It does not block the move.

## 1843. A browser case of a growing transcript failed once on the phone

Found on 2026-11-30 in one of two runs of the browser suite. State: open, not examined.
"Grow the last item while the reader is above the end" failed once on the phone project.
The reader's distance from the end was 0 after the case scrolled the transcript to the middle, where the case expects more than 200 pixels.
What must hold: a second failure of this case is examined, and its cause gets an issue of its own.
Where: `src/frontend/e2e/agent-transcript.spec.ts`, before line 347.
It does not block the move.

## 1844. The harness scan's trust check can be passed by a hostile process

Found on 2026-11-30 by the review of the repair of issue 1834. State: open, for the penetration testing sprint.
The scan checks a harness program and not the helpers it calls, and a path is checked and then run by a new lookup.
The check reads permission bits and not access control lists, and on macOS it misses group members held in a directory service or in nested groups.
The exemption of `~/.nvm` also covers the target of its link.
Each case needs someone who can already write in the user's own folders or change the machine's accounts.
What must hold: the scan runs only programs that it checked, as it checked them.
Where: `src/client/internal/harness/trust.go`, `scan.go` and `accounts*.go`.
It does not block the move.

## 1893. No paired check proves that the wake of a post waits for an agent that cannot receive it

Found on 2026-12-02 by the fix of the second conformance review of teams, tasks and the build loop (finding M2). State: open.
The wake of a post now waits in the queue of notices when its agent cannot receive a message, and the server delivers it once the agent can.
The unit test `TestWakeWaitsForTheAgent` in `src/server/internal/agents/post_wake_waits_test.go` proves this against a scripted machine.
No check in `src/linktest/` proves it with the real server and client, because the fix could not edit that suite.
What must hold: a paired check in which the owner answers a worker's question while the stand-in's client is disconnected, and the worker's next turn begins with the answer after the client reconnects.
Where: `src/linktest/part_three_a_posts_test.go`; `WakeAgent` in `src/server/internal/agents/worker_tools.go`.
It does not block the move.

## 1894. A new project enters 1 Define only at the first write that needs its phase

Found on 2026-12-02 by the second conformance review of teams, tasks and the build loop (finding m1). State: open.
The Board makes a project's stage lazily, in `ensureStage`, at the lead's first `write_end_result`, `plan_sprint` or `move_project`, or at an owner's action on the project.
The lead's first turn therefore runs without the steps of 1 Define, and the Status view shows no phase for a new project.
A fix that makes the stage in the write that creates a work project was built and tested on 2026-12-02 and then withdrawn.
With it, every new lead receives the message with the steps of 1 Define right after its goal, and 16 paired checks in `src/linktest/` failed that pass without it, because they expect the goal to be a new lead's only message.
Among them, U4 of account usage expects the first turns to count outside a known stage.
What must hold: a project enters the first project phase of its workflow when it is created, and its lead hears that phase's steps in its first turn.
Where: `ensureStage` in `src/server/internal/board/stages.go`; `saveProjectAndStart` in `src/server/internal/projects/create_project.go`; the paired checks of sprints 4 to 9, survival and account usage in `src/linktest/`.
It does not block the move.

## 1906. The server stores nothing that an interactive agent says or does

Found on 2026-12-04 by reading the client and the server. State: open, in build as item X1 of `docs/specs/2026-12-04-interactive-parity-design.md`.
The interactive keeper reports the program's state and the end of a turn that it typed, and nothing else.
No message, tool call, change of files or answer of the agent reaches the thread.
A lead's notice of an interactive worker's finished turn therefore carries no answer.
The context use and the usage of a turn are not reported either.
What must hold: the keeper reads the program's transcript file, whose place the preflight recorded, and reports a turn's items through the same screening as the Agent Client Protocol path.
Where: `finishTurn` and `observe` in `src/client/internal/runner/interactive_session.go`, and `LastAnswer` in `src/server/internal/agents/workers.go`.
It does not block the move.

## 1907. The stall watch counts an interactive agent as silent

Found on 2026-12-04 by reading the server. State: open, not observed in a run, in build as items X1 and X3 of `docs/specs/2026-12-04-interactive-parity-design.md`.
The time of an agent's last output changes only when output of its thread is stored.
An interactive agent stores none, so the watch sees a working interactive worker as silent for its whole turn.
The watch then wakes the worker, tells its lead, and can stop and replace it.
What must hold: an interactive agent is stalled when it works, its transcript and its hooks have been still for the stall time, and it does not wait at a dialog.
Where: `last_output_at` in `src/server/internal/agents/output.go` and the sweep in `src/server/internal/agents/stall_watch.go`.
It does not block the move.

## 1908. A permission prompt of an interactive agent is seen only in its terminal

Found on 2026-12-04 by reading the client. State: open, in build as items X2 and X3 of `docs/specs/2026-12-04-interactive-parity-design.md`.
The native program asks for permission on its own screen.
The keeper installs five hooks, and none of them reports a permission prompt.
The server therefore makes no request card, no notification and no answer by a standing rule, and the agent stays working.
A page watches the terminal read-only, so the owner must take the agent over to answer.
The commands that answer a request, set the level, set the model, compact and steer are refused as unsupported for an interactive start.
What must hold: the keeper reports the program's permission prompt as a request, and the owner's, a rule's or a lead's answer reaches the program.
Issue 1904 depends on this for interactive workers.
Where: `claudeNativeHooks` in `src/client/internal/runner/interactive.go` and `admitNative` in `src/client/internal/runner/interactive_session.go`.
It does not block the move.

## 1909. The hooks of an interactive start need `cat` on the search path

Found on 2026-12-04 by the builder of issue 1905, in the paired fixture. State: open, in build as item X2 of `docs/specs/2026-12-04-interactive-parity-design.md`.
The keeper's hooks run `cat` to append the hook's record to a file.
Without `cat` on the program's search path, each hook writes an empty line.
The start then waits in the starting state with no error.
What must hold: the hooks call the client's own program by its full path, and a hook that cannot write its record fails the start with a cause.
Where: `claudeNativeHooks` and `prepareClaudeNative` in `src/client/internal/runner/interactive.go`.
It does not block the move.

## 1912. The interactive mode gives the terminal one holder, and a team cannot mix the modes

Found on 2026-12-04 by the owner's review of the interactive mode. State: open, decided by the owner on 2026-12-04, in build as items X4 and X5 of `docs/specs/2026-12-04-interactive-parity-design.md`. The server half is built as item X4 on 2026-12-04: `ChangeAgentRunMode` replaces the holder, a message or a post reaches an interactive agent without one, a new lead takes the mode of its request, and a new worker starts in the Agent Client Protocol mode. The screens are item X5.
The agent or the owner holds an interactive agent's conversation, and the other side waits.
Posts and messages to an agent that the owner holds are kept back, so a lead that the owner works in hears nothing from its workers.
The run mode of a new agent comes only from the saved setting of its harness, for leads and workers alike.
The owner decided on 2026-12-04 that the run mode is the type of an agent, that a change between the modes is a change of type, and that an interactive lead runs workers in the Agent Client Protocol mode.
What must hold: an interactive agent's terminal always takes the owner's keys, messages reach it without a holder, one call changes the run mode, and the mode of a new lead is chosen where the lead is created.
Added on 2026-12-04: three points of the screens are open after the merges of items X3 and X4. First, the server still gives a page the input of an agent's terminal only after the page calls `TakeOverTerminal`, against rule 9 of the design: `attach` in `src/server/internal/terminals/attach.go` gives the input to the first page only on a terminal that belongs to no agent, so the website claims the terminal with the terminal's own "Take over". The fix is in build as item X5. Second, the screens keep the words of the removed holder: the texts `interactive.take_named`, `interactive.give_back`, `interactive.take_interactive` and `interactive.agent_is_told`, and the unused text `interactive.keep_interactive`, in `src/frontend/src/texts/en.json`. Third, the website does not show the cause of a failed change, the form of a new project offers no run mode, and the mock server has no handler for `ChangeAgentRunMode`. The server's cause "The start in the new run mode failed." is against the owner's wording rule of 2026-11-28, and the branch `wt/ix-mode`, which is not merged, changes the word to "errored".
Where: `AgentControl`, `TakeOverAgent` and `GiveBackAgent` in `src/contracts/proto/lgtm/v1/agents.proto`, `src/server/internal/agents/interactive.go`, and `DefaultRunMode` in `src/server/internal/harnesssettings/interactive.go`.
It does not block the move.

## 1914. The keeper's /exit can join a line that the owner left in the program's input box

Found on 2026-12-04 by the builder of item X4 of `docs/specs/2026-12-04-interactive-parity-design.md`. State: open.
An interactive agent's terminal takes the owner's keys at any time, so the owner can leave text in the program's input box without pressing Enter.
The hooks then still report the program as idle.
The keeper closes the program by typing `/exit` and a carriage return, and it does not clear the input box first.
The program would then read the owner's text with `/exit` after it as a prompt, start a turn and not close.
This holds for a stop of an interactive agent and for a change of its run mode to the Agent Client Protocol mode.
What must hold: the keeper clears the program's input box before it types `/exit`, with the key that Claude Code's own program uses for that, and the stand-ins of the checks accept that key.
Added on 2026-12-04: the merge of the screen reader of item X3 changed this fault. The keeper now types only into an empty input box (`SubmitIfEmpty` in `typePrompt`, which moved to `src/client/internal/runner/native_screen.go`), so `/exit` no longer joins the owner's line. With unsent text in the box, a stop of the agent waits its grace time and then ends the program's process group. A change to the Agent Client Protocol mode refuses the page's keys first, so the owner cannot clear the box, and after 90 seconds it ends with the outcome NOT_IDLE (`idleLocked` in `interactive_session.go` and `waitIdle` in `native_close.go`). A fix is in build on the branch of the change of run mode: a change needs only that no turn is open, and the unsent text is discarded with the program. The orchestrating session chose this on 2026-12-04, and the owner has not confirmed it.
Where: `close` and `typePrompt` in `src/client/internal/runner/interactive_session.go`, and the stand-ins in `src/client/internal/runner/interactive_keeper_test.go` and `src/linktest/testdata/stand-in/native.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.
Points for a run with the real program, added on 2026-12-04 by the second review of item X4:
- A change to the Agent Client Protocol mode erases the owner's unsent text with Ctrl+U, and with Ctrl+E then Ctrl+U when text stays, before it types `/exit`. Whether this clears a draft of several lines, or one with the cursor in its middle, is not known.
- When the prompt hook of a turn arrives after the keeper typed `/exit`, the keeper leaves the turn alone and reports NOT_IDLE. The typed `/exit` may then sit in the program's input box, or wait as the program's next prompt, and close the program after the turn. What the program does with it is not known.
- Whether `/exit` itself runs the UserPromptSubmit hook is not known. If it does, the keeper takes it for a turn that began, reports NOT_IDLE, and the program then ends by itself with its checkout kept.

## 1920. The built website ships no licence text for the Effect code in its workflow checks

Found on 2026-12-04 by the builder of the website's look, when the website stopped reading the old design mock. State: open.
`src/frontend/assets/workflow-contracts.js` is a generated bundle that holds the parts of Effect that the workflow checks use.
Effect has the licence of the Massachusetts Institute of Technology (MIT), which asks that its copyright notice and its permission notice go with every copy.
The bundle holds no licence text, and the build puts none beside it.
`third_party/effect/LICENSE` holds the text in the repository, and the build context of the website image leaves `third_party/effect/` out.
The two fonts ship their licence files, because `src/frontend/assets/public/fonts/` links to their folders.
What must hold: the built website carries the licence text of Effect, as it carries the licence files of its fonts.
Where: `src/frontend/assets/workflow-contracts.js`; `src/frontend/vite.config.ts`; `deploy/website.Dockerfile.dockerignore`; `NOTICE`.
It does not block the move.

## 1921. A harness scan that finds no change cannot say so

Found on 2026-12-04 by the fix of issue 1675. State: open.
A rescan from Harnesses or Machines acknowledges the request, and then it names each harness that the machine feed shows as added, removed or changed.
The machine's record carries `harnesses_scanned`, which says only that the client has looked for harnesses at some time.
The feed carries no marker for a finished scan.
A scan that changes nothing is therefore the same on the feed as a scan that has not run yet, and the website shows only the acknowledgement.
What must hold: the machine's record says when its last scan finished, and the website says that a scan found no change.
Where: `rescanHarnesses` in `src/frontend/src/harnesses.tsx`; `Client` in `src/contracts/proto/lgtm/v1/clients.proto`.
It does not block the move.

## 1923. Four calls behind a waiting confirmation have no time limit

Found on 2026-12-04 by the fix of issue 1922. State: open.
Restart, the archive of a project, the deletion of a project and the deletion of a workflow send their call with no time limit for the attempt.
While the confirmation waits for its reply, its Cancel button is disabled and the Escape key does nothing.
A server that never answers therefore keeps the dialog pending until the page is loaded again.
What must hold: each of these calls gives up after a time limit, and the dialog then shows the error and takes Cancel again.
Where: `change` in `src/frontend/src/server/settings.ts` and in `src/frontend/src/server/workflows.ts`; `projectCall` in `src/frontend/src/server/sync.ts`; `ConfirmDialog` in `src/frontend/src/ui.tsx`.
It does not block the move.

## 1924. Two deploy checks fail on the base branch

Found on 2026-12-04 by the host run of the deploy checks for issue 1663. State: open, the fix is planned for a builder of the deploy tests.
Both checks fail on the base commit `2014284e` too, so the launcher change of issue 1663 did not cause the failures.
Three cases of `deploy/test/stack-up.sh` expect that the copied root certificate is the only file in the state folder: `up_prints_the_https_address_and_copies_only_the_root`, `up_retries_the_root_copy` and `up_fails_when_the_root_cannot_be_copied`.
`prepare_website_start` in `deploy/up.sh` also writes `website-admin.key` into that folder, so the three cases fail.
`deploy/test/sprint4-compose.sh` fails in its database phase.
`s4_selected_settings` in `deploy/test/sprint4-fixture.sh` requires an empty `LGTM_WEBSITE_ADMIN_FILE`, and the launcher exports that variable.
This pass confirmed both causes by reading, and it did not run the checks.
What must hold: both checks know the website's administration key, and they pass on the base branch.
Where: `deploy/up.sh`; `deploy/test/stack-up.sh`; `deploy/test/sprint4-fixture.sh`; `deploy/test/sprint4-compose.sh`.
It does not block the move.

## 1925. The macOS launch agent restarts a client that refuses its store

Found on 2026-12-04 by the fix of issue 1696. State: open.
A client that refuses its store as unsafe exits with status 78.
The systemd unit on Linux does not restart the client after that status.
The launch agent on macOS sets `KeepAlive` with `SuccessfulExit` false, so it starts the client again after every exit that is not a success, with a pause of 5 seconds.
A client on a Mac therefore still restarts without end until its store file is repaired.
What must hold: the launch agent leaves a client that exited with status 78 stopped.
Where: `deploy/dev.lgtmstudio.client.plist`; `unsafeStoreExitStatus` in `src/client/internal/app/client.go`.
It does not block the move.

## 1926. The installer's lock and its folder check have three limits

Found on 2026-12-04 by the review of the fix of issue 1646. State: open.
The lock is the folder `.lgtm-client-install.lock` in the installing user's home folder, and the installer removes it when it ends.
An installer that the signal KILL ends leaves the lock behind, and every later run is refused until a person removes the folder by hand.
The folder check refuses an ancestor of the installation folder that its group can write.
A home folder with the mode 775 under the user's own private group, which the file mode mask 002 makes, is therefore refused.
On macOS the check reads the mode with `stat -f '%OLp'`, which leaves out the sticky bit.
A sticky ancestor that belongs to root and that others can write is therefore accepted on Linux and refused on macOS.
What must hold: a lock whose installer no longer runs does not block a new run, the check reads the sticky bit on macOS, and the refusal of a folder that only the user's own group can write is decided.
Where: `check_install_folder` and the lock in `deploy/install-client.sh`; `deploy/test/installer.sh`.
It does not block the move.

## 1927. Two leftovers of the launcher's rule for Docker Compose overrides

Found on 2026-12-04 by the review of the fix of issue 1663. State: open.
The launcher refuses another `COMPOSE_FILE` since issue 1663.
The client's installer still runs Docker Compose with the caller's `COMPOSE_FILE` when it looks for the stack.
The launcher skipped a `deploy/.env` that is a folder before that fix.
It now stops with the sentence that the settings cannot be read, which names the quoting in `deploy/.env` as the cause.
What must hold: the installer and the launcher follow one rule for `COMPOSE_FILE`, and the launcher says that a settings file is not a regular file.
Where: `compose` in `deploy/install-client.sh`; `settings_copy` in `deploy/up.sh`.
It does not block the move.

## 1928. Two points of the work of 2026-12-04 for the penetration test

Found on 2026-12-04 by the builders and the reviewers of the interactive hooks and of the lead's answers. State: open, for the penetration testing sprint.
The hook socket of an interactive agent is bound into the agent's sandbox, and the keeper cannot tell the program's hooks from another process of that sandbox.
By the builder's account, such a process can read the token of its start and send forged hook inputs for that start.
A forged prompt hook or stop hook changes the keeper's view of the turn, and a forged permission hook opens a request card.
Such a process cannot reach another start, and it cannot answer a request.
A client that lies about its report is outside the server's checks.
The server tests a lead's allow against the denying rules only on a subject that the client's own report marks as whole, with the field `subject_cut`.
What must hold: the penetration test tries both points, and each confirmed fault gets an issue of its own.
Where: `src/client/internal/runner/native_gate.go`; the hook socket in `src/client/internal/sandbox/`; `wholeSubject` in `src/server/internal/requests/rules.go`; `src/client/internal/runner/requests_classify.go`.
It does not block the move.

## 1929. A turn typed in the terminal can collide with a booked prompt of the keeper

Found on 2026-12-04 by the review of item X1 of `docs/specs/2026-12-04-interactive-parity-design.md`, on a branch that is not merged. State: open, for the work on the waiting state on the server and for item X6.
An interactive agent's terminal has no holder, so the owner can type and send a turn while the keeper holds a booked prompt that it has not submitted yet.
On the trial branch the keeper matches a prompt hook to its booked turn only by the prompt's text, and the booked prompt stays booked until the input box is empty.
The owner's own turn is not reported there at all, which is issue 1906.
On the branch of item X1, which reports the owner's turns, the review found that the booked turn then never ends, and that its prompt later shows a second time as a message of the owner.
This pass could not confirm the second finding on the trial branch, because item X1 is not merged.
What must hold: an owner's turn and a booked prompt each end as one turn, and a prompt shows once, as the message of its sender.
Where: `observe`, `admitNativePrompt` and `deliverNative` in `src/client/internal/runner/interactive_session.go`; the transcript reader of item X1.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 1930. Three small limits left by the website fixes of 2026-12-04

Found on 2026-12-04 by the reviews of the fixes of issues 1619, 1632 and 1897. State: open.
Between two full lists of the previews watch, the website keeps the previews in the order in which they arrived, while the server's list is in the order of their names.
A new preview therefore shows last until the watch opens again.
The check of a picture whose read failed now keeps the picture in view, so no check covers a picture that leaves the view after a failed read and comes back.
`hasTriggerText` reads only the text that is written inside a trigger, so a picker whose shown value comes from a component of its own is not named by that value.
What must hold: the previews are in the order of their names at all times, the return of a picture has a check, and a picker is named by its value however the value is drawn.
Where: `watchPreviews` in `src/frontend/src/server/sync.ts`; `src/frontend/e2e/attachments.spec.ts`; `hasTriggerText` in `src/frontend/src/ui.tsx`.
It does not block the move.

## 1931. The server does nothing with the waiting state of an interactive agent's terminal

Found on 2026-12-04 at the merge of item X3 of `docs/specs/2026-12-04-interactive-parity-design.md`. State: open, queued as the server half of rule 18 of that design.
The keeper reports the terminal state WAITING with the text of the dialog when the program shows a dialog that no hook covers.
The server checks the report and stores the state of the terminal.
It does not store the dialog's text.
It does not show the agent as waiting in its terminal, it does not list the agent for the agent's lead, and it does not count the agent for the owner's notification.
The stall watch does not read the state either, which is the last part of issue 1907.
What must hold: the server keeps the dialog's text and treats a waiting interactive agent as rule 18 says, as issue 1904 describes for a request.
Where: the terminal report in `src/server/internal/link/inbox.go`; `terminal_state` in `src/server/internal/agents/interactive.go`; `src/server/internal/agents/stall_watch.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 1932. Two comments in the server's terminal code describe the removed holder

Found on 2026-12-04 at the merge of item X3 of `docs/specs/2026-12-04-interactive-parity-design.md`. State: open.
The comment above `applyOwnerRevision` says that the function revokes the previous holder when two handoffs arrived between reads.
The comment above `withAgentInput` says what a give-back must revoke.
The change of run mode removed the hand-over and the give-back, and nobody holds an agent's terminal.
What must hold: both comments describe the writer fence of a change of run mode.
Where: `applyOwnerRevision` and `withAgentInput` in `src/server/internal/terminals/agent.go`.
It does not block the move.

## 1933. A check of the owner's shell context failed twice under load

Found on 2026-12-04 in two runs of the client's tests by the builder of item X3, while other builders loaded the host. State: open, not examined.
`TestOwnerShellContextComesFromTheShellAndReplays/bash` failed in both runs.
What the case waited for was not recorded.
By the owner's rule of 2026-11-30, a failure under load is recorded and not chased.
What must hold: a failure of this case on a quiet host is examined, and its cause gets an issue of its own.
Where: `src/client/internal/terminal/context_test.go`.
It does not block the move.

## 1934. Three small limits of the fixes of issues 940, 1567 and 1737

Found on 2026-12-04 by the review of those fixes. State: open.
The name of a new project ends at the first full stop that a space follows, so a goal with an abbreviation such as "e.g." is cut inside its first sentence.
The server lifts the background and the impact of a question only from paragraphs that begin with the plain labels `Background:` and `Impact:`, so a label in bold Markdown stays in the question's text.
The trigger that keeps a removed machine's name stands on the table of the Machines part, and migration 0013 of the Projects part makes it only when that table exists at that moment.
A database in which the Projects part migrates first has no trigger, and nothing reports that.
What must hold: an abbreviation does not end a project's name, a label in bold is read, and the trigger does not depend on the order of two parts' migrations.
Where: `nameFromProjectGoal` in `src/server/internal/projects/create_project.go`; `addQuestionContext` in `src/server/internal/requests/question_context.go`; `src/server/internal/projects/migrations/0013_removed_machine_name.sql`.
It does not block the move.

## Waits for the owner

## 194. A message resent after a restart is not marked as a possible repeat

Found on 2026-11-02 while the acceptance suite of the old engine was written. State: waits for the owner.
The owner ruled on 2026-11-25 that a prompt that may be a repeat is marked as such when the transcript cannot prove its delivery, so that the agent does not act twice.
Open default 8 of the full survival design sends such a message again without a mark, because a lost message is worse than a repeat.
No mark exists in the code.
What must hold: the owner chooses between the ruling and the default, and the client follows it.
Where: open default 8 of `docs/specs/2026-12-01-full-survival-design.md`; the resend in `src/client/internal/runner/`.
It does not block the move.

## 272. Codex has no mode that asks before every change

Found on 2026-11-03 in a live check of the old engine. State: waits for the owner.
The Go client maps both "Read only" and "Ask before every change" to Codex's mode `read-only`.
The pinned Codex adapter 2.12.1 gives that mode the approval policy `on-request`, so Codex asks only when its model chooses to, and a write can be refused without a question.
Codex 0.172.0 refuses `approval_policy = "untrusted"`, so no supported setting makes Codex ask before every change.
What must hold: the owner chooses to keep the level for Codex with the meaning "asks when the model requests it", to leave the level out for Codex, or to map it to another mode, and one live check with the pinned adapter proves the choice.
Where: `src/client/internal/runner/harness_profile.go`.
It does not block the move.

## 984. No recording holds a real tool call, permission request or question

Found on 2026-11-15 while issue 945 was fixed. State: waits for the owner's recordings.
The recordings of Claude Code and Codex in `packages/testing/fixtures/` hold only greetings.
The Go tests drive tool calls and permission requests through a stand-in whose messages are constructed, in `TestStageOnePermissions`, `TestSprintSevenTools` and `TestSprintEightCodexTools`.
No test checks what the pinned adapters really send for an edit in several fragments, a diff-first write, a command, a permission request or a question.
What must hold: a recorded session of each harness, with an edit in several fragments, a permission request and a question, backs the tests, and the owner records it with a real account.
Where: `src/linktest/testdata/stand-in/`; `packages/testing/fixtures/`.
It does not block the move.

## 1545. The build loop draws mockups before the end result is agreed

Found on 2026-11-20 when the owner asked where screen design is set up. State: waits for the owner.
The owner decided on 2026-11-20 that the end result is agreed first and the mockups are drawn after.
The shipped build loop still makes mockups inside 1 Define, before the end-result page, and the design of 2026-12-01 keeps that order.
What must hold: the owner confirms which order holds, and the shipped workflow follows it.
Where: `src/server/internal/workflow/build-loop.json`; `docs/specs/2026-12-01-teams-tasks-build-loop-design.md`.
It does not block the move.

## 1633. Whether a machine presents its own certificate is undecided

Found on 2026-11-25 while the sprints of the Go rewrite were planned. State: waits for the owner.
The design says that a machine presents a self-signed certificate made from its own key, but the web server ends the encrypted connection, so the server never sees it.
The challenge that both ends sign already proves the machine.
Row 36 of `.plans/plans/go-s2-stack-web/decisions.md` asks the owner whether the certificate stays, and it is unanswered.
How the server learns the key of a certificate that the web server holds waits for the work on a proxy, and until then a token carries the loopback address and no pin.
What must hold: the owner answers row 36, and the design follows the answer.
Where: `docs/specs/2026-11-25-go-rewrite-foundation-design.md`; `NormalizeAddress` in `src/server/internal/machines/tokens.go`.
It does not block the move.

## 1635. No document says what a point of work is worth

Found on 2026-11-25 while the sprints of the Go rewrite were planned. State: waits for the owner.
Each task has points, at most 100, and a workflow may set a cap of points for a lead.
The shipped build loop sets no cap, but its steps tell the lead to size work in points and to split what is over a cap.
No document and no role text says what a point is worth.
What must hold: the owner defines a point, and the role texts and the build loop use that definition.
Where: `src/server/internal/workflow/build-loop.json`; `src/contracts/proto/lgtm/v1/work.proto`.
It does not block the move.

## 1666. A lost instance lock leaves two short windows

Found on 2026-11-26 by the review of the server program (finding post-f 4). State: waits for the owner.
After a silent loss of the instance lock, the old instance answers until the next probe fails, which is at most six seconds.
During a graceful stop nothing probes the lock while the drain runs, for up to five seconds.
The other findings of that review are closed.
What must hold: the owner decides whether the two windows matter.
Where: `src/server/internal/app/start.go`.
It does not block the move.

## 1667. A replaced stream can end with `unavailable` instead of `aborted`

Found on 2026-11-27 in the fifth review of the built server stream. State: waits for the owner.
The link contract says that an older stream ends with `aborted` when a newer stream of the same machine is admitted.
When the reply to the newer stream's commit is lost and a removal commits at the same moment, the older stream ends with `unavailable`.
The client retries after both, so no machine ends in a wrong state, and by the build loop's rule a statement that drew a major finding in three rounds goes to the owner.
Two minor findings wait with it: an approval's reply can show Offline for a machine whose first stream is still live, and no test covers a frame of a displaced stream while the replacement's publication is held.
What must hold: the owner keeps, changes or drops the statement.
Where: `src/contracts/proto/lgtm/link/v1/link.proto`; `src/server/internal/link/stream.go`.
It does not block the move.

## 1684. A checkout that borrows objects from another repository is refused

Found on 2026-11-27 in the repair of item 4 of the plan `go-s4-client-folders`. State: waits for the owner.
The client refuses a checkout whose object folder names another object store, as a shared or reference clone does.
It does so on purpose, because it reads no object outside a checkout and its own Git folders.
A linked worktree of a normal repository is admitted.
What must hold: the owner decides whether such clones are ever admitted, and how.
Where: `checkObjectFolder` in `src/client/internal/folders/checkout.go`.
It does not block the move.

## 1895. The real-browser check of a pending Codex sign-in times out under load

Found on 2026-12-03 in two full runs of the paired checks with eight in parallel. State: open.
`TestCodexSignInThroughTheDeviceCode` waits 15 seconds for the button "Actions for Work" on the Harnesses page and does not find it.
The check passes alone on the host every time.
Its browser action now prints each page's address and headings when it fails, so the next failure shows which page was open.
On 2026-12-04 a failure of the check printed Home as the open page: sign-in had left the Harnesses address (issue 1898, fixed that day). The check passed after that fix; a full parallel run has not been repeated.
What must hold: the check passes in a full parallel run.
Where: `codexDeviceBrowserScript` in `src/linktest/browser_test.go`.
It does not block the move.

## 1899. The approvals that Codex's own reviewer sends to LGTM Studio are unverified

Carried forward from issue 1850 on 2026-12-04. State: open.
In the mode "Automatic review", Codex's own reviewer decides some approvals.
What must hold: the approvals that reach the client in "Automatic review" are known from a check with Codex.
Where: the Codex adapter and the client's permission handling in `src/client/internal/runner/`.
It does not block the move.

## 1902. A page on plain HTTP can hold a write behind its open watches

Found on 2026-12-04 while repairing the browser suite. State: open, a risk to check on the stack.
Chromium opens at most six connections to one host over HTTP/1.1, and each open watch of the website holds one of them.
In two fixtures a seventh request, a write, waited until the page closed: the connection spec's saved settings and the account clear of the usage spec.
Both fixtures now use fewer streams or HTTP/2, so the suite passes.
The stack serves HTTP/2 on its HTTPS listener, but its plain loopback listener reaches a browser as HTTP/1.1.
What must hold: on every address the owner can open, a write never waits for a watch to end.
Where: the plain listeners in `deploy/Caddyfile`, and the number of watches the website opens at once in `src/frontend/src/server/`.
It does not block the move.

## 1904. A lead is not told that its worker waits for the owner's answer

Found on 2026-12-04 by reading the server, after two builders of the Herdr run waited unnoticed at a permission prompt. State: open, decided by the owner on 2026-12-04, built on 2026-12-04, waits for the owner to confirm the readings below.
A worker's permission request reaches the owner on the website and as a notification.
Its lead hears nothing, because a lead hears only of a worker's turn end, its end and its stall.
The stall watch skips a worker with an open request, so the stall notice does not come either.
`list_workers` reports such a worker as working, because the worker states have no state for a wait.
No reminder follows a request that stays open, so a request asked while the owner is away waits without end.
The owner decided on 2026-12-04 what must hold:

- **A lead can always read the state of its workers.** `list_workers` shows a worker that waits, what it asked, and whether the owner or the lead must answer.
- **A lead may answer a worker's request that its own level allows.** This replaces the rule of the permissions design that only the owner or a standing rule answers.
- **A lead gets a notice only for a request that it can answer itself.** A request that only the owner can answer sends the lead no notice.
- **Waiting workers are told together.** One notice names the count and the workers, in place of one notice for each worker.
- **The owner gets reminders of a request that stays open,** through ntfy or email, and a reminder counts the waiting requests in one notification.

The first part is built: `list_workers` and `read_worker` show a waiting worker, what it asked and who must answer, and a lead gets one notice that names all its waiting workers 2 minutes after the first wait began and again every 15 minutes while one still waits.

The second part is built on branch `wt/i1904b`, task `i1904b`:

- **The lead's tool `answer_worker`** allows or denies, once, an open permission request of the lead's own worker, by the request's identifier. The project lead, a team lead and the agent of a repository have it. A worker on another machine is answered too, while that machine is connected.
- **An allow is accepted** only when the lead's own level would do the same action without asking, no denying rule of the project matches the request, and the worker's own level still allows it. The request's subject must be whole. The report marks it whole only when nothing between the harness and the report shortened, dropped, joined or rewrote the command, the files, the host or the tool's server and name. A subject that the report does not mark whole is tested against no rule, so its allow stays with the owner. Otherwise the lead is refused, and the request stays open for the owner.
- **A deny is always accepted** for a request of reading, changing files, running a command, reaching a host or calling a tool.
- **A question, and a request of the action Mode, Sandbox or personal file,** stay with the owner. The lead is refused for them.
- **The first answer counts,** whether it is the lead's or the owner's, and an answer makes no standing rule.
- **The request's record names the lead as the answerer,** and the owner's card says "Allowed once by the lead." or "Denied once by the lead.".
- **`list_workers` and `read_worker` name the open requests** of a waiting worker, oldest first, with each identifier and answerer: `lead` when the lead may allow it, and `owner` otherwise. The waits, the notice and `answer_worker` use the same check. A worker lists at most 16 requests, a list of workers stays within the Link's bound of 64 kibibytes, and `requests_left_out` counts the requests that a reply leaves out. `read_worker` returns the next requests from the position `requests_from`, so a lead can read every open request.
- **The notice to a lead counts only the requests that it can answer.** A request that only the owner can answer sends the lead no notice. This replaces the stopgap of the first part. A wait notice is never stored with the other notices: the sweep delivers it after the stored notices of the lead, and when the lead cannot receive it, a later sweep makes a new one from the waits as they are then.
- **The owner's reminders** go through the carriers of notifications. The first comes 15 minutes after the oldest open request opened, and the next every 60 minutes after the last one while a request stays open. One reminder counts the waiting agents and their open requests, as in "2 agents wait for an answer to 3 requests.", and links to the home page. Each attempt, a retry included, is checked when it leaves: a reminder that a newer one replaced, or that no open request needs, does not leave, and the count is taken again in the same read. It is made as an approval when a permission request is open, and otherwise as a question, so the settings of those two events turn it off. Quiet hours hold it, and their end sends only the newest reminder. Both times are limits of the server that tests set, and there is no setting screen.

The level rule that the build uses reads the levels as follows:

- Read only and Ask before every change read the files of the worker's folder without asking.
- Edit without asking and Automatic review also change the files of the worker's folder without asking.
- Automatic review does not count as running a command without asking, because some harnesses send a command to a reviewer or to the owner at that level.
- Full access does every action without asking, also outside the worker's folder.

What is left:

- The owner confirms the level rule above, and the choices of the reminders: the event that a reminder is made as, the route to the home page, and that a request opened after a reminder waits for the next repeat when an older request is still open.
- No check runs a real harness with `answer_worker`. The paired check `TestLeadAnswersItsWaitingWorker` plays the lead and the worker with the stand-in.

A reading of the review session, which the owner has not confirmed: a lead's answer allows or denies once and makes no standing rule; a denying rule of the owner still wins; a request of the action Mode or Sandbox stays with the owner; and a request that a lead leaves unanswered also stays open for the owner.
The orchestrating session chose the open points on 2026-12-04, and the owner has not confirmed them:

- **Which requests a lead answers.** A lead answers a permission request of its own worker when the lead's own level would let the lead do the same action without asking. A lead may always deny.
- **The first reminder** goes to the owner 15 minutes after a request opened and stayed open.
- **A later reminder** follows every 60 minutes while a request stays open. Quiet hours hold a reminder as they hold any notification that is not urgent.

Where: `WorkerChangeKind` in `src/server/internal/agents/workers.go`, `newStall` in `src/server/internal/agents/stall_watch.go`, `WorkerState` in `src/contracts/proto/lgtm/link/v1/tools.proto`, the sources of `src/server/internal/notify/notifier.go`, the rules "A worker never gets more than its lead" and "The stall of a worker" in `docs/specs/2026-12-01-permissions-design.md`, `src/server/internal/requests/lead_answer.go`, and `src/server/internal/notify/reminders.go`.
It does not block the move.

## 1913. No check starts the real Claude Code program in the interactive mode

Found on 2026-12-04 by the review of the interactive mode. State: open, waits for the owner.
Every check of the interactive mode plays the program with the stand-in.
The one run with the real program, the preflight of 2026-12-04, never reached the normal end of a turn, because the test key had no credit.
The hook kinds, the time limit of a hook, typed input during a turn, the shapes of the transcript and the screen rules are therefore proven against documentation and recorded files only.
What must hold: one check on the host starts the real program on a sign-in that the server holds, runs a turn with a tool call and a permission request to its normal end, and compares the thread, the request and the terminal states with the stand-in's.
It waits for the owner, because only the owner can make the sign-in.
Added on 2026-12-04: the items that were merged on that day add points that only this run can prove. From the screen reader of item X3: the suggestion text in the empty input box, the layouts of a signed-in start and of a resumed session, the timing of a send and of a cancel, the footers that no recording holds, and a secret that wraps across two lines of the screen, which the screening of the dialog's text does not match. From the hooks of item X2: whether the program accepts a hook's time limit of 86,400 seconds without shortening it. From the change of run mode of item X4: whether the program resumes a session that a start in the Agent Client Protocol mode wrote, whether its prompt hook and its stop hook mark every turn that the owner's keys begin, and whether `/exit` closes an idle program within the grace time of a stop. Issue 1935 holds the question of the instruction files.
Where: `docs/specs/2026-12-04-interactive-parity-design.md`, "How this design is proven done".
It does not block the move, because the Agent Client Protocol mode stays the default.

## 1915. The resolver of a request's paths cleans parent components before it follows links

Found on 2026-12-04 by the second review of issue 1904.
State: open.
The runner resolves each path of a permission request with `resolveRequestPath`.
It joins the path to the session's folder and cleans it with `filepath.Clean` first, and only then follows symbolic links with `filepath.EvalSymlinks`.
Cleaning removes a parent component such as `..` by its text.
When a component before the `..` is a symbolic link, the operating system goes to the parent of the link's target instead.
The resolver then reports a different file from the one that the harness opens, and it reports success.
Every rule that matches a file or a folder reads the resolved path, so this touches every rule, not only a lead's answer.
What must hold: a path is resolved in the order of the file system, one component after another, so that a parent component follows the link before it.
The order is older than issue 1904, and the orchestrator decided on 2026-12-04 not to change it there.
Where: `resolveRequestPath` in `src/client/internal/runner/requests_classify.go`.

## 1916. A message whose command never left the server gets the line of a possible repeat

Found on 2026-12-04 by the review of issues 134 and 194. State: open.
A resume after a restart marks a message as a possible repeat when its Prompt or Steer was queued.
A queued command may never have left the server, for example when the machine restarted before the sender handed the command to the link.
Such a message then starts with the line that says it may be a repeat, although it cannot be one.
The line is true, because it says "may", but it is avoidable.
A message whose account ran out of usage at the end of its turn also counts as never sent, although its Steer may have been handed over.
What must hold: the resume decides the line from the command's own evidence of handoff and delivery, and it keeps that evidence when the command settles before the resume.
A check restarts the machine before the first handoff and expects the whole message without the line.
Where: `readCarriedMessages` in `src/server/internal/agents/resume.go`, `deliverWorkingMessage` in `src/server/internal/agents/steer.go`, and the handoff flag of the outbox in `src/server/internal/link/outbox_send.go`.
It does not block the move.

## 1917. A message to an idle agent is missing from the recovery after a restart

Found on 2026-12-04 by the review of issue 194. State: open.
A message to an idle agent opens a turn at once, and it writes a Prompt but no waiting message.
The automatic resume after a restart reads only the waiting messages.
When the machine restarts after the Prompt may have arrived and before any report of delivery or of a turn, the resume therefore does not carry the message.
The owner's message is then lost without a note.
This gap is older than issue 194, and it is wider than the line of a possible repeat.
What must hold: the Prompt of an idle agent is tracked as a message that waits until the server has a report of its delivery or of its turn, and the resume carries it with the line that the evidence of issue 1916 decides.
Where: `promptIdleAgent` in `src/server/internal/agents/steer.go`, `readCarriedMessages` in `src/server/internal/agents/resume.go`, and the turn's start in `src/client/internal/runner/turn.go`.
It does not block the move.

## 1935. Nothing proves that `CLAUDE.local.md` and `AGENTS.md` stay unread under empty setting sources

Found on 2026-12-04 by the builder of item X2 of `docs/specs/2026-12-04-interactive-parity-design.md`. State: open, waits for the run of issue 1913.
The interactive mode starts Claude Code with `--setting-sources ""`.
The Agent Client Protocol mode sends an empty `settingSources` list, or a list with only the user's own settings for a start with agent files.
By the builder's reading, the documentation of Claude Code says that no `CLAUDE.md` is loaded under empty setting sources.
It does not say whether a `CLAUDE.local.md` of the working folder and an `AGENTS.md` follow the setting sources.
If the program reads one of them, an agent takes instructions from a file of the repository that the owner has not approved, against rule 29 of the design.
`TestNativeReadsNoUnapprovedInstructionFile` pins the flags of the launch, and it cannot prove what the program reads.
What must hold: one run of the pinned program, with an `AGENTS.md` in a checkout without `CLAUDE.md` and with a `CLAUDE.local.md`, shows that neither file is read, or the launch is changed so that neither is read.
Where: `prepareClaudeNative` in `src/client/internal/runner/interactive.go`; `claudeAgentSettingSources` in `src/client/internal/runner/agent_files.go`; the session options in `src/client/internal/runner/acp.go`.
It does not block the move.
