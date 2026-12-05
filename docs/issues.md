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

## 719. A harness description can leave session history in the owner's harness folder

Found on 2026-11-15 by the work on model discovery in the old engine. State: open, for parts 6 and 7 of stage 2.
The Go client describes a harness through a session in a private working folder, which it removes afterwards.
The session runs with the account's own harness folder, so Claude Code, Codex and Gemini may keep its history there.
Whether a session without a prompt leaves such a file needs a run of a real harness.
Part 6 gives each description a harness folder of its own, which the client removes (its rule 27).
What must hold: a description leaves nothing in the owner's own harness folders.
Where: `guarded` in `src/client/internal/runner/describe.go`.
It does not block the move.

## 857. A picture read through Files must be screened for registered secrets

Found on 2026-11-14 in the review of pull request 47. State: open, for Files in part 9 of stage 2.
The old engine sent a picture, and the text of a Scalable Vector Graphics (SVG) file, to the page without the check for registered secrets.
The Go server has no Files read yet, and the design of part 9 names no check of a picture's bytes.
Known forms that pass a byte check are an SVG file in UTF-16, character entities, a secret split by markup, and compressed data such as a text chunk of a Portable Network Graphics (PNG) file.
What must hold: the Files read screens a picture and the text of an SVG file as it screens a text file, and it reports a picture that holds a secret as private.
Where: the Files calls of `docs/specs/2026-12-02-rest-of-the-website-design.md`, and the outgoing filter in `src/client/internal/link/filter.go`.
It does not block the move.

## 878. A lead's account cannot be changed after it starts

Found on 2026-11-15 by a check of the old engine's live pickers. State: open, for parts 6 and 8 of stage 2.
The Go server lets the owner change an agent's permission level, and no call moves a lead to another account.
In stage 1 each harness on each machine has one active sign-in, so there is no other account to move to.
The design of part 8 leaves the change out for that reason, in its open point 1.
What must hold: once part 6 gives a harness several sign-ins, the owner can move a lead to another sign-in.
Where: `src/contracts/proto/lgtm/v1/agents.proto`; `docs/specs/2026-12-02-conversation-extras-design.md`.
It does not block the move.

## 938. A Cursor account cannot have a sign-in of its own

Found on 2026-11-14 by the owner, while adding a Cursor account. State: open, for part 7 of stage 2.
The Go client runs no Cursor agent yet.
The old engine refused a second Cursor account, because no known setting moves Cursor's sign-in out of its shared folder.
The design of part 7 keeps each Cursor sign-in as a key and gives each agent a folder of its own.
What must hold: several Cursor accounts work side by side, each with its own sign-in.
Where: `docs/specs/2026-12-02-cursor-gemini-harnesses-design.md`.
It does not block the move.

## 940. A new project is named after the first words of its goal

Found on 2026-11-14 by the owner, on the real service. State: open.
The Go server names a new project after the first six words of its goal.
A goal that opens with filler words gives the project a name that says nothing.
No call renames a project, because `UpdateProject` changes only the merge target.
What must hold: a project has a short sensible name, and the owner can change it.
Where: `nameFromProjectGoal` in `src/server/internal/projects/create_project.go`; `UpdateProject` in `src/contracts/proto/lgtm/v1/projects.proto`.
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

## 946. An agent shares the owner's Claude Code memory and hooks

Found on 2026-11-14 by reading a lead's conversation. State: open, for part 6 of stage 2.
The Go client starts a Claude Code agent with the owner's own harness folder.
The agent can read and write the owner's memory notes and run the owner's hooks, so an agent and a terminal session can change each other's standing rules.
Part 6 gives each agent a harness folder of its own.
The owner's ruling of 2026-11-25, one shared source of memories for all agents, is a feature of its own.
What must hold: an agent gets only the memory, settings and hooks that LGTM Studio gives it.
Where: `guardEnvironment` in `src/client/internal/runner/guard.go`; `docs/specs/2026-12-02-server-holds-every-sign-in-design.md`.
It does not block the move.

## 1172. Role texts can be changed only on disk

