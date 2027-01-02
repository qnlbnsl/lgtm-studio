# LGTM Studio: problems found

This file lists the problems that are still open.
A problem found while working is added here in the same change that finds it, even if it is not fixed.
Closed entries are kept, word for word, in [issues-closed.md](issues-closed.md).
No entry is ever deleted.

## How this file is kept

A new entry takes the next number after the highest number in this file and in `issues-closed.md` together.
The highest number in use on 2026-12-29 was 2856.
The entries are in number order.
An entry stays in this file while it is open, while it waits for the owner, or while its fix is not verified.
An entry is moved to `issues-closed.md` in a cleanup pass, after its text says where it was fixed.

Each entry uses this shape:

```
<two number signs> <number>. <what is wrong, in one line>

Priority: <P0 to P3>. Area: <area>. It waits for <whom>, when it waits.
Found on <date> by <what>. State: <state>.
<What is wrong now, in two to five sentences.>
What must hold: <the expected behaviour>.
Where: <files, functions or documents>.
```

The priority names the harm for a person who uses Studio, and not the effort of the repair:

- **P0**: it loses work, passes a stop, a limit or a permission, or a person cannot go on.
- **P1**: a person meets it in ordinary use, and it stops an agent or a team, or a screen says something false that leads to a wrong step.
- **P2**: a person meets it in ordinary use, and there is a way around it, or it only costs time or money.
- **P3**: it is rare, small, or only in tests and tools.

A dated note stays in an entry only when it holds a fact that a fixer needs and that the code does not show.
The history of an entry is in Git.

## Overview by priority

This overview was made on 2026-12-28, when every open entry was compared with the code.
Many entries are open because no repair was found in the code, and the fault was not produced again.
A new entry is added to this overview too.

### P0: 0 entries

There is no such entry.

### P1: 2 entries

- 2729, chat: No overall chat starts on a Mac.
- 2829, import: The design file of an import is hard to read and heavy to open.

### P2: 120 entries

- Agents: 1915, 1928, 1935, 2022, 2023, 2026, 2027, 2067, 2088, 2177, 2195, 2518, 2557, 2602, 2699, 2784, 2835.
- Architecture: 2615.
- Chat: 2016, 2074, 2284.
- Design: 2662, 2759, 2768.
- Desktop: 2541, 2814, 2833.
- Git: 2052, 2091.
- Import: 2337, 2501, 2527, 2594, 2597, 2613, 2640, 2643, 2644, 2646, 2647, 2648, 2706, 2710, 2742, 2751, 2755, 2774, 2811, 2812, 2828, 2834, 2844, 2855, 2856.
- Installation: 1646, 2089, 2687, 2688.
- Models: 2141, 2698.
- Previews: 2497, 2665, 2705, 2726, 2805.
- Repositories: 1623, 2046, 2582, 2727.
- Review: 2499, 2571.
- Runner: 1671, 2111, 2131, 2373, 2743.
- Server: 2044.
- Sign in: 1670, 1811, 2068, 2081, 2082, 2154, 2156, 2162, 2173, 2549, 2598, 2614, 2707.
- Teams and board: 2075, 2565, 2610, 2704, 2745, 2773, 2842.
- Tests and actions: 2032, 2127, 2287, 2562, 2573, 2576, 2578.
- Usage: 2076, 2538.
- Voice: 2381, 2471.
- Website: 1902, 1923, 2526, 2592, 2796, 2819, 2820, 2821, 2822.
- Workflows: 1956, 1957, 1966.

### P3: 254 entries

- Agents: 942, 1899, 1929, 1938, 1939, 1940, 1941, 1942, 1953, 1970, 1971, 1972, 1973, 1985, 1986, 1987, 1989, 1996, 1997, 1998, 2008, 2011, 2012, 2013, 2014, 2024, 2025, 2029, 2051, 2057, 2059, 2060, 2061, 2064, 2584, 2616, 2645, 2673, 2674, 2675, 2676, 2677, 2678, 2689, 2691, 2728, 2808, 2839, 2840, 2849, 2850, 2854.
- Architecture: 2306, 2307, 2308, 2309, 2311, 2411, 2415, 2425, 2427, 2435, 2611, 2764.
- Chat: 1916, 1962, 2015, 2035, 2036, 2588.
- Contract: 2003, 2073, 2079, 2080.
- Design: 614, 1626, 2393, 2660, 2666, 2685, 2720, 2721, 2723, 2758, 2765, 2776, 2777, 2778, 2780, 2785, 2789.
- Desktop: 2281, 2282, 2544, 2595.
- Documents: 1632, 2093.
- Git: 1173, 1685, 1976, 1981.
- Import: 2722, 2736, 2737, 2738, 2740, 2744, 2746, 2750, 2790, 2793, 2794, 2795, 2799, 2807, 2823, 2824, 2836, 2837, 2843, 2845, 2847, 2851, 2853.
- Installation: 320, 1653, 1925, 1926, 1927, 1946, 1947, 2039, 2040, 2042, 2063, 2086, 2087, 2106, 2110, 2587, 2739, 2831, 2832.
- Models: 516, 2107, 2142, 2229, 2545, 2589.
- Previews: 1978, 2303, 2585.
- Repositories: 2031, 2047, 2048, 2049, 2050, 2053, 2078.
- Runner: 984, 1827, 1844, 1983, 2045, 2092, 2130, 2208, 2283, 2313, 2570, 2596, 2599, 2620.
- Server: 1633, 1639, 1642, 1717, 1934, 1948, 1961, 1988, 2037, 2649.
- Sign in: 2083, 2090, 2133.
- Teams and board: 1627, 1943, 2017, 2034, 2848.
- Terminal: 1952, 2680.
- Tests and actions: 1840, 1843, 1895, 1933, 1950, 1963, 1964, 1974, 1975, 1984, 2000, 2001, 2002, 2010, 2019, 2020, 2041, 2054, 2065, 2066, 2077, 2094, 2285, 2446, 2489, 2519, 2579, 2580, 2583, 2601, 2693, 2694, 2838, 2846.
- Usage: 1960, 2703.
- Voice: 2472.
- Website: 1630, 1715, 1921, 1930, 2004, 2005, 2006, 2132, 2350, 2762, 2779, 2816, 2817, 2818, 2826, 2830, 2841, 2852.
- Workflows: 1958, 1959, 2537, 2546, 2586, 2603.

### Waits for the owner: 31 entries

- 1173, P3: A finished task is not tied to a tested branch head.
- 1632, P3: Three points of the Go design are open.
- 1633, P3: How the server sees a machine's own certificate waits for the design of a proxy.
- 1962, P3: A fresh session in a sprint-only project records different text from its opening input.
- 2083, P3: Codex device sign-in has no open terminal panel.
- 2087, P3: An enrolled client needs one shared address for server failover.
- 2131, P2: macOS has no enforced limits for agent memory and processor use.
- 2132, P3: Machine details give the same private-network label to different isolation mechanisms.
- 2141, P2: Models has no website controls for grants or fallback history.
- 2303, P3: A remote development preview can depend on a separate service.
- 2425, P3: A squash or a rebase merge hides which task changed a file.
- 2427, P3: A request that the person made in a chat does not appear as what the person asked for.
- 2435, P3: A question to an offline client is not answered from the saved graph.
- 2472, P3: The call no longer shows its warning before it starts.
- 2571, P2: A reviewer with a permission for one start cannot be resumed after the owner quits Studio.
- 2582, P2: Adding a second folder of the same remote repository makes a second repository.
- 2594, P2: An import whose lead cannot start does not offer another harness.
- 2598, P2: A conversation offers Resume while its agent waits for a renewed sign-in.
- 2615, P2: The Architecture pages replace the remembered account when it cannot be used.
- 2645, P3: A scouting builder needs a task even when it can only read.
- 2648, P2: A baseline test run can start before the owner approves work.
- 2666, P3: A new state name that was saved without its earlier name cannot be joined later.
- 2699, P2: A lead cannot give one task to another connected machine.
- 2727, P2: Adding a repository makes the person know its machine and its folder.
- 2728, P3: Harnesses can only be updated one at a time.
- 2745, P2: A board card says "0 of 7 verified" without saying what is counted.
- 2746, P3: The message "Review deliverables" stays in the chat of the Import lead for the whole import.
- 2751, P2: The limit of agents counts the whole import and not each team.
- 2755, P2: The number of components to draw jumps during an import, and it counts states.
- 2762, P3: The screens call the first setup of a repository importing, and it should be initializing.
- 2779, P3: The description of a setup download leaves out OpenCode.

## Entries

## 320. Another local user can hold the website's loopback port while the stack is down

Priority: P3. Area: installation. It waits for the penetration test.
Found on 2026-11-03 while the old client interface was planned. State: open, for the penetration testing sprint.
While the stack is down, another user of the same computer can listen on its loopback port.
A browser then shows that user's page as if it were LGTM Studio.
Hypertext Transfer Protocol Secure (HTTPS) with the server's own certificate would expose such a page, and plain loopback does not.
What must hold: the penetration test decides whether a page on the website's loopback port while the stack is down needs a remedy.
The owner decided on 2026-12-06 that plain HTTP is a normal way to host the product, so a remedy that reaches the website only over HTTPS is withdrawn.
Where: the listen address in `deploy/Caddyfile` and `src/server/internal/config/`.
It does not block the move.

## 516. Grok runs through Cursor only in its Fast mode

Priority: P3. Area: models. It waits for another project.
Found on 2026-11-06 while an advisory board was set up. State: open, an upstream limit.
Cursor's Agent Client Protocol (ACP) mode offers Grok 4.7 only with `fast=true`, and it refuses the model with Fast off.
The owner allows no fast mode of a model, so no Grok agent can run under LGTM Studio.
The design of part 7 keeps fast models away by its rule 39.
What must hold: a Grok agent runs without Fast, or LGTM Studio offers no Grok through Cursor.
Where: `docs/specs/2026-12-02-cursor-gemini-harnesses-design.md`.
It does not block the move.

## 614. The design file lags the website's tokens

Priority: P3. Area: design.
Found on 2026-11-10 while the Design page was built. State: open.
`design/lgtm.fig` has 15 colour variables, and most of the colours it shares with the code were retuned in the code.
It has no type, space, density, shape or motion variables.
Its agent rows show a personal name, against the rule that agents are named by role.
The owner decided on 2026-12-02 that what the website shows is decided, so the file follows the code.
What must hold: the design file holds the website's tokens, and no agent in it has a personal name.
Where: `design/lgtm.fig`, `src/client/ui/src/css/tokens.css`, and `FILE_COLORS` in `src/client/ui/src/screens/design.tsx`.
It does not block the move.

## 942. The delay before a lead's first reply was never measured end to end

Priority: P3. Area: agents. It waits for a check on another computer.
Found on 2026-11-14 by the owner, on the real service. State: open.
The owner's first messages to a Claude Code lead took long enough to look stuck.
On 2026-12-02 the website's share was measured with a loopback server: about 30 milliseconds from the agent's record to the Working row.
The page shows the word Working, a Working row and each tool call while the lead works.
The rest of the delay lies in the client and the harness, and it needs one run with a real Claude Code lead.
What must hold: the time from a sent message to the first visible sign of the answer is measured with a real lead, and a large share of it gets an issue of its own.
Where: the start of a turn in `src/client/internal/runner/`.
It does not block the move.

## 984. The product keeps no raw exchange from the real harness adapter

Priority: P3. Area: runner.
Found on 2026-11-15 while issue 945 was fixed. State: open, narrowed on 2026-12-06.
The signed-in check of Claude Code recorded a real tool call, a permission request and a question.
Selected program transcript records and the matching server request and thread records are kept outside the tracked tree.
The product decodes the adapter's messages and stores the records that the website uses.
The original Agent Client Protocol tool updates, permission and question exchanges, and the native permission hook payload are absent from the retained records.
What must hold: a bounded, redacted recording at the protocol boundaries keeps the original fields and order for those exchanges and can back checks of the pinned adapter.
Where: `src/client/internal/runner/acp_decode.go`, `src/client/internal/runner/acp_wire.go`, `src/client/internal/runner/elicitation.go` and `src/client/internal/runner/native_gate.go`.
It does not block the move.

## 1173. A finished task is not tied to a tested branch head

Priority: P3. Area: git. It waits for the owner.
Found before 2026-11-23, while the old engine's roles were built. State: open.
The Go server accepts a task's finish with an optional commit and checks only that it has the form of a commit hash.
It does not check that the commit is the head of the team's branch with passing checks.
It does not check that a merge leaves out run notes and scratch files.
The role texts ask agents to do both.
What must hold: a task finishes only with a commit that is the tested head of its branch, and a merge holds only product files.
Added on 2026-12-04: the first half is fixed in commit `e784dfb8` on the trial branch. The client names the tree of a finish's commit only when that commit is the head of the worker's checkout (`finishTree` in `src/client/internal/runner/tools_socket.go`), so the server's gate refuses a tested commit that has a later commit above it. The half about a merge that holds only product files is not built, and it waits for the owner's decision.
Where: the finish of a task in `src/server/internal/board/tasks.go`.
It does not block the move.

## 1623. Adding a repository leaves five points open

Priority: P2. Area: repositories.
Found on 2026-11-24 while adding a repository and the terminal's place were drawn. State: open.
The server reaches GitHub with a personal access token in OpenBao, while the owner preferred a GitHub App on 2026-11-24, and the identity "Me" needs that app's user token.
A link alone does not prove that the chosen machine can reach the repository, because a Secure Shell (SSH) link works only where a key is.
The plus of the folded sidebar still adds a project, and the contract has no word for a machine that only runs the server.
A repository on two machines offers one place for a terminal.
What must hold: GitHub is reached the way the owner chose, a link is checked from the chosen machine, and each repository and machine offers its own places.
Where: `src/contracts/proto/lgtm/v1/connections.proto`; `src/client/ui/src/dialogs.tsx` and `app.tsx`.
It does not block the move.

## 1626. A project's screens are not tied to the screens of the main checkout

Priority: P3. Area: design.
Found on 2026-11-24 when "Screens" was added to a repository's Design view. State: open, for part 9 of stage 2.
The sample keeps a project's screens and the repository's screens apart, and nothing says how a merge moves a screen from one list to the other.
"Changing in" matches a screen by its identifier, and the contract has no field that ties the two.
The tools above an open screen wrap to two rows at 1000 by 680 pixels.
What must hold: a project's screen names the screen of the main checkout that it changes, and a merge updates the repository's list.
Where: `src/client/ui/src/screens/mocks.tsx` and `design.tsx`; the Design part of `docs/specs/2026-12-02-rest-of-the-website-design.md`.
It does not block the move.

## 1627. A repository cannot hold sprints and tasks of its own

Priority: P3. Area: teams and board.
Found on 2026-11-24 when identifiers changed to the form "LS-A01-12". State: open, narrowed on 2026-12-06.
The first half is built on 2026-12-05: the server assigns a repository's letters and a project's code once, when it creates the row, in migration `0015_identifiers.sql` of the Projects part.
The web contract carries the stored values for repositories, projects, sprints and tasks, and the website shows them in the project's identifier.
A repository's own sprints and tasks, in the form "LS-12", still have no screen and no place in the contract.
What must hold: a repository can hold sprints and tasks of its own, and their identifiers use the repository's letters and a number.
Added on 2026-12-06: the owner decided on that day that the internal project that holds a repository's agent has the code ZZZ. Since commit `876a3da6`, that project uses up no code of the sequence, so the first project that the owner creates in a repository is A01. Migration `0017_repository_project_code.sql` of the Projects part gives existing internal projects the code ZZZ and renumbers nothing else. It also gives a repository its counter back when the whole allocation went to its internal projects, so that the first project that the owner creates there after the upgrade is A01 (commit `415b1b03`). The board's links of labels accept ZZZ. The merge commit `7f73feea` brought these commits into the trial branch.
Where: `src/contracts/proto/lgtm/v1/work.proto`; `src/server/internal/projects/migrations/0015_identifiers.sql`; the repository's board in `src/client/ui/src/screens/`.
It does not block the move.

## 1630. The list of harnesses and their install recipes live in the website

Priority: P3. Area: website.
Found on 2026-11-24 when the first step of the first run was redrawn. State: open, for parts 6 and 7 of stage 2.
The first run and "Add account" list nine harnesses with install commands that no code runs.
The list belongs to the server, which reads the ACP registry and says what it may install.
Cursor's archive has no checksum and can still be installed.
An account row on the Harnesses page has a coloured left edge and a helper sentence, against the owner's standing rules.
What must hold: the server gives the list of harnesses and their recipes, nothing installs without a checksum, and the rows follow the standing rules.
Where: `src/client/ui/src/screens/auth.tsx` and `service.tsx`; `src/client/ui/src/harnesses.tsx`.
It does not block the move.

## 1632. Three points of the Go design are open

Priority: P3. Area: documents. It waits for the owner.
Found on 2026-11-25 while the design of the Go rewrite was written. State: open.
`WatchMap` and `WatchPreviews` send the whole record or list on each change, while every other `Watch` call sends everything first and then one change at a time.
A client on Windows has no terminal library.
The project has no security document, so nothing tells a person how to report a vulnerability, and the owner writes one when the design has settled.
What must hold: every watch has one shape, the Windows client has a terminal, and a security document exists.
Added on 2026-12-04: the previews watch has the shape of the other watches since commit `d3deafb9` on the trial branch. `WatchPreviews` sends every preview of a place once, and then one saved preview or one removed identifier at a time, each with its feed position. `WatchMap`, the terminal library on Windows and the security document stay open.
Where: `src/contracts/proto/lgtm/v1/map.proto` and `preview.proto`.
It does not block the move.

## 1633. How the server sees a machine's own certificate waits for the design of a proxy

Priority: P3. Area: server. It waits for the owner.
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

Priority: P3. Area: server.
Found on 2026-11-26 while the contract of the Go rewrite was planned. State: open.
A machine keeps the server's signing key and the key of its certificate from the moment it joins.
Nothing replaces either key, so every machine has to join again after a change.
What must hold: the owner can replace either key, and the machines follow without joining again.
Where: `src/server/internal/machines/tokens.go`.
It does not block the move.

## 1642. Two live copies of one machine's state confuse the server

Priority: P3. Area: server.
Found on 2026-11-26 in the third review round of the contract plan. State: open.
If a machine's state folder is copied and both copies run, both send events under the same numbers.
The server's acknowledgement of one copy's report can make the other copy forget a different report.
Nothing detects a second copy.
What must hold: an acknowledgement names the report itself, or the server detects a second copy.
Where: `src/server/internal/link/inbox.go`.
It does not block the move.

## 1646. Limits of the client's installer

Priority: P2. Area: installation.
Found on 2026-11-26 by the second review round of the plan `go-s3-stack-client`. State: open.
The installer cannot join a machine again after a removal, a changed port, a restore or another stack on the same port, so the owner does it by hand.
Two runs at the same time by one user can join twice, and both write the service file.
The installer checks no owner and no mode of the parent folders of the program, the service unit and the launch agent.
What must hold: the installer joins again by itself, runs once at a time, and checks the folders it writes into.
Added on 2026-12-04: two of the three points are fixed in commit `315ebb1b` on the trial branch. The installer takes a lock in the installing user's home folder, so one install or removal runs at a time, and it refuses an installation folder that is a link, belongs to another account or can be written by others. Joining again by itself stays open, and issue 1926 lists the limits of the new lock and of the new folder check.
Where: `deploy/install-client.sh`.
It does not block the move.

## 1653. The macOS installer still needs a reinstall check

Priority: P3. Area: installation. It waits for a check on another computer.
Found on 2026-11-26 by the review of item 3 of the plan `go-s3-stack-client`. State: open, narrowed on 2026-12-06.
On 2026-12-06, an install from the served line joined a Mac, received approval, and came online as a user LaunchAgent.
The process type `Background` may slow the harnesses that the client starts, and `Standard` is the likely choice.
The installer calls `launchctl bootout` and then loads the new launch agent, with no intervening wait for the old one to stop.
A reinstall on a real Mac must verify that the old launch agent stops before its replacement starts and check whether `Background` slows the harnesses.
The installer and launch agent are in `deploy/install-client.sh` and `deploy/dev.lgtmstudio.client.plist`. The installer checks are in `deploy/test/installer.sh`.
It does not block the move.

## 1670. The output filter does not know a Claude Code sign-in in the macOS keychain

Priority: P2. Area: sign in. It waits for the penetration test. It belongs together with 2068.
Found on 2026-11-27 in the second review round of the design for running an agent. State: open, for part 6 of stage 2.
The client's output filter knows the client's own secrets and the sign-in files of Claude Code and Codex in the home folder.
On macOS Claude Code keeps its sign-in in the keychain, which the filter does not read.
An agent that prints that value sends it into the thread on the owner's server.
Part 6 gives the filter every token that the server hands out, but not the owner's own keychain value.
The owner decided on 2026-12-06 that the server supplies every sign-in on macOS. Issue 2068 settles this when built.
What must hold: no sign-in value of a harness leaves the machine.
Where: `runnerSignInSource` in `src/client/internal/app/client.go`; `src/runner/internal/link/filter.go`.
It does not block the move.

## 1671. A harness process that leaves its process group outlives the agent

Priority: P2. Area: runner.
Found on 2026-11-27 while the design for running an agent was rewritten. State: open, for part 12 of stage 2.
The client ends an agent's whole process group, and a process that moves into another group or session is not ended.
The client's service units leave an agent's processes running at a stop, by the survival design, so the service manager does not help.
A process namespace of the agent's own would end such a process on Linux, and macOS has none.
What must hold: ending an agent ends every process it started.
Where: `src/client/internal/runner/guard.go`; `docs/specs/2026-12-02-isolation-of-agents-design.md`.
It does not block the move.

## 1685. Git can read outside a checkout while the client checks it

Priority: P3. Area: git. It waits for the penetration test.
Found on 2026-11-27 in the reviews of items 4 and 5 of the plan `go-s4-client-folders`. State: open, a security limit.
The client checks a checkout's object folder before Git runs, so a change between the check and Git's reads is not seen.
A checkout that changes while Git compares its tracked files can make Git read a file that was not checked.
A Git folder that a checkout names is checked against its main repository only for a linked worktree, and not for a `.git` link, a separate Git folder or a submodule.
One repair covers all of this: Git reads a private copy that the client filled, or runs inside a boundary of the operating system, as part 12 plans.
What must hold: the client and its Git processes read no file outside a checkout and its own Git folders.
Where: `checkObjectFolder`, `checkoutView.prepare` and `checkoutDirectories` in `src/runner/internal/folders/checkout.go`; `src/runner/internal/folders/status.go`.
It does not block the move.
Note: what proves that a Git folder belongs to a checkout is a choice. Git writes a link back only for a linked worktree and for a submodule that `git submodule add` made, so a check by that link would refuse `git init --separate-git-dir` and the status fixture `statusSubmodule`.

## 1715. Nothing says what a machine shows when its event numbers are used up

Priority: P3. Area: website.
Found on 2026-11-28 in the fold of the plan `go-hist-contract`. State: open.
The highest event number is 2^63 − 1, and a client that reaches it stops.
Honest work does not reach it, but a raised mark can.
The website gives such a machine no state.
What must hold: the website says what happened to such a machine, and removing and joining it again stays the way out.
Where: `src/runner/internal/link/`; the Machines page.
It does not block the move.

## 1717. Two limits of the server's history reset

Priority: P3. Area: server.
Found on 2026-11-28 in the fold of the plan `go-hist-server`. State: open.
The log line of a reset is written after the write is confirmed, so when the database commits and its answer is lost, the line is missing for good.
A watch that resumes from an earlier position gets a machine's failed-request list as it is now.
An entry that came and went while a page was away is never shown on that page.
What must hold: a reset can be found afterwards from the command records that ended as `history_restored`.
Where: `src/server/internal/link/handshake.go`; the machine record in `src/server/internal/machines/`.
It does not block the move.

## 1811. A Mac's client cannot use a Claude Code sign-in made over a remote shell

Priority: P2. Area: sign in. It belongs together with 2068.
Found on 2026-11-29 by the adapter preflight on the macOS host. State: open, for part 6 of stage 2.
A sign-in made over a remote shell writes a credentials file, while Claude Code under the client's LaunchAgent reads the keychain.
A lead on that Mac therefore ends signed out.
A sign-in works when the login keychain is unlocked first in the same shell with `security unlock-keychain`.
The owner decided on 2026-12-06 that the server supplies every sign-in on macOS. Issue 2068 settles this when built.
What must hold: a lead on a Mac runs without a sign-in made on that Mac.
Where: `deploy/README.md`; `docs/specs/2026-12-02-server-holds-every-sign-in-design.md`.
It does not block the move.

## 1827. On macOS, a process of the same agent can rejoin its group after the proof that the group is gone

Priority: P3. Area: runner. It waits for the penetration test.
Found on 2026-11-30 by the third review of the macOS guard. State: open, for part 12 of stage 2 and the penetration testing sprint.
Each agent runs in a keeper that leads a session of its own, so no process of the client or of another agent can join the agent's group.
A process of the same agent that left its group can still call `setpgid` to join it while it has a member.
If the last member is reaped in between, the probe can find the group gone, and the pending join then puts a live process into it after the proof.
What must hold: the proof that a group is gone rests on an answer after which no process can join it.
Where: `terminateAfterReap` in `src/client/internal/runner/guard.go`.
It does not block the move.

## 1840. A termination case of the paired checks timed out once under load

Priority: P3. Area: tests and actions.
Found on 2026-11-30 in one of three runs of the smoke check C12. State: open, not examined.
`TestSprintFiveTermination/CancelIgnoredWhileFull` failed once after 55.5 seconds, waiting for the marker `prefix-written`.
Another pool ran on the same machine at the time.
By the owner's rule of 2026-11-30, a single failure under load is recorded and not chased.
What must hold: a second failure of this case is examined, and its cause gets an issue of its own.
Added on 2026-12-04: another case of the same test, `TestSprintFiveTermination/StopOffline`, timed out once while the load average of the host was above 100. By the same rule it was recorded and not examined.
The cause of `StopOffline` was found and repaired on 2026-12-23 (issue 2551). `CancelIgnoredWhileFull` stays open.
Where: `src/server/integration/link/sprint_five_lifecycle_test.go`.
It does not block the move.

## 1843. A browser case of a growing transcript failed once on the phone

Priority: P3. Area: tests and actions.
Found on 2026-11-30 in one of two runs of the browser suite. State: open, not examined.
"Grow the last item while the reader is above the end" failed once on the phone project.
The reader's distance from the end was 0 after the case scrolled the transcript to the middle, where the case expects more than 200 pixels.
What must hold: a second failure of this case is examined, and its cause gets an issue of its own.
Where: `src/client/ui/e2e/agent-transcript.spec.ts`, before line 347.
It does not block the move.

## 1844. The harness scan's trust check can be passed by a hostile process

Priority: P3. Area: runner. It waits for the penetration test.
Found on 2026-11-30 by the review of the repair of issue 1834. State: open, for the penetration testing sprint.
The scan checks a harness program and not the helpers it calls, and a path is checked and then run by a new lookup.
The check reads permission bits and not access control lists, and on macOS it misses group members held in a directory service or in nested groups.
The exemption of `~/.nvm` also covers the target of its link.
Each case needs someone who can already write in the user's own folders or change the machine's accounts.
What must hold: the scan runs only programs that it checked, as it checked them.
Where: `src/client/internal/harness/trust.go`, `scan.go` and `accounts*.go`.
It does not block the move.

## 1895. The real-browser check of a pending Codex sign-in times out under load

Priority: P3. Area: tests and actions.
Found on 2026-12-03 in two full runs of the paired checks with eight in parallel. State: open.
`TestCodexSignInThroughTheDeviceCode` waits 15 seconds for the button "Actions for Work" on the Harnesses page and does not find it.
The check passes alone on the host every time.
Its browser action now prints each page's address and headings when it fails, so the next failure shows which page was open.
On 2026-12-04 a failure of the check printed Home as the open page: sign-in had left the Harnesses address (issue 1898, fixed that day). The check passed after that fix; a full parallel run has not been repeated.
What must hold: the check passes in a full parallel run.
Where: `codexDeviceBrowserScript` in `src/server/integration/link/browser_test.go`.
It does not block the move.

## 1899. The approvals that Codex's own reviewer sends to LGTM Studio are unverified

Priority: P3. Area: agents. It waits for a check on another computer.
Carried forward from issue 1850 on 2026-12-04. State: open.
In the mode "Automatic review", Codex's own reviewer decides some approvals.
What must hold: the approvals that reach the client in "Automatic review" are known from a check with Codex.
Where: the Codex adapter and the client's permission handling in `src/client/internal/runner/`.
It does not block the move.

## 1902. A page on plain HTTP can hold a write behind its open watches

Priority: P2. Area: website.
Found on 2026-12-04 while repairing the browser suite. State: open, a risk to check on the stack.
Chromium opens at most six connections to one host over HTTP/1.1, and each open watch of the website holds one of them.
In two fixtures a seventh request, a write, waited until the page closed: the connection spec's saved settings and the account clear of the usage spec.
Both fixtures now use fewer streams or HTTP/2, so the suite passes.
The stack serves HTTP/2 on its HTTPS listener, but its plain listener reaches a browser as HTTP/1.1.
Since 2026-12-06, the plain listener answers every address of the local network, so a page there has the same limit of six connections.
What must hold: on every address the owner can open, a write never waits for a watch to end.
Where: the plain listeners in `deploy/Caddyfile`, and the number of watches the website opens at once in `src/client/ui/src/server/`.
It does not block the move.

## 1915. The resolver of a request's paths cleans parent components before it follows links

Priority: P2. Area: agents. It waits for the penetration test.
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

Priority: P3. Area: chat.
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

## 1921. A harness scan that finds no change cannot say so

Priority: P3. Area: website.
Found on 2026-12-04 by the fix of issue 1675. State: open.
A rescan from Harnesses or Machines acknowledges the request, and then it names each harness that the machine feed shows as added, removed or changed.
The machine's record carries `harnesses_scanned`, which says only that the client has looked for harnesses at some time.
The feed carries no marker for a finished scan.
A scan that changes nothing is therefore the same on the feed as a scan that has not run yet, and the website shows only the acknowledgement.
What must hold: the machine's record says when its last scan finished, and the website says that a scan found no change.
Where: `rescanHarnesses` in `src/client/ui/src/harnesses.tsx`; `Client` in `src/contracts/proto/lgtm/v1/clients.proto`.
It does not block the move.

## 1923. Four calls behind a waiting confirmation have no time limit

Priority: P2. Area: website.
Found on 2026-12-04 by the fix of issue 1922. State: open.
Restart, the archive of a project, the deletion of a project and the deletion of a workflow send their call with no time limit for the attempt.
While the confirmation waits for its reply, its Cancel button is disabled and the Escape key does nothing.
A server that never answers therefore keeps the dialog pending until the page is loaded again.
What must hold: each of these calls gives up after a time limit, and the dialog then shows the error and takes Cancel again.
Where: `change` in `src/client/ui/src/server/settings.ts` and in `src/client/ui/src/server/workflows.ts`; `projectCall` in `src/client/ui/src/server/sync.ts`; `ConfirmDialog` in `src/client/ui/src/ui.tsx`.
It does not block the move.

## 1925. The macOS launch agent restarts a client that refuses its store

Priority: P3. Area: installation.
Found on 2026-12-04 by the fix of issue 1696. State: open.
A client that refuses its store as unsafe exits with status 78.
The systemd unit on Linux does not restart the client after that status.
The launch agent on macOS sets `KeepAlive` with `SuccessfulExit` false, so it starts the client again after every exit that is not a success, with a pause of 5 seconds.
A client on a Mac therefore still restarts without end until its store file is repaired.
What must hold: the launch agent leaves a client that exited with status 78 stopped.
Where: `deploy/dev.lgtmstudio.client.plist`; `unsafeStoreExitStatus` in `src/client/internal/app/client.go`.
It does not block the move.

## 1926. The installer's lock and its folder check have three limits

Priority: P3. Area: installation.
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

Priority: P3. Area: installation.
Found on 2026-12-04 by the review of the fix of issue 1663. State: open.
The launcher refuses another `COMPOSE_FILE` since issue 1663.
The client's installer still runs Docker Compose with the caller's `COMPOSE_FILE` when it looks for the stack.
The launcher skipped a `deploy/.env` that is a folder before that fix.
It now stops with the sentence that the settings cannot be read, which names the quoting in `deploy/.env` as the cause.
What must hold: the installer and the launcher follow one rule for `COMPOSE_FILE`, and the launcher says that a settings file is not a regular file.
Where: `compose` in `deploy/install-client.sh`; `settings_copy` in `deploy/up.sh`.
It does not block the move.

## 1928. Two points of the work of 2026-12-04 for the penetration test

