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

## 320. Another local user can hold the website's loopback port while the stack is down

Found on 2026-11-03 while the old client interface was planned. State: open, for the penetration testing sprint.
While the stack is down, another user of the same computer can listen on its loopback port.
A browser then shows that user's page as if it were LGTM Studio.
Hypertext Transfer Protocol Secure (HTTPS) with the server's own certificate would expose such a page, and plain loopback does not.
What must hold: the penetration test decides whether a page on the website's loopback port while the stack is down needs a remedy.
The owner decided on 2026-12-06 that plain HTTP is a normal way to host the product, so a remedy that reaches the website only over HTTPS is withdrawn.
Where: the listen address in `deploy/Caddyfile` and `src/server/internal/config/`.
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

## 984. The product keeps no raw exchange from the real harness adapter

Found on 2026-11-15 while issue 945 was fixed. State: open, narrowed on 2026-12-06.
The signed-in check of Claude Code recorded a real tool call, a permission request and a question.
Selected program transcript records and the matching server request and thread records are kept outside the tracked tree.
The product decodes the adapter's messages and stores the records that the website uses.
The original Agent Client Protocol tool updates, permission and question exchanges, and the native permission hook payload are absent from the retained records.
What must hold: a bounded, redacted recording at the protocol boundaries keeps the original fields and order for those exchanges and can back checks of the pinned adapter.
Where: `src/client/internal/runner/acp_decode.go`, `src/client/internal/runner/acp_wire.go`, `src/client/internal/runner/elicitation.go` and `src/client/internal/runner/native_gate.go`.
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

## 1618. The Browser page cannot open a plain address

Found on 2026-11-23 when the Browser page of the Design view was built. State: parked by the owner on 2026-12-06.
The owner asked for the Browser page to load a plain address, with no command.
A preview still needs a command, a port and a machine, in the website and in section G of the design of part 9.
The owner parked this entry on 2026-12-06 and gave the idea of a full browser inside the website instead, which `docs/features.md` records.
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

## 1627. A repository cannot hold sprints and tasks of its own

Found on 2026-11-24 when identifiers changed to the form "LS-A01-12". State: open, narrowed on 2026-12-06.
The first half is built on 2026-12-05: the server assigns a repository's letters and a project's code once, when it creates the row, in migration `0015_identifiers.sql` of the Projects part.
The web contract carries the stored values for repositories, projects, sprints and tasks, and the website shows them in the project's identifier.
A repository's own sprints and tasks, in the form "LS-12", still have no screen and no place in the contract.
What must hold: a repository can hold sprints and tasks of its own, and their identifiers use the repository's letters and a number.
Added on 2026-12-06: the owner decided on that day that the internal project that holds a repository's agent has the code ZZZ. Since commit `876a3da6`, that project uses up no code of the sequence, so the first project that the owner creates in a repository is A01. Migration `0017_repository_project_code.sql` of the Projects part gives existing internal projects the code ZZZ and renumbers nothing else. It also gives a repository its counter back when the whole allocation went to its internal projects, so that the first project that the owner creates there after the upgrade is A01 (commit `415b1b03`). The board's links of labels accept ZZZ. The merge commit `7f73feea` brought these commits into the trial branch.
Where: `src/contracts/proto/lgtm/v1/work.proto`; `src/server/internal/projects/migrations/0015_identifiers.sql`; the repository's board in `src/frontend/src/screens/`.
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

## 1633. How the server sees a machine's own certificate waits for the design of a proxy

Found on 2026-11-25 while the sprints of the Go rewrite were planned. State: open, decided by the owner on 2026-12-06, for the design of a proxy.
The design says that a machine presents a self-signed certificate made from its own key, but the web server ends the encrypted connection, so the server never sees it.
The challenge that both ends sign already proves the machine.
Row 36 of `.plans/plans/go-s2-stack-web/decisions.md` asked the owner whether the certificate stays.
The owner decided on 2026-12-06 that the certificate stays in the design, and that it is taken up with the design of a proxy.
How the server learns the key of a certificate that the web server holds waits for that design.
Since 2026-12-06, a token carries the owner's public address, the page's plain HTTP address or `LGTM_PUBLIC_URL`, and it carries a pin only for the stack's own proxy.
What must hold: the design of a proxy says how the server sees a machine's own certificate, and the server checks it.
Where: `docs/specs/2026-11-25-go-rewrite-foundation-design.md`; `NormalizeAddress` in `src/server/internal/machines/tokens.go`.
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

## 1653. The macOS installer still needs a reinstall check

Found on 2026-11-26 by the review of item 3 of the plan `go-s3-stack-client`. State: open, narrowed on 2026-12-06.
On 2026-12-06, an install from the served line joined a Mac, received approval, and came online as a user LaunchAgent.
The process type `Background` may slow the harnesses that the client starts, and `Standard` is the likely choice.
The installer calls `launchctl bootout` and then loads the new launch agent, with no intervening wait for the old one to stop.
A reinstall on a real Mac must verify that the old launch agent stops before its replacement starts and check whether `Background` slows the harnesses.
The installer and launch agent are in `deploy/install-client.sh` and `deploy/dev.lgtmstudio.client.plist`. The installer checks are in `deploy/test/installer.sh`.
It does not block the move.

## 1670. The output filter does not know a Claude Code sign-in in the macOS keychain

Found on 2026-11-27 in the second review round of the design for running an agent. State: open, for part 6 of stage 2.
The client's output filter knows the client's own secrets and the sign-in files of Claude Code and Codex in the home folder.
On macOS Claude Code keeps its sign-in in the keychain, which the filter does not read.
An agent that prints that value sends it into the thread on the owner's server.
Part 6 gives the filter every token that the server hands out, but not the owner's own keychain value.
The owner decided on 2026-12-06 that the server supplies every sign-in on macOS. Issue 2068 settles this when built.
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

## 1811. A Mac's client cannot use a Claude Code sign-in made over a remote shell

Found on 2026-11-29 by the adapter preflight on the macOS host. State: open, for part 6 of stage 2.
A sign-in made over a remote shell writes a credentials file, while Claude Code under the client's LaunchAgent reads the keychain.
A lead on that Mac therefore ends signed out.
A sign-in works when the login keychain is unlocked first in the same shell with `security unlock-keychain`.
The owner decided on 2026-12-06 that the server supplies every sign-in on macOS. Issue 2068 settles this when built.
What must hold: a lead on a Mac runs without a sign-in made on that Mac.
Where: `deploy/README.md`; `docs/specs/2026-12-02-server-holds-every-sign-in-design.md`.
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
The cause of `StopOffline` was found and repaired on 2026-12-23 (issue 2551). `CancelIgnoredWhileFull` stays open.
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

## 1914. The keeper's /exit can join a line that the owner left in the program's input box

Found on 2026-12-04 by the builder of item X4 of `docs/specs/2026-12-04-interactive-parity-design.md`. State: open.
An interactive agent's terminal takes the owner's keys at any time, so the owner can leave text in the program's input box without pressing Enter.
The hooks then still report the program as idle.
The keeper closes the program by typing `/exit` and a carriage return, and it does not clear the input box first.
The program would then read the owner's text with `/exit` after it as a prompt, start a turn and not close.
This holds for a stop of an interactive agent and for a change of its run mode to the Agent Client Protocol mode.
What must hold: the keeper clears the program's input box before it types `/exit`, with the key that Claude Code's own program uses for that, and the stand-ins of the checks accept that key.
Added on 2026-12-04: the merge of the screen reader of item X3 changed this fault. The keeper now types only into an empty input box (`SubmitIfEmpty` in `typePrompt`, which moved to `src/client/internal/runner/native_screen.go`), so `/exit` no longer joins the owner's line. With unsent text in the box, a stop of the agent waits its grace time and then ends the program's process group. The fix for the change of run mode is merged on the trial branch: `reserveIdleClose` in `src/client/internal/runner/native_close.go` needs only that no turn is open, and `exitIdle` erases the unsent text before it types `/exit`. The orchestrating session chose on 2026-12-04 that the unsent text goes with the program, and the owner has not confirmed it. A plain stop of the agent is unchanged: `close` in `interactive_session.go` does not erase the box, so with unsent text the program ends only after the grace time.
Where: `close` in `src/client/internal/runner/interactive_session.go`, `exitIdle` in `src/client/internal/runner/native_close.go`, `typePrompt` in `src/client/internal/runner/native_screen.go`, and the stand-ins in `src/client/internal/runner/interactive_keeper_test.go` and `src/linktest/testdata/stand-in/native.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.
Points for a run with the real program, added on 2026-12-04 by the second review of item X4:
- A change to the Agent Client Protocol mode erases the owner's unsent text with Ctrl+U, and with Ctrl+E then Ctrl+U when text stays, before it types `/exit`. Question 10 of `docs/research/2026-12-05-real-claude-code-findings.md` shows that one Ctrl+U erases only to the start of the current row, and that five presses emptied a draft of three rows. `exitIdle` presses up to eight times, so a draft of more rows can stay, and the program then ends after the grace time. A draft with the cursor in its middle was not run.
- When the prompt hook of a turn arrives after the keeper typed `/exit`, the keeper leaves the turn alone and reports NOT_IDLE. The typed `/exit` may then sit in the program's input box, or wait as the program's next prompt, and close the program after the turn. Question 12 of that document shows that `/exit` and Enter while a turn works end the program in 0.35 seconds with no Stop hook, so the program can end after the keeper reported NOT_IDLE. It also shows that `/exit` behind other text is submitted as an ordinary prompt.
- Question 8 of that document shows that `/exit` fires `SessionEnd` with the reason `prompt_input_exit`, and that a command of the program fires no `UserPromptSubmit`, with `/init` as the one exception found. The run did not record the hooks of `/exit` alone, so this point is answered by those two facts and not by a run of its own.
Added on 2026-12-05: part A of issue 1913 is merged, and it changed the close. A stop of the agent and a change of run mode both use `typeExit` in `src/client/internal/runner/interactive_session.go`. It discards unsent text with one Ctrl+C through `DiscardDraft`, waits 1.5 seconds before a second one, and types `/exit` also while a turn works. No Ctrl+U and no Escape remain in the close, so the first point above no longer applies. Question 18 of the research document records the real program's answers. Issue 1998 holds the second point, a typed `/exit` that stays in the input box when its Return is stopped.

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
Since part B of issue 1913 the hook socket and the start's token reach the program and every process that it starts through the environment (`LGTMHOOK_SOCKET` and `LGTMHOOK_TOKEN`), so the penetration test should include a shell process of the agent that tries to forge a hook of that start.
A client that lies about its report is outside the server's checks.
The server tests a lead's allow against the denying rules only on a subject that the client's own report marks as whole, with the field `subject_cut`.
What must hold: the penetration test tries both points, and each confirmed fault gets an issue of its own.
Where: `src/client/internal/runner/native_gate.go`; the hook socket in `src/client/internal/sandbox/`; `wholeSubject` in `src/server/internal/requests/rules.go`; `src/client/internal/runner/requests_classify.go`.
It does not block the move.

## 1929. A turn typed in the terminal can collide with a booked prompt of the keeper

Found on 2026-12-04 by the review of item X1 of `docs/specs/2026-12-04-interactive-parity-design.md`. State: open, narrowed on 2026-12-05 after the merge of item X1, after the merge of part A of issue 1913, and after the merge of the delivery receipt.
An interactive agent's terminal has no holder, so the owner can type and send a turn while the keeper holds a booked prompt that it has not submitted yet.
Item X1 is merged, and the keeper now reports a turn that the owner typed as a turn of its own, which closed issue 1906.
A booked prompt that the program has not taken when the owner's prompt arrives is displaced: it waits in `queued` and is typed when the owner's turn ends.
The wait ends with the prompt's command, and the server then sends the message again when the owner's turn ends, as issue 1941 says.
Since the merge of the delivery receipt on 2026-12-05, the keeper types each message after a marker line of its own, and a prompt hook is the keeper's only when its prompt has that marker line as its first line, for a delivery whose Return the keeper wrote.
A prompt of the owner with exactly the keeper's text therefore stays the owner's, which closed issue 1993, and the keeper no longer models the program's form of a text, which closed issue 1999.
A record of the transcript is matched by the program's prompt identifier when the turn and the record both carry one.
Two cases are left. An owner's prompt that the program runs in a queued turn of the keeper has no text on the server, which is issue 2013. A prompt hook that comes after the receipt's deadline shows the message as a prompt of the owner, which is issue 2014.
What must hold: an owner's turn and a booked prompt each end as one turn, and a prompt shows once, as the message of its sender.
Where: `observe`, `admitNativePrompt`, `deliverNative` and `flushQueue` in `src/client/internal/runner/interactive_session.go`.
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

## 1938. A message steered into an interactive agent's turn can be counted without being used, or be used twice

Found on 2026-12-04 by the second review of item X2 of `docs/specs/2026-12-04-interactive-parity-design.md`. State: open.
The keeper hands a steered message to the program as the output of a hook, and the hook program confirms the hand-over with a receipt.
A receipt can arrive while the program afterwards discards the hook's output.
The keeper then reports a message as steered that the program never used.
When a receipt is lost after the program used the output, the keeper hands the message over a second time with the line "LGTM Studio sent this message before, and it may be a repeat."
The repeat is marked, and it is not prevented.
The repeat mark and the reports that the keeper still owes live in the keeper's memory, so they do not survive the death of the keeper.
What must hold: a steered message is reported as delivered only when the program used it, or the limit is named in the design, and the marks survive a new keeper.
Where: `nativeHookReceipt` in `src/client/internal/runner/native_gate.go`; `settleOwed` and `nativeRepeatLine` in `src/client/internal/runner/native_inbox.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 1939. Three limits of the permission hook of an interactive agent

Found on 2026-12-04 by the second review of item X2 of `docs/specs/2026-12-04-interactive-parity-design.md`, and on 2026-12-05 at the merge of that item with the lead's answers. State: open.
The hook program has a deadline of its own, and it can run out before the keeper's when the connection to the keeper takes longer than the margin of 30 seconds.
The gate handles only the tools that the matcher `claudeNativeGateTools` names, so a tool that a later release of the program adds keeps the program's own dialog until the matcher names it.
The merge marks a tool of a tool server that an interactive agent asks for as whole, so a standing rule of the owner can now answer it, which widens what an allow rule answers and had no second look.
What must hold: the hook's deadline never ends before the keeper's, a tool that the matcher does not know is reported and not silently left to the program, and the rule for tool-server tools of an interactive agent has a review.
Where: `nativeHookAttachLimit`, `nativeTool` and `gate` in `src/client/internal/runner/native_gate.go`; `src/client/internal/runner/native_gate_hook.go`; `claudeNativeGateTools` in `src/client/internal/runner/interactive.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 1940. Five limits of the close of an interactive program at a change of run mode

Found on 2026-12-04 by the second review of item X4 of `docs/specs/2026-12-04-interactive-parity-design.md`, and on 2026-12-05 at the merge of the transcript reader. State: open.
First, `admitKept` saves the marker that keeps the checkout before it checks whether the stop has expired, and a marker lasts until the client's committed release removes it.
A later ordinary stop of the same start then keeps a clean worktree in place of removing it, which errs on the safe side and leaves the worktree behind.
Second, `RefuseInput` waits for the input lock during the admission of `CloseWhenIdle`.
When a page's write to the pseudo-terminal blocks because the program stopped reading, the admission waits too, and the keeper reads no further command, not even a stop.
Third, after three stops without a confirmation the agent shows idle in the interactive mode while its program may be gone, and a message to it then errors at the keeper.
Fourth, a draft of one space with the cursor at its start keeps the screen's mark `ownerBlank`, so the keeper never types `/exit`, and the grace time and the stop end the program.
Fifth, the client answers the command `CloseWhenIdle` as failed when the keeper's connection closes before the keeper's answer, which is the normal end of a close.
The server ignores that outcome, because `ApplyAgentIdleClose` with CLOSING has already cleared the stop that `settleChangeStop` would settle, so the answer has no effect and is wrong in the record.
What must hold: an expired stop leaves no marker, the wait for the input lock has a bound, an agent whose release never came is shown as it is, a blank draft does not stop the close, and a close that succeeded answers as done.
Where: `admitKept` in `src/client/internal/runner/keeper_client.go`; `keepMarkerFor` and `reserveIdleClose` in `src/client/internal/runner/native_close.go`; `RefuseInput` in `src/client/internal/terminal/agent_input.go`; `ownerBlank` in `src/client/internal/terminal/agent_screen.go`; `settleChangeStop` in `src/server/internal/agents/interactive.go`; `src/server/internal/agents/change_release.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 1941. A turn that the owner typed in the terminal has three limits on the server and in the keeper

Found on 2026-12-05 at the merges of the transcript reader and of the second pass of the screen reader, items X1 and X3 of `docs/specs/2026-12-04-interactive-parity-design.md`. State: open.
A turn that the owner typed carries a terminal turn identity and no turn number.
`CancelTurn` names a turn by its number, so the website's cancel cannot name an owner's turn.
A permission request in an owner's turn whose opening the server refused is dropped, because the server finds no turn for its terminal turn identity.
A goal that is cancelled before the keeper typed it makes `typeNativePrompt` return the expired error, and `runInteractive` then ends the agent with the reason "other".
The first two are proven by unit tests only, and no paired check has a request in an owner's turn.
The merge of the delivery receipt on 2026-12-05 closed a fourth limit, a displaced prompt that waited only for the lifetime of its command.
Such a prompt is still reported as withheld when its command ends, and the server now sends it again when the owner's turn ends, with the line of a possible repeat, as one more of its three sends.
The keeper admits that newer dispatch of the same item, and the paired check `TestInteractiveWithheldMessageGoesOutAgain` covers it.
Issue 1929 describes the collision of an owner's turn with a booked prompt.
What must hold: the owner can cancel a turn that the owner typed, a request of such a turn reaches the owner, and a cancelled goal leaves the agent idle.
Where: `admitCancel` in `src/client/internal/runner/turn.go`; `validReportedTerminalTurn` in `src/client/internal/link/replay.go`; `src/server/internal/requests/apply.go`; `typeInitialGoal` and `typeNativePrompt` in `src/client/internal/runner/native_screen.go`; `runInteractive` in `src/client/internal/runner/interactive_session.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 1942. An interactive agent can show the chosen effort beside a model that was read from its terminal

Found on 2026-12-05 at the merge of the transcript reader. State: open.
The keeper reads the model and the effort back from the program, and the server keeps them as observations in columns of their own.
The agent's record gives an interactive agent the observed value where one exists and the chosen value otherwise, for each of the two fields alone.
An agent with an observed model and no observed effort therefore shows the chosen effort beside the observed model, a pair that the program may not run.
What must hold: the shown effort belongs to the shown model, or it is left empty.
Where: `agentCollectionSelect` in `src/server/internal/agents/collection_watch.go`; `applyTerminalProgress` in `src/server/internal/agents/output.go`.
It does not block the move.

## 1943. Four limits of a lead's answers to its workers

Found on 2026-12-04 by the second review of issue 1904. State: open.
`requests_from` of `read_worker` is a position in the list of open requests.
When an earlier request closes between two reads, the later ones move forward by one, and a lead that continues from the old position skips one request until its next read from 0.
A tool that is named by its title counts as whole only when the title was read whole and screening left it unchanged.
Under the streaming filter, a title of exactly 1,024 bytes and some long titles read as not whole, so the owner's standing rules for such a tool stop matching and the request asks the owner.
The race of a reminder with a count of zero is tested through its rule and not through a forced interleaving, because no test seam pauses between the two statements.
A wait notice waits for the next sweep when a lead becomes able to receive between two sweeps.
What must hold: a lead reads every open request once also while requests close, a whole title of any length is read as whole, the reminder race has a test with a forced order, and a wait notice leaves when its lead can receive.
Where: `workerRequests` in `src/server/internal/teams/worker_requests.go`; `titleWhole` in `src/client/internal/runner/acp_wire.go` and `src/client/internal/runner/requests_classify.go`; `reminderDue` in `src/server/internal/notify/reminders.go`; `deliverNoticeNow` in `src/server/internal/agents/sweep.go`.
It does not block the move.

## 1946. A download that is overwritten in place keeps its old checksum

Found on 2026-12-05 by the second review of the fix of issue 1661. State: open.
The server opens each file of the folder named by `LGTM_CLIENT_DOWNLOADS` once at its start and serves every request from that open file.
A tool that overwrites a file in place, without a rename, changes the bytes that the open file reads.
The installer that the server hands out still carries the checksum from the start, so the machine refuses the download.
The image's read-only folder prevents this, and a writable folder named by the setting does not.
What must hold: a running server serves exactly the bytes whose checksum it hands out, for example from a private copy made at its start, or it refuses a folder that can change. A test overwrites a served file in place.
Where: `src/server/internal/clientinstall/clientinstall.go`; `deploy/compose.yaml`.
It does not block the move.

## 1947. The wait for the join hides a state folder that the client cannot read

Found on 2026-12-05 by the second review of the fix of issue 1661. State: open.
The client started with `run --wait-for-join` treats every error of its look for `identity.json` as a missing identity.
When the service's user cannot search a parent folder of the state folder, the client logs that it waits for the join and waits without end.
The ordinary start would have reported the folder as unusable.
What must hold: the wait continues only while the identity file does not exist, and any other error goes to the ordinary start and its message.
Where: `WaitForJoin` in `src/client/internal/app/wait_join.go`.
It does not block the move.

## 1948. The installer's open files stay open after the server stops

Found on 2026-12-05 by the second review of the fix of issue 1661. State: open.
The server's start opens the nine files that it hands out under `/install/` and never closes them.
When the listener cannot open after that point, or a caller stops the server and keeps the process alive, the files stay open until the process ends.
Tests that start the server many times in one process can collect such files.
What must hold: the start closes the installer's files when it fails after loading them, and the server closes them after its requests have drained.
Where: `src/server/internal/app/start.go`; `src/server/internal/clientinstall/clientinstall.go`.
It does not block the move.

## 1949. The sprint 10 stack-service test depends on the caller's file mode mask

Found on 2026-12-05 while the test ran for issue 1661, and seen again at the merge. State: open.
`deploy/test/stack-service-sprint10.sh` creates its scratch home folders with the file mode mask of the calling shell.
Under the mask 002 the home folder is writable by its group, the installer refuses it, and the cases `installer_writes_agent_environment_and_limit` and `installer_refuses_more_than_32_pairs` fail.
Under the mask 022 all nine cases pass.
The same test and `deploy/test/installer-served.sh` also fail when the folder for temporary files lies below a folder that its group can write.
Issue 1926 holds the decision about such a home folder.
What must hold: the test sets its own mask, as `deploy/test/installer.sh` does, and passes under any mask of the caller.
Where: `deploy/test/stack-service-sprint10.sh`; `check_install_folder` in `deploy/install-client.sh`.
It does not block the move.

## 1950. The whole server image check still needs a run on the host

Found on 2026-12-05 by the builder of the fix of issue 1661. State: open, narrowed on 2026-12-06.
On 2026-12-06, one install from the line served by the website on a second Linux machine ended with a joined, approved and online client.
On the same day, one install from the served line on a Mac also ended with a joined, approved and online client running as a user LaunchAgent.
Commit `2f9a84be` removed the `--` after the mode in the installer's `chmod` calls so they work on macOS.
Step 1 of Add a machine can offer the line over plain Hypertext Transfer Protocol (HTTP) on the local network.
`deploy/test/server-image.sh` builds the server image with the three client programs and the three files of the Actions runner and checks the exact list of added files.
The check passed all eight assertions on the worker's change for issue 2085. The host check on the merged image is still due.
It does not block the move, because the build from a checkout still installs a client.

## 1951. A repository's set-up errors when the chosen machine has no keeper for the interactive mode

Found on 2026-12-04 by the check of item X5 of `docs/specs/2026-12-04-interactive-parity-design.md`. State: open, read from the code and not run.
A set-up clones the repository and then starts the repository's agent in the write of the clone's report.
`startSetupAgent` undoes a refused start and keeps the new folder for each refusal in `setupAgentRefusals`.
`ErrLeadInteractiveUnavailable`, the refusal of the interactive mode on a machine without a keeper, is not in that list.
A set-up that asks for the interactive mode on such a machine therefore errors in the write of the clone's report, in place of keeping the folder without an agent.
What must hold: the refusal is in the list, and a test sets up a repository in the interactive mode on a machine without a keeper and finds the folder stored.
Where: `setupAgentRefusals` and `startSetupAgent` in `src/server/internal/projects/setup.go`; `ErrLeadInteractiveUnavailable` in `src/server/internal/projects/create_project.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 1952. Four leftovers of the screens of the run mode

Found on 2026-12-04 by the check of item X5 of `docs/specs/2026-12-04-interactive-parity-design.md`. State: open.
During a change to the Agent Client Protocol mode the keeper refuses the keys of every page, and the keys are dropped without a word while the bar reads "Run mode is changing…".
The comment of `TakeOverTerminal` in the contract does not say that the call is refused on a live agent's terminal with "The agent's terminal takes keys from every attached page."
The mock server has no handler for `ChangeAgentRunMode`, so the change of run mode has no sample.
The counts at the top of `docs/website-checklist.md` name 294 lines, and the list holds 301 after the lines of items X5 and of 2026-12-05.
What must hold: the terminal says that it takes no keys during a change, or the server takes the input away for that time; the comment states the refusal; the mock server answers the change; and the counts are taken again.
Where: `interactive.mode_changing` in `src/frontend/src/texts/en.json`; `src/frontend/src/screens/agent-session.tsx`; `TakeOverTerminal` in `src/contracts/proto/lgtm/v1/terminals.proto`; `src/mock-server/src/engine.ts`; `docs/website-checklist.md`.
It does not block the move.

## 1953. Five limits of the reader of an interactive agent's transcript

Found on 2026-12-04 by the check of item X1 of `docs/specs/2026-12-04-interactive-parity-design.md`, and on 2026-12-05 at its merges. State: open.
When the screen ends a cancelled turn before the program has written "[Request interrupted by user]", the reader can apply that record to the next turn and end it as cancelled.
The Stop hook's `last_assistant_message` is taken as the turn's answer, and when it is not the last text block of the transcript the answer can show twice.
Only the tool Edit gets a difference of the file in the thread.
The end of a turn is reported 0.3 to 2 seconds after the Stop hook, and in that time the screen can already report the terminal as idle.
The status line command that the reader installs calls `/bin/cat` and `/bin/mv` by fixed paths and replaces the program's own status line.
What must hold: an interrupt marker ends only the turn whose prompt precedes it, an answer shows once, every tool that changes a file shows its difference, and the status line command needs no program of the system at a fixed path, as issue 1909 asked of the hooks.
Where: `drainTranscript` in `src/client/internal/runner/native_transcript_session.go`; `nativeTranscriptStatusSetting` in the same file; `src/client/internal/runner/native_transcript_tool.go`; `src/client/internal/runner/native_transcript.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 1956. Creation can accept a first prompt with silently truncated phase instructions

Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 1). State: open.
`StepsMessage` in `src/server/internal/workflow/gates.go` cuts the message of a phase's steps to 32,768 bytes on a character boundary, and it does not say that it cut.
`FirstPrompt` measures the goal and the message after that cut.
A valid first phase with long steps and many long block names therefore renders a cut message, and a short goal still fits beside it.
The reviewer's probe in the Workflow package got 32,765 bytes that end before the settings and the moves, and a goal of one byte was accepted with them.
The project then starts with incomplete instructions, against the rule of issue 1894 that nothing is cut.
What must hold: creation measures the whole message of the phase, or the renderer reports the cut and creation refuses that first prompt.
Where: `StepsMessage` and `FirstPrompt` in `src/server/internal/workflow/gates.go`; `saveProjectAndStart` in `src/server/internal/projects/create_project.go`.
It does not block the move.

## 1957. A valid phase can leave its lead unable to open another session

Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 2). State: open.
A lead that opens a fresh session hears its goal, the steps of its project's current phase and the owner's message in one input.
`validMessageText` in `src/server/internal/agents/resume.go` refuses that input when it exceeds 32,768 bytes, and nothing is cut.
A goal that fit beside the steps of 1 Define can fail beside the longer steps of a later phase, and the steps come from the kept workflow, so an edit of the override does not help.
Since 2026-12-24, an owner's message that does not fit beside them is delivered on its own after the opening turn.
Without room for the goal and the steps, a manual Resume leaves the lead ended and shows "The goal or message is invalid.", which names neither the steps nor the limit.
By the reviewer's reading, an automatic resume clears its retry mark and keeps the earlier failure reason.
The builder of issue 1894 listed the same point.
What must hold: the room for the goal and the steps is reserved when a goal is accepted and when a phase is entered, and the refusal names its cause.
Where: `resumeFolder` and `validMessageText` in `src/server/internal/agents/resume.go`; `OpeningSteps` in `src/server/internal/board/stages.go`; `src/frontend/src/server/agent-actions.ts`; `src/frontend/src/server/agent-copy.ts`.
It does not block the move.

## 1958. A fresh session can receive the current phase's steps twice

Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 3). State: open.
A move of a project tells the lead the steps of the new phase through a message that waits while the lead is ended.
When the lead's first start failed before it saved a session, and the owner agrees the end result in that time, the project moves to 2 Design and the message waits.
The resume then opens a fresh session, and `leadOpeningSteps` adds the steps of 2 Design to its opening input.
When the new start reports, `sendWaitingNotices` in `src/server/internal/agents/reports.go` delivers the waiting message, which holds the same steps.
Nothing matches the waiting message to the opening input.
This was read and not run.
What must hold: a fresh opening that holds a phase's steps consumes the waiting message of the same entry into that phase, and the owner's agreement still arrives as a notice.
Where: `src/server/internal/board/end_result.go`; `MoveProject` in `src/server/internal/board/stages.go`; `src/server/internal/agents/resume.go`; `sendWaitingNotices` in `src/server/internal/agents/reports.go`; `src/server/internal/agents/sweep.go`.
It does not block the move.

## 1959. An existing sprint can be edited while its project still waits to enter a newly available phase

Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 4). State: open.
A project made under a workflow without a project phase has no stage.
`stageOrLateEntry` in `src/server/internal/board/stages.go` enters the first project phase later, and only five paths call it: the lead's and the owner's move of the project, the write of the end result, the owner's end-result calls, and the planning check.
`UpdateSprint` in `src/server/internal/board/sprints.go` and the other writes of sprints, tasks and posts do not call it.
After the override is removed, the lead can therefore rename its sprint while the project still has no stage and the lead has heard no steps.
What must hold: every write of the Board in a project, by the lead or by the owner, makes the late entry first, reads excluded, and a test edits an existing sprint as the first write after the override is removed.
Where: `stageOrLateEntry` in `src/server/internal/board/stages.go`; `UpdateSprint` in `src/server/internal/board/sprints.go`; `src/server/internal/board/end_result.go`.
It does not block the move.

## 1960. First-turn usage can follow the phase at report time when a lead's start is queued again

Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 5). State: open.
`FirstStartQueued` writes the phase of the opening turn into `opening_stages` only for the start that creates the project.
A fresh session that `resumeFolder` queues has a new start identifier and no row.
`TurnStage` in `src/server/internal/board/turn_stage.go` then books its first turn to the phase that the project is in when the start reports.
When the project moves between the queueing and the report, the turn whose input held the steps of 1 Define counts in 2 Design.
A first start that is queued without a stage has no row either, so an owner's action that creates the stage before the report moves its first turn into a project phase.
The paired account usage check moves a project only after the first turns, which the builder of issue 1894 listed too.
Only the Board test `TestOpeningTurnKeepsItsQueuedPhase` covers the order.
What must hold: every queued fresh opening records its phase, an empty phase included, and the paired account usage check moves a project between the queueing and the report of a start.
Where: `FirstStartQueued` in `src/server/internal/board/stages.go`; `src/server/internal/agents/resume.go`; `src/server/internal/board/turn_stage.go`; `src/linktest/account_usage_test.go`.
It does not block the move.

## 1961. Opening-stage rows survive the commands they describe

Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 6). State: open.
The table `opening_stages` gets one row for the first start of every project that has a stage.
No statement of the server deletes a row.
The row stays after its turn is booked, after its command is pruned, after a first start that failed, and after its project is deleted.
The table has no reference to the project or to the agent, so no deletion elsewhere removes the row.
The builder of issue 1894 listed the same point.
What must hold: the usage write that reads a row removes it, and a start that is settled or pruned without that write removes its row.
Where: `src/server/internal/board/migrations/0010_opening_stages.sql`; `src/server/internal/board/turn_stage.go`; `src/server/internal/link/outbox_sweep.go`; `src/server/internal/projects/project_settings.go`.
It does not block the move.

## 1962. A fresh session in a sprint-only project records different text from its opening input

Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 7). State: open.
`resumeFolder` in `src/server/internal/agents/resume.go` composes the opening input of a fresh session from the goal, the steps and the owner's message.
It copies the composed text to the opening thread item only when the steps are not empty.
A work project without a stage has no steps, so its fresh session receives the goal and then the message, and its thread item holds only the message.
The thread then does not show what the lead received.
What must hold: the opening item of a fresh session of a work project's lead holds the composed input, also without a stage.
Where: `resumeFolder` in `src/server/internal/agents/resume.go`.
It does not block the move.

## 1963. The paired prompt checks accept missing phase text and can strip added text from a team-lead task

Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 8). State: open.
`requireFirstPhaseSteps` in `src/linktest/first_prompt_test.go` checks the goal, the heading and that the phase's raw steps occur once.
An opening input without the settings and the moves of the phase therefore passes.
`openingGoal` cuts the goal of every start that has the lead tool set and no saved session.
A team lead also starts with the lead tool set, so a fixture that uses the helper accepts a team lead's task with phase text behind it.
By the reviewer's reading, the newline test of the interactive screen check adds nothing, because the compared prefix already holds newlines.
What must hold: the opening check compares the whole expected message of the phase, and the goal is cut only where the check knows that the agent is the lead of a work project.
Where: `requireFirstPhaseSteps` and `openingGoal` in `src/linktest/first_prompt_test.go`; `src/linktest/part_three_b_fixture_test.go`; `src/linktest/interactive_screen_test.go`.
It does not block the move.

## 1964. The stand-in ignores scripted actions after the first line of later pasted prompts

Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 9). State: open.
The stand-in of the interactive program now reads a bracketed paste as one prompt.
It passes only the first line of every prompt to its script interpreter, because the goal of an opening input is its first line.
It does so for later prompts too.
A fixture message of two lines with a scripted action on its second line, such as a hold, is journalled whole and its action never runs.
What must hold: the stand-in cuts the phase message only from a scripted opening input, and it passes every line of a later prompt to the interpreter.
Where: `src/linktest/testdata/stand-in/native.go`; `src/linktest/testdata/stand-in/native_mode.go`.
It does not block the move.

## 1965. A loaded project without a stage opens the Define view

Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 10). State: open.
`inDefine` in `src/frontend/src/server/work-records.ts` returns true for a project without a stage record.
That covers the time before the stage watch has loaded.
It also holds after the watch has loaded with no record, which is the state of a project under a workflow without a project phase.
`homeTab` in `src/frontend/src/define.ts` then sends the owner to an empty End result view, while the All projects table shows a dash for the same project.
What must hold: the page keeps its loading state until the stage watch has answered, and a project that then has no stage opens on its normal view.
Where: `inDefine` in `src/frontend/src/server/work-records.ts`; `homeTab` in `src/frontend/src/define.ts`; `src/frontend/src/screens/mission.tsx`.
It does not block the move.

## 1966. Status can hide valid moves after a project keeps an older workflow

Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 11). State: open.
A project's stage keeps a copy of the workflow that was effective when the project entered its phase, and the Board moves the project by that copy.
The website reads the phases and the moves from the workflow that is effective now (`phasesOf` and `projectMoves` in `src/frontend/src/server/work-records.ts`).
When the repository's or the server's workflow changes, the Status view and the All projects table can show the bare identifier of the phase, highlight no phase, and omit a move that the Board still accepts.
The first review of issue 1894 found the same (finding 9), and the builder left it for this entry.
What must hold: the website names the phases and offers the moves from the workflow that the stage kept, through the stage watch or through a read by the kept workflow's SHA-256 (Secure Hash Algorithm, 256 bits).
Where: `src/server/internal/board/stages.go`; `src/server/internal/workflow/service.go`; `ServerOverview` in `src/frontend/src/screens/workflow.tsx`; `src/frontend/src/server/work-records.ts`.
It does not block the move.

## 1970. A request that the owner refused in the program's own dialog never closes as denied

Found on 2026-12-05 at the merge of part B of issue 1913 into the trial branch. State: open.
By the checker's run of the pinned program 2.1.331, a refusal in the program's dialog, with Escape or with the choice "No", is followed by no hook at all, and the waiting permission hook keeps running.
The keeper therefore learns nothing of the refusal.
The request stays open until the gate sees that its turn is over.
It then closes as withdrawn, or as "turn ended" when the server applied the end of the turn first.
The server can store a denial from the terminal, but no keeper sends one.
The tool did not run, so the fault is in the record and in a card that stays open after the owner's answer.
What must hold: a request that the owner refused in the terminal closes soon after the refusal, as denied by the owner.
Where: `gate` and `finishTerminalPermission` in `src/client/internal/runner/native_gate.go`; `ApplyRequestClosed` in `src/server/internal/requests/close.go`.
It does not block the move.

## 1971. A card's answer in the instant before a terminal allow arrives ends as not delivered although the tool ran

Found on 2026-12-05 at the merge of part B of issue 1913 into the trial branch. State: open.
The server stores a card's answer and closes the request before the command AnswerRequest reaches the machine.
When the owner allowed the same call in the terminal in that instant, the keeper's report of the close finds the request closed and changes nothing.
The keeper then fails the command, because the request no longer waits (`nativeAnswerGone`).
`SettleAnswer` marks the request as not delivered.
The tool ran on the terminal's allow, and the record does not say so.
What must hold: a request whose call ran on an allow in the terminal is recorded as allowed by the owner, also when a card's answer was stored first.
Where: `ApplyRequestClosed` and `SettleAnswer` in `src/server/internal/requests/close.go`; `answer` and `admitNativeAnswer` in `src/client/internal/runner/native_gate.go`.
It does not block the move.

## 1972. Two waiting calls with the same input in one prompt cannot be told apart

Found on 2026-12-05 at the merge of part B of issue 1913 into the trial branch. State: open.
The input of the program's permission hook holds no identifier of the tool call.
The keeper matches a call that ran to a waiting request by the session, the prompt, the tool and the tool's input.
`finishTerminalPermission` closes nothing when two waiting requests match.
An allow in the terminal for one of two such calls therefore closes neither request, and both stay open until a card answers them or their turn ends.
What must hold: each allow in the terminal closes one of the matching requests, for example the oldest.
Where: `finishTerminalPermission` and `nativeGateCall` in `src/client/internal/runner/native_gate.go`.
It does not block the move.

## 1973. The hook token is masked through an option whose name speaks of another harness

Found on 2026-12-05 at the merge of part B of issue 1913 into the trial branch. State: open.
`bindNativeHooks` adds the token of a start's hooks to the start's output filter through the option `maskAntigravity`.
That option was made for the secrets of the Antigravity harness, and the keeper sets it for every start.
Without the option, `bindNativeHooks` falls back to `MaskSignIn` of the sign-in store.
The name hides that the option masks a secret of every interactive start.
What must hold: the option has a name that says that it masks the secrets of a start, and both users call it by that name.
Where: `bindNativeHooks` in `src/client/internal/runner/native_gate.go`; `maskAntigravity` in `src/client/internal/runner/acp.go` and `src/client/internal/runner/keeper.go`.
It does not block the move.

## 1974. The test pool cannot run a subset of a package's tests

Found on 2026-12-05 at the merge of part B of issue 1913 into the trial branch. State: open.
`scripts/go-test-pool.sh` starts one process for each top-level test of a package, with `-test.run` set to that test's name.
The flags after `--` follow that flag on the command line.
A `-test.run` after `--` therefore replaces the name in every process, so each process runs the whole subset, and the subset runs once for each test of the package.
A subset of the paired checks needs a test binary that is compiled by hand and one process for each test.
What must hold: the pool takes a pattern of test names and starts only the tests that match it.
Where: `scripts/go-test-pool.sh`.
It does not block the move.

## 1975. The check of the real Claude Code program does not run the keeper's own typing code

Found on 2026-12-05 by the checker of part B of issue 1913. State: open, restated on 2026-12-05 after the merge of part A of issue 1913.
The scripts of the check are in `scripts/real-program-check/` since the merge of part A, and this entry is now confirmed by reading.
The program and the substitute of the model run inside a namespace that holds only loopback.
The keeper does not run in the check at all.
The check `keeper_forms` types what a copy of the keeper's rule in Python returns (`keeper_prompt` in `checks.py`), which follows `newNativePrompt` line by line.
A fault in the keeper's own code between that rule and the terminal, such as its pause before the Return or its check of the owner's input, is therefore not seen by the real program.
By the builder's account, the keeper's guard needs files that the superuser owns, so the keeper cannot run inside the unprivileged namespace.
The builder's plan is a keeper on the host that starts a wrapper, which enters the loopback namespace with the harness profile folders hidden behind empty folders.
What must hold: one opening paste goes through the keeper's own typing code into the pinned program, sealed as the other checks are, or the check's document says what the keeper can reach from outside the namespace.
Where: `keeper_prompt` and `keeper_forms` in `scripts/real-program-check/checks.py`; `typeNativePrompt` in `src/client/internal/runner/native_screen.go`; `docs/research/2026-12-05-real-claude-code-findings.md`, "Proof that nothing left the machine".
It does not block the move.

## 1976. Git operations and shell launches open a checked folder again by its path

Found on 2026-12-05 by the two reviews of issue 1718. State: open, a security limit.
The client checks the attachment mark of a folder and then uses the folder by its path.
A direct start keeps the checked descriptor of the working folder, but `readAttachmentMark` opens the Git folder again by its path.
The Git folder that was checked and the Git folder whose mark was read can therefore differ.
The creation of a worktree, the pack of a test run's source, a merge, a push, an action run, the labels of files, a preview and a terminal also open the path again after the check.
A folder that is replaced between the check and that second open is used.
This is the class of issue 1685, and it waits for the same repair.
What must hold: the mark is read through the checked Git association, and every operation uses the folder that was checked, through the checked descriptor or with a second check after it opens the folder.
Where: `readAttachmentMark` and `checkMark` in `src/client/internal/folders/attachment_mark.go`; `OpenAttached` in `src/client/internal/folders/reserved.go`; `openAttachedWorktree` in `src/client/internal/runner/worktree.go`; `packCheckout` in `src/client/internal/link/folder_command.go`; `src/client/internal/folders/merge.go`; `src/client/internal/link/commands.go`; `src/client/internal/actions/run.go`; `src/client/internal/labels/labels.go`; `src/client/internal/previews/run.go`; `terminalFolder` in `src/client/internal/serve/dispatch.go`.
It does not block the move.

## 1978. A refused preview first shows a generic failure, and keeps it when the detailed report is lost

Found on 2026-12-05 by the second review of issue 1718. State: open, narrowed on 2026-12-06 at the merge of the removal of the attachment mark (issue 2033), which replaced the sentence of a refused folder.
The client refuses a preview whose folder fails its target, and it sends the refusal's report beside the command's outcome.
The link can settle the failed `RunPreview` command before that report has a number.
The server then stores "The machine did not start the preview.", and the page shows that sentence.
The page shows the client's sentence of the fault, such as "The folder at this path holds another repository.", only when the later report arrives.
It keeps the generic sentence when the client stops in between.
An action run reports the changed folder through its durable end record and has no such gap.
What must hold: the report of a refusal has its number before the command settles.
Where: `Run` in `src/client/internal/previews/run.go`; `settleRun` in `src/server/internal/previews/service.go`; `src/frontend/src/screens/browser.tsx`.
It does not block the move.

## 1981. The calls of the checkout service, a branch log and an agent's test snapshot name no folder target

Found on 2026-12-05 by the second review of issue 1718. State: open.
Issue 1718 gave a folder target to a start, an action run, a preview, a terminal, the pack of a test run's source, a merge, a push and the labels of files.
The calls of the checkout service still carry only the path of the checkout.
These are `WriteFile`, `GitStage`, `GitDiscard`, `GitCommit`, `GitMergeRef`, `GitResolve`, `GitFinishMerge`, `CreateEntry`, `MoveEntry`, `DeleteEntry` and `RestoreArchived`, and the calls that read and list files, Git, actions, the map and the archive.
Through the website, the owner can therefore read and change a folder that replaced the attached one.
`ReadBranchLog` opens the folder with the check of the path and the first commit only, so it reads the history of a replacement with the same history.
The agent's tool `RunTests` snapshots the checkout of its start by its path, with no second check.
What must hold: every call of the checkout service names the attachment's target at the shared checkout boundary, and the client checks it before it reads or writes; a branch log and a test snapshot do the same, or are shown to need no check.
Where: `src/server/internal/checkouts/service.go`; `src/contracts/proto/lgtm/link/v1/serve.proto`; `src/client/internal/serve/dispatch.go`; `ReadBranchLog` in `src/client/internal/folders/branch_log.go`; `packTestSource` in `src/client/internal/runner/tools_socket.go`.
It does not block the move.

## 1983. The hook socket of an interactive agent can exceed the length limit of a socket path

Found on 2026-12-05 in the test runs of the merges of issues 1913 and 1718. State: open.
`openHookSocket` builds the path of the runner's hook socket as the client's state folder, then `runner`, then `hooks.sock`.
The path of a socket is limited to 108 bytes on Linux and to 104 bytes on macOS.
When the client's state folder is deep, the listen fails.
`bindNativeHooks` turns every failure into the same error, so the start of the interactive agent errors with "The agent session could not be set up."
Neither the log nor the website says that the path was too long.
On 2026-12-06, three runner checks reproduced the failure under a long temporary folder.
They are `TestInteractiveKeeperTypesMessagesInTheProgramsForms`, `TestCloseWhenIdleWithoutTheDecisionClosesNothing` and `TestNativeCancelDuringThePasteAbandonsTheReturn`.
All three start an interactive agent through the shared runner fixture, which puts its state below the test temporary root.
On 2026-12-24, 21 tests of the runner's agents package failed with a temporary folder of 112 characters.
The review of the cleanup saw nine failures with another long folder, and none with a short one.
The tools socket and the usage socket are built the same way, in `src/client/internal/runner/tools_socket.go` and `usage_relay.go`.
Inside a keeper the sockets lie in a short private folder, and `validKeeperSocketDir` checks their length.
What must hold: the runner's sockets lie at a path whose length is checked, and a start that fails for the length says so. The runner checks also pass when the test temporary root is deep.
Where: `openHookSocket` and `bindNativeHooks` in `src/client/internal/runner/native_gate.go`; `newRunnerFixture` in `src/client/internal/runner/runner_test.go`.
It does not block the move.

## 1984. Sandbox tests fail in the pool for reasons of the test host

Found on 2026-12-05 in the test run of the merge of issue 1718 into the trial branch. State: open, narrowed on 2026-12-24.
Eight tests of `src/client/internal/sandbox` fail when the temporary folder of the run lies under `/var/tmp`.
Bubblewrap then reports that it cannot make the parents of a folder under that path.
`TestSandboxedLaunchThroughTheGuard` of the runner fails for the same reason, and it also fails when a parent of the temporary folder is writable by its group, with "guard journal is unavailable".
All nine pass with a temporary folder whose parents only the user can write and which is not under `/var/tmp`.
The test host keeps `/tmp` in memory, so a full run needs such a folder on disk.
`TestReattachAfterNewStream` of the server's terminals showed a real fault, which commit `7fbc4b153` repaired.
What must hold: the sandbox tests run with a temporary folder on disk, or their failure names the folder as the cause.
Where: `src/runner/internal/sandbox/`; `src/runner/internal/agents/sandbox_launch_test.go`.
It does not block the move.

## 1985. A shown dialog is read without a check of the machine's connection

Found on 2026-12-05 by the second review of issue 1931. State: open.
The server marks the dialog of an interactive agent as shown, and the agent's record, the lead's list of waits, the wait notice and the owner's reminders read only that mark.
A machine that connects again before the server sees its old stream end replaces the connection's row.
`Disconnect` of the old stream then finds no row and returns before it runs the part hook `StreamClosed`, so the machine's shown dialogs stay shown while the new stream replays.
A confirmation that runs while a disconnect deletes the connection can also commit the mark after the disconnect.
Both marks last until the next sweep, whose `ForgetUnconnectedDialogs` forgets them.
The unit test of the connection sets the readiness directly and calls the hook without removing the connection.
What must hold: every read of a dialog requires a connection of the machine that has caught up; a stream that replaces another saves the machine's agents on the watch; a test shows both cases through the entry points of the link.
Where: `Disconnect` in `src/server/internal/link/presence.go`; `confirmDialogs`, `dialogWaits` and `TerminalStreamClosed` in `src/server/internal/agents/terminal_dialog.go`; `src/server/internal/agents/collection_watch.go`; `readOpenRequests` in `src/server/internal/notify/reminders.go`.
It does not block the move.

## 1986. A close that arrives late shows a dialog that lasted less than three seconds

Found on 2026-12-05 by the second review of issue 1931. State: open.
The keeper reports the state of a terminal only when the state changes, and a heartbeat carries no time of the terminal.
On a stream that has caught up, the server's timer marks a dialog as shown three seconds after the open report.
A dialog that closed after one second, whose close report reaches the server after five seconds, is therefore shown on the bell and to the lead for two seconds.
What must hold: the keeper sends a second waiting report after three seconds of waiting without a break, and the server shows a dialog for the first time only after that report.
Where: `reportScreen` in `src/client/internal/runner/native_screen.go`; `applyTerminalDialog` and `confirmDialogLater` in `src/server/internal/agents/terminal_dialog.go`.
It does not block the move.

## 1987. A slow clock of a machine makes a new dialog count and remind the owner at once

Found on 2026-12-05 by the second review of issue 1931. State: open.
The wait at a dialog begins at the time at which the keeper observed it, by the machine's clock.
A time ahead of the server's clock is replaced by the server's clock, and a time behind it is kept.
A machine whose clock is one hour slow therefore reports a dialog that the next sweep counts at once.
The lead's notice and the owner's first reminder, which is due after 15 minutes, are then due at once as well.
What must hold: the three seconds are measured on the machine as elapsed time, and the age of a wait for the notice and the reminders is counted by the server's clock or by a known difference of the clocks; a test covers a slow clock for the first showing and for the first reminder.
Where: `applyTerminalDialog` and `confirmDialogs` in `src/server/internal/agents/terminal_dialog.go`; `src/server/internal/agents/sweep.go`; `src/server/internal/agents/worker_waits.go`; `readOpenRequests` and `reminderDue` in `src/server/internal/notify/reminders.go`.
It does not block the move.

## 1988. A reminder that is held or sent again keeps the event that it was made with

Found on 2026-12-05 by the second review of issue 1931. State: open.
A reminder for a dialog alone is made as a question.
When it waits for its delivery, for example in quiet hours, and a permission request opens before it leaves, `refreshReminder` writes the new counts into the title.
The stored event stays the question, and the decision about quiet hours stays the one of a question.
With reminders for approvals turned off, the owner is then reminded of a permission request that would make no reminder by itself.
What must hold: before a held or repeated reminder leaves, its event is chosen again from the open requests and dialogs, and a reminder whose event is turned off does not leave.
Where: `refreshReminder` and `reminderEvent` in `src/server/internal/notify/reminders.go`; the claim of a delivery in `src/server/internal/notify/carriers.go`.
It does not block the move.

## 1989. A dialog whose rows join into a registered secret is withheld for its whole wait

Found on 2026-12-05 by the second review of issue 1931. State: open.
The keeper joins the rows of a dialog without the spaces and box borders at their edges, and withholds the whole text as `[redacted]` when the joined rows hold a registered secret.
It cannot mask the secret alone, because the screen does not record where the program wrapped a line.
Two separate rows give the same result: an option that ends in the first half of a registered value, followed by a row that begins with the second half.
The owner then sees no text of the dialog on the bell and on the chat page until the dialog changes.
What must hold: the screen records for each row whether it continues the row before it, the keeper joins only such rows, and a secret that a wrap divides is masked in its place.
Where: `screenDialog` and `joinDialogRows` in `src/client/internal/runner/native_screen.go`; `dialog` in `src/client/internal/screen/rules.go`; `src/client/internal/screen/screen.go`.
It does not block the move.

## 1996. An early Escape or Ctrl+C of the owner can leave the next prompt on the cancelled turn

Found on 2026-12-05 by the second review of part A of issue 1913, and confirmed by reading at the merge of part A. State: open.
The keeper ends a turn of the owner as cancelled when the owner pressed Escape after the turn's submission and the screen returned from work to the editor on a settled reading.
An Escape before the keeper sampled a working screen leaves `sawWork` unset, so the turn stays open.
A prompt hook that is handled after the Escape samples an input revision that already holds the Escape, so the turn also stays open.
The owner's next prompt is then queued behind the cancelled turn.
A fresh prompt within about 0.2 seconds of the return to the editor can be queued in the same way, because the turn is retired only on the next settled reading.
Ctrl+C interrupts a working turn as Escape does, and the terminal counts only Escape as the owner's interrupt.
What must hold: the keeper records the order of the owner's Enter and interrupt keys and applies them with the hooks in that order, apart from the keys of a permission dialog.
Where: the input revision in `src/client/internal/terminal/agent_screen.go`; `trackNativeScreenLocked` in `src/client/internal/runner/native_screen.go`; `observe` in `src/client/internal/runner/interactive_session.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 1997. A key in the program's own permission dialog can be taken as the cancel of the whole turn

Found on 2026-12-05 by the second review of part A of issue 1913, and confirmed by reading at the merge of part A. State: open.
The terminal counts every Escape of the owner as an interrupt, also one that the owner presses in the program's own permission dialog.
`trackNativeScreenLocked` cancels the turn when such an Escape is followed by a settled return to the editor.
The cancel drops the prompts that wait in the program's queue and retires the held request as withdrawn.
The pinned program does interrupt the turn after a refusal in its dialog, so the cancel is right in that case, and issue 1970 holds the request that then never closes as denied.
The keeper cannot tell that case from a return to the editor that comes before a real boundary of the turn.
The merge kept part B's rule for an allow: `finishTerminalPermission` matches the call's `PostToolUse` to the one held request of that call.
A second point is in the screen rules. A dialog rule accepts its heading on any row above a matching last row, also when another region of the screen drew the heading.
An old heading in the program's output and the footer of another overlay can therefore read as a waiting dialog.
What must hold: the keys of a dialog are kept apart from the interrupts of a turn, and a dialog is read only when its heading and its footer belong to the same drawn dialog.
Where: the input revision in `src/client/internal/terminal/agent_screen.go`; `trackNativeScreenLocked` in `src/client/internal/runner/native_screen.go`; `gate` in `src/client/internal/runner/native_gate.go`; the heading search in `src/client/internal/screen/rules.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 1998. A close whose Return is stopped leaves `/exit` in the owner's input box

Found on 2026-12-05 by the second review of part A of issue 1913, and confirmed by reading at the merge of part A. State: open.
`typeExit` types `/exit` into the empty input box and then waits for a short pause before the Return.
When a prompt hook arrives in that pause, the step before the Return returns `errNativeExitStopped`, and the Return is not written.
The typed `/exit` stays in the input box, and the input box returns to the owner.
The owner's next Enter then closes the session.
Issue 1914 named this point for a run with the real program, before part A changed the close.
Since the merge of the delivery receipt on 2026-12-05, a message of the server whose Return the keeper abandons, because of a cancellation or the end of the attempt or of the command's validity, is marked for the restore rule, which erases the paste.
A message whose command's context ends during the pause before the Return still stays in the input box, because that path marks nothing for the restore rule.
Issue 2008 holds the paste of a delivery whose receipt expired.
What must hold: the keeper clears what it typed, under its input revision, before the input box returns to the owner, or the typing and the Return of a command are one step for the guard.
Where: `submit` in `src/client/internal/terminal/agent_screen.go`; `typeExit` in `src/client/internal/runner/interactive_session.go`; `submit` in `typeNativePrompt` in `src/client/internal/runner/native_screen.go`; `src/client/internal/runner/native_close.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2000. The check of the real program has gaps in its isolation through launch and cleanup

Found on 2026-12-05 by the second review of part A of issue 1913, and confirmed by reading at the merge of part A. State: open.
`checked_program` in `drv.py` checks the digest of the program's copy once for each process and then returns its path.
Each launch opens that path again, so a copy that is replaced between two launches runs unchecked.
`prove_isolated` requires that the only network interface is named `lo` and that the script runs from the neutral mount.
It does not read the interface's loopback flag or the identity of the mount.
The cleanup in `run.sh` ends processes by the path of the copy on the host, and the program ran under the mount's path inside the namespace.
A process that outlives the driver is therefore outside the cleanup.
The run of 2026-12-05 on the merged tree left no process, and the launch environment is a fixed list with a throwaway home folder and no sign-in.
What must hold: each launch runs the checked bytes, the namespace is proven by its flags, and every process of a check is reaped by its group.
Where: `checked_program`, `prove_isolated` and the launch in `scripts/real-program-check/drv.py`; the cleanup in `scripts/real-program-check/run.sh`.
It does not block the move.

## 2001. The check of the real program can pass with missing evidence of a delivery

Found on 2026-12-05 by the second review of part A of issue 1913, and confirmed by reading at the merge of part A. State: open.
The queue case of `keys_working` requires the counts of the hooks, and it can pass with no request to the substitute that holds the queued text.
`keeper_forms` accepts any request that holds a message's marker, so a request that is sent twice, or a marker from another message, passes.
`run.sh` does not read the exit status of a check's process. It reads only whether the result file exists and holds no failure mark.
A process that fails after it wrote its result file therefore passes.
The checks type a copy of the keeper's rule and not the keeper's own code, which is issue 1975.
What must hold: each case requires the exact prompt in the intended request and the order of the requests, and a failed process of a check fails the run.
Where: `keys_working` and `keeper_forms` in `scripts/real-program-check/checks.py`; the run of the checks and the count of failures in `scripts/real-program-check/run.sh`.
It does not block the move.

## 2002. The stand-ins of the interactive program hide faults of cancellation, of dialogs and of exact paste forms

Found on 2026-12-05 by the second review of part A of issue 1913, and confirmed by reading at the merge of part A. State: open.
The Go stand-in erases a draft on Ctrl+C and never interrupts a turn with it.
It ignores Escape outside the program's own permission dialog, and it draws the same footer during a turn as at rest.
It trims a paste, and it counts code points where the pinned program counts units of UTF-16.
It records the end of the session also when the `SessionEnd` hook failed, and the paired check of the run mode reads that record.
The Python stand-in decides the pasted form with a fixed number of line breaks, whatever the rows of the screen are.
It does not put a submitted prompt back into the input box on an Escape before the first output.
The merge of part A added one limit. The Go stand-in runs a text that begins with `!` as the owner's shell command, because the paired check of the terminal's answer types one as the owner, and the stand-in cannot tell who typed it.
It writes such a text into `native-commands-<session>.jsonl`, which no check reads, and it ends with status 3 only on a command other than `/exit`, `/clear` and a shell command.
A keeper that typed a message beginning with `!` as it is would therefore show as a shell turn of the owner in a paired check, and only the unit tests with the Python stand-in fail on it directly.
`TestNativeIdleScreenNeverEndsAHookTurn` runs for 30 milliseconds, so it cannot tell the present rule from the removed rule that ended a turn after five seconds.
What must hold: both stand-ins follow the recorded program in these cases, the paired checks observe them, a paired check fails on a shell command that its owner did not type, and the test of the idle screen spans the removed time.
Where: `src/linktest/testdata/stand-in/native.go`, `native_forms.go`, `native_hooks.go` and `native_screen.go`; `fakeNativeProgram` in `src/client/internal/runner/interactive_keeper_test.go`; `src/client/internal/runner/native_review_round_test.go`.
It does not block the move.

## 2003. The website picks 85 refusals of the server and the engine by their English sentence

Found on 2026-12-05 by the handoff of the text catalog work of issue 1813. State: open.
The website compares 85 sentences that the server or the engine sends with fixed English strings, and it shows its own catalog text for each match.
These are 47 sentences in `server/agent-copy.ts`, 15 in `server/folders.ts`, 14 in `server/checkouts.ts`, 5 in `server/attachments.ts`, 3 in `server/requests.ts` and 1 in `live/terminal.tsx`, all under `src/frontend/src/`.
Three more refusals are parsed from their sentence: the unavailable isolation in `server/agent-copy.ts`, the attachment that is larger than 100 megabytes in `server/attachments.ts`, and the reserved configuration key in `server/agent-files.ts`, also under `src/frontend/src/`.
A public refusal of the contract carries only a Connect status and a sentence, and one status such as `NotFound` stands for several causes.
The link-level enums `FolderRefusal` and `RepositoryRefusal` in `src/contracts/proto/lgtm/link/v1/folders.proto` do not reach the website.
A change of wording on the server therefore drops the website's text without any error, and a second language cannot be added.
The section "Needs a reason code" of `.foundry/go-rewrite/results/w4-texts.md` lists each sentence with its line and a proposed reason value.
What must hold: a refusal that the website shows carries a reason code and the values of its sentence in a Connect error detail of the contract, and the website picks its catalog text by that code.
Where: `src/contracts/proto/lgtm/v1/`; the seven files of the website named above; the server's refusals in `src/server/`.
It does not block the move.

## 2004. Some visible texts of the website are still in code

Found on 2026-12-05 by the check of the text catalog work of issue 1813. State: open.
The extraction script classifies some texts that a person reads as not texts, so they stay in code.
Examples are "End-result page", "Not written" and "Not fixed {n}" in `screens/workflow.tsx`, and "Always allow" and "Always deny" in `ui.tsx`.
The title "LGTM Studio" and the sentence shown without JavaScript are written in `src/frontend/index.html`, outside the catalog.
Every text is right on screen today, but a second language would leave these texts in English.
What must hold: every text that a person reads or hears is in the catalog, and the static page takes its texts from the catalog when the website is built.
Where: `src/frontend/src/screens/workflow.tsx`; `src/frontend/src/ui.tsx`; `src/frontend/index.html`; the rules of `scripts/texts-extract.mjs`.
It does not block the move.

## 2005. Exclusion rules of the extraction script that match a whole file can hide a new screen text

Found on 2026-12-05 by the check of the text catalog work of issue 1813. State: open.
Some decision rules in `scripts/texts-extract.mjs` exclude a word or a pattern everywhere in a file, not at one place.
Examples are `/^(?:Done|Define|Design)$/` in `actions.ts`, `/^(?:Design|Build|Plan)$/` in `define.ts`, `/^(?:Design|Plan)$/` in `screens/mission.tsx`, `/^(?:Medium|High|Full access)$/` in `screens/service.tsx`, and "In progress" in four screens.
The rules that exclude whole declarations of the terminal sample, such as `exec`, `gitCmd`, `HELP` and `LOG` in `screens/terminal.tsx`, have the same reach.
A new screen text with the same words in such a file passes the verify run without entering the catalog.
What must hold: an exclusion rule names the place or the use that it explains, so that a new text with the same words is reported.
Where: the decision rules in `scripts/texts-extract.mjs`.
It does not block the move.

## 2006. Some code compares an identifier with a catalog text

Found on 2026-12-05 by the check of the text catalog work of issue 1813. State: open.
`screens/workflow.tsx` compares the kind of a run with the texts `workflow.action_labels.build` and `workflow.action_labels.check`.
`screens/service.tsx` compares a status word, set from `service.sub_state.limit_reached`, with the different text `service.subscriptions.limit_reached`.
In `screens/design.tsx`, the categories, flows and groups use catalog texts as identifiers and as parts of an address.
The values are equal today, so nothing is wrong on screen.
A change of wording in one entry, or a second language, would break these comparisons and addresses without any error.
What must hold: code compares and addresses by identifiers, and catalog texts are only shown.
Where: `src/frontend/src/screens/workflow.tsx`; `src/frontend/src/screens/service.tsx`; `src/frontend/src/screens/design.tsx`.
It does not block the move.

## 2008. A delivery whose receipt expired leaves its paste in the program's editor

Found on 2026-12-05 by the second review of the delivery receipt. State: open.
`expireReceipt` withholds a delivery when no prompt hook matches its text within ten seconds of the keeper's Return.
It marks nothing for the restore rule, unlike the path that abandons a Return.
When the program ignored the Return, the paste therefore stays in the editor.
The hold ends at the deadline, and the owner's queued keys follow the paste in the editor.
Every later delivery of the keeper, also the server's next send of the same message, then waits for an empty editor until its command expires.
When the owner presses Enter, the program runs the old paste as the owner's prompt.
What must hold: the keeper erases the paste of a delivery whose receipt expired, under the rule that erases an abandoned paste.
Where: `expireReceipt` in `src/client/internal/runner/interactive_session.go`; `clearNativeRestore` and `typeNativePrompt` in `src/client/internal/runner/native_screen.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2010. The stand-in's slow-hook mode forces an order of hooks that the runs do not show

Found on 2026-12-05 by the second review of the delivery receipt. State: open.
In the mode "slow-hook", the Go stand-in runs a late prompt hook while it holds the lock of its hooks, so the hook of a prompt that the program queued meanwhile waits behind it.
Nothing in the runs of the real program says that a queued prompt's hook waits for an earlier hook.
When a queued hook overtakes a late idle hook of the owner, the keeper can take the queued delivery by its text as received at idle. The owner's Stop and answer can then end that turn. The key hold makes this order less likely, because the owner's input waits until the hold ends.
No paired check can show this order, because the stand-in never produces it.
What must hold: the stand-in can run a late hook without holding back later hooks, and the keeper takes a hook whose identifier names an ended or a running turn as the hook of a queued prompt, not as a receipt at idle.
Where: `runLate` in `src/linktest/testdata/stand-in/native_hooks.go`; `src/linktest/testdata/stand-in/native_mode.go`; `observe` in `src/client/internal/runner/interactive_session.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2011. An agent that writes its own transcript can make a queued delivery count as steered

Found on 2026-12-05 by the second review of the delivery receipt, by reading. State: open.
A queued delivery of the keeper counts as steered into the running turn when its queued hook arrived, a `PostToolUse` hook came after the keeper's Return, and a `queued_command` record of the transcript names the delivery's text.
The transcript lies in a folder that the agent can write. The keeper can therefore mistake a record written by the agent for corroboration from the program.
The keeper then reports the delivery as steered, and the server deletes its waiting row.
The program later runs the delivery as a queued turn of its own, the keeper has no turn open for it, and that turn's output and Stop are dropped while the server shows the agent idle.
The agent gains no permission, because its requests still fall to the program's own dialog.
What must hold: the program's own evidence that the agent cannot write decides whether a queued delivery was steered, or the penetration test settles the point together with issue 1928.
Where: `absorbQueued` and `toolResultArrived` in `src/client/internal/runner/interactive_session.go`; `drainTranscript` in `src/client/internal/runner/native_transcript_session.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2012. Held records of queued prompts are never cleared, and after eight stale ones a true record is dropped

Found on 2026-12-05 by the second review of the delivery receipt. State: open.
The keeper holds a transcript record of a queued prompt that no queued prompt matches yet, up to eight of them, and applies the held records again after each hook.
`endTurnLocked` does not empty the held records.
A record of an owner's queued prompt whose text differs from its hook's text, for example because of a paste wrapper or an image, is therefore held for the life of the session.
After eight such records, a later record of a keeper's delivery that comes before its `PostToolUse` hook is dropped.
The delivery then stays waiting in the program's queue in the keeper's view, opens as a queued turn at the Stop, and that turn waits with no end.
What must hold: the held records end with their turn, and a record of a keeper's delivery is never dropped because of stale records.
Where: `absorbQueued`, `reconcileAttachments` and `endTurnLocked` in `src/client/internal/runner/interactive_session.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2013. An owner's prompt that joins a keeper's queued turn has no text on the server

Found on 2026-12-05 by the builder of the delivery receipt. State: open.
The pinned program runs every queued prompt in one turn after the Stop.
When a queued delivery of the keeper opens that turn and a queued prompt of the owner runs in it too, the owner's prompt ends with the turn and opens no turn of its own.
The owner's text reaches the program, and the server's thread does not show it.
This was true before the delivery receipt.
What must hold: an owner's prompt that the program runs in a queued turn of the keeper is stored in the thread.
Where: `endTurnLocked` and `flushQueue` in `src/client/internal/runner/interactive_session.go`; `openTranscriptTurn` and `acceptPrompt` in `src/client/internal/runner/native_transcript_session.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2014. A prompt hook after the receipt's deadline is taken as the owner's, and the program runs the message twice

Found on 2026-12-05 by the builder of the delivery receipt, and confirmed by the second review. State: open.
The keeper withholds a delivery when no prompt hook matches its text within ten seconds of its Return.
A later prompt hook with the delivery's text arrives after the hold has ended. The keeper treats the hook as the owner's prompt and opens a turn with that text.
The server meanwhile sends the message again with the line of a possible repeat, so the program runs the message twice.
The runs of the real program show the prompt hook 0.03 to 0.06 seconds after Enter, so the case needs a hook that is late by seconds.
What must hold: the keeper attributes a late hook for a withheld delivery to the delivery that produced it. The server sends each message only until the program has run it.
Where: `observe` and `expireReceipt` in `src/client/internal/runner/interactive_session.go`; `keepWithheldPrompt` in `src/server/internal/agents/steer.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2015. A message steered into a later turn of the owner stays under its own item number

Found on 2026-12-05 by the builder of the delivery receipt. State: open.
When a turn of the owner takes a message of the server, the server records the message's delivery as steered and keeps the running turn active.
The message stays under its own item number in the thread.
A thread item's turn cannot be later than its number, through the constraint `thread_items_counters`, so the thread does not show the message inside the owner's turn that took it.
What must hold: the thread shows a steered message inside the turn that took it, or says in which turn it was taken.
Where: `settleSteeredPrompt` in `src/server/internal/agents/steer.go`; the constraint `thread_items_counters` in `src/server/internal/agents/migrations/0001_agents.sql`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2016. An undelivered message has no bell entry and no retry

Found on 2026-12-05 by the builder of the delivery receipt. State: open.
The owner decided on 2026-11-28 that an unanswered sent command errors and shows on the bell with a retry.
That entry exists only for a machine's scan and restart commands, through `FailedClientRequestKind` in `src/contracts/proto/lgtm/v1/clients.proto`.
A message to an interactive agent whose three sends are spent is settled as not delivered, and the thread shows the note "This message did not reach the agent."
Nothing reaches the bell, and the owner cannot send the message again from there.
Since 2026-12-24 the thread shows at every undelivered message of the owner why it did not reach the agent, with a button that puts it back into the message box.
The missing piece is a kind of failed request for a message, which the server records when it settles a message as not delivered, and which the bell's existing retry sends again as a new message with the same text.
What must hold: a message that the server settles as not delivered shows on the bell as errored, with a retry that sends its text again.
Where: `FailedClientRequestKind` in `src/contracts/proto/lgtm/v1/clients.proto`; the settlement as not delivered in `src/server/internal/agents/steer.go`; the bell in `src/frontend/src/app.tsx`; `docs/specs/2026-11-28-server-authority-on-history-design.md`.
It does not block the move.

## 2017. Three narrow races of the purge of a board post are open

Found on 2026-11-03 while the board was planned, as part of issue 326, and kept as an entry of its own on 2026-12-05. State: open.
The owner decided on 2026-12-05 that the purge does not rewrite an agent's transcripts, and issue 326 is closed with that limit.
Three narrow races of the purge remain.
First, `capture` in `src/server/internal/notify/notifier.go` can read a post's title before the purge and insert the notification after it.
Second, by reading, `PurgePost` takes the lock of the project's own machine only, so a wake or a reply of `read_posts` that is on its way to an agent on a second machine is not fenced against the purge.
Third, a notification that `claim` in `src/server/internal/notify/carriers.go` holds during the purge leaves with the old title, and `settle` can save an error that repeats it.
What must hold: the three races are closed or named as limits.
Where: `PurgePost` in `src/server/internal/board/purge_post.go`; `purgePostWakes` in `src/server/internal/agents/purge_post.go`; `src/server/internal/notify/`.
It does not block the move.

## 2019. No paired check sends a message at a turn's boundary, so a Steer that arrives after Stop is unproven

Found on 2026-12-05 by the builder and the second review of item X6 of the interactive parity design. State: open.
No paired check sends a message while the program's Stop of a turn runs.
Rule 13 of `docs/specs/2026-12-04-interactive-parity-design.md` says that such a message is steered into the running turn or stays queued for a later Prompt.
The server's settlement of a Steer's outcome and its settlement of the turn's end can arrive in either order.
`TestInteractiveC6AgentSession` waits until the keeper has admitted the Steer before it lets the Stop run, so it proves only the path through the Stop hook.
A regression that drops a Steer which reaches the keeper after the Stop can therefore pass every paired check.
What must hold: one check holds the Steer at the client's boundary until the Stop has passed, releases it, and sees one later Prompt of the same item, that Prompt's receipt and no waiting row left; a second case lets the Steer reach the keeper before the Stop.
Where: `src/linktest/interactive_session_c6_test.go`; `admitNativeSteer` in `src/client/internal/runner/native_inbox.go`; the settlement of a Steer and of a turn's end in `src/server/internal/agents/steer.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2020. A stalled terminal write can outlast the waits of the interactive paired checks

Found on 2026-12-05 by the second review of item X6 of the interactive parity design. State: open.
The paired checks of the interactive mode make their terminal calls with a copy of the server's client that has no timeout, because the attachment stream needs a client without a limit.
The page's unary calls, such as `WriteTerminal`, use the same client with the test's lifetime context.
A `WriteTerminal` call that never answers therefore holds the check at that step, and neither the wait at the editor gate nor the page's output deadline can fire.
The timer of an attachment's first frame can also run up to one extra window of 10 seconds past the outer polling deadline.
What must hold: the unary terminal calls of the paired checks use the ordinary bounded client or a short context deadline of their own.
Where: `wholeModeStreaming` in `src/linktest/interactive_whole_mode_test.go`; `restCPage.write` and `restCPage.connect` in `src/linktest/stage_two_rest_c_terminals_test.go`.
It does not block the move.

## 2022. A change of level does not reach an interactive agent, and a lowering stops it

Found on 2026-12-06 by a read of the permission code. State: open.
The runner applies the command `SetLevel` only to a start that holds an ACP session.
An interactive start holds its program instead of such a session, so the runner reports the command as failed.
When a lowering fails, the server stops the agent with the note that the level could not be lowered.
Lowering an interactive agent, or lowering the lead of an interactive worker, therefore stops that agent.
A raising keeps the old level with the note that the level could not be raised.
Rule 22 of `docs/specs/2026-12-04-interactive-parity-design.md` says that the level binds in both modes.
This reading is inferred from the code, and no test or run shows it.
What must hold: a test first shows what a change of level does to an interactive agent and to the interactive worker of a lead whose level is lowered. A change of level then reaches the interactive program without stopping the agent, or the server refuses it with a statement.
Where: `admitSetLevel` in `src/client/internal/runner/level.go`; the field `native` of a start in `src/client/internal/runner/runner.go`; `changeLevel`, `lowerWorkers` and `SettleLevel` in `src/server/internal/agents/levels.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2023. Leaving plan mode in the terminal of an interactive agent is not gated

Found on 2026-12-06 by a read of the permission code. State: open.
The matcher of the interactive program's permission hook, `claudeNativeGateTools`, leaves out `ExitPlanMode`.
The program's own dialog therefore answers a request to leave plan mode, and the keeper never sees it.
An interactive agent at the level Read only starts in plan mode, and it can be taken out of plan mode through that dialog.
The ACP mode sets back a mode above the level with the note "mode set back", and the keeper has no such step.
The level that the website shows then no longer matches the program's mode, against rule 22 of `docs/specs/2026-12-04-interactive-parity-design.md`.
What must hold: leaving plan mode in an interactive agent passes the permission gate like any other change of mode, so that the level binds.
Where: `claudeNativeGateTools` in `src/client/internal/runner/interactive.go`; the case `ExitPlanMode` in `src/client/internal/runner/native_gate.go`; the read-back of the mode in `src/server/internal/agents/output.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2024. A host rule never answers a shell command that reaches a host

Found on 2026-12-06 by a read of the permission code. State: open.
The runner takes the action of a permission request from the kind of the tool.
A shell command such as `curl` or `git push` is therefore a command request, also when it reaches a host.
A rule matches only a request of its own action, so a rule for a host never answers such a command.
Only a rule for the exact command, or for its first two words, answers it.
This reading is inferred from the code, and no test shows it.
What must hold: the owner can see from a rule's choices that a host rule covers only the harness's fetch tools, or a command that reaches a known host is offered a host rule as well.
Where: `classifyPermission` in `src/client/internal/runner/requests_classify.go`; `ruleOptions` and `matches` in `src/server/internal/requests/rules.go`.
It does not block the move.

## 2025. A request of an interactive agent is denied after a day, while an ACP request waits without a limit

Found on 2026-12-06 by a read of the permission code. State: open.
The keeper denies a permission request of an interactive agent after 24 hours minus one minute, with a text that says so.
This follows rule 23 of `docs/specs/2026-12-04-interactive-parity-design.md`, which the owner confirmed on 2026-12-06, because the program's hook has a time limit.
A request in the ACP mode waits without a time limit while its turn runs, by `docs/specs/2026-12-01-permissions-design.md`.
The two modes therefore differ for a request that the owner leaves open for a day.
What must hold: the permissions design names this difference as a limit of the interactive mode, or both modes give a request the same time limit.
Where: `nativeGateTimeout` and `nativeGateMargin` in `src/client/internal/runner/native_gate.go`; "A request travels as an event, and its answer as a command" in `docs/specs/2026-12-01-permissions-design.md`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2026. On Antigravity the level Automatic review is the same as Edit without asking, and the website does not say so

Found on 2026-12-06 by a read of the permission code. State: open.
The profile of Antigravity gives the levels Edit without asking, Automatic review and Full access the same agent mode `accept-edits`.
At Automatic review, Antigravity therefore has no reviewer of its own, and a command is a request card as at Edit without asking.
The website's text for Automatic review says that the harness may approve, ask or refuse an action, and that edit mode is used when no automatic mapping is configured.
It does not name Antigravity, so the owner cannot tell that the level changes nothing on Antigravity.
What must hold: the website shows that Automatic review on Antigravity is the same as Edit without asking, or it does not offer that level for Antigravity.
Where: `antigravityProfile` in `src/client/internal/runner/profile_antigravity.go`; `service.permission_hint.automatic_review` in `src/frontend/src/texts/en.json`; `docs/specs/2026-12-03-antigravity-harness-design.md`.
It does not block the move.

## 2027. An agent can write the folder from which Claude Code reads its user settings

Found on 2026-12-06 by a read of the permission code. State: open, for the penetration testing sprint.
The sandbox shows the agent's harness folder as writable.
A Claude Code start with agent files opens its session with the setting source of the user, and that source reads `settings.json` of `CLAUDE_CONFIG_DIR`, which is the agent's harness folder.
An agent might therefore write permission rules, a mode or hooks into that file.
Whether this widens the agent's permissions during its session or at a later start is not verified.
What must hold: the penetration test tries to widen an agent's permissions through the settings file of its harness folder, and a confirmed fault gets an issue of its own.
Where: the writable `HarnessFolder` in `NewPlan` of `src/client/internal/sandbox/plan.go`; `UserSettings` in `src/client/internal/runner/acp.go`; `claudeAgentSettingSources` in `src/client/internal/runner/agent_files.go`.
It does not block the move.

## 2029. A Codex start from an older description loses the sentence about the permission level

Found on 2026-12-05 by the second review of the owner's four decisions of 2026-12-05 (finding M2). State: open.
A saved signed-in Codex description from before the field of levels offers all five permission levels on the website.
The server lets such a start through, because a description without levels sets no limit.
The client then finds no Codex mode for "Ask before every change" and refuses the start as a generic choice result.
The thread shows "The harness refused the selected agent choice.", so the owner cannot tell whether the model, the effort or the level is wrong.
What must hold: a missing mode of the harness profile has its own reason in the link's start report, the thread shows the catalog's sentence about the permission level for it, and a resume uses the same reason.
Where: `configure` in `src/client/internal/runner/acp.go`; `startFailureReason` in `src/server/internal/agents/reports.go`; the start reason in `src/frontend/src/screens/chat.tsx`.
It does not block the move.

## 2031. The set-up of a repository loses the reason about the permission level when a newer description arrives during the clone

Found on 2026-12-05 by the second review of the owner's four decisions of 2026-12-05 (finding m2). State: open.
A set-up at "Ask before every change" can be sent while an older signed-in Codex description has no levels.
If the current description arrives before the clone report, the later check refuses the start and keeps the clone.
The repository screen then shows only "The clone on {machine} is stored, but the repository agent could not start on it."
The refusal before the clone already returns the catalog's sentence about the permission level.
What must hold: the report of the clone keeps the specific reason of the set-up, and the repository screen shows the catalog's sentence about the permission level.
Where: `startSetupAgent` in `src/server/internal/projects/setup.go`; `ApplyRepositoryCloned` in `src/server/internal/projects/repository_reports.go`; the set-up reason in `src/frontend/src/screens/service.tsx`.
It does not block the move.

## 2032. The Tests view hides why the source of a run was refused

Found on 2026-12-05 by the second review of the owner's four decisions of 2026-12-05 (finding m4). State: open.
When the checkout of a run's source fails the check of the folder's identity, the server stores the reason of a changed folder in `TestRun.failure`.
The agent that reads the run receives the reason.
The owner's detail of the run shows only "Errored" and "No suites".
What must hold: the detail of the run shows the stored reason through the text catalog, and the reason stays when the check of identity uses Git information.
Where: `testSourcePacked` in `src/server/internal/testruns/owner_runs.go`; `RunDetail` in `src/frontend/src/screens/tests.tsx`.
It does not block the move.

## 2034. A qualified label of a sprint or a task in a board post does not link to the server's record

Found on 2026-12-06 by the second review of the owner's four decisions of that day (finding M2). State: open.
The board turns a label such as `3D-ZZZ-3` or `LS-A01-12` in a post into a link through `linkify`.
That function compares the whole text with a sprint's `label`.
The server sends a sprint's label as its local number alone, such as `3`.
It sends the project's code and the repository's letters in separate fields.
Task labels are local too, such as `3.2`.
On a live server, therefore, a qualified label stays plain text on the message board, also one with the code ZZZ.
This was so before the code ZZZ, too.
What must hold: a qualified label is resolved from the repository's letters, the project's code and the local label of a record in the post's project, and a task keeps its sprint's number, so that task 2 of two sprints stays apart. A browser check exercises the link against server records.
Where: `linkify` in `src/frontend/src/screens/messages.tsx`; `src/frontend/src/labels.ts`; `src/frontend/src/server/work-records.ts`; `src/server/internal/board/sprints.go`; `src/server/internal/board/tasks.go`.
It does not block the move.

## 2035. A fresh session's opening message shows the edited project goal instead of the lead's original goal

Found on 2026-12-06 by the second review of the owner's four decisions of that day (finding m4). State: open.
When a lead's saved session is gone, the resume reads the project's current goal in `resumeFolder`.
It uses that goal both for the agent's input and for the opening item of the new session.
After the owner edits the project's goal in Project Settings, the opening item therefore shows the edited goal where the original goal belongs.
What must hold: the opening item keeps the lead's original goal, for instance from the lead's first item, and the agent still receives the current goal, the steps of the phase and the follow-up, in their order. A check resumes a lead after a goal edit.
Where: `resumeFolder` in `src/server/internal/agents/workers.go`; the opening item in `src/server/internal/agents/resume.go`; the goal's edit in `src/server/internal/projects/project_settings.go`.
It does not block the move.

## 2036. The thread draws two consecutive blank lines of the opening goal as one

Found on 2026-12-06 by the second review of the owner's four decisions of that day (finding m5). State: open.
The server keeps the goal's whitespace as the owner typed it.
The shared rich-text renderer skips every blank line between paragraphs.
A goal whose sections are parted by two blank lines therefore looks like one whose sections are parted by a single blank line.
What must hold: the opening goal is drawn with the blank lines that the owner typed, and the browser case of issue 1967 has a goal of several lines with two blank lines.
Where: `richBlocks` in `src/frontend/src/ui.tsx`; the owner's row in `src/frontend/src/screens/chat.tsx`; `src/frontend/e2e/thread-text.spec.ts`.
It does not block the move.

## 2037. A machine's approval can show Offline while its first stream is live, and a displaced stream's held frame has no test

Found on 2026-11-27 by the fifth review of the built server stream, and recorded on 2026-12-06, because the closing of issue 1667 left both findings unrecorded. State: open.
Both findings are minor.
The reply to an approval of a machine can show the machine as Offline while its first stream is still live.
No test covers a frame of a displaced stream that arrives while the publication of its replacement is held.
What must hold: the reply to an approval shows the state of a machine whose stream is live, and a test sends a frame on a displaced stream while the replacement's publication is held.
Where: `ApproveClient` in `src/server/internal/machines/records.go`; `src/server/internal/link/stream.go`.
It does not block the move.

## 2039. A machine paired through a moved website port is stranded by the next move

Found on 2026-12-06 by the second review of plain Hypertext Transfer Protocol (HTTP) on the local network. State: open.
With no public address saved, the owner applies a new website port and pairs a machine from that page over plain HTTP.
The machine's token and its saved enrollment carry the moved port.
The stack keeps its original publication only to carry machine traffic through a move of the website port.
A later move removes the moved port's mapping, and the machine keeps retrying an address that no longer answers.
What must hold: a token issued from a moved stack listener names the browser's host with the stable machine port, a saved public address stays authoritative, and the moved-port check pairs a machine from the moved page before it moves the port again.
Where: `IssueToken` and its default address in `src/server/internal/machines/tokens.go`; the website relay in `deploy/compose.yaml` and `deploy/stack-service.sh`; the moved-port check in `deploy/test/stack-web.sh`.
It does not block the move.

## 2040. The old plain website port keeps serving the page to network browsers after a move

Found on 2026-12-06 by the second review of plain Hypertext Transfer Protocol (HTTP) on the local network. State: open.
After a move of the website port, the original publication stays for the machines.
The website gate tests the effective port only for loopback hosts.
A bookmark to the original port at the server's network name therefore still opens the website.
What must hold: the gate applies the effective-port test to the stack's plain network browser traffic too, the machine routes on the original port and the configured proxy route keep working, and the moved-port check also sends a network host.
Where: the website gate in `src/server/internal/settings/website.go`; the `(app)` rules in `deploy/Caddyfile`; the moved-port check in `deploy/test/stack-web.sh`.
It does not block the move.

## 2041. The trusted proxy paired check replaces the issued token's address

Found on 2026-12-06 by the second review of plain Hypertext Transfer Protocol (HTTP) on the local network. State: open.
`TestMachineOnlineThroughTrustedProxy` brings a machine online through the documented proxy at the root and under a prefix.
The fixture's join helper replaces the issued token's address whenever it differs from the test's target.
The check therefore passes even when the server stops putting the proxy's address or path into its tokens.
What must hold: the check saves the proxy's address as the public address through the server before it issues each token, requires the issued address and an empty certificate pin, and passes the issued token to the client unchanged.
Where: `src/linktest/trusted_proxy_test.go`; the join helper in `src/linktest/fixture_test.go`.
It does not block the move.

## 2042. The network binding does not publish on Internet Protocol version 6

Found on 2026-12-06 by the second review of plain Hypertext Transfer Protocol (HTTP) on the local network. State: open.
The guide's setting `LGTM_WEB_ADDRESS=0.0.0.0` publishes the website and its plain display ports only on Internet Protocol version 4 (IPv4).
An owner on an Internet Protocol version 6 (IPv6) network can give the client a valid bracketed address, but the stack does not answer there.
The paired check of enrollment on the network skips a computer without a non-loopback IPv4 address.
What must hold: the stack can publish the website and its plain display ports on an IPv6 address when the owner chooses it, the default stays loopback, and a paired check covers a non-loopback IPv6 listener on a test computer that has one.
Where: the network section of `deploy/README.md`; the web ports in `deploy/compose.yaml`; `src/client/internal/transport/transport.go`; `src/linktest/lan_http_test.go`.
It does not block the move.

## 2044. A page of another site can reach a stack on plain HTTP through a name that resolves to the server's address

Found on 2026-12-06 at the merge of the repair of the paired checks, after the owner's decision of that day on local hosting. State: open, for the penetration testing sprint, not built by the owner's decision of 2026-12-06 on local hosting.
The stack's plain Hypertext Transfer Protocol (HTTP) listener answers every host name and every address of the local network.
The plain ports of the display ports answer every host name too.
The server admits a page whose origin names the host that the request was sent to.
A page of another site can therefore point a name of its own at the server's address, which is the rebinding of the Domain Name System (DNS), and its requests then reach the website as requests of the same origin.
Which calls such a page can make without the owner's session is not verified.
What must hold: the penetration test decides whether a page that reaches the website through a rebound name needs a remedy, and a confirmed fault gets an issue of its own.
Where: the plain HTTP site in `deploy/Caddyfile`; the plain display ports that `deploy/web-start.sh` writes.
It does not block the move.

## 2045. A start's result names either its start report or the goal's receipt

Found on 2026-12-06 by the builder of the repair of the paired checks. State: open, a record and not a fault.
With a keeper, the client ends a start's command when it numbers the keeper's start report (`takeStarted`).
The goal's receipt follows that report and reaches the client as a report of its own.
The result's last event number is the client's watermark when the result is saved, so it names the start report or the receipt, depending on timing.
The server applies the result correctly either way, and `TestSprintFiveHistoryEffects` accepts both.
What must hold: a later change that stages work on the watermark of a start's result does not assume that the watermark names the start report.
Where: `takeStarted` in `src/client/internal/runner/keeper_client.go`; `writeFinishedReceipt` in `src/client/internal/link/receipts.go`; `testHistoryRetainedStart` in `src/linktest/sprint_five_history_test.go`.
It does not block the move.

## 2046. Terminals and previews refuse an attached linked worktree outside the managed folder

Found on 2026-12-06 by the second review of issue 2033. State: open.
An attached folder can be a linked worktree outside the client's folder of worktrees.
Its roots pass the rule of identity, and a start opens it.
A terminal and a preview then open the folder through `Locator.Open`, which requires an attached checkout's Git folder to equal its common Git folder.
The terminal reports that the checkout was not found, and the preview reports an unknown checkout.
What must hold: a checked attached target opens through a locator path that accepts a linked worktree and keeps the checkout's permissions, and a test drives both entry points with an attached linked worktree.
Where: `src/client/internal/serve/dispatch.go`; `Run` in `src/client/internal/previews/run.go`; `src/client/internal/app/client.go`; `Open` in `src/client/internal/checkout/paths.go`.
It does not block the move.

## 2047. Ordinary folder commands do not report the roots that they saw

Found on 2026-12-06 by the second review of issue 2033. State: open.
The server learns the root commits of a folder from a look, an Add, a clone and the start of an agent.
A terminal, a preview, a label update, an action, the pack of a test source, a branch log, a merge, a push and the sync after a hosted merge each open the folder and see its roots, but none of them reports the roots.
A folder that got its first commit outside an agent therefore keeps an empty saved set, and the server keeps sending targets without roots.
A later checkout with another history at the same path then passes the rule of identity.
What must hold: each of these commands returns the roots that it observed through its existing reply or report, and the server applies them to the exact attachment with `foldertarget.RecordRoots`.
Where: `RecordRoots` in `src/server/internal/foldertarget/target.go`; `CheckTarget` in `src/client/internal/folders/identity.go`; the handlers of these commands under `src/client/internal/`.
It does not block the move.

## 2048. Set Up can attach a clone whose history shares no root with the repository's

Found on 2026-12-06 by the second review of issue 2033. State: open.
The owner tracks an address and adds a checkout without starting a repository agent.
When the hosted repository is created again from scratch, Set Up on another machine can clone a history that shares no root with the stored set.
The clone's report inserts the folder and schedules the agent.
An Add would refuse the same roots for that repository.
What must hold: the server compares the clone's roots with the locked set of the repository before it stores the folder or starts the agent, and the roots are checked while the clone is staged, so that a refused clone leaves the destination free.
Where: `SettleCloneCommand` in `src/server/internal/projects/setup.go`; `src/server/internal/projects/repository_reports.go`.
It does not block the move.

## 2049. Make treats a matching base name in a home-relative workspace as occupied, and a late creation report is not matched to its creation

Found on 2026-12-06 by the second review of issue 2033. State: open.
With the workspace set to the home folder (`~`), Make for a name is refused when any attached checkout elsewhere has the same base name.
The refusal comes before the machine is asked, even when the real destination is unused.
The form `~/name` can also confuse two absolute paths that share that ending.
A late creation report reuses any attachment found at the resulting path, with no evidence that it came from that creation.
What must hold: the exact destination is resolved on the machine before the server checks whether it is taken, and a late report is matched to the operation that published that destination.
Where: `attachedDestination` and `repositoryCreationRoot` in `src/server/internal/projects/create_repository.go`; `src/server/internal/projects/repository_reports.go`.
It does not block the move.

## 2050. A refused file-label command gives the owner no folder reason

Found on 2026-12-06 by the reviews of issue 2033. State: open.
The client refuses a `FileLabels` command whose folder is gone, is not a Git repository or holds another repository.
`fileLabelsOutcome` then ends the command as failed without a reason.
The client's log keeps the sentence of the fault.
`CommandResult` of the link contract has no field for it, so the website cannot show which fault the folder has.
What must hold: a new field of the link's command result carries the reason, and a place on the website shows it.
Where: `fileLabelsOutcome` in `src/client/internal/link/runner_commands.go`; `CommandResult` in `src/contracts/proto/lgtm/link/v1/commands.proto`.
It does not block the move.

## 2051. The lead's banner groups two folder faults under one reason

Found on 2026-12-06 by the reviews of issue 2033. State: open.
A start whose attached folder is not a Git repository and a start whose folder holds another repository both report `AGENT_REPORT_REASON_FOLDER_CHANGED`.
The banner of the failed lead shows "The repository folder changed." for both.
Only the note under the banner carries the client's sentence of the fault.
What must hold: two new values of `AgentReportReason`, their mapping on the server and two texts in the catalog let the banner name each fault.
Where: `AgentReportReason` in `src/contracts/proto/lgtm/link/v1/agents.proto`; `src/server/internal/agents/reports.go`; the lead's failure banner in `src/frontend/src/screens/chat.tsx`; `mission.lead_failure.folder_changed` in `src/frontend/src/texts/en.json`.
It does not block the move.

## 2052. A folder renamed during a running sweep can have its files moved

Found on 2026-12-06 by the narrow look at the scratch sweep of issue 2033. State: open, for the penetration testing sprint.
The sweep checks the main checkout and each linked worktree with `folders.OpenBound`, closes the checked directory, and later opens the checkout again by its path to move files.
A folder renamed into that path between the check and the move is swept without a check.
A disposable test in the look did this with the main checkout while `git worktree list` ran, and the sweep moved the only copy of the replacement's scratch file.
A linked worktree has the same gap, and so does a restore, which opens the checked destination again by its name.
What must hold: the sweep keeps each checked checkout open and works through that directory descriptor, checks before each move that the held directory has the accepted Git association, and checks the main checkout again just before expiry.
Where: `Sweep`, `worktrees`, `archiveOld` and `RestoreArchived` in `src/client/internal/labels/archive.go`.
It does not block the move.

## 2053. The remote of a repository is refreshed from any of its folders

Found on 2026-12-06 by the first review of issue 2033. State: open.
The server replaces a repository's stored remote when a folder of that repository reports a usable remote that differs from it.
A repository can have two folders whose remotes differ, for example one through the Hypertext Transfer Protocol Secure (HTTPS) and one through the Secure Shell (SSH).
Each look or Add of one of those folders then changes the stored remote back to its own.
What must hold: a look or an Add of one folder does not replace a remote that another folder of the same repository reports.
Where: `recordFolderReport` in `src/server/internal/projects/reports.go`.
It does not block the move.

## 2054. Checks of the interactive mode and of history that fail under load

Found on 2026-12-06 at the merge of the removal of the attachment mark (issue 2033). State: open.
The paired check `TestSprintFiveHistoryEffects` still races in its case `LostCancellationTerminal/LostEnd`, with "The fresh cancellation result did not name its terminal evidence."
The paired check `TestStageTwoRestA5MergesAndConflicts` failed once in a full run with "The agent of this checkout is working".
In the run of every paired check at this merge, four at a time beside the server's pool, `TestIsolationPrivateNetwork` failed once, with the messages that the first agent's fetches were refused and that its resume on the machine without the network helper pasta was refused as unavailable.
In the same run, the case `StopOffline` of `TestSprintFiveTermination` timed out waiting for the final stopped lead, which is its second such failure after issue 1840. Issue 2551 repaired its cause.
Both passed on their first run alone.
`TestSprintFiveHistoryEffects` and `TestStageTwoRestA5MergesAndConflicts` passed in that run.
Issue 1983 holds the runner checks that fail under a long temporary folder.
What must hold: each of these checks passes under the load of a full run, without a longer fixed wait hiding a fault.
Where: `src/linktest/sprint_five_history_test.go`; `src/linktest/stage_two_rest_a_git_test.go`; `src/linktest/isolation_network_test.go`; `src/linktest/sprint_five_lifecycle_test.go`.
It does not block the move.

## 2057. A Stop from the preceding turn can withhold a delivery after Return

Found on 2026-12-06 by the first review of delivery without a marker, finding 5. State: open.
An owner's prompt can displace a keeper delivery while the keeper is pasting.
The keeper can write Return while the preceding turn's Stop waits for transcript output.
When the delivery's matching hook arrives, the transcript reader applies the waiting Stop first.
The Stop withholds the delivery, so the hook opens an owner turn and the server can send the delivery again.
What must hold: the returned delivery stays eligible across the preceding Stop until its receipt or the end of its hold. The keeper uses the incoming prompt identifier to decide which turn took the delivery. A check shows that a pending Stop followed by the matching hook settles the delivery once without a withheld report.
Where: `src/client/internal/runner/native_transcript_session.go` and `src/client/internal/runner/interactive_session.go`.
It does not block the move.

## 2058. A queued attachment can settle a later delivery with the same text

Found on 2026-12-06 by the first review of delivery without a marker, finding 6. State: open.
The keeper can retain a queued attachment whose text differs from the owner's prompt hook after the owner's turn ends.
A later turn can queue a delivery with the same text as the retained attachment.
A tool hook in that turn can use the old attachment to settle the new delivery.
The new delivery's own queue record then has no pending message to bind.
What must hold: the keeper ties retained attachments to the turn that produced them and discards unmatched attachments when that turn ends. A check with a stale attachment and a later matching delivery shows that only the later turn's evidence can settle that delivery.
Where: `reconcileAttachments` and `absorbQueued` in `src/client/internal/runner/interactive_session.go`. Issue 2012 records the effect of stale attachments on the queue limit.
It does not block the move.

## 2059. An en dash in a literal paste tag can make a delivery repeat

Found on 2026-12-06 by the second review of delivery without a marker, finding 2. State: open.
The pinned program escapes a literal tag such as `<pasted–content>` inside a wrapped paste by inserting a backslash after the opening bracket.
The keeper recognises the underscore and hyphen forms of the tag, so the hook with an en dash misses its receipt.
The server can then resend a message the program already took.
What must hold: the receipt comparison handles the pinned program's wrapper tag escaping for Unicode separators and preserves ordinary backslashes. The pinned-program check shows that the hook for a four-line paste ending in the literal tag settles the delivery once.
Where: `nativeSamePrompt` in `src/client/internal/runner/interactive.go` and `keeper_receipt` in `scripts/real-program-check/checks.py`.
It does not block the move.

## 2060. A queued prompt beginning with a literal shell tag loses its delivery record

Found on 2026-12-06 by the second review of delivery without a marker, finding 3. State: open.
The keeper accepts a prompt hook for a delivery such as `<bash-input>example</bash-input>` while another turn runs.
After that turn ends, the program writes a user record with `promptSource: "queued"` under the delivery's own prompt identifier.
The shared text filter drops the record by its shell tag prefix, so the delivery stays unbound and unreported.
What must hold: the filter uses transcript source metadata to identify local shell records. A queued record can corroborate an accepted hook when its text begins with a shell tag. A transcript check shows that the record binds its own identifier and reports the delivery once.
Where: `src/client/internal/runner/native_transcript.go` and `src/client/internal/runner/native_transcript_session.go`.
It does not block the move.

## 2061. A bare image path can become an attachment in place of the delivery text

Found on 2026-12-06 by the second review of delivery without a marker. State: open.
When a message contains only the absolute path of a readable image in the checkout, the pinned program can treat the paste as an image attachment.
The program can strip the slash guard while resolving the file and remove the path from the prompt text.
The resulting hook can fail to settle the delivery.
What must hold: the prompt preserves the path as text. A pinned-program check with a disposable image verifies the hook text, the model request and the absence of an image attachment.
Where: `nativeOrdinary` in `src/client/internal/runner/interactive.go` and the real-program checks in `scripts/real-program-check/checks.py`.
It does not block the move.

## 2062. Two equal prompts can swap order in the thread at the start of a key hold

Found on 2026-12-06 by the builder of delivery without a marker. State: accepted by the orchestrator on 2026-12-06, recorded only.
The owner can submit exactly the text of a waiting delivery just before the keeper begins holding keys.
If the owner's prompt hook arrives after the keeper writes Return, the keeper takes that hook as the delivery's receipt.
The keeper treats its own hook as the owner's queued prompt.
The thread shows both texts in swapped order, and the delivery counts once.
What must hold: both prompts reach the program, and the delivery counts once. The thread can swap the order of the two equal texts.
Where: “What the hold does not decide” in `docs/specs/2026-12-04-interactive-parity-design.md` and `TestNativeReceiptSameTextDuringTheHoldIsTheReceipt` in `src/client/internal/runner/native_receipt_test.go`.
It does not block the move.

## 2063. Saving the website binding can change another setting or start a queued launch with the old binding

Found on 2026-12-06 by the review of the binding work for issue 2043. State: for the penetration test list or later.
The writer matches physical lines, so it can rewrite what looks like a binding assignment inside a different setting's multiline quoted value.
Docker Compose also accepts a colon as an assignment delimiter, so a later colon-delimited assignment can survive the rewrite and take precedence on the next launch.
The launcher copies its settings before it takes the state lock, so a launch that waits for the lock can use an older binding.
What must hold: the writer preserves unrelated multiline values and updates the binding across the assignment forms that Docker Compose accepts. The launcher selects, copies and validates its settings while holding the same state lock as the binding writer. Checks cover all three cases and verify that a queued launch sees the saved binding.
Where: `set_web_address` in `deploy/web-address.sh` and the settings snapshot and state lock in `deploy/up.sh`.
It does not block the move.

## 2064. Saving a standing permission rule at the change feed limit rolls back the answer

Found on 2026-12-06 by the review of standing rule management for issue 2028, finding 2. State: open.
When 255 requests are waiting in one project on one machine and match a new standing rule, choosing Always can roll back the whole write.
The server records 255 request changes, one wake for the machine's command queue and one change for the new rule.
The 257 feed references exceed the store's limit of 256 references in one write.
The requests stay open and the rule is absent.
What must hold: the server uses the existing request watch refresh event to combine request changes when the batch would exceed the feed limit. A check with 255 matching requests shows that the answers and their commands commit, the rule appears on its watch and the request watch shows the closed requests.
Where: `src/server/internal/requests/answer.go`, `src/server/internal/link/outbox.go` and `src/server/internal/store/feed.go`.
It does not block the move.

## 2065. The full check set takes too long

Found on 2026-12-06 in the full check run after the merge. State: open, after the owner's sign-in.
On a machine with 40 cores, the server pool took 13 minutes with 6 workers.
The 288 paired checks took 13.5 minutes with 5 running at a time.
The elapsed times do not show how much time went to database setup, the race detector or individual tests.
What must hold: before changing the checks, measure time per package and per test, time spent setting up the database and time spent in the race detector. State a time budget for the full check set and verify that it meets that budget.
Where: `scripts/go-test-pool.sh`, `deploy/test/with-postgres.sh`, `src/server/` and `src/linktest/`.
It does not block the move.

## 2066. The paired checks and browser suite need a second machine

Found on 2026-12-06 in the review of full check times. State: decided by the owner on 2026-12-06, to be built after the owner's sign-in.
A second Linux machine on the local network will serve as a second test runner.
It needs the Go toolchain, Node.js and the browsers used by the browser suite.
It also needs a script that synchronises the tree before the checks run.
What must hold: the second machine runs the paired checks and the browser suite from the synchronised tree and returns their results.
Where: `src/linktest/`, the browser suite in `src/frontend/` and the planned tree synchronisation script.
It does not block the move.

## 2067. The macOS agent still needs a check with a locked keychain and a confinement check

Found on 2026-12-06 while reviewing the client's platform checks. State: open, narrowed on 2026-12-06.
All Go client packages passed on macOS after the system firewall allowed incoming connections for the test programs.
The merge isolates the Git fixtures from machine configuration, supplies the certificate fixture's own trust pool, and checks whether the two local-network test listeners can receive connections.
On 2026-12-06, a real Claude Code agent in Agent Client Protocol mode used a server-held sign-in, completed an approved write, and returned to idle.
The check did not establish whether the keychain was locked in the graphical session in which the client ran.
Prove that the turn still succeeds with the keychain locked in that session and that Seatbelt refuses a deliberate attempt to write outside the agent's permitted folders.
Issue 2068 holds the move to server-only sign-ins. Issues 2088 and 2090 hold interactive mode and the startup keychain searches.
The client and its checks are in `src/client/` and `scripts/go-test-pool.sh`.
It does not block the move.

## 2068. The macOS client must get every sign-in from the server

Found on 2026-12-06 when the owner decided how a Mac gets a sign-in. State: decided by the owner on 2026-12-06, to be built.
The server is the only source of a harness sign-in for a Mac under the new decision.
The machine's keychain is outside that sign-in path.
What must hold: the website omits “Use my existing sign-in” for a machine running macOS. No client path reads or writes the keychain. This settles issues 1670 and 1811 when built.
Where: the sign-in choices in `src/frontend/src/screens/service.tsx`, the sign-in paths in `src/client/internal/runner/` and `docs/specs/2026-12-02-server-holds-every-sign-in-design.md`.
It does not block the move.

## 2073. The terminal attachment does not say when every page can type

Found on 2026-12-06 during the signed-in Claude Code check. State: open.
An agent terminal accepts keys from every attached page and refuses a request to take over.
The first attachment frame leaves `holdsInput` false, which is omitted in the JavaScript Object Notation response.
The website allows input based on the terminal's agent identity.
What must hold: the terminal contract explains how to recognize shared input and when `holdsInput` describes an exclusive holder.
Where: `src/contracts/proto/lgtm/v1/terminals.proto`, `src/server/internal/terminals/attach.go` and `src/frontend/src/server/terminals.ts`.
It does not block the move.

## 2074. A tool card still waits after stop closes its permission request

Found on 2026-12-06 during the signed-in Claude Code check. State: open.
Stopping a worker ended its open write request as agent ended.
The worker stopped, but its tool card still showed the write as pending.
In the same check, cancelling a reply closed its command request and marked the tool as failed.
What must hold: when a stop closes a request for a tool that can no longer run, the stored tool card shows that the tool ended.
Where: `ApplyAgentEnded` in `src/server/internal/agents/reports.go`, `src/server/internal/requests/close.go` and `src/server/internal/agents/output.go`.
It does not block the move.

## 2075. A worker's stop can wake its lead during team shutdown

Found on 2026-12-06 during the signed-in Claude Code check. State: open.
Stopping the worker first delivered a worker-stopped notice to its idle lead.
The notice opened a fresh lead turn before the lead's own stop arrived.
A worker-finished notice in the follow-up also reached the lead during its approval turn and prompted more work.
What must hold: a team stop prevents worker-ended notices from starting or extending model turns while the team stops.
Where: `workerChanged` in `src/server/internal/agents/workers.go` and `deliverNoticeNow` in `src/server/internal/agents/sweep.go`.
It does not block the move.

## 2076. The usage ledger can miss interrupted turns and terminal work

Found on 2026-12-06 during the signed-in Claude Code check. State: open.
The transcript of a worker stopped at a permission request held 22,763 tokens for a model response, including cached input and output.
The usage ledger returned no amount for that worker.
The terminal's successful compaction produced no separate ledger amount. The check did not measure how many tokens the compaction used.
What must hold: the ledger preserves available counts for interrupted turns and accounts for terminal work where the program exposes its usage. It counts each response once.
Where: `src/server/internal/usage/ledger.go` and the usage and transcript readers in `src/client/internal/runner/`.
It does not block the move.

## 2077. A real-program check can spend its token budget before its first reading

Found on 2026-12-06 during the signed-in Claude Code check. State: open.
The first reading returned 232,923 tokens against a ceiling of 100,000 tokens after both run modes and the team had already started.
A start that reaches its first model request can cost about 46,000 cache-write tokens on its own. The interactive file-write run recorded 46,508 cache-write tokens.
What must hold: the check counts ordinary input, cache writes, cache reads and output. It reads usage after each step and reserves enough of the ceiling before starting the next turn or agent. An omitted usage group counts as zero in the returned ledger and gives no proof of zero spend.
Where: `src/server/internal/usage/prices.go` and the real-program check procedure. Issue 2076 holds the missing ledger counts.
It does not block the move.

## 2078. A removed test repository can leave changed linked worktrees on disk

Found on 2026-12-06 during cleanup of the signed-in Claude Code check. State: open.
The repository left the website after its projects were archived and it was untracked.
Four linked worktrees that held untracked test files stayed on disk and in Git's worktree list.
Ordinary removal deliberately preserves those files.
What must hold: when the owner explicitly chooses to purge a disposable repository, the product lists the retained worktrees and files and asks for confirmation before removing them and their worktree registrations.
Where: `removeWorktree` in `src/client/internal/runner/worktree.go` and `UntrackRepository` in `src/contracts/proto/lgtm/v1/projects.proto`.
It does not block the move.

## 2079. A stop reply can arrive before archive and removal are ready

Found on 2026-12-06 during the signed-in Claude Code check. State: open.
A successful `StopAgent` reply acknowledged the stop request while the client was still stopping the agent.
Immediate archive and repository removal requests were refused because the agent had not stopped.
They succeeded after the agent watch showed the stop and release of the folder.
What must hold: the application programming interface documents which watch state a caller waits for before retrying archive or removal, or provides a way to await completed stop and folder release.
Where: `StopAgent` in `src/server/internal/agents/actions.go`, `src/server/internal/projects/project_settings.go` and `src/server/internal/projects/removal.go`.
It does not block the move.

## 2080. InspectFolder gives the same error for a missing or malformed request key

Found on 2026-12-06 during the signed-in Claude Code check. State: open.
`InspectFolder` requires the `Lgtm-Request-Key` header.
Omitting it gives the same invalid-key response as a malformed value.
A retry with the header succeeded.
What must hold: the response for a missing key names the required header. The response for a malformed key identifies the header without echoing its value.
Where: `src/contracts/proto/lgtm/v1/projects.proto`, `src/server/internal/projects/operations.go` and `src/server/internal/store/receipts.go`.
It does not block the move.

## 2081. Finish sign-in can leave an authorization code in the command outbox

Found on 2026-12-06 in the sign-in review. State: open, for later security work.
The sign-in write receipt records a digest of the submitted code.
The associated command stores the full code and Return in its database payload while the machine has yet to settle it.
What must hold: the server keeps the durable receipt and sequence without writing the authorization code to the command outbox.
Where: `SendSignInInput` in `src/server/internal/signins/attempts.go` and `EnqueueCommand` in `src/server/internal/link/outbox.go`.
It does not block the move.

## 2082. A code entered in the Claude Code terminal can appear in its output

Found on 2026-12-06 in the sign-in review. State: open, for later security work.
Finish sign-in marks its input as an authorization code so the client can mask any echo.
Typing or pasting the same code directly into Show terminal sends ordinary keystrokes.
If the program echoes them, the attempt's mask can miss the code.
What must hold: a code entered at the Claude Code sign-in prompt is masked in the output, including when entered through Show terminal.
Where: `TerminalPanel` and `SignInPanel` in `src/frontend/src/live/signin.tsx`, and the input writer in `src/client/internal/runner/signin_terminal.go`.
It does not block the move.

## 2083. Codex device sign-in has no open terminal panel

Found on 2026-12-06 in the sign-in review. State: open.
The pending Codex attempt shows its verification address and device code.
The website omits the terminal panel for a device-code attempt.
What must hold: the Codex flow presents its verification address and device code in a panel that opens with the attempt, with the address still clickable.
Where: `TerminalAttempt` in `src/frontend/src/signins.tsx` and `src/frontend/e2e/sign-ins-codex.spec.ts`.
It does not block the move.

## 2086. Joining a Linux machine does not prove it is ready to run agents

Found on 2026-12-06 during the served install on a second Linux machine. State: open, for the installation check.
A Linux client can join, be approved and come online before a harness is installed or the isolation probe succeeds.
The client reports missing isolation if it finds neither an eligible system bubblewrap nor its pinned copy.
The website shows the isolation probe in machine details and shows harness installation from the inventory.
Commit `86b4f92b` fixed the missing-program display. The Harnesses page and machine details identify the missing program, show its sign-in as “Not checked”, and offer no sign-in check for it on that machine. The browser check in `src/frontend/e2e/harness-install-output.spec.ts` covers this with a stale account result in the fixture.
What must hold: the served-install check records enrollment and agent readiness separately. A machine with those prerequisites missing still joins, and the machine and harness views show the reported limits.
Where: `Join` and `newIsolation` in `src/client/internal/app/client.go`, `src/client/internal/sandbox/probe.go`, `src/client/internal/harness/scan.go` and `src/frontend/src/screens/service.tsx`.
It does not block the move.

## 2087. An enrolled client needs one shared address for server failover

Found on 2026-12-06 in the check of two servers on two machines. State: open.
The client stores one server address when it joins and calls that same address when it reconnects.
The enrolled client stayed disconnected while the standby served on its separate address and reconnected when the original address answered again.
The deployment needs one shared address in front of both servers. An enrolled client should reconnect through it after the standby takes over without joining again.
The client saves the address in `src/client/internal/enroll/join.go` and uses it in `src/client/internal/link/session.go`.
It does not block the move.

## 2088. Claude Code interactive mode is unavailable on macOS

Found on 2026-12-06 in the first signed-in agent check on a Mac. State: implemented on 2026-12-08, with the regression gates still open.
The native Claude Code runner previously advertised interactive mode on Linux only.
The server declined the Mac's interactive start before it created an agent.
What must hold: a Mac with Claude Code and working Seatbelt isolation can run an interactive agent with its selected Studio sign-in and private home.
The platform gate now includes Darwin.
The launch keeps `CLAUDE_CODE_OAUTH_TOKEN` and `CLAUDE_CONFIG_DIR` from the selected Studio sign-in.
Seatbelt gives the agent its own home and temporary folder.
The interactive launch also sets `CLAUDE_CODE_TMPDIR` and clears inherited Git credential helpers.
The merge with the newer signing work keeps that helper reset in the sandbox plan, so it does not truncate Git's settings for the machine's signing key.
`TestSeatbeltInteractiveKeepsGitSettings` fails without that correction.
The Linux host ran that command-composition regression with the portable Seatbelt sources and real Git.
That check passed after failing on the missing signing settings before the correction.
It does not exercise macOS confinement.
The earlier Mac checks recorded a paired interactive session and a production Seatbelt launch with a synthetic selected sign-in.
On 2026-12-08, Darwin vet and the runner and sandbox test compilations passed on the Linux host.
A Linux-only pasta installation test inherited from the base branch had prevented the Darwin test build.
That test now lives in a Linux-only file with the same assertions.
The Linux paired interactive gate passed 14 of its 15 cases, including `TestInteractiveWholeMode`.
`TestInteractiveServerAdvertisesOnlyTheProvenKeeper` failed because the newer server refuses its old request to change model preferences.
The same failure reproduced on the merged base, `origin/dev` at `cc4b6b87`, alone.
The full Linux client pool ran 1,186 tests across 25 packages with two failures.
`TestBoardToolResults` and `TestRepositoryToolSchemas` also failed on that base alone.
Issue 2121 records both tool-contract failures.
No branch-specific failure remained in the completed host gates.
This issue stays open until the regression gates pass.
The installed LaunchAgent restart remains unverified on a real Mac under issue 2130.
A live subscription with the Keychain locked remains unverified under issues 2090 and 2133.
Where: `src/client/internal/runner/interactive.go`; `src/client/internal/runner/harness_home.go`; `src/client/internal/runner/harness_profile.go`; `src/client/internal/sandbox/plan.go`; `src/client/internal/sandbox/seatbelt_darwin.go`; `src/server/internal/agents/run_mode.go`.
It does not block the move.

## 2089. The macOS client starts only after a graphical login

Found on 2026-12-06 in the first signed-in agent check on a Mac. State: open.
The installer loads the LaunchAgent in the graphical login domain, which already has to exist at install time.
The check found the service running in that domain and absent from the ordinary user domain.
After boot, the LaunchAgent stays unloaded until the user logs in graphically. The check did not reboot the Mac.
The setup instructions should explain this requirement. A Mac expected to take work before login needs a launch configuration that starts and connects after boot without a graphical session.
The installer chooses the launch domain in `deploy/install-client.sh`. The service is defined in `deploy/dev.lgtmstudio.client.plist`.
It does not block the move.

## 2090. Claude Code startup searches the macOS keychain with a server token set

Found on 2026-12-06 in the first signed-in agent check on a Mac. State: open.
The client supplied the server token and a private harness configuration folder to Claude Code.
The macOS system log showed keychain searches by `security` and keychain initialization by Claude Code during startup.
The agent completed its approved write with no sign-in prompt. The earlier locked-keychain error did not recur, and the check could not establish the lock state in the graphical session.
Identify what invokes `security` and verify that an agent using the server token can complete a turn without a keychain lookup. Issue 2068 holds the broader sign-in change.
The client sets the token and configuration directory in `src/client/internal/runner/harness_profile.go`.
It does not block the move.

## 2091. Agent Git can inherit a credential helper

Found on 2026-12-06 while reviewing the Mac agent's startup. State: open.
Agent Git disables prompts and signing but sets no `credential.helper` override. The separate publish path already sets an empty helper.
The agent environment should set `credential.helper` to an empty value so Git does not call a configured helper, including the macOS keychain helper.
The startup trace showed no Git credential-helper call. Issue 2090 holds the keychain searches that were observed.
The agent environment is set in `src/client/internal/sandbox/plan.go`. The publish path sets its override in `src/client/internal/publish/push.go`.
It does not block the move.

## 2092. Seatbelt refuses several operations during Claude Code startup

Found on 2026-12-06 in the first signed-in agent check on a Mac. State: open.
The macOS system log recorded refused reads of `.CFUserTextEncoding` by Claude Code, its adapter, `security`, and Git.
Seatbelt also refused Claude Code reads of the client adapter directory and outbound access to the system log socket. One refusal named a set-user-ID or set-group-ID execution but did not name the executable.
The approved write still succeeded, and the client log did not attribute any of these refusals to the run.
Identify which startup operations the agent needs and verify that those operations work within Seatbelt's confinement.
The macOS sandbox policy is in `src/client/internal/sandbox/seatbelt_darwin.go`.
It does not block the move.

## 2093. The macOS firewall can interrupt a new server or test listener

Found on 2026-12-06 in the macOS checks. State: open.
With the macOS application firewall enabled, it asks once for each new listening program whether to allow incoming connections. This applies to a server or a test program that listens on a Mac.
The macOS client test suite passed after incoming connections were allowed. In the two-server check, the Mac answered through a loopback tunnel, but a direct request timed out and the check did not establish the cause.
The server setup and test instructions for macOS should explain the prompt and how to check that the listener can receive connections.
The client test pool runs through `scripts/go-test-pool.sh`. The server opens its listeners in `src/server/internal/app/start.go`.
It does not block the move.

## 2094. The browser check for following new items in a real lead column can fail under load

Found on 2026-12-06 in a full parallel browser run. State: open.
The test “thread unit 3 follows new items in a real lead column and offers Latest when away” failed once in the full run and passed when run alone.
The test should pass in the full parallel run.
The test is in `src/frontend/e2e/thread-one-component.spec.ts`.
It does not block the move.

## 2099. A Claude Code sign-in taken from a login folder never reaches an agent

Found on 2026-12-08 in a first run against a real server. State: fixed on 2026-12-08 on branch `wt/fix-2099`.
"Use my existing sign-in" for Claude Code reads `.credentials.json` of the login folder, and the server stores it as the machine's session by rule 66 of `docs/specs/2026-12-02-server-holds-every-sign-in-design.md`.
The attempt ends as signed in.
The client's `fetchHarnessSignIn` gives Claude Code only a token from `claude setup-token` or a key, so the session is never given to Claude Code.
Every description of Claude Code with that sign-in therefore fails as signed out, and the sign-in shows as refused.
Claude Code replaces its refresh token when it renews a session.
A copy that renews on its own could therefore sign out the owner's own Claude Code on the same computer.
What must hold: the client gives an agent the session of a Claude Code login folder and keeps the owner's own sign-in working, or "Use my existing sign-in" is not offered for Claude Code.
The fix removes the existing and advanced login folders for Claude Code from the Sign-ins page's "Add account" dialog and the sample dialog.
The dialog directs the owner to "Log in from the terminal".
Pasting a token from `claude setup-token` remains available.
The dialog for signing an account in again no longer offers the existing folder either.
The first run's sign-in screen already withheld that option.
Codex and Antigravity keep their existing sign-in methods.
On 2026-12-08, the fix chose to withhold folder imports because the client has no safe path for returning renewed Claude Code credentials to the original login folder.
Giving an agent a copied session could invalidate the owner's refresh token.
`TestClaudeFolderSessionCannotLaunch` reproduces the successful folder import followed by a signed-out fetch of the same document.
The first and additional Claude Code account tests in `src/frontend/e2e/sign-ins.spec.ts` fail without the fix.
They check that no login folder is offered and that the terminal method starts on the chosen machine.
`src/frontend/e2e/claude-sign-in-sample.spec.ts` checks the sample dialog.
The browser tests also cover a pasted token, signing an account in again, the first run, and the unchanged folder imports of Codex and Antigravity.
On 2026-12-08, server admission also refuses Claude Code folder imports with a failed-precondition explanation, covered by `TestClaudeExistingFolderAttemptIsRefused`, while the Codex session-storage and Antigravity admission tests preserve their imports.
Where: `fetchHarnessSignIn` in `src/client/internal/runner/harness_home.go`; `folderSignIn` in `src/client/internal/runner/signin_terminal.go`; `AddSignIn` and `AgentSignIn` in `src/frontend/src/signins.tsx`.
It does not block the move.

## 2100. A new client without a system bubblewrap never installs the pinned one

Found on 2026-12-08 in a first run against a real server. State: fixed on 2026-12-08 on branch `onboarding-guided`.
Rule 7 gives a machine without a trusted system bubblewrap the pinned copy from the Codex release.
The cache of that copy is the folder `bubblewrap` in the client's adapter cache.
A new client's first probe ran before any adapter was installed, so the adapter cache did not exist.
The cache made only its own folder, so the install failed at once, and the machine reported its sandbox as missing.
Every description, start and sign-in that runs under the guard was then refused, and a Codex sign-in failed without a reason.
The fix makes the cache create the adapter cache first.
A run with the system bubblewrap hidden installed the pinned copy, and the probe passed, the private network included.
`install_into_a_new_state_folder` in `TestSprint5AdapterPin` fails without the fix.
Where: `prepareRoot` in `src/client/internal/runner/adapter.go`; `probe` and `pinnedBubblewrap` in `src/client/internal/runner/sandbox_launch.go`.
It does not block the move.

## 2126. A sprint could skip a required product review

State: implemented in `5a2ec884` on 2026-12-12, pending verification.
The [sprint facts](../src/server/internal/board/sprints.go#L345) detect a missing product review for a sprint delivering a current end result statement outside the exclusions.
The [review gate](../src/server/internal/workflow/gates.go#L98) refuses a missing or unfinished required review.
Verify with `TestReviewClosedNeedsThisSprintsProductReview` in [the sprint tests](../src/server/internal/board/stages_test.go#L261).

<details>
<summary>Original report of 2026-12-08</summary>

The gate `review_closed` is refused only when a task is in review, a stuck statement waits, or the sprint's product review is neither clean nor accepted.
The fact `ProductReviewOpen` is false for a sprint that has no product review series at all.
A lead that never opens a product review therefore moves the sprint from 6 Review to 7 Hand over.
What must hold: a sprint that delivers statements a person using the product can see has a product review that is clean or accepted before it leaves 6 Review.
Where: the `Facts` type and the `GateReviewClosed` case of `Evaluate` in `src/server/internal/workflow/gates.go`, and `sprintFacts` in `src/server/internal/board/sprints.go`.
The research note `docs/research/2026-12-08-100x-verification-lessons.md` gives the context.
It does not block the move.

</details>

## 2127. Tasks other than builds could avoid review or test evidence

State: implemented in `5a2ec884` on 2026-12-12, pending verification.
With agent review enabled, [every completed task except review itself](../src/server/internal/board/reviews.go#L63) goes to review.
With tests enabled, [the task check](../src/server/internal/board/task_runs.go#L29) requires evidence for a task of kind other that reports a commit or changed files.
A tests task under the tests-first setting needs a failed test item in a relevant suite.
Verify with `TestOtherAndTestsTaskEvidence` in [the gate tests](../src/server/internal/testruns/gate_test.go).
An item failure alone does not prove which assertion failed.

<details>
<summary>Original report of 2026-12-08</summary>

`goesToReview` sends only build and tests tasks to review, and `kindsOf` lets a builder, a test writer and a reviewer take a task of kind "other".
Work that a lead files as kind "other" is therefore never reviewed and never needs a passing test run.
The test-run check of a finish applies only to build tasks, so a tests task finishes without a run that shows its tests fail on their assertion.
The build loop design requires that each new test fails on its assertion before any code exists.
What must hold: every task that changes product code goes to review, and a tests task finishes only with a server run in which its new tests fail on their assertions.
Where: `goesToReview` in `src/server/internal/board/reviews.go`; `kindsOf` and the run check in `FinishTask` in `src/server/internal/board/tasks.go`.
It does not block the move.

</details>

## 2128. An unrelated passing suite could satisfy a build task

State: implemented in `5a2ec884` on 2026-12-12, pending verification.
The [run check](../src/server/internal/board/task_runs.go#L73) compares the repository, tree, current definition when present, and the exact required suites and operating systems.
[Coverage](../src/server/internal/board/task_runs.go#L129) also checks reported paths.
Verify with `TestTaskGateMatchesTheChange` and `TestRunCoverageBelongsToTask`.
The [individual test index](specs/2026-12-11-scoped-tests-and-held-gates-design.md) is separate work.

<details>
<summary>Original report of 2026-12-08</summary>

`passingTaskRun` looks for a passed run whose tree matches the task's tree.
The query does not compare the run's scope or its suites.
An agent that asks for a run of one chosen suite, or of the changed scope only, satisfies the gate with that run.
Issue 1173 ties the finish to the tested head, and this issue is about what the run on that head covered.
What must hold: the run that satisfies the gate covers the suites that the approved test definition marks as required for a build task.
Where: `passingTaskRun` in `src/server/internal/board/tasks.go`, and the request checks in `src/server/internal/testruns/runs.go`.

</details>

## 2105. The Linux client does not install pasta for a private network

Found on 2026-12-08 in the clean Debian 12 check of issue 2100. State: fixed on 2026-12-08.
The client installed the pinned bubblewrap without a system copy.
The production sandbox probe returned `ISOLATION_STATE_WORKS`.
Its private network result was `ISOLATION_STATE_MISSING`, because the system pasta was absent.
Rule 54 previously left pasta to the machine setup.
On 2026-12-08, the owner decided that Studio installs pasta itself on Linux when a trusted system copy is absent.
What must hold: the client installs a pinned static pasta for Linux amd64 and arm64 in its adapter cache without root or a system package manager.
A trusted system copy still takes precedence.
The fix uses the signed podman-static v6.2.1 archives, which build passt `2026_10_02.cba3570`.
The publisher, signature verification, archive hashes and executable hashes are recorded in `docs/specs/2026-12-08-pasta-pins.md`.
The installer verifies both hashes and stores only the pasta executable.
The probe and launch use a sealed memory snapshot of the selected cache copy.
The snapshot is sealed before its digest is checked.
Execution uses its descriptor with the executable name `pasta`.
The launch guard also verifies the selected cache copy before use.
Rule 54 and the deployment guide now describe this installation.
The clean-machine client installed the pinned copy automatically.
Its private network verification remains blocked by the missing kernel device in issue 2110.
`TestPastaInstallUsesVerifiedArchive` covers a new cache and refuses changed archive and executable checksums.
`TestProbeOfThePrivateNetworkWithPinnedPasta` checks the production probe with an installed copy.
`TestIsolationInstallsPinnedPasta` checks automatic installation, cache reuse and the launch's verified copy.
`TestPinnedPastaLaunchUsesVerifiedBytes` and `TestPinnedPastaProbeUsesVerifiedBytes` cover replacement and overwriting of the cache after verification.
These tests fail without the fix.
Where: `src/client/internal/runner/adapter_pins_pasta.go`; `probe` and `sandboxCommand` in `src/client/internal/runner/sandbox_launch.go`; `UsePinnedPrivateNetwork` and `probePrivateNetwork` in `src/client/internal/sandbox/network_linux.go`.
It does not block the move.

## 2106. A join token from the Vite website can name the backend's loopback address

Found on 2026-12-08 by the coordinator while enrolling the clean-machine client through the Vite website. State: open.
The coordinator reported that the token carried the backend's loopback address and was refused on the other machine.
The Vite website normally uses Hypertext Transfer Protocol Secure (HTTPS) and proxies the website's calls to the backend.
`CreateClientToken` supplies only `PlainPageOrigin` to the token issuer.
An HTTPS page supplies no plain page origin.
Without a saved public address, the issuer falls back to `LGTM_PUBLIC_URL`.
A loopback value there cannot enroll a client on another machine.
What must hold: the development setup advertises a backend enrollment address that the joining machine can reach.
The fix must preserve the server's origin checks and keep enrollment on an address that serves the machine routes.
A regression check must issue a token through the HTTPS development proxy and join from another machine with the issued token unchanged.
That regression check has not been added in this investigation.
The coordinator worked around the failure with a fresh token for the reachable backend address.
Where: `behind` in `src/frontend/vite.config.ts`; `CreateClientToken` in `src/server/internal/machines/records.go`; `PlainPageOrigin` in `src/server/internal/api/session_check.go`; `joinAddress` in `src/server/internal/machines/tokens.go`.
It does not block the move.

## 2103. The first run does not say which machine receives a clone

Found on 2026-12-08 in a first-run user test. State: fixed on 2026-12-08.
The GitHub tab names the destination folder below the repository list, but does not name the machine.
The Git link tab does not state the destination folder and machine together.
What must hold: both clone tabs state the destination folder and machine before the person adds a repository.
The fix puts one quiet sentence above the GitHub repository list and the Git link form, with the folder in monospace.
The Git link sentence follows the chosen destination folder.
The GitHub sign-in and Git link cases in `guided-first-run.spec.ts` fail without the fix.
On 2026-12-08, both clone tabs and the default folder selection use the saved service workspace before the machine workspace, covered by the server clone cases in `guided-first-run.spec.ts` with different saved and advertised folders.
Where: `GitHubTab` and `LinkTab` in `src/frontend/src/screens/model-defaults.tsx`; `src/frontend/src/texts/en.json`; `src/frontend/e2e/guided-first-run.spec.ts`.
It does not block the move.

## 2101. Cursor cannot be installed from the website

Found on 2026-12-08 in the first-run user test. State: fixed on 2026-12-08 on branch `wt/fix-cursor-install`.
The Agents step can already offer Cursor through the list of supported lead harnesses.
Its install dialog has no Cursor recipe.
The server's installation check and the `harness_installs` constraint accept only Claude Code, Codex and Antigravity.
An install request for Cursor therefore fails before the client receives it.
The client already has a pinned Cursor Agent command-line interface release, `2026.12.02-5c6ebdc`, with archive and runtime member checksums.
The publisher's Secure Hash Algorithm 256-bit checksums for Linux on x64 and ARM64 and macOS on ARM64 matched the existing pins when checked on 2026-12-08.
What must hold: an online machine without Cursor offers Add, and the installation uses the verified client pin.
The fix gives installation its own website list and shows the pinned Cursor recipe.
The server admits Cursor, and a new migration widens the existing table's constraint.
`TestServerInstallsAHarnessReportedWithoutAVersion` fails without the server fix.
The server case of `guided-first-run` fails without the dialog recipe at both screen sizes.
`TestCursorInstallUsesVerifiedArchive` checks installation into a new cache and refuses changed archive or runtime member checksums.
`TestCursorInstallMigrationPreservesExistingInstalls` checks the table upgrade and retains an existing installation's output.
Where: `src/frontend/src/harnesses.tsx`, `src/frontend/e2e/guided-first-run.spec.ts`, `src/server/internal/machines/commands.go`, the link migrations, and `src/client/internal/runner/adapter_cursor.go`.
It does not block the move.

## 2102. Every sandbox shares the same general home folder

Found on 2026-12-08 in the client's sandbox launch. State: fixed on 2026-12-08 on branch `wt/fix-agent-homes`.
Every sandbox using one client state folder mounted `sandbox/home` as its general home.
On Linux, that folder appeared at the owner's home path, including for harnesses that set the `HOME` environment variable elsewhere.
On macOS, the sandbox set the `HOME` environment variable to that shared folder.
The sharing included all harnesses, agents, projects, sign-ins and permission levels in that state folder.
Descriptions, account reads, sign-ins and probes also used that home.
Two agents could read or overwrite each other's settings, caches and conversation files there.
The harness folders in `harness-homes/<agent id>` were already separate for each agent.
Codex and Cursor deliberately share credential session folders between agents using the same sign-in.
What must hold: Each agent has its own general home across starts and client restarts.
Its existing harness conversation files and credential links must remain usable.
The fix selects a persistent sandbox home by a hash of the agent identifier.
Work without an agent gets a home inside its start's temporary folder.
The existing start cleanup removes those temporary homes.
Stopping an agent keeps its persistent home, as the lifecycle already keeps its harness home for resume.
The old shared home stays on disk and is never imported or mounted by new launches.
`TestAgentSandboxHomesArePrivateAndSurviveRestart` fails without the fix because another agent can read the first agent's home file.
`TestSandboxShellsHaveSeparateHomesAndCanResume` reproduces that leak in real sandbox shells.
The tests also cover separate harness conversations, shared credential renewal, client restart, temporary home cleanup and rejected directory links.
Where: `HomeFolder` in `src/client/internal/sandbox/sandbox.go`; `NewPlan` in `src/client/internal/sandbox/plan.go`; `SeatbeltCommand` in `src/client/internal/sandbox/seatbelt_darwin.go`; `startLaunch` and `sandboxCommand` in `src/client/internal/runner/sandbox_launch.go`.

## 2110. The clean Linux verification machine has no network tunnel device

Found on 2026-12-08 during the clean Debian 12 check of issue 2105. State: open.
The client automatically installed its pinned pasta without a system copy.
The machine has no kernel network tunnel (TUN) device at `/dev/net/tun`.
Pasta cannot create the sandbox's virtual network interface without that device.
The production sandbox probe reports working isolation and a refused private network.
Pasta reports that it cannot open the device and cannot set up the interface in the namespace.
What must hold: a Linux machine used to verify a working private network exposes the kernel device to the client.
The assignment allows no installation besides the scratch client and its automatically installed dependency.
The device prerequisite therefore remains a host setup task.
The deployment guide now names this prerequisite.
The failing check is the production `sandbox.Probe` on the clean machine, when its result is required to include `PrivateNetwork == StateWorks`.
The pinned-copy probe passes on a machine that exposes the device.
Where: "What a machine needs to run agents in a sandbox" in `deploy/README.md`; `network.join` in `src/client/internal/sandbox/network_linux.go`.
It does not block the move.

## 2111. Pinned bubblewrap can change between the guard's check and execution

Found on 2026-12-08 while reviewing the verification-to-execution gap in issue 2105. State: open.
The guard opens and hashes the pinned bubblewrap as a launch member.
Its final member check compares the pathname's metadata with the opened file before starting the command.
The command still executes bubblewrap by pathname.
A process that can change the cache can replace that pathname after the final check and before execution opens it.
The replacement can therefore run outside the sandbox without matching the verified digest.
What must hold: the bubblewrap that executes is exactly the immutable executable that the guard verified.
The proposed fix executes a verified immutable snapshot through its descriptor.
It must also preserve launches that use a systemd scope.
The required regression replaces the cached bubblewrap after the last member check and before execution, and requires the verified bytes to run or the launch to fail closed.
That regression has not been added, because this assignment limits the implementation to pasta.
Where: `runGuardLeader`, `openGuardLaunchMembers` and `guardLaunchMembersMatch` in `src/client/internal/runner/guard.go`; `sandboxCommand` in `src/client/internal/runner/sandbox_launch.go`; `BubblewrapCommand` in `src/client/internal/sandbox/bubblewrap_linux.go`.

## 2107. The Models design does not enumerate every provisional contract and migration cell

Found on 2026-12-08 during Models stage 1. State: open, with a conservative release annotation.
The initial-choice tables name the builder models and efforts.
The design also requires the shipped list to preserve additional provisional marks from the evaluation sheet.
It does not enumerate those marks for contracts and database migrations.
The public design alone cannot establish which of those individual cells carry the marks.
What must hold: the shipped evidence includes a public-safe mapping of the exact provisional cells.
The initial list conservatively marks both areas provisional and records this limitation in their Guide details.
The next evidence review should replace those broad annotations with the exact source mapping.
The test `TestInitialBuilderMapping` checks the named models and efforts against the public tables.
It also checks that the conservative provisional marks survive in every contract and migration seed.
Removing those marks makes that test fail.
Where: `docs/specs/2026-12-08-models-step-design.md`, under “The initial choices from the evaluation”, and `src/server/internal/teams/selection/registry.json`.

## 2108. An unapproved profile draft can change an approved model policy

Found on 2026-12-08 during the Models stage 1 review. State: fixed on 2026-12-08.
The approved profile policy retained the caller's capability, effort and tier slices.
It also retained identity aliases and the nested metadata of models from the previous policy.
Editing those inputs changed the approved policy without another approval or revision.
A production builder could therefore select a custom model approved only for messages.
What must hold: an approved policy owns its metadata and identity mappings at its recorded revision.
The fix copies nested slices for both retained metadata and new profile metadata.
`TestReviewUnapprovedProfileDraftCannotWidenApprovedCapabilities` fails without the fix because a draft capability edit permits production work.
`TestApprovedProfileDetachesRetainedAndNewMetadata` also checks retained metadata and aliases.
Where: `WithProfile` in `src/server/modeldefaults/validate.go`.

## 2109. Shipped model fallback loses earlier placement refusal reasons

Found on 2026-12-08 during the Models stage 1 review. State: fixed on 2026-12-08.
The shipped projection kept only the final placement's refusal for each skipped rung.
An exhausted first account followed by a blocked second account lost the quota refusal.
The skipped suggestion also omitted the machine and sign-in of its primary refusal.
What must hold: each skipped rung retains every distinct refusal code and the first rejected placement in selection order.
The fix keeps the first code and placement and appends distinct later codes, as the saved-ladder resolver does.
`TestReviewAllRefusalReasonsSurviveSuccessfulShippedFallback` fails without the fix when Codex remains available.
`TestReviewShippedFailurePreservesPlacementReasons` fails without the fix when every shipped rung is unavailable.
Both tests check distinct codes, repeated refusals and the primary placement.
Where: `Prefill` in `src/server/modeldefaults/resolve.go`.

## 2112. Choosing a folder requires knowing a path on the client machine

Found on 2026-12-08 during the guided first run. State: fixed on 2026-12-08 on branch `wt/folder-picker`.
The Folders tab required a typed path, so a person who mistyped it could not browse to the intended folder.
The client reported a missing path as a file, and the website said that the path was not a folder.
The owner decided on 2026-12-08 that a folder picker browses the machine that runs the client.
Personal uses its one computer without a machine choice.
A server installation lets the person choose an available machine that they may use, including their own computer.
The picker must show breadcrumbs, an Up action, Git repository markers, and a hidden-folder toggle that starts off.
The picker must report a cut list, a refusal, and a disconnected machine plainly.
A typed path must remain available as a navigation shortcut.
The review on 2026-12-08 found that a pending listing erased a later typed shortcut.
A successful listing now updates the folder list while preserving the typed path.
The delayed-response case in `folder-picker.spec.ts` fails without that correction.
A missing path must say that nothing exists there, while a file must still say that it is not a folder.
The fix reuses one picker in the Folders tab, the clone destination, and the add-repository dialogs.
It lists only the opened folder through `ProjectService.ListFolders`, which already marks repositories and bounds the result at 1,000 children.
Adding a scan root still requires the person to select its repositories.
The picker fills the phone screen and keeps the shared dialog's keyboard focus behavior.
The review on 2026-12-08 found that opening a folder removed the focused button.
Navigation now focuses the stable path input before replacing the listing.
The keyboard case in `folder-picker.spec.ts` fails without that correction.
It covers opening a child, going Up, following a breadcrumb, and closing with Escape at both widths.
The contract gains missing-path values in `FolderRefusal` and `FolderScanRefusal`, because neither enum previously distinguished a missing path.
The review on 2026-12-08 found that an older server discarded the new refusal value.
The server now advertises support through `Welcome.missing_folder_refusal`.
A client talking to an older server sends the former not-a-folder refusal instead.
The client chooses the wire value on every stream without changing retained reports.
`TestPickerMissingPathNegotiatesOnReplay` fails without that correction.
It covers inspection, scanning, and listing across server upgrades and rollbacks.
`TestPickerDistinguishesMissingPathFromFile` and `folder-picker.spec.ts` fail without the fix.
The browser cases cover the sample server, machine choice, navigation, refusal messages, a cut list, and a disconnect at desktop and phone widths.
The Go browser cases in `real-server/folder-picker.spec.ts` passed on 2026-12-08 through the authorized disposable test wrapper.
They cover navigation, adding a folder, missing paths, files, keyboard focus, and a disconnect at desktop and phone widths.
Where: `src/frontend/src/folder-picker.tsx`; `src/frontend/src/screens/model-defaults.tsx`; `src/frontend/src/screens/service.tsx`; `src/client/internal/folders/checkout.go`; `src/client/internal/folders/scan.go`; `src/server/internal/projects/folder_scans.go`.

### Deployment modes for issue 2112, added on 2026-12-08

The owner's [four deployment modes](modes.md) determine which client the folder picker browses.
In single node local mode (SNLM), Personal browses the person's only local client without a machine choice.
In multi node local mode (MNLM), the person chooses an allowed client on the local network.
In single node remote mode (SNRM), the picker browses the person's one client rather than the hosted server.
In multi node remote mode (MNRM), the person chooses an allowed client and the picker identifies that machine.
In every mode, breadcrumbs, typed paths, scan roots and clone destinations refer to the chosen client's filesystem.
Opening the website on another computer does not change that filesystem.
The selected client remains identified when it disconnects.
The picker must explain the disconnect instead of switching to another filesystem.

## 2118. I was signed in but it looked like it was not true

Found on 2026-12-08 while starting a repository agent with Claude Code. State: fixed on 2026-12-08.
The machine reported its own Claude Code login as signed in.
Studio cannot use that login folder for an agent after issue 2099.
Settings showed a successful sign-in, and the first run and lead picker treated that report as ready.
The agent then failed because Studio had no sign-in for it.
What must hold: a machine login that Studio cannot use remains visible without counting as a usable Studio sign-in.
The fix distinguishes a machine login from a description that names a Studio sign-in.
Settings offers terminal sign-in beside the machine.
Its readiness count also accepts enabled Studio accounts that work on the machine.
The first run, lead picker, and Git message model picker use the same distinction.
The repository agent's failure notification now explains the required Studio sign-in.
It opens the Claude Code section of Harnesses.
The browser tests for a machine Claude login, enabled Studio sign-ins, the server's Agents step, and machine-only lead choices fail without the fix.
`TestRepositoryAgentSignInNotificationPointsToStudio` fails without the notification fix.
Where: `src/frontend/src/server/harness-signin.ts`, `src/frontend/src/harnesses.tsx`, `src/frontend/src/screens/agents-step.tsx`, `src/frontend/src/project-lead.tsx`, and `src/server/internal/notify/notifier.go`.

### The server also requires the Studio sign-in

Found on 2026-12-08. State: Fixed.

A machine-only Claude Code login enabled Resume and allowed server launch paths to queue a start without Studio credentials.
The client gives such a start a private home without those credentials.
Claude Code must have a usable Studio sign-in before a new start or a resume is queued.
The readiness predicate now requires that association.
The lead, worker, and resume paths refuse a missing Studio account.
The model-policy inventory also excludes machine-only Claude accounts.
Codex and Antigravity keep their existing login behavior.
The machine-only launch and resume regression tests fail without these guards.
The positive fixtures now supply Studio accounts explicitly.

Where: `src/server/internal/agents/collection_watch.go`, `lead.go`, `workers.go`, `resume.go`, and `src/server/internal/modelpolicy/inventory.go`.

## 2119. Login from the Terminal is disabled

Found on 2026-12-08 in the Add account dialog for Claude Code. State: fixed on 2026-12-08.
The Name field opened empty, so the terminal sign-in button and Add account button were disabled.
The reason for the disabled buttons appeared only after the name contained text.
The terminal sign-in therefore looked broken.
What must hold: a new account starts with a sensible unique name, and every disabled sign-in action shows its reason beside the button.
The fix suggests Personal, then Personal 2, and continues numbering past existing names within the harness.
It preserves an edited name when the account watch updates.
The server and sample dialogs show visible reasons and accessible descriptions for blocked actions.
The reasons cover an empty or duplicate name, a missing token or key, an unavailable machine, loading, and a sign-in already in progress.
The browser test for a unique new account name fails without the fix.
The sample dialog test also fails without the default name and disabled-button explanation.
The real Go server browser checks cover these controls at desktop and phone widths.
Where: `AddSignIn` in `src/frontend/src/signins.tsx`, `AddSubscription` in `src/frontend/src/screens/service.tsx`, and `suggestSignInName` in `src/frontend/src/server/harness-signin.ts`.

## 2113. Model defaults have no durable scoped server policy

Found on 2026-12-08 during the second Models implementation stage. State: fixed on 2026-12-08 on branch `wt/models-build-2`.
The pure model resolver has no durable service, project, or repository preferences.
Settings calls cannot yet enforce scoped authority or retain an unavailable override's history.
The server must preserve inheritance, verify revisions, and record fallback attention without changing saved ladders.
The fix adds a server policy service backed by service settings and revisioned local scope records.
The fix also adds a migration audit and durable resolution and attention history.
The inventory loader binds every account to its own report.
A disabled server credential cannot become a machine-local sign-in.
Older harness settings calls preserve migrated model history and reject competing model edits.
`TestInitialFillAndScopeIsolation` and `TestRevisionReplayAndAuthority` fail without this service.
Where: `src/server/internal/modelpolicy/`; `src/server/internal/settings/`; `src/server/internal/app/start.go`.

## 2114. Importing many project model policies prevents the server from starting

Found on 2026-12-08 in the stage 2 review of Models. State: fixed on 2026-12-08 on branch `wt/models-build-2`.
The legacy import saves every project in one transaction.
Each project records two feed changes, so 129 projects exceed the transaction limit of 256 changes.
The transaction rolls back, and every later startup repeats the failure.
What must hold: the import commits bounded batches and resumes safely after an interruption.
The fix commits at most 100 project scopes per transaction.
Each scope checkpoint commits with its policy, edit history, and original audit rows.
The service scope and completion marker commit after all project batches finish.
`TestReviewMigrationManyProjects` fails without the fix.
It imports 257 projects, rolls back an interrupted batch, resumes with a new service, and repeats startup without duplicating history.
Where: `src/server/internal/modelpolicy/legacy.go`; `src/server/internal/modelpolicy/migrations/0003_migration_scopes.sql`; `src/server/internal/app/start.go`.
It does not block the move.

## 2115. Migrating an omitted Git-message effort makes the existing writer unavailable

Found on 2026-12-08 in the stage 2 review of Models. State: fixed on 2026-12-08 on branch `wt/models-build-2`.
The compatibility projection always writes an effort pointer, including for an empty effort string.
The unchanged first-run website omits the effort when it chooses a Git-message writer.
After migration, the existing generator rejects that writer because the advertised efforts do not include an empty identifier.
What must hold: an omitted effort remains absent, and a configured effort keeps its value.
The fix creates the compatibility effort pointer only for a nonempty identifier.
The generator's availability check remains unchanged.
`TestReviewLegacyGitMessageEffortPresence` and `TestGitCompatibilityEffortPresence` fail without the fix.
`TestReviewMigratedEmptyEffortAvailability` checks the actual migrated setting against the existing generator for absent and configured efforts.
Where: `gitCompatibility` in `src/server/internal/modelpolicy/store.go`; `src/server/internal/checkouts/legacy_effort_review_test.go`.
It does not block the move.

## 2116. Completing the unchanged first-run screen rejects its Git-message setting

Found on 2026-12-08 in the stage 2 review of Models. State: fixed on 2026-12-08 on branch `wt/models-build-2`.
A fresh server records the model-policy migration marker before its first-run screen is used.
The existing website saves its Git-message choice together with the first-run completion flag.
The migrated settings writer rejects that choice and rolls back both fields.
What must hold: the unchanged first-run request saves its choice and completion together.
The fix accepts that transition when the first run is incomplete and no Git-message writer is configured.
It routes the choice into Small jobs in the same transaction as the completion flag and policy edit history.
It preserves other model defaults and the omitted effort.
Later conflicting writes remain refused.
`TestReviewFreshFirstRunSettingsWrite` fails without the fix.
It checks empty defaults, an existing lead default, request replay, policy history, and the later refusal.
Where: `src/server/internal/settings/store.go`; `src/server/internal/settings/first_run_models.go`; `src/frontend/src/screens/auth.tsx`.
It does not block the move.

## 2117. An oversized imported ladder makes Models unreadable and prevents Reset

Found on 2026-12-08 in the stage 2 review of Models. State: fixed on 2026-12-08 on branch `wt/models-build-2`.
Two valid legacy harness rows can combine into more than 32 rungs for one work key.
The imported ladder then fails scope validation before Models can return its projection.
The settings editor loads that projection before applying edits, so Reset also fails.
What must hold: an invalid imported ladder remains visible and editable without executing its valid prefix.
The fix validates scope boundaries separately from saved ladder shapes during resolution.
An invalid shape rejects the whole ladder as an unapproved policy and permits fallback.
The local projection retains every original choice.
The editor permits unchanged invalid imports while enforcing shape limits on new or changed ladders.
`TestReviewOversizedLegacyLadderRemainsEditable` and `TestOversizedStoredLadderIsAnInvalidChoice` fail without the fix.
They preserve a 34-rung import, show its rejection, repair one work key, and clear the remaining imports with Reset.
Where: `src/server/modeldefaults/validate.go`; `src/server/modeldefaults/resolve.go`; `src/server/internal/modelpolicy/service.go`; `src/server/internal/modelpolicy/compatibility.go`.
It does not block the move.

## 2122. Agent launches and generated Git messages do not enforce the resolved model policy

Found on 2026-12-08 during Models stage 3. State: fixed on 2026-12-08 on branch `wt/models-build-3`.
The shared contract describes a resolved launch policy.
The runner ignored that policy before opening a process.
Text generation returned only text, so its caller could not verify the observed model or account.
What must hold: a governed launch validates its explicit selection, approved capabilities, tier, effort, and exact account binding before sending a prompt.
A generated message must carry a matching observation before it can be used.
The runner now validates the policy and reports its observation separately.
The server resolves starts and Git messages, saves assignment authority, validates executable continuations at enqueue and dispatch, and blocks discrepant completion credit.
Structured user grants are checked at issuance, consumption, and replay.
Unused task grants are bound to their saved classification revision.
Board replies retain the original author's assignment binding.
`TestModelPolicyRejectsBeforeLaunch` and `TestModelPolicyObservationsAreSeparate` fail without the runner validation.
`TestGovernedWorkerContinuationAndDriftStop` covers real worker starts, continuation delivery, requested-value preservation, and discrepancy stop requests.
`TestGeneratedCommitMessageRequiresVerifiedPolicyObservation` refuses unverifiable generated text through the Git service.
`TestGovernedPostValidatesEachRecipientAndKeepsOriginalReplyAuthority` exercises per-recipient wakes and a reply after the original author changes assignments.
The website task responses preserve classifications and blocked assignment resolutions.
Discrepancy-driven task changes publish through the board feed.
Governed Claude Code native launches verify their observed model and effort before sending the goal.
Ad hoc test writers reserve a distinct model against a verified saved builder assignment.
`TestGovernedAdHocTestWriterStartsAgainstVerifiedBuilder` exercises actual worker starts and blocks both seats after builder drift.
`TestGovernedPublicStartUsesConfiguredNativeMode` checks the authenticated public request and executable native command.
The application installs launch policy before starting its agent sweep.
Definitive quota and account refusals automatically resolve immutable attempts under the same launch.
The link admits both bounded failure report types before dispatching them to the agent service.
Uncertain attempts remain durable across restarts and cannot advance without reconciliation.
Generated text uses durable client receipts and a nonexecuting outcome query.
A missing original call is fenced before a late transport replay can execute it.
A refused public start retains only its failure resolution and attention after the operation rolls back.
`TestGovernedWorkerDefinitiveQuotaRefusalRetriesOnce` fails without automatic agent retries.
`TestGeneratedCommitMessageRetriesOnlyDefinitiveRefusals` fails without generation retry and reconciliation.
`TestRefusedPublicProjectStartKeepsFailureHistoryWithoutPartialWork` fails without durable refusal evidence.
`TestFinishTaskAndObservedDriftSerializeWithoutCompletionCredit` races completion and drift in both orders and checks a queued dependent.
The queue regression retires stale recipient wakes with their refusal evidence.
The client receipt regressions prove replay after restart, cleanup gating, and late-call fencing.
Where: `src/client/internal/runner/model_policy.go`; `src/client/internal/runner/generate.go`; `src/server/internal/modelpolicy/`.

## 2123. Repository and board tool fixtures omit the model classification contract

Found on 2026-12-08. State: Fixed.

The board task summary gained classification fields in the shared contract.
The expected tool result omitted their emitted defaults.
The project-start request also gained a work area and a user model grant identifier.
Its handwritten tool schema omitted both arguments.
The tool schema must describe every supported request field.
Deprecated model-selection fields are omitted from the advertised schema.
The result fixture must include the classification that reaches the agent.
The schema now exposes both project-start arguments with bounded values.
The request test also checks that both arguments reach the server request.
`TestBoardToolResults` and `TestRepositoryToolSchemas` fail without these updates.

Where: `src/client/internal/runner/tools.go`, `tools_board_test.go`, and `tools_repository_test.go`.

## 2136. The development desktop cannot ship its normal output to a coordinator

Found on 2026-12-08 while implementing the desktop diagnostic design. State: fixed on 2026-12-08 on branch `wt/debug-collector`.
The development desktop previously wrote its diagnostics only on the machine running the app.
A coordinator could not read the main and renderer output through the independent collector described by stage 1.
An ordinary launch must open no diagnostic connection.
An explicitly enabled launch must preserve the normal output after screening secrets.
The fix adds the temporary desktop and website modules, an independent Go forwarder and collector, and the debug contract.
The collector prints the complete command that provisions the laptop credential through standard input and launches the app.
`TestFragmentRedactionAndLateSecrets`, `TestInputChunkRedaction`, and the headless desktop acceptance check fail without the shipping implementation.
The tooling applies to the current development desktop in every deployment mode.
It does not start or instrument the server, client, or native services.
Where: `src/desktop/debug-shipping.mjs`, `src/frontend/src/debug-shipping.ts`, `src/internal/debuglog/`, `src/server/internal/diagnostics/`, and `src/contracts/proto/lgtm/debug/v1/`.

## 2120. Terminal sign-in truncates Claude Code tokens and exposes continuation rows

Found on 2026-12-08 while retrying an agent with a stored Studio sign-in. State: fixed on 2026-12-08 on branch `wt/fix-claude-token`.
The original scanner stored 77 bytes from a 109-byte token.
Its replacement still exposed continuation repaints without the token prefix.
The review reproduced a 33-byte disclosure from a synthetic 78-byte token.
Removing terminal commands also concatenated overwritten text and the adjacent `Copied` label.
An interrupted display could become a stored partial token without the completion message.
The server retained output from ended attempts for replay.
What must hold: only an intact credential on the rendered screen can be stored after the completion message.
Every credential cell must remain masked through redraws and split reads.
Ended attempts must replay no output.
The second review found incorrect right-margin cursor edits in the original terminal screen.
It also found that spinner snapshots exhausted the output allowance before the authorization prompt.
Unsupported output disabled capture without ending the attempt.
The correction uses the maintained `charm.land/cvt` terminal emulator, pinned at version 1.0.0.
The suggested predecessor, `github.com/charmbracelet/x/vt`, is deprecated in favor of that module.
The emulator owns cursor addressing, tab stops, delayed wrapping, erasure, and scrolling.
The adapter retains persistent credential-cell masks and records observed automatic wraps.
Its supported subset excludes width-changing glyphs and controls whose cell provenance is not supported.
The third review found that erasure and saved cursor positions during a pending wrap could still store a different token from the website's display.
On 2026-12-08, the capture was changed to refuse every control or escape sequence during a pending wrap, except for a carriage return or a line feed.
The rule applies to every screen row, including each credential continuation row.
Printing another character continues the automatic wrap normally.
It joins only soft-wrapped rows.
It requires the versioned token prefix, between 78 and 4,096 token characters, and the completion message after the credential.
It refuses ambiguous credentials, unsupported screen operations, interrupted displays, and resizing after a credential appears.
The credential display is withheld until its rendered layout proves complete.
Cells repainted after the credential prefix stay private, except for the verified completion message.
Only changed masked rows reach the website.
Each mask preserves its cell width so a partial prefix cannot overwrite another prompt row.
Spinner redraws therefore leave room for the authorization address and the code prompt.
A refused capture ends the guarded program immediately.
The website receives a clear message directing the owner to Paste a setup token.
A refused resize also wakes an attempt that is waiting for terminal output.
Later output is suppressed so credential copies at new positions cannot escape.
Visible hyperlink metadata is screened separately.
The emulator and its added dependency versions are credited in `NOTICE` and `third_party/cvt/README.md`.
Their licence texts are retained under `third_party/cvt/`.
The unchanged upstream version 1.0.0 attribution is retained in `third_party/cvt/NOTICE` and the repository's `NOTICE`.
No implementation source was copied into the repository.
`TestReviewPartialRedraw` and `TestReviewSplitPartialRedraw` fail without the screen correction.
`TestReviewOverwrittenTokenAndCopiedLabel` covers both concatenation errors.
`TestReviewInterruptedPlainDisplay` covers the interrupted credential.
`TestSecondReviewRightMarginStoresWrongToken` fails without refusal of backspace and cursor-left operations during a pending wrap.
`TestThirdReviewMarginMatchesWebsite` fails without refusal of both erase-to-end-of-line and cursor save and restore during a pending wrap.
`TestClaudeScreenPendingWrapRefusesControls` covers every control byte and the admitted escape sequences at widths of 10, 80, and 500 columns.
It checks immediate refusal on public rows, credential rows, and credential continuation rows, including split reads.
`TestClaudeScreenPendingWrapAllowsTextAndLineBreaks` preserves printing, carriage returns, line feeds, and controls after a pending wrap is cleared.
`TestClaudeSignInAddressFromTerminalCapture` preserves the recorded Claude Code authorization screen and its extended hyperlink.
`TestSecondReviewSnapshotsPreservePrompt` fails without the bounded row relay.
`TestSecondReviewUnsupportedOutputStops` fails without immediate refusal and the specific fallback message.
The guard-backed refusal checks also cover short tokens, unknown token versions, and ambiguous displays.
`TestClaudeScreenEmulatorWrapProvenance` covers bottom-of-screen scrolling, tab stops, and saved cursor positions.
`TestClaudeScreenRefusalNotification` covers split glyphs, malformed controls, bounds, interrupted controls, and quiet resizing.
`TestClaudeScreenResizeClearsTheWebsite` checks that a resized display drops old prompt rows.
`TestClaudeScreenMasksPreserveColumns` checks that a short-prefix mask cannot wrap into the next row.
`TestClaudeTokenScannerWrappedTerminalOutput` covers automatic wrapping and split controls.
The earlier wrapping fixtures erased rows instead of wrapping them.
The corrected fixtures use actual automatic wraps.
The guard-backed `TestTerminalSignInStoresTheMaskedToken` checks complete storage and masked relay.
The server purges cached bytes when an attempt ends and drops late output.
`TestReviewEndedAttemptReplay` and `TestReviewServerEndedAttemptReplay` cover cache and website replay.
The server creates an empty output cache at startup.
A one-time migration removes earlier Claude terminal attempts so queued reports cannot restore their output.
`TestLegacyClaudeTerminalCleanup` covers the upgrade and preserves other harness attempts.
The migration has the existing five-minute startup deadline.
The coordinator must rebuild and restart both the client and the server.
The owner must sign in again because the incomplete stored token cannot be repaired.
No running stack was changed during this correction.
Copies in browsers, logs, backups, or conversations outside the server cache were not inspected or removed.
Where: `src/client/internal/runner/signin_screen.go`; `src/client/internal/runner/signin_terminal.go`; `src/server/internal/signins/attempts.go`; `src/server/internal/signins/migrations/0005_claude_terminal_cleanup.sql`.
It does not block the move.

## 2121. Two client tool-contract tests fail before the Claude token correction

Found on 2026-12-08 during the client race suite for issue 2120. State: open.
`TestBoardToolResults` expects a task result without the newer model-classification fields.
The encoded result includes those fields at their default values.
`TestRepositoryToolSchemas` counts eight arguments for `start_project`, while its link request has ten fields.
The new request fields are `work_area` and `user_model_grant_id`.
Both failures also reproduce with the original sign-in files from commit `b5b54b5d`, applied through a temporary Go overlay.
What must hold: the client tool schemas, encoded results, and tests agree with the current link contract.
The next check must establish whether each new request field belongs in the agent's schema or is owned by the engine.
The bounded correction for issue 2120 leaves these tests and tool schemas unchanged.
Where: `TestBoardToolResults` in `src/client/internal/runner/tools_board_test.go`; `TestRepositoryToolSchemas` in `src/client/internal/runner/tools_repository_test.go`; `src/client/internal/runner/tools.go`; `src/contracts/proto/lgtm/link/v1/tools.proto`.

## 2124. The repository instructions approval reads like an edit awaiting review

Found on 2026-12-08 during the owner's first-run review. State: fixed on 2026-12-09.
The approval request felt like an edit waiting for review.
The owner decided on 2026-12-08 that the repository agent introduces the file in the conversation after import.
What must hold: the agent says that the file exists and summarises what it says.
It asks the owner to let agents use it, with "Approve", "Refuse" and "Open file".
The conversation now uses the existing exact-text approval request.
The bell and Needs attention remain the fallback, labelled "Let agents use this repository's instructions file?".
Opening the file does not approve it.
An agent starts without the unapproved instructions.
An import without a signed-in harness gets the conversation when the repository agent starts later.
The approval requirement and the need to approve changed text remain unchanged.
The repository role and the import message now ask for a summary of the file as material awaiting approval.
The conversation offers the three choices directly.
The browser cases in `agent-files.spec.ts` fail without the conversation, permission wording and shared decision.
They cover opening without approval, approval, refusal, changed text and an agent that starts after import.
`TestRepositoryInstructionsWalkthrough` checks the shipped role instructions.
These rules are identical in all four deployment modes.
Where: [the guided onboarding design](specs/2026-12-07-guided-onboarding-design.md#repository-instructions-after-import-decided-on-2026-12-08); rules 34a to 34e in [the guardrail design](specs/2026-12-02-guardrail-files-design.md#the-repository-file).
It does not block the move.

## 2125. The repository instructions selection differs by harness

Found on 2026-12-08 while recording the owner's decisions. State: fixed on 2026-12-09.
Rule 30 of the guardrail design selected `CLAUDE.md` first for Claude Code and `AGENTS.md` first for Codex.
The owner decided on 2026-12-08 that one repository file applies equally to every harness.
What must hold: Studio selects `AGENTS.md` first, then `CLAUDE.md` if `AGENTS.md` is absent.
Every harness receives the same selected text after the existing one-level `@` import replacement and exact-text approval.
The runner now uses this shared selection in both automatic and interactive starts.
The approval gate and the import restriction to regular files inside the working folder remain unchanged.
`TestRepositoryFileSharedSelection` fails if any of the four harnesses selects different text.
It also covers the `CLAUDE.md` fallback, one-level imports, changed imported text requiring approval, and the absence of either file.
The owner added on 2026-12-08 that the repository agent recommends one real file.
With only `CLAUDE.md`, it recommends renaming it to `AGENTS.md` and linking `CLAUDE.md` to it.
With two different files, it shows the difference and recommends merging them into `AGENTS.md`.
It changes files only after the owner agrees, through the repository's normal route to its base branch.
Studio follows a `CLAUDE.md` link only when it resolves to a regular file inside the working folder.
`TestRepositoryFileClaudeLink` covers an in-folder link, a link that leaves the folder, and a link to a directory.
The shared-selection check covers a checkout that uses the import line without symbolic links.
The repository role recommends the rename, merge or optional link and requires a separate agreement before changing files.
The first-run report changes no file.
These rules are identical in all four deployment modes.
Where: rules 30 to 34e in [the guardrail design](specs/2026-12-02-guardrail-files-design.md#the-repository-file).
It does not block the move.

## 2129. A builder notice can be refused after the owner's interactive terminal turn starts

Found on 2026-12-06 in the macOS paired interactive check. State: fixed on 2026-12-08.
The owner's draft and answer reached the thread, but the builder's completion notice stayed sent and its prompt command failed.
The keeper refused a prompt whenever any turn was open, including a turn that the owner had just started.
What must hold: a builder notice that arrives during the owner's terminal turn waits and then receives its own turn and delivery receipt.
The keeper now admits that notice into its existing queue.
The whole-mode test also waits for the checkpoint with the builder notice's exact number before submitting the owner's draft.
`TestNativePromptArrivesDuringTheOwnersTurn` fails without the admission correction.
That regression and the two adjacent owner-turn queue checks passed on the Linux host on 2026-12-08.
`TestInteractiveWholeMode` passed in its own process under the disposable PostgreSQL wrapper on that host.
The earlier Mac report also recorded the owner-turn regressions and all 15 paired interactive cases passing.
Where: `admitNativePrompt` in `src/client/internal/runner/interactive_session.go`; `src/client/internal/runner/native_owner_turn_test.go`; `src/linktest/interactive_whole_mode_test.go`.

## 2130. The interactive keeper has not been checked across an installed macOS LaunchAgent restart

Found on 2026-12-08 while finishing issue 2088. State: open.
The Mac runner check restarted the runner and reattached to the same keeper.
It did not restart a job managed by the graphical login domain.
The shipped LaunchAgent sets `AbandonProcessGroup`.
What must hold: restarting the installed client job preserves the same interactive keeper, terminal, and pending permission request.
Install a disposable LaunchAgent with the shipped settings and an isolated state folder.
Check a client process crash and the installer's unload and reload sequence separately.
The same waiting request must remain answerable after each restart.
Reboot and graphical login have different lifetime rules and need separate checks.
No installed LaunchAgent restart was exercised by the Linux host checks.
Where: `deploy/dev.lgtmstudio.client.plist`; `deploy/install-client.sh`; `src/client/internal/runner/keeper_client.go`; `src/client/internal/runner/interactive_keeper_test.go`.
It does not block the move.

## 2131. macOS has no enforced limits for agent memory and processor use

Found on 2026-12-08 while reviewing the isolation used by issue 2088. State: open.
Linux applies memory limits and a central processing unit quota when the systemd user limiter is available.
The macOS limiter is absent.
The machine details report "No limits" for that result.
The agent-count setting does not bound the resources used by each agent and its tools.
What must hold: the macOS resource guarantees are decided and the machine details describe what is enforced.
If limits are added, a test must measure enforcement across an agent and its tool processes.
The details must report the enforced values.
The Linux compilation checks do not establish resource enforcement on macOS.
Where: `src/client/internal/sandbox/limits_other.go`; `src/client/internal/sandbox/limits_linux.go`; `MachineIsolationRows` in `src/frontend/src/screens/service.tsx`.
It does not block the move.

## 2132. Machine details give the same private-network label to different isolation mechanisms

Found on 2026-12-08 while reviewing the isolation used by issue 2088. State: open.
A Mac reports "Private network" as "Works" when its Seatbelt connection-policy probe passes.
Seatbelt denies outbound loopback connections and restricts local sockets to the paths in its profile.
Other outbound connections use the host network.
Linux can create a separate network namespace for each agent through pasta.
What must hold: the machine details name the boundary that the machine actually verified.
The macOS details should identify the Seatbelt connection policy.
The Linux details should identify a private namespace when the probe verified one.
Keep the name-resolution and loopback checks on both platforms.
A future display regression must distinguish these two successful probe results.
No website wording was changed while finishing issue 2088.
Where: `MachineIsolationRows` in `src/frontend/src/screens/service.tsx`; `src/frontend/src/texts/en.json`; `src/client/internal/sandbox/network_other.go`; `src/client/internal/sandbox/network_linux.go`; `src/client/internal/sandbox/seatbelt_darwin.go`.
It does not block the move.

## 2133. Real Claude Code hooks and shell tools remain unverified with the macOS Keychain locked

Found on 2026-12-08 while finishing issue 2088. State: open.
The earlier production keeper and Seatbelt check used a synthetic selected sign-in and a stand-in program.
A separate Seatbelt shell test checked confinement.
Neither check established the live subscription path with the Keychain locked.
What must hold: a real Claude Code lead under Seatbelt completes a turn using a Studio sign-in while the Keychain is locked.
Use a disposable installation and a live subscription sign-in issued by the server.
Verify that the prompt and Stop hooks reach the keeper.
Verify that a shell tool inherits the private temporary folder and the empty Git credential helper.
Record whether Claude Code or its subprocesses attempt a Keychain lookup.
This check supplies the missing live evidence for issue 2090.
No live subscription or locked-Keychain check ran on the Linux host.
Where: `src/client/internal/runner/interactive_darwin_test.go`; `src/client/internal/runner/harness_profile.go`; `src/client/internal/sandbox/seatbelt_darwin.go`.
It does not block the move.

## 2134. Claude adapter aliases cannot satisfy canonical model defaults

Found on 2026-12-08 during the Models stage 3 review. State: fixed on 2026-12-08.
The pinned Claude adapter advertises `opus`, `sonnet`, and `haiku`.
The shipped policy requires the corresponding canonical 5.5 identifiers.
A signed-in Claude-only machine therefore cannot start a project without saved defaults.
What must hold: the approved identity bridge connects each alias to its canonical model only for the verified adapter release.
Exact approved identifiers remain usable.
An unknown alias mapping is refused with a clear explanation.
The registry now records the mappings for adapter 0.113.0.
The registry package documentation records their pinned sources and the Codex and Antigravity checks.
The inventory normalizes verified availability without widening model permissions.
The launch contract carries versioned aliases.
The client selects the advertised alias and reports its raw identity with the adapter version.
The server checks the same mapping when it validates the observation.
Native launches retain the canonical identifier.
The behavior is the same in every deployment mode.
`TestReviewClaudeAdvertisedAliasesLaunch` fails without the fix.
It covers the public project start in both run modes, an exact identifier, and the explained refusal of an unknown adapter version.
`TestGovernedClaudeAliasConfiguration` checks the executable adapter requests and their observations.
`TestVersionedAdapterIdentity` and `TestVersionedAliasObservation` cover version and harness boundaries.
The full contract suite also found stale link freeze hashes and a stage 2 descriptor snapshot.
The stage 3 changes caused these failures on this branch.
The revision 4 record and the affected descriptor snapshots now include the additive Models fields.
The new agent refusal values require the server's `Welcome.model_attempt_refusals` capability.
Every stream adapts a retained refusal to `OTHER` for an older server without changing its durable report.
Legacy text generation also receives `OTHER` instead of the new model refusal values.
Governed generation and outcome reconciliation require the client's version 2 text capability.
`TestModelAttemptRefusalsNegotiateOnReplay` and `TestLegacyGenerationUsesCompatibleRefusals` fail without these compatibility fixes.
`TestInteractiveServerAdvertisesOnlyTheProvenKeeper` also used the retired harness model-preference writer.
It now saves defaults through Models settings and changes only run modes through Harness settings.
It checks that the saved defaults survive the inventory update while retaining the Claude and Codex capability assertions.
Where: `src/server/internal/teams/selection/registry.json`; `src/server/modeldefaults/identity.go`; `src/server/modeldefaults/README.md`; `src/server/internal/modelpolicy/inventory.go`; `src/server/internal/modelpolicy/runtime.go`; `src/client/internal/runner/acp.go`; `src/client/internal/link/picker.go`; `src/client/internal/link/replay.go`; `src/client/internal/serve/dispatch.go`; `src/contracts/proto/lgtm/v1/model_defaults.proto`; `src/contracts/README.md`; `src/contracts/testdata/link-frozen.json`.

## 2135. Model enforcement rejects owner messages and review-only grants

Found on 2026-12-08 during the Models stage 3 review. State: fixed on 2026-12-08.
An upgrade enables model enforcement for existing agents without assignment bindings.
Dispatch then settles their queued owner messages as not delivered.
What must hold: an owner message requires no model binding at enqueue or dispatch.
The stored message origin now exempts owner messages from enqueue, queued release, and transport checks.
The transport exemption matches the recipient, start, and user item.
Agent-origin messages retain their continuation checks.
`TestReviewLegacyQueuedFollowupSurvivesPolicyEnablement` fails without the queued-release exemption.
`TestOwnerMessagesDoNotValidateModelBinding` checks the production transport guard for both Prompt and Steer, with and without a model selection.
`TestReviewHealthyOwnerMessageDispatch` fails without the transport exemption for a healthy governed worker.
That test also checks that lead and worker messages without bindings remain refused for both commands.
A model discrepancy still stops the process through its existing report path.

The grant endpoint also accepts a same-vendor review exception without an exact selection.
The resolver previously rejected that grant when it was consumed.
What must hold: a scoped review exception can authorize the normal default ladder.
The resolver now accepts a grant reference without an exact selection only when its review exception matches the same grant and reviewed subject.
Consumption derives the choice and exception exclusively from the saved grant.
The resulting resolution records the review exception separately from an exact-model grant.
The original launch can replay its consumed grant.
Another launch cannot reuse it.
`TestReviewSameVendorOnlyGrant` fails without the fix.
Both corrections behave the same in every deployment mode.
Where: `src/server/internal/agents/send_now.go`; `src/server/internal/agents/steer.go`; `src/server/internal/agents/model_dispatch.go`; `src/server/internal/agents/model_integration_test.go`; `src/server/internal/modelpolicy/grants.go`; `src/server/internal/modelpolicy/resolve.go`; `src/server/modeldefaults/resolve.go`.

## 2137. The website does not expose the server’s ranked model defaults

Found on 2026-12-08 during Models stage 4. State: fixed on 2026-12-08.
The server exposes separate Guide results and ranked Defaults ladders.
The first run previously moved directly from Agents to Repositories.
Settings still offered separate model pickers without scope inheritance or ordered fallback previews.
What must hold: the first run and the service, project, and repository settings expose the same Models page.
Guide remains read only.
Defaults preserves explicit work overrides when a group changes.
A failed save retains the draft.
An unavailable override remains visible beside the server’s fallback explanation.
The page now shows the server projections as a desktop table and phone cards.
The ladder editor supports ordered rungs, scoped inheritance, replacement previews, and selective list updates.
Drafts stay within their server, user session, and editing scope.
The first run visits Models after Agents, including when sign-in is skipped.
Repository settings remain available before the first checkout exists.
The existing Done action still completes setup.
`model-defaults.test.ts` checks display inheritance, empty overrides, comparison, and the sample projection.
`model-defaults.spec.ts` fails without the shared page and checks group preservation, retries, inheritance, draft navigation, and inventory conflicts at both widths.
The touched first-run and Settings browser tests check their Models handoffs.
These screens use the server’s placement and account previews in every deployment mode.
Where: `src/frontend/src/screens/model-defaults.tsx`; `src/frontend/src/server/model-defaults.ts`; `src/frontend/src/model-policy.ts`; `src/mock-server/src/models.ts`.

## 2138. The Settings permission browser checks cannot create their project

Found on 2026-12-08 during Models stage 4. State: fixed on 2026-12-09.
The permission checks fill the new-project goal and click Create project.
That button remains disabled before the tests reach their Settings assertions.
The fixture check fails at both desktop and phone widths.
The real-server permission check fails at the same step.
Both failures also reproduce with the unchanged website from base commit `7db74ded`.
What must hold: each test supplies the readiness evidence that allows its project to start before it checks permission settings.
The startup gates were fixed on 2026-12-09.
The browser fixtures advertised a machine login for Claude Code without a Studio account.
The paired fixtures also lacked approved model identities, medium effort, and the initial Models save.
The fix supplies a Studio account through the sign-in service and completes the initial Models save through the settings service.
The scripted permission servers now publish a working Studio account and its account-specific harness choice.
The permission-level fixture uses encrypted transport so its long watches do not exhaust the browser's connection limit.
The real-server permission walk now runs at desktop and phone widths.
Each walk resets the standing-rules switch and uses distinct stand-in markers.
The paired worker calls now classify their work and let Models select the harness.
The interactive stand-in reports the selected model and effort through its hooks and transcript.
No production readiness rule was relaxed.
The broader checks exposed a product defect in a first device sign-in.
Its machine session was stored successfully, but its account credential revision remained zero.
Models correctly refused that credential.
The fix establishes a positive account revision on the first stored session.
A replacement still advances the revision and refreshes living agents.
A migration repairs existing stored credentials without changing Antigravity's machine-specific revisions.
`TestDeviceCodeAttemptStoresTheSession` fails without the revision fix.
`TestSessionCredentialMigrationRepairsOnlyStoredCredentials` checks the repair and its idempotence.
The fixture permission suites pass with 21 checks and seven existing skips.
The real-server permission walk passes at both widths.
The real-server Models first-run checks and agent-files setup check also pass.
`TestAgentFilesRepositoryFileNeedsApproval` now reaches and passes its approval assertions.
Issue 2148 is not present on this base, so its startup findings are recorded here.
The remaining acceptance failures kept this issue open during the follow-up investigation.
The follow-up investigation on 2026-12-09 reproduced all four paired failures and the roster failure before changing them.
The two mode-change failures were product defects.
The session comparison treated the requested run-mode change as a change of authority.
It also rejected a fresh inventory revision when the resolved machine, account, credential, model, and effort remained the same.
The fix compares the concrete session authority after Models resolves the requested mode against current eligibility.
`TestGovernedModeChangePreservesSessionAuthority` fails without these fixes in both directions.
It also checks that a changed credential still refuses the saved session.
The worker-post failure was a test defect.
The scripted worker omitted the continuation binding returned by its tools.
The test now reads and returns that binding and waits for an idle lead before checking delivery through its input box.
The stand-in also let a long answer preview wrap and move the editor away from its fixed cursor row.
`TestNativeScreenLongAnswerKeepsTheEditorAtItsCursor` fails without the preview clipping fix.
The roster's missing screen decision was a test defect.
The stand-in now records the required decision after the owner agrees to the end result.
Its worker request supplies the work area and lets Models choose the harness.
Its model assertion now checks the refusal of a legacy edit to a governed assignment.
The resumed roster test exposed a product defect in the website's Nudge action.
The website omitted the exact continuation binding needed to wake its recipient.
The contract and agent watch now expose that binding, and owner posts return it for validation before enqueue and delivery.
The browser retry retains the original binding with the original request body.
The roster's lost-receipt check fails without the binding.
The server checks valid, missing, duplicate, and stale owner bindings and preserves refused posts and their wake outcomes.
The review on 2026-12-09 found that a retained agent could still have a projection written before the continuation field existed.
The kept-process inventory did not refresh that projection after a server restart.
The agent watch now reads the active assignment binding in the same read transaction as each snapshot or saved record.
A completed assignment clears any binding left in the stored projection.
`TestKeptGovernedAgentWatchRestoresContinuationAfterRestart` fails without the watch fix.
It reconciles an idle kept worker with its old projection, opens a fresh watch service, and uses the watched binding to wake the worker.
The review also found that the contract description omitted field 9 of `CreatePostRequest`.
`TestOwnerPostContinuationDescriptionAndOlderWebsite` fails without the golden description update.
It also checks that an older website can omit the binding in binary and JavaScript Object Notation requests.
An older binary peer preserves the added field when it forwards the request.
The website contract stays at revision 1, and the link source hashes do not change.
The fixture permission suites pass with 21 checks and seven existing skips.
The real-server permission, agent-files setup, Models, and roster suites pass with seven browser checks.
The prior paired run passed 29 cases.
Its only remaining failure was the Cursor case.
`TestAgentFilesCursorDocumentReachesTheAgent` was the final failing case.
This is a test defect because it requests an unsupported Cursor lead.
The recorded adapter offers the approved Grok choice only as a fast variant in Agent Client Protocol (ACP) mode.
The approved policy requires a proven non-fast interactive Cursor launch.
It has no evaluated Cursor lead default, and the client has no proven interactive Cursor path.
The decision on 2026-12-09 moves Cursor file composition to client-level coverage.
The paired case now asserts the unsupported-start refusal.
`TestAgentFilesCursorLeadIsRefused` checks the exact unavailable-choice reason that the website displays.
It also checks that the refused start never reaches the client.
The reserved-key rejection remains covered.
`TestCursorLaunchReceivesTheApprovedRepositoryInstructions` checks the first prompt of a complete client launch.
It covers AGENTS.md precedence, the CLAUDE.md fallback, imports from both files, missing approval, and an import changed after approval.
It compares the selected text and approval report with the other harnesses.
`TestCursorLaunchMergesTheComposedAgentFiles` preserves the Cursor settings and tool-server composition assertions.
The optional `TestCursorLiveReadsTheComposedInstructionsFile` composes approved imports into a temporary AGENTS.md and asks the installed Cursor command for a nonce found only in that file. It runs only with `LGTM_TEST_CURSOR_LIVE` set.
It uses a read-only request with fast mode disabled.
It skips when the command is absent or its sign-in is unusable.
It never reads, copies, or prints credentials.
The live attempt on 2026-12-09 found a local login, but the read-only request required authentication.
The live check therefore skipped with that reason.
This check establishes neither a Cursor lead policy nor an interactive launch.
The Models policy and production code are unchanged.
The final disposable PostgreSQL run passes all 15 paired agent-files cases with a fresh website build.
The runner test pool completes 507 tests with zero failures.
The private-information check and the diff check against the development base pass.
The account and Models readiness requirements are the same in every deployment mode.
Where: `src/frontend/e2e/permission-settings.spec.ts`; `src/frontend/e2e/sprint-ten-permission.spec.ts`; `src/frontend/e2e/real-server/permissions.spec.ts`; `deploy/test/realserver/realserver_test.go`; `src/linktest/model_policy_fixture_test.go`; `src/linktest/agent_files_fixture_test.go`; `src/server/internal/signins/attempts.go`; `src/server/internal/signins/migrations/0006_session_credential_revision.sql`; `src/server/internal/agents/resume.go`; `src/server/internal/agents/model_mode_change_test.go`; `src/linktest/run_mode_change_test.go`; `src/linktest/testdata/stand-in/native_screen.go`; `src/frontend/e2e/real-server/agent-roster.spec.ts`; `src/frontend/src/server/work-records.ts`; `src/server/internal/board/model_posts_test.go`; `src/contracts/proto/lgtm/v1/work.proto`; `src/server/internal/agents/collection_watch.go`; `src/server/internal/agents/model_restart_watch_test.go`; `src/contracts/testdata/golden/work.txt`; `src/contracts/post_continuation_test.go`; `src/contracts/README.md`; `src/linktest/agent_files_cursor_test.go`; `src/linktest/agent_files_test.go`; `src/client/internal/runner/profile_cursor_files_test.go`; `src/client/internal/runner/profile_cursor_instructions_test.go`; `src/client/internal/runner/profile_cursor_live_test.go`.

## 2139. Models can replay an uncertain save as a second write and lose an open ladder edit

Found on 2026-12-08 during the stage 4 Models review. State: fixed on 2026-12-08.
A committed save with a lost reply becomes disabled after its watch update arrives.
Keeping the draft during conflict review clears its request key and permits a second write.
An unapplied ladder edit also disappears when the person changes editing scope.
The phone editor inherits the base dialog's narrow width and rounded corners.
What must hold: an uncertain save replays its original body and key until its outcome is known.
An open ladder edit must prompt before navigation discards it.
The phone editor must fill the viewport with reachable actions and its own scrolling body.
The fix retains the unresolved request through watch updates, refresh, and conflict review.
The fix treats internal errors and interrupted replies as uncertain outcomes.
Further edits and discard actions wait for that outcome.
The navigation guard includes unapplied editor changes.
The sheet rules now override the base dialog explicitly.
The committed-save, unapplied-edit navigation, and phone-sheet checks in `model-defaults.spec.ts` fail without these fixes.
These rules are the same in all four deployment modes.
Where: `src/frontend/src/server/model-defaults.ts`; `src/frontend/src/screens/model-defaults.tsx`; `src/frontend/src/css/models.css`.

## 2140. Models mixes project preview revisions with repository saves and omits choice permissions

Found on 2026-12-08 during the stage 4 Models review. State: fixed on 2026-12-08.
Selecting a project preview adds its revision to a repository save's evidence.
The server compares repository-only evidence and refuses that save.
The ladder editor combines all suggestions without per-choice capability permissions.
A forbidden test-writer rung receives only a generic invalid-request error.
What must hold: save evidence belongs to the editing scope.
A project preview keeps its own project evidence separately.
Every editor offers only server-approved choices for its kind of work.
A disabled choice explains its missing capability tags.
A rejected save names the forbidden rung and its missing tag.
The fix adds per-work choice permissions and capability tags to the public website contract.
The server applies the same approved policy and inventory validation used by a new save.
The website intersects those permissions across every slot changed by a group edit.
The server supplies the editing revisions separately from each launch preview's revisions.
Editor permissions arrive through the watch because repeating them in a save receipt exceeds its 64 kibibyte limit with multiple signed-in harnesses.
The save receipt preserves its previous size budget and identical replay behavior.
`models_editor_review_test.go` covers repository preview saves, missing-tag errors, permission withdrawal, and bounded receipt replay.
Its repository-preview and missing-tag reproductions fail before the fix.
The capability picker and repository-preview save checks in `model-defaults.spec.ts` cover both website widths.
These rules are the same in all four deployment modes.
Where: `src/contracts/proto/lgtm/v1/model_defaults.proto`; `src/server/internal/modelpolicy/projection.go`; `src/server/internal/modelpolicy/editor.go`; `src/server/internal/modelpolicy/service.go`; `src/mock-server/src/models.ts`.

## 2141. Models has no website controls for grants or fallback history

Found on 2026-12-08 during the Models stage 5 browser walks. State: open.
The server stores structured owner grants and per-launch fallback history.
The website has no grant control on a user message or a task's model card.
It also has no Models attention page for the coalesced item and its history.
What must hold: a person can issue a scoped grant through the website and inspect each confirmed fallback outcome.
The history must retain the launch count, replacement, reason, occurrence and superseded revision.
The next fix adds those controls through the existing Protocol Buffers contract.
The missing attention read contract must be designed before the website consumes it.
The stage 5 walk checks grant enforcement through the authenticated public service.
It checks coalescing and verified replacements by reading the disposable database.
Those checks do not establish a complete website journey for these controls.
A browser check that issues a grant from either website surface or opens a Models attention item would fail until the controls exist.
This limitation applies in every deployment mode.
Where: `src/frontend/src/screens/model-defaults.tsx`; `src/frontend/src/components.tsx`; `src/server/internal/modelpolicy/grants.go`; `src/server/internal/modelpolicy/attention.go`; `src/contracts/proto/lgtm/v1/model_defaults.proto`.

## 2142. The Models acceptance walks do not prove every deployment or provider

Found on 2026-12-08 during Models stage 5. State: open.
The real-server browser fixture runs one server and one client on the test host.
Its harness and account are stand-ins.
A phone viewport does not make that fixture a multiple-client deployment.
What must hold: release acceptance separately walks single node local mode (SNLM), multi node local mode (MNLM), single node remote mode (SNRM) and multi node remote mode (MNRM).
The remaining checks need real machines with different inventories and a hosted server where the mode requires one.
Real subscription renewal, provider quota and profile-supplied harness behavior also need their own authorized verification.
Scoped read-only users and permission revocation are covered with injected authority in server tests because the live application has one owner identity.
The browser upgrade fixture reconstructs earlier saved version stamps against the current embedded list.
The server acceptance test changes the evaluated list and verifies selective acceptance without rewriting saved overrides.
Neither check runs an older installed binary through a real deployment upgrade.
A real screen-reader session remains outside the automated label and keyboard checks.
The next verification records the actual topology and provider evidence without treating a selected welcome path as proof of deployment.
No paid call or existing deployment was used for the stage 5 checks.
Where: `deploy/test/realserver/models_test.go`; `src/frontend/e2e/real-server/models.spec.ts`; `src/server/modeldefaults/journey_acceptance_test.go`; `src/server/internal/modelpolicy/list_upgrade_acceptance_test.go`; `docs/modes.md`.

## 2143. Models acceptance walks expose routing, save and display defects

Found on 2026-12-08 during the Models stage 5 real-server walks. State: fixed on 2026-12-08.
The public router omitted the project-intent, grant and revocation procedures.
All three calls returned an unimplemented response before their service handlers ran.
The website also hid the preview of an inherited exact work override.
Its group preview could therefore show a different model without showing the work's actual resolved choice.
An empty Builders group could also exceed the saved reply budget because each fallback preview repeated its source ladder.
The save rolled back and the website reported an unknown outcome for a valid edit.
Guide also omitted current unavailability even when the server had rejected its evaluated choice.
What must hold: authenticated grant calls reach their handlers through the normal origin, session, decoding and request-size gates.
Every work row must show its own server preview when it differs from its group.
The fix registers the three grant procedures and gives project-intent goals the existing long-text request budget.
The fix shows inherited work previews alongside their source labels.
The fix bounds immutable save receipts by omitting derived display fields and, when needed, the local record.
The contract documents those omissions.
The website refreshes the full projection through its watch after saving.
Guide uses the matching server-supplied editor choice to mark current unavailability without changing its evaluated winner.
The new grant cases in `TestAgentRouterRoutesAndDiscovery` fail without the routing fix.
The new request-body cases check both binary and browser encodings.
The inherited-work case in `model-defaults.spec.ts` fails without the preview fix.
The real-server grant walk rejects an ungranted lead choice and verifies the exact granted launch.
`TestEmptyBuilderGroupSaveKeepsBoundedReplayReceipt` fails without the reply-budget fix.
The bounded-receipt browser cases verify full watch recovery and renewed editing.
The real-server quota assertion fails without the Guide warning.
These rules are identical in all four deployment modes.
Where: `src/server/internal/api/server.go`; `src/server/internal/api/agents_test.go`; `src/server/internal/modelpolicy/service.go`; `src/server/internal/modelpolicy/list_upgrade_acceptance_test.go`; `src/frontend/src/screens/model-defaults.tsx`; `src/frontend/src/server/model-defaults.ts`; `src/frontend/e2e/model-defaults.spec.ts`; `src/frontend/e2e/real-server/models.spec.ts`; `src/contracts/proto/lgtm/v1/model_defaults.proto`.

## 2144. The debug collector cannot read the server, client, or captured agent output

Found on 2026-12-09 during the second stage of desktop debug shipping. State: fixed on 2026-12-09.
The first stage accepts only desktop and renderer capture frames.
The server and client have no per-launch collector attachment.
Their output therefore cannot join the development desktop's collector session.
What must hold: an explicit launch setting attaches normal server and client logs, captured adapter reports, and captured agent and tool text to one session.
An ordinary invocation must open no collector connection.
The fix adds a shared temporary producer under `src/debuglog/`.
Each product package keeps its attachment in a removable `debug_shipping.go` module.
The server and client accept matching destination, certificate pin, credential-file, and session settings.
The desktop accepts the shared session identifier too.
The stack launcher passes the setting through an explicit Compose override.
The client observes accepted reports without changing the keeper protocol or giving keepers a collector dependency.
The observer queues a private copy of each accepted report.
The background worker retries a nonblocking snapshot of already registered secrets.
It never refreshes credential files from the debug path.
The producer copies raw input into a bounded queue that stays inside the process.
The background worker screens text and correlation fields before admission to the encoded shipping queue.
The local input queue holds at most 256 waiting entries.
The raw and encoded queues share one eight-mebibyte budget, including the input being processed.
The producer counts rejected input in the loss summary.
The server also mirrors its default structured logger while shipping is enabled.
Closing the attachment restores the original default logger.
A report whose secret snapshot is busy waits in the background worker.
Shutdown counts any report whose snapshot remains unavailable.
It also registers the structured logger's JavaScript Object Notation (JSON) spelling of each secret.
The forwarder rescreens complete messages independently when agent fragments are interleaved.
The queue and source tables remain bounded.
A temporary capture command attaches existing database, vault, editor, and keeper streams explicitly.
`TestProcessSourcesShareSessionAndScreenBeforeQueue` fails without the additional source mappings.
`TestProcessSourcesKeepSplitSecretsSeparate` fails when late screening discards interleaved fragments.
`TestStructuredProcessOutputMasksJSONEscapedSecrets` fails when structured logger escaping bypasses masking.
`TestDebugSecretsNeverRefreshOrWait` protects the nonblocking snapshot operation.
The review corrections were made on 2026-12-09.
`TestProcessLargeRegistryDoesNotDelayCaller` fails when masking or encoding runs on the caller.
`TestServerDebugMirrorsFullNormalOutputAndMasksConfiguredSecrets` fails when default sweep warnings bypass capture.
`TestDebugObserverRetainsReportDuringSecretContention` fails when snapshot contention silently discards a report.
`TestProcessUnavailableSnapshotCountsLossAtShutdown` verifies the summary for a snapshot that never becomes available.
`TestProcessShutdownInterruptsExpensiveMasking` protects the shutdown bound during background screening.
The command integration tests verify that captured output reaches the shared session without changing normal output.
The deployment instructions and `src/debuglog/STAGE2-ACCEPTANCE.md` record attachment and removal.
Where: `src/debuglog/`; the server and client command modules; the client application, link, and runner attachment modules; `deploy/up.sh`; `deploy/compose.debug.yaml`.
It does not block the move.

## 2145. The server image excludes the temporary debug producer package

Found on 2026-12-09 while the second-stage debug attachment was checked against the deployment build. State: fixed on 2026-12-09.
The server image copies only explicitly allowed source directories into its build context.
The new server and client command modules import `src/debuglog`.
That directory was not allowed into the build context.
A server image built from the new commands would therefore fail to compile.
What must hold: the image contains every source package that its server and distributed client binaries import.
The fix adds `src/debuglog` to the source allow-list.
The exact allow-list assertion now includes both the shared screening package and the temporary debug package.
`server_image_context_is_allow_listed` fails before the debug directory is included.
The 2026-12-09 review corrections keep the worker and default logger attachment inside the already allowed source directories.
The server command race suite verifies that the corrected attachment builds and runs with a disposable database.
The second review on 2026-12-09 found that structured attributes bypassed the raw queue's byte charge.
The queued record retained every original attribute despite a fixed reservation.
Warnings with distinct one-mebibyte string attributes retained about 32 million bytes against the eight-mebibyte budget.
The first correction copied and capped strings while leaving opaque values deferred.
The third review on 2026-12-09 found that the fixed opaque reservation still retained unbounded objects.
The review also found that truncation destroyed secret matches at the output boundary.
The recursive attribute accounting added a separate unbounded walk through nested groups.
What must hold: the raw queue retains only formatted bytes charged by their length.
Secret masking must precede the final output truncation.
The 2026-12-09 decision replaces deferred server record copies with caller-side JavaScript Object Notation (JSON) formatting through the standard structured logger.
The capture writer copies at most 311,296 bytes from each formatted record.
That cap includes the 262,144-byte output limit and 49,152 bytes of secret context.
The screening registry enforces a 16,384-byte limit on each stored secret spelling.
Percent encoding can triple that spelling's length.
The worker screens the full captured prefix before truncating the masked text with a marker.
Agent reports use the same order.
Continuous writers retain their existing screening across chunk boundaries.
The queue never retains the record, its opaque objects, or its handler.
The attribute accounting, recursive copies, and opaque reservations are removed.
Handler attributes are preformatted by the standard structured logger before the normal handler receives their slice.
The behavior is the same in all deployment modes.
`TestServerDebugStalledCollectorBoundsAttributeMemory` failed before the fix for opaque record and handler attributes.
Its other cases continue to cover strings, nested groups, multiple strings, and substrings of larger allocations.
`TestServerDebugMasksBeforeTruncation` failed before the fix by observing a secret prefix at the collector.
It covers messages, record attributes, handler attributes, attribute keys, and group names.
`TestServerDebugDeepGroupsUseSlogFormatting` failed before the fix because the deep record remained deferred after the caller returned.
It compares the caller's formatting with the standard logger's traversal of the same groups.
`TestServerDebugAttributesFormatOnceOnCaller` replaces the earlier requirement to defer opaque formatting.
`TestServerDebugWorkerBoundsFormattedAttributes` continues to protect bounded output for strings, maps, errors, and structured values.
`TestCapturedTruncationPreservesUnicode` protects character boundaries at the output cutoff.
`TestProcessMasksBeforeTruncatingCapturedOutput` covers reports, deferred reports, formatted logs, and continuous writers.
It includes an escaped secret at the registry's maximum accepted length.
`TestProcessLargeRegistryDoesNotDelayCaller` also checks admission of formatted logs with 2,000 registered secrets.
`TestServerDebugSnapshotsAttrsBeforeNormalHandlerConsumesThem` continues to protect the attribute snapshot.
The fourth review on 2026-12-09 found that the structured capture still formatted a complete 128-mebibyte string before retaining its bounded prefix.
The same review found that the raw input queue and encoded queue each retained an independent eight-mebibyte allowance.
The final correction gives the capture JSON handler a replacement hook that clips native string values before formatting.
Opaque maps, structs, errors, and stringers retain the standard structured logger's formatting cost.
The process producer now splits one eight-mebibyte budget evenly between its raw and encoded queues.
`TestServerDebugLargeStringAttributeHasBoundedCallerCost` fails when the capture materializes the complete string.
`TestProcessStalledWorkerSharesRawAndEncodedByteBudget` fails when a stalled worker can retain both full queue allowances.
Where: `deploy/server.Dockerfile.dockerignore`; `deploy/test/server-image.sh`; `src/server/cmd/lgtm-server/debug_shipping.go`; `src/server/cmd/lgtm-server/debug_shipping_test.go`; `src/debuglog/process.go`; `src/debuglog/forwarder.go`; `src/debuglog/process_test.go`.
It does not block the move.

## 2147. The instructions permission loses its difference when the selected filename changes

Found on 2026-12-09 while implementing the shared repository instructions selection. State: fixed on 2026-12-09.
The website looked for an approved version with the same filename as the pending file.
A repository moving from `CLAUDE.md` to `AGENTS.md` therefore lost the difference from its approved text.
What must hold: the pending permission compares with the repository's last approved text, even when the filename changes.
The fix selects the most recent approved content across both filenames.
The Home permission case in `stage-two-leftovers.spec.ts` now starts with approved `CLAUDE.md` text and pending `AGENTS.md` text.
Its difference assertion fails without the fix.
These rules are identical in all four deployment modes.
Where: `src/frontend/src/repository-file-approvals.ts`; `src/frontend/src/agent-files.tsx`; `src/frontend/e2e/stage-two-leftovers.spec.ts`.

## 2148. The instructions approval acceptance fixtures cannot start their first lead

Found on 2026-12-09 while checking issues 2124 and 2125. State: fixed on 2026-12-09.
The real-server instructions browser check leaves Create project disabled after its goal is filled.
It stops before the repository-file assertions.
The paired client and server check also stops at its first project creation.
The server refuses that check with the selected agent choice unavailable on the machine.
What must hold: these fixtures provide an available lead choice before checking repository instructions.
The acceptance startup fixes for issue 2138 supply the Studio account and the initial Models save.
The verification on 2026-12-09 also reproduced a phone fixture failure after project creation.
The navigation drawer remained open and covered the agent controls.
The shared helper now closes that drawer through its scrim before returning the project.
The phone check then exposed a bell assertion with a timeout equal to the approval polling interval.
The assertion now allows another poll and the server's reply.
The phone case in `agent-files-setup.spec.ts` reproduced both failures before these fixture corrections.
No production readiness rule was relaxed for these checks.
The real-server browser check now passes its repository-file assertions at desktop and phone widths.
`TestAgentFilesRepositoryFileNeedsApproval` now passes through the disposable PostgreSQL wrapper.
It checks the shared filename, withheld text, exact-text approval, changed imported text, and oversized-file refusal.
The paired `TestAgentFiles*` run passes 14 cases with a fresh website build.
The runner sweep passes all 505 tests.
The agent-files and stage-two-leftovers browser suites pass all 24 checks across both widths.
The frontend typecheck, the private-details check, and the difference whitespace check pass.
`TestAgentFilesCursorDocumentReachesTheAgent` still reaches the known unsupported-start refusal recorded in issue 2138.
That case remains unchanged while the owner decision is pending.
These fixture rules are identical in all four deployment modes.
Where: `src/frontend/e2e/real-server/agent-files-setup.spec.ts`; `src/frontend/e2e/real-server/agent-files.ts`; `src/linktest/agent_files_test.go`; `src/linktest/agent_files_fixture_test.go`.

## 2150. A terminal sign-in pauses without progress and Done cancels it

Found on 2026-12-09 while signing in to Claude Code through the website. State: fixed on 2026-12-09 on branch `wt/signin-progress`.
After the authorization code was submitted, the dialog showed no progress while Claude Code exchanged it.
The active Done button closed the dialog and cancelled the attempt after 27 seconds.
Nothing was stored, and the owner could not tell how the sign-in ended.
What must hold: the dialog shows that the exchange is in progress, and closing it keeps the attempt running.
The sign-in list shows signed in, refused with the safe reason, cancelled, or timed out when the attempt ends.
The fix shows a spinner and “Signing in…” after the code is submitted.
The close path stops following the private terminal without cancelling the client attempt.
The browser cases in `sign-ins.spec.ts` fail without the progress state, the non-cancelling close, and each named list outcome.
They run at desktop and phone widths.
Where: `SignInPanel` in `src/frontend/src/live/signin.tsx`; `useAttempt`, `AttemptSummary`, and `SignInRow` in `src/frontend/src/signins.tsx`.

## 2151. Sign-in attempts have no structured outcome log

Found on 2026-12-09 while diagnosing a cancelled Claude Code sign-in. State: fixed on 2026-12-09 on branch `wt/signin-progress`.
Neither the client nor the server recorded how the attempt ended.
The coordinator had to query the database to find the cancellation.
What must hold: the client and server each log one structured outcome with the attempt identifier, sign-in identifier, harness, method, outcome, refusal rule, and duration.
The record never contains a token, authorization code, or terminal content.
The fix carries a bounded refusal-rule code in `SignInFinished` and writes `sign_in_attempt_ended` through each process's existing structured logger.
`TestClientLogsOneSafeSignInOutcome`, `TestClaudeScreenNamesItsRefusalRule`, and `TestServerLogsOneSafeSignInOutcome` fail without the structured records and safe rule code.
The behavior is the same in every deployment mode.
Where: `src/contracts/proto/lgtm/link/v1/signins.proto`; `src/client/internal/runner/signin_screen.go`; `src/client/internal/runner/signin_terminal.go`; `src/server/internal/signins/attempts.go`.

## 2152. Claude Code never receives the Enter key after a pasted authorization code

Found on 2026-12-10 while signing in to Claude Code through the website. State: fixed on 2026-12-10 on branch `wt/signin-progress`.
The client wrote the authorization code and its Enter key to the terminal in one write.
Claude Code 2.1.322 read a full-length code and its Enter key as one paste, and kept the Enter key as text.
The code stayed at the "Paste code here if prompted" prompt, and the attempt waited until it expired.
A check on the real program confirmed it: a 92-character code with its Enter key in one write was not submitted, and the same code with the Enter key written half a second later was.
What must hold: the client writes the code, waits `signInEnterPause`, and then writes the Enter key alone.
`TestAuthorizationCodeEnterIsWrittenAlone` fails when the code and its Enter key share one write or follow each other too closely.
The behavior is the same in every deployment mode.
Where: `writeAuthorizationCode` in `src/client/internal/runner/signin_terminal.go`.

## 2153. Claude Code splits a long-lived token across explicit terminal rows

Found on 2026-12-10 while signing in to Claude Code through the website. State: fixed on 2026-12-10 on branch `wt/signin-progress`.
Claude Code 2.1.322 moved the cursor explicitly when a long-lived token was wider than its box.
The client read the first row as a short token and the next row as unrelated text, so it refused every real sign-in with rule `credential-shape`.
Nothing was stored, and no token text reached the website.
What must hold: the client joins a continuation only when the token fills its row and the next row contains only token characters at the token's starting column.
The same rule may join another row while the token remains within `claudeTokenLimit`.
Any other text or a different continuation column still refuses the sign-in with rule `credential-shape`.
The captured 100-column and 80-column screen structures are checked byte by byte, including the cursor jump inside “Store this token securely.”
The behavior is the same in every deployment mode.

## 2154. A registry sign-in could lose its method buttons or fail to save the account after approval

On 2026-12-10, a single-node desktop repeated the Claude subscription menu after a click and showed no buttons on the second menu.
Codex reached device approval on the same desktop, and Studio then reported that it could not save a portable account.
Studio now sends the selected button separately from partial terminal input and offers the buttons again whenever the client repeats the menu.
The client keeps the agent's state directory in the account home and skips machine-specific helpers when saving that home.
It restores the saved files in a fresh directory and opens a session before reporting success.
The website and client use the same flow in single-node and multi-node mode.
The regression tests use synthetic accounts. Completing personal subscription approval on macOS still needs verification.
Where: `claudeTokenScanner` in `src/client/internal/runner/signin_screen.go`.

## 2155. A registry account can cross the storage limit during encoding

On 2026-12-10, a macOS client reported a refused Codex sign-in after device approval.
The website reported the session storage limit. The client log recorded the registry method as unknown.
A synthetic account reproduced the refusal when its encoded document exceeded the size allowed for the original files.
A large session index can also count toward the limit because its name contains “session”.
In both deployment modes, Studio now allows space for encoding and tries conventional credential filenames if the index makes the account too large.
The client still verifies the result in a fresh home before saving it.
A limit refusal records the measured size or count and the bound in the client log.
The regression passes with synthetic data. A personal Codex account completed sign-in on macOS on 2026-12-10.

## 2156. A managed Claude subscription login opens the desktop Keychain dialog

Found on 2026-12-10 during a single-node sign-in on macOS. State: awaiting verification on the Mac.
After browser approval, the Mac displayed a missing Keychain dialog and the registry login command failed.
Studio had already assigned the account a private home, but the process could still contact desktop credential services.
The macOS client now restricts access to those services when launching a harness with a managed account home.
The restriction applies to login and to sessions that use the account, in both single-node and multi-node deployments.
A subscription sign-in must save its credentials in the private home and pass verification in a fresh home.

## 2157. The remote debug log misses desktop startup failures

Found on 2026-12-10 during a single-node restart on macOS.
The desktop reported a failure checking the PostgreSQL image, but the collector received no cause or exit status.
The single-node launcher now reports the failed step, a recognized cause when available, and the exit status to the debug log.
An unexpected local client exit also reaches the log.
Raw container output can contain credentials and stays out of the report.
The desktop uses this launcher when it starts a local stack. A desktop connected to a remote website skips it.

## 2158. A desktop update rebuilds OpenPencil when another image is missing

Found on 2026-12-10 during a macOS startup.
The editor finished its WebAssembly compilation after 17 minutes and 46 seconds, then its package builder reported a timeout.
The desktop previously scheduled all three image builds whenever one image was missing.
Single-node startup now downloads the prebuilt editor from a project release and checks the archive before loading it.
The desktop only builds service images that are missing.
The editor cache follows the editor build inputs across Studio revisions.
Starting a desktop against a remote website skips these local image checks.

## 2159. A verified registry account can fail to save before it reaches the vault

Found on 2026-12-10 after a Claude subscription opened a verification session on macOS.
The client then refused to save the account. The original log did not identify the filesystem condition.
Two tests reproduce this refusal when verification removes a temporary file or grows a settings file beyond the portable account limit.
The client now reads the surviving files from the original account and applies the same size limits as the initial capture.
If that reduces the set of files, the client tests that set in another fresh home before saving it.
This also applies when a second client verifies an existing account. New session history stays out of the vault.

## 2160. A native profile check can mark a verified registry account as refused

Found on 2026-12-10 after a macOS client reported a successful Claude sign-in while the website displayed Refused.
A signed-out native profile description could overwrite the registry account status on the same client.
The server now saves the profile description separately from the registry account check in both deployment modes.

## 2161. Studio offers the Apple Silicon Antigravity installer and then refuses the target

Found on 2026-12-10 when installing Antigravity 1.5.23 on macOS.
The client had the pinned Apple Silicon archive and executable checksums.
The native installer rejected the target before it downloaded the archive.
A clean Apple Silicon client now installs the pinned binary and starts its Agent Client Protocol server.
This installer runs on the selected client in both deployment modes.

## 2162. The Antigravity registry agent can leave Studio waiting for Google approval

Found on 2026-12-10 with registry agent version 1.5.2 on a clean Apple Silicon client.
The agent installed and offered personal and business Google sign-in.
After Studio selected personal sign-in, the client received no approval link during the four-minute test.
The registry agent advertised no terminal login method.
The publisher's native command-line version 1.5.23 advertised a terminal login method on the same machine.
For new accounts, Studio now installs a configured native Agent Client Protocol executable on supported clients and uses its advertised terminal sign-in.
The website receives the approval link even when the executable prints it across several terminal rows.
The account records which distribution created it so a second client can use the same one.
Previously saved registry accounts keep their original distribution.
The hosted Mac test stops at the Google consent page. Completing Google consent and restoring a real Google account on a second client still require an account owner.

## 2163. Retrying a refused registry sign-in during onboarding proposes a second account

Found on 2026-12-10 after a browser approval for Cursor.
The client reported that the registry login method failed.
Onboarding always opened the registry dialog in add-another-account mode.
The Agents step now shows the failed attempt and reopens its account on the client that ran it.
The same website handles retries in both deployment modes.

## 2498. A staged start loses the team role and checkout assignment

On 2026-12-19, a resume test reproduced the lost Git registration from issue 2496.
The server prepared the correct checkout assignment.
Its copy of the start command dropped the assignment before the client could see it.
The same copy omitted the team lead and import worker flags that select the tools an agent sees.

In Personal and Connect modes, the server now checks and copies the recovery assignment.
It also preserves both role flags.
The client protects managed worktrees from Git pruning.
It can restore a missing registration on Resume or when the responsible lead calls `repair_checkout`.
The tests in `src/linktest/repair_checkout_test.go` exercise both paths.

A second test showed that a sandbox with write access to the shared registry could unlock a sibling before pruning.
In Personal and Connect modes, the sandbox now sees the registry read-only.
The client grants write access to the checkout's private Git directory only when the registration points back to that checkout.
The Git lock and registration files stay read-only.
The test in `src/client/internal/sandbox/external_checkout_runtime_test.go` checks a worker commit, a locked lead and an unlocked sibling.

## 2521. The Import center could not read progress from the server

Found on 2026-12-21 by the end-to-end import check. State: fixed in the shared server router.
The board implemented `GetImportProgress`, but the server did not route the call to the board.
The browser preflight list also omitted the call.
In Personal and Connect modes, the Import center must be able to read the recorded and verified counts after sign-in.
The fix is in `src/server/internal/api/server.go`.
The checks are in `src/server/internal/api/work_test.go` and `src/linktest/ui_import_test.go`.
It does not block the move.

## 2522. The import check stopped when the server refused an empty drawing

Found on 2026-12-21 by the end-to-end import check. State: fixed in the test fixture.
The server rejects a zero-byte drawing before saving a revision.
The check expected a refusal in a successful reply and discarded the server's error message.
The check now requires the specific error for the empty drawing before it tests delivery.
The registration rule stays the same in Personal and Connect modes.
The fix is in `src/linktest/sprint_seven_relay_test.go`, `src/linktest/ui_import_fixture_test.go` and `src/linktest/ui_import_test.go`.
It does not block the move.

## 2523. The import check tried to edit the drawing in a stopped lead's worktree

Found on 2026-12-21 by the end-to-end import check. State: fixed in `src/linktest/ui_import_test.go`.
In Personal and Connect modes, the client can remove the lead's clean worktree after `finish_import` stops the lead.
The committed drawing stays on the import branch.
The check now opens that branch in a temporary worktree for the owner's edit.
It checks that the refreshed lead receives the edited drawing before capturing the screens again.
It does not block the move.

## 2524. The chat permissions check failed before the project lead could plan a sprint

Found on 2026-12-21 by the PostgreSQL teams tests. State: fixed in `src/server/internal/teams/chat_tool_boundaries_test.go`.
The test enabled repository tools with stand-in tables that lacked `projects.import_status` and `agents.session_id`.
The archived Import lead check reads both columns before dispatching a tool.
The fixture now includes both columns.
In Personal and Connect modes, only the project lead can plan a sprint for a work project.
It does not block the move.

## 2578. A project without a repository lacks two ways to work that other projects have

Found on 2026-12-24 by the review of projects without a repository. State: open.
The agents of such a project can start a test run, but the owner cannot.
`StartTestRun` looks for the main checkout of a repository, and it answers that this checkout must be online.
A worker of such a project can run only on the machine of its lead.
A start on another machine is refused with "The repository has no folder on the machine for new agents.", which names a repository that does not exist.
What must hold: the owner can start a test run in the folder of the project, and a worker can work on another machine or is refused with a reason that fits.
Where: `queueOwnerRun` in `src/server/internal/testruns/owner_runs.go`; `StartWorker` in `src/server/internal/agents/workers.go`.
It does not block the move.

## 2579. Many server tests start agents by a path that the product never takes

Found on 2026-12-24 by the cleanup of the server. State: open.
The agents service can start leads and workers without a model policy.
The application always installs a model policy, so no product path starts an agent this way.
At the time of the finding, 91 tests used the path.
These tests therefore do not check the start that an owner gets, and the code keeps a second branch in many places.
What must hold: the tests start agents with a model policy, and the branches without one are removed.
Where: the checks of `s.modelPolicy == nil` in `src/server/internal/agents/`, first in `lead.go` and `workers.go`.
It does not block the move.

## 2580. A full check does not show the tests that it skipped

Found on 2026-12-24 by the reviews of OpenCode and of the user interface import. State: open.
The paired OpenCode tests skip when `LGTM_TEST_OPENCODE_ARCHIVE` does not name the pinned package.
`TestUIImportEndToEnd` skips without the editor image, and only `deploy/test/ui-import.sh` starts it with the image.
No script of the full check sets either of them.
`scripts/go-test-pool.sh` counts a skipped test as passed and does not print it, so the result looks complete.
What must hold: the full check supplies both, and its last lines name each skipped test with the reason.
Where: `scripts/go-test-pool.sh`; `scripts/check-go.sh`; `src/server/integration/link/opencode_test.go`; `deploy/test/ui-import.sh`.
It does not block the move.

## 2581. Two paired checks end in a skip because their behaviour is not built

Found on 2026-12-24 by the cleanup of the server. State: open.
`TestSignInMethodsCloudPlatforms` expects cloud platforms as a way to sign in to Claude Code, and the server offers none.
`TestStageTwoRestHApprovalAndFeedback` checks the approval of a design and skips its last step, which is the move of the project to Plan.
On 2026-12-02 it was decided not to build a Plan phase for a project at that time, so an approved design leaves the project in Design.
What must hold: each behaviour is built and its check runs to the end, or the check no longer names it.
Where: `src/server/integration/link/sign_ins_methods_test.go`; `src/server/integration/link/stage_two_rest_h_mockups_test.go`.
It does not block the move.

## 2582. Adding a second folder of the same remote repository makes a second repository

Found on 2026-12-24 by reading the code that adds a folder. State: open.
Studio identifies the folder that a person adds by its machine and its path.
It stores the address of the remote repository, but it never compares that address with the other repositories.
A second clone of one GitHub repository therefore becomes a repository of its own in Studio, with its own projects, settings and approvals.
A person can attach the folder to the existing repository only by choosing that repository first.
What must hold: the behaviour is a decision and not an accident, and the person sees that another repository has the same remote.
Where: `attachRepository` and `recordFolderReport` in `src/server/internal/projects/reports.go`.
It does not block the move.

## 2583. Tests with fixed time limits can fail on a machine that is busy

Found on 2026-12-24 in complete test runs beside other work. State: open.
`TestRunnertestSharesApp` missed a time limit once and passed twice alone.
The Architecture watch test that also missed a limit showed a real fault, which issue 2667 records.
The package `src/server/internal/app` missed the 15 seconds of a start when it started one server for each of 78 processors at the same time.
With `-parallel 16` it passed.
Commit `7fbc4b153` repaired five other tests of that package and the scan test of the runner, which failed for the same reason.
Issues 2054, 2094 and 1895 hold other checks that fail under load.
What must hold: these tests pass in a full run, and a longer fixed wait does not hide a fault.
Where: `src/runner/runnertest/runnertest_test.go`; `src/server/internal/app/start_test.go`.
It does not block the move.

## 2584. Studio follows an approved suggestion by its text and not by its edit

Found on 2026-12-24 by the review of the suggestions of the agents. State: open, a known limit.
Studio looks for the text of an approved suggestion in the later instructions of the agent.
Two cases can therefore show a wrong state or a wrong count on the page.
In the first case, two suggestions have the same text, and an ordinary edit removes one of the two copies.
In the second case, a suggestion adds text and removes text, and Studio follows only the added text.
The form for a withdrawal has the same limit.
It cannot prepare the edit when the suggestion only removed text, or when its text appears twice.
The owner then edits the text by hand, and the server checks the result.
No case changes what an agent receives.
What must hold: the page shows the state of each suggestion correctly, also with equal texts and with removed text.
Where: `addedText` and `without` in `src/server/internal/workflow/suggestions.go`; `without` in `src/client/ui/src/screens/workflows/change.tsx`.
It does not block the move.

## 2585. A request that arrives while its preview ends can show an error

Found on 2026-12-24 by reading the code of the live preview. State: open, a known limit.
Studio can take the address of a preview tab that was closed when another preview needs it.
A request of the old tab can pass the first check just before that decision.
The person then sees an error in that tab and opens the preview again.
A renewal, a finished request or a new socket before the decision keeps the address.
What must hold: the person never sees more than this one error, and no request reaches the preview that takes the address next.
Where: `reclaim` and `endWhen` in `src/server/internal/display/frames.go`; `src/server/internal/display/listener.go`.
It does not block the move.

## 2586. Two servers on one database could write the same definition files

Found on 2026-12-24 by the review of the definitions of a repository. State: open, a known limit.
The server handles the saves of agents and workflows one after the other with a lock inside its own process.
This is enough in every deployment mode, because one server at a time uses a database.
With several servers on one database, a save could write its files and then find that another server had changed the base.
It would then end without naming the files that it had written.
What must hold: before several servers share a database, a save takes a lock that they share, or it stores its intent before the first write.
Where: `saves` in `src/server/internal/workflow/handler.go`; the rule in `docs/workflows.md`.
It does not block the move.

## 2587. A failed removal of a candidate can leave a hidden folder

Found on 2026-12-24 by the review of the candidate script. State: open, a known limit.
The removal moves the folder of a candidate into a hidden folder before it deletes the content.
When the deletion fails, the script moves the folder back for a later try.
It cannot do that when another process has created the old path meanwhile.
The rest then stays in a folder whose name begins with `.lgtm-remove-`, and `scripts/candidate list` does not show it.
What must hold: the list also shows such a rest, and the removal command accepts it.
Where: `discard` in `scripts/candidate`.
It does not block the move.

## 2588. A file that returns to the message box loses its type

Found on 2026-12-24 by the review of messages that were not delivered. State: open, a known limit.
A person can put a message that no agent received back into the message box.
The page then reads the files of the message and uploads them again.
A file that is not a picture gets the general type for binary data in place of the type that it had.
The server decides by the content of the file, so the agent receives the same file, and only the recorded type differs.
What must hold: the second upload of a file names the same type as the first one.
Where: `readFiles` in `src/client/ui/src/server/attachments.ts`.
It does not block the move.

## 2589. OpenCode has not run with a real local model

Split on 2026-12-24 from issue 2548, whose other parts are fixed. State: open.
The tests of OpenCode use the pinned program with a scripted model.
No Qwen model and no other real local model has answered an agent of Studio yet.
A model on a second computer has not been tried either.
What must hold: an agent with a real local model finishes a small task, uses the Studio tools, asks for a permission, and continues after a refusal.
The same check runs once with the model on a second computer.
Where: `src/runner/internal/agents/opencode_relay.go`.
Until this check has passed, no release describes OpenCode with a local model as proven.

## 2592. The Machines page does not say that a runner speaks another link revision

Found on 2026-12-25 during an update of a Studio in use. State: open.
A managed runner of another revision now takes its update from the server.
A runner that is not managed is refused with `link_revision_mismatch`, stops, and shows as offline.
Only the runner's own log and the diagnostics name the reason.
What must hold: the Machines page says that this runner needs an update.
This needs a field in the website contract.
Where: `src/server/internal/link/handshake.go`; `deploy/README.md` holds the steps until then.

## 2593. A container whose restart failed stays down

Found on 2026-12-25 when the server stayed down after the computer ran out of memory. State: open.
Docker restarts a container that stopped, but it does not try again when that restart failed itself.
The service `lgtm-stack.service` ends its work after the start, so it does not notice the missing container.
A person brings the server back with `systemctl --user restart lgtm-stack.service`, which creates the containers again and keeps the data.
A script that removes and creates containers by itself was tried and taken out on the same day, because it could remove a container that worked.
The cause of the missing data network of that evening could not be read again, because the update had removed the container and the log of Docker needs an administrator.
What must hold: the server comes back without a person after the memory is free again, and nothing removes a container that works.
Where: `deploy/lgtm-stack.service`; `deploy/up.sh`; `deploy/compose.yaml`.

## 2594. An import whose lead cannot start does not offer another harness

Found on 2026-12-25 when the saved sign-in of an import's harness was no longer accepted. State: open.
The start of an import now offers the harness of its lead, and a start whose sign-in is known to be refused creates nothing.
An import that stops later names the reason and the machine in its status, with the sign-in and Resume beside it.
A lead keeps its harness, so an owner who cannot sign in again archives the import project and starts the import with another harness.
The import center does not name this way, and the repository page still reads as importing until the project is archived.
What must hold: the import center starts the lead again with another harness and keeps the import and what it found.
Where: `src/client/ui/src/screens/import-center/stopped.tsx`; `src/server/internal/agents/resume.go`.

## 2595. How the earlier desktop app came to a white window is not proven

Found on 2026-12-24 when desktop version 0.0.2887 met a newer server and showed an empty white window. State: open.
Version 0.1.0 works with the same server.
The desktop now explains a missing interface, a missing script, a failed Reload and an answer without a website, and it offers a restart or another try.
It says the same when the website has drawn nothing 30 seconds after it loaded.
What must hold: the cause of the white window in version 0.0.2887 is known, and a test of the current version covers it.
Where: `src/client/electron/main.mjs`, the function `painted`.

## 2596. An interface capture that ends by force can leave a browser on Windows and a profile elsewhere

Found on 2026-12-25 while the end of a hanging capture was repaired. State: open.
On Linux and macOS the runner ends the browser of a capture that takes too long, also when Node hangs.
On Windows the runner ends only Node, so a browser that hangs can stay.
When Node hangs too, nothing removes the browser's temporary profile folder, on every system.
What must hold: a capture that ends by force leaves no process and no folder on any system.
Where: `src/runner/internal/serve/ui_capture_windows.go`; `src/runner/internal/serve/ui_capture_unix.go`.

## 2597. Another step of the Import center drops choices that are not saved

Found on 2026-12-25 by reading, while the conversation of the Import lead was repaired. State: open.
The Import center is built again for each step, so a change on Products or Extras is lost when the owner looks at another step before saving.
Opening and closing the conversation keeps the choices on every width.
What must hold: a choice stays until the owner saves it or leaves the project.
Where: `src/client/ui/src/app.tsx`, the key of `ImportWorkspace`.

## 2598. A conversation offers Resume while its agent waits for a renewed sign-in

Found on 2026-12-25 by reading. State: open.
An agent whose sign-in got a new secret is stopped until the machine has checked that secret, and then starts again by itself.
The Import center no longer says that the import stopped in that time.
The conversation and the list of agents still show the agent as stopped, and the conversation offers Resume.
What must hold: every screen that shows the agent says that its sign-in is being renewed.
Where: `Agent.renewing_sign_in` in `src/contracts/proto/lgtm/v1/agents.proto`; `src/client/ui/src/ui.tsx`.

## 2599. The runner does not build for Windows

Found on 2026-12-25 with `GOOS=windows go build ./src/runner/...`. State: open.
The build stops at `syscall.Stat_t`, which Windows does not have.
What must hold: the runner builds for Windows, and a check of each pull request builds it.
Where: `src/runner/internal/agents/project_folder.go`.

## 2620. A process number on macOS can change hands just before capture cleanup

Found on 2026-12-25. State: open.
When Node hangs, the runner checks each browser process against its start time, parent and group.
On macOS, the system accepts a process number for the signal.
If the process exits and its number is reused between the check and the signal, the runner could end an unrelated process.
On Linux, the runner sends the signal through a file descriptor that stays bound to the checked process.
What must hold: cleanup on macOS can end only processes of this capture.
Where: `src/runner/internal/serve/ui_capture_darwin.go`.

## 2601. A runner test of the secure connection can stop with a sleeping lock

Found on 2026-12-25 in one of two complete runs of the package. State: open.
`TestRetryWaitsForCanceledHTTPSDial` runs with a simulated clock, and the runner's database waits for its file lock with a sleep.
A process that another test starts at that moment can hold the lock for a short time.
The simulated clock then stops the whole package.
Sixty runs of the test alone passed.
What must hold: the test does not depend on what other tests start.
Where: `src/runner/internal/link/https_dial_retirement_test.go`.
It does not block the move.

## 2602. The stop of an idle chat or an idle team does not look at unsent text

Found on 2026-12-25 while issue 2600 was repaired, by reading. State: open.
Studio stops a chat and a team that were idle for a long time.
That stop looks at the turns, the messages and the reported state of the terminal, and not at text that the owner typed and did not send.
Such text is lost, as it was with an agent of a finished step.
The runner can already refuse a stop that nobody asked for, so these two stops can use the same field `may_refuse`.
The server then needs a place for the reason and for the time of the next look, because a chat has no step of a workflow.
Where: `stopIdleChat` in `src/server/internal/agents/chat_idle.go`; `stopClosed` in `src/server/internal/agents/closing.go`.
It does not block the move.

## 2603. An update can cancel a test or an action whose run is certain

Found on 2026-12-25 in the review of issue 2590. State: open.
An update from a version before link revision 9 looks at the assignment of the agent and of the agents above it.
When the lead of a workflow with phases began a new conversation, its assignment has a newer time, although nothing changed in it.
The test, the proof or the action that one of its agents asked for before that is then cancelled with a reason.
This happens once, at that update, and the work can be asked for again.
It is accepted, because the other choice is to guess a run.
Where: `AdoptWork` in `src/server/internal/workflow/runs.go`; `RenewProfiles` in `src/server/internal/workflow/shipped.go`.
It does not block the move.

## 2610. A team or a workflow step that finds no working sign-in names the models and not the sign-in

Found on 2026-12-25 by reading, while the starts of the owner learned to name a refused sign-in. State: open.
The owner does not choose a harness for a team or a step, because the model order chooses it.
When every sign-in of the order is refused, the refused start lists the models that were rejected.
The bell and Home name the refused sign-in, but the board and the workflow page do not.
What must hold: a team or a step that waits for a sign-in names the harness and the machine and offers the sign-in there.
Where: `src/server/internal/teams/queue.go`; `src/server/internal/agents/workers.go`; `src/client/ui/src/screens/workflows/run.tsx`.

## 2611. The server starts an architecture scan without asking for the standing of its sign-in

Found on 2026-12-25 by reading. State: open.
The architecture pages hold a scan, a blueprint and a question whose sign-in is refused on the machine.
The server saves such a job when another caller sends it, and the job then errors on the machine.
New project, the repository agent, a chat and an import have the check on the server.
What must hold: the server refuses the job with the same reason, and saves nothing.
Where: `src/server/internal/architecture/`; `StartStanding` in `src/server/internal/signins/choice.go`.

## 2613. A partial import that is resumed and errors before its runner accepted it shows no reason

Found on 2026-12-25 in the review of the sign-in notice. State: open.
An import that ended as partial keeps that state in its repository.
When the owner resumes it and the lead errors before the runner accepted it, the state of the repository stays partial.
The import center then shows "partial" and neither the reason of the stop nor Resume.
What must hold: a resumed import whose lead ended shows the reason and Resume, whatever its earlier result was.
Where: `src/server/internal/board/import_status.go`; `leadEnded` in `src/client/ui/src/screens/import-center/index.tsx`.

## 2614. Only a new project without a chosen model waits for the answer about its sign-in

Found on 2026-12-25 while the waiting start was built. State: open.
A new project, an import and a repository agent are accepted while the machine still checks the sign-in, and the lead starts when the answer arrives.
The chat of Studio, an architecture chat, a chat that becomes a project, a recovered conversation and Resume have no waiting start.
The server refuses them with the sentence that the sign-in is being checked, and the owner presses the button again later.
A start with a model that the owner picked is refused too, because the model is compared with the list of the account.
What must hold: every start of the owner either waits for the answer or is held by the page until it arrives.
Where: `src/server/internal/agents/chat.go`; `src/server/internal/agents/resume.go`; `src/server/internal/agents/model_lead.go`; `waitingLeadChoice` in `src/client/ui/src/project-lead.tsx`.

## 2615. The Architecture pages replace the remembered account when it cannot be used

Found on 2026-12-25 by reading, while an account that the owner picked became fixed for a new project. State: open.
The Architecture pages remember the last account, and they use the preferred account when the remembered one cannot be used on the runner.
The page shows the account that it uses, but it does not say that the other one was replaced.
The page also remembers an account that it chose itself, so it cannot tell a choice of the owner from its own.
What must hold: an account that the owner picked for an architecture job stays, and a refusal of it is named.
Where: `useAccount` in `src/client/ui/src/screens/architecture/account.tsx`.

## 2616. An unreadable model choice of a running agent is hidden without a log line

Found on 2026-12-25 by reading, while one unreadable agent record stopped ending the agents watch. State: open.
The agents watch leaves out a saved model choice that it cannot read.
The server logs this only for an agent that could resume, because only then it reads the record a second time.
A running agent with such a record shows no model choice, and nothing says why.
Where: `scanAgentCollectionRecord` in `src/server/internal/agents/collection_watch.go`.

## 2660. A screen leaves a combined mockup record only when the whole record is written again

Found on 2026-12-25 while large imports learned to record their screens in parts. State: open.
A part with `add_to_record` adds or replaces entries, and it cannot remove one.
An agent that wants to remove a screen must record the first part without this setting and then add all other parts again.
Each of these calls makes a revision, and the screens are missing from the record until their part returns.
What must hold: a part can name the screens that left the source.
Where: `combineMocks` in `src/server/internal/mockups/record_parts.go`.

## 2662. One design registration names at most 128 source files

Found on 2026-12-25 by reading, while the limits of an import were raised. State: open.
The tool `record_design` accepts at most 128 source files, 64 flows and 128 components in one call, and it has no parts.
The list of source files names supporting files, so an import with many screens can still register its drawing.
A larger design system must leave out some of its files, and its record does not say so.
Where: `designPaths` in `src/server/internal/mockups/design.go`.

## 2665. A preview can show code that an agent changed after the source commit

Found on 2026-12-25 while captures were bound to their source commit. State: open.
The runner starts a preview only from a worktree whose branch contains the import's source commit.
It does not compare the files of the application with that commit, so later commits or unsaved edits of the agent are also shown.
A live check of the reviewer with `read_design_record` does not compare the source commit of the preview at all.
Where: `containsCommit` in `src/runner/internal/previews/run.go`; `src/server/internal/mockups/live_browser.go`.

## 2666. A new state name that was saved without its earlier name cannot be joined later

Found on 2026-12-25 while a corrected mockup record learned to keep its agreed states. State: open.
An agent can give an agreed state of an import a different name and forget `renamed_from`.
The record then holds the new name, and the earlier name stays agreed as a second state.
A later call with `renamed_from` is refused, because Studio cannot tell this case from an attempt to join two agreed states.
Only the owner can then leave one of the names out.
A name that changes only its case is not affected.
Where: `omittedStates` in `src/server/internal/mockups/record_parts.go`.

## Waits for the owner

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
The stack serves HTTP/2 on its HTTPS listener, but its plain listener reaches a browser as HTTP/1.1.
Since 2026-12-06, the plain listener answers every address of the local network, so a page there has the same limit of six connections.
What must hold: on every address the owner can open, a write never waits for a watch to end.
Where: the plain listeners in `deploy/Caddyfile`, and the number of watches the website opens at once in `src/frontend/src/server/`.
It does not block the move.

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
Where: `releaseWaitingRows` in `src/server/internal/agents/resume_messages.go`, `deliverWorkingMessage` in `src/server/internal/agents/steer.go`, and the handoff flag of the outbox in `src/server/internal/link/outbox_send.go`.
It does not block the move.

## 1935. Nothing proves that `CLAUDE.local.md` and `AGENTS.md` stay unread in the Agent Client Protocol mode

Found on 2026-12-04 by the builder of item X2 of `docs/specs/2026-12-04-interactive-parity-design.md`. State: open, half answered on 2026-12-05.
The interactive mode starts Claude Code with `--setting-sources ""`.
Question 1 of `docs/research/2026-12-05-real-claude-code-findings.md` proves the interactive half for Claude Code 2.1.331.
With that flag the request to the model holds no text of `AGENTS.md`, `CLAUDE.md`, `CLAUDE.local.md`, the rules files, or the `CLAUDE.md` of the parent folder and of the profile.
The control runs without the flag received those files, so the check can see a file that is read.
`TestNativeReadsNoUnapprovedInstructionFile` pins the flags of the launch, so the proof holds while the flags and the pinned version stay.
The Agent Client Protocol mode is not proven.
It sends an empty `settingSources` list, or a list with only the user's own settings for a start with agent files, through the adapter and not through the flag.
No run shows what the adapter's program reads under either list.
If it reads one of the files, an agent takes instructions from a file of the repository that the owner has not approved, against rule 29 of the design.
What must hold: one run of the pinned adapter, with an `AGENTS.md` in a checkout without `CLAUDE.md` and with a `CLAUDE.local.md`, shows that neither file is read under both lists, or the session options are changed so that neither is read.
Where: `claudeAgentSettingSources` in `src/client/internal/runner/agent_files.go`; the session options in `src/client/internal/runner/acp.go`; `prepareClaudeNative` in `src/client/internal/runner/interactive.go`.
It does not block the move.

## 2164. The onboarding folder scan hides discovered repositories

The folder browser recognizes Git repositories that the scan omits when the client cannot finish reading their details.
The onboarding screen then reports that the folder has no repositories.
The scan must preserve discovered checkouts and indicate when their details are unavailable.

## 2165. Finishing or skipping onboarding can exceed the settings request limit

The website sends the saved model defaults with an unrelated settings change.
A large model policy makes the request exceed the server's 32 KiB limit.
The server preserves the model defaults when the website omits them.

## 2166. The client withholds an existing repository workspace with mode 0755

The website showed the default workspace, but a GitHub clone failed because the client required mode 0700 to report that folder to the server.
An existing workspace in the client user's home can allow other users to read and traverse it when only the owner can write.

## 2173. A verified registry account could be unavailable when starting a chat

On 2026-12-11, the account page showed a working Cursor sign-in on a second machine.
The project picker used a machine-wide harness description that could describe a different account.
The automatic lead policy could also refuse a manual chat that explicitly selected Cursor.
The fix needs an end-to-end check with a real provider account on the second machine.

## 2174. Antigravity accepted a sign-in locally and refused its copy on another machine

On 2026-12-11, two clients received the same saved account revision.
Only the first client reported that it could open a session.
The original result did not identify the failed verification step.

## 2175. A client could stay refused after a transient registry check failure

On 2026-12-11, two machines received the same saved revision for four accounts.
Three account checks failed on one machine.
A failed session check did not distinguish a startup error from an explicit request to sign in.
The server also treated an empty chat profile as a completed lookup until the client restarted.

## 2176. A new Mac project can fail after Git creates the worktree

On 2026-12-11, a read-only project using Claude Code failed with `worktree_refused` on Apple Silicon.
The same result occurred in a one-file repository with a commit.
Git listed the new worktree on the branch that Studio had requested.
A repository chat on the same machine returned the requested reply with the same account.

Testing on 2026-12-11 also identified the cause of issue 2176.
Git 2.23 printed an unrecognized path option before the worktree path and exited successfully.
The client compared that output to the expected path and refused the checkout.

## 2177. Two stopped chats could display their history without demonstrating resumed context

On 2026-12-11, a fresh website session retrieved each test agent's original reply after the agent stopped.
A Claude Code repository chat and a Cursor project chat then resumed on their respective machines.
Each received a request to repeat a value that appeared only in its first turn.
Neither produced the requested exact reply.
The check did not establish whether the provider received its previous context.

## 2178. A verified Mac Codex account could fail at read-only chat startup

On 2026-12-11, the local client verified the saved account and produced its chat profile.
A read-only repository chat failed with `isolation_unavailable`.
The same account answered a read-only project chat on a Linux client.

A repeat of the recall test for issue 2177 used the text field of the resume request.
The earlier probe had sent the question under an unused field.
Cursor returned its original answer after resuming on the same client.
The Claude Code session failed during startup before the question reached a turn.

## 2179. A verified file-storage account can be missing from the chat picker

On 2026-12-11, the Antigravity account opened a registry session on two machines.
Its restored home contained the token file without a separate scope file.
The chat profile reader required both files and rejected the account before a conversation could start.

## 2180. Account verification can race the first isolation check

On 2026-12-11, the Mac reported a process-start failure during client reconnection.
A registry account check could inspect the isolation state before the first probe had finished.
A cancelled first probe could also leave a refusal cached for later starts.

## 2181. Native chat could use a different home from the verified account on macOS

On 2026-12-11, the account verifier could open a registry session while the native chat profile failed on the same Mac.
The macOS sandbox wrapper assigned the general agent home after the native profile selected its private harness home.
The client now applies the profile's selected private home inside that sandbox.

## 2182. Cursor on macOS could verify an account and fail before starting chat

On 2026-12-11, Cursor’s native module loader failed before answering the protocol initialization call.
The client allowed the pinned files to be read, but the loader also needed to enumerate their build directories.
The macOS sandbox now permits directory listing at those package locations.

## 2183. Read-only Codex cannot start inside the macOS client sandbox

On 2026-12-11, the installed Codex command ran inside the Studio sandbox on an Apple silicon Mac.
Its own sandbox failed while applying the second macOS sandbox profile.
Studio refused the read-only project with an isolation error.
The same saved Codex account read a repository on a Linux client.

On 2026-12-12, the client began verifying the external sandbox of Codex on macOS.
The installed adapter ran commands in all three restricted modes against a local model fixture.
The operating system denied the write in Read only.
The other two modes allowed the write.

## 2184. The macOS Antigravity account can verify before a tool-enabled project is refused

On 2026-12-11, the macOS client verified the account and discovered the native Antigravity profile.
The Apple silicon release lacked a verified tool integration in Studio.
A tool-enabled project failed with a missing-adapter message even though the package was installed.
The Linux client used the same saved account to read a project file.
On 2026-12-12, Antigravity 1.5.23 called the authenticated worker list tool in a read-only test on Apple silicon.
The test checked the child environment, the conversation stream and the private profile.
Studio now admits that pinned release for tool use on Apple silicon.

## 2185. An older Git command can prevent the Mac from sending tests to another client

On 2026-12-11, a repository chat read a file successfully on macOS.
The same checkout produced two errored test runs with zero source bytes.
The Git executable selected by the client rejected the custom format for the tree listing.
The client now reads the standard listing and preserves tabs and newlines in file names.

## 2186. A dedicated test runner can receive a harness sign-in check

On 2026-12-11, a database test reproduced an account check on a machine with only the test role.
An approved machine now needs the agent role to participate in account checks and transfers.
The server checks the current role even for a command that it queued before a role change.
Restoring the agent role allows account verification to resume.
The change leaves cleanup commands available on machines that previously ran agents.

## 2187. The desktop skips onboarding on a fresh local server

On 2026-12-11, the local desktop opened Harnesses with no repositories and an unfinished first run.
That page stays accessible during onboarding so the owner can manage accounts.
The desktop now opens the website root and lets the website choose between onboarding and Home.
A configured website still opens the exact address that the owner supplied.

## 2188. A desktop launch change rebuilds the unchanged local website and server

On 2026-12-11, the onboarding fix changed the image tags for both services.
The desktop now bases those tags on the last change along the first parent of the current branch
that includes files outside the desktop, deployment tests, and documentation.
Both image builds already exclude those directories.
The editor keeps its own tag.

## 2189. The desktop image reuse test assumes a newer Git on macOS

On 2026-12-11, the Git executable on a Mac rejected the initial branch option in the test.
The test now selects the initial branch with a symbolic reference before the first commit.

## 2190. The first run clips the last agents in a short window

On 2026-12-11, a mouse wheel could not reach the last row of Add more agents on desktop or phone.
The website locks page scrolling, and the setup step grew beyond the window.
The step now scrolls within the available height and keeps its navigation buttons visible.
Moving to the next step starts at its heading.

## 2191. Model rows show below the first-run buttons

On 2026-12-11, padding left a gap below the sticky model controls.
The gap measured 32 pixels on desktop and 12 pixels on a phone.
The controls now provide the bottom spacing inside their own background.
The browser test checks the bottom edge before, during and after scrolling.

## 2192. A browser paste can leave the sign-in terminal without feedback

On 2026-12-11, a real browser paste sent the test input and showed no confirmation.
A microtask could clear the paste flag before the terminal received the input.
The terminal now consumes the flag when it forwards the input.
A fixed mask and a reminder to press Enter appear in the terminal header.
The mask reveals neither the value nor its length.

## 2193. A refused launch hides which setting failed

On 2026-12-11, a repository agent and a project lead failed before the first turn.
Both launches used an account that had passed verification.
The client recorded the same refusal for several different checks.
Neither thread included a diagnostic from the harness.
The client now identifies an unavailable option, a rejected option and a change that the session did not confirm.
It also distinguishes the account revision check and the server’s model policy check.
The messages omit the values supplied by the adapter.

## 2194. An answered question can leave the asking agent idle

On 2026-12-12, the server saved an answer without starting another turn for the lead.
The answer now enters the asking agent’s queue in the same transaction as the decision.
The thread links the message to the original question.
Delivery can wait for the client to reconnect.
The change leaves earlier decisions alone.

## 2195. A harness can finish a background job after its agent has ended the turn

On 2026-12-12, a test finished after the lead had promised to report the result.
Studio had no turn left to receive that result.
Managed Claude Code sessions now disable the built-in background task option.
The supplied lead instructions require the agent to check the original job and report its outcome.
A program can still detach itself.
Studio has no general completion notification for those programs.

## 2196. A late verification result can replace a newer account check

On 2026-12-12, a regression test reproduced this race with two clients.
A reconnect now respects an outstanding check and its retry deadline.
A credential renewal makes the new revision eligible for verification on the other clients.

## 2197. Two clients can attempt to resume the same conversation

On 2026-12-12, the server began reserving the current backup for one destination.
The source must stop or fail and release its folder before the handoff.
A destination that fails before opening the session releases the reservation after cleanup.
A successful handoff prevents a late upload or resume from the source.

## 2198. A project can select Codex before checking the machine’s sandbox

On 2026-12-12, the Mac could verify a Codex account but could not run a restricted checkout in a second sandbox.
Studio now checks the selected harness and the machine’s isolation capability before saving the project.
The owner can select a compatible machine and keep the same permissions.

## 2199. An upgrade can lose an idle agent before the server learns about it

On 2026-12-12, three idle agents lost their running status during a client upgrade.
Each conversation retained its session identifier and a server backup.
A restart on the same build preserved the two test conversations.
The client could start replacing an older agent process before reporting the sessions that it had inherited.
The client now waits until it has saved the first inventory for delivery.
It still waits for any open turn and tool calls to finish.

## 2200. The first proposed test definition disappears

On 2026-12-12, the server received the test definition and refused to run it before approval.
Rolling back the tool call also removed the proposal and the notification.
The test tool now returns that refusal as a completed response.
The owner can approve the proposal, and a repeated submission leaves one copy.

## 2201. The server image missed the shared agent limit package

On 2026-12-12, the desktop build omitted a required Go package from the Docker build context.
The image now includes the package.
The test checks the complete list of permitted inputs.

## 2202. Repository test commands and actions shared the access of the client

On 2026-12-12, the client began verifying the sandbox program before a test job or an action run.
Each run has its own writable files.
A missing sandbox stops the run.
The client keeps the database administrator account outside the job.

## 2203. A chat asked for authentication while Harnesses showed a working sign-in

On 2026-12-12, a chat rejected a saved sign-in after the process started.
The server now records the refusal for that account revision on that machine.
An explicit sign-in can replace the rejected revision after a fresh provider login.
A verified replacement lets an idle chat reopen its saved session without repeating the last prompt.
The same checks apply to the local client and to each remote client.

## 2204. An idle chat could repeat its original goal after an update

On 2026-12-12, an updated client tried to reopen two idle chats after the owner renewed a sign-in.
A change to the credential revision caused the server to discard the saved session link and send the original goal again.
An idle restart now requires the saved session.
The server checks the current machine, account, mode, and model choice before it resumes the session without a prompt.
An incompatible choice leaves the session available for recovery in either deployment mode.

## 2205. A Claude start reported additional skills after a client update

On 2026-12-12, the client rejected skills from the anthropic-skills namespace during a Claude start.
The launch report named skills outside the verified set.
Claude Code loads those skills from the signed-in account when it reads the managed user profile.
In both deployment modes, Studio requests that Claude Code leave account skills and plugins out of each new or resumed session.
The client still rejects any unexpected entry in a start report.

## 2206. A quiet tool call left the chat showing only Working

On 2026-12-12, a command ran for several minutes without returning output.
The conversation showed the same status as an agent writing a reply.
In both deployment modes, the website now shows the elapsed wait after a minute without a tool result.
A follow-up message leaves the timer in place while the same tool is pending.
The timer clears when the tool finishes or the turn ends.

## 2207. A project title can repeat a long goal

The server used to shorten the first sentence to a byte limit.
That could leave twenty words in the sidebar.
On 2026-12-12, the [title helper](../src/server/internal/titles/titles.go) began suggesting up to seven words for a new project or chat.
The complete goal or opening message stays available.
An explicit name takes precedence.
The change leaves existing names in place in every deployment mode.

## 2208. A repository can need a different development environment from the selected machine

On 2026-12-12, a repository agent and a project agent both found Node.js 24.14.0 where the [project](../package.json) requires at least 26.13 and less than 27.
The package manager also failed to resolve Corepack metadata inside the agent environment.
The user shell reported pnpm 12.16.1 successfully.
The [client](../src/runner/internal/devenv/resolve.go) now selects installed tools for each checkout.
Each machine needs its own compatible installations.
The Linux sandbox check alternated between two versions in an agent and a test job.
It left the default version unchanged.
The original macOS environment still needs verification.

## 2209. A simulated account could pass verification and fail to start a project

On 2026-12-12, the two-client sign-in test failed when it requested a project.
The simulated harness advertised a choice outside the server's model policy.
The test also skipped the onboarding step that saves model choices.
The [fixture](../src/server/integration/link/sign_ins_fixture_test.go) now uses the same policy as a new installation.
The [test adapter](../src/server/integration/link/sprint_six_fixture_test.go) also gets private permissions on machines that create group-writable files by default.
The guard still rejects a writable adapter.
The [local restart test](../src/server/integration/link/local_profile_test.go) exercises a second client that joins after the server restarts.
The test uses a simulated account and an in-memory replacement for the operating system key store.

## 2210. A repository chat could refuse promotion even on a clean checkout

On 2026-12-12, a [paired test](../src/server/integration/link/chat_history_test.go) reproduced a refusal on both server profiles.
The background process saved the record of chat edits inside its own temporary directory.
The client looked for the record in its permanent state directory.
The [client](../src/runner/internal/agents/promotion_ledger.go) now gives the background process a persistent location for that record.
The test checks that the original question reaches the new lead.
It also retries the same acceptance and checks that the server returns the same project.
A missing record from an older installation cannot prove which edits belong to a chat.
Save those edits separately before creating another project.
The same restriction applies on local and remote clients.

## 2211. The server image build could wait indefinitely for an Actions runner

On 2026-12-12, a download stopped making progress during a dedicated server build.
The [server build](../deploy/server.Dockerfile) now names each archive and limits each download to three attempts of at most ninety seconds.
The archive still has to match its recorded checksum.
A fresh local desktop starts without building this image.

## 2212. A changed symbolic link could hold a tested task open

On 2026-12-12, a [task completion test](../src/server/internal/testruns/selection_test.go) reproduced a hold on a symbolic link in a path covered by an approved test.
The server now records a separate digest of the link text.
It does not follow the link or count it as a deletion.
A link cannot stand in for previous test evidence about the contents of a regular file.
The same checks apply when the client that runs tests is on another machine.

## 2213. A locally signed macOS desktop image refused to launch

On 2026-12-12, the mounted installer passed signature verification on an Apple silicon Mac.
The loader then rejected Electron's own framework because the local signatures had no team identifier.
The candidate build now uses ad hoc signatures for Electron without hardened library validation.
Published builds still require Developer ID signing, the hardened runtime and notarization.
The installed candidate reopened the same local database and client identity after an interruption.
The signing change also applies to the desktop in client and viewer modes.

## 2214. A machine sign-in hid a recorded usage limit

On 2026-12-12, the browser check for clearing a usage restriction reproduced a missing limit on the Harnesses page.
The message about a separate Studio sign-in replaced the limit on the machine's account row.
The row now shows both facts in all deployment modes.
Clearing the restriction removes only the limit.
It leaves the Studio sign-in requirement visible.

## 2215. The settings tests expected retired controls and startup choices

On 2026-12-12, the integration checks used the former model settings and a service account with outdated permissions.
The tests now check that the owner can change a model through Models.
They also check that the old controls cannot override it.
The worker and stall tests now start with the same account policy as the running server.
These checks cover the settings shared by both deployment modes.

## 2216. A restart delayed the installation of a signed-in harness

On 2026-12-12, a local desktop restart interrupted the installation of the tools for a verified Codex account.
The client passed its general isolation check while the Codex check still lacked a required program.
A read-only chat failed until the next scheduled installation attempt.
A second restart after installation kept both Claude Code and Codex working.

In both deployment modes, the server can retry an interrupted installation for a verified account on the next check.
After three scheduled retries for a revision, further interruptions respect the normal delay.
A running installation still owns its request.
A rejected login still requires the owner to sign in.
The account dialog confirms the sign-in separately from runtime readiness.
Studio still blocks the chat until it can verify the requested isolation.

## 2217. Narrow Studio windows hid account controls and other page actions

Found on 2026-12-12 while testing sign-ins in a desktop window.
The Harnesses page reserved more width than the settings pane had.
The account state, model and actions could disappear beyond a clipped edge.
Several project, repository and setup panels also assumed a wide window.

The fix uses the available pane width to wrap controls and stack account details.
The navigation drawer keeps links reachable on phones.
The same rules apply to the website and the desktop app in all deployment modes.
The browser checks exercise sign-ins, setup, settings and project screens down to 320 pixels.

## 2218. Picking a button in a modal dialog activated it

On 2026-12-13, a dialog appeared above the element picker.
The desktop now consumes the mouse gesture before the page receives it.
A test picks a confirmation button in a scaled dialog and checks that neither the press nor the click reached it.

## 2219. An agent could act while the embedded page was hidden

On 2026-12-13, the desktop hid a guest view without pausing commands.
It now checks visibility before dispatch and before returning a result.
A hidden view stays listed while the owner chooses a tab.

## 2220. A reordered page could send an agent click to a different button

On 2026-12-13, the browser tool changed from positions to single-use references.
Each reference belongs to one grant and one control from the most recent read.
A replaced or reordered control requires another read.

## 2221. Opening chat in a narrow window closed the shared page

On 2026-12-13, the project and repository views began keeping the browser mounted alongside the conversation.
Smaller panes stack the page and conversation vertically.

## 2222. The browser tool read text behind a loading screen

On 2026-12-13, the browser tool began checking rendered words and controls against the viewport, clipping and overlapping layers.
Where the layer order is ambiguous, the tool may omit visible content.

## 2223. A redirect could leave the approved site and return between checks

On 2026-12-13, the desktop began observing the embedded page's redirects and the selected Chrome tab's navigation.
Changing the top-level origin ends the grant.
Returning to the original page needs new approval.

Issues 2218 through 2223 concern the desktop in both local and multi-node deployments.

## 2224. Some Models browser checks contradict the approved matrix

Found on 2026-12-13 by reading the frozen Models walks and the approved build contract. State: closed by the test-owner corrections in commit `456d459f` on 2026-12-13.
The narrow matrix check expects all four column headers on a phone, although the design exposes one complexity column below 760 pixels.
The repository walk expects an “On machine” selector with only one online machine, although the design reserves it for multiple machines.
Another check requires the “Kept as they are” heading itself to contain “Project lead”, although the design puts the preserved work in a list below that heading.
The model-menu walk keeps a locator with the old model name after changing the model.
The older guided-first-run and folder-picker walks expect the heading “Models for your work”.
The owner retained that heading for the guided first run on 2026-12-13.
Commit `35942835` restores it while Settings keeps the heading “Models”.
Other walks attempt to use page controls while the approved modal sheet or comparison dialog covers them.
What must hold: The walks must follow the approved control names and modal interactions without adding extra controls to the page.
Where: `src/frontend/e2e/model-defaults.spec.ts`, `src/frontend/e2e/guided-first-run.spec.ts`, `src/frontend/e2e/real-server/folder-picker.spec.ts`, and `design/builds/models-page-handoff.md`.
The design and its controls are the same in all deployment modes.
It does not block the move.

## 2225. Some Models walks assume choices or settings absent from their fixture

Found on 2026-12-13 by comparing the first Models browser run with its accessibility snapshots. State: closed by the test-owner corrections in commit `5c101e8a` on 2026-12-13.
The saved-preview walk expects a skipped choice when its sample preview has no rejected choice.
The changed-work walk expects a Builders row when its sample has no changed cells.
Three phone walks select a Low cell while the matrix shows Medium complexity.
What must hold: Each walk must establish the saved state that it asserts and select the intended complexity before selecting a cell.
The website must continue to display only the server's eligibility decisions and the rows that match the selected filter.
Where: `src/frontend/e2e/model-defaults.spec.ts`, `src/mock-server/src/models.ts`, and the first Models browser run's accessibility snapshots.
The filtering and preview rules are the same in all deployment modes.
It does not block the move.

## 2226. The first Models matrix pass hid lead rows and obscured editor controls

Found on 2026-12-13 by the first Models browser run. State: closed after the coordinator verified the second builder pass on 2026-12-13.
The matrix confused the base lead work area's None value with its group slot's Any value.
The scope selects used labels that included their option text, and exact scope and empty-state text shared elements with other content.
The choice actions occupied the same space as the model button.
The preview also needed to keep a rejected scope's reasons beside that scope's configured order.
What must hold: The matrix must expose all three base lead roles, its exact scope controls and its empty state.
Every order control must remain reachable, and preview statuses must come from the matching server order.
Where: `src/frontend/src/screens/model-defaults.tsx`, `src/frontend/src/screens/models/`, and `src/frontend/src/css/models.css`.
The corrections apply in all deployment modes.
It does not block the move.

## 2227. The Models matrix and menus did not match the approved compact layout

Found on 2026-12-13 in the coordinator's desktop and phone pictures. State: closed after the coordinator accepted the eight visual corrections on 2026-12-13.
The settings section limited the matrix width, and narrow cells reduced model names to a letter.
The model menu supplied numeric positions without the pixel units required by Preact 11.
The Guide placed evidence disclosures inside every cell.
The corrected Guide uses cell descriptions for individual evidence and one panel disclosure for the list evidence note.
Scope controls and matrix options occupied extra bands above the table.
Order cards repeated the Guide's provisional rating.
The status for several selected cells inspected only the first cell.
The phone save bar and cells wrapped, and its sheet put the context below the heading.
What must hold: Model families must remain readable, menus must stay beside their trigger, and Guide rows must use the matrix row height.
The status must describe the whole selection, and phone controls must stay reachable without widening the page.
Where: `src/frontend/src/screens/models/`, `src/frontend/src/screens/model-defaults.tsx`, `src/frontend/src/css/models.css`, and the shared Dialog in `src/frontend/src/ui.tsx`.
The corrections apply in all deployment modes.
It does not block the move.

## 2228. A Models availability transition hid cells, and the phone machine selector clipped text

Found on 2026-12-13 in the coordinator's fifth browser run and phone picture. State: the phone correction is accepted, and the availability correction awaits browser verification on 2026-12-14.
Two desktop walks could no longer find a Builder cell after every harness signed out.
The snapshots show empty table cells despite their saved configured orders.
The fourth builder pass changed the button's child structure, but the next browser run still failed both availability walks.
The coordinator's captured document markup contains the configured Low button with its complete Cannot run accessible name and its selected state.
The same button is absent from the accessibility snapshot.
The coordinator's browser measurements found that the button had no layout box inside its per-cell size container.
Its cell frame was 119.5 pixels wide and zero pixels high.
No ancestor had a hiding attribute or style.
The correction removes every per-cell size container and measures density once at the matrix scroller.
The table retains fixed layout and a 200-pixel label column.
The isolated matrix retains the selected configured button through sign-out in a browser-free Document Object Model probe.
That probe also checks that unsaved rings appear only while edits exist.
It does not evaluate browser layout or accessibility visibility.
The phone scope controls and their fields now use the full row width below 760 pixels.
What must hold: The server's unavailable and fallback states must remain readable on existing cell buttons after an availability update.
The machine selector must display its current option without clipping its text.
Where: `src/frontend/src/screens/models/matrix.tsx` and `src/frontend/src/css/models.css`.
The corrections apply in all deployment modes.
It does not block the move.

## 2229. Embedded Models kept the desktop layout and showed ambiguous saved-state styling

Found on 2026-12-14 in the coordinator's repository Models picture. State: corrected, awaiting browser verification.
The Models area was about 680 pixels wide beside the repository agent pane.
Its panel and matrix still followed the 1440-pixel window's desktop layout.
The correction observes the Models root width for project and repository layouts.
Below 1024 pixels of available width, selection opens the sheet.
Below 760 pixels of available width, the matrix shows one complexity column.
Service Settings and the guided first run retain their existing window breakpoints.
The sixth builder pass derives the layout from fixed width thresholds instead of reading a stylesheet variable back from the rendered layout.
The compact Cannot run badge appeared as a red ring beside cells without draft edits.
It now uses a filled status dot with a title, while the unsaved mark keeps its ring.
The primary button's hover styling could make a disabled Save look active after saving.
The correction keeps disabled save actions visually disabled during hover.
The existing disabled condition and draft logic are unchanged.
What must hold: The panel must fit the Models area, and saved-state styling must distinguish an unavailable order from a draft edit.
Where: `src/frontend/src/screens/model-defaults.tsx`, `src/frontend/src/screens/models/layout.ts`, and `src/frontend/src/css/models.css`.
The original helper conflict is closed by the test-owner correction in commit `0d189bdd` on 2026-12-14.
The panel, selection, and save helpers now follow the actual sheet and complexity control.
Issue 2230 records the remaining direct Low-cell click and modal-navigation assumptions.
The correction applies in all deployment modes.
It does not block the move.

## 2230. Models width changes lost column visibility and abbreviated spanning Guide names

Found on 2026-12-14 in the ninth Models browser run. State: corrected in the sixth builder pass, awaiting browser verification.
The run passed 47 checks, failed 11 checks, and skipped 16 checks.
The layout hook read its mode from a stylesheet variable while observing the rendered area's size.
The correction uses fixed thresholds from the root width in embedded Models areas.
Service Settings and the guided first run continue to use the window width.
Height changes cannot change the chosen mode.
Complexity switches retain the table, column, header, cell, and button nodes while updating their contents.
The header remains a native table header with column scope.
The Guide shared abbreviation thresholds with cells that also hold harness and fallback text.
Guide cells now retain the model version until their choice column is narrower than 120 pixels.
Spanning cells always retain the complete model name.
The frozen repository walk at line 438 still clicks Low directly after navigation.
Its failure snapshot shows the single-column matrix with Medium selected.
That direct click needs the existing selection helper to choose Low first.
The leaving-draft walk at line 376 tries to click Home while the full-screen sheet is open.
The hand-off requires a modal sheet through the shared Dialog.
Done, Close, and Escape dismiss that sheet without discarding the draft.
The walk must dismiss it before checking the navigation guard.
What must hold: Layout decisions must stay stable when content changes, and a column switch must keep one complexity header and its matching cells.
Where: `src/frontend/src/screens/models/layout.ts`, `src/frontend/src/screens/models/matrix.tsx`, `src/frontend/src/css/models.css`, and the two frozen walk steps.
Typecheck, all seven frozen helper tests, and three browser-free probes pass.
Those probes do not prove browser layout or accessibility visibility.
The correction applies in all deployment modes.
It does not block the move.

## 2231. The model menu kept another account’s choices

On 2026-12-14, Studio began matching the selected sign-in to its own verified model and effort report.
A missing report leaves those choices unavailable.
This applies to fresh conversations on a local or a connected client.

## 2232. A harness found through search could land below the phone screen

The selected heading stays in view while machine reports load.
The first manual interaction ends this adjustment.

## 2233. A late save reply reset the number of agents that needed a restart

The live feed supplies the count of affected agents.
A save receipt now preserves that count until the next update.

## 2234. A shared login could sign a machine back in after the owner had signed it out

Refreshing an account on another machine preserves each explicit sign-out.
A failed account check keeps its own retry deadline while the other accounts and clients continue.

## 2235. A fresh session could receive an answer to an earlier conversation

Studio records an undelivered answer in the thread when a fresh session replaces the interrupted one.
A return to the same session still permits delivery.
On PostgreSQL, promotion checks for a competing recovery after locking the conversation.

## 2236. A skill attachment could prevent the next agent from starting

The server and the client reserve the name SKILL.md for the skill document.
The client validates the incoming tree before removing its previous files.

## 2237. A large merge could leave the checkout report running indefinitely

The client stops shrinking a report once no further change fits.
An oversized report produces a refusal when its required metadata alone exceeds the limit.
Unstaging a rename also unstages the original path.

## 2238. A repository action or architecture view could use a different checkout

Actions and architecture reads follow the repository project’s attachment when it exists.
The selection matters when the same repository has folders on several clients.
The action reader also recognizes inline and unindented branch filters.

## 2239. Retrying a workflow deletion could remove a newly restored workflow

A retry of a completed deletion returns the saved result.
A new deletion requires a new request.

## 2240. Editing time budgets could change the score of a test already running

Each dispatched part keeps its default budget and item exceptions.
The score uses those values for every result page.

## 2241. Stopping a preview could leave its process running

The server waits for the stop report before treating the preview as stopped.
A client refuses a new start while it is still stopping the old process.
The next start uses a fresh request after a stop.

## 2242. Design and browser controls could lose track of an action

The design view permits another request after the first one returns.
Mockup approval confirms the approval without assuming a phase change.
Closing a background browser tab preserves the active address draft.

## 2243. Debug capture lacked the native session values needed for screening

The desktop registers private login values before forwarding log records.
It registers them again when the user changes collectors.
The desktop checks and reads each private file through the same open handle.

## 2244. An inherited output pipe could keep the desktop running after Quit

The desktop bounds its wait for the direct child and releases inherited pipes.
A forced shutdown still reports an unconfirmed stop.

## 2245. A restrictive build environment produced an invalid Debian package

The Linux builder sets predictable permissions inside the private staging directory.
It restores the original creation mask after the build.

## 2246. The browser checks and workflow checks used obsolete sample data

On 2026-12-14, the tests began using account-specific fixtures, current navigation and the same shipped workflow as the sample application.
The browser checks cover both desktop and phone widths.
The local and dedicated servers share the workflow definition.

## 2247. Signing out could leave an earlier sign-in attempt active

Both server modes cancel pending work for the selected machine and reject late results.
Replacing a credential also clears the old model description.
Other machines keep their synchronized sessions when one machine signs out.

## 2248. The desktop used different privacy checks for its password and invitation files

The desktop checks the open file before reading either value.
On Windows, the bundled client checks the owner and access rules for the same handle.
The desktop registers the website password for log filtering before use.

## 2249. Automatic recovery could lose a queued message from the owner

When the original session and its authority are unchanged, the server preserves direct messages from the owner.
A deliberate change of mode still interrupts the original work.

## 2250. A running preview could appear to use a new configuration

The server permits renaming an active preview.
It requires a confirmed stop before changing the command, port or machine.

## 2251. A test runner could inherit time from a previous outage

A reconnect clears the outage timer.
A later disconnect starts a new wait before reassignment.

## 2252. A long list of merge conflicts could exceed the client message limit

The client reports the conflict and includes as many complete paths as fit, in order.

## 2253. A chat could default to an account without a matching description

Global chat checks the account and machine together before suggesting a sign-in.
The project dialog honors a usable saved selection and then a preferred account.

## 2254. A retried workflow deletion could forget the wrong revision

The server records the checkout and revision for a deletion and checks them again on retry.
The server removes the saved override only after the file operation succeeds.

## 2255. Paired tests used outdated project setup and host probes

The fixtures provide approved model and account descriptions for governed projects.
Transport tests use a deterministic client fixture for unrelated host checks.
Tests of the sandbox itself retain their real isolation checks.

## 2256. New project failed when the account list was empty

On 2026-12-14, browser checks caught the failure at phone and desktop widths.
The dialog now keeps the goal while repositories, machines and accounts arrive.

## 2257. An existing chat could offer another account’s model list

The header and account controls use the machine and sign-in for the current agent.
An account switch that needs a different model waits for the owner to choose it.
An existing global chat shows its assigned account as read-only.

## 2258. A refused lead model looked like an unavailable database

The server reports an unavailable choice when the initial model fails policy checks.
A worker that exhausts the eligible choices can now report an account limit.
The worker start carries the selected account.

## 2259. A renewed local session could launch with an obsolete revision

The server resolves the current session revision for a credential held on one machine.
Shared documents and shared tokens keep their own revision rules.

## 2260. A board claim or review could leave a worker with no valid assignment

The server reuses the assignment it resolved during an automatic claim.
When a reviewer requests changes, the server checks the assignment before returning work.
A reply for a disconnected worker waits for validation at delivery.

## 2261. A client restart could cut off a message or drop an attachment

Keeper adoption moves the unfinished transcript to the new client run for that start.
A waiting attachment stays with its original message for delivery in a separate prompt.
A confirmed transfer records undelivered answers on the original thread.

## 2262. A transfer could record the same successful session twice

For a confirmed transfer, the report follows the original session through its restore records.
A fresh conversation on the same account remains independent.

## 2263. A popup could navigate away from Studio

The main desktop window and its popups check top-level navigation and redirects.
External web links open in the system browser.
The browser pane retains its own navigation controls.

## 2264. A failed history scan could look like a complete list of commits

The client now reports oversized records and other scan errors.
It does not present a partial history as the last page.

## 2265. A busy test runner could retain a previous outage

A runner that reconnects while busy ends the previous outage for unassigned jobs.
The upgrade preserves known budget exceptions for outstanding work.
A change made before the upgrade cannot be reconstructed from a missing snapshot.

## 2266. A late cancellation could misreport an already saved sign-in

Cancel leaves the final result to the machine after the server stores the credential.
Signing out remains a separate action.

## 2267. A workflow retry could follow a repository to the wrong checkout

The server binds a saved override to the checkout and checks that binding during deletion.
A retry can finish cleaning up saved versions after the main file is gone.
The server refuses an ambiguous write to an older record.

## 2268. A recovering preview could report a stop before cleanup

The client orders cleanup and stop reports before a replacement preview starts.
The client preserves a replacement record when the earlier command finishes late.

## 2269. An unattended crash could discard the owner’s last answer

The server retains eligible input until it knows whether the same session can restart.
A failed recovery, an expired retry or removal of the machine settles the pending delivery.

## 2270. A second machine failure could leave a transferred chat without a checkpoint

The server encrypts the last confirmed snapshot for the new writer when the transfer completes.
The original writer remains retired.
The next backup replaces this copy.

## 2271. The workflow problems panel could miss an immediate Escape key

The panel takes focus as soon as it is mounted, before the next paint.
The browser check verifies that Escape closes the panel before opening it again.

## 2272. The Models table credited the wrong source for an inherited lead

A project can inherit a repository’s choice for a particular lead.
The row now names the repository when its choice overrides the general setting for leads.
The browser checks compare the displayed source with the server’s actual choice.

## 2273. The chat button covered Save on a phone

The Models footer reserves room for the floating Studio chat button when it is present.
The actions can wrap when the panel is narrow.
The phone check saves a project choice with a real click.

## 2274. A temporary Claude account check could discard a renewed sign-in

Claude can replace its credential file during a check.
The client used to remove the temporary folder before saving the change.
The client now gives an expired subscription a chance to renew before launch.
A bound start checks the account identity before saving the new file.
The server rejects a write against an older account revision.
The same rules apply to a local client and a connected client.

## 2275. A failed start and the Harnesses page could disagree about a sign-in

An unreadable identity and a different identity used to produce the same explanation.
A failed check could refresh the preferred account instead of the account used for the start.
The server now checks the selected account on the affected machine.
The website distinguishes a missing chat profile, a failed check and a request to sign in.
Both chat layouts show the failure detail.

## 2276. A retry could lose the owner’s follow-up

The server combined the original goal and a new message in one transcript item.
A later retry could show the goal as a Studio message and drop the follow-up.
The transcript now keeps the owner’s message separate from the launch instructions.
A Resume without new text sends the last undelivered opening again.
Since 2026-12-24, this also holds after a new conversation, another account, a new sign-in secret, a stop before the start and an automatic restart.
A new draft replaces it.

## 2277. Concurrent usage checks could mix accounts

The client grouped simultaneous usage requests by harness and machine.
Two sign-ins for the same harness could share one reading.
The grouping now includes the sign-in and the credential revision.

## 2278. A laptop could keep an outdated sign-in after sleep

The regular server sweep can skip an account whose last check succeeded.
A desktop running its own server and client now checks saved accounts in the background on startup, wake and network recovery.
A disabled account, an explicit sign-out or a pending sign-in stays untouched.
One failed launch of a check cannot cancel the other checks.
GitHub checks use the saved connections.
A dedicated server and a desktop connected to another server keep their existing behavior.

## 2279. A local checkout could go unchecked until the first Git action

The single-computer desktop now asks for Git status in each attached local folder.
It checks one folder at a time and can run while offline.
The desktop records counts in the debug log.
The check does not contact a Git remote or change the working tree.

## 2280. Resume fills the first message with a different text

A fresh repository session could receive both the original setup request and a new owner message.
On 2026-12-14, the server began sending the owner message alone in that case.
A retry after a failed start keeps the undelivered message for the same account.
A real project lead keeps the project goal and the current phase instructions.

## 2281. The desktop app does not say which program holds its port

Found on 2026-12-13 on the owner's laptop.
The app reports that the local website port is busy and asks to stop the other installation, in `src/desktop/native.mjs`.
It names neither the port nor the program that holds it, and an earlier copy of the app in the tray is easy to miss.
The message should name the port and the holder.
State: open.

## 2282. The page reported no answer from the server while the local server was running

Reported by the owner on 2026-12-13 in the desktop app, which was started from its disk image and not from the Applications folder.
The page showed that the server did not answer.
Both the local server and the website answered on their ports right afterwards.
Shortly after, the agent's turn errored because the checkout's required version of Node was missing on the machine.
The call that got no answer is not known, and neither is whether the two events are one.
State: open, not investigated.

## 2283. The client could miss a pnpm installation from Homebrew

Reported by the owner on 2026-12-13 on a laptop that runs the desktop app.
The checkout pins pnpm in `package.json`, and the owner had installed pnpm with Homebrew.
The client answered that no working installation was found.
The desktop app started from Finder had a short search path.
On 2026-12-14, the client added the Homebrew folders to the pnpm search in `src/client/internal/devenv/installed.go`.
The client now reports the places it searched.
The original laptop still needs a check from Finder.

## 2284. A new chat of a repository stays on "Starting" for a long time

Reported by the owner on 2026-12-13 in the desktop app on a laptop.
A new chat of a repository showed "Starting" long enough to look stuck, and then answered.
The time was not measured, and the step that takes it is not known.
The candidates are the check of the checkout's tools before each start, the start of the harness in its isolation, and the page learning late that the start finished.
The screen shows no step while it waits.
State: open, to be measured.

## 2285. The paired check of read-only folders in the isolation times out on the base branch

Found on 2026-12-13 during the host checks of the tool installer.
`TestIsolationReadOnlyFolders` in `src/linktest` stops at `isolation_test.go:462` with a timeout while it waits for a usable description of the scripted harness.
It fails the same way on the base branch without the tool installer, so an earlier merge broke it.
No check that runs before a merge requires this paired test.
State: open, not investigated.

## 2286. The server ends a start after eight minutes while the client still installs tools

Found on 2026-12-13 by the builder of the tool installer, by reading.
The client gives each tool ten minutes to install before a start.
A sweep of the server marks a start as timed out once it is eight minutes old and queues a stop, which the client obeys.
A fresh machine that needs several large tools can therefore lose its first start.
Installing when a repository is added could reduce the number of affected starts.
The server also needs to know when a start is waiting for an installation.
State: open, for the second part of the toolsets work.

## 2287. A test machine without a required tool is never offered the job that would install it

Found on 2026-12-13 by the review of the tool installer, by reading.
The server chooses a test machine by the tool versions that the machine has reported, in `src/server/internal/testruns/legs.go`.
The client installs a missing tool only after a job has reached it.
A machine without Go is therefore never offered a suite that requires Go.
State: open, for the second part of the toolsets work.

## 2289. Setup submitted several clones to a client that takes one at a time

The client immediately refused a second clone while the first was running.
On 2026-12-14, the website began waiting for each checkout or failure before submitting the next clone.
The remaining repositories show as queued.
The same rule applies to both deployment modes.

## 2290. A stalled harness download delayed sign-in and other checks

A download with no progress could use the full five minutes before the package installer ran.
Other harnesses waited in the same queue.
A scan could also repeat a pending profile check.
On 2026-12-14, the client began limiting each network wait to 12 seconds.
An archive that keeps moving retains its overall time limit.
The client can check up to four different harnesses at once.
The server reuses a pending check for the same machine, harness and account.
Both deployment modes use these limits.

## 2291. A successful login looked like a failed chat profile

The website offered another check while the client was still preparing chat.
On 2026-12-14, the website began showing the preparation step for a verified account.
The account becomes ready for chat when the client reports its verified profile.
A failed profile check still offers a retry.
Both deployment modes use the same account status.

## 2292. Setup asked a signed-in user to connect to the same server again

A website with a fixed server address offered the server choice after authentication.
Choosing Connect discarded the connection and left only a retry button.
On 2026-12-14, setup began opening the agent step directly on a fixed server.
A website without a selected server still offers the initial choices.

## 2293. Setup opened GitHub without copying the device code

On a plain local network connection, a browser can omit the clipboard interface.
The GitHub button skipped the copy and showed a success message.
It could also open the browser before a pending copy finished.
On 2026-12-14, setup began using the shared clipboard fallback in both deployment modes.
Studio waits for the copy to succeed before opening GitHub.
If copying fails, Studio keeps the code visible and offers a separate link.

## 2294. Reloading setup lost the repository tab and mislabeled saved models

Reloading the GitHub tab returned the owner to the agent step.
The Models page treated the absence of new edits as a choice to keep the defaults.
On 2026-12-14, setup began remembering the step, the repository tab and the selected machine in the current browser history entry.
Both local and connected servers use this behavior.
The page does not store a device code or replay an import.
The final summary needs the original batch results, so reloading it opens the repository list.
Continuing with saved model choices no longer writes the settings again.

## 2295. The repository agent refused a verified model from the picker

Choosing Opus 5.5 with High effort sent the short model name from the adapter.
The server checked that name against its list of full identifiers before reading the selected account's models.
On 2026-12-14, the server began resolving short names through the approved adapter version on the selected machine and account.
The server still checks the requested effort and the launch policy.
The same checks apply to repository agents and project leads in local and connected installations.

## 2296. A new harness model appeared in the picker before Studio could launch it

The picker offered models that the server had never seen.
The server required a published team assignment for each choice.
On 2026-12-15, Studio began using the selected account's reported names and identifiers for manual chats through the Agent Client Protocol.
An unnamed model shows its identifier.
Models with the same name show their identifiers beside the name.
The server remembers the selected options separately from the model reported during a turn.
It checks the account and options again before dispatch and on resume.
Local and connected installations use the same rules.
A connected worker needs launch policy version 3 to receive a new manual model choice.
Automated assignments still require approved capabilities.

## 2297. The repository agent could not save the import summary

The main repository agent offered `set_read_up`.
The server looked for a separate conversation record that the main agent does not have.
On 2026-12-15, the server began accepting the working lead of the active repository itself on its assigned machine.
The server still requires an unpromoted repository chat to propose a promotion.
Work projects and workers cannot save the repository summary.
The same checks apply to local and connected installations.

## 2298. Drawing the architecture could interrupt repository setup

The Architecture tab sent a message into the agent's current turn.
On 2026-12-15, the server began checking the target again under the machine lock.
A request to draw the map during a turn now asks the owner to wait.
An idle repository agent or project lead still receives the build message.
The local and connected installations display an existing Floorplan page from the selected checkout.
Neither installation bundles the generator.

## 2299. The Architecture viewer required an external command to ask questions

On 2026-12-15, the owner reported that the embedded diagram asked for a specific harness.
Studio now reads the checkout through the client and draws Architecture directly.
The question opens a new conversation in the selected repository or project.
The original import conversation stays in place.

## 2300. Desktop discovery failed across website origins

On 2026-12-15, a browser check against a running server found that Chromium rejected discovery from the local desktop website.
Connect now checks for a Studio server and opens its website in an isolated window.
Personal retains its local session and credentials.
Sign out on the connected server and close that window to return to the desktop chooser.
The regular hosted website continues to use its configured server.

## 2301. A pending question could disappear behind a later agent reply

On 2026-12-15, a harness returned a report after asking its question.
The tool returns immediately, so the harness can still produce text.
The composer must keep unanswered questions visible independently of the transcript.

State: The development branch pins the controls and shows the choices explicitly.
The import service checks the selected answer before creating a project.

## 2302. Import approval could leave a phone showing only the lead conversation

On 2026-12-15, an approval opened the right project address but retained the previous conversation pane.
The requirements document was hidden.

State: The answering window opens the requirements pane.
The browser tests cover the project arriving before and after the answer on both screen sizes.

## 2303. A remote development preview can depend on a separate service

On 2026-12-15, the first relay supported reads from one verified development server.
A page that calls a separate service on another port or uses WebSockets can still fail.

State: Open for Connect.
A later relay would need a separate verified destination for each service and a lifetime bound to the shared tab.
Personal can open a reachable local application directly.

## 2304. Finishing a survey could hide the portable setup action

On 2026-12-15, the server marked a surveyed repository ready before it had a setup commit.
The settings page treated that state as proof of a saved file.

State: The development branch checks for a recorded commit separately.
A completed survey can still save a portable setup.
An open proposal must be answered first.
The desktop and phone tests cover the settings control after approval.
The local database test drives the save through the machine service after a survey with no deliverables.

## 2305. Connect could reopen Personal on the packaged desktop

On 2026-12-15, the packaged desktop shared the website build that fixes the server address to the current origin.
Retrying that address opened the local setup.
The browser tests had cleared the fixed address before building the website.

State: The Personal window can choose a server with the packaged website.
A failed attempt keeps the entered address.
Only the Personal button selects the bundled server from the chooser.
A connected window and an ordinary browser still use the server that served the website.
The regression test exercises both paths with a fixed address.

## 2306. The dedicated Architecture agent has no end-to-end test with a real harness

On 2026-12-15, the server's tests drove the agent's steps with a stand-in conversation.
The real-machine tests in `deploy/test/architecture` run the scan and the graph without the agent.
The scripted test agent of the client lists no tool server, so it cannot call the Architecture tools.

State: Open.
A real Claude or Codex account has not run an analysis or answered a question on the page.
The next step is a scripted agent that can call one tool server, or a supervised run with a test account.

## 2307. Cancelling an analysis while the agent plans ends its conversation

On 2026-12-15, a cancel stops the dedicated agent so that it spends no more tokens.
The conversation ends with it, and the next question starts a new conversation without the earlier context.

State: Open, accepted for now.
A later version could pause the turn and keep the conversation.

## 2308. The Architecture estimate of time and tokens is a heuristic

On 2026-12-15, the estimate derived the scan time from the file count and size, and the agent's tokens from the size of the scan.
A scan of this repository estimated 3 to 21 seconds and took about 6 seconds.
The token range has not been compared with a real agent run.

State: Open until issue 2306 gives real token counts.

## 2309. The Architecture scan is unverified on macOS and Windows

On 2026-12-15, the scan and the client's bounded source reads were tested on Linux only.
The client's sandbox for the agent's source reads differs on macOS and Windows.

State: Open.

## 2310. A fresh PostgreSQL installation could not create the Architecture tables

On 2026-12-15, the Architecture and chat migrations ran before the migration that creates repositories.
PostgreSQL rejected the foreign keys.

The store now installs Architecture and chats after Projects.
Projects still follows Machines and Agents so that the machine removal trigger and folder holds are preserved.
A job and four conversation tests passed on a disposable PostgreSQL database.

## 2311. The Architecture scan reads the working tree, not the Git index

On 2026-12-15, the scan read tracked files from the working tree, so that uncommitted edits show on the page.
A file with a Git clean filter is read before the filter runs, so the scan may see content that the repository never stores.

State: Open.
The scan never reads untracked, ignored or private files.

## 2312. A Codex renewal test fails on the development branch

On 2026-12-15, `TestCodexRenewalReachesTheServer` in `src/client/internal/runner` failed at `signin_codex_test.go`, line 227.
It fails the same way on the development branch without the Architecture work.

State: Open.
The Architecture work does not touch Codex sign-in.

## 2313. The client's runner tests do not compile for Windows

On 2026-12-15, `GOOS=windows go vet ./src/client/internal/runner/` failed in `guard_budget_test.go`, line 101, because `ownedGuardGroup` is not defined on Windows.
It fails the same way on the development branch without the Architecture work.

State: Open.

## 2314. Architecture could reuse a different account on refresh

On 2026-12-15, refreshing compared only the machine of the previous conversation.
A refresh now compares the harness, sign-in, model and effort as well.
The account picker and the server limit this dedicated conversation to Claude and Codex, which the global chat runtime supports.

## 2315. A stopped Architecture agent could block questions or redraw a finished graph

On 2026-12-15, a cancellation left the stopped chat available to the page.
An agent could submit a plan after the time limit and replace a finished graph.
The server now stops and detaches the conversation in the same transaction.
The next question can start a new conversation.

## 2316. An Architecture question could use the wrong graph

On 2026-12-15, a question about a retained graph used the latest scan and saved its answer there.
Each question now uses the selected graph for its references, lookups and answer.
Historical questions cannot read the live checkout or replace the current graph.
A graph that has lost its scan cannot silently fall back to a different version.

## 2317. A local repository import could lack a repository identifier

On 2026-12-15, the database comparison found that an earlier SQLite migration allowed a missing repository identifier.
The upgrade now requires the identifier in both databases.

## 2318. An Architecture refresh could redirect a question in progress

On 2026-12-15, the chat panel offered a second message field that omitted the selected graph.
A refresh could also change the tools of an agent that was answering a question.
The board now has one question field.
The server checks for an active turn before switching graphs or starting another agent analysis.
The page offers the account picker again when an agent stops or fails.

## 2319. A later question could increase the cost of a finished analysis

On 2026-12-15, both planning turns could end before the server saved the graph.
The next question then counted toward the same analysis.
The server now closes the cost record once the final planning turn has ended.

## 2320. A Claude account check could save a cleared profile

On 2026-12-16, a Claude session expired before a repository import.
The launch reported a storage failure when the account check cleared the sign-in.
A separate check in Harnesses could then replace the saved session with an empty profile.

In both deployment modes, a cleared sign-in now requests authentication.
A file read failure remains a separate, retryable error.
The server checks the Claude profile before accepting an upload from any client.
A rejected upload leaves the saved revision unchanged.

## 2321. Clients could compete to renew the same Claude sign-in

A lock on one machine could not protect a rotating credential on another machine.
In Personal and Connect, the server now assigns one temporary renewal to one client per sign-in.
Other clients receive only the current access credentials.
A client that has lost its assignment cannot overwrite a newer sign-in.
The server schedules a check before expiry, and running agents can receive the new credentials within the same login.
If a provider invalidates the old credential and the renewing process dies before saving its replacement, the owner may still need to sign in again.

## 2322. A retry could show the owner's import prompt as a Studio reply

A manual retry of a repository import that failed before starting replayed the original goal under Studio's name.
In both modes, the retry now keeps the owner as the sender.
An automatic restart still belongs to Studio.

## 2323. A saved Claude setting could block the same model at startup

The secret filter could learn a model identifier from the registry account's settings or a short marker from its cache.
Both modes now isolate the Claude credential file from those unrelated files.
A refusal identifies the affected setting without displaying its value.

## 2324. An import task used the full requirement as its title

The import board copied the first 256 bytes of the requirement into the task name.
The survey had already supplied a title before the lead expanded the requirement.
In Personal and Connect, the board now matches the proposed title by statement number.
A later addition uses the short title rules for projects.
Changing the requirement keeps a renamed task and updates its full goal.

## 2325. An import lead cannot register a repository design file

The repository lead and repository chats can register a committed design file with `record_design`.
In both modes, an import team lead can see the mockup tools without seeing that tool.
The design record supports the file, flows, components and values.
It lacks separate references to the design contract, token stylesheet and brief folders.
A blocked first deliverable holds up every later import deliverable.

On 2026-12-16, the import project lead and the leads of its deliverables gained access in Personal and Connect.
Each registration checks the design file and its supporting paths against the commit in the repository checkout.
The Design tab lists those paths with the file.

## 2326. A project lead could miss an entire turn of work

On 2026-12-16, a project lead saw an empty last answer while a team lead was still working on its first turn.
In Personal and Connect, `read_worker` now reports the latest visible message in the active turn separately from the last finished answer.
The lead can check when output arrived and what kind of tool is active.
It can also see blockers and the age of the turn.
The client can report counts for an individual branch without sharing its files or commands.
An unavailable or shared checkout supplies no counts.
A zero count means the client actually observed zero.

## 2327. A recorded preview could disappear when a team stopped

On 2026-12-16, a team recorded its mockups and stopped.
Studio removed its temporary folder but still looked there for the pages.
In Personal and Connect, Studio checks and reads committed previews through the project's attached folder on the recording machine.
This applies to existing revisions too.
The commit must remain available locally.
A preview does not require publishing a branch to GitHub.
The original editor write target stays unchanged.

## 2328. A pending decision could be above the visible draft

On 2026-12-16, the remaining decision count became a button in Personal and Connect.
It scrolls the draft to the first unanswered proposal and focuses its first control without choosing an answer.
A border and a tinted background distinguish the proposals from the requirements.

## 2329. The empty channel label sat against the left edge

On 2026-12-16, the message board in Personal and Connect began centering the empty channel icon and label together between the filters and the composer.

## 2330. The import lead could accept its own incomplete work

On 2026-12-16, a lead reported missing screens and failed previews in a completed assignment.
In Personal and Connect, each new import requires an independent review of each submission.
Failed checks return to the team.
The delivery check reads the committed setup and compares recorded assets with the import branch.
Studio completes the import locally without another question.
The owner can later authorize a GitHub pull request.
The merge needs separate approval.

## 2331. Supporting design sources pushed the canvas below the window

On 2026-12-16, a collapsed list took the flexible row of the Design file grid.
In Personal and Connect, the list now takes its content height and the canvas fills the remaining space.

## 2332. The import lead asked for approval to write the required settings file

On 16 December 2026 the lead treated routine setup as additional scope.
The draft also included test suite paths unsupported by the settings format and required a merge before local completion.
In Personal and Connect, the survey and the draft now return a misplaced setup task to the agent for correction.
After the approved work passes verification, Studio commits the settings on the clean import branch and reads them back.
Test suites stay in their existing file.
Publication remains a separate decision.

## 2333. Isolated agents missed the owner's context preferences

On 2026-12-16, the owner requested a shared compaction threshold with model, repository and project overrides.
The separate agent homes did not inherit the terminal's settings.
In Personal and Connect, Studio now resolves the threshold when preparing the agent files.
A later edit takes effect at the next agent start.
The chat shows the launch target separately from the window reported by the harness.

## 2334. A single passing check could hide unfinished work

On 16 December 2026, the import reviewer could choose how many checks to report.
A verdict for one check could therefore pass a larger assignment.
Studio now derives the checks from the agreed statements and task conditions.
In Personal and Connect, an incomplete verdict leaves the work under review.
A failed check returns the work to the team for repair.
A later change to an explicitly checked design or mockup record requires another review before local delivery.

## 2335. An agent row displayed the entire assignment

On 16 December 2026, a team lead with no child task showed its opening instructions in the Task column.
One row could occupy the whole window.
In Personal and Connect, the row now links to the current task or sprint by its short title.
The conversation keeps the full instructions.

## 2336. A verdict could cover a different version of the work

On 16 December 2026, a review of a sprint could accept evidence after the sprint changed.
A second review of the same task could also outlive the submission it covered.
In Personal and Connect, Studio now compares the sprint at the time of the verdict with the version at the start of the round.
A scheduled task review waits for the author to submit the work.
Studio uses that review for the submission and refuses a duplicate.

## 2337. Import test evidence can come from an earlier checkout

On 16 December 2026, a review of the import checks found a remaining gap in Personal and Connect.
The server checks that the named suites ran on one tree with the current test settings.
It cannot establish from those records alone that the tree matches the final integrated checkout.
The client should report the final tree so Studio can compare it with the tested tree and repeat affected checks after changes.
The open check belongs in the import handoff and in `verifyRun` in `src/server/internal/board/acceptance.go`.

## 2338. The import lead can mistake a chat answer for an approved test definition

On 17 December 2026, an import in Connect mode ran three times with a preset.
The repository had a valid pending proposal for its test file and no approved definition.
The preset omitted one suite and ran browser tests from another folder.
The run notice said that Studio had used an approved definition.
The lead took the answer to a question as proof of approval and started another run.
A team lead reported the mismatch in a post that needed a reply.
The import stayed idle with no open owner question.

On 17 December 2026, Personal and Connect began checking the submitted file before starting an import test run.
An import can use a preset when the repository has never submitted test settings.
A run with a different definition cannot verify an import.
The run notice identifies the source of the commands when Studio has recorded it.

The import chat shows the exact proposal and uses the same decision as the Tests page.
A chat answer alone cannot authorize a proposed command.
Studio records the waiting project and the proposal together.
The decision survives a restart.
Studio checks the approved file and notifies the lead once to resume the work or report the blocker.

## 2339. The preset integration tests fail during runner preparation

On 17 December 2026, the Go, Node with Playwright and Python cases in `TestTestingClientPresets` failed on the unchanged development branch.
The Python runner reported that it could not find a working job sandbox.
A test with a simulated agent adapter kept the system sandbox and exposed a missing command journal for Go.
Check how the fixture supplies its test tools and records invocations inside the sandbox.
The production sandbox must remain in place.

State: Fixed on 17 December 2026 in the preset integration fixture.
The fixture exposes tools read-only and records calls through a local socket.
The Go, Playwright and Python cases passed with the sandbox enabled.

## 2340. The import can turn test discovery into a mandatory test run

A repository survey proposed running all the configured suites.
A missing runner could then hold up unrelated design work.
State: Fixed on 17 December 2026 in the survey, import requirements and test service.
New imports register committed test settings for review in Tests.
A repository health check is optional.
An existing explicit test assignment keeps its original scope.

## 2341. The runner can fail before it lists a single test

Docker with the systemd driver rejected the client memory group as a parent.
The list failure arrived before its explanation, so the server discarded the explanation.
A second client under the same login could also lower the first client's memory limit.
State: Fixed on 17 December 2026 in the client runner and the test result service.
Each client has its own group.
The runner reserves and verifies a separate share of the limit for PostgreSQL with this driver.
The server keeps the screened explanation and includes it in the run report.

## 2342. The runner stops a whole test command after one minute

The runner treated the whole web suite as an individual test.
On a large machine it also started many browser pools at once.
State: Fixed on 17 December 2026 in the default budgets and job scheduler.
Whole commands get a default budget of thirty minutes and file commands get two minutes.
The existing stop rule allows three times that budget.
An explicit owner budget still wins.
The client runs at most two file commands in parallel and divides Go compilation slots between packages.

## 2343. A reviewer can only see the first failures of a large test run

The test report lists at most twenty failures and shortens long outputs.
An import reviewer could not check the remaining failures.
State: Fixed on 17 December 2026 in the test run service.
A completed report links to pages of the saved, screened output.
Each page checks that the caller belongs to the same repository.

## 2344. A background sign-in refresh can strand an idle team lead

Studio kept the worker alive when its harness renewed the session.
The next message required the old credential revision.
The refusal told the project lead to replace the worker.
A manual resume could also discard the saved conversation.
State: Fixed on 17 December 2026 in message delivery, resume and the lead instructions.
Studio checks the renewed session on the same machine and keeps the original assignment.
A new login still requires a fresh check of who can use it.

## 2345. Import reviews could repeat without seeing an accepted change

The import lead proposed a change to the evidence for an existing requirement.
Studio created another assignment and kept reviewing the original one.
A repeated failure sent the same work back to the team without a limit.
Independent assignments waited for the first review.
State: Fixed on 17 December 2026 in the import workflow and the board.
An accepted amendment replaces the named requirement for its team and reviewer.
Studio pauses repeated findings and enforces the configured review limit per deliverable.
Independent teams can start together.
The survey discovers test settings and leaves test execution to the optional health check.

## 2346. Live chat updates pulled small upward scrolls back to the end

The transcript treated a reader up to sixty pixels above the bottom as still following the reply.
State: Fixed on 17 December 2026 in the shared thread view.
The reader can scroll away with a small gesture and return with Latest.

## 2347. An import review could finish without waking its lead

A temporary failure to verify the assignment consumed the board notice.
State: Fixed on 17 December 2026 in the agent notice queue.
The queue retries the notice after verification and still delivers the owner's answer while it waits.

## 2348. A survey mistook existing files for registered assets

On 2026-12-17, a survey proposed deleting a report while the design and screen records were empty.
The server now compares the checkout inventory with Studio records before it presents the import proposal.
An explicit choice to skip interface work takes precedence.
A survey that omits the proposal still offers the missing registrations for approval.
The draft retains the verification targets as the lead expands the requirements.

## 2349. Import reviewers could not read the saved design

On 2026-12-17, an import team and its lead both asked the owner to share the Design view.
Reviewers had no direct way to compare the saved revision with the committed drawing.
Studio now includes the relevant record summary in the review brief.
The read_design_record tool reads the design and mockup records in the caller's scope.
Its verify_design check validates the committed paths, tests rejection of a missing source and asks OpenPencil to list the drawing's pages without saving.
A page listing cannot establish the visual layout.
Only the import lead can send the owner questions through ask_owner or the message board.
The same rules apply on a personal installation and a shared server.

## 2350. The repository showed Idle while a team was working

On 2026-12-17, the Projects widget showed only the import lead's state.
The repository, project and team rows now report activity from their agents even when the rows are folded.
The Command center shows recent agents, their assignments and when they last produced output.
An offline machine or a lost connection stops the activity pulse.
A running turn does not establish how much work remains.
A browser test observed a team working under an idle lead and saw the pulse disappear when the team stopped working.

## 2351. Super chat lost clipboard images

On 2026-12-17, pasting a screenshot into the shell sent no image to the machine that ran the chat.
The page that holds the input can now send a clipboard image to the shell's machine.
Studio inserts the temporary path without pressing Enter.
A test transferred an image through the real client and verified that closing the shell removed it.
The second page attached to the same shell could not upload an image.

## 2352. The Design view showed unstyled captures without usable controls

On 2026-12-17, a saved screen referred to a shared stylesheet one folder above its page.
Resolving that address removed the frame key.
The capture had also stripped the scripts and replaced the canvases with empty elements.
The viewer now serves the shared styles inside supported design bundles and accepts input on full screens and component demos.
A browser check loaded the styles of two existing captures.
A separate check exercised controls on interactive pages in both window layouts.
New mockup assignments require links between the screens, component sources and demos.
Independent review checks real component reuse and the observed result of using each control under review.
Existing captures need rebuilding to regain their behavior.
These changes apply to personal installations and shared servers.

## 2353. Saved mockups opened blank and reviewers could not run them

On 2026-12-17, a bundled screen and its component demos opened without their shared scripts.
The frame accepted shared styles but refused the JavaScript modules.
The sandbox also gave those modules an opaque origin.
The frame now serves the bundle assets and shared fonts under its temporary key.
It allows local form handlers while its content policy blocks form submissions.
A read-only reviewer could not create a browser profile in the agent sandbox.
The server now runs saved previews in disposable Chromium sessions on an isolated network.

## 2354. Claude can report a subfolder when the next turn begins

On 2026-12-17, an import lead ran a preview check from a frontend subfolder.
The team resubmitted its work after that check.
The lead failed with `folder_changed` before it could start the next reviewer.
The checkout root still existed and its branch was clean.
The last recorded working directory of the session was the frontend subfolder.
The client does not keep the rejected start report, so the exact reason for that rejection is uncertain.

An offline replay used the same session and the same checkout on consecutive turns.
The second turn succeeded when the adapter reported the root.
It failed with the same reason when the adapter reported an existing subfolder.
The comparison in `src/client/internal/runner/acp.go` requires the same directory identity.
The start report handler in `src/client/internal/runner/acp_wire.go` also uses this error for a different session.
On 2026-12-19, two more failures followed commands in frontend subfolders.
The client now sets `CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR` for Claude Code through the Agent Client Protocol.
Claude returns to the original working directory after each command.
The client still checks the directory identity on every turn.
Interactive terminal sessions retain their own navigation.
This affects the client in both personal and shared installations.

## 2355. The Codex renewal test expects a stale revision

On 2026-12-17, the client test `TestCodexRenewalReachesTheServer` failed on the revision before and after the reviewer browser change.
The test starts from revision 5.
The simulated server returns the base revision plus one.
The test still expects revision 1.

## 2356. The import lead mistook a scouting flag for a missing reviewer model

On 2026-12-17, an import lead retried a review with three complexities after its client restarted.
Each attempt included the scouting flag `read_only_boundary`.
Studio returned a model availability error before it tried to select a model.
The server now accepts the redundant flag when it already enforces read-only reviewer permissions.
It still checks the reviewed subject, model policy, capabilities and permissions.
An incompatible boundary now returns an argument error.
The initial handoff and later reminders give the lead the same reviewer instructions.
The fix applies to both personal and shared servers.

## 2357. The import lead lost the next deliverable after a review passed

On 2026-12-17, two approved deliverables had the same short name.
The lead tried delivery while a dependent sprint was still queued.
The refusal gave no indication of which sprint remained.
Starting a reviewer for an earlier completed team opened a generic review that could not advance the import.

The server now identifies the next unfinished sprint in the review handoff and the delivery refusal.
It supplies the team start instruction when the dependencies are complete.
It refuses a redundant review of a completed import team.
An invalidated review can still reopen through the usual verification step.
This applies to personal and shared installations.

## 2358. The review browser captured a setup step before a mockup was ready

On 2026-12-17, the review browser returned the model selection step for the saved empty folder scan.
The mockup had several interactions left when the browser read the page.
The isolated browser now waits up to four seconds for a declared mockup state to finish.
It reports an incomplete snapshot and skips clicks if the state never becomes ready.
Ordinary pages keep the existing delay.
This applies wherever the isolated review browser is configured.

## 2359. Super chat could send a text drag to the running program

On 2026-12-17, Super chat had no explicit action to copy a selection.
A terminal program that tracked the mouse could receive the drag itself.
The left resize handle also covered the first text column.
The owner can now drag across an answer and choose Copy selection or use the keyboard.
An ordinary click still reaches the running program.
Control and C still interrupt the program when nothing is selected.
The clipboard stays on the device that displays Studio.
This works in personal mode and when connected to a shared server.

## 2360. Two restarts interrupted the recovery of reviewer sessions

On 2026-12-17, the local installer restarted a client while it was recovering sessions after a server update.
The reviewers kept their recorded verdicts, but their sessions showed an error.
On a shared server, the update now leaves a working managed client to the server.
Older local installations still use the installer.
Personal mode does not run this stack update.

## 2361. Choosing a team in the sidebar left the project lead in the chat

On 2026-12-17, choosing a team opened its details with the wrong conversation.
Choosing the project lead opened a full conversation and hid the current view.
The sidebar now uses the same conversation selection as the lead menu.
The team and its lead open the team conversation.
The project and its lead restore the project conversation.
The current project view keeps its filters.
On a phone, closing the conversation reveals that view again.
Personal and connected projects use the same controls.

## 2362. A sidebar test waited for an activity indicator to stop

On 2026-12-17, the large repository list test waited for every animation before taking a screenshot.
The activity indicator repeats while a team is working.
The desktop and phone checks now wait only for animations that finish.

## 2363. The Usage page showed token shares beside missing subscription limits

On 2026-12-17, the Usage page showed a token count for both Claude and Codex.
Codex had an old reading with no limits.
Claude reported a reset time without a percentage.
A status event could erase an earlier measurement of that same window.
The client now checks a named account after a successful turn, at most once every five minutes.
A recovered agent retains its account binding.
A sparse status update keeps the prior measurement only for the same unexpired window.
The owner can also request a fresh reading from the account row.
The page labels token share separately and refreshes the totals every thirty seconds.
Personal and connected machines read the limits through the signed-in harness.
A missing provider percentage stays unknown.

## 2364. A reconnect notice overwrote the Super chat prompt

On 2026-12-17, a gap in saved terminal output put a notice at the cursor of the running program.
The terminal also remembered too few bytes, so reconnecting could replay text.
Super chat now marks a gap with a history icon beside the session name.
The terminal resumes at the first byte still available.
The same behavior applies to a local terminal and a connected machine.

## 2365. Super chat stopped accepting input after a failed write

On 2026-12-17, the website counted a write before the server confirmed it.
A single missing write could leave all later keystrokes out of order.
The website now counts confirmed writes for both keys and image paths.
If delivery is uncertain, it reconnects to the same terminal and asks the owner to check the line.
It discards pending input because repeating a command could run it twice.
The same behavior applies on a local machine and on a connected machine.

## 2366. A long proposal buried the decision under its checklist

On 2026-12-17, the End result view joined a proposal and all its checks into one paragraph.
The owner had to scroll through the checks to find the decision.
A long proposal now shows its subject and both choices above the full wording.
The owner can expand the details to read each check separately and see the impact.
Opening the details leaves the choice and the saved wording unchanged.
The same view applies to a local project and a project on a connected server.

## 2367. Proposals hid the impact and gave no comparison

On 2026-12-17, a long replacement hid the reason for the decision inside its details.
The owner had to find the original statement and compare the two versions by hand.
The End result view now keeps the impact and the owner's work beside the decision.
It compares wording against the latest accepted version of the named statement.
The comparison groups added, removed and unchanged lines.
A rewritten line alone does not establish a change to the scope.
Goals and requirements preserve headings, lists and code.
The original import instructions remain available below the requested deliverables.
The same view applies on a local machine and on a connected server.

## 2368. The Data list in Design stopped at the bottom of the visible pane

On 2026-12-17, a project with 159 data fields showed only the first rows.
The project layout clipped the table while the list had no scroll area.
The list now scrolls below the Design tabs on both wide and narrow screens.
The same layout applies to the component, screen and change lists in all deployment modes.

## 2369. Super chat could not identify the current Studio page

On 2026-12-17, describing a problem on the current tab required the owner to repeat the navigation path.
New Super chat shells now offer a tool that reads the shared page and window size.
The input holder controls sharing in every deployment mode.
The client clears the page when sharing stops and rejects a stale snapshot after 45 seconds.

## 2370. A slow preview blocked updates from the same machine

On 2026-12-17, concurrent browser checks on saved mockups repeatedly delayed agent activity and caused the client to reconnect.
The server held the machine row while waiting for each browser inspection.
A batch of inspections could prevent the server from applying queued events for several minutes.

In all deployment modes, the server now checks the caller and selects the saved revision inside the transaction.
It starts the browser after that transaction commits.
The inspection uses the original request deadline and the selected checkout.
The reply still has the same size limit.
A database test holds a browser inspection open while another connection takes the machine lock.

## 2371. The link test missed the saved design reader

On 2026-12-17, the link admission test still expected 49 tools.
The existing `read_design_record` request at field 59 is the fiftieth tool.
The test now includes it in all deployment modes.

## 2372. An import team retried broken previews inside a single turn

On 2026-12-18, one team spent hours alternating between a preview call and a delay.
The review limit counts completed reviews.
It did not limit the calls within that turn.
A script that failed to load could leave an empty frame in a successful browser response.

In all deployment modes, Studio retries an unavailable committed preview asset once.
It never replays a click for that retry.
The browser reports failures to load a document, script or stylesheet separately from page text.
A failure leaves the page unverified.
The team should stop a batch and report the problem after confirming a second page also fails.
Three consecutive load failures pause further previews for that agent, turn and revision.
A fresh turn or a new saved revision can try again.
The pause is held in server memory and ends on restart.

## 2373. Agents and previews could read environment files in a checkout

On 2026-12-18, a Linux test reproduced the read in a writable checkout, a read-only checkout, a job and a preview.
A Personal file request could also copy an environment file under another name through a symbolic link.

In all deployment modes, the client protects existing environment files at launch, including nested and ignored files.
The client refuses ambiguous links and checks the filenames of new attachments.
Previews use the job sandbox and a private home.

State: Open for new paths on Linux.
A Linux mount masks an existing name only.
A new name introduced after the scan can be visible until the process restarts.
A file watcher alone would leave time for a read before the notification arrives.
The remaining work needs enforcement on each access or a separate filesystem view.
Git history and explicitly supplied variable values remain separate sources of secrets.

## 2374. A pending proposal left an import looking idle

On 2026-12-18, a review paused and the lead proposed a change to an agreed requirement.
The team stopped after an hour without work.
The proposal waited for the owner in Deliverables while the chat showed no question.

In both personal and connected installations, the website follows the project stages across the workspace.
The sidebar, bell and command centers count each pending proposal once.
The lead conversation shows a short description above the message box.
Details opens that proposal without selecting an answer.
Saving the decision clears the reminder.
An import lead must preserve the agreed checks when requesting a retry.
The proposal opens with what changes.
The comparison shows the previous and proposed wording in order.

## 2375. The repository agent form hid the selected harness

On 2026-12-18, the harness field displayed a generic default while the subscription field already showed accounts for one harness.
In both personal and connected installations, the repository agent and import forms show the resolved harness name.
Changing the harness updates the subscription choices for the selected machine.

## 2376. Import work was invisible and a retry looked like a new requirement

On 2026-12-18, a team lead ran a large interaction audit through private helpers.
The board had no worker tasks or handoffs for that work.
A failed review could require an amendment even when the agreed result stayed the same.

New imports keep an inventory and a division of work for each deliverable.
Studio checks worker results and the integrated screen identifiers before completion.
A paused review offers one more attempt under the existing requirements.
The same decision appears at home, in the lead conversation and in the deliverables.
Existing projects keep their saved workflow.

## 2377. A voice add-on could not save its provider key

On 2026-12-18, the Add-ons page reported a failed save before Studio contacted the provider.
The OpenBao policy omitted the names used for add-on keys.
The original voice tests used an in-memory store that accepted every name.

The policy now lets the server create each replacement under a fresh name.
It can read an individual value and permanently remove a retired one.
It cannot list keys or overwrite a stored value.
The local key store needs no change.

State: Fixed in the OpenBao server policy.
Tests cover both voice providers and the permissions on a disposable OpenBao installation.

## 2378. A voice call could fail before the microphone prompt in Connect mode

On 2026-12-18, a desktop connected over plain Hypertext Transfer Protocol (HTTP) on the local network could type but could not request the microphone.
The desktop needs a trusted secure website on another computer.
On the same computer, the loopback address also works.

The secure website had a second failure.
The proxy copied the WebSocket upgrade into the HTTP/2 access check, which rejected it.
The optional website relay also tried to send the upgrade over HTTP/2.

State: The website explains how to reconnect when the page cannot request audio.
The proxy checks access separately and passes the original upgrade to the voice service.
The tests cover the direct website, the relay and a denied access check.

## 2379. The website deployment test expected an outdated list of server settings

On 2026-12-18, the test rejected the settings for the add-on catalog and the review browser.
Both settings already belonged to the server configuration.

State: The test checks both defaults and still rejects unexpected settings.

## 2380. Voice reports the same error for a rejected key and a network failure

On 2026-12-18, a browser reached Studio and started a GPT Live call.
Studio retrieved a saved key and failed to open the provider connection.
The message asked the owner to check both the key and the network.

The connection library discards the response status when the provider refuses a WebSocket upgrade.
The server then uses the same message for every connection failure.
Both the desktop and the browser display that message before asking for the microphone.

The original WebSocket client added an Origin header to the server request.
OpenAI refused that request with status 403.
The same key opened a connection when the server omitted the header.

State: Fixed. The outgoing connection sends only the provider credential with the standard handshake.
The incoming browser connection still requires a valid origin and an authenticated session.
The server distinguishes refused credentials, access restrictions, usage limits, network failures and certificate failures.
The messages omit the key, headers and response body.

## 2398. Three Projects migration tests expect version 27

On 2026-12-18, three tests of `src/server/internal/projects` failed on PostgreSQL: `TestProjectMigration`, `TestMigrationDropsTheAttachmentMark` and `TestSprintFiveProjectSchema`.
Each test expects the Projects part to record schema version 27.
The part records version 28, because `migrations/0028_import_inventory.sql` exists.
The same tests fail on the base branch `dev` and on the import branch, which has migrations up to 0033.
The failure is in the tests, not in the migrations, and it is the same in every deployment mode.

State: open. Pull request 160 updates the three tests to share one expected version, 34, so this branch leaves them unchanged.

## 2399. Codex refused every Architecture tool, and allowed calls showed a refusal

On 2026-12-18, an Architecture analysis with Codex ended without boundaries.
The client approved Codex calls of the Studio tool server from a hand-kept list.
That list lacked all eight Architecture tools.
A global chat refuses a request that the client does not approve, so every Architecture call failed.
The note "permission refused" also followed allowed calls and requests that a cancellation answered.

State: fixed on the branch `feat/architecture-floorplan-parity`, waiting for review.
In both personal and connected installations, the client now approves a Codex call only for a tool of the session's own tool set.
That set is the list that the session's tool server offers, so a tool of another role is never approved.
`TestToolInventoryHasNoDrift` keeps the tool sets, their definitions and the Codex approval together.
The note is written only when the runner refused by itself.

## 2400. Four files of the website are used by nothing

On 2026-12-18, the new unused-file check of Architecture scanned this repository and found four files of the website that no other file imports.
The files are `src/frontend/src/live/files.tsx`, `src/frontend/src/live/mock-controls.tsx`, `src/frontend/src/live/service-settings.ts` and `src/frontend/src/workflow-contracts.ts`.
A search of the source found no static or dynamic import of any of them.
The workflow editor now asks the server to check a workflow, so `workflow-contracts.ts` and the script it exports look like leftovers.
In every deployment mode, the files only add to the size of the source, because the build does not include a file that nothing imports.

State: open. The files were left in place, because the Architecture work does not change the website outside its own screen.

## 2401. An open Architecture page misses a correction saved elsewhere

On 2026-12-18, a browser test of Architecture saved a correction through the server while the page was open.
The page kept the graph that it had already read, so the correction showed only after a reload.
The website keeps its reads of a graph until the page itself saves or removes a correction (`forgetGraphs` in `src/frontend/src/server/architecture.ts`).
A correction redraws the graph under the same identifier, and the watched state does not say that the corrections changed.
So a correction from a second tab or a second person reaches an open page only through a reload.
The same holds in every deployment mode, because the behaviour lies between the server and the website.

State: open. A fix would give the watched state a mark that changes with the corrections, and the website would forget its reads when the mark changes.

## 2402. A failed Architecture agent left a folder map that looked complete

On 2026-12-18, an agent that gave no accepted boundaries ended the analysis with a map of the folders.
The page showed that map like a finished analysis.
A later run without boundaries could replace a map that an agent had drawn.
A retry scanned the checkout again.

State: fixed on the branch `feat/architecture-floorplan-parity`, waiting for review.
A first analysis now saves the folder map marked "Folder map available · Analysis incomplete", with the specific reason.
The reason names refused plans and their first problems, an agent that could not start, or a turn that ended twice without boundaries.
When the repository already has a map that an agent drew, the job fails with the reason, and that map stays.
Either way the job keeps its scan, and Retry runs the agent again on that scan without a new scan.
A second click on Retry returns the running job.
The modes do not differ, because the server keeps the scan and the client runs the agent.

## 2403. One plan limited and thinned the descriptions of a large repository

On 2026-12-18, the agent had to hand in the boundaries and every description in one plan of at most 60 kibibytes (KiB) and 400 descriptions.
A large repository could not be described in one call, and a thin plan passed.

State: fixed on the branch `feat/architecture-floorplan-parity`, waiting for review.
The server now saves the graph as soon as the boundaries are accepted.
The agent then describes the mapped source files and routes with `architecture_describe`, at most 40 in one call.
Since 2026-12-26, only the important ones need a description (issue 2695).
The server refuses a name that repeats the file name, an identifier or a path, and a sentence that only restates the scan.
Each description is saved once for each item, with the content hash and the interface signature of its file.
A refresh keeps the descriptions of unchanged files and asks for a new look at a changed interface.
An interrupted job ends as "Map available · Descriptions incomplete", and Retry continues with the missing items only.
The message limit was not raised.

## 2404. The Architecture board did not pan at Fit

On 2026-12-18, an 80 by 60 pixel drag at the Fit zoom of 77 percent moved the board by 0 pixels.
The board scrolled its window, and at Fit the picture was no larger than the window.

State: fixed on the branch `feat/architecture-floorplan-parity`, waiting for review.
A camera now places and scales the picture, so a drag pans at every zoom, also from a card or an arrow.
`src/frontend/e2e/architecture-pan.spec.ts` measures the movement at three zooms on desktop and phone widths.

## 2405. A Codex sign-in renewal test fails on the base branch

On 2026-12-18, `TestCodexRenewalReachesTheServer` in `src/client/internal/runner` failed on the base commit of the branch `feat/architecture-floorplan-parity`.
It reports that the file revision holds revision 6 after the store.
The failure does not depend on that branch, because it fails the same way on the unchanged base.
In personal and connected installations alike, the test covers a renewal of the Codex sign-in that reaches the server.

## 2381. The Mac app could stop after the owner allowed the microphone

On 2026-12-18, the installed desktop showed a consent dialog but did not appear in the Mac microphone settings.
Studio checked focus as the dialog closed and did not explicitly request permission from macOS.
The website also reported an audio setup failure as a permission denial.

State: The desktop checks macOS consent after the owner approves the request in Studio.
It waits briefly for the same window to regain focus and checks the requesting page again.
The website distinguishes blocked access, a missing input and audio setup errors.
The installed Mac app still needs a native check.

## 2382. A question to a lead could disconnect GPT Live

On 2026-12-18, a synthetic voice call reproduced the disconnect.
GPT Live rejected a long report because one context update exceeded 500 tokens.
Studio also discarded a complete question when the handoff time matched the start of the last word.

State: Studio splits long reports into small context updates and requests speech on the final update.
It matches the handoff time against the last transcript interval.
The same question and report completed in a synthetic voice call.
The initial fix still required confirmation for a question.
Issue 2397 records the later hands-free decision.

## 2385. Architecture can mark a map complete with 99 of 100 files unassigned

On 2026-12-18, a disposable server test reproduced this on pull request 157 at `3032d49bf`.
Use the real graph fixture with 100 code files and an agent plan that claims and describes only one.
The server accepted the plan with a warning.
The saved graph reported 100 tracked files, one mapped file, 99 unassigned files and one of one required descriptions.
Its analysis was complete.

Check assignment coverage independently of description progress in every completion path.
Floorplan 0.11.0 requires fewer than ten percent unassigned files.
Test 1, 90 and 91 mapped files out of 100.
Keep the best available map visible while correcting an incomplete plan.
Bound retries and expose the remaining gaps.
The server owns this check in every deployment mode.

## 2386. Architecture can retry a stale scan or show later descriptions on an earlier map

On 2026-12-18, a source review of pull request 157 at `3032d49bf` found two risks in saved maps.
The retry path selects a scan by repository and folder and copies its revision into the next job.
Verify the current checkout fingerprint before reusing that scan.
The graph cache rebuilds older maps from the latest description for each item.
Keep the description that belongs to each saved revision.
Test a change between failure and retry, then clear the cache and reopen both revisions.

## 2387. Architecture can report two finished turns when the reminder failed

On 2026-12-18, a source review of pull request 157 at `3032d49bf` found that a failed reminder takes the same path as a second turn without boundaries.
Distinguish a failed send, a rejected plan and a completed turn without a plan.
Test each outcome on the saved scan and show the actual reason in the retry prompt.

## 2388. A failed setup read can look like a missing setup

On 2026-12-18, a source review at `ea06b7aba` found an ambiguity in the repository scan.
In `src/client/internal/checkout/studio_import.go`, `readSetup` returns without a result for both a missing file and a failed Git read.
The later file list comes from the index, which can differ from the selected commit.
The source inventory can also be incomplete even when the setup read succeeded.

Report whether the selected commit contains the setup independently of the source inventory.
Distinguish confirmed absence, a valid setup, an unsupported version, invalid contents and an interrupted read.
Test a missing file and an existing file with an unreadable Git object separately.
Only confirmed absence can lead to a fresh import invitation.

The first implementation on 2026-12-18 checks the committed tree separately from the source inventory.
A missing Git object interrupts setup.
The website offers a new survey only after a confirmed absence on a named branch.
An older client must be updated before it can confirm the setup.
The server rechecks the selected commit and the branch supplied by the website before applying a setup action.

## 2389. The repository activity test expected the old lead label

On 2026-12-18, the desktop and phone repository tests expected a single working lead.
The fixture has a working lead and a working builder.
The command center displays their combined count.
The browser test now checks that exact count.

## 2390. Starting an import required a second decision to create the project

On 2026-12-18, the repository invitation started a survey agent.
The owner then had to approve a second request to create the project.
In Personal and Connect, the updated client starts the import project from the first decision.
The project lead uses a separate worktree at the selected commit.
Skipping creates only the basic setup on the local import branch.
A later start must match the saved setup commit.

## 2391. The import acceptance test skipped the team workflow

On 2026-12-18, the scripted team tried to submit its inventory directly for review.
The browser waited for a review that Studio had refused to start.
The test now records the inventory, explains the single-file assignment, and records the integration result.
It checks each tool response before waiting for a reviewer.

## 2392. The Architecture agent could not use its own tools

On 2026-12-18, the scanner processed all 6,555 files it counted.
The Codex conversation recorded permission refusals for three overview calls and one plan submission.
The Codex approval list in `src/client/internal/runner/codex_tools.go` omits all eight Architecture tools.
The permission note alone is unreliable because the client can also emit it for an allowed call.
Studio saved a folder map after the reminder.
The map had no accepted plan.

Verify that the dedicated read-only agent can read its scan and submit a plan through its own tool server.
Keep unrelated tools unavailable.
Show an incomplete analysis when only a folder map exists.
Allow the agent to retry against the saved scan.

## 2393. The hand cursor can grab an Architecture board that cannot move

On 2026-12-18, a Chromium check reproduced this on a sample board.
At 77 percent zoom, the whole board fit and a drag moved it by zero pixels.
At 200 percent zoom, the same drag moved the board by 80 pixels horizontally and 60 pixels vertically.
The board uses the available scroll range for dragging.
The Design file viewer has separate controls for scrolling and zooming.

Allow free panning at Fit and after zooming.
Keep a click distinct from a drag that begins on a card.
Fit should return the content to the center.
Check the embedded OpenPencil editor separately from the Studio viewer.

## 2394. A direct import could not publish without a repository agent

On 2026-12-18, the delivery service looked for a repository agent to find the original checkout.
A direct import can start before any repository conversation exists.
In Personal and Connect, the import project now identifies the original folder and machine.
A full import can deliver to the GitHub repository shown when the owner starts it.
The client checks the base, the verified tip and the import history before publishing.
The server waits for the remote merge and leaves the owner's working folder alone.
A failed push returns the verified project to delivery without repeating the review.

## 2395. The server image excluded the import destination package

On 2026-12-18, the server image build stopped before the running installation was shut down.
The server and the managed client use the shared package that checks GitHub import destinations.
The build context excluded that package even though it was present during local tests.
The server image now includes that directory.
The image test checks the exact file list and the dependencies of each shipped binary.

## 2396. Switching screens ended a voice call

On 2026-12-18, Studio closed the microphone when the tab or its chat became hidden.
Removing the chat from the page also destroyed the call.
The signed-in page now owns the call and keeps the speaker, microphone and playback across navigation.
The owner can mute or end the call from another screen.
Closing the page or ending the signed-in session releases the microphone.

## 2397. Voice guessed the tool from phrases and treated a question as a work proposal

On 2026-12-18, a spoken request for an explanation produced a button to send work.
The voice could instead infer a reason from earlier messages without consulting the lead.
Both built-in providers now select named tools.
The active lead receives a standard question and supplies the answer for speech.
The owner chose immediate delivery for explicit spoken work instructions in a hands-free call.
A synthetic call verified the greeting, a status lookup and the explanation from a simulated lead.

## 2406. The import tables differ between SQLite and PostgreSQL

On 2026-12-18, `TestSQLiteSchemaParity` in `src/server/internal/store` failed on the base branch `dev` at commit 58465d183.
The test reports six columns of the import tables that differ between the two stores.
On PostgreSQL, `import_local_delivery.project_id`, `import_github_delivery.project_id`, `basic_import_delivery.repository_id` and `import_options.project_id` are required, and on SQLite they are not.
A personal installation uses SQLite, so it accepts an import row without these values that a connected installation with PostgreSQL refuses.
The two other columns, `import_options.test_preset` and `import_options.promoted`, are booleans in both migrations named `0035_import_options.sql`.
The test expects a boolean of PostgreSQL to be the type `INT` on SQLite, and the SQLite migration declares `BOOLEAN`, so the test reports a difference of type.

State: open. The fix belongs to the import work, and the bug was reported to its owner. The Architecture parity branch does not change these tables, so it leaves the test failing as it fails on `dev`.

## 2411. The arrows of the exported Architecture page are not routed around the cards

On 2026-12-19, the read-only controls of the board reached the page for any browser (issue 2410), and these differences of looks remain.
The page is a viewer of its own, so its arrows are curves between the sides of two cards.
An arrow that spans several columns can pass under the cards between them, where the board of the website routes it through lanes.
The arrows that leave one card started at one point until 2026-12-19, when they were spread along the side of the card (see below).
The filters of the page offer only the kinds of link and the statuses that the map holds, where the board offers all of them.
The page keeps technical detail in its address, where the board keeps it in the browser.
The page behaves the same in Personal and in Connect, because the server writes it from the saved graph.
What must hold: an arrow of the page does not cross a card, and the arrows that leave one card start apart.
Where: `src/server/internal/architecture/graph/offline/viewer.js`, and `src/frontend/src/screens/architecture/board/layout.ts` for the routing of the board.
It does not block the move.

State: open.

On 2026-12-19, the owner found a functional case: `arrowPath(a, c)` in `src/server/internal/architecture/graph/offline/viewer.js` gives a reciprocal pair, A to B and B to A, exactly the same cubic curve in opposite directions, also with the same bend inside one column.
The hit stroke on top can then hide the other arrow along its whole length, so that arrow cannot be chosen on the map, and only the list of connections reaches it.
What must hold: reciprocal arrows have their own lanes or end points, several departures from one card fan out, and an offline browser test chooses and right-clicks both directions and sees the right connection each time.

On 2026-12-19, the functional case was fixed.
`routeArrows` in `viewer.js` spreads the ends of the arrows on one side of a card along that side, in the order of the cards at their other ends, so the arrows that leave or reach one card fan out, for the drawn line and for the clickable stroke alike.
The two arrows of a reciprocal pair bend to the two sides of the line between their cards, and inside one column one of them bends further out than the other.
The browser test "reciprocal arrows of the exported page have their own lanes and the departures of a card fan out, offline" (`src/frontend/e2e/architecture-export-lanes.spec.ts`) checks it on desktop and phone, from the file without a network, and it fails with the former arrow paths.
The camera, the address and the list of connections are unchanged.
What stays open is cosmetic.
An arrow is still not routed around the cards between its ends, so it can pass under a card, while its part between the columns can still be chosen.
When more than four arrows meet on one side of a card, their clickable strokes can touch close to that card.
The other differences of the first paragraph stay as they are.

## 2415. The scan does not keep the service of a remote call, so most remote calls between repositories stay unlinked

On 2026-12-18, the parity work for several repositories linked a remote procedure call of one repository to its handler in another (`systemLinks` in `src/server/internal/architecture/system.go`).
A link needs the full name of the procedure on both sides, such as `/shop.v1.OrderService/PlaceOrder`.
The saved scan keeps that name for a call in two cases only.
In the first case, the call reached, by an exact match, a procedure that a copy of the contract in its own checkout declares and that no code of the checkout handles.
In the second case, the call is a web request sent by hand to the path of a procedure.
The client knows more when it scans: a Go call carries the type of its request, and a TypeScript client made with `createClient` carries its service.
The client uses these keys to join calls inside one checkout, and the saved record of the call (`ArchitectureScanRemoteCall` in `src/contracts/proto/lgtm/link/v1/architecture.proto`) drops them.
So a call through a generated client that another module provides keeps only its method name, such as `PlaceOrder` or `orders.placeOrder`, and the combined view leaves it unlinked, because a method name alone does not name its service.
The combined view also leaves messages, queues and topics between repositories unlinked.
The problem is the same in Personal and in Connect, because the server composes the view from saved scans in both.

State: open. A fix adds the full procedure, or the service, to the saved record of a remote call, which changes the frozen link contract and needs a new revision of `src/contracts/testdata/link-frozen.json`.

## 2425. A squash or a rebase merge hides which task changed a file

On 2026-12-18, the Recent work of the Architecture page started to group a changed file under the task whose recorded commit touched it.
The link holds only when that commit is in the history between the two scans.
A squash merge or a rebase writes new commits, so the commit that the task's finish recorded is not in the history of the base branch.
The files of such a task then stay under Other changes.
The Board records the commit of a task's finish, and nothing records the commit that merged a team's branch.
A proposal is that the merge of a team's branch records its merge commit beside the tasks that it carries, so that Architecture can follow it.
That changes the Board part, which needs a decision of the owner.

State: open.

## 2427. A request that the person made in a chat does not appear as what the person asked for

On 2026-12-19, the Recent work of the Architecture page started to show what the person asked for only from the brief of a task that the person added on the Board.
A task that a lead planned from the person's request in a chat shows no request.
Floorplan 0.11.0 fills its request from the person's own words in the conversation (its SKILL.md, line 112).
The board reads no chats, so such a request stays blank, and nothing stands in for it: not the sprint goal, not a lead's words and not a chat.
A proposal is that the lead records the person's request, in the person's words and shortened, on the sprint or the task when it plans from a chat, and that the person can see and change that record.
That changes the Board part, so it needs a decision.

State: open.

## 2430. The real-server folder picker spec fails at the models step of the first run

On 2026-12-18, the three cases of `src/frontend/e2e/real-server/folder-picker.spec.ts` failed through `deploy/test/browser-real-server.sh` on the base commit e3ccea49b of the branch `feat/architecture-floorplan-parity`.
Each case times out after 30 seconds on a click of the button "Continue without changing models".
Playwright finds the button, but the button is not stable and is then removed from the page, so the click never lands.
The failure does not depend on the Architecture work, because the unchanged harness and spec fail the same way.
The step belongs to the guided first run, which is the same in a personal and a connected installation.
What must hold: the spec passes the models step and reaches the folder picker.
Where: `src/frontend/e2e/real-server/folder-picker.spec.ts`, and the models step of the guided first run in `src/frontend/src/screens/model-defaults.tsx`.

State: open.

## 2435. A question to an offline client is not answered from the saved graph

On 2026-12-18, the Floorplan parity work made a question to the Architecture agent refuse with the name of the client while the client of the checkout is offline.
The dedicated agent runs on that client, and only that client may read the source, so no answer is given at all.
Many questions could be answered from the saved graph alone, with a statement that the source was not read.
The specification `docs/specs/2026-12-15-architecture-agent.md` holds a proposal of 2026-12-18 for that path, under "Questions while the client of the checkout is offline".
The proposal runs the agent on another online client, with the tools of the saved graph only, and the server adds the statement to every answer.
It needs decisions of the owner on the one live conversation of a repository, on the choice of the other client and its account, and a check of the sandbox on Linux and on macOS.
The behaviour differs by mode: in single node local mode (SNLM) and single node remote mode (SNRM), no other client exists, so the question stays refused.

On 2026-12-19, the owner ruled that this is a separate product proposal and not a gap of parity, because Floorplan 0.11.0 also refuses a question while no engine is connected.
State: open. It waits for the owner.

## 2445. The real-server models spec looks for an Architecture search box that does not exist

Found on 2026-12-19 by the Floorplan parity work, in one run of every real-server browser spec.
After the import of a repository, `src/frontend/e2e/real-server/models.spec.ts` opens the Architecture page and waits for a search box named "Find a component".
No version of the website has that name: the search of the Architecture board is named "Search the map" (`architecture.board.search.label`).
The spec is the same on `dev`, so it fails there too, after 30 seconds, and the cause is not the Architecture page.
The fix belongs to the import work, which owns the spec.
The problem is the same in Personal and in Connect, because the spec runs against the real server in one profile.

State: open.

## 2446. A restore of the scroll position can run after a website test has ended

Found on 2026-12-19 by the Floorplan parity work: one run of Vitest on `src/frontend/test` passed all 228 tests and still exited with 1, because of an unhandled "removeEventListener is not defined".
`restoreScroll` in `src/frontend/src/lib.tsx` runs for up to 60 animation frames after a change of the address, and then calls the global `removeEventListener`.
When a test changes the address and ends within those frames, the frames run after the test environment is gone.
The code is the same on `dev`, and more tests that keep a place in the address make the failure more frequent.
A fix stops the loop when the document is gone, or cancels the frame when the test environment ends.
The problem is the same in every mode, because it is in the tests of the website.

A later run on 2026-12-19 showed the same failure as "cancelAnimationFrame is not defined", from the cleanup of an effect that runs after the environment of the test is gone, so the cause is wider than `restoreScroll`.

State: open.

## 2448. A local import can deliver unrelated product changes

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
The local fast-forward now uses the same complete history check as publication.
The checkout tests cover an unrelated file and its later removal.
Where: `src/client/internal/checkout/local_import.go`.

## 2449. A screen review can finish without opening a browser

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
Studio now checks the assigned reviewer's saved browser observations for the current submission, revision and scope before accepting a pass.
A click must produce an observed change.
Where: `src/server/internal/board/import_review.go`.

## 2450. A failed screen inventory can return to review unchanged

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
A failed integration with completed tasks now requires a new independently reviewed repair before resubmission.
Where: `src/server/internal/board/import_execution.go`.

## 2451. A changed mock page hides an unchanged design during setup

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
The setup scan now keeps unaffected assets and removes stale entries and their dependents.
Where: `src/client/internal/checkout/import_memory.go`.

## 2452. The import workflow forbids an authorized baseline test run

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
The workflow and role now use the same three test choices.
Only Configure and run requires a baseline.
Where: `src/server/internal/teams/roles/shipped/import-lead.md`.

## 2453. A baseline that fails before registration can block delivery

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
The client can report a snapshot failure and the lead can defer that failed baseline against its starting commit.
Where: `src/client/internal/testsource/snapshot.go`.

## 2454. An import lead cannot use the prescribed early summary tool

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
An active direct import lead can now save the summary before delivery.
A new work project receives the guide as untrusted context.
Where: `src/server/internal/teams/roles/shipped/import-lead.md`.

## 2455. An import lead can restart discovery after losing a session

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
Fresh sessions now receive the current phase, saved choices, outstanding assignments and team identifiers.
Where: `src/server/internal/agents/resume.go`.

## 2456. An ordinary lead customization can replace the import instructions

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
The import role now survives an ordinary role replacement.
Where: `src/server/internal/teams/roles/texts.go`.

## 2457. Targeted import prompts omit the actual discovery assignments

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
The opening prompt now uses the server's expanded assignment list.
Where: `src/server/internal/projects/direct_import.go`.

## 2458. Read-only discovery workers inherit implementation instructions

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
Discovery has a read-only reporting role at start and resume.
Where: `src/server/internal/teams/discovery.go`.

## 2459. The repository agent cannot start a skipped import by request

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
The Start import link in repository chat now reopens setup with its destination checks.
Where: `src/server/internal/teams/roles/shipped/repository.md`.

## 2460. An approved preview recreation can conflict with review instructions

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
Team and reviewer briefs now carry the selected implementation strategy.
Where: `src/server/internal/teams/roles/shipped/import-lead.md`.

## 2461. Unavailable review infrastructure can consume repair rounds

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
The board now retains the submission and waits for browser recovery without spending a repair round.
Where: `src/server/internal/mockups/review_browser.go`.

## 2462. Splitting assignments cannot overcome the combined mockup limit

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
The draft and approval checks now flag excessive screen counts and combined identifiers.
The existing record limits still apply.
Where: `src/server/internal/teams/roles/shipped/import-lead.md`.

## 2463. The lead cannot trigger the approved preview preparation path

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
The active lead can now request a managed preview on the authorized worktree after the owner chooses Prepare when needed.
Where: `src/server/internal/requests/import_choice.go`.

## 2464. A second checkout can remain tied to the first import folder

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
A completed import can transfer to another checkout after validation.
Active work remains protected.
Where: `src/server/internal/checkouts/import.go`.

## 2465. A test writer receives conflicting instructions on an import task

Found on 2026-12-18 during the isolated import review. State: Fixed on 2026-12-19.
Import test writers now receive scoped evidence instructions at start and resume.
Where: `src/server/internal/board/tasks.go`.

## 2466. The server image omits the web address package used by Architecture

Found on 2026-12-19 during the Studio update. State: Fixed on 2026-12-19.
The server built from the checkout, but the image build could not compile the architecture map.
The build now includes the web address package in its list of allowed files.
The image test checks the same list.
Where: `deploy/server.Dockerfile.dockerignore` and `deploy/test/server-image.sh`.

## 2467. Team builders ask for routine commands during automatic review

Found on 2026-12-19 during an import.
A team lead could select the file editing mode for a builder and override the owner's automatic command review.
This caused repeated prompts for commands that listed and read files.

The server now applies the owner's worker setting to a team's builders and test writers.
A request for file editing uses automatic review when the owner has selected it.
The lead's effective permission remains the ceiling.
Read-only assignments and explicit requests to ask before every change keep their restrictions.
The owner can still change an individual agent's level while it runs.

Where: `src/server/internal/agents/workers.go` and `src/server/internal/agents/levels_test.go`.

## 2468. Repository discovery agents appear as builders

Found on 2026-12-19 during an import.
The opening assignment and server both required a builder for read-only discovery.
The first four discovery workers took the names that belonged to the first four builders.

The server now requires an explorer for each discovery assignment.
An explorer cannot take a board task or receive permission to write.
A team name describes its work and survives a change of lead.

The role checks are in `src/server/internal/teams/discovery.go` and `src/server/internal/agents/workers.go`.

## 2469. An import lead cannot resume after a client update removes its checkout

Found on 2026-12-19 during an import.
A client update removed the clean worktree after the lead integrated a team's commits.
The server then forgot the worktree path.
A new launch correctly refused the advanced branch because its tip differed from the original import commit.

The client now keeps the checkout across both client updates and machine restarts.
The server can resume the lead at the saved path with the existing folder checks.
A fresh import still checks the original commit.

Where: `src/client/internal/runner/worktree.go` and `src/client/internal/runner/worktree_start_point_test.go`.

## 2470. A builder restart blocks the independent review of submitted work

Found on 2026-12-19 during an import.
A client update tried to restart a builder after its task entered review.
Studio reserved the task again and refused the launch before dispatch.
The reviewer then saw a second author whose model had never been observed.
The refusal incorrectly blamed the machine's list of available models.

A resume now requires the task to remain claimed by that worker.
If a task launch fails validation before its first dispatch, Studio cancels only that reservation.
An uncertain dispatch still requires reconciliation.
The original author and the requirement for independent review stay intact.

Where: `src/server/internal/agents/model_resume.go`, `src/server/internal/agents/model_dispatch.go` and `src/server/internal/modelpolicy/`.

## 2471. A compromised voice add-on could send work without the owner

Found on 2026-12-19 during the redesign of the voice call.
On 2026-12-19, the owner chose a hands-free call with no approval card for spoken questions and instructions.
The voice add-on decides which spoken words become a question or an instruction for a lead.
An add-on with altered code could send work to a lead that nobody asked for.
Today only the built-in voice add-ons can run, so the risk is limited to their own code and provider.
Outside voice add-ons must stay unavailable until Studio verifies and isolates them, as the voice design requires.
That work should also decide which tool requests still need a question card in the waiting answers.
Sharing messages from another chat already needs one.
Where: `src/server/internal/voice/call.go` and `src/client/ui/src/screens/lead-voice.tsx`.

## 2472. The call no longer shows its warning before it starts

Found on 2026-12-19 during the redesign of the voice call.
On 2026-12-19, the owner removed the warning text from the call bar and its settings.
The voice design said that a hands-free call starts after a warning that nearby speech can send instructions.
The Add-ons page still lists what the voice add-on may do and where it sends speech.
A later change could show the warning once, when the owner turns on a voice add-on.
Where: `src/frontend/src/screens/lead-voice.tsx` and `src/frontend/src/screens/addons-page.tsx`.

## 2473. Two browser specs fail on the base branch

Found on 2026-12-19 while checking the voice call bar.
Both specs fail on `dev` without the voice change, on desktop and phone.
`e2e/agent-views.spec.ts` "lead controls send the displayed turn and stop without the thread" waits for a Stopping state that never shows.
`e2e/interactive-mode.spec.ts` "Start repository agent sends the run mode that its form shows" finds no run mode control on desktop.
Where: `src/frontend/e2e/agent-views.spec.ts` and `src/frontend/e2e/interactive-mode.spec.ts`.

## 2474. A repository guide fails review for a screen named none

Found on 2026-12-19 during an import.
A team recorded that its assignment had no screens.
The inventory parser treated each word of the explanation as a screen identifier.
Review kept demanding a mockup for the guide until the sprint paused.

The inventory reader now recognizes an answer of none with an optional explanation in parentheses.
This also applies to saved inventories.
Explicit screen lists and approved screen counts still require evidence.

Where: `src/server/internal/board/import_execution.go`.

## 2475. Three voice call unit tests fail on the base branch

Found on 2026-12-19 while merging the Architecture header redesign.
All three fail on `dev` without that change.
"opens the microphone only after ready" and "retains the old call on a refused handoff" wait for a live call that never starts.
"keeps a hands-free call on its lead across screens" finds no button with the text it looks for.
The voice call moved into a floating bar on 2026-12-19, and the tests may still expect the earlier controls.
What must hold: the voice call unit tests pass on `dev`.
Where: `src/frontend/test/lead-voice.test.ts` and `src/frontend/src/screens/lead-voice.tsx`.
It does not block the move.

## 2476. A direct import cannot save a design before the repository chat exists

Found on 2026-12-19.
In Personal and Connect, a direct import can begin before the repository chat exists.
The server looked up that chat before checking the design file.
It refused even a valid file and left the design at revision zero.
The import now resolves the durable folder through the active project, repository and machine.
The regression test saves the first revision and reads it back through the agent link.

Where: `src/server/internal/mockups/tools.go`.

## 2477. An import team checks a simulated page when its sandbox lacks a browser

Found on 2026-12-19.
The sandbox can contain Playwright without a browser.
A simulated page cannot establish that a control works in Chromium.
Studio now checks a team's development preview with a private tab in the shared browser.
An independent reviewer still checks the saved version.

Where: `src/server/internal/board/teams.go` and `src/server/internal/teams/roles/shipped/`.

## 2478. Voice could report a blocked microphone before the Mac showed a prompt

On 2026-12-19, the connected Mac app showed a permission error without either consent prompt.
Studio was missing from the microphone list in System Settings.
The website treated every permission failure during capture as a system denial.
The desktop waited for a capture request before asking for consent.

The updated website asks the Mac app for consent when the voice provider is ready.
The desktop checks the focused page and asks macOS directly after Studio consent.
Only a confirmed macOS denial sends the user to System Settings.
The close button dismisses the error and leaves the voice controls open.

The connected window and website tests simulate consent.
Verification on an installed Mac with the updated server website remains open.

## 2479. Voice could not switch to a team lead

On 2026-12-19, a running team lead was absent from the voice directory.
The server excluded team leads from calls and voice assignments.
The website did not offer the microphone in a team conversation.
Studio now includes a team's running lead within its project, repository and Studio scopes.
The voice directory can look up a number across projects and continue beyond the first page.
A transfer opens the team's conversation when its voice is ready.

## 2480. A stale map says that 0 files changed when the client could not count them

Found on 2026-12-19 on the owner's stack.
The client counts the changed files against the files it kept from the scan that drew the map.
A client that no longer holds them, such as after an update or when another client drew the map, still reports that the checkout differs.
The server then left the count at 0, and the page said that the checkout moved on and 0 files had changed.
The freshness of a graph now says whether the client counted the files, and the page and the agent's map name no count when it did not.
State: fixed in the change that records it.
What must hold: a stale map names a count of changed files only when the client counted them.
Where: `src/server/internal/architecture/watch.go`, `src/server/internal/architecture/map_agents.go` and `src/frontend/src/screens/architecture/logic.ts`.
It does not block the move.

## 2481. The link changed without a new revision of its frozen record

Found on 2026-12-19 while checking the contract for issue 2480.
`TestLinkIsFrozenAtItsRevision` fails on `dev`, because `tools.proto` no longer has the hash that revision 4 of the record holds.
The change to `tools.proto` came with the Explorer role for import discovery, in commit `d6f17088d`.
The tool source hash now covers both the Explorer role and the import preview fields.
The existing contract tests require the current revision 4 amendment in `src/contracts/testdata/link-frozen.json`.
Where: `src/contracts/proto/lgtm/link/v1/tools.proto`, `src/contracts/testdata/link-frozen.json` and `src/contracts/freeze_test.go`.
It does not block the move.

## 2482. A saved import post can leave the responsible lead asleep

Found on 2026-12-19.
In a Connect import, Studio refused 36 of 77 recorded wake attempts because the recipient's assignment binding was absent.
The post survived, but the refusal prevented delivery of the turn.
This affected a builder reporting missing browser evidence to a team lead.

In Personal and Connect, Studio now distinguishes a saved post from a delivered turn.
It obtains a valid recipient assignment before attempting delivery.
It must never silently redirect a message after a change of assignment.
The tests cover a normal post, a reply, a replaced worker and a retry of the same post.

Where: `src/server/internal/board/posts.go` and `src/server/internal/modelpolicy/messages.go`.

## 2483. A replacement team inherits unfinished claims from the previous team

Found on 2026-12-19.
An old builder held the files for a task while a replacement team worked on the same outcome under another task.
Later, a reviewer returned the original task for missing evidence.
Its replacement builder stopped with the task still claimed.
The board correctly refused to integrate the unfinished task.

In Personal and Connect, the replacement lead receives the incomplete assignments and their review history.
After confirming that the previous worker can no longer write, let the new lead reassign the original task.
If only evidence is missing, request that evidence and review it without rebuilding the feature.

Where: `src/server/internal/board/tasks.go` and `src/server/internal/board/import_execution.go`.

## 2484. A nested client fails to open state in a Linux test job

Found on 2026-12-19.
A group-writable cache or a socket path longer than the operating system permits can prevent enrollment.
A Linux job in Personal or Connect now gets a short private runtime directory when none is set.
The test uses the real isolation launcher and verifies that the client can open a socket there.

The implementation is in `src/client/internal/testrun/isolation.go`.

## 2485. Personal cannot release a worker restart before dispatch

Found on 2026-12-19.
The assignment cleanup query used a nested write that SQLite rejects.
Personal and Connect now end the prepared attempt and cancel its matching assignment in the same locked transaction.
A start that already reached dispatch remains active.

The implementation is in `src/server/internal/modelpolicy/attempt.go`.

## 2486. A managed preview can report ready before Studio can read the page

Found on 2026-12-19.
The client treated an open port as proof of readiness and sent plaintext to encrypted development servers.
A team checking a starting preview received the same refusal as a team without access.

In Personal and Connect, the client now checks for a web response and keeps the protocol for that launch.
The server waits briefly for the same authorized launch outside the tool transaction.
An agent can check a pending launch without opening another preview.

The implementation is in `src/client/internal/previews/http.go` and `src/server/internal/previews/proxy.go`.

## 2487. Import reviewers cannot verify the computed values of a running page

Found on 2026-12-19.
The browser reported only the page background and body font.
Teams asked the owner to share a personal tab before a screen was recorded.

In Personal and Connect, a team can now share a managed preview with its assigned reviewer.
The reviewer can measure a specific element under the requested theme and variants.
A review of the integrated saved revision remains separate.

The implementation is in `deploy/review-browser/browser.mjs` and `src/server/internal/mockups/review_browser.go`.

## 2488. Acknowledging a board reply starts an extra agent turn

Found on 2026-12-19.
Studio added the original author to the wake list whenever a recipient replied under model policy.
Even an acknowledgement of an answer could start another turn.
Chat also showed the entire delivery prompt, including the instructions meant for the agent.

In Personal and Connect, a post that requests a reply wakes its recipients.
The first answer from a recipient wakes the author of the open request.
Later comments stay on the board unless they request another reply.
The model policy checks the selected recipients and preserves the original assignment.
Chat links to the discussion by sender and keeps direct messages in full.

The implementation is in `src/server/internal/board/posts.go` and `src/frontend/src/screens/chat.tsx`.

## 2489. Twenty-one website browser checks fail on dev

Found on 2026-12-19.
The checks fail on `dev` at the merge of pull request 179 at desktop and phone width.
Each failing check failed the same way on that clean checkout and on the Actions page branch.
Several thread checks fail because a locator for a tool's output now matches two `pre` elements.
The Stall watch check reads 10 where it expects the saved value 15.
The other failing checks cover agent views, settings, interactive mode, lost agents and the stage-two sprint page.

The failing specs are in `src/frontend/e2e/`: `thread-text`, `sprint-six-thread`, `thread-one-component`, `agent-views`, `workflow-editor`, `settings`, `mock-lines`, `interactive-mode`, `sprint-nine-lost-agents` and `stage-two-leftovers`.

## 2493. An import can stop while every agent waits for Studio

The tool audit on 2026-12-19 found that the client blocked theme attributes before transport.
The relay blamed the server for local refusals.
A failed preview restarted when its lead checked the status.
A direct import lacked the continuation hook for an idle lead.
Browser congestion could leave a review waiting for an outage and a recovery.
A team could lose its preview during verification.
The tool lists and the commit instructions also disagreed with the roles and their isolated folders.

## 2494. A working development server can show a script error in a managed preview

On 2026-12-19, a component preview loaded 367 resources in a browser replay.
A small delay let the browser exceed the machine's limit of 64 simultaneous calls.
The frame proxy returned Hypertext Transfer Protocol (HTTP) status 502 for a refused script.
The preview process stayed healthy.

On 2026-12-19, six agents also received fourteen busy responses during a burst of inspections.
The container reached its limit of 256 processes and threads.
The browser restarted once, but the logs did not establish the cause.
A separate test using three batches of twenty saved demos reached 271 processes and threads.

In Personal and Connect, the review browser now shares 32 resource slots across live and saved inspections.
It sizes each batch from measured memory and process use.
The server retries a lost read once and queues callers that need a display port.
Each inspection queues its remaining requests until a slot opens.
Closing an inspection cancels its queue.
The machine keeps the remaining capacity for other work.

On 2026-12-19, a review reproduced a burst of saved demos bypassing the request limit.
A second check admitted twelve tabs when the host had room for one.
The client also repeated a preview click when it lost the reply.
The shared request queue, immediate memory reservations and single attempt for clicks cover these cases.

## 2495. A queued test can wait indefinitely for memory

A scheduling review on 2026-12-19 found that a runner at half load accepted a worker larger than its remaining memory.
A slightly higher load left the job queued indefinitely.
The scheduler now keeps a separate deadline for continuous memory pressure in Personal and Connect.
The test run reports the memory requirement while it waits.
An idle runner can take the job when memory becomes available.
A wait that reaches the configured deadline ends with the unmet memory requirement.
The regression tests cover listing and execution in both databases.

## 2496. A team can remove another agent's Git registration

An import on 2026-12-19 lost its lead's worktree registration during a team cleanup.
A sandbox can see the shared Git metadata while the other checkouts are hidden.
Running `git worktree prune` there can remove the registrations for those checkouts.
A local reproduction confirmed that a locked worktree survives the same check.
The client should protect managed worktrees until it releases them.
The cleanup path in `src/client/internal/runner/worktree.go` must still remove only the intended checkout.
This remains open.

## 2497. An import lead cannot retire its own managed preview

An import on 2026-12-19 left two application servers running after the team finished its checks.
The browser retires its idle tabs independently of those servers.
The tool list in `src/client/internal/runner/tools.go` lets a lead start a preview and check its status.
The lead needs a way to release a preview once its team and reviewers are finished.
This remains open.

## 2499. The review browser cannot verify embedded demos or show where requests went

On 2026-12-19, an independent browser loaded four framed component demos and their four standalone views.
The review browser blocked the embedded views with its frame policy.
It also forwarded requests only for the top frame.
Its report omitted request destinations, so a reviewer could not verify that traffic stayed on the development machine.

In Personal and Connect, a blocked inspection should identify the missing evidence and keep the finding with Studio.
The reviewer needs evidence for the content of a same-origin preview frame and a count of attempted requests outside the preview.
A report should distinguish blocked attempts from delivered requests and omit sensitive addresses and query strings.

## 2500. A reply repeated the full question in chat

On 2026-12-19, the chat showed the prompt that Studio sends to the agent.
The owner had to scroll past the original question to find the answer.
The earlier card also repeated both texts.

In Personal and Connect, a linked reply shows the question on one line and the first three lines of the answer.
Each opens separately.
The earlier card folds only when the delivered reply is visible in the loaded conversation.
A failed delivery keeps its recovery instructions visible.

## 2501. A saved demo can show component source instead of the component

On 2026-12-19, the live component preview rendered correctly while saved entries displayed source text.
The recorder checked that the path existed but accepted an uncompiled source file as the demonstration page.
The saved viewer serves the committed file directly.

An isolated build from the same preview sources produced 75 pages with shared scripts, styles and fonts.
All 300 combinations rendered through the saved page handler in light and dark at widths of 390 and 1,440 pixels.
The earlier live check used 1,280 pixels for desktop.
These results establish rendering at the measured sizes only.
The experiment left the saved revision unchanged.

The [proposed prevention checks](specs/2026-12-18-mockup-verification.md#prove-one-saved-page-before-building-the-rest) cover recording, integration and review.

## 2502. A browser diagnostic can stop a working import

On 2026-12-20, a reviewer saw three working dialogs in saved previews.
Chromium blocked automatic focus across origins, although the application moved focus itself.
The same interactions ran cleanly outside the frame.
The agreed requirement demanded a clean console.
The reviewer identified the frame restriction and failed the review on that finding alone.
The last permitted retry ended and the owner had to amend the requirement.

Personal and Connect use the same import checks.
The browser groups console errors, exceptions and failed requests together.
The server marks an observation with any error as failed before it examines the visible result.
An import verdict with any finding fails independently of that check.
The import path skips the risk scores that product reviews use.
Even an approved exception in the wording cannot make the server count that failed observation.

The same checks can miss a working canvas or video whose pixels change while its text and controls stay still.
On 2026-12-20, the [import review rules](features.md#verifying-interactive-imports) changed for both modes.
Studio now records verified minor findings in the project review graph.
It keeps incomplete verification separate from product repairs.
The browser supplies separate observations for console output, media progression and control responses.
The reviewer still needs to verify the expected scene.
Existing requirements for a clean console remain in force.

## 2503. A saved plan or preview could open with an empty frame

Found on 2026-12-20 while checking an import. State: Fixed in the review browser, the display server and the sample plan viewer.

Personal and Connect blocked the self-contained documents inside the sample sprint plan and Design Previews.
The surrounding controls could still appear.
The sample plan also relied on access to a document that the sandbox isolates.

Both viewers now allow local blob and data documents inside a preview.
They still block remote frame addresses.
The browser checks visible frame content before and after each action.
A blank frame blocks verification even when the surrounding controls work.
Sample plans receive the theme from their parent and use section links for navigation.
Server plans continue to render as headings and text.

## 2504. Stopping one worker could stall every agent on the machine

Found on 2026-12-20 during an import. State: Fixed in the server's agent updates.

In Personal and Connect, releasing a checkout updated the website for every stopped or failed agent that shared it.
With a long history, those updates and the task changes together exceeded the limit of 256 changes in one transaction.
The server rolled back the stop each time the client reconnected.
Later reports stayed in the queue, so the website showed completed turns as working.

The server now requests one refresh for a large group of agents.
It also logs the event number and the limit if a report exceeds the limit.
A regression test checks that the stop releases the checkout, the next report succeeds and replaying either report leaves the feed unchanged.

## 2505. The machine link test omitted checkout repair from its tool count

Found on 2026-12-20 during the replay checks. State: Fixed in the server test.

In Personal and Connect, the contract added checkout repair as the 53rd tool.
The test still expected 52 tools, so it stopped before checking each request.
The test now expects 53 tools and still requires a review when the count changes.

## 2506. Archiving a stopped worker could hide an unfinished task from its lead

Found and fixed on 2026-12-20 during the isolated review of worker history.
In Personal and Connect, the first filter hid every stopped worker even when it held a task.
The worker list and the website now keep that worker visible until the task is released.
The sample website uses the same rule for its local tasks.
The worker history tests check visibility before and after the release of a claim.

## 2507. The import project displaced the repository chat

Found and fixed on 2026-12-20 in Personal and Connect.
The repository column showed an import link and a machine picker.
The server also refused the first repository message while a direct import was active.
The repository agent now starts on the first message in the main checkout.
Its replies cannot close the import or propose it again.
The import lead handles delivery without sending merge notices to the repository chat.

## 2508. A console exception depended on the exact wording of a statement

Found and fixed on 2026-12-20 in Personal and Connect.
An independent reviewer accepted an exception for automatic focus inside a saved preview.
The server expected different wording and failed both viewports.
The reviewer now checks the agreed conditions for each exception.
Only an explicit `[console:strict]` tag makes every console error block verification automatically.
A blocked request, a crash, missing content or a failed interaction still prevents verification.
Earlier verdicts stay in the review history.

## 2509. Repository and preview fixtures omitted the worker tables

Found and fixed on 2026-12-20 while testing repository chat and import verification.
The test databases created the board or test runner before the agent tables they read.
The fixtures now create the required tables before applying those migrations.
The installed server schema is unchanged in both modes.

## 2513. A desktop connected to a plain HTTP server could not ask for the microphone

On 2026-12-20, a Mac desktop connected to a server on the local network could not start a voice call.
The desktop fix covers Connect and a configured website.
The owner verified that macOS asked for microphone access on the Mac on 2026-12-20.

Chromium offers the microphone only to a secure page.
A plain HTTP network address is not a secure page, so the website stopped the call before the desktop could ask macOS.
The owner decided on 2026-12-06 that plain HTTP on the local network is a normal way to host Studio, so the limit contradicted that decision.

Connect and the client and dedicated profiles now open such a server from a loopback address, which Chromium treats as secure.
The desktop forwards each port of the server's host through its own loopback port and rewrites Host, Origin and Referer, so the server sees its own address.
A preview frame navigates to its loopback address itself, because a redirected frame counts as cross-site and loses its same-site cookie.
The website names the server's own host through `window.studioServer`.
A server over HTTPS, and a server at a loopback address, open as before.

The change affects multi node local mode with a desktop on another computer than the server.
Single node local mode already uses loopback, and the remote modes use HTTPS.

Checked with the unit tests of `src/desktop/loopback.mjs` and `src/desktop/connect.mjs`, with `src/desktop/acceptance/loopback.mjs` in the pinned Electron on Linux, and with a case in `src/desktop/launch.test.mjs` that starts the whole desktop with a configured website.
A review found that a dropped server connection left the page's stream open and that a new loopback port at each launch reset the website's saved settings; both are fixed and tested.
On both paths, a call to a project lead on a real stack over plain HTTP reached Listening through the loopback address, with Chromium's fake microphone.

## 2514. Routine child turns started new parent turns without a board request

Found on 2026-12-20 in an import. State: Fixed on the messaging branch, pending owner review.

A child ending a turn could interrupt its lead even when the child had nothing to say.
The notification could copy the child's final response.
A linked Note could also wake an author and resolve a question.
Direct message tools and deferred deliveries used different rules from the board.

The owner decided on 2026-12-20 that all agent communication must use the Studio message board.
The server now saves the recipient and delivery decision with the post.
A turn ending retains the report without sending it to a parent.
Only an addressed Answer can settle an open request through a reply.
The [routing rules and regression checks](specs/2026-12-20-central-agent-messaging.md) cover both storage engines and the client connection.

## 2515. Incomplete import verification asked the owner for another repair

Found on 2026-12-20 during an import review. State: Fixed on the verification branch, pending review.

The reviewer could inherit another team's browser checks from the combined inventory.
A missed selector or an incomplete checklist could send the team back to repair work.
The workflow could also treat consecutive failures of different checks as a single recurring problem.

Studio must preserve verified observations for the same submission and unchanged scope.
The combined inventory must still contain every agreed screen.
A reviewer who cannot make progress must report the verification problem through the board.
A product repair still requires independent review and follows the configured limits.

The checks live in the server's board, mockups and reviews packages.
It does not block the move.

## 2516. A combined browser check could lose a screen assigned to another team

Found on 2026-12-20 in the review of change 201. State: Fixed on the follow-up branch, pending review.

A combined click check could omit a screen owned by another team.
An ownership change could leave an earlier verification valid even though the team had gained a screen.
The browser scope must include every screen in a combined click check.
The evidence must expire when the list of retained screens changes.
The regression test is in `src/server/internal/board/import_execution_test.go`.
It does not block the move.

## 2517

The terminal-dialog browser spec "A worker that ended with an error shows as errored" fails on the base branch `feat/import-wizard`.
It looks for a table named "Agents of the team" on the team page and finds no row for the worker.
It was found while checking the filtered Command center and has nothing to do with it.

## 2518

Two older role instructions disagree with the server, outside the import flow.
The Repository agent's `start_project` instructions say the agent picks the harness and the model, and that Studio chooses the model unless the agent names it.
Since the import fixes of 2026-12-21, project leads and team leads are told to omit those choices, because the model policy refuses an explicit harness without an owner grant.
The team lead's role says that each worker starts from the team lead's current commit.
A task reviewer starts at the submitted revision instead.
Both texts were already on `dev` before the import wizard.

## 2519

**Overhaul the testing once LGTM Studio is imported into itself**

Recorded 2026-12-21 by decision of the owner.

The Go tests are slow and are run more widely than a change needs.
On 2026-12-21 the client runner package alone took 616 seconds.
130 of its 672 tests took 572 of those seconds, because they wait out fixed product delays that tests cannot shorten.
Only 3 of its tests ran in parallel on a 78-core host.
A change to the runner's tool list was checked by running the whole package, while 67 related tests found the same defect in 6 seconds.

The owner decided on 2026-12-21 that tests run in parallel wherever they can, which pull request `perf/parallel-tests` starts.
The owner also decided that testing is overhauled after the import of LGTM Studio into itself.
The overhaul covers these points:

- Selecting the tests a change touches, and running the whole tree only before a merge into the base branch.
- Turning product time limits into settings with production defaults, so tests can shorten them.
- A time budget for each package and for the per-change gate, measured on every run.
- Socket and temporary paths that stay within the 107-byte Unix socket limit on every host.

## 2520. Saving a reopened design could lose text typed inside an instance

Found on 2026-12-21 while checking the editor's import test. State: Fixed in the editor integration and verified against the pinned source. The image rebuild is pending.

OpenPencil changed the instance's text override before the archive writer recorded the original value.
The writer saw no difference, so reopening the file restored the master's text.
The editor must save the owner's text on the instance.
Recapturing the screen must preserve that edit and still accept changes inherited from the master.
The fix is in `deploy/editor/install.mjs`.
The save and recapture check is in `deploy/openpencil-tools/ui-verify.mjs`.
It does not block the move.

## 2526. Open requests can lead to a cancelled question

On 2026-12-20, the dashboard counted three open requests.
Retry review opened the relevant deliverable, but Open requests showed a cancelled question about a worktree.
The statement and its checks obscured the question.

In every mode, open the pending items included in the count.
Keep the direct retry action and show cancelled questions in history.
Show the question and its status first, with a link to the deliverable and expandable checks.

## 2527. An import lead can mistake a preview diagnostic for a review failure

On 2026-12-20, a click worked while the browser reported an automatic focus diagnostic.
The console flag remained set after the review policy changed.
The lead could not tell whether a reviewer had checked the new revision.

In every mode, distinguish the observed event from the last verdict.
Show the requirement and revision that the verdict covers.
Make it clear when the latest revision has not been reviewed.

## 2528. Pending approvals are hard to match to the lead's messages

On 2026-12-20, the lead referred to deliverables by number in chat.
With several approvals pending, the owner could not identify which item each action would approve.

In every mode, show the same deliverable number and short title in chat and beside the approval action.
Keep that number stable when another item disappears or the list changes order.

## 2533. A stop can wait without an end while an agent's keeper hands over after a client update

Found on 2026-12-22 by the review of issue 2530. State: open.
After a client update, the older keeper of an interactive agent hands its agent over when a turn ends.
It first waits until the editor of the terminal is empty, and that wait has no limit.
A stop that arrives in that time waits for the handover, and the older keeper does not learn of it.
An agent whose terminal holds an unsent draft can therefore keep running after the owner stopped it.
A stop during the installation of a development tool in the handover also waits for the installer.
What must hold: a stop reaches the keeper that runs the agent, whatever the state of the handover.
Where: `admitKept`, `handOverLocked` and `respawnKeeper` in `src/client/internal/runner/keeper_client.go`.

## 2535. The managed Claude adapter could only offer the older model list

Found and fixed on 2026-12-22.
A separate installation of Claude Code could report a new version while Studio still offered Opus and Sonnet 5.5.
The managed adapter now offers 5.6 and the server resolves aliases by adapter version.
The Harnesses page can request a fresh installation check and model report.

## 2536. Updating a harness left its saved account on the older model list

Found and fixed on 2026-12-23.
An update could refresh the machine card while the preferred registry account kept its old model list.
The server now binds the update to the current account revision on that machine.
The regression test checks the account after replacing a previously working profile on both database engines.

## 2537. A long phase name is cut off in the workflow diagram

Found on 2026-12-23 by a change of one word in the stress sample of the diagram. State: open.
A phase card in the diagram has a fixed height and wraps its name.
A name of 82 characters with slightly wider letters takes one more line, and the card then hides its last line.
What must hold: a phase card shows its whole name, or ends it with an ellipsis and offers the full name.
Where: `.wfb-map-node` on the Workflows diagram, and the stress case in `src/frontend/e2e/workflow-builder.spec.ts`.
It does not block the move.

## 2538. A resume refused for an account at its limit tells the owner to start a new worker

Found on 2026-12-23 by a paired test that removed one of two sign-ins. State: open.
A lead can only resume on an account below its usage limit.
When the one remaining account is at the limit, the refusal says that the model assignment is stale and names a new worker.
The refusal does not name the account or its limit.
What must hold: the refusal says that the remaining account is at its usage limit.
Where: `resumeModelRefusal` in `src/server/internal/agents/model_resume.go`.
It does not block the move.

## 2539. The debug shipping of the desktop drops a message of 96 kibibytes

Found on 2026-12-23 by `src/client/electron/debug/desktop-acceptance.mjs`. State: open.
The desktop and the page each print one message of 96 kibibytes, and the collector receives neither.
The window title reports 8 input chunks and 196,643 bytes as lost.
The loss is the same before the split of the client and the runner.
What must hold: a message under the input limit reaches a connected collector whole.
Where: `boundedInput` in `src/client/electron/debug-shipping.mjs`.
It does not block the move.

## 2541. The desktop rebuilds the editor because its pinned image is older than the editor's files

Found on 2026-12-23 by `src/client/electron/single-node.test.mjs`. State: open.
The desktop downloads a published editor image when that image was built from the same files.
The files of the editor changed after the image was published, so the first start builds the editor on the machine.
The test "desktop reuses the pinned editor and refuses a corrupted release download" fails for the same reason.
The test fails the same way before the split of the client and the runner.
What must hold: the pinned image matches the files of the editor in every release.
Where: `prepare_source_images` in `src/client/electron/source-images.sh`.
A new pin needs a published image, so it belongs to the next release.
It does not block the move.

## 2542. The check of the text catalog failed without a pull request check

Found on 2026-12-23. Fixed on 2026-12-24.
The website now reads its screen texts from the catalog.
The extractor records why literal protocol values, keyboard keys, drawing instructions and shell commands stay in the code.
The extractor now visits every element of an array after a literal identifier.
A regression test checks that a later label still triggers a conversion.
The verification command reports no pending conversions, unexplained strings or edge whitespace.
The pull request workflow checks the catalog on changes into `dev`.
See `scripts/texts-extract.mjs`, `src/client/ui/src/texts/en.json` and `.github/workflows/pull-request.yml`.

## 2544. The desktop does not reach a server through a system proxy

Found on 2026-12-23 by reading, while the findings of the earlier website download were checked. State: open.
The desktop checks a server with Chromium, which uses the proxy of the operating system.
The window then reaches the server through the desktop's own forwarder, which connects directly.
A server that is reachable only through the proxy therefore passes the check, and its page cannot sign in.
What must hold: both use the same route.
Where: `dial` in `src/client/electron/loopback.mjs`.
It does not block the split of the client and the server.

## 2545. A failed save of the model defaults hides its cause

Found on 2026-12-23 in one full run of the Go tests. State: open.
`TestSignInMethodsKeys` saved the first model defaults, and the server answered with an internal error.
The test then passed six times in a row, so the cause is not known.
The function `publicError` replaces every unknown error with one sentence, and nothing records the original.
What must hold: the server's log names the database error, and an error that a caller can retry says so.
Where: `src/server/internal/modelpolicy/store.go`.
It does not block the split of the client and the server.

## 2546. The workflow editor accepts a step that no worker may do

Found on 2026-12-23 by the review of the collaboration checks. State: open, narrowed on 2026-12-24.
The editor now names each step whose profile lacks a permission or a tool, and each action or test suite that the project does not have.
It names them before the save, and `TestDiagnose` checks the sentences.
What remains is the machine.
The server refuses an edit task to a read-only worker when the task is given out.
The Tests page shows the suites that no approved machine fits.
The workflow editor does not compare its steps with the machines, so the owner learns only later that no machine fits a suite.
What must hold: the editor marks a step whose test suite no approved machine can run, before the workflow is saved.
Where: `src/client/ui/src/screens/workflows/editor.tsx` and `src/server/internal/workflow/diagnostics.go`.
It does not block the split of the client and the server.

## 2549. Setup says that no agent is signed in while it still reads the accounts

Found on 2026-12-23 in the browser tests of the first run. State: open.
The agent step shows its Continue button before the page has read the accounts of the server.
A click in that moment stays on the step and says that no agent is signed in, although one is.
The step needs to tell accounts that are still loading from a server without a signed-in agent.

## 2556. The desktop blames the server when its own folder has the wrong permissions

Found on 2026-12-23 when Studio was used to change Studio. State: open.
Personal did not start while its home and data folders were writable by the group.
The page said "Studio could not enroll this runner. Check the server and invitation, then retry."
Personal started after the group lost that permission. Which of the two folders the runner refused was not examined.
What must hold: the message names the folder and its permissions.

## 2557. An agent cannot install the packages of its checkout, and the refusal does not name the test runs

Found on 2026-12-23 when Studio was used to change Studio. State: open.
A Codex agent at the level Automatic review has no network, and a new worktree has no installed packages.
Two agents tried to start a browser from their checkout, and both stopped without evidence.
Studio's test runs install the packages and have a browser. The agents used them only after the owner said so.
What must hold: a lead and its workers know from their instructions that a check in a browser runs through `run_tests`.

## 2562. Studio runs this repository's browser suite slower than a direct run

Found on 2026-12-23 when a team of agents ran the browser suite through Studio. State: open.
Studio ran at most two items of a suite of the kind `command` side by side, on every machine.
A first run of the kind `playwright` had the same limit.
Since 2026-12-23 the server sizes both by the processors and the free memory of the machine.
A command suite and a first run use at most a quarter of the processors, and a measured Playwright suite at most half.
Each worker of a command suite or of a first run counts as two gibibytes, and the run waits when the next worker does not fit.
The number of test slots of the machine still limits every suite. Without a memory reading of the last 30 seconds the limit stays at two.
What remains: each item starts its own Playwright and builds the interface again.
What must hold: a full browser run through Studio takes minutes on a large machine.
Where: `parallelism` in `src/server/internal/testruns/memory.go` and `.lgtm/tests.json`.
It does not block the split of the client and the server.

## 2565. A refused finish does not name the suite that was not run

Found on 2026-12-23 when Studio was used to change Studio. State: open.
A test writer ran the browser suite, and its change also needed the website's unit tests in the same run.
`finish_task` refused correctly, but it only said that one run must cover the required suites.
The writer concluded that unrelated failures were the reason, and its lead had to read the server's source.
What must hold: the refusal names the suites and operating systems that the run lacks.
Where: `taskRun` in `src/server/internal/board/task_runs.go`.
It does not block the move.

## 2566. A task cannot finish while a test fails that failed before the change

Found on 2026-12-23 when Studio was used to change Studio. State: open.
A build task needs one run in which every required suite passes.
A repository with a test that already fails can therefore not finish any build task that selects its suite.
This also affects a repository that is imported with failing tests.
A decision is needed on whether a failure that the base commit also has may be accepted, and who accepts it.
Where: `matchingTaskRun` in `src/server/internal/board/task_runs.go`.
It does not block the move.

## 2570. A failed start can hide that its agent already worked

Found on 2026-12-23 by an independent review. State: open.
An agent can receive its first message and write a file before the runner has saved the report of its start.
When saving that report fails, the runner reports a failed start and leaves out the model that it had observed.
The server treats such a start as uncertain, so a review of the task is refused and no work is credited wrongly.
The report should carry the observed model, so that the server knows that the agent ran.

## 2571. A reviewer with a permission for one start cannot be resumed after the owner quits Studio

Found on 2026-12-23 when the owner's choice to stop now was tested during a review. State: open.
A quit with that choice stops every agent on this computer, and the agents stay stopped by design.
The task, the claim and the conversation of the reviewer were intact when Studio opened again.
The reviewer was of the same vendor as the author, and the owner had allowed that for one start.
Studio refused to resume it by hand, because such a permission never passes to a new process.
The lead then needs a new permission and a new reviewer, which starts the review again.
A crash or an update takes another path, where Studio can keep the process or resume the agent by itself.
That path has not been tested for a reviewer with such a permission.
A new permission for each start is the safe default and stays in force.
The owner can decide whether it should also cover a resume of the same agent, task and commit.
This belonged with issue 2555, which is closed.

## 2572. The sandbox shows an agent a clean main checkout as thousands of deleted files

Found on 2026-12-23 when Studio was used to change Studio. State: open.
The sandbox hides the files of the main checkout from a project's lead, but the shared Git metadata stays visible.
`git status` in that folder therefore reports every tracked file as deleted.
The lead took this for the state of the owner's folder, stopped before the merge and asked about it.
The same command outside the sandbox reported a clean folder.
The lead should learn that the folder is hidden, and that the repository agent merges a finished project.
This is related to issue 2496.

## 2573. An agent cannot find a test run that another agent started

Found on 2026-12-23 when Studio was used to change Studio. State: open.
An agent can read a test run only by its identifier, and no tool lists the runs of a task or a commit.
A reviewer started a run and was stopped before it passed the identifier on.
The run finished and passed, but the next reviewer and the lead could not find it, and the review waited.
A tool that lists the runs of a commit would close this gap.
The list must include runs that finished before their task was accepted.
The table `test_task_runs` is not enough, because Studio writes it only when it accepts a task.
Where: `read_test_run` in `src/runner/internal/agents/tools.go`.

## 2576. A full Go check can use up the memory of the machine and stop a live runner

Found on 2026-12-23. A full check with 60 tests at a time ran on a machine whose temporary folder is in memory and was half full.
The kernel then stopped processes to free memory, and one of them was the live runner of the same user. It started again after five seconds.
In the same check 52 tests failed, most of them because a test machine was not approved within its time limit.
A check with 40 tests at a time still left only 8 gigabytes free. One test failed then, because its time was 15 milliseconds over its range.
That range now has more room.
`scripts/go-test-pool.sh` waits while less than a quarter of the memory is free, but it starts the test after two minutes anyway.
It also does not count the tests that already run and still grow.
The tests should be the first processes that the kernel stops, and the pool should start fewer tests when little memory is free.

## 2640. A manual import branch can change while a push waits for the runner

Found on 2026-12-25 by reading the manual publication path in all deployment modes.

The server checks the verified commit before it queues a manual push.
The runner receives a branch name for that push.
A change to the branch before the runner pushes it can reach the remote.
The server checks the reported commit and blocks the handover if it differs.
The remote branch can already have changed by then.

The manual command needs a way to require the verified commit at the moment of the push.
The existing verified import command requires the automatic destination.
See `src/contracts/proto/lgtm/link/v1/folders.proto` and `src/server/internal/projects/merge_delivery.go`.

## 2643. Losing contact with the machine can block manual publication immediately

Found on 2026-12-25 in `src/server/internal/projects/merge_delivery.go`.
The server returns the import to Delivery when it cannot confirm the branch before dispatch.
The owner has to retry even when the machine is unreachable only briefly.

## 2644. A manual import pull request keeps its original verified revision

Found on 2026-12-25 in `src/server/internal/projects/merge_delivery.go`.
After the pull request opens, Studio leaves later commits on the import branch.
A later revision needs verification before Studio can publish it.

## 2645. A scouting builder needs a task even when it can only read

Found on 2026-12-25 in `src/server/internal/agents/workers.go`.
An import refuses a scouting builder without a task.
The earlier permission tests for an unassigned scouting builder were removed.
Discovery uses a read-only explorer during Define.

## 2646. Delivery choices require a resume after a Partial import

Found on 2026-12-25 in `src/server/internal/board/stages.go`.
The owner has to resume the lead before choosing delivery for a verified branch after a Partial end.
The saved revision alone does not enable the choices.

## 2647. A pending import end cannot be withdrawn

Found on 2026-12-25 in `src/server/internal/board/import_end.go` and `src/server/internal/teams/tools.go`.
The owner cannot withdraw a confirmed end while waiting for the report.
A worker trying to submit its last result with `finish_task` receives a refusal during that wait.

## 2648. A baseline test run can start before the owner approves work

Found on 2026-12-25 in `src/server/internal/testruns/import_candidate.go`.
The selected suites can run after the owner chooses Extras and before the owner approves the assignments.
The worker approval check does not cover that run.

## 2649. Completing a pending import end can wait for a second machine lock

Found on 2026-12-25 in `src/server/internal/board/import_end.go` and `src/server/internal/agents/project_stop.go`.
The report handler already holds the lead machine's lock when it calls `FinishPendingImport`.
Stopping workers can require a lock on another machine.
Concurrent reports can take the locks in opposite orders.
The store retries a deadlock.

## 2680. A new terminal can write its number to memory that Go uses for something else

Found on 2026-12-25 in `github.com/creack/pty` 1.1.24, which the runner uses in `src/runner/internal/agents/interactive_session.go` and `signin_terminal.go`.
The library passes the address of a local variable to the kernel as a plain number.
Go can move that variable before the kernel writes the number of the new terminal.
A small program that opened terminals in twelve goroutines during constant garbage collection crashed.
The kernel had written the terminal number 43 over a return address, and Go reported an unexpected fault address.
In the milder case the number stays 0, and the open ends with `open /dev/pts/0: permission denied`.
A runner would then refuse the interactive session or the terminal of a sign-in with that sentence, and another attempt can succeed.
In the rare worse case the whole runner crashes, and it loses its connection until its service starts it again.
No run of the real runner showed the crash.
Version 1.1.24 is the newest release.
The default branch of the library has the repair from pull request 215 since 2026-06-01, but no release contains it.
The update is small once a release exists.
Until then the runner could open the terminal with its own call through `golang.org/x/sys/unix`.

## 2685. A renamed screen can appear twice in the drawing after a lost answer

Found on 2026-12-25 in a review of the saving of drawings.
Studio stores what it is about to save before it writes the shared drawing.
When the machine writes the file and its answer is lost, the next capture compares the file with that record.
An equal file ends the save without a second drawing.
A person can rename the new screen in the file before the next capture, and then the file is no longer equal.
The next capture then looks for the screen by its name, does not find it, and draws it again.
The drawing holds the screen twice, once under each name.
No test shows this yet, because it was found by reading.
Where: `recoverUIDrawing` in `src/server/internal/mockups/ui_drawing.go`, and `deploy/openpencil-tools/ui-import.mjs`.
A repair would look for the identifier of the node in the stored record first, and for the name only after it.

## 2686. A runner that waits for approval keeps its old version after the approval

Found on 2026-12-25 during an update of a running server.
The server offers an update to a managed runner only when an approved machine connects.
A machine that waits for its approval is connected already, and the approval does not end that connection.
The runner then works with its old version until its next connection, for instance after a restart of the server.
An import that starts in this time reads the repository with the old runner.
Where: `src/server/internal/link/handshake.go`, and `ApproveRunner` in `src/server/internal/machines/records.go`.
A repair would offer the update on the open connection at the approval, or let the runner connect again.

## 2687. The first download of the agent programs is invisible

Found on 2026-12-25 on a new machine.
After the approval, the runner downloads the pinned programs of Claude Code and Codex, which are several hundred megabytes.
During that time the machine reports no models for them, and no page says that a download runs or how far it is.
An import that starts in this time cannot use these harnesses.
Where: `describer.Describe` in `src/runner/internal/agents/describe.go`, and the Machines page.
A repair would report the progress as an installation from the settings page does, and New project would name it.

## 2688. A very slow download of an agent program is never tried again

Found on 2026-12-25 on a new machine.
A download from GitHub ran at about twenty kilobytes a second, while another file from GitHub came at eight megabytes a second.
The runner keeps such a connection until the limit of the whole transfer.
Where: `adapterCache.fetch` in `src/runner/internal/agents/adapter.go`.
A repair would open a new connection when the speed stays below a lower limit for some seconds.

## 2689. The server's refusal of a plan exit can end the turn while a lowering waits

Found on 2026-12-25 by reading the code, and not seen in a run.
The server judges a request by the lowered level as soon as the lowering waits, but the runner keeps the higher level until the command `SetLevel` reaches it.
A Claude Code agent can ask to leave its plan mode in that time.
The server then denies the request, and the runner cannot tell this denial from the owner's own.
When the denial reaches the runner before `SetLevel`, the runner sends the option `reject`, the adapter ends the turn as cancelled, and the report in the plan is lost.
Where: `ApplyRequestAsked` in `src/server/internal/requests/apply.go`, and `answerRequest` in `src/runner/internal/agents/requests.go`.
A repair would say in the command `AnswerRequest` that the level refused the request, or send it after the lowering is applied.

## 2691. A very late explorer report can bring the lead a second message

Found on 2026-12-25 in the review of issue 2690. State: open, and rare.
An explorer submits its report, and the call is delayed on its way to the server.
The explorer ends the same turn with the same report as text, and a later turn then gives another answer.
The delayed call arrives after that, and the lead gets a second message about the report.
No text is lost, because `read_worker` then returns the report and the later answer.
Every deployment mode behaves in the same way.
What must hold: the lead hears of one report once, whichever turn answered last.

## 2693. The whole import tests still fail intermittently under load on SQLite

Found on 2026-12-25 while checking issue 2692 with six tests at a time under the race detector.
A review on 2026-12-26 measured 48 import cases and separated several causes.
Two paths in `src/server/internal/link/stream_write.go` can still end a healthy runner stream on a very slow disk.
The first is a claim or a send that takes longer than two seconds after it holds the writer, its commit included.
The second is the check of the server's identity after a wait, when that read takes longer than two seconds.
No work is lost: the runner connects again, and its receipts stop a command that is sent again from running twice.
In `TestImportDiscoverySettlesItsExplorers` the products part stayed pending in one of six rounds.
A notice that reaches the lead after the test clears its notices gives the same picture, so this is probably a fault of the test: its lead never ends its turn, and the end of a turn settles the part.
The state of the natural failure was not recorded.
One timeout of `TestImportAsksNothingBeforeItsMap` while it waited for `RepositorySetup` was not seen again.
With 150 milliseconds added to every commit, the second database connection of `TestWholeImport` cannot get the writer in five seconds.
With 300 milliseconds, the creation of a join token fails as well, and a person can repeat it.

## 2694. A held start test failed once at the history of the runner

Found on 2026-12-26 in a run of `TestSprintFiveHeldStarts` beside six other tests.
The case `HandedRunnerBehind` read another number of the last event from the server than the one it had saved before the cut of the link.
Five runs side by side passed directly afterwards.
A report of the runner that arrives between the reading and the cut would give this picture, but this was not proved.

## 2698. The model of an agent that Models chose cannot be changed

Found on 2026-12-26 while an import lead was working. State: open.
The message box of a lead shows its model and effort, and both menus are disabled.
The heading of the menu says that a model applies from the next turn, as decided on 2026-12-02.
Since 2026-12-08 the server refuses `SetAgentChoices` for every agent that has a saved model selection, and the website disables the menus for the same agents.
Every lead whose model comes from Models has such a selection, so the menus are disabled while it works and while it is idle.
The screen does not say why.
Every deployment mode behaves in the same way.
What must hold: the owner can choose another model and effort of the same harness at any time, and the choice applies from the next turn of the agent.
The current turn continues without an interruption.
The choice applies to this agent only, and Models and the other agents keep their settings.
The agent keeps the choice when it is stopped and resumed.
The machine and the account must offer the chosen model, and the checks of a start still apply to it.
Another harness needs a new session and is not part of this issue.
Where: `setAgentChoicesAndSignIn` in `src/server/internal/agents/agent_choices.go`; `resolveResumeModels` in `src/server/internal/agents/model_resume.go`; `readOnly` of `agentChoiceMenus` in `src/client/ui/src/server/agent-records.ts`.

## 2699. A lead cannot give one task to another connected machine

Found on 2026-12-26 by reading the code. State: open.
A person who connects a second computer expects the builders of a project to use it, for example a Mac that builds the disk image of the desktop application.
The setting "Runs on" of a project moves all new agents to one machine, and that machine needs its own folder of the repository.
The tool `start_worker` has no machine, so a lead cannot send a single builder to the Mac while the others stay on the server.
A test suite can already ask for macOS and for a tool such as `xcodebuild`, and then a connected Mac runs it.
The files that such a run makes do not come back, so a finished disk image stays on the Mac.
It was not checked whether the confinement of a test run on macOS lets the packaging make a disk image.
In the personal mode one computer does all the work, so this concerns a server with more than one connected machine.
What must hold: a lead sees the connected machines of its repository with their systems and tools, and can start a builder on the one that a task needs.
The machine gets the commit of the task when it has no folder of the repository.
The result, such as a disk image, reaches the owner from the website.
The permission level, the approval of the machine and its limit of agents apply as on every other machine.
Where: `StartWorker` in `src/server/internal/agents/workers.go`; `StartWorkerRequest` in `src/contracts/proto/lgtm/link/v1/tools.proto`; `src/server/internal/testruns/legs.go`.

## 2703. The usage of describing agents can reach the wrong job or no job

Found on 2026-12-26 in a review of issue 2695. State: open.
A job of the architecture map counts tokens while its dedicated agent has a turn that belongs to the job.
The describing agents of the same job have lifetimes of their own, so the two do not match.
When the person cancels a job after the turn of the dedicated agent ended, the last tokens of a stopped describing agent are not added to the job.
When only describing agents worked on a retry, the next question to the dedicated agent is charged to the retry, although the job is over.
The usage history of the accounts holds every token in both cases, so only the cost that the job shows is wrong.
What must hold: a job counts the turns of the dedicated agent that the job asked for, and every turn of its describing agents, also when the report comes after the end of the job.
A proposal is to record the turns of the dedicated agent for the job apart from the describing agents.
Every deployment mode behaves in the same way.
Where: `closeJob` in `src/server/internal/architecture/jobs.go`; the usage of a share in `src/server/internal/architecture/shares.go`; the end of a turn in `src/server/internal/architecture/tools.go`.

## 2704. The reminder for an unfiled task has two small gaps

Found on 2026-12-26 in a review of issue 2701. State: open.
The first gap exists only with SQLite.
When a review returns a task and the worker ends the new round without any output, no reminder comes.
The time of the task event is taken from the clock there, so it is slightly later than the start of the turn in the same write.
A round with any output works on both databases.
The second gap follows a change of the team lead.
The notice reaches the new lead of the sprint, but `read_worker` and `stop_worker` accept only the lead that started the worker.
The new lead hears of the task and cannot act on the worker itself.
The second gap was found by reading and was not run.
What must hold: every returned task gets its reminder on both databases, and the lead that receives the notice can read and stop the worker.
Every deployment mode has the second gap, and personal mode with SQLite has the first.
Where: `addEvent` in `src/server/internal/board`; `WorkerOf` in `src/server/internal/agents/workers.go`; `src/server/internal/agents/unfiled.go`.

## 2705. A managed preview can start a component that Extras leave out

Found on 2026-12-26 in a review of the import approval. State: open.
The tool `start_import_preview` takes the path of a component and a command that starts the application.
The server checks that the user interface of the named component is set to Now and that the owner permits previews.
The runner then starts the command in the checkout, and it does not check which component the command starts.
A call that names one component on Now can therefore start another component that the owner set to Skip.
A review confirmed this on the runner with two components.
A command that an agent runs in its own shell has the same limit, because only the permission level and its requests apply to it.
Every deployment mode behaves in the same way.
What must hold: a managed preview runs only the application of the component that it names, and that component has the owner's permission.
Another component needs its own call, and Studio refuses it unless its user interface is set to Now.
Where: `StartImportPreview` in `src/server/internal/previews/import.go`; `Refusal` in `src/server/internal/importscope/permission.go`; the start of the command in `src/runner/internal/previews/run.go`.

## 2706. The lead can still propose a requirement after the import has left its phase Import

Found on 2026-12-26 in the work on issue 2700. State: open.
During the delivery of an import the server accepts a new proposal of the lead.
The owner can then neither accept nor drop it, because both answers say that the import is already complete.
The page can say that it waits for the owner, although no answer is possible.
A proposal that is still open when the delivery starts has the same end.
What must hold: the server refuses a proposal after the phase Import, and a proposal that is open at the start of the delivery gets a clear end.
Every deployment mode behaves in the same way.
Where: the tools of the end result in `src/server/internal/board/end_result.go`; the phases of an import in `src/server/internal/board/import.go`.

## 2707. Studio checks a sign-in once on each machine and keeps a state for each

Found on 2026-12-26 while the wording of the sign-in states became general. State: open.
A text names a machine only when the matter belongs to that machine, decided on 2026-12-26.
The server holds every sign-in and gives it to the runners.
The check that a sign-in works still runs in the harness on each machine, and Studio keeps its answer for each machine.
A new machine therefore starts with an unknown state for an account that already works elsewhere.
An answer such as "refused" is about the account, but Studio shows it only where the check ran.
Some answers belong to one machine, such as a harness that is missing or cannot start.
What must hold: an account has one state in Studio, and a machine shows a state of its own only for a fault of that machine.
Every deployment mode behaves in the same way, and the personal mode has only one machine.
Where: `StartStanding` in `src/server/internal/signins/choice.go`; `readStanding` in `src/client/ui/src/server/sign-in-standing.ts`.

## 2710. The path check of an import can use an older base than its delivery

Found on 2026-12-26 in a review. State: open. Priority: P2.
GitHub merges a first delivery together with commits of the owner, and the owner then returns the import to work twice before the second pull request merges.
The second return leaves `refresh_base` empty, so the check starts at the first source commit and reports the files of the owner.
Every completed task is then refused, although the delivery would accept the history.
A local import that ended as partial and resumes after an unrelated commit of the owner probably has the same mismatch in the other direction.
What must hold: the check, the brief and the delivery of an import always use the same base.
Every deployment mode with GitHub is affected by the first case.
Where: `returnToImport` in `src/server/internal/board/import_previews.go`; `src/server/internal/board/import_prompts.go`.

## 2720. The comparison of imported states knows only the letters of Chromium on Linux

Found on 2026-12-26 while issue 2713 was fixed. State: open. Priority: P2.
The editor draws letters, edges and borders with the rules that were measured in Chromium on Linux.
A runner on macOS captures with another drawing of letters, and nobody has measured the difference.
An import whose preview runs on a Mac can therefore show many states for review whose drawing is right.
What must hold: a faithful capture passes on every system on which a runner can capture.
Every deployment mode behaves in the same way.
Where: `deploy/openpencil-tools/ui-render.mjs`; `tools/ui-capture/lib/capture.js`; `tools/ui-capture/fidelity.test.mjs`.

## 2721. A few properties of a web page have no true equal in the drawing

Found on 2026-12-26 while issue 2713 was fixed. State: open. Priority: P3.
The drawing takes the nearest shape for them, their placement still passes, and the lead decides on the visible difference:

- Text in a font of the machine, which the page does not load, is drawn in another font.
- A strikethrough has the thickness that the font names, so from about 20 pixels of letter size on it is thinner than in the browser.
- A soft shadow with a spread on a box without an opaque background loses its spread.
- A text that is a component property and runs over several lines beside other elements is drawn as one block.
- The controls that the browser paints itself and backgrounds that need a picture cannot be edited as shapes.
  Since 2026-12-28, the capture draws supported linear and radial gradients as editable fills on the frame.
  A background with a repeated pattern or a hard colour stop still needs a picture.
  The answer of the check names each of them with its share of the visible area.
  A state that is a picture for 90 percent or more goes to the lead.
- A box of `::before` or `::after` that changes its neighbours when it becomes an element is left out of the drawing.

What must hold: each of them is either drawn truly or named to the lead as a known difference.
Every deployment mode behaves in the same way.
Where: `tools/ui-capture/lib/capture.js`; `deploy/openpencil-tools/jsx.mjs`; `deploy/openpencil-tools/ui-render.mjs`.

## 2722. A screen of two interfaces can shift the whole percentage of an import

Found on 2026-12-26 in the review of issue 2718. State: open. Priority: P3.
A screen can belong to two selected interfaces, and it counts once in the whole import.
The whole percentage takes such a screen out of the second row, but it keeps the finished tasks of the first interface for the rest of that row.
With ten screens, of which two were shared, it showed 12% and fell to 7% when the second shared screen was declared.
Each row still shows its own counts, and 100% still needs every check to pass.
What must hold: the tasks of a sprint count only for the screens that the sprint owns.
The behaviour is the same in every deployment mode.
Where: `src/client/ui/src/screens/import-center/progress-model.ts`; `src/client/ui/src/screens/import-center/progress-scope.ts`; `src/server/internal/board/import_progress_built.go`.

## 2723. The share of pictures in an imported drawing is measured by boxes

Found on 2026-12-26 in the review of issue 2713. State: open. Priority: P2.
The check of an imported state names each layer that is only a picture, with its share of the visible area.
It subtracts the whole box of every child, also of an invisible child, and it counts the border of a gradient as part of the picture.
A gradient with an invisible overlay therefore reported 0%, although every visible pixel came from the picture.
A gradient button reported 84% instead of 96%, so the state passed without a decision of the lead.
The drawing looks right in these cases, but the lead does not learn that the layer cannot be edited as a shape.
What must hold: the share follows the visible pixels, and the limit of 90% applies before rounding.
Every deployment mode behaves in the same way.
Where: `tools/ui-capture/studio.mjs`.

## 2726. A few rare sequences still leave a preview running or repeat an action

Found on 2026-12-26 in the review of issue 2724. State: open. Priority: P2.
None of them was observed in use. The review read the code.
A worktree that a person swaps for another clean one while its preview stops can be removed in its place.
A preview that a person started stays when its import ends while the runner is away for more than two minutes.
A queued start can reach the runner after its project was archived.
A full report queue delays the end of a preview, and the removal of its folder then times out.
Two archives at once can wait for each other, and the database then refuses one of them.
A preview whose record could not be saved is not found again after a crash of the runner.
Parallel tests of the previews can also pick the same free port, and then one of them fails.
What must hold: a preview ends with its owner in each of these sequences, and only its own folder is removed.
Every deployment mode behaves in the same way.
Where: `src/runner/internal/previews/run.go`; `src/runner/internal/agents/worktree.go`; `src/server/internal/previews/service.go`; `src/server/internal/projects/project_settings.go`.

## 2727. Adding a repository makes the person know its machine and its folder

Found on 2026-12-26 in real use. State: open. Priority: P2. The owner wants a redesign of this step later, so no change is made now.
The step to add a repository works on one chosen machine at a time.
It lists only repositories in folders that the person names or picks on that machine.
A person who does not remember the machine or the path cannot find a repository there.
The step also does not say clearly which branch Studio will treat as the main branch, so a checkout on another branch is a surprise afterwards.
What must hold: a person finds a repository by its name across all connected machines, and sees its machine, its folder and its main branch before adding it.
An idea is to search every connected machine at once.
That idea changes the decision of 2026-12-07 that Studio scans no folder that nobody named, so the redesign has to settle it first.
The redesign starts with a picture for the owner.
The deployment modes differ only in the number of machines, and personal mode usually has one.
Where: `src/client/ui/src/screens/setup.tsx`; `src/client/ui/src/server/folders.ts`; `ScanFolders` and `ListFolders` in `src/contracts/proto/lgtm/v1/projects.proto`.

## 2728. Harnesses can only be updated one at a time

Found on 2026-12-26 in real use. State: open. Priority: P2. This is a note for later, and no change is made now.
The Harnesses page has an Update button on each harness.
That button updates one harness on one machine, and the dialog asks for the machine when several have it.
A person with several harnesses on several machines has to repeat the same steps for each pair.
The button also appears whenever the harness is installed, because the page does not compare the installed version with the one Studio would install.
What must hold: one "Update all" button updates every harness that Studio can update, on every connected machine.
The person sees the progress and the result for each harness and machine, and one failure does not stop the others.
The new button starts with a picture for the owner.
OpenCode is left out, because its button changes the local model's settings and does not update the program.
The deployment modes differ only in the number of machines, and personal mode usually has one.
Where: `canUpdate` and `InstallHarnessDialog` in `src/client/ui/src/harnesses.tsx`; `InstallHarness` in `src/contracts/proto/lgtm/v1/harness_settings.proto`.

## 2729. No overall chat starts on a Mac

Found on 2026-12-26 in real use. State: fixed on the branch, and open until it is confirmed in the app. Priority: P1.
An overall chat reads only a fixed list of paths.
That list left out the names in the root folder, and macOS 26 stops every program that cannot read them.
The check of the account runs in the same sandbox, so the chat ended with "account_unreadable" although the sign-in worked.
Codex and the Architecture chat were affected in the same way.
Claude Code also needed a temporary folder that such a chat can write.
The two tests that show this fault were never run on a Mac.
What must hold: an overall chat starts with each harness on macOS, and still reads nothing outside its own list.
Only a runner on macOS is affected, in every deployment mode.
Where: `src/runner/internal/sandbox/seatbelt_darwin.go`; `src/runner/internal/sandbox/global_chat_darwin_test.go`.

## 2730. A harness that dies during the account check is shown as an account problem

Found on 2026-12-26 with issue 2729. State: open. Priority: P2.
The account check drops the reason when the harness program ends before it answers.
The person then reads that the account changed or could not be read, and looks for the fault in the sign-in.
What must hold: a program that did not start or that died is named as that, and only a real answer about the account is shown as an account problem.
Every deployment mode behaves in the same way.
Where: `readAccount` and `checkStartAccount` in `src/runner/internal/agents/usage.go`; `src/client/ui/src/screens/chat.tsx`.

## 2736. A later part of the mockup record repeats the review of an accepted import sprint

Found on 2026-12-27 while issue 2735 was fixed. State: open. Priority: P3.
A requirement can combine a check of the shared drawing with a count of screens or components, or with a named screen.
When another team records its part of the mockups later, the accepted sprint counts as outdated and goes back to its review.
The team has nothing to repair, and each affected sprint costs one more independent review.
It ends after the last part of the record.
When only one vendor is signed in, that review can ask the owner for the permission again.
What must hold: a review belongs to the screens and demos of its own sprint, and it stays valid while their content stays the same.
The content of the demo files is not stored today, so the correction probably needs a migration in both databases.
Every deployment mode behaves in the same way.
Where: `src/server/internal/board/import_freshness.go`; `src/server/internal/board/import_evidence.go`.

## 2737. A count of screens sends a team back while other teams have not recorded theirs

Found on 2026-12-27 by reading the code while issue 2735 was fixed. State: open. Priority: P3.
A requirement can combine shared components with a minimum count of screens, although the screens belong to other teams.
When its review comes before those teams recorded their screens, the count is not reached and the sprint returns to its team.
The team can only wait for the others or record their screens itself.
A requirement without a count is not affected.
What must hold: a missing screen that another open sprint names is no finding against a team that only counts it.
Every deployment mode behaves in the same way.
Where: `validateImportRecords` in `src/server/internal/board/import_evidence.go`.

## 2738. A shared component that a team lists but never records is not noticed

Found on 2026-12-27 by the review of issue 2735. State: open. Priority: P3.
A team can list its shared components on a `Components:` line of its inventory.
Its review compares that list with the mockup record only when the requirement has the check for standalone components.
With the check for linked components, a listed component that is missing from the record passes without a finding.
This was already so before issue 2735 was corrected.
What must hold: the review names each listed component that the record does not hold.
The line can hold free text in this case, so the correction must not demand a record for ordinary words.
Every deployment mode behaves in the same way.
Where: `src/server/internal/board/import_execution.go`, in the function that compares the inventory.

## 2739. A hosting machine that is approved but can never connect has no way out on the screen

Found on 2026-12-27 by the review of the first start of a machine. State: open. Priority: P3.
A runner can fail on its own disk after the server accepted its join and before it saved its identity.
Such a machine waits for approval, and a person can approve it although its runner is gone.
A worker in this state offers Remove after a minute.
The machine that hosts the server does not, because its removal would strand a runner that works.
What must hold: a hosting machine whose runner never connected can be joined again.
Personal mode approves its runner itself, so only a server installation is affected.
Where: `src/client/ui/src/screens/service.tsx` and `src/server/internal/machines/join.go`.

## 2740. An import cannot review its work on a machine with one place beside its leads

Found on 2026-12-27 by the review of the number of agents in an import. State: open. Priority: P3.
A builder keeps its place on the machine while its task is in review.
When the leads and this builder fill the machine, the reviewer waits until a lead stops the builder.
Two team leads and the Import lead reach this state on a machine with four places.
The limit of a machine follows from its memory, and a machine with eight gigabytes has about sixty places.
The case therefore needs a limit that the owner set to four or less, or other agents that fill the machine.
What must hold: an import moves on by itself on each machine that can hold its leads and one more agent, or Studio says that the machine is too small before the import starts.
Every deployment mode behaves in the same way.
Where: `src/server/internal/agents/workers.go`, in the function `importBuilds`.

## 2741. A stall is shown to the owner as a question, again and again

Found on 2026-12-27 while Studio imported its own repository. State: open. Priority: P1. The owner corrects this inside Studio after the import.
The owner decided on 2026-12-28 that a stall is not a question, and that several stalls never appear as several questions in a chat.

### What happened

The import had 36 questions up to 2026-12-28, and 31 of them were stall notices.
Each one appeared in the chat of the Import lead as a question with a field for an answer, although it asked nothing.
Up to five were open at the same time.
Nobody had to answer any of them. Twenty-five closed by themselves.

| Cause in the notice | Notices | Pieces of work |
|---|---|---|
| The agent did not file a result. | 12 | 2 |
| The lead is idle and the sprint is unfinished. | 11 | 1 |
| The review has no reviewer. | 7 | 7 |
| The agent stopped before filing a result. | 1 | 1 |

### Causes

1. **A stall is sent as a question.** `recoverWork` in `src/server/internal/agents/recovery.go` calls `AskOwner` in its last step, in the name of the project lead. The website cannot tell this request from a real question.
2. **The same stall comes back as a new question.** `superviseWork` ends a recovery as soon as its work is not stalled for one sweep, for example while the lead reads a message. This closes the question. The budget in `work_recovery_budgets` remembers that the stall was reported, so the next recovery goes directly to the step `askOwner`, and a new question appears about a minute later. A restart of Studio has the same effect.
3. **Studio does not know about waits on purpose.** A lead that waits for another team, or holds a review back, says so only in messages. `recoveryWait` knows requests, usage limits, running tests and handed-over lists, and it does not know such a wait.
4. **Studio does not know about a pause.** Issue 2756 describes the pause as a state of Studio.
5. **Each piece of work reports for itself.** One cause, such as a pause, stalls several tasks and sprints, and each one asks separately.
6. **It is early.** The steps follow each other after one minute and then two minutes, so the owner is asked about five minutes after the first sweep.

### What must hold

1. A stall never creates a request of the kind question, and it has no field for an answer.
2. A project shows at most one stall notice. The notice lists every stalled piece of work and changes in place when one is added or moves again.
3. The notice stands outside the conversation. It does not push the messages away and it does not cover the message field.
4. The same stall of the same piece of work is announced once. A short movement or a restart of Studio does not announce it again. A new announcement needs real progress in between, as `progress` in `recovery.go` measures it.
5. A lead can record that a sprint, a task or a review waits, with the reason and the task or sprint that it waits for. Studio wakes nobody and announces nothing while that work moves.
6. When the awaited work stalls too, only the awaited work is announced.
7. A pause announces nothing, and neither does finished work (issue 2756).
8. The notice appears only when a person can do something, and it says what that is. Otherwise Studio keeps trying and writes the stall to its records.
9. A real question of a lead stays visible while stalls are open.

### Standard actions of the notice

A stall has known causes, so the notice offers fixed actions and no free text.
This list is a proposal, and the owner decides about it with the picture.

| Cause | Action |
|---|---|
| A review has no reviewer | Start a reviewer |
| An agent stopped or did not file a result | Start a new agent for the task |
| A lead is idle and its sprint is unfinished | Wake the lead |
| Any cause | Let it wait, until the work moves or until the person ends the wait |

### Steps

1. Draw the notice for one stall and for five stalls, in both themes, and show it to the owner. The wording and the buttons need approval before they are built.
2. Give a stall a record of its own in place of the request. `work_recoveries` in `src/server/internal/agents/migrations/0058_work_recovery.sql` holds a `request_id` today. The contract change starts in `src/contracts/proto/lgtm/v1/`.
3. Replace the step `askOwner` in `recoverWork` with that record, and keep it while the work moves only for a short time.
4. Add the recorded wait to `recoveryWait`, and a tool with which a lead records and ends a wait. State the tool in the instructions of the leads.
5. Show one notice for each project on the website, and one entry on the bell. The questions are drawn by `src/client/ui/src/screens/questions.tsx` and `src/client/ui/src/thread.tsx`.
6. Remove `CloseRecovery` in `src/server/internal/requests/close.go` when nothing uses it. Nothing has shipped, so no old notice has to be converted.

### Tests

`src/server/internal/requests/recovery_test.go` and `src/server/internal/agents/stall_watch_test.go` cover the detector today.
Each new test runs on PostgreSQL and on SQLite.

1. Five stalled pieces of work give one notice with five entries and no request.
2. A lead that works for one sweep and becomes idle again gives no second announcement.
3. A restart of the server gives no second announcement.
4. A sprint with a recorded wait gives no notice while the awaited sprint moves, and one notice at the awaited sprint when that one stalls.
5. A paused import gives no notice.
6. A stall that no agent can solve reaches the owner once, with its action, and the action works.
7. A real question stays visible above the message field while the notice is open.

Every deployment mode behaves in the same way.
Related issues: 2756 for the pause, 2749 for a finished team, and the feature for work that heals by itself in [the feature list](features.md).

## 2742. One shared preview page holds back every screen team of an import

Found on 2026-12-27 while Studio imported its own repository. State: open. Priority: P2.
The three screen teams had 28 tasks ready, and none could start before the shared preview page passed its review.
The page took 41 minutes, with one builder or one reviewer at work at a time, although the owner had allowed ten agents.
Its first task held the whole page: the build, the sample records, the frames, the desktop stand-in and the missing-data report.
What must hold: the shared part that other teams need is the smallest first task, and the rest of it follows while the teams already build.
Every deployment mode behaves in the same way.
Where: `src/server/internal/teams/roles/shipped/import-lead.md` and the briefs of the import's teams in `src/server/internal/board/`.

## 2743. The installation of packages stops without progress in a builder's own worktree

Found on 2026-12-27 while Studio imported its own repository. State: open. Priority: P2. The cause is not known.
A builder ran `pnpm install --frozen-lockfile --ignore-scripts --ignore-pnpmfile` for the website in its own worktree.
The command stayed at "Verifying lockfile against supply-chain policies (206 entries)" for about ten minutes, and the builder ended it.
The team then worked in the shared checkout of its lead, so builders of one team shared one folder.
To check first: whether the sandbox of a builder lets this step reach the package registry.
What must hold: the installation finishes in a builder's own worktree, or it fails within a short time with its reason.
Every deployment mode behaves in the same way.
Where: the sandbox of an agent in `src/runner/internal/sandbox/`.

## 2744. An import puts its previews into a fixed folder that the repository may not have

Found on 2026-12-27 while Studio imported its own repository. State: open. Priority: P3.
Every import may write its preview pages only to `src/frontend/mockups/`, `design/` and `docs/`.
The website of this repository lives in `src/client/ui/`, so the import creates a new folder `src/frontend/` for its previews.
What must hold: the folder of the previews follows the layout of the imported repository, and the teams, the checks and the pages read it from one place.
Every deployment mode behaves in the same way.
Where: `deliveryFolders` in `src/contracts/importpaths/delivery.go`.

## 2745. A board card says "0 of 7 verified" without saying what is counted

Found on 2026-12-27 while Studio imported its own repository. State: open. Priority: P2.
A card of the board shows the finished tasks, such as "3/9", and below it "0 of 7 verified".
The second number counts the requirements of the deliverable, not its tasks.
In the list of tasks, the same words count the requirements of one task, such as "9 of 9 verified".
A person who opens the card therefore expects the two numbers to agree, and they never do.
The number of a deliverable also stays at zero until its final review, so a deliverable with much finished work looks untouched.
What must hold: each number names what it counts, and a deliverable that is still being built does not look as if its checks had failed.
The new wording needs a picture that the owner approves before it is built.
Every deployment mode behaves in the same way.
Where: `count` and `AcceptanceLink` in `src/client/ui/src/screens/acceptance.tsx`, their use on the card in `src/client/ui/src/screens/project.tsx`, and the text `acceptance.progress`.

## 2746. The message "Review deliverables" stays in the chat of the Import lead for the whole import

Found by the owner on 2026-12-27 during an import. State: open. Priority: P3. It needs a redesign.
When the deliverables are ready, a green box with the button Review deliverables appears under the conversation.
It stays there until the import ends, although it is news only for a short time.
On 2026-12-27 the owner decided to hide the box, and it no longer appears in the chat.
The tab Deliverables and the pages of the Import center lead to the deliverables meanwhile.
What must hold: the box goes away after a short time, and the deliverables stay easy to reach from the chat.
How the button is shown is to be designed again, together with issue 2747.
The new design needs a picture that the owner approves before it is built.
Every deployment mode behaves in the same way.
Where: `src/client/ui/src/screens/chat.tsx`, and `ReviewDeliverables` in `src/client/ui/src/screens/import-center/review-deliverables.tsx`.

## 2747. The Import step of the Import center needs a redesign of its progress bar and its button

Found by the owner on 2026-12-27 during an import. State: open. Priority: P2. It needs a redesign.
The step begins with a card that holds one long bar over the whole width.
The button Review deliverables stands alone in a row under this card, without a relation to anything beside it.
The bar joins interface work, tests that ran and other tasks into one percentage, so a person cannot tell what it measures.
Its text, "of interface work, tests run and other tasks done", stands beside a second count, such as "0 of 9 extras done", and the two do not agree.
What must hold: a person sees at one look what is done, what runs now and what comes next, and each number says what it counts.
The button has a fixed place that belongs to the design of the page.
The new design needs a picture that the owner approves before it is built.
Every deployment mode behaves in the same way.
Where: `ProgressStep` and `OverallCard` in `src/client/ui/src/screens/import-center/progress.tsx`, `summary` in `progress-model.ts` beside it, and `src/client/ui/src/css/import-progress.css`.

## 2749. A team lead that finished its deliverable is shown as "stopped"

Found on 2026-12-27 during an import. State: open. Priority: P3.
Studio closes a team that was idle for 60 minutes and has no open task.
Its lead is then shown as stopped, which reads as a fault although the deliverable is done.
What must hold: a person sees that the team finished its work.
The new wording needs the approval of the owner before it is built.
Every deployment mode behaves in the same way.
Where: `watchIdleTeams` in `src/server/internal/agents/stall_watch.go`, and the state of an agent on the website.

## 2750. An import cannot record a screen of the desktop application as a screen

Found on 2026-12-27 during an import. State: open. Priority: P3.
Studio counts a screen as captured only through a web address.
The launch, log and failure pages of the desktop application have no address, so the import had to count them as components.
The owner had to decide about this change without a clear explanation of its effect.
What must hold: a screen without an address can be captured, checked and counted as a screen.
Every deployment mode behaves in the same way.
Where: the inventory and the captures of an import in `src/server/internal/`.

## 2751. The limit of agents counts the whole import and not each team

Found on 2026-12-27 during an import. State: open. Priority: P2. It needs a decision of the owner.
The number "Agents side by side" in Extras limits the builders and reviewers of all teams of an import together.
The five teams of one import shared ten places, so a team stopped its builders to give places to another team.
The owner expected one limit for each team and one limit for each machine.
The workflow has a limit for a whole run and for each role in it, and a machine has its own limit, but no team has one.
What must hold: the limits that a person sets are the limits that apply, and each one says what it counts.
Every deployment mode behaves in the same way.
Where: `importFull` in `src/server/internal/agents/workers.go`, `src/server/internal/importscope/extras.go`, and `src/server/internal/workflow/limits.go`.

## 2755. The number of components to draw jumps during an import, and it counts states

Found by the owner on 2026-12-27 during an import. State: open. Priority: P2.
The page first named about 100 components, and later 553.
The team lead registers its components in parts, and Studio counts only what is registered.
The team had listed 538 states about half an hour before Studio knew them all.
The number also counts every state of a component, so 51 components appear as 553.
One component alone has 90 states, one for each role, state and size.
What must hold: the total is known before the drawing starts, or the page says that it is still growing.
The page tells components from their states.
A team lists a combination of states only when it looks different in a way that matters.
The new texts need the approval of the owner before they are built.
Every deployment mode behaves in the same way.
Where: `src/server/internal/mockups/ui_inventory.go`, `src/client/ui/src/screens/import-center/progress-model.ts`, and the brief in `src/server/internal/board/import_prompts.go`.

## 2756. A paused import and finished work are reported as stalled or stopped

Found by the owner on 2026-12-27 during an import. State: open. Priority: P1.
The owner asked the Import lead to pause the import for an update of Studio.
The lead told its teams to save their work and to wait.
Studio does not know this pause, because it exists only in the messages of the agents.
It therefore reports the waiting reviews of the paused teams as stalled, and it asks the owner about them.
A team whose deliverable is finished is shown as stopped (issue 2749).
What must hold: work counts as stalled only when it should move and does not.
Paused work is shown as paused, and it causes no notice.
Finished work is shown as finished, and it causes no notice.
Work that waits for a place, for another team or for a decision is shown as waiting, and it names what it waits for (issue 2741).
On 2026-12-28 a second pause of about 15 minutes gave the owner five such notices, and issue 2741 describes how a notice is to look.
The pause of an import is a state of Studio, which a person sets and ends, and it stops new starts.
A team that waits because of a pause stays open.
Today Studio closes each team that was quiet for 60 minutes, so a longer pause ends the teams one after another.
A list of drawings that an agent has handed over waits during a pause too, and today only a stop of the agent holds it.
The new wording and the control need the approval of the owner before they are built.
Every deployment mode behaves in the same way.
Where: `src/server/internal/agents/stall_watch.go`, `src/server/internal/teams/stall.go`, and the state of an import in `src/server/internal/board/`.

## 2758. A wrapped label is refused when one of its lines is only a picture character

Found in a review on 2026-12-27. State: open. Priority: P3.
A label can wrap onto two lines, and one of these lines can hold only a character that is drawn as a picture, such as an emoji.
The capture then gives the text property of the label to the next text of the component.
The import refuses to draw this component and names the property, so no work is lost and nothing passes wrongly.
An instance that sets a wrapped label with such a character also loses its line breaks.
What must hold: the property belongs to the whole label, whatever its lines hold.
Every deployment mode behaves in the same way.
Where: the text part of `tools/ui-capture/lib/capture.js`, and `renderSpec` in `deploy/openpencil-tools/ui-spec.mjs`.

## 2759. The finished drawing of a large import has about 175,000 layers in one file

Measured on 2026-12-27 with copies of real pages. State: open. Priority: P2.
An imported page has about 430 layers, and an import can have several hundred pages.
At 175,000 layers, one group of 32 pages needs about 132 seconds and 9.2 gigabytes of memory in the design tool's service.
Most of this time goes into opening the file, which no setting of the design tool makes shorter.
Nobody has measured how long a person waits for such a drawing in the design view.
What must hold: a person can open and edit the finished drawing on an ordinary computer.
A possible way is one design page per area, of which only the needed ones are opened.
Every deployment mode behaves in the same way, and personal mode has less memory.
Where: `deploy/openpencil-tools/ui-import.mjs` and `src/server/internal/mockups/ui_drawing.go`.

## 2762. The screens call the first setup of a repository importing, and it should be initializing

Decided on 2026-12-27. State: open. Priority: P3.
The action that brings an existing repository into Studio is called an import today.
The word to use on the screens is initialize: initializing, initialization, and the matching form in each button and heading.
This is a change of the wording only, and the behaviour stays the same.
Most of the texts are in the groups `start_import`, `import_center`, `repository_import` and `mission`.
The titles of the Import project, the Import lead and the Import center, and the messages that the server writes, need the same decision, so that one word is used everywhere.
Three other meanings of the word stay as they are: the import of skills, settings and design files, the imports between modules on the architecture map, and the names in the code.
What must hold: no screen uses both words for the same action, and the new texts are shown to the owner before they go live.
Every deployment mode behaves in the same way.
Where: `src/client/ui/src/texts/en.json`, and the import texts below `src/server/internal`.

## 2764. A repository's architecture page keeps the sidebar and the panels when a person focuses the graph

Found on 2026-12-27 during an import. State: open. Priority: P3.
The action "Focus on the graph" fills the window on a project's architecture page.
On a repository's architecture page the sidebar, the tabs and the agent panel stay visible.
The condition for the focus names a repository's board and leaves its architecture page out.
What must hold: the action fills the window on both pages.
Every deployment mode behaves in the same way.
Where: the constant `focus` in `src/client/ui/src/app.tsx`.

## 2765. Small gaps that remain in the capture and the drawing of an interface

Found on 2026-12-27 in the reviews of the capture tool. State: open. Priority: P3.

- A visible frame that loads late and still shows `about:blank` can pass as loaded, so the drawing can miss its content.
- A canvas that is animated can change between the picture of the page and the picture of the canvas, so the comparison marks it.
- A component whose name the instance does not have is refused, and the message does not say why.
- A redraw of a component that removes one of its layers can stop while instances of the component exist.
- Two imports that draw at the same time use the memory of the editor twice.
  The editor could take one drawing job at a time.
- In a table with shared lines, a cell over two rows takes the colour of the first row's border for its whole height.
- In such a table, a transparent border of a cell does not win over a visible border of its row, although the browser lets it win.
- The time for such a table grows with the square of its rows: 48 rows with six columns took 0.2 seconds, and 96 rows took 0.7 seconds.
- Two lines that cross inside a half transparent group of an icon are darker where they cross.
- A text in a scaled part can sit one pixel higher or lower than in the browser.
- A thick dotted underline has square dots, and the browser draws round ones.
- A dashed border around a group of fields with a heading is drawn as a solid line.
- An icon that refers to a shape elsewhere on the page is drawn empty.
- A picture of more than about eight million pixels that leaves the page is stretched.
- Since 2026-12-28, the capture keeps the visible lines of a single clamped text run and draws its ellipsis.
  A clamped element that contains a `<span>`, `<b>` or `<br>` can still lose the ellipsis.
  The ellipsis can also appear on the wrong side of right-to-left text.
- If redrawing a component adds or removes its ellipsis, pages that already contain a copy fail the placement check until they are captured again.
- A page that adds to the first of two neighbouring texts during the capture shows the addition behind the second one.
- A placed search field that has the focus only on the page lacks the mark that empties it.

What must hold: each of them ends in a right drawing or in a message that names the cause.
Every deployment mode behaves in the same way.
Where: `tools/ui-capture/studio.mjs`, `tools/ui-capture/lib/capture.js` and `deploy/openpencil-tools/ui-import.mjs`.

## 2768. A person's edit of a placed layer goes when the website removes that layer

Found by a review on 2026-12-28. State: open.
A person can change a layer of a placed component in OpenPencil, for example its text.
The website can later remove that layer from the component.
The next import of the component then removes the layer from each page, together with the change of the person.
OpenPencil does the same when a person deletes a layer of a component.
Edits of layers that stay are kept, and the page stays protected.
The previous drawing remains in the history of the repository.
Studio could name such a page before it draws the component again.
Every deployment mode behaves in the same way.

## 2769. A single line can lose the last character before its ellipsis

Found on 2026-12-28 during a replay of the interface capture. State: fixed in the capture and the editor import.
The drawing rounded the available width down to a whole pixel.
This could remove a space and move the ellipsis three pixels to the left.
Always rounding up could show an extra letter.
The capture now measures the end of the visible text before choosing the width.
Every deployment mode uses the same calculation.
The sample named `shortened` in `tools/ui-capture/samples/details.html` checks both cases.

## 2770. Later lines of text can cover a border in a rendered component or copy

Found on 2026-12-28 during a replay of the interface capture. State: fixed in `deploy/openpencil-tools/ui-render.mjs`.
The renderer creates a layer for each line so it can place the letters on a whole pixel row.
It appended each extra line above all the other children, including the border.
It now puts the lines together at the position of the original text in the drawing order.
Every deployment mode uses the same renderer.
The samples named `bordered-lines` and `bordered-placed` check the component, a placed copy and a fresh copy.

## 2771. A change in text length can move the footer of a placed component

Found and fixed on 2026-12-28 during a review of the capture tool.
An ellipsis has its own layer only when the text overflows.
The editor stopped placing the whole copy when that layer appeared or disappeared.
A shorter copy now hides the unused layer.
A longer copy draws the ellipsis at the end of its text property when the component has no layer for it.
The capture keeps the full text, but OpenPencil draws the property value, so the property holds the visible lines.
The samples named `short-copy` and `long-copy` check both directions in the importer shared by all deployment modes.

## 2772. A wider copy can stretch a diagonal or circular gradient

Found and fixed on 2026-12-28 during a review of the capture tool.
The editor stretched the gradient of the original component to fit the copy.
It now uses the gradient measured on the copy, including on frames inside it.
Opaque stops expressed as `color(...)` still need a picture because the editor blends their colours differently.
The samples named `diagonal-copy`, `circular-copy`, `nested-copy` and `mixed` check the same behaviour in all deployment modes.

## 2773. A paragraph can lose lines after the page switches off clamping

Found and fixed on 2026-12-28 during a review of the capture tool.
Chromium keeps the line limit in the computed style even when `display: block` disables it.
The capture now checks the computed display before cutting the text.
An empty last visible line also starts its ellipsis at the beginning of the line.
The samples named `unclamped` and `empty-line` check the capture shared by all deployment modes.