Found before 2026-11-23, while the old engine's role overrides were built. State: open, for part 10 of stage 2.
A file of the same name in the folder that `LGTM_ROLES_FOLDER` names replaces a shipped role text.
No call lists, reads or saves a role's text.
Sprint A of part 10 adds the role texts to the page "Agent files".
What must hold: the owner reads and changes each role's text on the website.
Where: `src/server/internal/teams/roles/roles.go`; `docs/specs/2026-12-02-guardrail-files-design.md`.
It does not block the move.

## 1173. A finished task is not tied to a tested branch head

Found before 2026-11-23, while the old engine's roles were built. State: open.
The Go server accepts a task's finish with an optional commit and checks only that it has the form of a commit hash.
It does not check that the commit is the head of the team's branch with passing checks.
It does not check that a merge leaves out run notes and scratch files.
The role texts ask agents to do both.
What must hold: a task finishes only with a commit that is the tested head of its branch, and a merge holds only product files.
Where: the finish of a task in `src/server/internal/board/tasks.go`.
It does not block the move.

## 1195. An agent can write the server's role texts

Found before 2026-11-23, while the old engine's role overrides were built. State: open, for part 12 of stage 2.
The server reads replacing role texts from the folder that `LGTM_ROLES_FOLDER` names.
An agent that runs on the server's machine as the same user can write a file there.
The next agent of that role then takes the file as its instructions.
What must hold: no agent can write a file that becomes another agent's instructions.
Where: `src/server/internal/teams/roles/roles.go`; `docs/specs/2026-12-02-isolation-of-agents-design.md`.
It does not block the move.

## 1537. A repository with a checkout cannot be removed

Found on 2026-11-20 in review round 1 of unit s32-workspacesetting. State: open.
`UntrackRepository` removes only a repository with no folder, no project and no running agent.
A repository whose checkout was added stays in the list after its last project is archived.
What must hold: the owner can remove a repository, together with its folders on the machines, once no project uses it.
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

## 1561. The edge of a button is too faint

Found on 2026-11-21 by measuring the sprint page against accessibility rules. State: open.
The edge of a button, `--color-line-strong`, has a contrast of 1.7 to 1 on a surface in light mode and 1.8 to 1 in dark mode.
The Web Content Accessibility Guidelines (WCAG) ask 3 to 1 for the edge of a control.
The label inside the button is readable.
What must hold: the edge of a control has a contrast of at least 3 to 1 in both themes.
Where: `src/frontend/src/css/tokens.css`.
It does not block the move.

## 1567. A question carries no background and no impact

Found on 2026-11-22 while the Questions view was built. State: open.
The Questions view shows a question with "Background" and "Impact" as short points.
The `Question` record has no field for them, because a question comes from the harness's own question tool, and no role text tells an agent to write them.
A real question therefore shows only its own wording.
The questions of the Define phase were missing from the list, and this was not checked again.
What must hold: a question carries its background and its impact, and the questions of Define appear in the Questions view.
Where: `Question` in `src/contracts/proto/lgtm/v1/requests.proto`; `src/frontend/src/screens/questions.tsx`.
It does not block the move.

## 1593. The task table of an agent's page may be wider than the page

Found on 2026-11-23 when the Agents tab became the message board. State: open, not measured again.
With the conversation open at 1440 pixels, the task table on an agent's page was wider than the page.
Its Points column was out of sight, and the last owner's name was cut.
The sprint page stacks its rows at that width, and the agent's page did not.
What must hold: the task table of an agent's page fits at 1440 pixels with the conversation open.
Where: `AgentPage` in `src/frontend/src/screens/project.tsx`.
It does not block the move.

## 1613. The screens of part 9 still show sample data

Found on 2026-11-23 when the product was split into a website, a server and a client. State: open, for part 9 of stage 2.
The records of stage 1 come from the Go server through the contract.
Git, Files, the terminal, Actions, the workflow editor, Design, notifications and the settings are still sample data that the page makes itself.
The page still reads its fonts and the default workflow from `design/mock/`.
`src/frontend/src/ui.tsx` imports the store and the actions, so its parts cannot be used alone.
What must hold: every record comes from the server, and the website reads nothing from `design/mock/`.
Where: `src/frontend/`; `docs/specs/2026-12-02-rest-of-the-website-design.md`.
It does not block the move.