Priority: P2. Area: agents. It waits for the penetration test.
Found on 2026-12-04 by the builders and the reviewers of the interactive hooks and of the lead's answers. State: open, for the penetration testing sprint.
The hook socket of an interactive agent is bound into the agent's sandbox, and the keeper cannot tell the program's hooks from another process of that sandbox.
By the builder's account, such a process can read the token of its start and send forged hook inputs for that start.
A forged prompt hook or stop hook changes the keeper's view of the turn, and a forged permission hook opens a request card.
Such a process cannot reach another start, and it cannot answer a request.
Since part B of issue 1913 the hook socket and the start's token reach the program and every process that it starts through the environment (`LGTMHOOK_SOCKET` and `LGTMHOOK_TOKEN`), so the penetration test should include a shell process of the agent that tries to forge a hook of that start.
A client that lies about its report is outside the server's checks.
The server tests a lead's allow against the denying rules only on a subject that the client's own report marks as whole, with the field `subject_cut`.
What must hold: the penetration test tries both points, and each confirmed fault gets an issue of its own.
Where: `src/client/internal/runner/native_gate.go`; the hook socket in `src/runner/internal/sandbox/`; `wholeSubject` in `src/server/internal/requests/rules.go`; `src/client/internal/runner/requests_classify.go`.
It does not block the move.

## 1929. A turn typed in the terminal can collide with a booked prompt of the keeper

Priority: P3. Area: agents. It belongs together with 2013.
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

Priority: P3. Area: website.
Found on 2026-12-04 by the reviews of the fixes of issues 1619, 1632 and 1897. State: open.
Between two full lists of the previews watch, the website keeps the previews in the order in which they arrived, while the server's list is in the order of their names.
A new preview therefore shows last until the watch opens again.
The check of a picture whose read failed now keeps the picture in view, so no check covers a picture that leaves the view after a failed read and comes back.
`hasTriggerText` reads only the text that is written inside a trigger, so a picker whose shown value comes from a component of its own is not named by that value.
What must hold: the previews are in the order of their names at all times, the return of a picture has a check, and a picker is named by its value however the value is drawn.
Where: `watchPreviews` in `src/client/ui/src/server/sync.ts`; `src/client/ui/e2e/attachments.spec.ts`; `hasTriggerText` in `src/client/ui/src/ui.tsx`.
It does not block the move.

## 1933. A check of the owner's shell context failed twice under load

Priority: P3. Area: tests and actions.
Found on 2026-12-04 in two runs of the client's tests by the builder of item X3, while other builders loaded the host. State: open, not examined.
`TestOwnerShellContextComesFromTheShellAndReplays/bash` failed in both runs.
What the case waited for was not recorded.
By the owner's rule of 2026-11-30, a failure under load is recorded and not chased.
What must hold: a failure of this case on a quiet host is examined, and its cause gets an issue of its own.
Where: `src/runner/internal/terminal/context_test.go`.
It does not block the move.

## 1934. Three small limits of the fixes of issues 940, 1567 and 1737

Priority: P3. Area: server.
Found on 2026-12-04 by the review of those fixes. State: open.
The name of a new project ends at the first full stop that a space follows, so a goal with an abbreviation such as "e.g." is cut inside its first sentence.
The server lifts the background and the impact of a question only from paragraphs that begin with the plain labels `Background:` and `Impact:`, so a label in bold Markdown stays in the question's text.
The trigger that keeps a removed machine's name stands on the table of the Machines part, and migration 0013 of the Projects part makes it only when that table exists at that moment.
A database in which the Projects part migrates first has no trigger, and nothing reports that.
What must hold: an abbreviation does not end a project's name, a label in bold is read, and the trigger does not depend on the order of two parts' migrations.
Where: `nameFromProjectGoal` in `src/server/internal/projects/create_project.go`; `addQuestionContext` in `src/server/internal/requests/question_context.go`; `src/server/internal/projects/migrations/0013_removed_machine_name.sql`.
It does not block the move.

## 1935. Nothing proves that `CLAUDE.local.md` and `AGENTS.md` stay unread in the Agent Client Protocol mode

Priority: P2. Area: agents.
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

## 1938. A message steered into an interactive agent's turn can be counted without being used, or be used twice

Priority: P3. Area: agents.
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

Priority: P3. Area: agents.
Found on 2026-12-04 by the second review of item X2 of `docs/specs/2026-12-04-interactive-parity-design.md`, and on 2026-12-05 at the merge of that item with the lead's answers. State: open.
The hook program has a deadline of its own, and it can run out before the keeper's when the connection to the keeper takes longer than the margin of 30 seconds.
The gate handles only the tools that the matcher `claudeNativeGateTools` names, so a tool that a later release of the program adds keeps the program's own dialog until the matcher names it.
The merge marks a tool of a tool server that an interactive agent asks for as whole, so a standing rule of the owner can now answer it, which widens what an allow rule answers and had no second look.
What must hold: the hook's deadline never ends before the keeper's, a tool that the matcher does not know is reported and not silently left to the program, and the rule for tool-server tools of an interactive agent has a review.
Where: `nativeHookAttachLimit`, `nativeTool` and `gate` in `src/client/internal/runner/native_gate.go`; `src/client/internal/runner/native_gate_hook.go`; `claudeNativeGateTools` in `src/client/internal/runner/interactive.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 1940. Five limits of the close of an interactive program at a change of run mode

Priority: P3. Area: agents.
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
Where: `admitKept` in `src/client/internal/runner/keeper_client.go`; `keepMarkerFor` and `reserveIdleClose` in `src/client/internal/runner/native_close.go`; `RefuseInput` in `src/runner/internal/terminal/agent_input.go`; `ownerBlank` in `src/runner/internal/terminal/agent_screen.go`; `settleChangeStop` in `src/server/internal/agents/interactive.go`; `src/server/internal/agents/change_release.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 1941. A turn that the owner typed in the terminal has three limits on the server and in the keeper

Priority: P3. Area: agents.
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
Where: `admitCancel` in `src/client/internal/runner/turn.go`; `validReportedTerminalTurn` in `src/runner/internal/link/replay.go`; `src/server/internal/requests/apply.go`; `typeInitialGoal` and `typeNativePrompt` in `src/client/internal/runner/native_screen.go`; `runInteractive` in `src/client/internal/runner/interactive_session.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 1942. An interactive agent can show the chosen effort beside a model that was read from its terminal

Priority: P3. Area: agents.
Found on 2026-12-05 at the merge of the transcript reader. State: open.
The keeper reads the model and the effort back from the program, and the server keeps them as observations in columns of their own.
The agent's record gives an interactive agent the observed value where one exists and the chosen value otherwise, for each of the two fields alone.
An agent with an observed model and no observed effort therefore shows the chosen effort beside the observed model, a pair that the program may not run.
What must hold: the shown effort belongs to the shown model, or it is left empty.
Where: `agentCollectionSelect` in `src/server/internal/agents/collection_watch.go`; `applyTerminalProgress` in `src/server/internal/agents/output.go`.
It does not block the move.

## 1943. Four limits of a lead's answers to its workers

Priority: P3. Area: teams and board.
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

Priority: P3. Area: installation.
Found on 2026-12-05 by the second review of the fix of issue 1661. State: open.
The server opens each file of the folder named by `LGTM_CLIENT_DOWNLOADS` once at its start and serves every request from that open file.
A tool that overwrites a file in place, without a rename, changes the bytes that the open file reads.
The installer that the server hands out still carries the checksum from the start, so the machine refuses the download.
The image's read-only folder prevents this, and a writable folder named by the setting does not.
What must hold: a running server serves exactly the bytes whose checksum it hands out, for example from a private copy made at its start, or it refuses a folder that can change. A test overwrites a served file in place.
Where: `src/server/internal/clientinstall/clientinstall.go`; `deploy/compose.yaml`.
It does not block the move.

## 1947. The wait for the join hides a state folder that the client cannot read

Priority: P3. Area: installation.
Found on 2026-12-05 by the second review of the fix of issue 1661. State: open.
The client started with `run --wait-for-join` treats every error of its look for `identity.json` as a missing identity.
When the service's user cannot search a parent folder of the state folder, the client logs that it waits for the join and waits without end.
The ordinary start would have reported the folder as unusable.
What must hold: the wait continues only while the identity file does not exist, and any other error goes to the ordinary start and its message.
Where: `WaitForJoin` in `src/runner/internal/app/wait_join.go`.
It does not block the move.

## 1948. The installer's open files stay open after the server stops

Priority: P3. Area: server.
Found on 2026-12-05 by the second review of the fix of issue 1661. State: open.
The server's start opens the nine files that it hands out under `/install/` and never closes them.
When the listener cannot open after that point, or a caller stops the server and keeps the process alive, the files stay open until the process ends.
Tests that start the server many times in one process can collect such files.
What must hold: the start closes the installer's files when it fails after loading them, and the server closes them after its requests have drained.
Where: `src/server/internal/app/start.go`; `src/server/internal/clientinstall/clientinstall.go`.
It does not block the move.

## 1950. The whole server image check still needs a run on the host

Priority: P3. Area: tests and actions.
Found on 2026-12-05 by the builder of the fix of issue 1661. State: open, narrowed on 2026-12-06.
On 2026-12-06, one install from the line served by the website on a second Linux machine ended with a joined, approved and online client.
On the same day, one install from the served line on a Mac also ended with a joined, approved and online client running as a user LaunchAgent.
Commit `2f9a84be` removed the `--` after the mode in the installer's `chmod` calls so they work on macOS.
Step 1 of Add a machine can offer the line over plain Hypertext Transfer Protocol (HTTP) on the local network.
`deploy/test/server-image.sh` builds the server image with the three client programs and the three files of the Actions runner and checks the exact list of added files.
The check passed all eight assertions on the worker's change for issue 2085. The host check on the merged image is still due.
It does not block the move, because the build from a checkout still installs a client.

## 1952. Four leftovers of the screens of the run mode

Priority: P3. Area: terminal.
Found on 2026-12-04 by the check of item X5 of `docs/specs/2026-12-04-interactive-parity-design.md`. State: open.
During a change to the Agent Client Protocol mode the keeper refuses the keys of every page, and the keys are dropped without a word while the bar reads "Run mode is changing…".
The comment of `TakeOverTerminal` in the contract does not say that the call is refused on a live agent's terminal with "The agent's terminal takes keys from every attached page."
The mock server has no handler for `ChangeAgentRunMode`, so the change of run mode has no sample.
The counts at the top of `docs/website-checklist.md` name 294 lines, and the list holds 301 after the lines of items X5 and of 2026-12-05.
What must hold: the terminal says that it takes no keys during a change, or the server takes the input away for that time; the comment states the refusal; the mock server answers the change; and the counts are taken again.
Where: `interactive.mode_changing` in `src/client/ui/src/texts/en.json`; `src/client/ui/src/screens/agent-session.tsx`; `TakeOverTerminal` in `src/contracts/proto/lgtm/v1/terminals.proto`; `src/mock-server/src/engine.ts`; `docs/website-checklist.md`.
It does not block the move.

## 1953. Five limits of the reader of an interactive agent's transcript

Priority: P3. Area: agents.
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

Priority: P2. Area: workflows.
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

Priority: P2. Area: workflows.
Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 2). State: open.
A lead that opens a fresh session hears its goal, the steps of its project's current phase and the owner's message in one input.
`validMessageText` in `src/server/internal/agents/resume.go` refuses that input when it exceeds 32,768 bytes, and nothing is cut.
A goal that fit beside the steps of 1 Define can fail beside the longer steps of a later phase, and the steps come from the kept workflow, so an edit of the override does not help.
Since 2026-12-24, an owner's message that does not fit beside them is delivered on its own after the opening turn.
Without room for the goal and the steps, a manual Resume leaves the lead ended and shows "The goal or message is invalid.", which names neither the steps nor the limit.
By the reviewer's reading, an automatic resume clears its retry mark and keeps the earlier failure reason.
The builder of issue 1894 listed the same point.
What must hold: the room for the goal and the steps is reserved when a goal is accepted and when a phase is entered, and the refusal names its cause.
Where: `resumeFolder` and `validMessageText` in `src/server/internal/agents/resume.go`; `OpeningSteps` in `src/server/internal/board/stages.go`; `src/client/ui/src/server/agent-actions.ts`; `src/client/ui/src/server/agent-copy.ts`.
It does not block the move.

## 1958. A fresh session can receive the current phase's steps twice

Priority: P3. Area: workflows.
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

Priority: P3. Area: workflows.
Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 4). State: open.
A project made under a workflow without a project phase has no stage.
`stageOrLateEntry` in `src/server/internal/board/stages.go` enters the first project phase later, and only five paths call it: the lead's and the owner's move of the project, the write of the end result, the owner's end-result calls, and the planning check.
`UpdateSprint` in `src/server/internal/board/sprints.go` and the other writes of sprints, tasks and posts do not call it.
After the override is removed, the lead can therefore rename its sprint while the project still has no stage and the lead has heard no steps.
What must hold: every write of the Board in a project, by the lead or by the owner, makes the late entry first, reads excluded, and a test edits an existing sprint as the first write after the override is removed.
Where: `stageOrLateEntry` in `src/server/internal/board/stages.go`; `UpdateSprint` in `src/server/internal/board/sprints.go`; `src/server/internal/board/end_result.go`.
It does not block the move.

## 1960. First-turn usage can follow the phase at report time when a lead's start is queued again

Priority: P3. Area: usage.
Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 5). State: open.
`FirstStartQueued` writes the phase of the opening turn into `opening_stages` only for the start that creates the project.
A fresh session that `resumeFolder` queues has a new start identifier and no row.
`TurnStage` in `src/server/internal/board/turn_stage.go` then books its first turn to the phase that the project is in when the start reports.
When the project moves between the queueing and the report, the turn whose input held the steps of 1 Define counts in 2 Design.
A first start that is queued without a stage has no row either, so an owner's action that creates the stage before the report moves its first turn into a project phase.
The paired account usage check moves a project only after the first turns, which the builder of issue 1894 listed too.
Only the Board test `TestOpeningTurnKeepsItsQueuedPhase` covers the order.
What must hold: every queued fresh opening records its phase, an empty phase included, and the paired account usage check moves a project between the queueing and the report of a start.
Where: `FirstStartQueued` in `src/server/internal/board/stages.go`; `src/server/internal/agents/resume.go`; `src/server/internal/board/turn_stage.go`; `src/server/integration/link/account_usage_test.go`.
It does not block the move.

## 1961. Opening-stage rows survive the commands they describe

Priority: P3. Area: server.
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

Priority: P3. Area: chat. It waits for the owner.
Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 7). State: open.
`resumeFolder` in `src/server/internal/agents/resume.go` composes the opening input of a fresh session from the goal, the steps and the owner's message.
It copies the composed text to the opening thread item only when the steps are not empty.
A work project without a stage has no steps, so its fresh session receives the goal and then the message, and its thread item holds only the message.
The thread then does not show what the lead received.
What must hold: the opening item of a fresh session of a work project's lead holds the composed input, also without a stage.
Where: `resumeFolder` in `src/server/internal/agents/resume.go`.
It does not block the move.

## 1963. The paired prompt checks accept missing phase text and can strip added text from a team-lead task

Priority: P3. Area: tests and actions.
Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 8). State: open.
`requireFirstPhaseSteps` in `src/server/integration/link/first_prompt_test.go` checks the goal, the heading and that the phase's raw steps occur once.
An opening input without the settings and the moves of the phase therefore passes.
`openingGoal` cuts the goal of every start that has the lead tool set and no saved session.
A team lead also starts with the lead tool set, so a fixture that uses the helper accepts a team lead's task with phase text behind it.
By the reviewer's reading, the newline test of the interactive screen check adds nothing, because the compared prefix already holds newlines.
What must hold: the opening check compares the whole expected message of the phase, and the goal is cut only where the check knows that the agent is the lead of a work project.
Where: `requireFirstPhaseSteps` and `openingGoal` in `src/server/integration/link/first_prompt_test.go`; `src/server/integration/link/part_three_b_fixture_test.go`; `src/server/integration/link/interactive_screen_test.go`.
It does not block the move.

## 1964. The stand-in ignores scripted actions after the first line of later pasted prompts

Priority: P3. Area: tests and actions.
Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 9). State: open.
The stand-in of the interactive program now reads a bracketed paste as one prompt.
It passes only the first line of every prompt to its script interpreter, because the goal of an opening input is its first line.
It does so for later prompts too.
A fixture message of two lines with a scripted action on its second line, such as a hold, is journalled whole and its action never runs.
What must hold: the stand-in cuts the phase message only from a scripted opening input, and it passes every line of a later prompt to the interpreter.
Where: `src/server/integration/link/testdata/stand-in/native.go`; `src/server/integration/link/testdata/stand-in/native_mode.go`.
It does not block the move.

## 1966. Status can hide valid moves after a project keeps an older workflow

Priority: P2. Area: workflows.
Found on 2026-12-05 by the second cross-vendor review of issue 1894 (finding 11). State: open.
A project's stage keeps a copy of the workflow that was effective when the project entered its phase, and the Board moves the project by that copy.
The website reads the phases and the moves from the workflow that is effective now (`phasesOf` and `projectMoves` in `src/client/ui/src/server/work-records.ts`).
When the repository's or the server's workflow changes, the Status view and the All projects table can show the bare identifier of the phase, highlight no phase, and omit a move that the Board still accepts.
The first review of issue 1894 found the same (finding 9), and the builder left it for this entry.
What must hold: the website names the phases and offers the moves from the workflow that the stage kept, through the stage watch or through a read by the kept workflow's SHA-256 (Secure Hash Algorithm, 256 bits).
Where: `src/server/internal/board/stages.go`; `src/server/internal/workflow/service.go`; `ServerOverview` in `src/client/ui/src/screens/workflow.tsx`; `src/client/ui/src/server/work-records.ts`.
It does not block the move.

## 1970. A request that the owner refused in the program's own dialog never closes as denied

Priority: P3. Area: agents.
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

Priority: P3. Area: agents.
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

Priority: P3. Area: agents.
Found on 2026-12-05 at the merge of part B of issue 1913 into the trial branch. State: open.
The input of the program's permission hook holds no identifier of the tool call.
The keeper matches a call that ran to a waiting request by the session, the prompt, the tool and the tool's input.
`finishTerminalPermission` closes nothing when two waiting requests match.
An allow in the terminal for one of two such calls therefore closes neither request, and both stay open until a card answers them or their turn ends.
What must hold: each allow in the terminal closes one of the matching requests, for example the oldest.
Where: `finishTerminalPermission` and `nativeGateCall` in `src/client/internal/runner/native_gate.go`.
It does not block the move.

## 1973. The hook token is masked through an option whose name speaks of another harness

Priority: P3. Area: agents.
Found on 2026-12-05 at the merge of part B of issue 1913 into the trial branch. State: open.
`bindNativeHooks` adds the token of a start's hooks to the start's output filter through the option `maskAntigravity`.
That option was made for the secrets of the Antigravity harness, and the keeper sets it for every start.
Without the option, `bindNativeHooks` falls back to `MaskSignIn` of the sign-in store.
The name hides that the option masks a secret of every interactive start.
What must hold: the option has a name that says that it masks the secrets of a start, and both users call it by that name.
Where: `bindNativeHooks` in `src/client/internal/runner/native_gate.go`; `maskAntigravity` in `src/client/internal/runner/acp.go` and `src/client/internal/runner/keeper.go`.
It does not block the move.

## 1974. The test pool cannot run a subset of a package's tests

Priority: P3. Area: tests and actions.
Found on 2026-12-05 at the merge of part B of issue 1913 into the trial branch. State: open.
`scripts/go-test-pool.sh` starts one process for each top-level test of a package, with `-test.run` set to that test's name.
The flags after `--` follow that flag on the command line.
A `-test.run` after `--` therefore replaces the name in every process, so each process runs the whole subset, and the subset runs once for each test of the package.
A subset of the paired checks needs a test binary that is compiled by hand and one process for each test.
What must hold: the pool takes a pattern of test names and starts only the tests that match it.
Where: `scripts/go-test-pool.sh`.
It does not block the move.

## 1975. The check of the real Claude Code program does not run the keeper's own typing code

Priority: P3. Area: tests and actions.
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

Priority: P3. Area: git. It waits for the penetration test.
Found on 2026-12-05 by the two reviews of issue 1718. State: open, a security limit.
The client checks the attachment mark of a folder and then uses the folder by its path.
A direct start keeps the checked descriptor of the working folder, but `readAttachmentMark` opens the Git folder again by its path.
The Git folder that was checked and the Git folder whose mark was read can therefore differ.
The creation of a worktree, the pack of a test run's source, a merge, a push, an action run, the labels of files, a preview and a terminal also open the path again after the check.
A folder that is replaced between the check and that second open is used.
This is the class of issue 1685, and it waits for the same repair.
What must hold: the mark is read through the checked Git association, and every operation uses the folder that was checked, through the checked descriptor or with a second check after it opens the folder.
Where: `readAttachmentMark` and `checkMark` in `src/client/internal/folders/attachment_mark.go`; `OpenAttached` in `src/runner/internal/folders/reserved.go`; `openAttachedWorktree` in `src/client/internal/runner/worktree.go`; `packCheckout` in `src/runner/internal/link/folder_command.go`; `src/runner/internal/folders/merge.go`; `src/runner/internal/link/commands.go`; `src/runner/internal/actions/run.go`; `src/runner/internal/labels/labels.go`; `src/runner/internal/previews/run.go`; `terminalFolder` in `src/runner/internal/serve/dispatch.go`.
It does not block the move.

## 1978. A refused preview first shows a generic failure, and keeps it when the detailed report is lost

Priority: P3. Area: previews.
Found on 2026-12-05 by the second review of issue 1718. State: open, narrowed on 2026-12-06 at the merge of the removal of the attachment mark (issue 2033), which replaced the sentence of a refused folder.
The client refuses a preview whose folder fails its target, and it sends the refusal's report beside the command's outcome.
The link can settle the failed `RunPreview` command before that report has a number.
The server then stores "The machine did not start the preview.", and the page shows that sentence.
The page shows the client's sentence of the fault, such as "The folder at this path holds another repository.", only when the later report arrives.
It keeps the generic sentence when the client stops in between.
An action run reports the changed folder through its durable end record and has no such gap.
What must hold: the report of a refusal has its number before the command settles.
Where: `Run` in `src/runner/internal/previews/run.go`; `settleRun` in `src/server/internal/previews/service.go`; `src/client/ui/src/screens/browser.tsx`.
It does not block the move.

## 1981. The calls of the checkout service, a branch log and an agent's test snapshot name no folder target

Priority: P3. Area: git. It waits for the penetration test.
Found on 2026-12-05 by the second review of issue 1718. State: open.
Issue 1718 gave a folder target to a start, an action run, a preview, a terminal, the pack of a test run's source, a merge, a push and the labels of files.
The calls of the checkout service still carry only the path of the checkout.
These are `WriteFile`, `GitStage`, `GitDiscard`, `GitCommit`, `GitMergeRef`, `GitResolve`, `GitFinishMerge`, `CreateEntry`, `MoveEntry`, `DeleteEntry` and `RestoreArchived`, and the calls that read and list files, Git, actions, the map and the archive.
Through the website, the owner can therefore read and change a folder that replaced the attached one.
`ReadBranchLog` opens the folder with the check of the path and the first commit only, so it reads the history of a replacement with the same history.
The agent's tool `RunTests` snapshots the checkout of its start by its path, with no second check.
What must hold: every call of the checkout service names the attachment's target at the shared checkout boundary, and the client checks it before it reads or writes; a branch log and a test snapshot do the same, or are shown to need no check.
Where: `src/server/internal/checkouts/service.go`; `src/contracts/proto/lgtm/link/v1/serve.proto`; `src/runner/internal/serve/dispatch.go`; `ReadBranchLog` in `src/runner/internal/folders/branch_log.go`; `packTestSource` in `src/client/internal/runner/tools_socket.go`.
It does not block the move.

## 1983. The hook socket of an interactive agent can exceed the length limit of a socket path

Priority: P3. Area: runner.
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

Priority: P3. Area: tests and actions.
Found on 2026-12-05 in the test run of the merge of issue 1718 into the trial branch. State: open, narrowed on 2026-12-24.
Eight tests of `src/runner/internal/sandbox` fail when the temporary folder of the run lies under `/var/tmp`.
Bubblewrap then reports that it cannot make the parents of a folder under that path.
`TestSandboxedLaunchThroughTheGuard` of the runner fails for the same reason, and it also fails when a parent of the temporary folder is writable by its group, with "guard journal is unavailable".
All nine pass with a temporary folder whose parents only the user can write and which is not under `/var/tmp`.
The test host keeps `/tmp` in memory, so a full run needs such a folder on disk.
`TestReattachAfterNewStream` of the server's terminals showed a real fault, which commit `7fbc4b153` repaired.
What must hold: the sandbox tests run with a temporary folder on disk, or their failure names the folder as the cause.
Where: `src/runner/internal/sandbox/`; `src/runner/internal/agents/sandbox_launch_test.go`.
It does not block the move.

## 1985. A shown dialog is read without a check of the machine's connection

Priority: P3. Area: agents.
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

Priority: P3. Area: agents.
Found on 2026-12-05 by the second review of issue 1931. State: open.
The keeper reports the state of a terminal only when the state changes, and a heartbeat carries no time of the terminal.
On a stream that has caught up, the server's timer marks a dialog as shown three seconds after the open report.
A dialog that closed after one second, whose close report reaches the server after five seconds, is therefore shown on the bell and to the lead for two seconds.
What must hold: the keeper sends a second waiting report after three seconds of waiting without a break, and the server shows a dialog for the first time only after that report.
Where: `reportScreen` in `src/client/internal/runner/native_screen.go`; `applyTerminalDialog` and `confirmDialogLater` in `src/server/internal/agents/terminal_dialog.go`.
It does not block the move.

## 1987. A slow clock of a machine makes a new dialog count and remind the owner at once

Priority: P3. Area: agents.
Found on 2026-12-05 by the second review of issue 1931. State: open.
The wait at a dialog begins at the time at which the keeper observed it, by the machine's clock.
A time ahead of the server's clock is replaced by the server's clock, and a time behind it is kept.
A machine whose clock is one hour slow therefore reports a dialog that the next sweep counts at once.
The lead's notice and the owner's first reminder, which is due after 15 minutes, are then due at once as well.
What must hold: the three seconds are measured on the machine as elapsed time, and the age of a wait for the notice and the reminders is counted by the server's clock or by a known difference of the clocks; a test covers a slow clock for the first showing and for the first reminder.
Where: `applyTerminalDialog` and `confirmDialogs` in `src/server/internal/agents/terminal_dialog.go`; `src/server/internal/agents/sweep.go`; `src/server/internal/agents/worker_waits.go`; `readOpenRequests` and `reminderDue` in `src/server/internal/notify/reminders.go`.
It does not block the move.

## 1988. A reminder that is held or sent again keeps the event that it was made with

Priority: P3. Area: server.
Found on 2026-12-05 by the second review of issue 1931. State: open.
A reminder for a dialog alone is made as a question.
When it waits for its delivery, for example in quiet hours, and a permission request opens before it leaves, `refreshReminder` writes the new counts into the title.
The stored event stays the question, and the decision about quiet hours stays the one of a question.
With reminders for approvals turned off, the owner is then reminded of a permission request that would make no reminder by itself.
What must hold: before a held or repeated reminder leaves, its event is chosen again from the open requests and dialogs, and a reminder whose event is turned off does not leave.
Where: `refreshReminder` and `reminderEvent` in `src/server/internal/notify/reminders.go`; the claim of a delivery in `src/server/internal/notify/carriers.go`.
It does not block the move.

## 1989. A dialog whose rows join into a registered secret is withheld for its whole wait

Priority: P3. Area: agents.
Found on 2026-12-05 by the second review of issue 1931. State: open.
The keeper joins the rows of a dialog without the spaces and box borders at their edges, and withholds the whole text as `[redacted]` when the joined rows hold a registered secret.
It cannot mask the secret alone, because the screen does not record where the program wrapped a line.
Two separate rows give the same result: an option that ends in the first half of a registered value, followed by a row that begins with the second half.
The owner then sees no text of the dialog on the bell and on the chat page until the dialog changes.
What must hold: the screen records for each row whether it continues the row before it, the keeper joins only such rows, and a secret that a wrap divides is masked in its place.
Where: `screenDialog` and `joinDialogRows` in `src/client/internal/runner/native_screen.go`; `dialog` in `src/runner/internal/screen/rules.go`; `src/runner/internal/screen/screen.go`.
It does not block the move.

## 1996. An early Escape or Ctrl+C of the owner can leave the next prompt on the cancelled turn

Priority: P3. Area: agents.
Found on 2026-12-05 by the second review of part A of issue 1913, and confirmed by reading at the merge of part A. State: open.
The keeper ends a turn of the owner as cancelled when the owner pressed Escape after the turn's submission and the screen returned from work to the editor on a settled reading.
An Escape before the keeper sampled a working screen leaves `sawWork` unset, so the turn stays open.
A prompt hook that is handled after the Escape samples an input revision that already holds the Escape, so the turn also stays open.
The owner's next prompt is then queued behind the cancelled turn.
A fresh prompt within about 0.2 seconds of the return to the editor can be queued in the same way, because the turn is retired only on the next settled reading.
Ctrl+C interrupts a working turn as Escape does, and the terminal counts only Escape as the owner's interrupt.
What must hold: the keeper records the order of the owner's Enter and interrupt keys and applies them with the hooks in that order, apart from the keys of a permission dialog.
Where: the input revision in `src/runner/internal/terminal/agent_screen.go`; `trackNativeScreenLocked` in `src/client/internal/runner/native_screen.go`; `observe` in `src/client/internal/runner/interactive_session.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 1997. A key in the program's own permission dialog can be taken as the cancel of the whole turn

Priority: P3. Area: agents.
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
Where: the input revision in `src/runner/internal/terminal/agent_screen.go`; `trackNativeScreenLocked` in `src/client/internal/runner/native_screen.go`; `gate` in `src/client/internal/runner/native_gate.go`; the heading search in `src/runner/internal/screen/rules.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 1998. A close whose Return is stopped leaves `/exit` in the owner's input box

Priority: P3. Area: agents.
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
Where: `submit` in `src/runner/internal/terminal/agent_screen.go`; `typeExit` in `src/client/internal/runner/interactive_session.go`; `submit` in `typeNativePrompt` in `src/client/internal/runner/native_screen.go`; `src/client/internal/runner/native_close.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2000. The check of the real program has gaps in its isolation through launch and cleanup

Priority: P3. Area: tests and actions.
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

Priority: P3. Area: tests and actions.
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

Priority: P3. Area: tests and actions.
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
Where: `src/server/integration/link/testdata/stand-in/native.go`, `native_forms.go`, `native_hooks.go` and `native_screen.go`; `fakeNativeProgram` in `src/client/internal/runner/interactive_keeper_test.go`; `src/client/internal/runner/native_review_round_test.go`.
It does not block the move.

## 2003. The website picks 85 refusals of the server and the engine by their English sentence

Priority: P3. Area: contract.
Found on 2026-12-05 by the handoff of the text catalog work of issue 1813. State: open.
The website compares 85 sentences that the server or the engine sends with fixed English strings, and it shows its own catalog text for each match.
These are 47 sentences in `server/agent-copy.ts`, 15 in `server/folders.ts`, 14 in `server/checkouts.ts`, 5 in `server/attachments.ts`, 3 in `server/requests.ts` and 1 in `live/terminal.tsx`, all under `src/client/ui/src/`.
Three more refusals are parsed from their sentence: the unavailable isolation in `server/agent-copy.ts`, the attachment that is larger than 100 megabytes in `server/attachments.ts`, and the reserved configuration key in `server/agent-files.ts`, also under `src/client/ui/src/`.
A public refusal of the contract carries only a Connect status and a sentence, and one status such as `NotFound` stands for several causes.
The link-level enums `FolderRefusal` and `RepositoryRefusal` in `src/contracts/proto/lgtm/link/v1/folders.proto` do not reach the website.
A change of wording on the server therefore drops the website's text without any error, and a second language cannot be added.
The section "Needs a reason code" of `.foundry/go-rewrite/results/w4-texts.md` lists each sentence with its line and a proposed reason value.
What must hold: a refusal that the website shows carries a reason code and the values of its sentence in a Connect error detail of the contract, and the website picks its catalog text by that code.
Where: `src/contracts/proto/lgtm/v1/`; the seven files of the website named above; the server's refusals in `src/server/`.
It does not block the move.

## 2004. Some visible texts of the website are still in code

Priority: P3. Area: website.
Found on 2026-12-05 by the check of the text catalog work of issue 1813. State: open.
The extraction script classifies some texts that a person reads as not texts, so they stay in code.
Examples are "End-result page", "Not written" and "Not fixed {n}" in `screens/workflow.tsx`, and "Always allow" and "Always deny" in `ui.tsx`.
The title "LGTM Studio" and the sentence shown without JavaScript are written in `src/client/ui/index.html`, outside the catalog.
Every text is right on screen today, but a second language would leave these texts in English.
What must hold: every text that a person reads or hears is in the catalog, and the static page takes its texts from the catalog when the website is built.
Where: `src/client/ui/src/screens/workflow.tsx`; `src/client/ui/src/ui.tsx`; `src/client/ui/index.html`; the rules of `scripts/texts-extract.mjs`.
It does not block the move.

## 2005. Exclusion rules of the extraction script that match a whole file can hide a new screen text

Priority: P3. Area: website.
Found on 2026-12-05 by the check of the text catalog work of issue 1813. State: open.
Some decision rules in `scripts/texts-extract.mjs` exclude a word or a pattern everywhere in a file, not at one place.
Examples are `/^(?:Done|Define|Design)$/` in `actions.ts`, `/^(?:Design|Build|Plan)$/` in `define.ts`, `/^(?:Design|Plan)$/` in `screens/mission.tsx`, `/^(?:Medium|High|Full access)$/` in `screens/service.tsx`, and "In progress" in four screens.
The rules that exclude whole declarations of the terminal sample, such as `exec`, `gitCmd`, `HELP` and `LOG` in `screens/terminal.tsx`, have the same reach.
A new screen text with the same words in such a file passes the verify run without entering the catalog.
What must hold: an exclusion rule names the place or the use that it explains, so that a new text with the same words is reported.
Where: the decision rules in `scripts/texts-extract.mjs`.
It does not block the move.

## 2006. Some code compares an identifier with a catalog text

Priority: P3. Area: website.
Found on 2026-12-05 by the check of the text catalog work of issue 1813. State: open.
`screens/workflow.tsx` compares the kind of a run with the texts `workflow.action_labels.build` and `workflow.action_labels.check`.
`screens/service.tsx` compares a status word, set from `service.sub_state.limit_reached`, with the different text `service.subscriptions.limit_reached`.
In `screens/design.tsx`, the categories, flows and groups use catalog texts as identifiers and as parts of an address.
The values are equal today, so nothing is wrong on screen.
A change of wording in one entry, or a second language, would break these comparisons and addresses without any error.
What must hold: code compares and addresses by identifiers, and catalog texts are only shown.
Where: `src/client/ui/src/screens/workflow.tsx`; `src/client/ui/src/screens/service.tsx`; `src/client/ui/src/screens/design.tsx`.
It does not block the move.

## 2008. A delivery whose receipt expired leaves its paste in the program's editor

Priority: P3. Area: agents.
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

Priority: P3. Area: tests and actions.
Found on 2026-12-05 by the second review of the delivery receipt. State: open.
In the mode "slow-hook", the Go stand-in runs a late prompt hook while it holds the lock of its hooks, so the hook of a prompt that the program queued meanwhile waits behind it.
Nothing in the runs of the real program says that a queued prompt's hook waits for an earlier hook.
When a queued hook overtakes a late idle hook of the owner, the keeper can take the queued delivery by its text as received at idle. The owner's Stop and answer can then end that turn. The key hold makes this order less likely, because the owner's input waits until the hold ends.
No paired check can show this order, because the stand-in never produces it.
What must hold: the stand-in can run a late hook without holding back later hooks, and the keeper takes a hook whose identifier names an ended or a running turn as the hook of a queued prompt, not as a receipt at idle.
Where: `runLate` in `src/server/integration/link/testdata/stand-in/native_hooks.go`; `src/server/integration/link/testdata/stand-in/native_mode.go`; `observe` in `src/client/internal/runner/interactive_session.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2011. An agent that writes its own transcript can make a queued delivery count as steered

Priority: P3. Area: agents. It waits for the penetration test.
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

Priority: P3. Area: agents.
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

Priority: P3. Area: agents.
Found on 2026-12-05 by the builder of the delivery receipt. State: open.
The pinned program runs every queued prompt in one turn after the Stop.
When a queued delivery of the keeper opens that turn and a queued prompt of the owner runs in it too, the owner's prompt ends with the turn and opens no turn of its own.
The owner's text reaches the program, and the server's thread does not show it.
This was true before the delivery receipt.
What must hold: an owner's prompt that the program runs in a queued turn of the keeper is stored in the thread.
Where: `endTurnLocked` and `flushQueue` in `src/client/internal/runner/interactive_session.go`; `openTranscriptTurn` and `acceptPrompt` in `src/client/internal/runner/native_transcript_session.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2014. A prompt hook after the receipt's deadline is taken as the owner's, and the program runs the message twice