## 1616. Mocks and Files lose their place on Back

Found on 2026-11-23 when a view's header got a Back button. State: open.
Mocks keeps its open change and its filter of the data in the page, so Back to Mocks opens it at its start.
On a wide screen a file chosen in the tree of Files replaces the open file in the browser's history, so the browser's own Back does not step through the files.
A move that a screen makes more than one second after a click shows no Back.
What must hold: a view opens as the owner left it, and the browser's Back steps through the files the owner opened.
Where: "where the owner came from" in `src/frontend/src/lib.tsx`; `src/frontend/src/screens/mocks.tsx` and `files.tsx`.
It does not block the move.

## 1618. The Browser page cannot open a plain address

Found on 2026-11-23 when the Browser page of the Design view was built. State: open.
The owner asked for the Browser page to load a plain address, with no command.
A preview still needs a command, a port and a machine, in the website and in section G of the design of part 9.
What must hold: the Browser page opens an address that the owner types.
Where: `src/frontend/src/screens/browser.tsx`; `docs/specs/2026-12-02-rest-of-the-website-design.md`.
It does not block the move.

## 1619. Five access checks fail on the website

Found on 2026-11-23 by scripted access checks on seven pages. State: open.
The menus of the message box and of the lead's choices in the new project form are named "Subscription", "Model" and "Effort", while they show their values (WCAG 2.5.3).
The select beside "Use for Plan, Build, Review and Test" in a project's Settings has no visible name.
The file editor holds the Tab key, and its focus ring changes too few pixels to be seen (WCAG 2.1.2 and 2.4.7).
Seven labels of the sidebar and the row of views are cut under the WCAG text spacing (WCAG 1.4.12), and the folder of a worktree is cut in the side of Files.
What must hold: the website passes these checks.
Where: `Composer` in `src/frontend/src/ui.tsx`; `src/frontend/src/screens/files.tsx` and `service.tsx`; `src/frontend/src/css/base.css`.
It does not block the move.

## 1621. The command centers show made-up trends

Found on 2026-11-23 while the command centers were drawn. State: open.
The tasks finished each day, the tokens each day, the sprints merged each week and the full runs each week are made from the identifier of the project or the repository.
They are not records, and the contract has none of them.
The small line of Usage has no table for a screen reader.
The contrast of a meter's empty track was estimated at about 1.2 to 1 and never measured.
What must hold: a chart shows records of the server, offers its numbers as a table, and has measured contrast.
Where: `src/frontend/src/screens/center.tsx` and `repo.tsx`; `.progress` in `src/frontend/src/css/base.css`.
It does not block the move.

## 1622. The chosen lead is lost on a reload

Found on 2026-11-24 while the lead menu and the arranged widgets were drawn. State: open.
The choice of the lead menu is not in the address, so a reload goes back to the project lead.
The arrow of the lead menu scrolls away in a narrow window.
While the owner arranges the widgets, the links of a dimmed tile still take the keyboard.
What must hold: the chosen lead is in the address, the arrow stays in reach, and a dimmed tile takes no focus.
Where: the lead menu and the arranged widgets in `src/frontend/src/`.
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

## 1624. The Machines table is cut in Settings

Found on 2026-11-24 when Machines moved into Settings. State: open, not measured again.
At 1440 by 900 pixels the list of Settings takes 208 pixels.
The "Mem" column of the Machines table is then cut, and the table scrolls sideways.
What must hold: the Machines table fits Settings at 1440 by 900 pixels.
Where: `src/frontend/src/screens/service.tsx`.
It does not block the move.

## 1625. A drag on a repository's board mixes the order of projects