Priority: P3. Area: agents.
Found on 2026-12-05 by the builder of the delivery receipt, and confirmed by the second review. State: open.
The keeper withholds a delivery when no prompt hook matches its text within ten seconds of its Return.
A later prompt hook with the delivery's text arrives after the hold has ended. The keeper treats the hook as the owner's prompt and opens a turn with that text.
The server meanwhile sends the message again with the line of a possible repeat, so the program runs the message twice.
The runs of the real program show the prompt hook 0.03 to 0.06 seconds after Enter, so the case needs a hook that is late by seconds.
What must hold: the keeper attributes a late hook for a withheld delivery to the delivery that produced it. The server sends each message only until the program has run it.
Where: `observe` and `expireReceipt` in `src/client/internal/runner/interactive_session.go`; `keepWithheldPrompt` in `src/server/internal/agents/steer.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2015. A message steered into a later turn of the owner stays under its own item number

Priority: P3. Area: chat.
Found on 2026-12-05 by the builder of the delivery receipt. State: open.
When a turn of the owner takes a message of the server, the server records the message's delivery as steered and keeps the running turn active.
The message stays under its own item number in the thread.
A thread item's turn cannot be later than its number, through the constraint `thread_items_counters`, so the thread does not show the message inside the owner's turn that took it.
What must hold: the thread shows a steered message inside the turn that took it, or says in which turn it was taken.
Where: `settleSteeredPrompt` in `src/server/internal/agents/steer.go`; the constraint `thread_items_counters` in `src/server/internal/agents/migrations/0001_agents.sql`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2016. An undelivered message has no bell entry and no retry

Priority: P2. Area: chat.
Found on 2026-12-05 by the builder of the delivery receipt. State: open.
The owner decided on 2026-11-28 that an unanswered sent command errors and shows on the bell with a retry.
That entry exists only for a machine's scan and restart commands, through `FailedClientRequestKind` in `src/contracts/proto/lgtm/v1/clients.proto`.
A message to an interactive agent whose three sends are spent is settled as not delivered, and the thread shows the note "This message did not reach the agent."
Nothing reaches the bell, and the owner cannot send the message again from there.
Since 2026-12-24 the thread shows at every undelivered message of the owner why it did not reach the agent, with a button that puts it back into the message box.
The missing piece is a kind of failed request for a message, which the server records when it settles a message as not delivered, and which the bell's existing retry sends again as a new message with the same text.
What must hold: a message that the server settles as not delivered shows on the bell as errored, with a retry that sends its text again.
Where: `FailedClientRequestKind` in `src/contracts/proto/lgtm/v1/clients.proto`; the settlement as not delivered in `src/server/internal/agents/steer.go`; the bell in `src/client/ui/src/app.tsx`; `docs/specs/2026-11-28-server-authority-on-history-design.md`.
It does not block the move.

## 2017. Three narrow races of the purge of a board post are open

Priority: P3. Area: teams and board.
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

Priority: P3. Area: tests and actions.
Found on 2026-12-05 by the builder and the second review of item X6 of the interactive parity design. State: open.
No paired check sends a message while the program's Stop of a turn runs.
Rule 13 of `docs/specs/2026-12-04-interactive-parity-design.md` says that such a message is steered into the running turn or stays queued for a later Prompt.
The server's settlement of a Steer's outcome and its settlement of the turn's end can arrive in either order.
`TestInteractiveC6AgentSession` waits until the keeper has admitted the Steer before it lets the Stop run, so it proves only the path through the Stop hook.
A regression that drops a Steer which reaches the keeper after the Stop can therefore pass every paired check.
What must hold: one check holds the Steer at the client's boundary until the Stop has passed, releases it, and sees one later Prompt of the same item, that Prompt's receipt and no waiting row left; a second case lets the Steer reach the keeper before the Stop.
Where: `src/server/integration/link/interactive_session_c6_test.go`; `admitNativeSteer` in `src/client/internal/runner/native_inbox.go`; the settlement of a Steer and of a turn's end in `src/server/internal/agents/steer.go`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2020. A stalled terminal write can outlast the waits of the interactive paired checks

Priority: P3. Area: tests and actions.
Found on 2026-12-05 by the second review of item X6 of the interactive parity design. State: open.
The paired checks of the interactive mode make their terminal calls with a copy of the server's client that has no timeout, because the attachment stream needs a client without a limit.
The page's unary calls, such as `WriteTerminal`, use the same client with the test's lifetime context.
A `WriteTerminal` call that never answers therefore holds the check at that step, and neither the wait at the editor gate nor the page's output deadline can fire.
The timer of an attachment's first frame can also run up to one extra window of 10 seconds past the outer polling deadline.
What must hold: the unary terminal calls of the paired checks use the ordinary bounded client or a short context deadline of their own.
Where: `wholeModeStreaming` in `src/server/integration/link/interactive_whole_mode_test.go`; `restCPage.write` and `restCPage.connect` in `src/server/integration/link/stage_two_rest_c_terminals_test.go`.
It does not block the move.

## 2022. A change of level does not reach an interactive agent, and a lowering stops it

Priority: P2. Area: agents.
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

Priority: P2. Area: agents.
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

Priority: P3. Area: agents.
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

Priority: P3. Area: agents.
Found on 2026-12-06 by a read of the permission code. State: open.
The keeper denies a permission request of an interactive agent after 24 hours minus one minute, with a text that says so.
This follows rule 23 of `docs/specs/2026-12-04-interactive-parity-design.md`, which the owner confirmed on 2026-12-06, because the program's hook has a time limit.
A request in the ACP mode waits without a time limit while its turn runs, by `docs/specs/2026-12-01-permissions-design.md`.
The two modes therefore differ for a request that the owner leaves open for a day.
What must hold: the permissions design names this difference as a limit of the interactive mode, or both modes give a request the same time limit.
Where: `nativeGateTimeout` and `nativeGateMargin` in `src/client/internal/runner/native_gate.go`; "A request travels as an event, and its answer as a command" in `docs/specs/2026-12-01-permissions-design.md`.
It does not block the move, because the Agent Client Protocol mode stays the default.

## 2026. On Antigravity the level Automatic review is the same as Edit without asking, and the website does not say so

Priority: P2. Area: agents.
Found on 2026-12-06 by a read of the permission code. State: open.
The profile of Antigravity gives the levels Edit without asking, Automatic review and Full access the same agent mode `accept-edits`.
At Automatic review, Antigravity therefore has no reviewer of its own, and a command is a request card as at Edit without asking.
The website's text for Automatic review says that the harness may approve, ask or refuse an action, and that edit mode is used when no automatic mapping is configured.
It does not name Antigravity, so the owner cannot tell that the level changes nothing on Antigravity.
What must hold: the website shows that Automatic review on Antigravity is the same as Edit without asking, or it does not offer that level for Antigravity.
Where: `antigravityProfile` in `src/client/internal/runner/profile_antigravity.go`; `service.permission_hint.automatic_review` in `src/client/ui/src/texts/en.json`; `docs/specs/2026-12-03-antigravity-harness-design.md`.
It does not block the move.

## 2027. An agent can write the folder from which Claude Code reads its user settings

Priority: P2. Area: agents. It waits for the penetration test.
Found on 2026-12-06 by a read of the permission code. State: open, for the penetration testing sprint.
The sandbox shows the agent's harness folder as writable.
A Claude Code start with agent files opens its session with the setting source of the user, and that source reads `settings.json` of `CLAUDE_CONFIG_DIR`, which is the agent's harness folder.
An agent might therefore write permission rules, a mode or hooks into that file.
Whether this widens the agent's permissions during its session or at a later start is not verified.
What must hold: the penetration test tries to widen an agent's permissions through the settings file of its harness folder, and a confirmed fault gets an issue of its own.
Where: the writable `HarnessFolder` in `NewPlan` of `src/runner/internal/sandbox/plan.go`; `UserSettings` in `src/client/internal/runner/acp.go`; `claudeAgentSettingSources` in `src/client/internal/runner/agent_files.go`.
It does not block the move.

## 2029. A Codex start from an older description loses the sentence about the permission level

Priority: P3. Area: agents.
Found on 2026-12-05 by the second review of the owner's four decisions of 2026-12-05 (finding M2). State: open.
A saved signed-in Codex description from before the field of levels offers all five permission levels on the website.
The server lets such a start through, because a description without levels sets no limit.
The client then finds no Codex mode for "Ask before every change" and refuses the start as a generic choice result.
The thread shows "The harness refused the selected agent choice.", so the owner cannot tell whether the model, the effort or the level is wrong.
What must hold: a missing mode of the harness profile has its own reason in the link's start report, the thread shows the catalog's sentence about the permission level for it, and a resume uses the same reason.
Where: `configure` in `src/client/internal/runner/acp.go`; `startFailureReason` in `src/server/internal/agents/reports.go`; the start reason in `src/client/ui/src/screens/chat.tsx`.
It does not block the move.

## 2031. The set-up of a repository loses the reason about the permission level when a newer description arrives during the clone

Priority: P3. Area: repositories.
Found on 2026-12-05 by the second review of the owner's four decisions of 2026-12-05 (finding m2). State: open.
A set-up at "Ask before every change" can be sent while an older signed-in Codex description has no levels.
If the current description arrives before the clone report, the later check refuses the start and keeps the clone.
The repository screen then shows only "The clone on {machine} is stored, but the repository agent could not start on it."
The refusal before the clone already returns the catalog's sentence about the permission level.
What must hold: the report of the clone keeps the specific reason of the set-up, and the repository screen shows the catalog's sentence about the permission level.
Where: `startSetupAgent` in `src/server/internal/projects/setup.go`; `ApplyRepositoryCloned` in `src/server/internal/projects/repository_reports.go`; the set-up reason in `src/client/ui/src/screens/service.tsx`.
It does not block the move.

## 2032. The Tests view hides why the source of a run was refused

Priority: P2. Area: tests and actions.
Found on 2026-12-05 by the second review of the owner's four decisions of 2026-12-05 (finding m4). State: open.
When the checkout of a run's source fails the check of the folder's identity, the server stores the reason of a changed folder in `TestRun.failure`.
The agent that reads the run receives the reason.
The owner's detail of the run shows only "Errored" and "No suites".
What must hold: the detail of the run shows the stored reason through the text catalog, and the reason stays when the check of identity uses Git information.
Where: `testSourcePacked` in `src/server/internal/testruns/owner_runs.go`; `RunDetail` in `src/client/ui/src/screens/tests.tsx`.
It does not block the move.

## 2034. A qualified label of a sprint or a task in a board post does not link to the server's record

Priority: P3. Area: teams and board.
Found on 2026-12-06 by the second review of the owner's four decisions of that day (finding M2). State: open.
The board turns a label such as `3D-ZZZ-3` or `LS-A01-12` in a post into a link through `linkify`.
That function compares the whole text with a sprint's `label`.
The server sends a sprint's label as its local number alone, such as `3`.
It sends the project's code and the repository's letters in separate fields.
Task labels are local too, such as `3.2`.
On a live server, therefore, a qualified label stays plain text on the message board, also one with the code ZZZ.
This was so before the code ZZZ, too.
What must hold: a qualified label is resolved from the repository's letters, the project's code and the local label of a record in the post's project, and a task keeps its sprint's number, so that task 2 of two sprints stays apart. A browser check exercises the link against server records.
Where: `linkify` in `src/client/ui/src/screens/messages.tsx`; `src/client/ui/src/labels.ts`; `src/client/ui/src/server/work-records.ts`; `src/server/internal/board/sprints.go`; `src/server/internal/board/tasks.go`.
It does not block the move.

## 2035. A fresh session's opening message shows the edited project goal instead of the lead's original goal

Priority: P3. Area: chat.
Found on 2026-12-06 by the second review of the owner's four decisions of that day (finding m4). State: open.
When a lead's saved session is gone, the resume reads the project's current goal in `resumeFolder`.
It uses that goal both for the agent's input and for the opening item of the new session.
After the owner edits the project's goal in Project Settings, the opening item therefore shows the edited goal where the original goal belongs.
What must hold: the opening item keeps the lead's original goal, for instance from the lead's first item, and the agent still receives the current goal, the steps of the phase and the follow-up, in their order. A check resumes a lead after a goal edit.
Where: `resumeFolder` in `src/server/internal/agents/workers.go`; the opening item in `src/server/internal/agents/resume.go`; the goal's edit in `src/server/internal/projects/project_settings.go`.
It does not block the move.

## 2036. The thread draws two consecutive blank lines of the opening goal as one

Priority: P3. Area: chat.
Found on 2026-12-06 by the second review of the owner's four decisions of that day (finding m5). State: open.
The server keeps the goal's whitespace as the owner typed it.
The shared rich-text renderer skips every blank line between paragraphs.
A goal whose sections are parted by two blank lines therefore looks like one whose sections are parted by a single blank line.
What must hold: the opening goal is drawn with the blank lines that the owner typed, and the browser case of issue 1967 has a goal of several lines with two blank lines.
Where: `richBlocks` in `src/client/ui/src/ui.tsx`; the owner's row in `src/client/ui/src/screens/chat.tsx`; `src/client/ui/e2e/thread-text.spec.ts`.
It does not block the move.

## 2037. A machine's approval can show Offline while its first stream is live, and a displaced stream's held frame has no test

Priority: P3. Area: server.
Found on 2026-11-27 by the fifth review of the built server stream, and recorded on 2026-12-06, because the closing of issue 1667 left both findings unrecorded. State: open.
Both findings are minor.
The reply to an approval of a machine can show the machine as Offline while its first stream is still live.
No test covers a frame of a displaced stream that arrives while the publication of its replacement is held.
What must hold: the reply to an approval shows the state of a machine whose stream is live, and a test sends a frame on a displaced stream while the replacement's publication is held.
Where: `ApproveClient` in `src/server/internal/machines/records.go`; `src/server/internal/link/stream.go`.
It does not block the move.

## 2039. A machine paired through a moved website port is stranded by the next move

Priority: P3. Area: installation.
Found on 2026-12-06 by the second review of plain Hypertext Transfer Protocol (HTTP) on the local network. State: open.
With no public address saved, the owner applies a new website port and pairs a machine from that page over plain HTTP.
The machine's token and its saved enrollment carry the moved port.
The stack keeps its original publication only to carry machine traffic through a move of the website port.
A later move removes the moved port's mapping, and the machine keeps retrying an address that no longer answers.
What must hold: a token issued from a moved stack listener names the browser's host with the stable machine port, a saved public address stays authoritative, and the moved-port check pairs a machine from the moved page before it moves the port again.
Where: `IssueToken` and its default address in `src/server/internal/machines/tokens.go`; the website relay in `deploy/compose.yaml` and `deploy/stack-service.sh`; the moved-port check in `deploy/test/stack-web.sh`.
It does not block the move.

## 2040. The old plain website port keeps serving the page to network browsers after a move

Priority: P3. Area: installation.
Found on 2026-12-06 by the second review of plain Hypertext Transfer Protocol (HTTP) on the local network. State: open.
After a move of the website port, the original publication stays for the machines.
The website gate tests the effective port only for loopback hosts.
A bookmark to the original port at the server's network name therefore still opens the website.
What must hold: the gate applies the effective-port test to the stack's plain network browser traffic too, the machine routes on the original port and the configured proxy route keep working, and the moved-port check also sends a network host.
Where: the website gate in `src/server/internal/settings/website.go`; the `(app)` rules in `deploy/Caddyfile`; the moved-port check in `deploy/test/stack-web.sh`.
It does not block the move.

## 2041. The trusted proxy paired check replaces the issued token's address

Priority: P3. Area: tests and actions.
Found on 2026-12-06 by the second review of plain Hypertext Transfer Protocol (HTTP) on the local network. State: open.
`TestMachineOnlineThroughTrustedProxy` brings a machine online through the documented proxy at the root and under a prefix.
The fixture's join helper replaces the issued token's address whenever it differs from the test's target.
The check therefore passes even when the server stops putting the proxy's address or path into its tokens.
What must hold: the check saves the proxy's address as the public address through the server before it issues each token, requires the issued address and an empty certificate pin, and passes the issued token to the client unchanged.
Where: `src/server/integration/link/trusted_proxy_test.go`; the join helper in `src/server/integration/link/fixture_test.go`.
It does not block the move.

## 2042. The network binding does not publish on Internet Protocol version 6

Priority: P3. Area: installation.
Found on 2026-12-06 by the second review of plain Hypertext Transfer Protocol (HTTP) on the local network. State: open.
The guide's setting `LGTM_WEB_ADDRESS=0.0.0.0` publishes the website and its plain display ports only on Internet Protocol version 4 (IPv4).
An owner on an Internet Protocol version 6 (IPv6) network can give the client a valid bracketed address, but the stack does not answer there.
The paired check of enrollment on the network skips a computer without a non-loopback IPv4 address.
What must hold: the stack can publish the website and its plain display ports on an IPv6 address when the owner chooses it, the default stays loopback, and a paired check covers a non-loopback IPv6 listener on a test computer that has one.
Where: the network section of `deploy/README.md`; the web ports in `deploy/compose.yaml`; `src/runner/internal/transport/transport.go`; `src/server/integration/link/lan_http_test.go`.
It does not block the move.

## 2044. A page of another site can reach a stack on plain HTTP through a name that resolves to the server's address

Priority: P2. Area: server. It waits for the penetration test.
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

Priority: P3. Area: runner.
Found on 2026-12-06 by the builder of the repair of the paired checks. State: open, a record and not a fault.
With a keeper, the client ends a start's command when it numbers the keeper's start report (`takeStarted`).
The goal's receipt follows that report and reaches the client as a report of its own.
The result's last event number is the client's watermark when the result is saved, so it names the start report or the receipt, depending on timing.
The server applies the result correctly either way, and `TestSprintFiveHistoryEffects` accepts both.
What must hold: a later change that stages work on the watermark of a start's result does not assume that the watermark names the start report.
Where: `takeStarted` in `src/client/internal/runner/keeper_client.go`; `writeFinishedReceipt` in `src/runner/internal/link/receipts.go`; `testHistoryRetainedStart` in `src/server/integration/link/sprint_five_history_test.go`.
It does not block the move.

## 2046. Terminals and previews refuse an attached linked worktree outside the managed folder

Priority: P2. Area: repositories.
Found on 2026-12-06 by the second review of issue 2033. State: open.
An attached folder can be a linked worktree outside the client's folder of worktrees.
Its roots pass the rule of identity, and a start opens it.
A terminal and a preview then open the folder through `Locator.Open`, which requires an attached checkout's Git folder to equal its common Git folder.
The terminal reports that the checkout was not found, and the preview reports an unknown checkout.
What must hold: a checked attached target opens through a locator path that accepts a linked worktree and keeps the checkout's permissions, and a test drives both entry points with an attached linked worktree.
Where: `src/runner/internal/serve/dispatch.go`; `Run` in `src/runner/internal/previews/run.go`; `src/client/internal/app/client.go`; `Open` in `src/runner/internal/checkout/paths.go`.
It does not block the move.

## 2047. Ordinary folder commands do not report the roots that they saw

Priority: P3. Area: repositories.
Found on 2026-12-06 by the second review of issue 2033. State: open.
The server learns the root commits of a folder from a look, an Add, a clone and the start of an agent.
A terminal, a preview, a label update, an action, the pack of a test source, a branch log, a merge, a push and the sync after a hosted merge each open the folder and see its roots, but none of them reports the roots.
A folder that got its first commit outside an agent therefore keeps an empty saved set, and the server keeps sending targets without roots.
A later checkout with another history at the same path then passes the rule of identity.
What must hold: each of these commands returns the roots that it observed through its existing reply or report, and the server applies them to the exact attachment with `foldertarget.RecordRoots`.
Where: `RecordRoots` in `src/server/internal/foldertarget/target.go`; `CheckTarget` in `src/runner/internal/folders/identity.go`; the handlers of these commands under `src/runner/internal/`.
It does not block the move.

## 2048. Set Up can attach a clone whose history shares no root with the repository's

Priority: P3. Area: repositories.
Found on 2026-12-06 by the second review of issue 2033. State: open.
The owner tracks an address and adds a checkout without starting a repository agent.
When the hosted repository is created again from scratch, Set Up on another machine can clone a history that shares no root with the stored set.
The clone's report inserts the folder and schedules the agent.
An Add would refuse the same roots for that repository.
What must hold: the server compares the clone's roots with the locked set of the repository before it stores the folder or starts the agent, and the roots are checked while the clone is staged, so that a refused clone leaves the destination free.
Where: `SettleCloneCommand` in `src/server/internal/projects/setup.go`; `src/server/internal/projects/repository_reports.go`.
It does not block the move.

## 2049. Make treats a matching base name in a home-relative workspace as occupied, and a late creation report is not matched to its creation

Priority: P3. Area: repositories.
Found on 2026-12-06 by the second review of issue 2033. State: open.
With the workspace set to the home folder (`~`), Make for a name is refused when any attached checkout elsewhere has the same base name.
The refusal comes before the machine is asked, even when the real destination is unused.
The form `~/name` can also confuse two absolute paths that share that ending.
A late creation report reuses any attachment found at the resulting path, with no evidence that it came from that creation.
What must hold: the exact destination is resolved on the machine before the server checks whether it is taken, and a late report is matched to the operation that published that destination.
Where: `attachedDestination` and `repositoryCreationRoot` in `src/server/internal/projects/create_repository.go`; `src/server/internal/projects/repository_reports.go`.
It does not block the move.

## 2050. A refused file-label command gives the owner no folder reason

Priority: P3. Area: repositories.
Found on 2026-12-06 by the reviews of issue 2033. State: open.
The client refuses a `FileLabels` command whose folder is gone, is not a Git repository or holds another repository.
`fileLabelsOutcome` then ends the command as failed without a reason.
The client's log keeps the sentence of the fault.
`CommandResult` of the link contract has no field for it, so the website cannot show which fault the folder has.
What must hold: a new field of the link's command result carries the reason, and a place on the website shows it.
Where: `fileLabelsOutcome` in `src/runner/internal/link/runner_commands.go`; `CommandResult` in `src/contracts/proto/lgtm/link/v1/commands.proto`.
It does not block the move.

## 2051. The lead's banner groups two folder faults under one reason

Priority: P3. Area: agents.
Found on 2026-12-06 by the reviews of issue 2033. State: open.
A start whose attached folder is not a Git repository and a start whose folder holds another repository both report `AGENT_REPORT_REASON_FOLDER_CHANGED`.
The banner of the failed lead shows "The repository folder changed." for both.
Only the note under the banner carries the client's sentence of the fault.
What must hold: two new values of `AgentReportReason`, their mapping on the server and two texts in the catalog let the banner name each fault.
Where: `AgentReportReason` in `src/contracts/proto/lgtm/link/v1/agents.proto`; `src/server/internal/agents/reports.go`; the lead's failure banner in `src/client/ui/src/screens/chat.tsx`; `mission.lead_failure.folder_changed` in `src/client/ui/src/texts/en.json`.
It does not block the move.

## 2052. A folder renamed during a running sweep can have its files moved

Priority: P2. Area: git. It waits for the penetration test.
Found on 2026-12-06 by the narrow look at the scratch sweep of issue 2033. State: open, for the penetration testing sprint.
The sweep checks the main checkout and each linked worktree with `folders.OpenBound`, closes the checked directory, and later opens the checkout again by its path to move files.
A folder renamed into that path between the check and the move is swept without a check.
A disposable test in the look did this with the main checkout while `git worktree list` ran, and the sweep moved the only copy of the replacement's scratch file.
A linked worktree has the same gap, and so does a restore, which opens the checked destination again by its name.
What must hold: the sweep keeps each checked checkout open and works through that directory descriptor, checks before each move that the held directory has the accepted Git association, and checks the main checkout again just before expiry.
Where: `Sweep`, `worktrees`, `archiveOld` and `RestoreArchived` in `src/runner/internal/labels/archive.go`.
It does not block the move.

## 2053. The remote of a repository is refreshed from any of its folders

Priority: P3. Area: repositories.
Found on 2026-12-06 by the first review of issue 2033. State: open.
The server replaces a repository's stored remote when a folder of that repository reports a usable remote that differs from it.
A repository can have two folders whose remotes differ, for example one through the Hypertext Transfer Protocol Secure (HTTPS) and one through the Secure Shell (SSH).
Each look or Add of one of those folders then changes the stored remote back to its own.
What must hold: a look or an Add of one folder does not replace a remote that another folder of the same repository reports.
Where: `recordFolderReport` in `src/server/internal/projects/reports.go`.
It does not block the move.

## 2054. Checks of the interactive mode and of history that fail under load

Priority: P3. Area: tests and actions.
Found on 2026-12-06 at the merge of the removal of the attachment mark (issue 2033). State: open.
The paired check `TestSprintFiveHistoryEffects` still races in its case `LostCancellationTerminal/LostEnd`, with "The fresh cancellation result did not name its terminal evidence."
The paired check `TestStageTwoRestA5MergesAndConflicts` failed once in a full run with "The agent of this checkout is working".
In the run of every paired check at this merge, four at a time beside the server's pool, `TestIsolationPrivateNetwork` failed once, with the messages that the first agent's fetches were refused and that its resume on the machine without the network helper pasta was refused as unavailable.
In the same run, the case `StopOffline` of `TestSprintFiveTermination` timed out waiting for the final stopped lead, which is its second such failure after issue 1840. Issue 2551 repaired its cause.
Both passed on their first run alone.
`TestSprintFiveHistoryEffects` and `TestStageTwoRestA5MergesAndConflicts` passed in that run.
Issue 1983 holds the runner checks that fail under a long temporary folder.
What must hold: each of these checks passes under the load of a full run, without a longer fixed wait hiding a fault.
Where: `src/server/integration/link/sprint_five_history_test.go`; `src/server/integration/link/stage_two_rest_a_git_test.go`; `src/server/integration/link/isolation_network_test.go`; `src/server/integration/link/sprint_five_lifecycle_test.go`.
It does not block the move.

## 2057. A Stop from the preceding turn can withhold a delivery after Return

Priority: P3. Area: agents.
Found on 2026-12-06 by the first review of delivery without a marker, finding 5. State: open.
An owner's prompt can displace a keeper delivery while the keeper is pasting.
The keeper can write Return while the preceding turn's Stop waits for transcript output.
When the delivery's matching hook arrives, the transcript reader applies the waiting Stop first.
The Stop withholds the delivery, so the hook opens an owner turn and the server can send the delivery again.
What must hold: the returned delivery stays eligible across the preceding Stop until its receipt or the end of its hold. The keeper uses the incoming prompt identifier to decide which turn took the delivery. A check shows that a pending Stop followed by the matching hook settles the delivery once without a withheld report.
Where: `src/client/internal/runner/native_transcript_session.go` and `src/client/internal/runner/interactive_session.go`.
It does not block the move.

## 2059. An en dash in a literal paste tag can make a delivery repeat

Priority: P3. Area: agents.
Found on 2026-12-06 by the second review of delivery without a marker, finding 2. State: open.
The pinned program escapes a literal tag such as `<pasted–content>` inside a wrapped paste by inserting a backslash after the opening bracket.
The keeper recognises the underscore and hyphen forms of the tag, so the hook with an en dash misses its receipt.
The server can then resend a message the program already took.
What must hold: the receipt comparison handles the pinned program's wrapper tag escaping for Unicode separators and preserves ordinary backslashes. The pinned-program check shows that the hook for a four-line paste ending in the literal tag settles the delivery once.
Where: `nativeSamePrompt` in `src/client/internal/runner/interactive.go` and `keeper_receipt` in `scripts/real-program-check/checks.py`.
It does not block the move.

## 2060. A queued prompt beginning with a literal shell tag loses its delivery record

Priority: P3. Area: agents.
Found on 2026-12-06 by the second review of delivery without a marker, finding 3. State: open.
The keeper accepts a prompt hook for a delivery such as `<bash-input>example</bash-input>` while another turn runs.
After that turn ends, the program writes a user record with `promptSource: "queued"` under the delivery's own prompt identifier.
The shared text filter drops the record by its shell tag prefix, so the delivery stays unbound and unreported.
What must hold: the filter uses transcript source metadata to identify local shell records. A queued record can corroborate an accepted hook when its text begins with a shell tag. A transcript check shows that the record binds its own identifier and reports the delivery once.
Where: `src/client/internal/runner/native_transcript.go` and `src/client/internal/runner/native_transcript_session.go`.
It does not block the move.

## 2061. A bare image path can become an attachment in place of the delivery text

Priority: P3. Area: agents.
Found on 2026-12-06 by the second review of delivery without a marker. State: open.
When a message contains only the absolute path of a readable image in the checkout, the pinned program can treat the paste as an image attachment.
The program can strip the slash guard while resolving the file and remove the path from the prompt text.
The resulting hook can fail to settle the delivery.
What must hold: the prompt preserves the path as text. A pinned-program check with a disposable image verifies the hook text, the model request and the absence of an image attachment.
Where: `nativeOrdinary` in `src/client/internal/runner/interactive.go` and the real-program checks in `scripts/real-program-check/checks.py`.
It does not block the move.

## 2063. Saving the website binding can change another setting or start a queued launch with the old binding

Priority: P3. Area: installation. It waits for the penetration test.
Found on 2026-12-06 by the review of the binding work for issue 2043. State: for the penetration test list or later.
The writer matches physical lines, so it can rewrite what looks like a binding assignment inside a different setting's multiline quoted value.
Docker Compose also accepts a colon as an assignment delimiter, so a later colon-delimited assignment can survive the rewrite and take precedence on the next launch.
The launcher copies its settings before it takes the state lock, so a launch that waits for the lock can use an older binding.
What must hold: the writer preserves unrelated multiline values and updates the binding across the assignment forms that Docker Compose accepts. The launcher selects, copies and validates its settings while holding the same state lock as the binding writer. Checks cover all three cases and verify that a queued launch sees the saved binding.
Where: `set_web_address` in `deploy/web-address.sh` and the settings snapshot and state lock in `deploy/up.sh`.
It does not block the move.

## 2064. Saving a standing permission rule at the change feed limit rolls back the answer

Priority: P3. Area: agents.
Found on 2026-12-06 by the review of standing rule management for issue 2028, finding 2. State: open.
When 255 requests are waiting in one project on one machine and match a new standing rule, choosing Always can roll back the whole write.
The server records 255 request changes, one wake for the machine's command queue and one change for the new rule.
The 257 feed references exceed the store's limit of 256 references in one write.
The requests stay open and the rule is absent.
What must hold: the server uses the existing request watch refresh event to combine request changes when the batch would exceed the feed limit. A check with 255 matching requests shows that the answers and their commands commit, the rule appears on its watch and the request watch shows the closed requests.
Where: `src/server/internal/requests/answer.go`, `src/server/internal/link/outbox.go` and `src/server/internal/store/feed.go`.
It does not block the move.

## 2065. The full check set takes too long

Priority: P3. Area: tests and actions.
Found on 2026-12-06 in the full check run after the merge. State: open, after the owner's sign-in.
On a machine with 40 cores, the server pool took 13 minutes with 6 workers.
The 288 paired checks took 13.5 minutes with 5 running at a time.
The elapsed times do not show how much time went to database setup, the race detector or individual tests.
What must hold: before changing the checks, measure time per package and per test, time spent setting up the database and time spent in the race detector. State a time budget for the full check set and verify that it meets that budget.
Where: `scripts/go-test-pool.sh`, `deploy/test/with-postgres.sh`, `src/server/` and `src/server/integration/link/`.
It does not block the move.

## 2066. The paired checks and browser suite need a second machine

Priority: P3. Area: tests and actions. It waits for a check on another computer.
Found on 2026-12-06 in the review of full check times. State: decided by the owner on 2026-12-06, to be built after the owner's sign-in.
A second Linux machine on the local network will serve as a second test runner.
It needs the Go toolchain, Node.js and the browsers used by the browser suite.
It also needs a script that synchronises the tree before the checks run.
What must hold: the second machine runs the paired checks and the browser suite from the synchronised tree and returns their results.
Where: `src/server/integration/link/`, the browser suite in `src/client/ui/` and the planned tree synchronisation script.
It does not block the move.

## 2067. The macOS agent still needs a check with a locked keychain and a confinement check

Priority: P2. Area: agents. It waits for a check on another computer.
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

Priority: P2. Area: sign in.
Found on 2026-12-06 when the owner decided how a Mac gets a sign-in. State: decided by the owner on 2026-12-06, to be built.
The server is the only source of a harness sign-in for a Mac under the new decision.
The machine's keychain is outside that sign-in path.
What must hold: the website omits “Use my existing sign-in” for a machine running macOS. No client path reads or writes the keychain. This settles issues 1670 and 1811 when built.
Where: the sign-in choices in `src/client/ui/src/screens/service.tsx`, the sign-in paths in `src/client/internal/runner/` and `docs/specs/2026-12-02-server-holds-every-sign-in-design.md`.
It does not block the move.

## 2073. The terminal attachment does not say when every page can type

Priority: P3. Area: contract.
Found on 2026-12-06 during the signed-in Claude Code check. State: open.
An agent terminal accepts keys from every attached page and refuses a request to take over.
The first attachment frame leaves `holdsInput` false, which is omitted in the JavaScript Object Notation response.
The website allows input based on the terminal's agent identity.
What must hold: the terminal contract explains how to recognize shared input and when `holdsInput` describes an exclusive holder.
Where: `src/contracts/proto/lgtm/v1/terminals.proto`, `src/server/internal/terminals/attach.go` and `src/client/ui/src/server/terminals.ts`.
It does not block the move.

## 2074. A tool card still waits after stop closes its permission request

Priority: P2. Area: chat.
Found on 2026-12-06 during the signed-in Claude Code check. State: open.
Stopping a worker ended its open write request as agent ended.
The worker stopped, but its tool card still showed the write as pending.
In the same check, cancelling a reply closed its command request and marked the tool as failed.
What must hold: when a stop closes a request for a tool that can no longer run, the stored tool card shows that the tool ended.
Where: `ApplyAgentEnded` in `src/server/internal/agents/reports.go`, `src/server/internal/requests/close.go` and `src/server/internal/agents/output.go`.
It does not block the move.

## 2075. A worker's stop can wake its lead during team shutdown

Priority: P2. Area: teams and board.
Found on 2026-12-06 during the signed-in Claude Code check. State: open.
Stopping the worker first delivered a worker-stopped notice to its idle lead.
The notice opened a fresh lead turn before the lead's own stop arrived.
A worker-finished notice in the follow-up also reached the lead during its approval turn and prompted more work.
What must hold: a team stop prevents worker-ended notices from starting or extending model turns while the team stops.
Where: `workerChanged` in `src/server/internal/agents/workers.go` and `deliverNoticeNow` in `src/server/internal/agents/sweep.go`.
It does not block the move.

## 2076. The usage ledger can miss interrupted turns and terminal work

Priority: P2. Area: usage.
Found on 2026-12-06 during the signed-in Claude Code check. State: open.
The transcript of a worker stopped at a permission request held 22,763 tokens for a model response, including cached input and output.
The usage ledger returned no amount for that worker.
The terminal's successful compaction produced no separate ledger amount. The check did not measure how many tokens the compaction used.
What must hold: the ledger preserves available counts for interrupted turns and accounts for terminal work where the program exposes its usage. It counts each response once.
Where: `src/server/internal/usage/ledger.go` and the usage and transcript readers in `src/client/internal/runner/`.
It does not block the move.

## 2077. A real-program check can spend its token budget before its first reading

Priority: P3. Area: tests and actions.
Found on 2026-12-06 during the signed-in Claude Code check. State: open.
The first reading returned 232,923 tokens against a ceiling of 100,000 tokens after both run modes and the team had already started.
A start that reaches its first model request can cost about 46,000 cache-write tokens on its own. The interactive file-write run recorded 46,508 cache-write tokens.
What must hold: the check counts ordinary input, cache writes, cache reads and output. It reads usage after each step and reserves enough of the ceiling before starting the next turn or agent. An omitted usage group counts as zero in the returned ledger and gives no proof of zero spend.
Where: `src/server/internal/usage/prices.go` and the real-program check procedure. Issue 2076 holds the missing ledger counts.
It does not block the move.

## 2078. A removed test repository can leave changed linked worktrees on disk

Priority: P3. Area: repositories.
Found on 2026-12-06 during cleanup of the signed-in Claude Code check. State: open.
The repository left the website after its projects were archived and it was untracked.
Four linked worktrees that held untracked test files stayed on disk and in Git's worktree list.
Ordinary removal deliberately preserves those files.
What must hold: when the owner explicitly chooses to purge a disposable repository, the product lists the retained worktrees and files and asks for confirmation before removing them and their worktree registrations.
Where: `removeWorktree` in `src/client/internal/runner/worktree.go` and `UntrackRepository` in `src/contracts/proto/lgtm/v1/projects.proto`.
It does not block the move.

## 2079. A stop reply can arrive before archive and removal are ready

Priority: P3. Area: contract.
Found on 2026-12-06 during the signed-in Claude Code check. State: open.
A successful `StopAgent` reply acknowledged the stop request while the client was still stopping the agent.
Immediate archive and repository removal requests were refused because the agent had not stopped.
They succeeded after the agent watch showed the stop and release of the folder.
What must hold: the application programming interface documents which watch state a caller waits for before retrying archive or removal, or provides a way to await completed stop and folder release.
Where: `StopAgent` in `src/server/internal/agents/actions.go`, `src/server/internal/projects/project_settings.go` and `src/server/internal/projects/removal.go`.
It does not block the move.

## 2080. InspectFolder gives the same error for a missing or malformed request key

Priority: P3. Area: contract.
Found on 2026-12-06 during the signed-in Claude Code check. State: open.
`InspectFolder` requires the `Lgtm-Request-Key` header.
Omitting it gives the same invalid-key response as a malformed value.
A retry with the header succeeded.
What must hold: the response for a missing key names the required header. The response for a malformed key identifies the header without echoing its value.
Where: `src/contracts/proto/lgtm/v1/projects.proto`, `src/server/internal/projects/operations.go` and `src/server/internal/store/receipts.go`.
It does not block the move.

## 2081. Finish sign-in can leave an authorization code in the command outbox

Priority: P2. Area: sign in. It waits for the penetration test.
Found on 2026-12-06 in the sign-in review. State: open, for later security work.
The sign-in write receipt records a digest of the submitted code.
The associated command stores the full code and Return in its database payload while the machine has yet to settle it.
What must hold: the server keeps the durable receipt and sequence without writing the authorization code to the command outbox.
Where: `SendSignInInput` in `src/server/internal/signins/attempts.go` and `EnqueueCommand` in `src/server/internal/link/outbox.go`.
It does not block the move.

## 2082. A code entered in the Claude Code terminal can appear in its output

Priority: P2. Area: sign in. It waits for the penetration test.
Found on 2026-12-06 in the sign-in review. State: open, for later security work.
Finish sign-in marks its input as an authorization code so the client can mask any echo.
Typing or pasting the same code directly into Show terminal sends ordinary keystrokes.
If the program echoes them, the attempt's mask can miss the code.
What must hold: a code entered at the Claude Code sign-in prompt is masked in the output, including when entered through Show terminal.
Where: `TerminalPanel` and `SignInPanel` in `src/client/ui/src/live/signin.tsx`, and the input writer in `src/client/internal/runner/signin_terminal.go`.
It does not block the move.

## 2083. Codex device sign-in has no open terminal panel

Priority: P3. Area: sign in. It waits for the owner.
Found on 2026-12-06 in the sign-in review. State: open.
The pending Codex attempt shows its verification address and device code.
The website omits the terminal panel for a device-code attempt.
What must hold: the Codex flow presents its verification address and device code in a panel that opens with the attempt, with the address still clickable.
Where: `TerminalAttempt` in `src/client/ui/src/signins.tsx` and `src/client/ui/e2e/sign-ins-codex.spec.ts`.
It does not block the move.

## 2086. Joining a Linux machine does not prove it is ready to run agents

Priority: P3. Area: installation.
Found on 2026-12-06 during the served install on a second Linux machine. State: open, for the installation check.
A Linux client can join, be approved and come online before a harness is installed or the isolation probe succeeds.
The client reports missing isolation if it finds neither an eligible system bubblewrap nor its pinned copy.
The website shows the isolation probe in machine details and shows harness installation from the inventory.
Commit `86b4f92b` fixed the missing-program display. The Harnesses page and machine details identify the missing program, show its sign-in as “Not checked”, and offer no sign-in check for it on that machine. The browser check in `src/client/ui/e2e/harness-install-output.spec.ts` covers this with a stale account result in the fixture.
What must hold: the served-install check records enrollment and agent readiness separately. A machine with those prerequisites missing still joins, and the machine and harness views show the reported limits.
Where: `Join` and `newIsolation` in `src/client/internal/app/client.go`, `src/runner/internal/sandbox/probe.go`, `src/runner/internal/harness/scan.go` and `src/client/ui/src/screens/service.tsx`.
It does not block the move.

## 2087. An enrolled client needs one shared address for server failover

Priority: P3. Area: installation. It waits for the owner.
Found on 2026-12-06 in the check of two servers on two machines. State: open.
The client stores one server address when it joins and calls that same address when it reconnects.
The enrolled client stayed disconnected while the standby served on its separate address and reconnected when the original address answered again.
The deployment needs one shared address in front of both servers. An enrolled client should reconnect through it after the standby takes over without joining again.
The client saves the address in `src/runner/internal/enroll/join.go` and uses it in `src/runner/internal/link/session.go`.
It does not block the move.

## 2088. Claude Code interactive mode is unavailable on macOS

Priority: P2. Area: agents.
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
Where: `src/client/internal/runner/interactive.go`; `src/client/internal/runner/harness_home.go`; `src/client/internal/runner/harness_profile.go`; `src/runner/internal/sandbox/plan.go`; `src/runner/internal/sandbox/seatbelt_darwin.go`; `src/server/internal/agents/run_mode.go`.
It does not block the move.

## 2089. The macOS client starts only after a graphical login

Priority: P2. Area: installation. It waits for a check on another computer.
Found on 2026-12-06 in the first signed-in agent check on a Mac. State: open.
The installer loads the LaunchAgent in the graphical login domain, which already has to exist at install time.
The check found the service running in that domain and absent from the ordinary user domain.
After boot, the LaunchAgent stays unloaded until the user logs in graphically. The check did not reboot the Mac.
The setup instructions should explain this requirement. A Mac expected to take work before login needs a launch configuration that starts and connects after boot without a graphical session.
The installer chooses the launch domain in `deploy/install-client.sh`. The service is defined in `deploy/dev.lgtmstudio.client.plist`.
It does not block the move.

## 2090. Claude Code startup searches the macOS keychain with a server token set

Priority: P3. Area: sign in. It waits for a check on another computer.
Found on 2026-12-06 in the first signed-in agent check on a Mac. State: open.
The client supplied the server token and a private harness configuration folder to Claude Code.
The macOS system log showed keychain searches by `security` and keychain initialization by Claude Code during startup.
The agent completed its approved write with no sign-in prompt. The earlier locked-keychain error did not recur, and the check could not establish the lock state in the graphical session.
Identify what invokes `security` and verify that an agent using the server token can complete a turn without a keychain lookup. Issue 2068 holds the broader sign-in change.
The client sets the token and configuration directory in `src/client/internal/runner/harness_profile.go`.
It does not block the move.

## 2091. Agent Git can inherit a credential helper

Priority: P2. Area: git. It waits for the penetration test.
Found on 2026-12-06 while reviewing the Mac agent's startup. State: open.
Agent Git disables prompts and signing but sets no `credential.helper` override. The separate publish path already sets an empty helper.
The agent environment should set `credential.helper` to an empty value so Git does not call a configured helper, including the macOS keychain helper.
The startup trace showed no Git credential-helper call. Issue 2090 holds the keychain searches that were observed.
The agent environment is set in `src/runner/internal/sandbox/plan.go`. The publish path sets its override in `src/runner/internal/publish/push.go`.
It does not block the move.

## 2092. Seatbelt refuses several operations during Claude Code startup

Priority: P3. Area: runner. It waits for a check on another computer.
Found on 2026-12-06 in the first signed-in agent check on a Mac. State: open.
The macOS system log recorded refused reads of `.CFUserTextEncoding` by Claude Code, its adapter, `security`, and Git.
Seatbelt also refused Claude Code reads of the client adapter directory and outbound access to the system log socket. One refusal named a set-user-ID or set-group-ID execution but did not name the executable.
The approved write still succeeded, and the client log did not attribute any of these refusals to the run.
Identify which startup operations the agent needs and verify that those operations work within Seatbelt's confinement.
The macOS sandbox policy is in `src/runner/internal/sandbox/seatbelt_darwin.go`.
It does not block the move.

## 2093. The macOS firewall can interrupt a new server or test listener

Priority: P3. Area: documents.
Found on 2026-12-06 in the macOS checks. State: open.
With the macOS application firewall enabled, it asks once for each new listening program whether to allow incoming connections. This applies to a server or a test program that listens on a Mac.
The macOS client test suite passed after incoming connections were allowed. In the two-server check, the Mac answered through a loopback tunnel, but a direct request timed out and the check did not establish the cause.
The server setup and test instructions for macOS should explain the prompt and how to check that the listener can receive connections.
The client test pool runs through `scripts/go-test-pool.sh`. The server opens its listeners in `src/server/internal/app/start.go`.
It does not block the move.

## 2094. The browser check for following new items in a real lead column can fail under load

Priority: P3. Area: tests and actions.
Found on 2026-12-06 in a full parallel browser run. State: open.
The test “thread unit 3 follows new items in a real lead column and offers Latest when away” failed once in the full run and passed when run alone.
The test should pass in the full parallel run.
The test is in `src/client/ui/e2e/thread-one-component.spec.ts`.
It does not block the move.

## 2106. A join token from the Vite website can name the backend's loopback address

Priority: P3. Area: installation.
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
Where: `behind` in `src/client/ui/vite.config.ts`; `CreateClientToken` in `src/server/internal/machines/records.go`; `PlainPageOrigin` in `src/server/internal/api/session_check.go`; `joinAddress` in `src/server/internal/machines/tokens.go`.
It does not block the move.

## 2107. The Models design does not enumerate every provisional contract and migration cell

Priority: P3. Area: models.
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

## 2110. The clean Linux verification machine has no network tunnel device

Priority: P3. Area: installation. It waits for a check on another computer.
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
Where: "What a machine needs to run agents in a sandbox" in `deploy/README.md`; `network.join` in `src/runner/internal/sandbox/network_linux.go`.
It does not block the move.

## 2111. Pinned bubblewrap can change between the guard's check and execution

Priority: P2. Area: runner. It waits for the penetration test.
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
Where: `runGuardLeader`, `openGuardLaunchMembers` and `guardLaunchMembersMatch` in `src/client/internal/runner/guard.go`; `sandboxCommand` in `src/client/internal/runner/sandbox_launch.go`; `BubblewrapCommand` in `src/runner/internal/sandbox/bubblewrap_linux.go`.

## 2127. Tasks other than builds could avoid review or test evidence

Priority: P2. Area: tests and actions.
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

## 2130. The interactive keeper has not been checked across an installed macOS LaunchAgent restart

Priority: P3. Area: runner. It waits for a check on another computer.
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

Priority: P2. Area: runner. It waits for the owner.
Found on 2026-12-08 while reviewing the isolation used by issue 2088. State: open.
Linux applies memory limits and a central processing unit quota when the systemd user limiter is available.
The macOS limiter is absent.
The machine details report "No limits" for that result.
The agent-count setting does not bound the resources used by each agent and its tools.
What must hold: the macOS resource guarantees are decided and the machine details describe what is enforced.
If limits are added, a test must measure enforcement across an agent and its tool processes.
The details must report the enforced values.
The Linux compilation checks do not establish resource enforcement on macOS.
Where: `src/runner/internal/sandbox/limits_other.go`; `src/runner/internal/sandbox/limits_linux.go`; `MachineIsolationRows` in `src/client/ui/src/screens/service.tsx`.
It does not block the move.

## 2132. Machine details give the same private-network label to different isolation mechanisms

Priority: P3. Area: website. It waits for the owner.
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
Where: `MachineIsolationRows` in `src/client/ui/src/screens/service.tsx`; `src/client/ui/src/texts/en.json`; `src/runner/internal/sandbox/network_other.go`; `src/runner/internal/sandbox/network_linux.go`; `src/runner/internal/sandbox/seatbelt_darwin.go`.
It does not block the move.

## 2133. Real Claude Code hooks and shell tools remain unverified with the macOS Keychain locked

Priority: P3. Area: sign in. It waits for a check on another computer. It belongs together with 2067.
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
Where: `src/client/internal/runner/interactive_darwin_test.go`; `src/client/internal/runner/harness_profile.go`; `src/runner/internal/sandbox/seatbelt_darwin.go`.
It does not block the move.

## 2141. Models has no website controls for grants or fallback history

Priority: P2. Area: models. It waits for the owner.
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
Where: `src/client/ui/src/screens/model-defaults.tsx`; `src/frontend/src/components.tsx`; `src/server/internal/modelpolicy/grants.go`; `src/server/internal/modelpolicy/attention.go`; `src/contracts/proto/lgtm/v1/model_defaults.proto`.

## 2142. The Models acceptance walks do not prove every deployment or provider

Priority: P3. Area: models. It waits for a check on another computer.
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
Where: `deploy/test/realserver/models_test.go`; `src/client/ui/e2e/real-server/models.spec.ts`; `src/server/modeldefaults/journey_acceptance_test.go`; `src/server/internal/modelpolicy/list_upgrade_acceptance_test.go`; `docs/modes.md`.

## 2154. A registry sign-in could lose its method buttons or fail to save the account after approval

State: open. Priority: P2. Area: sign in. It waits for a check on another computer.
On 2026-12-10, a single-node desktop repeated the Claude subscription menu after a click and showed no buttons on the second menu.
Codex reached device approval on the same desktop, and Studio then reported that it could not save a portable account.
Studio now sends the selected button separately from partial terminal input and offers the buttons again whenever the client repeats the menu.
The client keeps the agent's state directory in the account home and skips machine-specific helpers when saving that home.
It restores the saved files in a fresh directory and opens a session before reporting success.
The website and client use the same flow in single-node and multi-node mode.
The regression tests use synthetic accounts. Completing personal subscription approval on macOS still needs verification.
Where: `claudeTokenScanner` in `src/client/internal/runner/signin_screen.go`.

## 2156. A managed Claude subscription login opens the desktop Keychain dialog

Priority: P2. Area: sign in. It waits for a check on another computer.
Found on 2026-12-10 during a single-node sign-in on macOS. State: awaiting verification on the Mac.
After browser approval, the Mac displayed a missing Keychain dialog and the registry login command failed.
Studio had already assigned the account a private home, but the process could still contact desktop credential services.
The macOS client now restricts access to those services when launching a harness with a managed account home.
The restriction applies to login and to sessions that use the account, in both single-node and multi-node deployments.
A subscription sign-in must save its credentials in the private home and pass verification in a fresh home.

## 2162. The Antigravity registry agent can leave Studio waiting for Google approval

State: open. Priority: P2. Area: sign in. It waits for a check on another computer.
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

## 2173. A verified registry account could be unavailable when starting a chat

State: open. Priority: P2. Area: sign in. It waits for a check on another computer.
On 2026-12-11, the account page showed a working Cursor sign-in on a second machine.
The project picker used a machine-wide harness description that could describe a different account.
The automatic lead policy could also refuse a manual chat that explicitly selected Cursor.
The fix needs an end-to-end check with a real provider account on the second machine.

## 2177. Two stopped chats could display their history without demonstrating resumed context

State: open. Priority: P2. Area: agents. It waits for a check on another computer.
On 2026-12-11, a fresh website session retrieved each test agent's original reply after the agent stopped.
A Claude Code repository chat and a Cursor project chat then resumed on their respective machines.
Each received a request to repeat a value that appeared only in its first turn.
Neither produced the requested exact reply.
The check did not establish whether the provider received its previous context.

## 2195. A harness can finish a background job after its agent has ended the turn

State: open. Priority: P2. Area: agents.
On 2026-12-12, a test finished after the lead had promised to report the result.
Studio had no turn left to receive that result.
Managed Claude Code sessions now disable the built-in background task option.
The supplied lead instructions require the agent to check the original job and report its outcome.
A program can still detach itself.
Studio has no general completion notification for those programs.

## 2208. A repository can need a different development environment from the selected machine

State: open. Priority: P3. Area: runner. It waits for a check on another computer.
On 2026-12-12, a repository agent and a project agent both found Node.js 24.14.0 where the [project](../package.json) requires at least 26.13 and less than 27.
The package manager also failed to resolve Corepack metadata inside the agent environment.
The user shell reported pnpm 12.16.1 successfully.
The [client](../src/runner/internal/devenv/resolve.go) now selects installed tools for each checkout.
Each machine needs its own compatible installations.
The Linux sandbox check alternated between two versions in an agent and a test job.
It left the default version unchanged.
The original macOS environment still needs verification.

## 2229. Embedded Models kept the desktop layout and showed ambiguous saved-state styling

Priority: P3. Area: models.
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
Where: `src/client/ui/src/screens/model-defaults.tsx`, `src/client/ui/src/screens/models/layout.ts`, and `src/client/ui/src/css/models.css`.
The original helper conflict is closed by the test-owner correction in commit `0d189bdd` on 2026-12-14.
The panel, selection, and save helpers now follow the actual sheet and complexity control.
Issue 2230 records the remaining direct Low-cell click and modal-navigation assumptions.
The correction applies in all deployment modes.
It does not block the move.

## 2281. The desktop app does not say which program holds its port

Priority: P3. Area: desktop.
Found on 2026-12-13 on the owner's laptop.
The app reports that the local website port is busy and asks to stop the other installation, in `src/client/electron/native.mjs`.
It names neither the port nor the program that holds it, and an earlier copy of the app in the tray is easy to miss.
The message should name the port and the holder.
State: open.

## 2282. The page reported no answer from the server while the local server was running

Priority: P3. Area: desktop.
Reported by the owner on 2026-12-13 in the desktop app, which was started from its disk image and not from the Applications folder.
The page showed that the server did not answer.
Both the local server and the website answered on their ports right afterwards.
Shortly after, the agent's turn errored because the checkout's required version of Node was missing on the machine.
The call that got no answer is not known, and neither is whether the two events are one.
State: open, not investigated.

## 2283. The client could miss a pnpm installation from Homebrew

State: open. Priority: P3. Area: runner. It waits for a check on another computer.
Reported by the owner on 2026-12-13 on a laptop that runs the desktop app.
The checkout pins pnpm in `package.json`, and the owner had installed pnpm with Homebrew.
The client answered that no working installation was found.
The desktop app started from Finder had a short search path.
On 2026-12-14, the client added the Homebrew folders to the pnpm search in `src/runner/internal/devenv/installed.go`.
The client now reports the places it searched.
The original laptop still needs a check from Finder.

## 2284. A new chat of a repository stays on "Starting" for a long time

Priority: P2. Area: chat. It belongs together with 942.
Reported by the owner on 2026-12-13 in the desktop app on a laptop.
A new chat of a repository showed "Starting" long enough to look stuck, and then answered.
The time was not measured, and the step that takes it is not known.
The candidates are the check of the checkout's tools before each start, the start of the harness in its isolation, and the page learning late that the start finished.
The screen shows no step while it waits.
State: open, to be measured.

## 2285. The paired check of read-only folders in the isolation times out on the base branch

Priority: P3. Area: tests and actions.
Found on 2026-12-13 during the host checks of the tool installer.
`TestIsolationReadOnlyFolders` in `src/linktest` stops at `isolation_test.go:462` with a timeout while it waits for a usable description of the scripted harness.
It fails the same way on the base branch without the tool installer, so an earlier merge broke it.
No check that runs before a merge requires this paired test.
State: open, not investigated.

## 2287. A test machine without a required tool is never offered the job that would install it

Priority: P2. Area: tests and actions.
Found on 2026-12-13 by the review of the tool installer, by reading.
The server chooses a test machine by the tool versions that the machine has reported, in `src/server/internal/testruns/legs.go`.
The client installs a missing tool only after a job has reached it.
A machine without Go is therefore never offered a suite that requires Go.
State: open, for the second part of the toolsets work.

## 2303. A remote development preview can depend on a separate service

Priority: P3. Area: previews. It waits for the owner.
On 2026-12-15, the first relay supported reads from one verified development server.
A page that calls a separate service on another port or uses WebSockets can still fail.

State: Open for Connect.
A later relay would need a separate verified destination for each service and a lifetime bound to the shared tab.
Personal can open a reachable local application directly.

## 2306. The dedicated Architecture agent has no end-to-end test with a real harness

Priority: P3. Area: architecture. It waits for a check on another computer.
On 2026-12-15, the server's tests drove the agent's steps with a stand-in conversation.
The real-machine tests in `deploy/test/architecture` run the scan and the graph without the agent.
The scripted test agent of the client lists no tool server, so it cannot call the Architecture tools.

State: Open.
A real Claude or Codex account has not run an analysis or answered a question on the page.
The next step is a scripted agent that can call one tool server, or a supervised run with a test account.

## 2307. Cancelling an analysis while the agent plans ends its conversation

Priority: P3. Area: architecture.
On 2026-12-15, a cancel stops the dedicated agent so that it spends no more tokens.
The conversation ends with it, and the next question starts a new conversation without the earlier context.

State: Open, accepted for now.
A later version could pause the turn and keep the conversation.

## 2308. The Architecture estimate of time and tokens is a heuristic

Priority: P3. Area: architecture. It waits for a check on another computer.
On 2026-12-15, the estimate derived the scan time from the file count and size, and the agent's tokens from the size of the scan.
A scan of this repository estimated 3 to 21 seconds and took about 6 seconds.
The token range has not been compared with a real agent run.

State: Open until issue 2306 gives real token counts.

## 2309. The Architecture scan is unverified on macOS and Windows

Priority: P3. Area: architecture. It waits for a check on another computer.
On 2026-12-15, the scan and the client's bounded source reads were tested on Linux only.
The client's sandbox for the agent's source reads differs on macOS and Windows.

State: Open.

## 2311. The Architecture scan reads the working tree, not the Git index

Priority: P3. Area: architecture.
On 2026-12-15, the scan read tracked files from the working tree, so that uncommitted edits show on the page.
A file with a Git clean filter is read before the filter runs, so the scan may see content that the repository never stores.

State: Open.
The scan never reads untracked, ignored or private files.

## 2313. The client's runner tests do not compile for Windows

Priority: P3. Area: runner. It belongs together with 2599.
On 2026-12-15, `GOOS=windows go vet ./src/client/internal/runner/` failed in `guard_budget_test.go`, line 101, because `ownedGuardGroup` is not defined on Windows.
It fails the same way on the development branch without the Architecture work.

State: Open.

## 2337. Import test evidence can come from an earlier checkout

State: open. Priority: P2. Area: import.
On 16 December 2026, a review of the import checks found a remaining gap in Personal and Connect.
The server checks that the named suites ran on one tree with the current test settings.
It cannot establish from those records alone that the tree matches the final integrated checkout.
The client should report the final tree so Studio can compare it with the tested tree and repeat affected checks after changes.
The open check belongs in the import handoff and in `verifyRun` in `src/server/internal/board/acceptance.go`.

## 2350. The repository showed Idle while a team was working

State: open. Priority: P3. Area: website.
On 2026-12-17, the Projects widget showed only the import lead's state.
The repository, project and team rows now report activity from their agents even when the rows are folded.
The Command center shows recent agents, their assignments and when they last produced output.
An offline machine or a lost connection stops the activity pulse.
A running turn does not establish how much work remains.
A browser test observed a team working under an idle lead and saw the pulse disappear when the team stopped working.

## 2373. Agents and previews could read environment files in a checkout

Priority: P2. Area: runner. It waits for the penetration test.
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

## 2381. The Mac app could stop after the owner allowed the microphone

Priority: P2. Area: voice. It waits for a check on another computer.
On 2026-12-18, the installed desktop showed a consent dialog but did not appear in the Mac microphone settings.
Studio checked focus as the dialog closed and did not explicitly request permission from macOS.
The website also reported an audio setup failure as a permission denial.

State: The desktop checks macOS consent after the owner approves the request in Studio.
It waits briefly for the same window to regain focus and checks the requesting page again.
The website distinguishes blocked access, a missing input and audio setup errors.
The installed Mac app still needs a native check.

## 2393. The hand cursor can grab an Architecture board that cannot move

State: open. Priority: P3. Area: design.
On 2026-12-18, a Chromium check reproduced this on a sample board.
At 77 percent zoom, the whole board fit and a drag moved it by zero pixels.
At 200 percent zoom, the same drag moved the board by 80 pixels horizontally and 60 pixels vertically.
The board uses the available scroll range for dragging.
The Design file viewer has separate controls for scrolling and zooming.

Allow free panning at Fit and after zooming.
Keep a click distinct from a drag that begins on a card.
Fit should return the content to the center.
Check the embedded OpenPencil editor separately from the Studio viewer.

## 2411. The arrows of the exported Architecture page are not routed around the cards

Priority: P3. Area: architecture.
On 2026-12-19, the read-only controls of the board reached the page for any browser (issue 2410), and these differences of looks remain.
The page is a viewer of its own, so its arrows are curves between the sides of two cards.
An arrow that spans several columns can pass under the cards between them, where the board of the website routes it through lanes.
The arrows that leave one card started at one point until 2026-12-19, when they were spread along the side of the card (see below).
The filters of the page offer only the kinds of link and the statuses that the map holds, where the board offers all of them.
The page keeps technical detail in its address, where the board keeps it in the browser.
The page behaves the same in Personal and in Connect, because the server writes it from the saved graph.
What must hold: an arrow of the page does not cross a card, and the arrows that leave one card start apart.
Where: `src/server/internal/architecture/graph/offline/viewer.js`, and `src/client/ui/src/screens/architecture/board/layout.ts` for the routing of the board.
It does not block the move.

State: open.

On 2026-12-19, the owner found a functional case: `arrowPath(a, c)` in `src/server/internal/architecture/graph/offline/viewer.js` gives a reciprocal pair, A to B and B to A, exactly the same cubic curve in opposite directions, also with the same bend inside one column.
The hit stroke on top can then hide the other arrow along its whole length, so that arrow cannot be chosen on the map, and only the list of connections reaches it.
What must hold: reciprocal arrows have their own lanes or end points, several departures from one card fan out, and an offline browser test chooses and right-clicks both directions and sees the right connection each time.

On 2026-12-19, the functional case was fixed.
`routeArrows` in `viewer.js` spreads the ends of the arrows on one side of a card along that side, in the order of the cards at their other ends, so the arrows that leave or reach one card fan out, for the drawn line and for the clickable stroke alike.
The two arrows of a reciprocal pair bend to the two sides of the line between their cards, and inside one column one of them bends further out than the other.
The browser test "reciprocal arrows of the exported page have their own lanes and the departures of a card fan out, offline" (`src/client/ui/e2e/architecture-export-lanes.spec.ts`) checks it on desktop and phone, from the file without a network, and it fails with the former arrow paths.
The camera, the address and the list of connections are unchanged.
What stays open is cosmetic.
An arrow is still not routed around the cards between its ends, so it can pass under a card, while its part between the columns can still be chosen.
When more than four arrows meet on one side of a card, their clickable strokes can touch close to that card.
The other differences of the first paragraph stay as they are.

## 2415. The scan does not keep the service of a remote call, so most remote calls between repositories stay unlinked

Priority: P3. Area: architecture.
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

Priority: P3. Area: architecture. It waits for the owner.
On 2026-12-18, the Recent work of the Architecture page started to group a changed file under the task whose recorded commit touched it.
The link holds only when that commit is in the history between the two scans.
A squash merge or a rebase writes new commits, so the commit that the task's finish recorded is not in the history of the base branch.
The files of such a task then stay under Other changes.
The Board records the commit of a task's finish, and nothing records the commit that merged a team's branch.
A proposal is that the merge of a team's branch records its merge commit beside the tasks that it carries, so that Architecture can follow it.
That changes the Board part, which needs a decision of the owner.

State: open.

## 2427. A request that the person made in a chat does not appear as what the person asked for

Priority: P3. Area: architecture. It waits for the owner.
On 2026-12-19, the Recent work of the Architecture page started to show what the person asked for only from the brief of a task that the person added on the Board.
A task that a lead planned from the person's request in a chat shows no request.
Floorplan 0.11.0 fills its request from the person's own words in the conversation (its SKILL.md, line 112).
The board reads no chats, so such a request stays blank, and nothing stands in for it: not the sprint goal, not a lead's words and not a chat.
A proposal is that the lead records the person's request, in the person's words and shortened, on the sprint or the task when it plans from a chat, and that the person can see and change that record.
That changes the Board part, so it needs a decision.

State: open.

## 2435. A question to an offline client is not answered from the saved graph

Priority: P3. Area: architecture. It waits for the owner.
On 2026-12-18, the Floorplan parity work made a question to the Architecture agent refuse with the name of the client while the client of the checkout is offline.
The dedicated agent runs on that client, and only that client may read the source, so no answer is given at all.
Many questions could be answered from the saved graph alone, with a statement that the source was not read.
The specification `docs/specs/2026-12-15-architecture-agent.md` holds a proposal of 2026-12-18 for that path, under "Questions while the client of the checkout is offline".
The proposal runs the agent on another online client, with the tools of the saved graph only, and the server adds the statement to every answer.
It needs decisions of the owner on the one live conversation of a repository, on the choice of the other client and its account, and a check of the sandbox on Linux and on macOS.
The behaviour differs by mode: in single node local mode (SNLM) and single node remote mode (SNRM), no other client exists, so the question stays refused.

On 2026-12-19, the owner ruled that this is a separate product proposal and not a gap of parity, because Floorplan 0.11.0 also refuses a question while no engine is connected.
State: open. It waits for the owner.

## 2446. A restore of the scroll position can run after a website test has ended

Priority: P3. Area: tests and actions.
Found on 2026-12-19 by the Floorplan parity work: one run of Vitest on `src/client/ui/test` passed all 228 tests and still exited with 1, because of an unhandled "removeEventListener is not defined".
`restoreScroll` in `src/client/ui/src/lib.tsx` runs for up to 60 animation frames after a change of the address, and then calls the global `removeEventListener`.
When a test changes the address and ends within those frames, the frames run after the test environment is gone.
The code is the same on `dev`, and more tests that keep a place in the address make the failure more frequent.
A fix stops the loop when the document is gone, or cancels the frame when the test environment ends.
The problem is the same in every mode, because it is in the tests of the website.

A later run on 2026-12-19 showed the same failure as "cancelAnimationFrame is not defined", from the cleanup of an effect that runs after the environment of the test is gone, so the cause is wider than `restoreScroll`.

State: open.

## 2471. A compromised voice add-on could send work without the owner

State: open. Priority: P2. Area: voice. It waits for the penetration test.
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

State: open. Priority: P3. Area: voice. It waits for the owner.
Found on 2026-12-19 during the redesign of the voice call.
On 2026-12-19, the owner removed the warning text from the call bar and its settings.
The voice design said that a hands-free call starts after a warning that nearby speech can send instructions.
The Add-ons page still lists what the voice add-on may do and where it sends speech.
A later change could show the warning once, when the owner turns on a voice add-on.
Where: `src/client/ui/src/screens/lead-voice.tsx` and `src/client/ui/src/screens/addons-page.tsx`.

## 2489. Twenty-one website browser checks fail on dev

State: open. Priority: P3. Area: tests and actions.
Found on 2026-12-19.
The checks fail on `dev` at the merge of pull request 179 at desktop and phone width.
Each failing check failed the same way on that clean checkout and on the Actions page branch.
Several thread checks fail because a locator for a tool's output now matches two `pre` elements.
The Stall watch check reads 10 where it expects the saved value 15.
The other failing checks cover agent views, settings, interactive mode, lost agents and the stage-two sprint page.

The failing specs are in `src/client/ui/e2e/`: `thread-text`, `sprint-six-thread`, `thread-one-component`, `agent-views`, `workflow-editor`, `settings`, `mock-lines`, `interactive-mode`, `sprint-nine-lost-agents` and `stage-two-leftovers`.

## 2497. An import lead cannot retire its own managed preview

State: open. Priority: P2. Area: previews.
An import on 2026-12-19 left two application servers running after the team finished its checks.
The browser retires its idle tabs independently of those servers.
The tool list in `src/client/internal/runner/tools.go` lets a lead start a preview and check its status.
The lead needs a way to release a preview once its team and reviewers are finished.
This remains open.

## 2499. The review browser cannot verify embedded demos or show where requests went

State: open. Priority: P2. Area: review.
On 2026-12-19, an independent browser loaded four framed component demos and their four standalone views.
The review browser blocked the embedded views with its frame policy.
It also forwarded requests only for the top frame.
Its report omitted request destinations, so a reviewer could not verify that traffic stayed on the development machine.

In Personal and Connect, a blocked inspection should identify the missing evidence and keep the finding with Studio.
The reviewer needs evidence for the content of a same-origin preview frame and a count of attempted requests outside the preview.
A report should distinguish blocked attempts from delivered requests and omit sensitive addresses and query strings.

## 2501. A saved demo can show component source instead of the component

State: open. Priority: P2. Area: import.
On 2026-12-19, the live component preview rendered correctly while saved entries displayed source text.
The recorder checked that the path existed but accepted an uncompiled source file as the demonstration page.
The saved viewer serves the committed file directly.

An isolated build from the same preview sources produced 75 pages with shared scripts, styles and fonts.
All 300 combinations rendered through the saved page handler in light and dark at widths of 390 and 1,440 pixels.
The earlier live check used 1,280 pixels for desktop.
These results establish rendering at the measured sizes only.
The experiment left the saved revision unchanged.

The [proposed prevention checks](specs/2026-12-18-mockup-verification.md#prove-one-saved-page-before-building-the-rest) cover recording, integration and review.

## 2518. Two role instructions disagree with the server about the model choice and the starting commit

State: open. Priority: P2. Area: agents.
Two older role instructions disagree with the server, outside the import flow.
The Repository agent's `start_project` instructions say the agent picks the harness and the model, and that Studio chooses the model unless the agent names it.
Since the import fixes of 2026-12-21, project leads and team leads are told to omit those choices, because the model policy refuses an explicit harness without an owner grant.
The team lead's role says that each worker starts from the team lead's current commit.
A task reviewer starts at the submitted revision instead.
Both texts were already on `dev` before the import wizard.

## 2519. The tests are to be overhauled once LGTM Studio is imported into itself

State: open. Priority: P3. Area: tests and actions.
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

## 2526. Open requests can lead to a cancelled question

State: open. Priority: P2. Area: website.
On 2026-12-20, the dashboard counted three open requests.
Retry review opened the relevant deliverable, but Open requests showed a cancelled question about a worktree.
The statement and its checks obscured the question.

In every mode, open the pending items included in the count.
Keep the direct retry action and show cancelled questions in history.
Show the question and its status first, with a link to the deliverable and expandable checks.

## 2527. An import lead can mistake a preview diagnostic for a review failure

State: open. Priority: P2. Area: import.
On 2026-12-20, a click worked while the browser reported an automatic focus diagnostic.
The console flag remained set after the review policy changed.
The lead could not tell whether a reviewer had checked the new revision.

In every mode, distinguish the observed event from the last verdict.
Show the requirement and revision that the verdict covers.
Make it clear when the latest revision has not been reviewed.

## 2537. A long phase name is cut off in the workflow diagram

Priority: P3. Area: workflows.
Found on 2026-12-23 by a change of one word in the stress sample of the diagram. State: open.
A phase card in the diagram has a fixed height and wraps its name.
A name of 82 characters with slightly wider letters takes one more line, and the card then hides its last line.
What must hold: a phase card shows its whole name, or ends it with an ellipsis and offers the full name.
Where: `.wfb-map-node` on the Workflows diagram, and the stress case in `src/client/ui/e2e/workflow-builder.spec.ts`.
It does not block the move.

## 2538. A resume refused for an account at its limit tells the owner to start a new worker

Priority: P2. Area: usage.
Found on 2026-12-23 by a paired test that removed one of two sign-ins. State: open.
A lead can only resume on an account below its usage limit.
When the one remaining account is at the limit, the refusal says that the model assignment is stale and names a new worker.
The refusal does not name the account or its limit.
What must hold: the refusal says that the remaining account is at its usage limit.
Where: `resumeModelRefusal` in `src/server/internal/agents/model_resume.go`.
It does not block the move.

## 2541. The desktop rebuilds the editor because its pinned image is older than the editor's files

Priority: P2. Area: desktop.
Found on 2026-12-23 by `src/client/electron/single-node.test.mjs`. State: open.
The desktop downloads a published editor image when that image was built from the same files.
The files of the editor changed after the image was published, so the first start builds the editor on the machine.
The test "desktop reuses the pinned editor and refuses a corrupted release download" fails for the same reason.
The test fails the same way before the split of the client and the runner.
What must hold: the pinned image matches the files of the editor in every release.
Where: `prepare_source_images` in `src/client/electron/source-images.sh`.
A new pin needs a published image, so it belongs to the next release.
It does not block the move.

## 2544. The desktop does not reach a server through a system proxy

Priority: P3. Area: desktop.
Found on 2026-12-23 by reading, while the findings of the earlier website download were checked. State: open.
The desktop checks a server with Chromium, which uses the proxy of the operating system.
The window then reaches the server through the desktop's own forwarder, which connects directly.
A server that is reachable only through the proxy therefore passes the check, and its page cannot sign in.
What must hold: both use the same route.
Where: `dial` in `src/client/electron/loopback.mjs`.
It does not block the split of the client and the server.

## 2545. A failed save of the model defaults hides its cause

Priority: P3. Area: models.
Found on 2026-12-23 in one full run of the Go tests. State: open.
`TestSignInMethodsKeys` saved the first model defaults, and the server answered with an internal error.
The test then passed six times in a row, so the cause is not known.
The function `publicError` replaces every unknown error with one sentence, and nothing records the original.
What must hold: the server's log names the database error, and an error that a caller can retry says so.
Where: `src/server/internal/modelpolicy/store.go`.
It does not block the split of the client and the server.

## 2546. The workflow editor accepts a step that no worker may do

Priority: P3. Area: workflows.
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

Priority: P2. Area: sign in.
Found on 2026-12-23 in the browser tests of the first run. State: open.
The agent step shows its Continue button before the page has read the accounts of the server.
A click in that moment stays on the step and says that no agent is signed in, although one is.
The step needs to tell accounts that are still loading from a server without a signed-in agent.

## 2557. An agent cannot install the packages of its checkout, and the refusal does not name the test runs

Priority: P2. Area: agents.
Found on 2026-12-23 when Studio was used to change Studio. State: open.
A Codex agent at the level Automatic review has no network, and a new worktree has no installed packages.
Two agents tried to start a browser from their checkout, and both stopped without evidence.
Studio's test runs install the packages and have a browser. The agents used them only after the owner said so.
What must hold: a lead and its workers know from their instructions that a check in a browser runs through `run_tests`.

## 2562. Studio runs this repository's browser suite slower than a direct run

Priority: P2. Area: tests and actions.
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

Priority: P2. Area: teams and board.
Found on 2026-12-23 when Studio was used to change Studio. State: open.
A test writer ran the browser suite, and its change also needed the website's unit tests in the same run.
`finish_task` refused correctly, but it only said that one run must cover the required suites.
The writer concluded that unrelated failures were the reason, and its lead had to read the server's source.
What must hold: the refusal names the suites and operating systems that the run lacks.
Where: `taskRun` in `src/server/internal/board/task_runs.go`.
It does not block the move.

## 2570. A failed start can hide that its agent already worked

Priority: P3. Area: runner.
Found on 2026-12-23 by an independent review. State: open.
An agent can receive its first message and write a file before the runner has saved the report of its start.
When saving that report fails, the runner reports a failed start and leaves out the model that it had observed.
The server treats such a start as uncertain, so a review of the task is refused and no work is credited wrongly.
The report should carry the observed model, so that the server knows that the agent ran.

## 2571. A reviewer with a permission for one start cannot be resumed after the owner quits Studio

Priority: P2. Area: review. It waits for the owner.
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

## 2573. An agent cannot find a test run that another agent started

Priority: P2. Area: tests and actions.
Found on 2026-12-23 when Studio was used to change Studio. State: open.
An agent can read a test run only by its identifier, and no tool lists the runs of a task or a commit.
A reviewer started a run and was stopped before it passed the identifier on.
The run finished and passed, but the next reviewer and the lead could not find it, and the review waited.
A tool that lists the runs of a commit would close this gap.
The list must include runs that finished before their task was accepted.
The table `test_task_runs` is not enough, because Studio writes it only when it accepts a task.
Where: `read_test_run` in `src/runner/internal/agents/tools.go`.

## 2576. A full Go check can use up the memory of the machine and stop a live runner

State: open. Priority: P2. Area: tests and actions.
Found on 2026-12-23. A full check with 60 tests at a time ran on a machine whose temporary folder is in memory and was half full.
The kernel then stopped processes to free memory, and one of them was the live runner of the same user. It started again after five seconds.
In the same check 52 tests failed, most of them because a test machine was not approved within its time limit.
A check with 40 tests at a time still left only 8 gigabytes free. One test failed then, because its time was 15 milliseconds over its range.
That range now has more room.
`scripts/go-test-pool.sh` waits while less than a quarter of the memory is free, but it starts the test after two minutes anyway.
It also does not count the tests that already run and still grow.
The tests should be the first processes that the kernel stops, and the pool should start fewer tests when little memory is free.

## 2578. A project without a repository lacks two ways to work that other projects have

Priority: P2. Area: tests and actions.
Found on 2026-12-24 by the review of projects without a repository. State: open.
The agents of such a project can start a test run, but the owner cannot.
`StartTestRun` looks for the main checkout of a repository, and it answers that this checkout must be online.
A worker of such a project can run only on the machine of its lead.
A start on another machine is refused with "The repository has no folder on the machine for new agents.", which names a repository that does not exist.
What must hold: the owner can start a test run in the folder of the project, and a worker can work on another machine or is refused with a reason that fits.
Where: `queueOwnerRun` in `src/server/internal/testruns/owner_runs.go`; `StartWorker` in `src/server/internal/agents/workers.go`.
It does not block the move.

## 2579. Many server tests start agents by a path that the product never takes

Priority: P3. Area: tests and actions.
Found on 2026-12-24 by the cleanup of the server. State: open.
The agents service can start leads and workers without a model policy.
The application always installs a model policy, so no product path starts an agent this way.
At the time of the finding, 91 tests used the path.
These tests therefore do not check the start that an owner gets, and the code keeps a second branch in many places.
What must hold: the tests start agents with a model policy, and the branches without one are removed.
Where: the checks of `s.modelPolicy == nil` in `src/server/internal/agents/`, first in `lead.go` and `workers.go`.
It does not block the move.

## 2580. A full check does not show the tests that it skipped

Priority: P3. Area: tests and actions.
Found on 2026-12-24 by the reviews of OpenCode and of the user interface import. State: open.
The paired OpenCode tests skip when `LGTM_TEST_OPENCODE_ARCHIVE` does not name the pinned package.
`TestUIImportEndToEnd` skips without the editor image, and only `deploy/test/ui-import.sh` starts it with the image.
No script of the full check sets either of them.
`scripts/go-test-pool.sh` counts a skipped test as passed and does not print it, so the result looks complete.
What must hold: the full check supplies both, and its last lines name each skipped test with the reason.
Where: `scripts/go-test-pool.sh`; `scripts/check-go.sh`; `src/server/integration/link/opencode_test.go`; `deploy/test/ui-import.sh`.
It does not block the move.

## 2582. Adding a second folder of the same remote repository makes a second repository

Priority: P2. Area: repositories. It waits for the owner.
Found on 2026-12-24 by reading the code that adds a folder. State: open.
Studio identifies the folder that a person adds by its machine and its path.
It stores the address of the remote repository, but it never compares that address with the other repositories.
A second clone of one GitHub repository therefore becomes a repository of its own in Studio, with its own projects, settings and approvals.
A person can attach the folder to the existing repository only by choosing that repository first.
What must hold: the behaviour is a decision and not an accident, and the person sees that another repository has the same remote.
Where: `attachRepository` and `recordFolderReport` in `src/server/internal/projects/reports.go`.
It does not block the move.

## 2583. Tests with fixed time limits can fail on a machine that is busy

Priority: P3. Area: tests and actions.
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

Priority: P3. Area: agents.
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

Priority: P3. Area: previews.
Found on 2026-12-24 by reading the code of the live preview. State: open, a known limit.
Studio can take the address of a preview tab that was closed when another preview needs it.
A request of the old tab can pass the first check just before that decision.
The person then sees an error in that tab and opens the preview again.
A renewal, a finished request or a new socket before the decision keeps the address.
What must hold: the person never sees more than this one error, and no request reaches the preview that takes the address next.
Where: `reclaim` and `endWhen` in `src/server/internal/display/frames.go`; `src/server/internal/display/listener.go`.
It does not block the move.

## 2586. Two servers on one database could write the same definition files

Priority: P3. Area: workflows.
Found on 2026-12-24 by the review of the definitions of a repository. State: open, a known limit.
The server handles the saves of agents and workflows one after the other with a lock inside its own process.
This is enough in every deployment mode, because one server at a time uses a database.
With several servers on one database, a save could write its files and then find that another server had changed the base.
It would then end without naming the files that it had written.
What must hold: before several servers share a database, a save takes a lock that they share, or it stores its intent before the first write.
Where: `saves` in `src/server/internal/workflow/handler.go`; the rule in `docs/workflows.md`.
It does not block the move.

## 2587. A failed removal of a candidate can leave a hidden folder

Priority: P3. Area: installation.
Found on 2026-12-24 by the review of the candidate script. State: open, a known limit.
The removal moves the folder of a candidate into a hidden folder before it deletes the content.
When the deletion fails, the script moves the folder back for a later try.
It cannot do that when another process has created the old path meanwhile.
The rest then stays in a folder whose name begins with `.lgtm-remove-`, and `scripts/candidate list` does not show it.
What must hold: the list also shows such a rest, and the removal command accepts it.
Where: `discard` in `scripts/candidate`.
It does not block the move.

## 2588. A file that returns to the message box loses its type

Priority: P3. Area: chat.
Found on 2026-12-24 by the review of messages that were not delivered. State: open, a known limit.
A person can put a message that no agent received back into the message box.
The page then reads the files of the message and uploads them again.
A file that is not a picture gets the general type for binary data in place of the type that it had.
The server decides by the content of the file, so the agent receives the same file, and only the recorded type differs.
What must hold: the second upload of a file names the same type as the first one.
Where: `readFiles` in `src/client/ui/src/server/attachments.ts`.
It does not block the move.

## 2589. OpenCode has not run with a real local model

Priority: P3. Area: models. It waits for a check on another computer.
Split on 2026-12-24 from issue 2548, whose other parts are fixed. State: open.
The tests of OpenCode use the pinned program with a scripted model.
No Qwen model and no other real local model has answered an agent of Studio yet.
A model on a second computer has not been tried either.
What must hold: an agent with a real local model finishes a small task, uses the Studio tools, asks for a permission, and continues after a refusal.
The same check runs once with the model on a second computer.
Where: `src/runner/internal/agents/opencode_relay.go`.
Until this check has passed, no release describes OpenCode with a local model as proven.

## 2592. The Machines page does not say that a runner speaks another link revision

Priority: P2. Area: website.
Found on 2026-12-25 during an update of a Studio in use. State: open.
A managed runner of another revision now takes its update from the server.
A runner that is not managed is refused with `link_revision_mismatch`, stops, and shows as offline.
Only the runner's own log and the diagnostics name the reason.
What must hold: the Machines page says that this runner needs an update.
This needs a field in the website contract.
Where: `src/server/internal/link/handshake.go`; `deploy/README.md` holds the steps until then.

## 2594. An import whose lead cannot start does not offer another harness

Priority: P2. Area: import. It waits for the owner.
Found on 2026-12-25 when the saved sign-in of an import's harness was no longer accepted. State: open.
The start of an import now offers the harness of its lead, and a start whose sign-in is known to be refused creates nothing.
An import that stops later names the reason and the machine in its status, with the sign-in and Resume beside it.
A lead keeps its harness, so an owner who cannot sign in again archives the import project and starts the import with another harness.
The import center does not name this way, and the repository page still reads as importing until the project is archived.
What must hold: the import center starts the lead again with another harness and keeps the import and what it found.
Where: `src/client/ui/src/screens/import-center/stopped.tsx`; `src/server/internal/agents/resume.go`.

## 2595. How the earlier desktop app came to a white window is not proven

Priority: P3. Area: desktop.
Found on 2026-12-24 when desktop version 0.0.2887 met a newer server and showed an empty white window. State: open.
Version 0.1.0 works with the same server.
The desktop now explains a missing interface, a missing script, a failed Reload and an answer without a website, and it offers a restart or another try.
It says the same when the website has drawn nothing 30 seconds after it loaded.
What must hold: the cause of the white window in version 0.0.2887 is known, and a test of the current version covers it.
Where: `src/client/electron/main.mjs`, the function `painted`.

## 2596. An interface capture that ends by force can leave a browser on Windows and a profile elsewhere

Priority: P3. Area: runner. It waits for a check on another computer.
Found on 2026-12-25 while the end of a hanging capture was repaired. State: open.
On Linux and macOS the runner ends the browser of a capture that takes too long, also when Node hangs.
On Windows the runner ends only Node, so a browser that hangs can stay.
When Node hangs too, nothing removes the browser's temporary profile folder, on every system.
What must hold: a capture that ends by force leaves no process and no folder on any system.
Where: `src/runner/internal/serve/ui_capture_windows.go`; `src/runner/internal/serve/ui_capture_unix.go`.

## 2597. Another step of the Import center drops choices that are not saved

Priority: P2. Area: import.
Found on 2026-12-25 by reading, while the conversation of the Import lead was repaired. State: open.
The Import center is built again for each step, so a change on Products or Extras is lost when the owner looks at another step before saving.
Opening and closing the conversation keeps the choices on every width.
What must hold: a choice stays until the owner saves it or leaves the project.
Where: `src/client/ui/src/app.tsx`, the key of `ImportWorkspace`.

## 2598. A conversation offers Resume while its agent waits for a renewed sign-in

Priority: P2. Area: sign in. It waits for the owner.
Found on 2026-12-25 by reading. State: open.
An agent whose sign-in got a new secret is stopped until the machine has checked that secret, and then starts again by itself.
The Import center no longer says that the import stopped in that time.
The conversation and the list of agents still show the agent as stopped, and the conversation offers Resume.
What must hold: every screen that shows the agent says that its sign-in is being renewed.
Where: `Agent.renewing_sign_in` in `src/contracts/proto/lgtm/v1/agents.proto`; `src/client/ui/src/ui.tsx`.

## 2599. The runner does not build for Windows

Priority: P3. Area: runner.
Found on 2026-12-25 with `GOOS=windows go build ./src/runner/...`. State: open.
The build stops at `syscall.Stat_t`, which Windows does not have.
What must hold: the runner builds for Windows, and a check of each pull request builds it.
Where: `src/runner/internal/agents/project_folder.go`.

## 2601. A runner test of the secure connection can stop with a sleeping lock

Priority: P3. Area: tests and actions.
Found on 2026-12-25 in one of two complete runs of the package. State: open.
`TestRetryWaitsForCanceledHTTPSDial` runs with a simulated clock, and the runner's database waits for its file lock with a sleep.
A process that another test starts at that moment can hold the lock for a short time.
The simulated clock then stops the whole package.
Sixty runs of the test alone passed.
What must hold: the test does not depend on what other tests start.
Where: `src/runner/internal/link/https_dial_retirement_test.go`.
It does not block the move.

## 2602. The stop of an idle chat or an idle team does not look at unsent text

Priority: P2. Area: agents.
Found on 2026-12-25 while issue 2600 was repaired, by reading. State: open.
Studio stops a chat and a team that were idle for a long time.
That stop looks at the turns, the messages and the reported state of the terminal, and not at text that the owner typed and did not send.
Such text is lost, as it was with an agent of a finished step.
The runner can already refuse a stop that nobody asked for, so these two stops can use the same field `may_refuse`.
The server then needs a place for the reason and for the time of the next look, because a chat has no step of a workflow.
Where: `stopIdleChat` in `src/server/internal/agents/chat_idle.go`; `stopClosed` in `src/server/internal/agents/closing.go`.
It does not block the move.

## 2603. An update can cancel a test or an action whose run is certain

Priority: P3. Area: workflows.
Found on 2026-12-25 in the review of issue 2590. State: open.
An update from a version before link revision 9 looks at the assignment of the agent and of the agents above it.
When the lead of a workflow with phases began a new conversation, its assignment has a newer time, although nothing changed in it.
The test, the proof or the action that one of its agents asked for before that is then cancelled with a reason.
This happens once, at that update, and the work can be asked for again.
It is accepted, because the other choice is to guess a run.
Where: `AdoptWork` in `src/server/internal/workflow/runs.go`; `RenewProfiles` in `src/server/internal/workflow/shipped.go`.
It does not block the move.

## 2610. A team or a workflow step that finds no working sign-in names the models and not the sign-in

Priority: P2. Area: teams and board.
Found on 2026-12-25 by reading, while the starts of the owner learned to name a refused sign-in. State: open.
The owner does not choose a harness for a team or a step, because the model order chooses it.
When every sign-in of the order is refused, the refused start lists the models that were rejected.
The bell and Home name the refused sign-in, but the board and the workflow page do not.
What must hold: a team or a step that waits for a sign-in names the harness and the machine and offers the sign-in there.
Where: `src/server/internal/teams/queue.go`; `src/server/internal/agents/workers.go`; `src/client/ui/src/screens/workflows/run.tsx`.

## 2611. The server starts an architecture scan without asking for the standing of its sign-in

Priority: P3. Area: architecture.
Found on 2026-12-25 by reading. State: open.
The architecture pages hold a scan, a blueprint and a question whose sign-in is refused on the machine.
The server saves such a job when another caller sends it, and the job then errors on the machine.
New project, the repository agent, a chat and an import have the check on the server.
What must hold: the server refuses the job with the same reason, and saves nothing.
Where: `src/server/internal/architecture/`; `StartStanding` in `src/server/internal/signins/choice.go`.

## 2613. A partial import that is resumed and errors before its runner accepted it shows no reason

Priority: P2. Area: import.
Found on 2026-12-25 in the review of the sign-in notice. State: open.
An import that ended as partial keeps that state in its repository.
When the owner resumes it and the lead errors before the runner accepted it, the state of the repository stays partial.
The import center then shows "partial" and neither the reason of the stop nor Resume.
What must hold: a resumed import whose lead ended shows the reason and Resume, whatever its earlier result was.
Where: `src/server/internal/board/import_status.go`; `leadEnded` in `src/client/ui/src/screens/import-center/index.tsx`.

## 2614. Only a new project without a chosen model waits for the answer about its sign-in

Priority: P2. Area: sign in.
Found on 2026-12-25 while the waiting start was built. State: open.
A new project, an import and a repository agent are accepted while the machine still checks the sign-in, and the lead starts when the answer arrives.
The chat of Studio, an architecture chat, a chat that becomes a project, a recovered conversation and Resume have no waiting start.
The server refuses them with the sentence that the sign-in is being checked, and the owner presses the button again later.
A start with a model that the owner picked is refused too, because the model is compared with the list of the account.
What must hold: every start of the owner either waits for the answer or is held by the page until it arrives.
Where: `src/server/internal/agents/chat.go`; `src/server/internal/agents/resume.go`; `src/server/internal/agents/model_lead.go`; `waitingLeadChoice` in `src/client/ui/src/project-lead.tsx`.

## 2615. The Architecture pages replace the remembered account when it cannot be used

Priority: P2. Area: architecture. It waits for the owner.
Found on 2026-12-25 by reading, while an account that the owner picked became fixed for a new project. State: open.
The Architecture pages remember the last account, and they use the preferred account when the remembered one cannot be used on the runner.
The page shows the account that it uses, but it does not say that the other one was replaced.
The page also remembers an account that it chose itself, so it cannot tell a choice of the owner from its own.
What must hold: an account that the owner picked for an architecture job stays, and a refusal of it is named.
Where: `useAccount` in `src/client/ui/src/screens/architecture/account.tsx`.

## 2616. An unreadable model choice of a running agent is hidden without a log line

Priority: P3. Area: agents.
Found on 2026-12-25 by reading, while one unreadable agent record stopped ending the agents watch. State: open.
The agents watch leaves out a saved model choice that it cannot read.
The server logs this only for an agent that could resume, because only then it reads the record a second time.
A running agent with such a record shows no model choice, and nothing says why.
Where: `scanAgentCollectionRecord` in `src/server/internal/agents/collection_watch.go`.

## 2620. A process number on macOS can change hands just before capture cleanup

Priority: P3. Area: runner.
Found on 2026-12-25. State: open.
When Node hangs, the runner checks each browser process against its start time, parent and group.
On macOS, the system accepts a process number for the signal.
If the process exits and its number is reused between the check and the signal, the runner could end an unrelated process.
On Linux, the runner sends the signal through a file descriptor that stays bound to the checked process.
What must hold: cleanup on macOS can end only processes of this capture.
Where: `src/runner/internal/serve/ui_capture_darwin.go`.

## 2640. A manual import branch can change while a push waits for the runner

State: open. Priority: P2. Area: import.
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

State: open. Priority: P2. Area: import.
Found on 2026-12-25 in `src/server/internal/projects/merge_delivery.go`.
The server returns the import to Delivery when it cannot confirm the branch before dispatch.
The owner has to retry even when the machine is unreachable only briefly.

## 2644. A manual import pull request keeps its original verified revision

State: open. Priority: P2. Area: import.
Found on 2026-12-25 in `src/server/internal/projects/merge_delivery.go`.
After the pull request opens, Studio leaves later commits on the import branch.
A later revision needs verification before Studio can publish it.

## 2645. A scouting builder needs a task even when it can only read

State: open. Priority: P3. Area: agents. It waits for the owner.
Found on 2026-12-25 in `src/server/internal/agents/workers.go`.
An import refuses a scouting builder without a task.
The earlier permission tests for an unassigned scouting builder were removed.
Discovery uses a read-only explorer during Define.

## 2646. Delivery choices require a resume after a Partial import

State: open. Priority: P2. Area: import.
Found on 2026-12-25 in `src/server/internal/board/stages.go`.
The owner has to resume the lead before choosing delivery for a verified branch after a Partial end.
The saved revision alone does not enable the choices.

## 2647. A pending import end cannot be withdrawn

State: open. Priority: P2. Area: import.
Found on 2026-12-25 in `src/server/internal/board/import_end.go` and `src/server/internal/teams/tools.go`.
The owner cannot withdraw a confirmed end while waiting for the report.
A worker trying to submit its last result with `finish_task` receives a refusal during that wait.

## 2648. A baseline test run can start before the owner approves work

State: open. Priority: P2. Area: import. It waits for the owner.
Found on 2026-12-25 in `src/server/internal/testruns/import_candidate.go`.
The selected suites can run after the owner chooses Extras and before the owner approves the assignments.
The worker approval check does not cover that run.

## 2649. Completing a pending import end can wait for a second machine lock

State: open. Priority: P3. Area: server.
Found on 2026-12-25 in `src/server/internal/board/import_end.go` and `src/server/internal/agents/project_stop.go`.
The report handler already holds the lead machine's lock when it calls `FinishPendingImport`.
Stopping workers can require a lock on another machine.
Concurrent reports can take the locks in opposite orders.
The store retries a deadlock.

## 2660. A screen leaves a combined mockup record only when the whole record is written again

Priority: P3. Area: design.
Found on 2026-12-25 while large imports learned to record their screens in parts. State: open.
A part with `add_to_record` adds or replaces entries, and it cannot remove one.
An agent that wants to remove a screen must record the first part without this setting and then add all other parts again.
Each of these calls makes a revision, and the screens are missing from the record until their part returns.
What must hold: a part can name the screens that left the source.
Where: `combineMocks` in `src/server/internal/mockups/record_parts.go`.

## 2662. One design registration names at most 128 source files

Priority: P2. Area: design.
Found on 2026-12-25 by reading, while the limits of an import were raised. State: open.
The tool `record_design` accepts at most 128 source files, 64 flows and 128 components in one call, and it has no parts.
The list of source files names supporting files, so an import with many screens can still register its drawing.
A larger design system must leave out some of its files, and its record does not say so.
Where: `designPaths` in `src/server/internal/mockups/design.go`.

## 2665. A preview can show code that an agent changed after the source commit

Priority: P2. Area: previews.
Found on 2026-12-25 while captures were bound to their source commit. State: open.
The runner starts a preview only from a worktree whose branch contains the import's source commit.
It does not compare the files of the application with that commit, so later commits or unsaved edits of the agent are also shown.
A live check of the reviewer with `read_design_record` does not compare the source commit of the preview at all.
Where: `containsCommit` in `src/runner/internal/previews/run.go`; `src/server/internal/mockups/live_browser.go`.

## 2666. A new state name that was saved without its earlier name cannot be joined later

Priority: P3. Area: design. It waits for the owner.
Found on 2026-12-25 while a corrected mockup record learned to keep its agreed states. State: open.
An agent can give an agreed state of an import a different name and forget `renamed_from`.
The record then holds the new name, and the earlier name stays agreed as a second state.
A later call with `renamed_from` is refused, because Studio cannot tell this case from an attempt to join two agreed states.
Only the owner can then leave one of the names out.
A name that changes only its case is not affected.
Where: `omittedStates` in `src/server/internal/mockups/record_parts.go`.

## 2673. The tool guide overstates which harnesses disable helpers

Priority: P3. Area: agents.
Found on 2026-12-25 during the review of built-in helpers. State: open.
The guide tells every agent with Studio tools that built-in helpers are disabled.
The runner applies this restriction to Claude Code, Codex and OpenCode.
Cursor, Antigravity and harnesses from the registry have no equivalent restriction.
The runner also discards the Cursor event `cursor/task` without a thread record.
The guide should describe only the restrictions that apply to the current harness.
See `src/runner/internal/agents/tools_guide.go` and `src/runner/internal/agents/acp_wire.go`.

## 2674. The runner checks example files inside managed skills for fork requests

Priority: P3. Area: agents.
Found on 2026-12-25 during the review of built-in helpers. State: open.
The runner checks every file named `SKILL.md` below a managed skill.
It can therefore change a file such as `skills/a/examples/SKILL.md` during installation.
The review did not establish whether Claude Code loads such files as skills.
The runner should preserve files that Claude Code uses only as examples.
See `writeAgentFiles` in `src/runner/internal/agents/agent_files.go`.

## 2675. A built-in Claude Code skill could start a helper

Priority: P3. Area: agents.
Found on 2026-12-25 during the review of built-in helpers. State: open.
The runner checks the skill headers that Studio supplies.
A built-in skill enabled by an account could request a separate conversation without passing through that check.
The review did not establish whether the pinned release offers such a skill.
The runner can record a reported start only after it happens.
A check should establish whether any built-in skill can start a helper with Studio's launch settings.
See `src/runner/internal/agents/agent_files.go` and `src/runner/internal/agents/acp_wire.go`.

## 2676. The helper request title hides the assignment

Priority: P3. Area: agents.
Found on 2026-12-25 during the review of built-in helpers. State: open.
The runner replaces the tool description with “Built-in helper request”.
A person reading the thread loses the description of the work the agent requested.
The thread should identify the request and retain the description when it is safe to display.
See `toolRevision` in `src/runner/internal/agents/output.go`.

## 2677. Disabling Claude Code workflows also disables its built-in code review

Priority: P3. Area: agents.
Found on 2026-12-25 during the review of built-in helpers. State: open, a known limit.
Claude Code documents that its `code-review` skill needs workflows.
Studio disables workflows because they can start helpers outside the limits of a run.
The documentation should explain why this review is unavailable in a Studio session.
See `claudeEnvironment` in `src/runner/internal/agents/harness_profile.go` and `docs/workflows.md`.

## 2678. An unusual skill header can still start a helper

Priority: P3. Area: agents.
Found on 2026-12-25 during the re-check of built-in helpers. State: open.
The runner removes `context: fork` from the installed copy of a managed skill.
A fork request in one of these three spellings passes the block:

- The word `fork` stands on the line after `context:`, and the header also has an unquoted colon in a value or a list indented with a tab.
- A merge entry `<<` supplies `context: fork`, directly or through an anchor.
- The key `context` is written as an alias, such as `*k : fork`.

Claude Code 2.1.355 reads a key in each of these spellings, according to its offline command `plugin validate`.
None of the 1,078 different skill files at hand uses one of them.
The helper would start outside the limits of the run, and the agent's thread would still record the start that Claude Code reports.
The suggested repair has not been tried.
When a header is not strict YAML, the runner should read the indented lines after an empty `context:` and remove them with the key.
In a strict header, it should resolve an alias key and remove a merge entry that supplies `context: fork`.
See `inlineClaudeSkill` in `src/runner/internal/agents/agent_files.go`.

## 2680. A new terminal can write its number to memory that Go uses for something else

State: open. Priority: P3. Area: terminal. It waits for another project.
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

State: open. Priority: P3. Area: design.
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

## 2687. The first download of the agent programs is invisible

State: open. Priority: P2. Area: installation.
Found on 2026-12-25 on a new machine.
After the approval, the runner downloads the pinned programs of Claude Code and Codex, which are several hundred megabytes.
During that time the machine reports no models for them, and no page says that a download runs or how far it is.
An import that starts in this time cannot use these harnesses.
Where: `describer.Describe` in `src/runner/internal/agents/describe.go`, and the Machines page.
A repair would report the progress as an installation from the settings page does, and New project would name it.

## 2688. A very slow download of an agent program is never tried again

State: open. Priority: P2. Area: installation.
Found on 2026-12-25 on a new machine.
A download from GitHub ran at about twenty kilobytes a second, while another file from GitHub came at eight megabytes a second.
The runner keeps such a connection until the limit of the whole transfer.
Where: `adapterCache.fetch` in `src/runner/internal/agents/adapter.go`.
A repair would open a new connection when the speed stays below a lower limit for some seconds.

## 2689. The server's refusal of a plan exit can end the turn while a lowering waits

State: open. Priority: P3. Area: agents.
Found on 2026-12-25 by reading the code, and not seen in a run.
The server judges a request by the lowered level as soon as the lowering waits, but the runner keeps the higher level until the command `SetLevel` reaches it.
A Claude Code agent can ask to leave its plan mode in that time.
The server then denies the request, and the runner cannot tell this denial from the owner's own.
When the denial reaches the runner before `SetLevel`, the runner sends the option `reject`, the adapter ends the turn as cancelled, and the report in the plan is lost.
Where: `ApplyRequestAsked` in `src/server/internal/requests/apply.go`, and `answerRequest` in `src/runner/internal/agents/requests.go`.
A repair would say in the command `AnswerRequest` that the level refused the request, or send it after the lowering is applied.

## 2691. A very late explorer report can bring the lead a second message

Priority: P3. Area: agents.
Found on 2026-12-25 in the review of issue 2690. State: open, and rare.
An explorer submits its report, and the call is delayed on its way to the server.
The explorer ends the same turn with the same report as text, and a later turn then gives another answer.
The delayed call arrives after that, and the lead gets a second message about the report.
No text is lost, because `read_worker` then returns the report and the later answer.
Every deployment mode behaves in the same way.
What must hold: the lead hears of one report once, whichever turn answered last.

## 2693. The whole import tests still fail intermittently under load on SQLite

State: open. Priority: P3. Area: tests and actions.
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

State: open. Priority: P3. Area: tests and actions.
Found on 2026-12-26 in a run of `TestSprintFiveHeldStarts` beside six other tests.
The case `HandedRunnerBehind` read another number of the last event from the server than the one it had saved before the cut of the link.
Five runs side by side passed directly afterwards.
A report of the runner that arrives between the reading and the cut would give this picture, but this was not proved.

## 2698. The model of an agent that Models chose cannot be changed

Priority: P2. Area: models.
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

Priority: P2. Area: agents. It waits for the owner.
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

Priority: P3. Area: usage.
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

Priority: P2. Area: teams and board.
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

Priority: P2. Area: previews.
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

Priority: P2. Area: import.
Found on 2026-12-26 in the work on issue 2700. State: open.
During the delivery of an import the server accepts a new proposal of the lead.
The owner can then neither accept nor drop it, because both answers say that the import is already complete.
The page can say that it waits for the owner, although no answer is possible.
A proposal that is still open when the delivery starts has the same end.
What must hold: the server refuses a proposal after the phase Import, and a proposal that is open at the start of the delivery gets a clear end.
Every deployment mode behaves in the same way.
Where: the tools of the end result in `src/server/internal/board/end_result.go`; the phases of an import in `src/server/internal/board/import.go`.

## 2707. Studio checks a sign-in once on each machine and keeps a state for each

Priority: P2. Area: sign in.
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

Priority: P2. Area: import.
Found on 2026-12-26 in a review. State: open.
GitHub merges a first delivery together with commits of the owner, and the owner then returns the import to work twice before the second pull request merges.
The second return leaves `refresh_base` empty, so the check starts at the first source commit and reports the files of the owner.
Every completed task is then refused, although the delivery would accept the history.
A local import that ended as partial and resumes after an unrelated commit of the owner probably has the same mismatch in the other direction.
What must hold: the check, the brief and the delivery of an import always use the same base.
Every deployment mode with GitHub is affected by the first case.
Where: `returnToImport` in `src/server/internal/board/import_previews.go`; `src/server/internal/board/import_prompts.go`.

## 2720. The comparison of imported states knows only the letters of Chromium on Linux

Priority: P3. Area: design. It waits for a check on another computer.
Found on 2026-12-26 while issue 2713 was fixed. State: open.
The editor draws letters, edges and borders with the rules that were measured in Chromium on Linux.
A runner on macOS captures with another drawing of letters, and nobody has measured the difference.
An import whose preview runs on a Mac can therefore show many states for review whose drawing is right.
What must hold: a faithful capture passes on every system on which a runner can capture.
Every deployment mode behaves in the same way.
Where: `deploy/openpencil-tools/ui-render.mjs`; `tools/ui-capture/lib/capture.js`; `tools/ui-capture/fidelity.test.mjs`.

## 2721. A few properties of a web page have no true equal in the drawing

Priority: P3. Area: design.
Found on 2026-12-26 while issue 2713 was fixed. State: open.
The drawing takes the nearest shape for them, their placement still passes, and the lead decides on the visible difference:

- Text in a font of the machine, which the page does not load, is drawn in another font.
- A strikethrough has the thickness that the font names, so from about 20 pixels of letter size on it is thinner than in the browser.
- A soft shadow with a spread on a box without an opaque background loses its spread.
- A text that is a component property and runs over several lines beside other elements is drawn as one block.
- The controls and gradients that the browser paints itself are pictures in the drawing, so they cannot be edited as shapes.
  The answer of the check names each of them with its share of the visible area.
  A state that is a picture for 90 percent or more goes to the lead.
- A box of `::before` or `::after` that changes its neighbours when it becomes an element is left out of the drawing.

What must hold: each of them is either drawn truly or named to the lead as a known difference.
Every deployment mode behaves in the same way.
Where: `tools/ui-capture/lib/capture.js`; `deploy/openpencil-tools/jsx.mjs`; `deploy/openpencil-tools/ui-render.mjs`.

## 2722. A screen of two interfaces can shift the whole percentage of an import

Priority: P3. Area: import.
Found on 2026-12-26 in the review of issue 2718. State: open.
A screen can belong to two selected interfaces, and it counts once in the whole import.
The whole percentage takes such a screen out of the second row, but it keeps the finished tasks of the first interface for the rest of that row.
With ten screens, of which two were shared, it showed 12% and fell to 7% when the second shared screen was declared.
Each row still shows its own counts, and 100% still needs every check to pass.
What must hold: the tasks of a sprint count only for the screens that the sprint owns.
The behaviour is the same in every deployment mode.
Where: `src/client/ui/src/screens/import-center/progress-model.ts`; `src/client/ui/src/screens/import-center/progress-scope.ts`; `src/server/internal/board/import_progress_built.go`.

## 2723. The share of pictures in an imported drawing is measured by boxes

Priority: P3. Area: design.
Found on 2026-12-26 in the review of issue 2713. State: open.
The check of an imported state names each layer that is only a picture, with its share of the visible area.
It subtracts the whole box of every child, also of an invisible child, and it counts the border of a gradient as part of the picture.
A gradient with an invisible overlay therefore reported 0%, although every visible pixel came from the picture.
A gradient button reported 84% instead of 96%, so the state passed without a decision of the lead.
The drawing looks right in these cases, but the lead does not learn that the layer cannot be edited as a shape.
What must hold: the share follows the visible pixels, and the limit of 90% applies before rounding.
Every deployment mode behaves in the same way.
Where: `tools/ui-capture/studio.mjs`.

## 2726. A few rare sequences still leave a preview running or repeat an action

Priority: P2. Area: previews.
Found on 2026-12-26 in the review of issue 2724. State: open.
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

Priority: P2. Area: repositories. It waits for the owner.
Found on 2026-12-26 in real use. State: open. The owner wants a redesign of this step later, so no change is made now.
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

Priority: P3. Area: agents. It waits for the owner.
Found on 2026-12-26 in real use. State: open. This is a note for later, and no change is made now.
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

Priority: P1. Area: chat. It waits for a check on another computer.
Found on 2026-12-26 in real use. State: fixed on the branch, and open until it is confirmed in the app.
An overall chat reads only a fixed list of paths.
That list left out the names in the root folder, and macOS 26 stops every program that cannot read them.
The check of the account runs in the same sandbox, so the chat ended with "account_unreadable" although the sign-in worked.
Codex and the Architecture chat were affected in the same way.
Claude Code also needed a temporary folder that such a chat can write.
The two tests that show this fault were never run on a Mac.
What must hold: an overall chat starts with each harness on macOS, and still reads nothing outside its own list.
Only a runner on macOS is affected, in every deployment mode.
Where: `src/runner/internal/sandbox/seatbelt_darwin.go`; `src/runner/internal/sandbox/global_chat_darwin_test.go`.

## 2736. A later part of the mockup record repeats the review of an accepted import sprint

Priority: P3. Area: import.
Found on 2026-12-27 while issue 2735 was fixed. State: open.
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

Priority: P3. Area: import.
Found on 2026-12-27 by reading the code while issue 2735 was fixed. State: open.
A requirement can combine shared components with a minimum count of screens, although the screens belong to other teams.
When its review comes before those teams recorded their screens, the count is not reached and the sprint returns to its team.
The team can only wait for the others or record their screens itself.
A requirement without a count is not affected.
What must hold: a missing screen that another open sprint names is no finding against a team that only counts it.
Every deployment mode behaves in the same way.
Where: `validateImportRecords` in `src/server/internal/board/import_evidence.go`.

## 2738. A shared component that a team lists but never records is not noticed

Priority: P3. Area: import.
Found on 2026-12-27 by the review of issue 2735. State: open.
A team can list its shared components on a `Components:` line of its inventory.
Its review compares that list with the mockup record only when the requirement has the check for standalone components.
With the check for linked components, a listed component that is missing from the record passes without a finding.
This was already so before issue 2735 was corrected.
What must hold: the review names each listed component that the record does not hold.
The line can hold free text in this case, so the correction must not demand a record for ordinary words.
Every deployment mode behaves in the same way.
Where: `src/server/internal/board/import_execution.go`, in the function that compares the inventory.

## 2739. A hosting machine that is approved but can never connect has no way out on the screen

Priority: P3. Area: installation.
Found on 2026-12-27 by the review of the first start of a machine. State: open.
A runner can fail on its own disk after the server accepted its join and before it saved its identity.
Such a machine waits for approval, and a person can approve it although its runner is gone.
A worker in this state offers Remove after a minute.
The machine that hosts the server does not, because its removal would strand a runner that works.
What must hold: a hosting machine whose runner never connected can be joined again.
Personal mode approves its runner itself, so only a server installation is affected.
Where: `src/client/ui/src/screens/service.tsx` and `src/server/internal/machines/join.go`.

## 2740. An import cannot review its work on a machine with one place beside its leads

Priority: P3. Area: import.
Found on 2026-12-27 by the review of the number of agents in an import. State: open.
A builder keeps its place on the machine while its task is in review.
When the leads and this builder fill the machine, the reviewer waits until a lead stops the builder.
Two team leads and the Import lead reach this state on a machine with four places.
The limit of a machine follows from its memory, and a machine with eight gigabytes has about sixty places.
The case therefore needs a limit that the owner set to four or less, or other agents that fill the machine.
What must hold: an import moves on by itself on each machine that can hold its leads and one more agent, or Studio says that the machine is too small before the import starts.
Every deployment mode behaves in the same way.
Where: `src/server/internal/agents/workers.go`, in the function `importBuilds`.

## 2742. One shared preview page holds back every screen team of an import

Priority: P2. Area: import.
Found on 2026-12-27 while Studio imported its own repository. State: open.
The three screen teams had 28 tasks ready, and none could start before the shared preview page passed its review.
The page took 41 minutes, with one builder or one reviewer at work at a time, although the owner had allowed ten agents.
Its first task held the whole page: the build, the sample records, the frames, the desktop stand-in and the missing-data report.
What must hold: the shared part that other teams need is the smallest first task, and the rest of it follows while the teams already build.
Every deployment mode behaves in the same way.
Where: `src/server/internal/teams/roles/shipped/import-lead.md` and the briefs of the import's teams in `src/server/internal/board/`.

## 2743. The installation of packages stops without progress in a builder's own worktree

Priority: P2. Area: runner.
Found on 2026-12-27 while Studio imported its own repository. State: open. The cause is not known.
A builder ran `pnpm install --frozen-lockfile --ignore-scripts --ignore-pnpmfile` for the website in its own worktree.
The command stayed at "Verifying lockfile against supply-chain policies (206 entries)" for about ten minutes, and the builder ended it.
The team then worked in the shared checkout of its lead, so builders of one team shared one folder.
To check first: whether the sandbox of a builder lets this step reach the package registry.
What must hold: the installation finishes in a builder's own worktree, or it fails within a short time with its reason.
Every deployment mode behaves in the same way.
Where: the sandbox of an agent in `src/runner/internal/sandbox/`.

## 2744. An import puts its previews into a fixed folder that the repository may not have

Priority: P3. Area: import.
Found on 2026-12-27 while Studio imported its own repository. State: open.
Every import may write its preview pages only to `src/frontend/mockups/`, `design/` and `docs/`.
The website of this repository lives in `src/client/ui/`, so the import creates a new folder `src/client/ui/` for its previews.
What must hold: the folder of the previews follows the layout of the imported repository, and the teams, the checks and the pages read it from one place.
Every deployment mode behaves in the same way.
Where: `deliveryFolders` in `src/contracts/importpaths/delivery.go`.

## 2745. A board card says "0 of 7 verified" without saying what is counted

Priority: P2. Area: teams and board. It waits for the owner.
Found on 2026-12-27 while Studio imported its own repository. State: open.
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

Priority: P3. Area: import. It waits for the owner.
Found by the owner on 2026-12-27 during an import. State: open. It needs a redesign.
When the deliverables are ready, a green box with the button Review deliverables appears under the conversation.
It stays there until the import ends, although it is news only for a short time.
On 2026-12-27 the owner decided to hide the box, and it no longer appears in the chat.
The tab Deliverables and the pages of the Import center lead to the deliverables meanwhile.
What must hold: the box goes away after a short time, and the deliverables stay easy to reach from the chat.
How the button is shown is to be designed again, together with issue 2747.
The new design needs a picture that the owner approves before it is built.
Every deployment mode behaves in the same way.
Where: `src/client/ui/src/screens/chat.tsx`, and `ReviewDeliverables` in `src/client/ui/src/screens/import-center/review-deliverables.tsx`.

## 2750. An import cannot record a screen of the desktop application as a screen

Priority: P3. Area: import.
Found on 2026-12-27 during an import. State: open.
Studio counts a screen as captured only through a web address.
The launch, log and failure pages of the desktop application have no address, so the import had to count them as components.
The owner had to decide about this change without a clear explanation of its effect.
What must hold: a screen without an address can be captured, checked and counted as a screen.
Every deployment mode behaves in the same way.
Where: the inventory and the captures of an import in `src/server/internal/`.

## 2751. The limit of agents counts the whole import and not each team

Priority: P2. Area: import. It waits for the owner.
Found on 2026-12-27 during an import. State: open. It needs a decision of the owner.
The number "Agents side by side" in Extras limits the builders and reviewers of all teams of an import together.
The five teams of one import shared ten places, so a team stopped its builders to give places to another team.
The owner expected one limit for each team and one limit for each machine.
The workflow has a limit for a whole run and for each role in it, and a machine has its own limit, but no team has one.
What must hold: the limits that a person sets are the limits that apply, and each one says what it counts.
Every deployment mode behaves in the same way.
Where: `importFull` in `src/server/internal/agents/workers.go`, `src/server/internal/importscope/extras.go`, and `src/server/internal/workflow/limits.go`.

## 2755. The number of components to draw jumps during an import, and it counts states

Priority: P2. Area: import. It waits for the owner.
Found by the owner on 2026-12-27 during an import. State: open.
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

## 2758. A wrapped label is refused when one of its lines is only a picture character

Priority: P3. Area: design.
Found in a review on 2026-12-27. State: open.
A label can wrap onto two lines, and one of these lines can hold only a character that is drawn as a picture, such as an emoji.
The capture then gives the text property of the label to the next text of the component.
The import refuses to draw this component and names the property, so no work is lost and nothing passes wrongly.
An instance that sets a wrapped label with such a character also loses its line breaks.
What must hold: the property belongs to the whole label, whatever its lines hold.
Every deployment mode behaves in the same way.
Where: the text part of `tools/ui-capture/lib/capture.js`, and `renderSpec` in `deploy/openpencil-tools/ui-spec.mjs`.

## 2759. The finished drawing of a large import has about 175,000 layers in one file

Priority: P2. Area: design.
Measured on 2026-12-27 with copies of real pages. State: open.
An imported page has about 430 layers, and an import can have several hundred pages.
At 175,000 layers, one group of 32 pages needs about 132 seconds and 9.2 gigabytes of memory in the design tool's service.
Most of this time goes into opening the file, which no setting of the design tool makes shorter.
Nobody has measured how long a person waits for such a drawing in the design view.
What must hold: a person can open and edit the finished drawing on an ordinary computer.
A possible way is one design page per area, of which only the needed ones are opened.
Every deployment mode behaves in the same way, and personal mode has less memory.
Where: `deploy/openpencil-tools/ui-import.mjs` and `src/server/internal/mockups/ui_drawing.go`.

## 2762. The screens call the first setup of a repository importing, and it should be initializing

Priority: P3. Area: website. It waits for the owner.
Decided on 2026-12-27. State: open.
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

Priority: P3. Area: architecture.
Found on 2026-12-27 during an import. State: open.
The action "Focus on the graph" fills the window on a project's architecture page.
On a repository's architecture page the sidebar, the tabs and the agent panel stay visible.
The condition for the focus names a repository's board and leaves its architecture page out.
What must hold: the action fills the window on both pages.
Every deployment mode behaves in the same way.
Where: the constant `focus` in `src/client/ui/src/app.tsx`.

## 2765. Small gaps that remain in the capture and the drawing of an interface

Priority: P3. Area: design.
Found on 2026-12-27 in the reviews of the capture tool. State: open.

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
- A dotted border of two pixels that is enlarged twice gets round dots, and the browser keeps them square.
- A dashed box that the page both scales and moves can lose its scale.
- A component that the page shows at less than one percent of its size is not measured rightly.
- A placed button whose page replaces the gradient of the component with one plain colour keeps the gradient, and the check reports it.

What must hold: each of them ends in a right drawing or in a message that names the cause.
Every deployment mode behaves in the same way.
Where: `tools/ui-capture/studio.mjs`, `tools/ui-capture/lib/capture.js` and `deploy/openpencil-tools/ui-import.mjs`.

## 2768. A person's edit of a placed layer goes when the website removes that layer

Priority: P2. Area: design.
Found by a review on 2026-12-28. State: open.
A person can change a layer of a placed component in OpenPencil, for example its text.
The website can later remove that layer from the component.
The next import of the component then removes the layer from each page, together with the change of the person.
OpenPencil does the same when a person deletes a layer of a component.
Edits of layers that stay are kept, and the page stays protected.
The previous drawing remains in the history of the repository.
Studio could name such a page before it draws the component again.
Every deployment mode behaves in the same way.

## 2773. A finished task waits while another builder has uncommitted files in the same checkout

Priority: P2. Area: teams and board. It belongs together with 2743.
Found on 2026-12-27 during an import, in two teams at once. State: open.
Builders of one team can share a checkout when their own worktrees are not usable (issue 2743).
Studio closes a task only when the checkout holds no uncommitted change.
It also counts the files of the other builders, so finished work waits for unfinished work.
What must hold: only the files of a task decide whether the task can close, or the refusal names the task that it waits for.
Every deployment mode behaves in the same way.
Where: `src/server/internal/board/tasks.go`.

## 2774. A restart of Studio ends the capture that is running, and the previews stay away

Priority: P2. Area: import.
Found on 2026-12-28 during two updates of a running import. State: open.
A list of captures survives a restart of the server.
The capture that runs at that moment ends as failed, and the previews of the import do not come back.
Each team must start its preview again and send its list again.
What must hold: Studio brings the previews of a running import back after a restart, and it repeats a capture that the restart ended.
Every deployment mode behaves in the same way.
Where: `src/server/internal/mockups/`, and the previews in `src/runner/internal/previews/`.

## 2776. An agent cannot look at the drawing of a state that passed its check

Priority: P3. Area: design.
Found on 2026-12-28 during an import. State: open.
A check returns pictures only of the places that differ, so a passed state returns none.
A lead that must look at a finished drawing asks another agent to export it.
What must hold: an agent can ask for the picture of a drawing whatever the result of its check is.
Every deployment mode behaves in the same way.
Where: `src/server/internal/mockups/ui_check.go`.

## 2777. Text in the Noto Naskh Arabic font sits three pixels too low in a drawing

Priority: P3. Area: design.
Measured on 2026-12-28 with the trial import. State: open.
The font has another height above its base line than the drawing assumes.
The text is right, and its place differs by three pixels from the browser.
What must hold: a text sits where the browser shows it, whatever font the page names.
Every deployment mode behaves in the same way.
Where: `tools/ui-capture/lib/capture.js` and `deploy/openpencil-tools/ui-render.mjs`.

## 2778. Two temporary parts of the design tool can go after an update and after an import

Priority: P3. Area: design.
Recorded on 2026-12-28. State: open.
The build of the design tool corrects a fault of OpenPencil that keeps an old outline when a component is drawn again.
This correction can go when the pinned version of OpenPencil holds its own correction.
The check for a person's edits also accepts the fingerprints that Studio saved before 2026-12-28.
This acceptance can go when no import that began before that day is running.
Every deployment mode behaves in the same way.
Where: `deploy/editor/install.mjs`, and `layerHash` in `deploy/openpencil-tools/ui-spec.mjs`.

## 2779. The description of a setup download leaves out OpenCode

Priority: P3. Area: website. It waits for the owner.
Found on 2026-12-28 while the guides were compared with the code. State: open.
The screen says that a setup download supports Claude Code, Codex, Cursor and Antigravity.
Since 2026-12-24, it also holds OpenCode.
What must hold: the text names every program that the download supports, and the owner sees the new text first.
Every deployment mode behaves in the same way.
Where: `backup.scope` in `src/client/ui/src/texts/en.json`.

## 2780. Five small differences remain at words with a ground, round borders and shadows

Priority: P3. Area: design.
Found on 2026-12-28 during a repair. State: open.
The drawing now has one ground for each line of a code text, and a part of a card follows the round corner of its border.
These differences remain:

- A placed component can break a code text into more lines than the component has.
  The additional lines then have no ground, because a placed component cannot get a layer that its component does not have.
  The check does not see the missing ground when it has the colour of the panel around it.
- The border of a card becomes a layer above the content when a part reaches over it.
  This layer is cut together with the card, so its outer edge is a little too light at the round corners.
- A part with a border, a shadow or a cut of its own at a round corner of a card still covers the border there.
- Words on several lines keep one ground around all lines when their border has several colours.
- A component gives its shadow also to a part that hangs out of it, such as a list under a field.
  A page draws this shadow in a layer of its own, but the placed copies of a component need the same layers as the component.

What must hold: each of them looks as it does in the browser, or the check of the picture reports it.
Every deployment mode behaves in the same way.
Where: `tools/ui-capture/lib/capture.js` and `deploy/openpencil-tools/ui-spec.mjs`.

## 2784. Two tools hold the lock of a machine while they wait for its runner

Priority: P2. Area: agents.
Found on 2026-12-28 while the drawing tool was repaired. State: open.
The tools `read_action_run` and `move_project` wait for an answer of the runner inside their transaction.
Until the answer arrives, every other operation of this machine waits.
What must hold: no tool waits for another program while it holds the lock of a machine.
Every deployment mode behaves in the same way.
Where: `src/server/internal/link/unary.go` and the two tools.

## 2785. Small differences remain on pages with overlapping parts

Priority: P3. Area: design.
Found on 2026-12-28 during a repair. State: open.

- A component keeps the wrong order of its overlapping parts, because only pages are repaired.
- A box without an opaque ground still gives its shadow to the parts that hang out of it.
- Some lines of text sit one pixel low.
  This was seen on the architecture map with an open search, the Discover page of an import, the setup of agents, the loading end result and the cited paragraph.
- On the architecture map with an open search, the round marks beside the titles differ slightly.
- A small icon on the pages of questions still differs from the browser.

What must hold: each of them looks as it does in the browser, or the check of the picture reports it.
Every deployment mode behaves in the same way.
Where: `tools/ui-capture/lib/capture.js`.

## 2789. Several reads of a large drawing at once can time out in their queue

Priority: P3. Area: design.
Found on 2026-12-28 by the review of the repair of issue 2786. State: open.
The wait for a free place and the work itself share one limit of 150 seconds.
With a drawing that needs 40 seconds to open, the fourth read at once is cut off, and its answer says that the tools are unavailable.
Each read opens the file again, because the editor starts a new process for each call.
A stop during the save of a drawing is answered with "could not confirm", also when the file was saved.
What must hold: a read waits for its turn, and an answer says what happened.
Every deployment mode behaves in the same way.
Where: `src/server/internal/mockups/openpencil.go` and `deploy/openpencil-tools/adapter.mjs`.

## 2790. One page without a page name turns off the rule for prepared pages

Priority: P3. Area: import.
Found on 2026-12-28 by the review of the repair of issue 2787. State: open.
The check of a link treats a parameter such as `?page=` as the choice of a prepared page only when every screen of the import has it.
One screen without it, or a name without letters such as `?page=404`, turns the rule off, and every link that relies on it fails its check.
An import with fewer than ten screens allows no name twice.
An application that is routed only by such a parameter counts as prepared pages, so a control that only opens a menu passes and is listed as checked by its address only.
What must hold: one unusual page does not change the check of the others.
Every deployment mode behaves in the same way.
Where: `src/server/internal/mockups/ui_links.go`.

## 2793. A link save that is sent again during its save can answer with an error

Priority: P3. Area: import.
Found on 2026-12-28 by the review of the repair of issue 2791. State: open.
The connection of a waiting call can break, and the runner then sends the call again.
When the server notices the broken connection only while the editor works, the second copy answers "The preview could not be inspected".
Nothing is saved in this case, and the agent must send the links again.
What must hold: the living copy of the call takes over, is saved once and gets its normal answer.
Every deployment mode behaves in the same way.
Where: `flowTurn` in `src/server/internal/mockups/ui_flow.go`.

## 2794. A long list with pages that hang can hold the drawing for more than ten minutes

Priority: P3. Area: import.
Found on 2026-12-28 by the review of the repair of issue 2791, by reading. State: open.
A capture list keeps the drawing from its first finished comparison until the end of its turn.
Each call to the browser ends after 50 seconds, but a list of 64 pages with many hanging pages adds these waits together.
Waiting saves of links can then pass the limit of ten minutes that the runner sets for a call.
What must hold: a turn of a list gives the drawing back after a fixed time.
Every deployment mode behaves in the same way.
Where: `checkGroup` in `src/server/internal/mockups/ui_group.go`.

## 2795. The row for screens and design can show Done before the final drawing is registered

Priority: P3. Area: import.
Found on 2026-12-28 by the review of the repair of issue 2792. State: open.
The Import step now counts every valid check, so a row without its own sprint can reach its full count before the last registration.
The website then shows "Done" for this row, although the import still needs the registered drawing.
The import itself does not finish early.
What must hold: the row shows "Done" only when nothing is left to do for it.
Every deployment mode behaves in the same way.
Where: `progress-model.ts` of the Import step in `src/client/ui/`.

## 2796. A click on a team in the side bar does not open its lead

Priority: P2. Area: website.
Found by the owner on 2026-12-28. State: open.
A person has to click twice on a team in the side bar before the chat of its lead opens.
What must hold: one click on a team opens the chat of its lead.
The arrow beside the team still folds and unfolds its agents.
The cause is not found yet.
The code already gives the row a link to the lead, so the first step is to repeat the fault in a browser, on an open and on a folded team.
Every deployment mode behaves in the same way.
Where: `TreeRow` and `ProjectTree` in `src/client/ui/src/app.tsx`.

## 2799. Four small gaps remain when one call saves the links of many pages

Priority: P3. Area: import.
Found on 2026-12-28 by the review of the repair of issue 2798. State: open.
Pages of one call can fall into two save rounds.
When the machine is offline or the editor is busy in the second round, the whole call answers with an error and does not name the pages that are already saved.
Very long refusals of many pages can make the answer larger than 64 KiB, and saved pages then read as refused.
A stop of one agent no longer cancels the editor while a round holds several pages, but nothing of that agent is saved.
No test covers a stop or a lost scope with several pages in one call.
In each case a repeated call is safe, and it answers for the saved pages from their receipts.
What must hold: the answer always names each page that is saved.
Every deployment mode behaves in the same way.
Where: `src/server/internal/mockups/ui_flow.go`.

## 2805. A link that starts with a slash opens nothing in a saved page

Priority: P2. Area: previews.
Found on 2026-12-28 during a real import. State: open.
Studio serves a saved page below an address with a key.
A link such as `/details.html` leaves out this key, and the page does not open.
The agents are told to use relative links, and a team tests one saved link before it captures all pages.
What must hold: a link opens the saved page however the page writes it, or `record_mocks` names the links that cannot work.
Every deployment mode behaves in the same way.
Where: `src/server/internal/display/listener.go` and the frame of a saved page in `src/server/internal/mockups/`.

## 2807. Small gaps remain in the checks and reviews of an import

Priority: P3. Area: import.
Found on 2026-12-28 and 2026-12-29 by reviews. State: open.
A page check is refused, and not tried again, when another list checks its component at the same moment.
The text that names the missing states is sent only once for the same gap.
Five confirmed picture defects can hide the reason of a failed link, while the state still counts as failed.
A difference of one pixel that all four measures report counts as a defect, and only an override after three changed rounds ends it.
A task that both vendors worked on needs a third vendor or the owner for its review.
What must hold: each case ends without a person, or its text says what a lead can do.
Every deployment mode behaves in the same way.
Where: `src/server/internal/mockups/ui_drawing.go`, `src/server/internal/board/import_results.go` and `src/server/internal/modelpolicy/review.go`.

## 2808. The search for stalled work is expensive when many tasks stall at once

Priority: P3. Area: agents.
Found on 2026-12-29 by a review. State: open.
One sweep over 198 stalled tasks took between 3,594 and 4,782 queries in a test.
A project that moves takes about 30.
A builder that worked between two starts that errored can also miss a later reminder of its lead, because both reminders use the same key.
What must hold: the cost of a sweep does not grow by many queries for each task.
Every deployment mode behaves in the same way.
Where: `superviseWork` in `src/server/internal/agents/recovery.go`.

## 2811. The review browser leaves out large pictures and the main part of a long page

Priority: P2. Area: import.
Found on 2026-12-29 by the reviewers of an import. State: open.
The browser leaves out a picture of more than 32 KiB, and it cuts the text of a page after 1,250 characters.
On a page with a full sidebar and a conversation, the text ends before the main area begins.
The browser also reads a page before an embedded sample has finished loading, and the report then shows only "Loading…".
Two reviews stopped for this reason, although the pages had no fault.
The Import lead found a way around it: two clicks that fold the sidebar and hide the conversation before the page is read.
A dense page, such as an architecture map, still has no picture after that.
What must hold: a reviewer receives a usable picture and the text of the main area of every page, without a person and without a special click.
Every deployment mode behaves in the same way.
Where: `snapshot`, `observe` and the picture limit in `deploy/review-browser/browser.mjs`, and `inspectBrowser` in `src/server/internal/mockups/review_browser.go`.

## 2812. The text that an Import lead gives to a reviewer at its start is dropped without a word

Priority: P2. Area: import.
Found on 2026-12-29 by the Import lead during an import. State: open.
For the review of an import deliverable, Studio replaces the text of the lead with its own brief.
The lead is not told, so it believed that its reviewers knew a way around a limit of the review browser.
The reviewers stopped again at the same limit until the lead sent the same text as a message.
What must hold: the reviewer receives the text of the lead after the brief, marked as advice that changes no required check, or the start is refused with a clear reason.
Every deployment mode behaves in the same way.
Where: `StartWorker` in `src/server/internal/teams/tools.go`, where the brief of `PrepareImportReview` replaces the task.

## 2814. The browser of the desktop application shrinks to 300 pixels while Inspect is on

Priority: P2. Area: desktop.
Found on 2026-12-28 by the import of this repository. State: open.
The canvas of the browser gets the class `inspect` while a person inspects a page.
The same class name styles the small Inspect button in the top bar, and that rule sets a maximum width of 300 pixels.
The canvas therefore becomes a narrow column, and the page in it is hard to use.
What must hold: the canvas keeps its full width while Inspect is on.
Only the desktop application shows this browser, in every deployment mode.
Where: `.inspect` in `src/client/ui/src/css/base.css`, `.bw-canvas.inspect` in `css/browser.css`, and `screens/address-browser.tsx`.

## 2816. The merge review shows zero commits when it opens from the repository overview

Priority: P3. Area: website.
Found on 2026-12-28 by the import of this repository. State: open.
The overview opens the review with the fixed number zero, because it does not know the number of commits.
The review takes this number as a fact.
The same review shows the right number when it opens from the Git page of a project.
What must hold: the review shows the real number of commits, or no number.
Every deployment mode behaves in the same way.
Where: `src/client/ui/src/screens/center.tsx`, at `server-merge-review`, and `ServerMergeReview` in `screens/git.tsx`.

## 2817. The result of a finished sprint shows a question mark in place of an icon

Priority: P3. Area: website.
Found on 2026-12-28 by the import of this repository. State: open.
The line about the latest product review asks for the icon `file-check`, and the icon set does not hold it.
The website then draws a question mark.
What must hold: every icon name in the source exists in the icon set, and a check finds a missing one.
Every deployment mode behaves in the same way.
Where: `src/client/ui/src/screens/workflow.tsx` and `src/client/ui/src/icons.ts`.

## 2818. The hash of a commit runs under the picture of its author in a narrow history list

Priority: P3. Area: website.
Found on 2026-12-28 by the import of this repository. State: open.
A row of the history keeps the author, the hash and the time on one line.
In a narrow list the name of the author has no width left, and its picture does not give way.
The picture then covers the start of the hash.
What must hold: no part of the row covers another part at any width of the list.
Every deployment mode behaves in the same way.
Where: `.git-commit-row .meta` and `.git-author` in `src/client/ui/src/css/git.css`.

## 2819. The About page names the wrong licence of LGTM Studio

Priority: P2. Area: website.
Found on 2026-12-28 by the import of this repository. State: open.
The server sends the text "Apache License 2.0" as the licence of LGTM Studio.
The file `LICENSE` and the packages name the GNU Affero General Public License, version 3 only.
The owner chose that licence on 2026-11-14.
Two tests expect the wrong text, so they hold the fault in place.
What must hold: the About page names the licence of the file `LICENSE`.
Every deployment mode behaves in the same way.
Where: the constant `Licence` in `src/server/internal/settings/status.go`, `stage_two_rest_b_settings_test.go` in `src/server/integration/link/`, and `src/client/ui/e2e/settings.spec.ts`.

## 2820. A link to a task that is not loaded opens an unfinished page

Priority: P2. Area: website.
Found on 2026-12-28 by the import of this repository. State: open.
A message, a question and an agent thread can name a task.
When the website has not loaded that task, their link uses the short address of a task, without its sprint.
That address shows "Task is not connected yet" beside the thread.
The service does send tasks, so the page for a task exists under the address with the sprint.
What must hold: the short address opens the task, or says that the task no longer exists.
Every deployment mode behaves in the same way.
Where: `taskPathById` in `src/client/ui/src/data.ts`, the entry `task` of `REAL_VIEWS` in `app.tsx`, `screens/messages.tsx` and `thread.tsx`.

## 2821. The bottom bar of the Models step breaks its text into single letters on a phone

Priority: P2. Area: website.
Found on 2026-12-28 by the import of this repository. State: open.
The first-run setup shows a bar with a status text and three buttons.
The buttons keep their width on a phone, so the text gets the width of one letter.
The bar then grows over most of the window and covers the table of models.
The settings page has a rule that wraps this bar, and that rule leaves the first-run setup out.
What must hold: the text and the buttons of the bar wrap onto separate lines in a narrow window.
Every deployment mode behaves in the same way.
Where: `.model-save-bar` in `src/client/ui/src/css/models.css`.

## 2822. The Discover step of an import breaks its heading into single letters on a phone

Priority: P2. Area: website.
Found on 2026-12-28 by the import of this repository. State: open.
The step keeps the map and the progress side by side in a window of 390 pixels.
The progress takes almost the whole width, so the heading of the map runs down the page one letter at a time.
The map itself is not visible.
What must hold: the map and the progress stand below each other in a narrow window.
Every deployment mode behaves in the same way.
Where: `src/client/ui/src/css/import-discover.css`.

## 2823. The preview browser reads a saved page before its own steps have finished

Priority: P3. Area: import.
Found on 2026-12-29 by the import of this repository. State: open.
Some sample pages reach their state by pressing a control after they load.
The browser waits 200 milliseconds and then reads the page, unless the page sets `data-state-ready`.
The page `start-connect` in the state `connecting` still shows an enabled button at that moment, and the finished page has no enabled control.
Studio then asks the reviewer for a click that cannot work.
What must hold: a sample page with its own steps sets `data-state-ready` to `false` first and to `true` at the end, and the guide for sample pages says so.
Until then, a call with an explicit `data-theme` waits longer and reads the finished page.
Every deployment mode behaves in the same way.
Where: `deploy/review-browser/browser.mjs` and `src/frontend/mockups/records/start-steps.ts`.

## 2824. The sample build does not notice when its stand-in for the server address is not used

Priority: P3. Area: import.
Found on 2026-12-29 by the review of the import of this repository. State: open.
The build of the sample pages replaces one value in the product file `address.ts`.
It finds this file by its fixed path.
When the product file moves, the build succeeds without the replacement, and the page `start-connect` in the state `fixed-error` shows the wrong form.
What must hold: the build fails when it did not make the replacement.
Only the sample pages are affected, in every deployment mode.
Where: the function `load` in `src/frontend/mockups/host/build.mjs`.

## 2826. Whether Studio can be built on Visual Studio Code is not investigated

Priority: P3. Area: website.
Asked on 2026-12-29. State: open.
The idea is to modify Visual Studio Code so that it becomes Studio, instead of building the editor, the file explorer and similar parts again.
The investigation must say which parts of Studio this replaces, and which parts must be built as they are now.
It must also cover the licence, the work of following new versions, and the website, because Studio runs in a browser and in the desktop app.
Nothing is built before the owner decides.

## 2828. A setup that Studio could not apply can still retire workflow proposals

Priority: P2. Area: import.
Found on 2026-12-29 by the review of the automatic setup. State: open.
Studio reads the agent profiles and the workflows of the commit before it applies the setup of that commit.
That read has its own write, which retires each proposed version that the commit does not hold.
When the application of the setup then fails or is refused, the retired proposals stay retired.
What must hold: a setup that is not applied leaves the workflow and profile proposals as they were.
Where: `ProposeCommit` in `src/server/internal/workflow/definitions.go` and `repositorySetup` in `src/server/internal/checkouts/import.go`.

## 2829. The design file of an import is hard to read and heavy to open

Priority: P1. Area: import. State: partly fixed.
The first complete import on 2026-12-29 placed all the screens and components in one row on the Components page.
The file had about 185,000 layers and 1,181 links.
OpenPencil took about 80 seconds to open it, and a browser tab was reset during a later attempt.

The importer now groups screens by area and places the states of each screen side by side in a named section.
The [organized drawing and exported copies](specs/2026-12-29-tidy-design-files.md#what-the-importer-and-the-organizer-now-do) retain all 435 states and account for all 1,181 links.
Studio still opens the full registered drawing.
The remaining work is to open an area directly in Studio, follow links across files and verify browser opening times.
What must hold: an imported design opens quickly, and a person can find a screen and follow its links.
Where: `deploy/openpencil-tools/ui-import.mjs` and `src/server/internal/mockups/ui_drawing.go`.

## 2830. A frame counts as reachable when its address answers with an error

Priority: P3. Area: website.
Found on 2026-12-29 by reading the code. State: open.
The website asks the address of a display port once before it shows the frame.
The request does not see the status, so an answer such as 404 or 502 counts as a success.
The person then sees an empty frame and no "Retry".
A second fault is related: an update of the preview list clears the error of a frame that is still unreachable.
What must hold: a frame that cannot show its page says so.
Where: `displayAnswers` in `src/client/ui/src/server/display.ts` and `src/client/ui/src/screens/browser.tsx`.

## 2831. The packaged server and a stack without its service have no recovery of a stopped container

Priority: P3. Area: installation.
Found on 2026-12-29 by a review. State: open.
The recovery service belongs to the stack that Studio installs as a service.
A server package, and a stack that a person starts with Compose, start a failed container only by Docker's own rule.
What must hold: a container that stopped by itself runs again on every way of installing Studio.
Where: `deploy/stack-recover.sh` and `deploy/stack-service.sh`.

## 2832. A container that a person stops at the moment of a recovery can start again

Priority: P3. Area: installation.
Found on 2026-12-29 by a review. State: open.
The recovery reads which containers a person stopped, and then it starts the others.
A stop between these two steps can be undone.
A recovery that starts again more than about a minute after a stop can forget the stop when no stopped container is left.
What must hold: a stop by a person stays.
Where: `deploy/stack-recover.sh`.

## 2833. A data folder of the server that cannot be read is reported as a fault of the key store

Priority: P2. Area: desktop.
Found on 2026-12-29 by a review. State: open.
The desktop names the folder when the folder of the runner is wrong.
When the data folder of the server is wrong, the message names no folder, or it blames the key store.
What must hold: the message names the folder and what is wrong with it.
Where: `src/client/electron/single-node.mjs`.

## 2834. Three rare states of GitHub refuse the delivery of an import

Priority: P2. Area: import.
Found on 2026-12-29 by a review of the delivery. State: open.
A delivery is refused when squash merges are switched off while its pull request is open.
A rebase merge of an import commit with two parents makes the next import refuse its base.
A retry after the import changed says that the branch is already in use.
What must hold: each of these states has a way on that the message names.
Where: the delivery in `src/server/internal/checkouts` and `src/runner/internal/checkout/studio_import.go`.

## 2835. Commits that agents make in a folder keep the private address of the person

Priority: P2. Area: agents.
Found on 2026-12-29 by a review of the delivery. State: open.
The commit of a delivered import has the no-reply address of GitHub.
The commits of the agents in the local folder take the address from the Git settings of the computer.
They become public when somebody pushes that branch.
What must hold: a commit made through Studio shows only the address that the person chose for public commits.
Where: `src/runner/internal/agents` and `src/runner/internal/checkout`.

## 2836. A page of the flows cannot load a script from the folder above it

Priority: P3. Area: import.
Found on 2026-12-29 by a review of the previews. State: open.
A flow page that imports `../assets/app.js` gets the answer 404.
The same page works as a preview.
What must hold: a flow page loads the same files as its preview.
Where: `src/server/internal/mockups/frames.go`.

## 2837. Some unusual lines count as a review verdict, and one ordinary line does not

Priority: P3. Area: import.
Found on 2026-12-29 by a review. State: open.
A pass counts at the end of a line that starts with a block quotation, an HTML tag or the words "Rejected. Not".
Every check with its evidence must still be there, so a wrong acceptance needs a complete verdict in such a line.
A verdict after a sentence with one inch sign, such as a 13" laptop, is refused, and the reviewer has to write it again.
What must hold: only a verdict that the reviewer states counts, and every such verdict counts.
Where: the verdict reader in `src/server/internal/board`.

## 2838. A new test that is skipped blocks a task whenever another test fails

Priority: P3. Area: tests and actions.
Found on 2026-12-29 by a review. State: open.
Studio cannot tell whether a new test skips itself on purpose or was switched off by the change.
It keeps the block and says so.
A worker of a repository project without a branch of a lead has no commit to compare with, so its affected tests are all tests.
What must hold: a test that skips itself on this system does not block, and a worker always has a commit to compare with.
Where: `src/server/internal/testruns/base_checks.go`.

## 2839. A builder can move the branch that its tests are compared with

Priority: P3. Area: agents.
Found on 2026-12-29 by a review. State: open.
The agents of a repository share one Git folder, so a builder can move the branch of its lead to its own commit.
Studio would then take the builder's own work as the state before the change.
The full run of the project would still show the failure.
This entry belongs to the security test at the end.
What must hold: the commit of the comparison comes from Studio's own record.
Where: `src/runner/internal/testsource/snapshot.go`.

## 2840. The Git settings of the sandbox lose their cover after a program outside rewrites them

Priority: P3. Area: agents.
Found on 2026-12-29 by the builder of issue 2572. State: open.
The sandbox lays its own copy over the settings file of the repository.
When a program outside replaces that file, the real file shows through until the agent starts again, and the agent can write it.
A repository with settings for each worktree has no such cover, so its hidden checkout still looks deleted there.
On macOS the sandbox cannot lay a copy over a file, and only the instruction to the agent helps.
What must hold: an agent never writes these settings and never reads the hidden checkout as deleted.
Where: `src/runner/internal/sandbox/bubblewrap_linux.go`.

## 2841. A start that waits for the installation of a tool shows only that it starts

Priority: P3. Area: website.
Found on 2026-12-29 by the builder of issue 2286. State: open.
The server sends the name of the tool while the machine installs it.
The website does not show it, so a start of ten minutes looks as if nothing happened.
It needs a picture first.
What must hold: a person sees which tool is being installed.
Where: `Agent.installing_tool`, and `src/client/ui/src/server/agent-records.ts`.

## 2842. An agent that errored and keeps its folder has no action in the stall notice

Priority: P2. Area: teams and board.
Found on 2026-12-29 by the builder of the stall notice. State: open.
No other agent can take the work while the folder is held, and Studio takes no folder away by itself.
The notice names the agent and offers nothing to press.
What must hold: a person can end the agent from the notice, or read where to do it.
Where: `src/server/internal/agents/stall_action.go`.

## 2843. The instructions of the import lead are almost at their limit

Priority: P3. Area: import.
Found on 2026-12-29 by the builder of the stall notice. State: open.
The file has 28,616 of 28,672 allowed bytes.
The next addition fails a test.
What must hold: the instructions are shorter, and each of them is still needed.
Where: `src/server/internal/teams/roles/shipped/import-lead.md`.

## 2844. The map of an import keeps running while the import is paused

Priority: P2. Area: import.
Found on 2026-12-29 by the builder of the pause. State: open.
The map is written by a job of the repository and not by an agent of the project.
A pause stops only the agents of the project.
What must hold: a pause of an import stops everything that uses a model for it.
Where: `src/server/internal/architecture`, and the pause in `src/server/internal/agents`.

## 2845. The Import step cannot show the round of a review or the time of a drawing

Priority: P3. Area: import.
Found on 2026-12-29 by the builder of the new import screens. State: open.
The server sends no round and no rejection for a review, no time for a list in the drawing and no finish time for a team.
A review that came back therefore reads "Blocked".
What must hold: the step names a rejected review and its round, and shows how long the drawing works on a list.
Where: `GetImportProgressResponse` in `src/contracts/proto/lgtm/v1/work.proto`.

## 2846. A test of the whole import changes its fixture while the server already runs

Priority: P3. Area: tests and actions.
Found on 2026-12-29 by the race detector. State: open.
The test sets the folders of its runner after the part that reads them has started.
The race detector reports this now and then.
Only the test is wrong.
What must hold: the fixture is complete before anything reads it.
Where: `src/server/internal/app/import_whole_test.go`.

## 2847. The automatic merge of an import rings as if it waited for a person

Priority: P3. Area: import.
Found on 2026-12-29 by a review of the whole import. State: open.
Studio merges an import by itself when the person chose that.
The bell still reports that the merge waits for the person.
What must hold: the bell rings only when a person has something to do.
Where: `src/server/internal/notify/notifier.go`.

## 2848. A team can stay unfinished after its last builder stops

Priority: P3. Area: teams and board.
Found on 2026-12-29 by a review of the pause. State: open.
The lead can stop while a builder still works, and the builder stops later.
Nothing checks the team again, so it never reads "Finished".
What must hold: a team is checked again when a member stops and when its last sprint or task closes.
Where: `src/server/internal/agents/reports.go` and `src/server/internal/board/teams.go`.

## 2849. A message that a pause stops before it is sent can be lost

Priority: P3. Area: agents.
Found on 2026-12-29 by a review. State: open.
Studio marks its own message as sent, and the pause refuses it in the same moment.
The agent resumes later and never receives the message.
A prompt that expires during a long absence of the runner can also leave the agent marked as working.
What must hold: a refused or expired message goes out again after the resume, as a message of a person already does.
Where: `src/server/internal/agents/settlement.go` and `src/server/internal/agents/pause.go`.

## 2850. The order of the starts after a pause ignores the waiting agents and the place of the reviewer

Priority: P3. Area: agents.
Found on 2026-12-29 by a review. State: open.
A queued new start can take a free place before a paused agent gets its place back.
A resumed builder can take the place that an import keeps for its reviewer.
An idle team of an import keeps its place while the import waits for a person.
A lead that assigns a task to an agent waiting for its resume can wait up to ten minutes for the answer.
What must hold: paused agents come first, leads before builders, and the place of the reviewer stays free.
Where: `src/server/internal/agents/resume.go` and `src/server/internal/agents/stall_watch.go`.

## 2851. An import that a person ended can rest when its lead does not finish it

Priority: P3. Area: import.
Found on 2026-12-29 by the builder of the stall notice. State: open.
A person ends an import, and Studio asks the lead to finish it.
A lead that ends its turn without doing so leaves the import open, and no notice says so.
A second end by the person settles it.
What must hold: the import closes by itself after the first end.
Where: `src/server/internal/board/import.go` and `src/server/internal/agents/recovery.go`.

## 2852. A refused or automatic delivery can ring the bell more than once

Priority: P3. Area: website.
Found on 2026-12-29 by a review. State: open.
A refused publication gives a failure and a stall, and the same delivery also stands under the decisions.
A result that a person opens again without a change gives no new bell for its approval.
What must hold: one event gives one entry in the bell, and each new decision rings once.
Where: `src/server/internal/projects/merge_delivery.go`, `src/server/internal/notify/notifier.go` and `src/server/internal/board/end_result.go`.

## 2853. A short failure of Git can remove an import result that waits to be shown

Priority: P3. Area: import.
Found on 2026-12-29 by a review. State: open.
The runner reads the recorded files of the result.
A short failure of Git at that moment counts as a setup that is not valid, and the waiting result is removed.
What must hold: only a setup that is really not valid removes the result.
Where: `src/runner/internal/checkout/import_memory.go`.

## 2854. A reviewer in the folder of the lead must name a commit for work that it did not do

Priority: P3. Area: agents.
Found on 2026-12-29 by a review. State: open.
A reviewer that works in the folder of its lead has no recorded start.
The changes of the lead therefore look like changes of the reviewer.
The check is also skipped without a word when the saved start of an agent cannot be read.
What must hold: every agent has a recorded start, and only its own changes count.
Where: `src/runner/internal/agents/keeper_client.go`.

## 2855. The setup reader accepts a saved page whose program is missing

Priority: P2. Area: import.
Found on 2026-12-29 by the [first import audit](research/2026-12-29-studio-import.md). State: open.
In a disposable copy of the original import, the only change was to remove the script that starts the shared application page.
The runner still reported a valid setup with 86 screens and no outstanding parts.
The saved list of files includes the page, but it has no entry for the program that the page loads.
What must hold: a missing or changed local dependency makes the affected preview stale before Studio offers it as current.
Unrelated previews keep their evidence.
The setup reader is common to all four deployment modes.
Where: `mockPaths` in `src/server/internal/mockups/tools.go`, `CheckImport` in `src/server/internal/mockups/import.go` and `verifyMemory` in `src/runner/internal/checkout/import_memory.go`.

## 2856. The guide leaves 22 component states out of the account of visual differences

Priority: P2. Area: import.
Found on 2026-12-29 by the [first import audit](research/2026-12-29-studio-import.md). State: open.
The guide lists 104 states with accepted differences.
The final record links 126 active states to differences that were classified as false positives.
The four lists cover the 102 screen states and two states of the Cited component.
The other 22 component states include 11 states of Dialog and six of FolderPickerDialog.
This difference in the totals does not establish that the drawings are wrong.
What must hold: the handover reconciles every active state with a visual exception and distinguishes the kinds of exception.
The same report is needed in all four deployment modes.
Where: `.lgtm/repository.md`, the four lists in `src/frontend/mockups/captures/` and the current regions and verdicts in `src/server/internal/mockups/ui_check.go`.

## 2857. A lead without a model assignment cannot open a review in a workflow without a team lead

Priority: P3. Area: workflows.
Found on 2026-12-30 by reading the review gate for the workflow `studio-change`. State: open.
The owner can start a project on the default of a harness, or on a model that the Models settings do not know. The lead then has no model assignment.
Studio refuses a review round of such a lead and tells it to start a team lead.
A workflow of the owner without a place for a team lead has no such way out, so its sprint cannot leave the phase that needs the review.
The workflow `studio-change` has such a place since 2026-12-30.
What must hold: Studio refuses such a start for a workflow that needs the review, or names the missing place when the workflow is checked.
Where: `roundAuthorID` in `src/server/internal/reviews/reviews.go`.

## 2858. A sprint without a build task passes the gate for finished tasks

Priority: P2. Area: workflows.
Found on 2026-12-30 by a review of the workflow `studio-change`. State: open.
The gate `tasks_done` counts only open tasks, so a sprint without any task meets it.
Such a sprint can then pass a verification and be released without a build, a test run or a review of code.
The shipped build loop uses the same gate, and a sprint whose outcome already exists may pass there on purpose.
What must hold: a workflow can demand at least one finished build task before a move.
Where: `Evaluate` in `src/server/internal/workflow/gates.go`.

## 2859. The ordinary reviewer can take the place of the verifier

Priority: P2. Area: workflows.
Found on 2026-12-30 by a review of the workflow `studio-change`. State: open.
Studio accepts the verdict of a product review from every independent agent with the role reviewer.
It does not compare the place of that agent with a place that the workflow names for the phase.
A lead that starts the place `reviewer` in Verify therefore gets a passed verification without a candidate.
What must hold: a workflow can name the place that gives the verdict in a phase, and Studio accepts no other.
Where: `src/server/internal/reviews/reviews.go` and `.lgtm/workflows/studio-change.json`.

## 2860. A release accepts a later commit than the verified one

Priority: P2. Area: workflows.
Found on 2026-12-30 by a review of the workflow `studio-change`. State: open.
A product review is bound to the tasks and the statements of the sprint, and not to the head of the lead's branch.
A commit on that branch after the verification leaves the checks verified, and the owner can release the sprint.
What must hold: a new head of the branch makes the verification stale, or the release names both commits.
Where: `ProductCandidate` in `src/server/internal/board/product_review.go`.

## 2861. A played candidate accepts every test action of the stand-in

Priority: P3. Area: testing.
Found on 2026-12-30 by a review of `scripts/candidate`. State: open.
With `--follow`, the caller can write every action of the stand-in, also those that test the sandbox.
The stand-in of a candidate runs outside the agent sandbox, so such an action reaches the machine of the caller.
Only a process of the same user can write these files.
What must hold: a played candidate accepts only the actions that a check of Studio needs.
Where: `follow` in `src/server/integration/link/testdata/stand-in/main.go`.

## 2862. A project setting removes the verification from a workflow that depends on it

Priority: P3. Area: workflows.
Found on 2026-12-30 by a review of the workflow `studio-change`. State: open.
The owner can switch off the review by agents in the settings of a project before the lead plans a sprint.
The sprint then keeps that value, and finished work leaves Verify without a product review.
What must hold: the project shows that its workflow loses its verification with this setting.
Where: `withProjectValues` and `needsReview` in `src/server/internal/board/sprints.go`.

## 2863. A verification passes with evidence that names no build and no measurement

Priority: P3. Area: workflows.
Found on 2026-12-30 by a review of the workflow `studio-change`. State: open.
Studio checks that a passed product review has one line of evidence for each check.
It does not check that a line names the build of the candidate, the window size or a measured value, as the prompt of the verifier asks.
What must hold: the evidence of a verification that needs a candidate names the build that was checked.
Where: `CheckProductPass` in `src/server/internal/board/product_review.go`.

## 2864. A post does not wake a lead without a model assignment

Priority: P2. Area: agents.
Found on 2026-12-30 by the test of the workflow `studio-change`. State: open.
The owner can start a project on the default of a harness, or on a model that the Models settings do not know. The lead then has no model assignment.
Studio saves a post to such a lead and refuses to wake it, also when the post requires an action. The author gets no error, and the answer only leaves the lead out of the agents that it woke.
A handoff of a team lead therefore waits until the owner writes to the project lead.
What must hold: a post that requires an action wakes such a lead, or the author gets a refusal.
Where: `wakeBinding` in `src/server/internal/board/posts.go` and `SaveWake` in `src/server/internal/modelpolicy/messages.go`.

## 2880. The brief of an import reviewer does not say how to name a preview or a picture

Priority: P3. Area: import.
Found on 2026-12-30 while the evidence of review checks was built. State: open.
A reviewer of a task or a product review reads how to name a test run, a preview or a picture.
The brief of an import review names this form only for the check of a test suite.
It has no room for the whole text next to a large inventory and a long submission.
Studio still reads such a statement in an import, and it marks the previews that it saw by itself.
What must hold: a check of an import that a test run or a picture backs does not appear as a reading.
Where: `PrepareImportReview` in `src/server/internal/board/import_review.go` and `MethodGuide` in `src/server/internal/acceptance/claim.go`.

## 2881. A test run that executed no test can back a check as passed

Priority: P2. Area: testing.
Found on 2026-12-30 by a review of the evidence of review checks. State: open.
A run counts a suite that the change does not affect as passed.
A run in which no suite executed a test therefore has the result passed.
The Acceptance view then shows that result as the evidence of a check.
What must hold: a check shows a passed test run only when that run executed at least one test for it.
Where: `readEvidenceRun` in `src/server/internal/board/review_evidence.go` and `src/server/internal/testruns/runs.go`.

## 2882. An unknown test run in an import review costs a repair round

Priority: P2. Area: import.
Found on 2026-12-30 by a review of the evidence of review checks. State: open.
The check of a test suite in an import needs a known run.
When the reviewer leaves out the run or mistypes it, Studio records a blocker against the work of the team.
The work is not at fault, but the team gets a repair round.
What must hold: a slip of the reviewer gives a corrected verdict on the same submission and no repair round.
Where: `validateImportRecords` in `src/server/internal/board/import_evidence.go` and `ApplyImportReview` in `src/server/internal/board/import_review.go`.

## 2883. The model in the evidence of a check can be the chosen name instead of the reported one

Priority: P3. Area: agents.
Found on 2026-12-30 by a review of the evidence of review checks. State: open.
A harness can report a model under another accepted name than the chosen one.
Studio then keeps the chosen name on the agent, and the reported name stands only in the record of the model selection.
The evidence of a check copies the name from the agent.
What must hold: the evidence of a check names the model that the harness reported.
Where: `recordEvidence` in `src/server/internal/board/review_evidence.go`, `src/server/internal/agents/reports.go` and `src/server/internal/agents/model_lead.go`.

## 2884. Changing words in two refusals of an import review avoid the limit on repeated handoffs

Priority: P3. Area: import.
Found on 2026-12-30 by reading while the evidence of review checks was corrected. State: open.
Studio stops handing the same refusal to the import lead after three times.
It recognizes the same refusal by its text.
The refusal of a check that is not assigned and the refusal of a missing capability contain words of the reviewer, so other words count as another refusal.
What must hold: a refusal counts by the check and the kind of failure, as a refusal of evidence does.
Where: `ApplyImportReview` in `src/server/internal/board/import_review.go`.

## 2890. Two previews can need the same port

Priority: P2. Area: previews.
Found on 2026-12-30 by a review. State: open.
A project can inherit the port of a running repository preview.
Two projects on the same machine can also request that port.
The second preview cannot start while the first holds it.
Each preview needs a free port without disturbing the other product.

## 2891. A Yarn preview can depend on its own configuration

Priority: P3. Area: previews.
Found on 2026-12-30 by a review. State: open.
A project can configure Yarn in its checkout or use Plug’n’Play without a node_modules folder.
The runner can refuse the configuration or mistake installed packages for a missing installation.
The runner needs to recognize these installations and respect the project configuration.

## 2892. A sample site can need packages in a fresh worktree

Priority: P3. Area: previews.
Found on 2026-12-30 by a review. State: open.
The recorded sample site starts directly from its command.
If the site needs packages, it can fail in a fresh worktree.
The import needs to record any preparation the sample site requires.

## 2893. Repository Settings lacks a link to saved previews

Priority: P3. Area: previews.
Found on 2026-12-30 by a review. State: open.
Add preview opens the Previews page in repository Settings while the list is empty.
After a preview is saved, that button disappears.
Repository Settings has no link back to the page for editing the saved preview.

## 2894. A preview that installs packages skips the predev script

Priority: P3. Area: previews.
Found on 2026-12-30 by a review. State: open.
The runner disables package scripts during installation.
The setting also reaches the product command on that start.
A product that needs its `predev` script can fail on the first start and work on the next one.

## 2895. A crash of the runner during an installation leaves a preview without its packages

Priority: P2. Area: previews.
Found on 2026-12-30 by a review. State: open.
Studio creates the package folders before it installs into them, and removes them when the installation fails.
A killed runner or a power loss leaves them behind, partly filled or empty.
Studio then treats them as an installation of the owner, so every later start skips the installation.
What must hold: after a crash, the next start removes only the folders that Studio created and installs again.
Where: `foundPackages` in `src/runner/internal/previews/find.go` and `finish` in `src/runner/internal/previews/install.go`.

## 2896. A failed installation can remove packages that a person installs at the same time

Priority: P3. Area: previews.
Found on 2026-12-30 by a review. State: open.
A person can install packages by hand in the folder that Studio created for its own installation.
When Studio's installation then fails, Studio removes that folder with everything in it.
What must hold: Studio removes only what its own installation wrote.
Where: `finish` in `src/runner/internal/previews/install.go`.

## 2897. The Previews page has no Stop while a preview starts

Priority: P2. Area: previews.
Found on 2026-12-30 by a review. State: open.
An installation of packages can take ten minutes, and the page only shows that the preview starts.
The owner can end it only by removing the preview in Settings.
What must hold: a preview that starts can be stopped on the page.
Where: `PreviewView` in `src/client/ui/src/screens/browser.tsx`.

## 2898. A preview does not say that installed packages are out of date

Priority: P3. Area: previews.
Found on 2026-12-30 by a review. State: open.
Studio never changes packages that are already installed.
After new dependencies arrive, a preview can therefore fail with a missing module.
An unreadable folder in the workspace also makes Studio skip the installation without a message.
What must hold: the failure names the missing installation as its cause.
Where: `src/runner/internal/previews/run.go` and `src/runner/internal/previews/install.go`.

## 2899. One package that cannot be fetched stops the previews of the whole workspace

Priority: P3. Area: previews.
Found on 2026-12-30 by a review. State: open.
Studio installs the whole workspace of a lockfile once, so that every product of it can start.
A part of the workspace that needs a private registry without credentials makes that installation fail.
The other products then do not start, although their own packages are public.
What must hold: a product starts when its own packages can be installed.
Where: `nodeInstall` in `src/runner/internal/previews/prepare.go`.

## 2900. A closing report can replace a waiting compaction

Priority: P3. Area: agents.
Found on 2026-12-30 by a review. State: open.
A released agent stores one pending action while it waits for its session to resume.
A later request for a closing report can replace a compaction that the owner already requested.
Studio should keep both requests and run them in order.
See `src/server/internal/agents/idle_release.go`.

## 2901. Releasing a Codex agent can stop its background programs

Priority: P3. Area: agents.
Found on 2026-12-30 by a review. State: open.
A Codex agent can leave a program running after its turn ends.
The runner stops the whole process group when the agent gives its process back.
Studio should preserve a background program that the project still needs.
See `src/runner/internal/agents/guard.go`.

## 2902. Releasing an agent ends its browser connection to a development site

Priority: P3. Area: browser.
Found on 2026-12-30 by a review. State: open.
The browser forwards requests to a development site through one start of the agent.
The connection ends when the agent gives its process back.
The next start of the same session has a different identifier.
Studio should keep the site available to the same authorized browser across a release.
See `src/server/internal/api/browser_forward.go`.

## 2904. A browser or a separate preview tab still needs a reachable display port

Priority: P3. Area: previews.
Found on 2026-12-30 while checking remote previews. State: open.
When a proxy forwards only the secure website address, the desktop can show the running product inside the Previews page.
A standalone browser and a separate tab still use the server's display port.
A person on another computer may therefore see the product inside Studio and lose it after choosing “Open in a new tab”.
Both viewers need a way to reach the product at its own origin without exposing the Studio session.
See `src/client/ui/src/server/preview-tabs.ts` and `src/client/ui/src/screens/browser.tsx`.

## 2910. The manual runner command omits the drawing engine

Priority: P2. Area: runner installation.
Found on 2026-12-30 while checking the runner builds. State: open.
When the server has no installer checksum, the Add runner screen shows a plain Go build.
That build has no embedded OpenPencil helper, so the server editor still handles drawing calls.
The manual command should use the same build as the checkout installer on supported platforms.
See `src/client/ui/src/screens/add-runner.tsx` and `deploy/build-runner.sh`.

## 2911. The server editor accepts program statements in drawing markup

Priority: P1. Area: design tools.
Found on 2026-12-30 while comparing the pinned editor and runner builds. State: open.
The server adapter passes drawing markup to the upstream command line.
The pinned renderer compiles a component body, which can include JavaScript statements.
The runner build reads drawing elements and literal values without compiling the input.
The server editor should enforce the same restriction on agent calls, including when the runner has no drawing engine.
See `deploy/openpencil-tools/adapter.mjs` and the pinned `packages/design-jsx/src/render/index.ts`.

## 2917. The attachment test observed a later message finishing first

Priority: P2. Area: runner tests.
Found on 2026-12-30. State: open.
In a parallel run, `TestFetchBeforeHandOver` received the completion of the second message before the completion of the first message.
The first message was waiting for an attachment.
The test failed before it checked the order in which the agent received the messages.
See `src/runner/internal/link/attachments_test.go`.

## 2918. The imported drawing takes 24 seconds to appear with software rendering

Priority: P2. Area: visual editor.
Found on 2026-12-30. State: open.
Chromium on Linux took 24.24 seconds to show the first page of `design/import-interface.fig` without a live room.
The editor entered the render preparation phase at 11.01 seconds.
It spent about 13 seconds in that phase with SwiftShader.
The first page should appear within eight seconds of opening Design.
The packaged Mac application has not been measured in this test.
See `src/server/integration/link/testdata/live-editor.mjs` for the corresponding measurement with a live room.

## 2922. The runner list can miss its first snapshot after a local restart

Priority: P3. Area: server tests.
Found on 2026-12-30 during the server package tests. State: open.
The test approved the local runner and restarted the server.
The watch for runners then reported that the change feed was unavailable.
The original session should receive the list of durable runners before the machine reconnects.
See `TestLocalHostEnrollmentSurvivesRestart` in `src/server/internal/app/local_enrollment_test.go`.

## 2925. One test holds the complete Go run for many minutes

Priority: P2. Area: server tests.
Found on 2026-12-30 in a complete run with the race detector. State: open.
`TestStallNotice` took 35 minutes while other tests ran and three minutes alone without the race detector.
All other tests had ended after about 20 minutes.
Its cases for each database are subtests of one test, so the pool cannot spread them over processes.
Splitting it into several tests would let the pool run them side by side.
See `src/server/internal/requests/stall_notice_test.go`.

## 2926. The Studio triggers box does not say what a trigger is

Priority: P2. Area: website, import and Actions page.
Found on 2026-12-30. State: open.
The box shows a branch, a short commit and the button "Add trigger".
The branch and the commit are where Studio reads the workflow files, but they look like a trigger that already exists.
Nothing in the box names what starts, or when.
A new wording or layout is shown to the owner as a picture before it is built.
See `src/client/ui/src/screens/studio-triggers.tsx`.

## 2927. A changed shared script still requires browser checks for every state that loaded it

Priority: P2. Area: import speed.
Found on 2026-12-30 during the incremental import tests. State: open.
A single translation can be compiled into a script that many states load.
The drawing can reuse unchanged pixels or redraw a short title.
On 2026-12-30 the preview builder separated plain translations from the program.
A complete browser trace lets the server reuse a check if only unused plain messages changed.
A script with embedded text still requires another check for every state that loaded it.
A change to executable code can alter routing, accessible labels or clicks.
See the [measurements](../.plans/plans/import-script-reuse/evidence/results.md).

## 2928. A commit outside Studio to almost any file marks the whole interface for a refresh

Priority: P2. Area: import speed.
Found on 2026-12-30 in the review of the incremental import. State: open.
After an import, a commit that changes only a document, a workflow file or a file of a backend that is not Go gives the runner no module to analyse.
The comparison then treats the file as a possible shared input, and every interface part needs a refresh.
Nothing is released until the owner resumes the import.
Resuming then captures and reviews all screens again.
A future comparison should leave out files that no screen can load.
See `interfaceInput` in `src/server/internal/architecture/import_components.go`.

## 2929. An open drawing reloads after every write of an import

Priority: P2. Area: design editor.
Found on 2026-12-30 in the review of the live drawing. State: open.
An import writes the design file and does not draw through the shared drawing.
Each write starts a new generation of the drawing, so an open editor closes and opens it again.
No edit is lost, but the drawing is hard to use while an import adds screens.
See `src/runner/internal/designroom/write.go`.

## 2930. A refresh can keep the drawing of a screen that a Studio project changed

Priority: P2. Area: import correctness.
Found on 2026-12-30 by reading the code. State: open. It is not reproduced.
A merge of a Studio project is known history, so the comparison leaves it out and moves the evidence of every screen forward.
A later commit outside Studio in the same part then compares only from that point.
The screen that the project changed can look independent and keep its earlier capture.
See `advanceInterfaceEvidence` in `src/server/internal/architecture/import_refresh.go`.

## 2931. A replay of the saved drawing flags more states than the original review recorded

Priority: P1. Area: import fidelity.
Found on 2026-12-30 in the local replay. State: open.
Before the spacing correction, the comparison reported 3,447 regions across 511 of 1,026 states.
The original review recorded 495 regions across 126 states.
The counts describe different stages of review.
All placements and link checks passed in the replay.
The original and reorganized drawings produced identical images across 39 control states.
These included the four states that triggered every comparison method.
A local replay with OpenPencil 0.17.0-beta.2 reproduced the saved region count on all 1,026 states.
OpenPencil 0.19.0 initially flagged another 330 screen states and 55 component states.
Accounting for the change in outer letter spacing reduced the result to 685 regions on 135 states.
No region now triggers all four methods.
Compare the nine additional states and the changed regions on previously reviewed states before applying historical decisions.
Keep new differences open for review.
See the [control and limitations](../.plans/plans/import-script-reuse/evidence/results.md).

## 2934. An open conversation asks for the browser tab every three seconds after a refusal

Priority: P3. Area: website connection.
Found on 2026-12-31 on a running installation. State: open.
The profile of the lead did not have the browser tab, so the server refused each request.
The website repeated the request more than 1,200 times in 100 minutes.
A refusal for a missing permission should end the attempts until the profile changes.
See `listenForTabs` in `src/client/ui/src/server/browser.ts`.

## 2936. A file that opens in Studio has no preview, and a plugin cannot add one

Priority: P2. Area: Files.
Found on 2026-12-31. State: open.
The Files tab shows a text file only as its source, so a Markdown document appears with its marks instead of its headings, tables and links.
The tab shows images, and it shows only a notice for any other binary file.
What must hold: a file that has a preview can be read as a preview, and its source stays one step away.
What must hold: a plugin can add the preview of a file type, with Markdown as the first one.
Related features for a file type can come from a plugin in the same way.
An add-on cannot do this today, because it only describes a view of Studio data and cannot run a program.
A preview therefore needs a new add-on type beside those in "Future add-on types" of [the feature list](features.md).
Such a plugin runs in the website and never on the server.
The way a person switches between the preview and the source needs a picture before it is built.
The preview works in the same way in all four deployment modes, because the website draws it from the file that the runner sends.
See `openFile` in `src/client/ui/src/screens/files.tsx`.

## 2941. A stop waits until the runner has sent everything that the agent wrote before it

Priority: P3. Area: runner.
Found on 2026-12-31 on a running installation. State: open.
The process of an agent was gone, but the agent was shown as working for a long time after its stop.
The runner handles the end of a process only after every earlier report, and this agent had left thousands of reports.
The cause of that number of reports is corrected in issue 2940, so an ordinary agent leaves few of them.
A stop should give up the remaining output after a short time.
See `readKeeper` in `src/runner/internal/agents/keeper_client.go`.

## 2943. Fifteen Go tests depend on how busy the machine is

Priority: P3. Area: tests.
Found on 2026-12-31. State: open.
These tests errored on a shared machine in the full run and in a rerun with little load, on two versions that differ in unrelated code.
The check of a pull request on GitHub runs only a fast part of the Go tests, so it does not show them.
Some of them count messages, and a start that waits for a free place adds a message.
A test should set its own resource budget instead of reading that of the machine.
The tests are `TestDiscoveryReportOutlivesItsTurn`, `TestInteractiveWholeMode`, `TestLeadAnswersItsWaitingWorker`, `TestPartThreeAFinish`, `TestPartThreeAPosts`, `TestPartThreeBTeamLead`, `TestPartThreeCStuck`, `TestRecovery`, `TestServerLinkRevisionThreeFeedBudget`, `TestSprintNineRestart`, `TestSprintSevenNotices`, `TestSprintSevenTools`, `TestStageOnePermissions`, `TestSurvivalMachineRestart` and `TestWorkflowRevocationReachesEveryAgent`.

## 2948. One errored action of an agent stops the whole runner

Priority: P1. Area: runner.
Found on 2026-12-31 on a running installation. State: open.
The runner stops itself when a command of an agent returns a local error, and the service starts it again.
Every other agent of the machine loses its connection for about half a minute, and every preview ends.
The log named only the store, so the cause of the stop on 2026-12-31 is unknown.
The runner now logs the line `agent_command_fault` with the command and the cause.
Some of these stops protect saved work, so each cause needs its own decision.

On 2027-01-01 the log named a cause for the first time: the runner could not confirm that the processes of a stopped agent had ended.
The release of an agent checked this only once after its supervisor was gone, and on a busy machine the processes can end later.
The runner kept that error and stopped.
The release now waits for the proof, and it signals no process of the agent.
Only that agent waits, and its folder stays held, so no other start can take the folder.
The log names an agent whose processes stay longer than 20 seconds with the line `agent_exit_unproved`.
A stop that arrives between the lost connection to an agent's keeper and the start of the release now waits too.
A process record that cannot be read or written still stops the runner, because it protects saved work.
The other local errors of a command, such as an error of the store, still stop the runner, so this issue stays open.
The behaviour is the same in all four deployment modes.
See `proveLateExit` in `src/runner/internal/agents/runner.go` and `commandError` in `src/runner/internal/link/session.go`.

## 2949. A new builder cannot take over the branch of a stopped builder

Priority: P2. Area: runner and server.
Found on 2026-12-31 during an import. State: open.
A team lead can give a new builder the branch of a builder that stopped.
The folder of the stopped builder still holds the branch, and Git opens a branch in one folder only.
The start ends with "The worktree could not be made.", and the lead does not learn why.
Studio should hand over the folder, or name the builder whose folder holds the branch.
See `preparePinnedWorktree` in `src/runner/internal/agents/worktree.go`.

## 2954. An agent ends with "folder changed" although its folder did not change

Priority: P1. Area: runner.
Found on 2027-01-01 during two imports. State: open.
Two starts and two leads in the middle of their work ended with this reason within seven hours.
Nothing starts such a lead again, so one import stood still for six hours.

The cause for a start is proved and repaired.
The runner refused a folder when any branch of its repository moved while the runner read the folder.
A commit in another worktree of the same repository was enough.
The runner now reads the folder again, up to ten times, as long as it is the same folder with the same Git data.

The log does not say which check ended the two leads, so their cause is open.
Two cases that refuse a healthy folder are proved by tests and repaired.
In the first case, the adapter sent the changed task list of the session before the start report of the turn.
In the second case, Claude Code had begun work of its own, and it added the prompt to that work without a second start report.
The start report of that work now proves the turn when it names the same session and the same folder.

The log now names the check that refused, with the line `turn_folder_refused` for a turn and `start_folder_refused` for a start.
Close this issue when the next such line names a repaired case, or when no agent ends this way during a large import.
A folder that changed is still refused.
The behaviour is the same in all four deployment modes.
See `reservedCheckoutFacts` in `src/runner/internal/folders/reserved.go`, `acpSessionStateUpdate` in `src/runner/internal/agents/acp_session_update.go` and `joinOwnWork` in `src/runner/internal/agents/acp_wire.go`.

## 2962. Each screen list takes its turn on the drawing alone

Priority: P3. Area: server.
Found on 2027-01-01 during two imports. State: open.
This entry holds the part of issue 2961 that is not solved.
The five turns of lists that were observed handled between one and five pages, although the limits are 32 captures and 64 checks.
The time limit for the browser cuts a turn after a multiple of four pages, and four of these turns had another number.
Most of these turns were therefore short because of the list itself, or because a page in it had to wait for a component.
A turn should take the ready pages of several lists of the same drawing together.
This needs one turn with several owners, receipts and notices, so it is more than a change of a limit.
A turn costs less since the drawing stays open, so this matters less than before.
A turn that saves still opens the saved file again, and lists that share a turn would share that cost.
The behaviour is the same in all four deployment modes.
See `planGroup` in `src/server/internal/mockups/ui_group.go`.

## 2963. An imported screen can redraw a known component and still pass its placement check

Priority: P2. Area: repository imports.
Found on 2027-01-01 while checking copies of two drawings. State: fixed on the import refactor branch.
The Studio drawing contained 42 definitions named “Btn” and 32 named “Icon btn”.
Neither family had any linked instances.
Neither drawing had an instance inside a component definition.
The previous server rejected a component capture that declares child instances.
In a controlled browser capture, marking both a sidebar and its button produced only a sidebar instance.
An inline vector icon can also be drawn before the capture checks whether it belongs to a component.
The previous placement check expected an instance only where the capture supplied one.

The runner should identify known components independently of the agent's placement list.
It should verify their links in the saved file, including nested instances and local style changes.
A visually identical detached copy must fail that check.
Similar appearance alone cannot establish that two controls share a definition.
The requirement applies in all four deployment modes.
See `ResolveCapture` in `src/runner/internal/repositoryimport/binding.go`, `walkOne` and `apart` in `tools/ui-capture/lib/capture.js`, and `placementProblem` in `deploy/openpencil-tools/ui-spec.mjs`.

## 2964. Checking one imported screen can build hundreds of unrelated screens

Priority: P2. Area: repository imports and drawing memory.
Found on 2027-01-01 on private copies. State: fixed on the import refactor branch.
One Studio screen shared a canvas with 331 other screen frames.
A cold load built 147,094 graph nodes and peaked at 3,516 mebibytes in a disposable process.
A read-only experiment built 601 nodes and peaked at 377 mebibytes for the same screen.
A shared component edit can also force multiple user canvases into memory during export.
The runner should select the required records and bound memory across its drawing processes.
A retry must preserve the file without loading the whole drawing.
This applies in all four deployment modes.
See `editDrawing` in `deploy/openpencil-tools/ui-write.mjs` and the [memory investigation](../.plans/plans/runner-import-composition/memory.md).

## 2965. A drawing proof can miss stale geometry inside a nested instance

Priority: P2. Area: repository imports and drawing verification.
Found on 2027-01-01 in a synthetic incomplete save. State: fixed on the import refactor branch.
An icon in a button appeared on three screens.
A deliberately incomplete edit changed the width of the icon from 20 to 15 on only the first screen.
The other two screens retained the previous width.
All three snapshots and proofs matched a fully updated reference.
Verify the effective values in each affected instance after reopening the saved candidate.
This matters in all four deployment modes.
See `layerHash` and `checkProofs` in `deploy/openpencil-tools/ui-spec.mjs` and the [synthetic experiment](../.plans/plans/runner-import-composition/write-probe.mjs).

## 2966. Capture replay still calls the retired drawing entry point

Priority: P2. Area: import verification.
Found on 2027-01-01 during a managed preview replay. State: fixed on the import refactor branch.
The open drawing change removed `runUIImport`.
The replay helper still imported it and failed before it rendered a frame.
The helper now uses the drawing pool and loads the same reader modules as the editor.
The frame regression and the nested placement replay passed in an isolated container.
This test path is shared by all deployment modes.

## 2967. The editor image check misreads a rejected drawing

Priority: P1. Area: import verification.
Found on 2027-01-01 during the release build.
The editor refused a drawing whose image name did not match its contents.
The test expected an error inside a successful reply, so the build stopped before it checked the remaining drawings.
The test now expects the specific rejection and checks that the drawing stays unchanged.
The same editor check runs for all deployment modes.

## 2968. A review can interrupt the runner or keep a repaired import waiting

On 2027-01-01, the review of pull request 265 reproduced these failures.
An automatic delivery could roll back the last reviewer answer when a project paused or a message exceeded the size limit.
An edit to application code could leave earlier approvals in place.
An open finding could survive a repair to a different file.
A guide repair could leave a stale object in the committed setup.
The runner now checks the source changes, reopens findings and verifies the replacement setup.
Studio retains the reviewer answers when an automatic move fails.
A fresh review of an unchanged commit requires an explicit delivery request.

## 2969. A placed component can lose a layer or a local colour

On 2027-01-01, the review of pull request 265 identified a plain button whose master lost a wrapper during capture.
The browser now uses the same layer plan for the master and each placement.
It records the local text, border and vector colours.
The editor checks saved placements against the definition and their overrides.
A loose instance on a canvas participates in a component edit without expanding every unrelated instance for layout.

## 2970. An abandoned import can block the next import or a release

On 2027-01-01, a removed import left a pending save behind.
A new inventory could also inherit a layer identifier or task from an earlier project.
The startup check now counts saves that belong to surviving import projects.
A confirmed missing setup on a clean original branch permits a fresh import.
Unfinished imports still block the release change.
These checks apply in every deployment mode.

## 2971. A saved test command loses the approved import selection

On 2027-01-01, the command round trip test exposed two missing fields.
The server rebuilt the listing and execution commands without the chosen test suites and the approved definition digest.
Both commands now carry the original selection to the runner.
The command contract is the same in all deployment modes.

## 2972. An unchanged submission can lose a review finding

On 2027-01-01, the owner decided that a finding stays open when the lead submits the same work again.
The runner retains the finding even when another reviewer sends an incomplete answer.
A repair requires independent inspection of the affected areas and the combined result.
The runner binds file evidence to the saved Git objects.
A change to a shared asset can reopen several areas at once.
The reviewer must check the affected outputs against the saved files.
The runner accepts a final structured answer after narration.
A finding takes precedence over an approval in that answer.

The desktop shows the answers, findings and proposed changes for each assignment.
An interrupted delivery keeps the answers and notifies the lead.
The server and runner use link revision 12 together in every deployment mode.

## 2973. Component matching can miss a source or force an unrelated button into a component

On 2027-01-01, the second import review reproduced a false match between two buttons that shared only their shape.
The runner now flags that similarity for review and lets the capture continue.
A proven component still requires an instance.
A distinct variant can share its base style with other variants.
The browser records source evidence on elements such as list items and headings.
The runner identifies the checkout boundary so different worktrees can agree on a source.
These rules apply in every deployment mode.

## 2974. A missing link or an interrupted editor can invalidate unrelated drawing work

On 2027-01-01, an unset destination prevented the editor from indexing an entire drawing.
The reader now isolates missing references and checks the dependencies of the requested operation.
The writer preserves unrelated records and checks enclosing layouts when a nested component changes.
A concurrent save or a lost editor process supplies no evidence that a checked screen changed.
A lead restart can delay a render.
The server accepts a new result only under a current grant.
These rules apply in every deployment mode.

## 2975. A lost reviewer reply can reopen rejected work

On 2027-01-01, a filename in a finding or a closing sentence could erase a rejection.
A replacement reviewer could then approve the same files.
An outage could also block a sound submission indefinitely.
The runner keeps the findings from authenticated replies, including interrupted rounds.
An inaccessible input requires an explicit retry.
A note about a known baseline failure remains visible without blocking the import.
Only the owner can replace a reviewer the owner stopped.
These rules apply in every deployment mode.

## 2976. A checked component can disappear from an imported screen

On 2027-01-01, a React 19 preview yielded no component identifiers for two buttons and a card.
A checked definition without an identifier could leave an identical button unlinked.
The runner now uses source evidence and compound selectors when available.
An unresolved match for a definition without an identifier requires a mapping or a recorded explanation.
The independent reviewer can inspect those explanations.
A nested icon can change while its button remains linked.
These rules apply in every deployment mode.

## 2977. A failed drawing job can repeat the same oversized group

On 2027-01-01, Studio treated the loss of an editor process as a wait for capacity.
The runner now distinguishes a busy drawing from a lost worker.
Studio can split a failed group and discard a proof that still fails after a retry.
The selective reader follows manual component swaps and checks the neighbours of a resized frame.
These rules apply in every deployment mode.

## 2978. A component can lose its identity on another route

On 2027-01-01, Next.js gave a shared button different script locations on two routes.
The runner now resolves the file and the component name before it compares the captures.
It checks the complete set of style and source evidence when it replays a placement.
A wrapper cannot claim the component that rendered its button.
The runner watches linked controls when another definition arrives.
It asks about an uncertain match at the affected path.
The answer can map a container with different content or explain why the control is unrelated.
These rules apply in every deployment mode.

## 2979. A review can lose an answer after an interruption or a repair

On 2027-01-01, optional notes could invalidate a complete approval.
A repair followed by a reversion could also hide the original finding.
The runner reads the optional fields separately from the required checks.
It keeps unanswered checks in the review history.
It ignores the generated parent revision when it compares the work with earlier rejections.
The delivery check still covers the exact saved files.
These rules apply in every deployment mode.

## 2980. An import can lose a verdict when a reviewer sends a message

On 2027-01-01, formatting a chat message could turn a rejection into a new vote.
An interrupted turn could close the replacement turn's assignment.
Reviewers now submit a typed verdict while the assignment is open.
The runner checks the verdict against the saved assignment.
The same reviewer can correct a refused submission.
The server records the decision before the tool reports success.
A repair that restores rejected files and omissions keeps the finding even if the tests ran again.
These rules apply in every deployment mode.

## 2981. A lead can replace reviewers repeatedly or keep repairing an accepted finding

On 2027-01-01, a lead could stop its own independent reviewer.
A lead could also keep starting paid reviews of the same candidate.
The lead can no longer stop an assigned reviewer.
After two retries by the lead, only the owner can retry that candidate.
The owner can accept a finding during a pause.
Studio tells the lead which finding the owner accepted and omits it from later repair reminders.
These rules apply in every deployment mode.

## 2982. An import could miss a control behind a wrapper

On 2027-01-01, the runner could overlook a checked component behind a provider, a slot or a forwarded reference.
The browser now follows the chain of components that share one root element.
It stops at the next host element or a branch with several children.
A name alone can prompt a question.
The runner requires an answer when a control lacks evidence and a checked component uses its tag.
These rules apply in every deployment mode.

## 2983. A container mapping could invalidate an answer about its children

On 2027-01-01, an unrelated component could reopen an answered question about a card.
A mapping could also hide a question about a button inside the card.
The runner now scopes the question to the relevant evidence before applying selectors.
An agent can explain why a container needs its own content while keeping its children linked.
These rules apply in every deployment mode.

## 2984. Button variants can require repeated decisions on every screen

On 2027-01-01, a reviewer reported four to seven manual decisions per screen for buttons styled with Tailwind.
Several variants shared the same source evidence.
Check whether a digest of the class set or a variant attribute can distinguish the checked states without authorizing a placement by style alone.

## 2985. Editing a server component can hide its identity during a preview

On 2027-01-01, a reviewer reported that Turbopack lost the identity of a server component after an edit.
Restarting the preview restored the identity.
Check how the capture refreshes the debug information after an edit.

## 2986. A missing source map can look like a change to the files

On 2027-01-01, a reviewer delayed or withheld the debug channel and source maps.
The import could tell an agent to remove a valid answer.
The runner should distinguish a temporary loss of evidence from a confirmed change and offer a retry.

## 2987. A page can need more source maps than the capture reads

On 2027-01-01, a review found that the browser capture reads maps for at most twelve chunk files per page.
Later chunks can contain the definitions of checked components.
Check how to resolve the remaining definitions within the time and memory limits.

## 2988. A password field and an empty state can lose their component links

On 2027-01-01, a reviewer reported loose layers for a password field and an empty state without an icon on a page styled like Studio.
Check whether the runner can recover each variant from its source evidence and preserve the links through replay.

## 2989. A fresh check could leave an import permanently rejected

On 2027-01-01, a reviewer rejected a stale test run.
A fresh run could never clear that finding without a file change.
The runner now compares evidence for each output, including outputs without files.
It sends the original finding for a new review when that evidence changes.
Returning to the rejected evidence restores the rejection.

## 2990. A valid verdict could depend on the lead running

On 2027-01-01, a working reviewer could lose a verdict while the lead was stopped or starting.
A project pause could also block a submission in flight.
The runner now validates the saved assignment without opening the lead’s checkout.
The server keeps a saved verdict if the reviewer runs out of usage at the end of the turn.
The runner explains which identifiers and finding keys the reviewer may submit.

## 2991. A lead could miss the commit for an owner decision

On 2027-01-01, an override notice could arrive after the lead started a repair.
The notice and the recovery reminder now identify the reviewed commit.
They tell the lead to preserve unrelated work before undoing the repair.
The lead must return to that commit to use the decision.

## 2992. Deep component trees could prevent a page capture

On 2027-01-01, a page with eighteen nested React components failed with a message about its pixel dimensions.
The same page with fourteen components passed.
In every deployment mode, the runner now gives checked source definitions priority within the sixteen available places for each element.
When owner names would exceed the inventory byte limit, the runner drops distant names across the page first.
A test with nine hundred buttons checks that each one keeps the evidence for its source.
A name alone can still raise a question, but it cannot authorize a link.

## 2993. A checked wrapper could claim its child’s source

On 2027-01-01, capturing SaveButton could prevent an import from mapping DeleteButton to the Button it used.
A Button captured inside SaveButton could also require that wrapper on every screen.
In every deployment mode, the runner now uses the component’s own declared definition to identify it.
Several checked definitions can share one element.
An exact composition can resolve the choice when the state is also clear.
Otherwise a selector can choose between the observed definitions.
Replay refuses a selector when the source now contradicts it.

## 2994. The same header could require fresh answers on every screen

On 2027-01-01, a checked header and footer raised five questions on each of three screens.
The catalog now retains the plain controls in a checked component.
An exact instance reuses the prior decision for a control at the same relative path with the same evidence.
Changed controls and new source matches still go through the planner.

## 2995. Checking another button could invalidate an answer about a plain button

On 2027-01-01, a new button definition changed an answer about a native control with no source evidence.
The runner now scopes that answer to the observed control, the set of paths and the capture state.
A new source on the control still invalidates the answer.

## 2996. A server component can expose only its child’s definition

On 2027-01-01, the review of a server-rendered card and button found links to their inner components.
The runner refused a mapping to the outer wrapper.
Investigate how to recover the wrapper’s definition when only the child has a verified source.

## 2997. A card can lose its source after state updates

On 2027-01-01, a reviewer reported that a card needed a new answer after several state updates.
Check whether React’s alternate fiber still points to the same owner after the update.

## 2998. A composed navigation link can lose the button that styles it

On 2027-01-01, a button using the asChild property to render a navigation link was linked only to the navigation component.
Check how to preserve both roles when the button’s checked root has a different element type.

## 2999. A preview started through a symbolic link can lose source evidence

On 2027-01-01, the runner linked both buttons when the preview used the real checkout path.
Starting the same preview through a symbolic link produced a question about both buttons at every tested depth.
Check how to resolve both paths while verifying that each source belongs to the authorized checkout.

## 3000. An unchecked danger button could link to the primary button

On 2027-01-01, the runner linked a danger button to the only checked state of the same component.
In every deployment mode, the runner now asks when it observes styles but a style of the checked state is missing.
An extra local style alone still permits the match to a single checked state.
A capture without style evidence can still use the component definition.

## 3001. Checking StatCard invalidated answers about Card

On 2027-01-01, checking a wrapper changed the evidence for the component inside it.
The runner now scopes an answer to the checked definitions on the observed element.
Shared styles and other context can still raise questions when the element has no matching checked definition.

## 3002. A button and its wrapper can have identical evidence

On 2027-01-01, a Button captured only inside SaveButton had the same evidence as the checked SaveButton.
The runner asks which component to use.
An explicit mapping resolves the question.
Investigate whether the order of the owners can resolve it automatically.

## 3003. An extra style can prompt a question when several button states are checked

On 2027-01-01, a wider primary button linked automatically when only the primary state was checked.
Checking the danger state too caused the runner to ask about the wider button.
Investigate when an extra style can safely be treated as a local override across several checked states.