Found on 2026-11-24 when the board of a repository was drawn. State: open.
A card dropped between two cards of another project takes a rank among them.
That project's own board then shows its cards in that order.
The contract has no call that sends the sprints of every project of a repository in one answer.
What must hold: a drag orders cards only within their own project, and the server sends a repository's sprints in one answer.
Where: `src/frontend/src/screens/repo.tsx`; `src/contracts/proto/lgtm/v1/work.proto`.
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
Where: `src/contracts/proto/lgtm/v1/map.proto` and `preview.proto`.
It does not block the move.

## 1639. Replacing the server's keys makes every machine join again

Found on 2026-11-26 while the contract of the Go rewrite was planned. State: open.
A machine keeps the server's signing key and the key of its certificate from the moment it joins.
Nothing replaces either key, so every machine has to join again after a change.
What must hold: the owner can replace either key, and the machines follow without joining again.
Where: `src/server/internal/machines/tokens.go`.
It does not block the move.

## 1641. A database or state folder restored to an earlier state is not supported

Found on 2026-11-26 in the review rounds of the plans of the Go rewrite. State: open, outside the design.
After a restore of the server's database, a machine's event numbers run ahead of the server's mark, results and events arrive again, and the server refuses the machine.
A machine removed after the restored state is then known again, and the website can repeat a request that the server once answered.
After a restore of a client's state folder, or its replacement by one whose numbering looks real, an event number can be used twice and a command can run twice.
The way out today is to remove the machine and join it again.
What must hold: a design reconciles history and results across the two stores, or the product states that a restore is not supported.
Where: `src/server/internal/link/inbox.go`; `src/client/internal/link/replay.go`.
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

## 1675. The sign-in screen promises a return that does not happen

Found on 2026-11-27 by reading the website's source for the feature checklist. State: open.
The sign-in screen says that the owner returns to where they were after an expired session, but the owner lands on Home.
"Scan harnesses again" was reported to say that nothing changed without comparing the scans, and this was not checked again.
What must hold: after a sign-in the owner returns to the page they were on, and a rescan reports what changed.
On 2026-12-04 the sign-in half was fixed with issue 1898: the website returns to the page it was on. The rescan half stays open.
Where: `src/frontend/src/screens/auth.tsx`; `src/frontend/src/harnesses.tsx`.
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

## 1687. Sample screens keep state outside the current workspace

Found on 2026-11-27 in items 1 and 2 of the plan `go-s4-web-repositories`. State: open, for part 9 of stage 2.
Late answers of the Map and Browser screens and of the terminal's copy action can show a message in the current workspace.
The waiting confirmation dialog and the rename dialog can close the current dialog when an earlier request answers.
The sample account helper writes to the current workspace, and the Design canvas channel keeps its state after its view is gone.
The Files editor keeps unsaved text in a map of the page keyed by worktree and path, so another workspace can show it.
What must hold: each screen is bound to its workspace before it reads real data.
Where: `src/frontend/src/screens/`, and the unsaved text in `src/frontend/src/screens/files.tsx`.
It does not block the move.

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

## 1737. A removed machine's name is lost on a fresh visit

Found on 2026-11-28 by the test writer of item 2 of the plan `go-s5-web-agents`. State: open.
The owner decided on 2026-11-28 that All projects shows a removed machine's name in muted text.
The website keeps the name while the session that saw the removal lasts.
A fresh visit has no name to show, because no record of the server keeps it.
What must hold: the project record keeps the name of its removed machine, and All projects shows it muted.
Where: `Project` in `src/contracts/proto/lgtm/v1/projects.proto`; `removedMachineName` in `src/frontend/src/server/sync.ts`.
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

## 1783. The Git identity of a reopened checkout is not kept across a client restart

Found on 2026-11-29 by the review of the repair of item 1 of the plan `go-s5-client-runner`. State: open, a security limit.
A start and its release in the same runner compare the `.git` entry, the Git folder and the common folder.
A checkout that the runner rebuilds from its guard journal after a client restart has no saved identity, so its release reads the metadata afresh.
A device number can change at a reboot, so a saved identity must not refuse a release after a reboot by itself.
What must hold: the release after a restart requires the Git identity that the start saw.
Where: `reopenCheckout` and `Runner.firstCommit` in `src/client/internal/runner/keeper_client.go`; `src/contracts/proto/lgtm/keeper/v1/keeper.proto`.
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

## 1910. A change of run mode can remove ignored files of the worktree

Found on 2026-12-04 by the builder of the server's interactive mode. State: open, in build as item X4 of `docs/specs/2026-12-04-interactive-parity-design.md`.
A change of run mode stops the running program with `StopAgent`.
`StopAgent` cannot say that the checkout must stay, so the runner may remove a clean linked worktree.
The next start builds the worktree again from its branch, without its ignored files, for example installed packages and build output.
What must hold: the stop of a change of run mode keeps the checkout as it is.
Where: `StopAgent` in `src/contracts/proto/lgtm/link/v1/agents.proto`, the stop path of `src/client/internal/runner/`, and `src/server/internal/agents/interactive.go`.
It does not block the move.

## 1911. A change to the Agent Client Protocol mode can cut a turn that just began

Found on 2026-12-04 by the builder of the server's interactive mode. State: open, in build as item X4 of `docs/specs/2026-12-04-interactive-parity-design.md`.
The server waits for the last confirmed idle state of the program before it closes the program.
Keys that a page already sent can start a turn before the keeper's report of it arrives.
The server then closes a program that works.
What must hold: the keeper refuses further keys, confirms that the program is idle, and only then closes it.
Where: `advanceGiveBack` in `src/server/internal/agents/interactive.go` and `src/client/internal/runner/interactive_session.go`.
It does not block the move.

## 1912. The interactive mode gives the terminal one holder, and a team cannot mix the modes

Found on 2026-12-04 by the owner's review of the interactive mode. State: open, decided by the owner on 2026-12-04, in build as items X4 and X5 of `docs/specs/2026-12-04-interactive-parity-design.md`.
The agent or the owner holds an interactive agent's conversation, and the other side waits.
Posts and messages to an agent that the owner holds are kept back, so a lead that the owner works in hears nothing from its workers.
The run mode of a new agent comes only from the saved setting of its harness, for leads and workers alike.
The owner decided on 2026-12-04 that the run mode is the type of an agent, that a change between the modes is a change of type, and that an interactive lead runs workers in the Agent Client Protocol mode.
What must hold: an interactive agent's terminal always takes the owner's keys, messages reach it without a holder, one call changes the run mode, and the mode of a new lead is chosen where the lead is created.
Where: `AgentControl`, `TakeOverAgent` and `GiveBackAgent` in `src/contracts/proto/lgtm/v1/agents.proto`, `src/server/internal/agents/interactive.go`, and `DefaultRunMode` in `src/server/internal/harnesssettings/interactive.go`.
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

## 884. The website's need-to-know switch has no meaning on the server

Found on 2026-11-15 by a check of the old engine's team settings. State: waits for the owner.
The website shows a switch for need-to-know messages in Settings → Defaults and for each team.
The Go server has no such setting: every agent of a team reads its team's channel, and no agent reads another team's channel.
The design of part 3 leaves a finer rule to the owner, at line 815 of `docs/specs/2026-12-01-teams-tasks-build-loop-design.md`.
What must hold: the owner says what the switch changes, and the server does it.
Where: `src/frontend/src/screens/service.tsx`; the channels of `src/server/internal/board/`.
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

## 1663. The launcher has three faults when a caller overrides Docker Compose

Found on 2026-11-26 by the fourth review of `deploy/up.sh`. State: waits for the owner.
An override whose service reads the original settings file can print the password when that file is damaged during the launch.
A `COMPOSE_PROFILES` value of the working folder is displaced by the launcher's own profile.
A termination signal during a blocking read leaves the private copy on disk until the read ends.
Each case needs a caller that sets `COMPOSE_FILE`, `COMPOSE_ENV_FILES` or `COMPOSE_PROFILES` in a particular way.
What must hold: the owner chooses between a repair of each case and a simpler rule, under which the launcher refuses the Compose overrides that it does not support.
Where: `deploy/up.sh`; `deploy/stack-prepare.sh`.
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

## 1696. A client that cannot use its store restarts without end

Found on 2026-11-27 in the review of item 3 of the plan `go-s4-client-folders`. State: waits for the owner.
An unsafe `client.db` ends the client with the code `store_unsafe` and a line that names the required owner and mode.
The service unit sets `StartLimitIntervalSec=0` and `Restart=on-failure`, so the service restarts the client without end, and `deploy/test/installer.sh` checks both lines.
What must hold: the owner decides on a restart limit, or on an exit status that the unit does not restart on.
Where: `deploy/lgtm-client.service`; `stopForStore` in `src/client/internal/link/session.go`.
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

## 1897. A picture in the thread sometimes never loads in the attachments check

Found on 2026-12-03 in the website suite, and in one of four repeated runs alone. State: open.
`the thread shows pictures and files, reads a picture when it comes into view, and opens it` waits 5 seconds for the picture `shot.png` to get its `blob:` address after it scrolls into view, and sometimes it never does.
The batch it failed on changed no file of the website.
What must hold: a picture that comes into view always loads, and the check passes every time.
Where: `src/frontend/e2e/attachments.spec.ts`, line 225, and the thread's picture loading in `src/frontend/src/`.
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

## 1903. A read of the guard's journal sometimes fails while the journal is replaced, under load

Found on 2026-12-04 in the runner package's tests on a host with a load average of 25. State: open.
`TestGuardJournalReadDuringReplace` saw 5 of 85,927 reads fail with "the file was replaced after it was opened" while newer records replaced the journal.
The same test passed when it ran alone a minute later, and the change that ran it did not touch the guard's journal.
What must hold: a read during a replacement returns the old or the new journal, also on a loaded host.
Where: `src/client/internal/runner/guard_journal_read_test.go`, line 51, and the journal's reader in `src/client/internal/runner/`.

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
- **An allow is accepted** only when the lead's own level would do the same action without asking, no denying rule of the project matches the request, and the worker's own level still allows it. The request's subject must be whole: a request whose command, host or tool's name was shortened, or whose files were not all resolved, stays with the owner, because no rule can be tested against it. Otherwise the lead is refused, and the request stays open for the owner.
- **A deny is always accepted** for a request of reading, changing files, running a command, reaching a host or calling a tool.
- **A question, and a request of the action Mode, Sandbox or personal file,** stay with the owner. The lead is refused for them.
- **The first answer counts,** whether it is the lead's or the owner's, and an answer makes no standing rule.
- **The request's record names the lead as the answerer,** and the owner's card says "Allowed once by the lead." or "Denied once by the lead.".
- **`list_workers` and `read_worker` name the open requests** of a waiting worker, oldest first, with each identifier and answerer: `lead` when the lead may allow it, and `owner` otherwise. The waits, the notice and `answer_worker` use the same check. A worker lists at most 16 requests, a list of workers stays within the Link's bound of 64 kibibytes, and `requests_left_out` counts the requests that a reply leaves out.
- **The notice to a lead counts only the requests that it can answer.** A request that only the owner can answer sends the lead no notice. This replaces the stopgap of the first part. A notice that the lead cannot receive at once is not kept: a later sweep makes a new one from the waits as they are then.
- **The owner's reminders** go through the carriers of notifications. The first comes 15 minutes after the oldest open request opened, and the next every 60 minutes after the last one while a request stays open. One reminder counts the waiting agents and their open requests, as in "2 agents wait for an answer to 3 requests.", and links to the home page. Each attempt, a retry included, is checked when it leaves: a reminder that a newer one replaced, or that no open request needs, does not leave, and the count is taken again. It is made as an approval when a permission request is open, and otherwise as a question, so the settings of those two events turn it off. Quiet hours hold it, and their end sends only the newest reminder. Both times are limits of the server that tests set, and there is no setting screen.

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
Where: `docs/specs/2026-12-04-interactive-parity-design.md`, "How this design is proven done".
It does not block the move, because the Agent Client Protocol mode stays the default.
