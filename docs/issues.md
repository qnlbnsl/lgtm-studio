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
The numbered entries are in number order below the tables.

Each entry uses this shape:

```
<two number signs> <number>. <what is wrong, in one line>

Found: <date>, while <doing what>.
State: open | fixed in <commit or pull request>.

What happens: <the observed behaviour>.
What should happen: <the expected behaviour>.
Why it matters: <the cost, such as wasted turns, lost messages, or a security risk>.
```

## The triage of 2026-11-23

The owner asked for a triage of every issue and a cleanup of this file.
On that day the file held 1439 numbered entries.
A script read each entry's state line: 943 were clearly closed, and 496 were not.
Eight reviewers, each a Claude model, read those 496 entries and checked them against the code in proportion to their weight.
Their verdicts were: 254 open, 45 waiting for the owner, 77 fixed, 65 records that are not faults, 40 duplicates and 15 obsolete.
Every triaged entry carries a line that starts with "Triage (2026-11-23):".
A verdict can be wrong; correct the line when you find that it is.
The 43 entries that a reviewer called fixed without high confidence stay in this file until someone checks them.
This file therefore holds 342 entries, and `issues-closed.md` holds 1097.

The priorities mean this:

- P0: it breaks or silently corrupts daily use, or it breaks a binding rule of `SECURITY.md`.
- P1: a real fault that a user would hit, with a workaround.
- P2: minor, rare or cosmetic.
- P3: kept as a record and unlikely to be scheduled.

"Confidence" is the reviewer's own; "low" and "medium" mean the verdict rests mostly on the entry's text.

## P0: breaks daily use or a binding security rule

| Issue | What is wrong | Area | Confidence |
| --- | --- | --- | --- |
| 857 | An image file, including a text-based SVG, is sent to the page without the registered-secret check. | Security | high |
| 1575 | After one failed save the service silently refused every later save for two days while the website kept answering normally. | Engine | high |

## P1: real faults with a workaround

| Issue | What is wrong | Area | Confidence |
| --- | --- | --- | --- |
| 241 | A real agent's shell got owner access after removing its identity variables, where a refusal was required. | Security | medium |
| 251 | A disconnect right after a command is saved can skip its process work, leaving the record and the real process disagreeing. | Engine | medium |
| 252 | A lead that crashes and is resumed never receives its child's finished-work notice, so delegated work stalls. | Engine | medium |
| 253 | After a restart, one agent that stops reading input can block every other recovered agent from continuing. | Engine | medium |
| 255 | One unreadable stored receipt makes the service refuse every later command until it is restarted. | Engine | high |
| 257 | An agent asked to answer a permission request is not told the choices, so a team lead cannot answer it. | Board and roles | high |
| 265 | If an agent's adapter stops reading a large prompt, a stop command waits forever behind it. | Engine | medium |
| 267 | Cleanup from a cancelled agent start can run late and break a later successful stop or fresh resume of that agent. | Engine | high |
| 519 | Twenty confirmed review findings were still present, including a dropped permission request that leaves an agent waiting; none was rechecked since 2026-11-07. | Engine | medium |
| 939 | The browser tab crashed three times during a real project, probably from the chat screen redrawing too much; never reproduced. | Website | low |
| 1235 | After a failed first turn and a service restart, an agent's retried first message can be sent without its role instructions. | Harnesses and agent running | medium |
| 1461 | After a service restart one reloadable agent stayed interrupted and was neither retried nor restarted, with no failure shown. | Engine | low |
| 1464 | Define question cards show a whole proposal at once and bundle several decisions into one answer, so the owner cannot answer each separately. | Website | medium |
| 1472 | Review and file listing limits are nearly reached by a large repository, and listings past the limit drop entries without saying so. | Git | high |
| 1542 | The owner's first message to an agent is shown with the agent's whole role instructions in front of it. | Engine | medium |
| 1543 | Automatic reminders from the stall watch are stored and shown as ordinary posts, crowding the agents' messages. | Board and roles | medium |
| 1550 | The live Git tab refuses to abort a merge or update from a parent, although the feature list says both are supported. | Website | high |
| 1576 | A service started in the background throws away its log, so errors such as a failed save leave no trace. | Engine | high |

## Waiting for the owner's decision

| Issue | Priority | What is wrong | Area |
| --- | --- | --- | --- |
| 946 | P1 | An agent in a project reads and writes the owner's ordinary Claude Code memory and runs the owner's hooks. | Harnesses and agent running |
| 65 | P2 | Nothing announces that an owner alert has ended, so a client must work it out from the request's status. | Client API and command line |
| 113 | P2 | Questions asked by a crashed agent never close; the owner must decide on a withdrawn event and the blocked-task status. | Engine |
| 134 | P2 | When one agent hits a usage limit, idle agents on the same account still get work and each wastes a turn. | Engine |
| 152 | P2 | A paused agent that cannot reload after a restart can only be stopped and started anew, leaving its queued work stuck. | Engine |
| 194 | P2 | After a service kill, a prompt sent but not yet accepted is delivered to the agent twice; the owner must confirm this is acceptable. | Engine |
| 261 | P2 | Changing an account silently drops fields left out, and an account can be removed while agents still use it. | Engine |
| 326 | P2 | A board post cannot be deleted, so a secret posted by mistake stays in the log and receipts. | Board and roles |
| 347 | P2 | The recorded harness fixtures hold no tool call or permission request, so permission matching cannot be tested on real traffic. | Tests |
| 469 | P2 | The roles live check has never observed a real first stall; the owner must run it with a real account. | Tests |
| 470 | P2 | The repaired roles live observer still needs the owner's real-account rerun to close the proof gap. | Tests |
| 686 | P2 | The Mocks tab is hidden for a project with no mocks, and the owner has not said whether it should always show. | Website |
| 687 | P2 | The owner called Subscriptions and Service settings unfinished but has not yet said what is missing. | Website |
| 692 | P2 | The owner cannot manually open another channel named General or Leads because channel names must be unique per manager. | Board and roles |
| 728 | P2 | Workflow changes leave no event or receipt, and the owner must decide how they appear in the audit history. | Engine |
| 729 | P2 | Two tabs editing the same workflow silently overwrite each other; the last save wins. | Client API and command line |
| 750 | P2 | Any agent in a project can read other teams' builder worktrees through the Git read requests; the owner must rule on it. | Security |
| 752 | P2 | Merging a builder into its team holds the builder's lock, not the team's, so another team command could collide. | Git |
| 794 | P2 | The automatic Gemini installation has never been tried for real; the owner must try it before a release. | Harnesses and agent running |
| 1133 | P2 | The reviewer default settings are saved but nothing uses them; the owner must decide whether to hide the controls. | Board and roles |
| 1150 | P2 | The stop message promises Resume continues from the last turn, but a fresh resume loses memory and may repeat steps. | Website |
| 1151 | P2 | Restart confirmations still say running agents are stopped, although a restart now keeps them for recovery. | Client API and command line |
| 1171 | P2 | The owner must decide whether role instruction files inside a repository may be trusted to instruct agents. | Security |
| 1174 | P2 | Two documents hold private project references and owner quotations that need the owner's decision before publication. | Documents |
| 1264 | P2 | Hiding the first character of a possible secret delays some sentence endings and following tool calls; the owner must decide whether to keep this. | Security |
| 1546 | P2 | Two screens and the sample data tie each account to one machine, although accounts are shared by all machines. | Website |
| 1547 | P2 | The design document and the screens disagree in thirteen places, and each needs a decision on which side is right. | Website |
| 1548 | P2 | Many screens still carry explaining sentences, which the owner ruled out, and removing them from existing screens needs his approval. | Website |
| 1555 | P2 | Git and Files content is very narrow beside the conversation and their lists, and the layout needs the owner's choice. | Website |
| 1569 | P2 | A blind review of the bars above a project found fifteen faults; several were settled, and the rest need the owner's yes. | Website |
| 1572 | P2 | The owner's review of every screen left eleven questions awaiting his answers and eight blind review findings open in the new port. | Website |
| 38 | P3 | A normal Cursor greeting recording is still missing; the owner must record it once the account has usage. | Tests |
| 118 | P3 | When an account pauses, the provider's own error text is dropped, so odd limit messages are hard to diagnose. | Engine |
| 195 | P3 | The acceptance suite does not itself check several specification clauses; the owner decides whether lower-level tests are enough. | Tests |
| 336 | P3 | A board duty the engine keeps refusing is retried after each later batch, adding a refusal event each time. | Board and roles |
| 353 | P3 | Every file under a harness folder counts as settings, so edits in worktrees under such folders all wait for the owner. | Security |
| 670 | P3 | An answered question card shows the accepted answer inside the button row; the owner wants it on its own line. | Website |
| 730 | P3 | Renaming a workflow changes only its display name, not its identifier or filename; the owner must decide if that is wanted. | Client API and command line |
| 731 | P3 | The visual workflow editor shows a block's inner steps but cannot change them; only the API and terminal can. | Website |
| 775 | P3 | Automatic harness installs ignore proxy settings, so they can fail behind a required proxy. | Harnesses and agent running |
| 1161 | P3 | The thread's "requests below" indicator leaves out a held permission card that the owner can answer. | Website |
| 1162 | P3 | A collapsed team's request count includes a held permission that its expanded agent rows do not show. | Website |
| 1549 | P3 | Home lets only one request be open at a time, against the owner's newer rule that each item opens on its own. | Website |
| 1561 | P3 | Of nineteen sprint page faults, three remain: a tall phone header, faint button edges and a request not naming its blocked task. | Website |
| 1566 | P3 | In dark mode the attention colour and the link colour look alike, and changing the approved palette needs the owner. | Website |

## P2: minor, rare or cosmetic

### Engine (25)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 1 | The event log keeps every event forever, so the database grows without limit and startup slows as it rebuilds. | high |
| 46 | If updating the in-memory views fails after a commit, the views silently fall behind the stored log until restart. | medium |
| 47 | Each agent's live thread is copied in full on every event and held in memory forever, so busy agents get slower. | high |
| 59 | One unreadable stored receipt or failed read during a command blocks every later command until the service restarts. | medium |
| 150 | An owner prompt carries no identifier, so after a restart it may be sent again and the agent repeats work. | high |
| 184 | The agent tool server writes no log at all, so a failed tool call leaves no record to debug. | high |
| 231 | The last output an agent wrote before it exited or was stopped can be missing from its thread, with no warning. | medium |
| 246 | Output from tools other than the terminal is stored whole, with no size limit. | high |
| 254 | A stale account return can mark an agent working after a newer sign-out, leaving it stranded when the account is cleared. | low |
| 256 | A failed save followed by a failed undo can escape the rule that the service refuses commands after a storage fault. | low |
| 259 | If saving a permission request fails, the agent stays blocked on a request that nobody can see or answer. | high |
| 268 | A cancelled start can wait without limit on the event writer, and cannot record its end after a real storage failure. | medium |
| 280 | A secret that matches a short internal word can make an agent's terminal output vanish from the thread. | medium |
| 332 | After a restart, an interrupted agent whose session cannot reload stays interrupted until the owner asks for a fresh session. | medium |
| 352 | All agents' runner events pass through one sequential worker, so one slow agent can delay the others. | medium |
| 624 | The engine reports no processor, memory, operating system, version or agent slot limit for its machine. | medium |
| 657 | An agent is told the owner's answer is data from another agent. | high |
| 723 | Workflows can be edited and saved, but a project cannot choose one and none is executed. | medium |
| 737 | The engine cannot generate commit or pull request text because no bounded model task with a chosen account and model exists. | high |
| 790 | The engine hashes the whole installed harness tree while blocking other work, on every status read and agent launch. | high |
| 818 | A stop signal sent just after a restart request can still let the service start again. | medium |
| 852 | Saving a file from the Files tab works only on Linux and is refused on macOS. | high |
| 1076 | The engine records no times for the Verify and Keep running phases or for skipped phases, so the Workflow tab shows blanks. | medium |
| 1083 | The launcher can report "started" and the service can then refuse to finish starting, with its output discarded. | high |
| 1286 | If a login store becomes unreadable, an agent's permission request is refused with no event, and the turn just fails. | medium |

### Client API and command line (16)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 76 | Notices written by the engine name the owner as sender, so a client cannot tell them from the owner's own prompts. | high |
| 212 | A permission option that saves a rule does not say where it saves it, so the saved-permission security check cannot pass. | medium |
| 300 | The reason on an owner-needed alert is free text, so a wording change could silently break client alert handling. | high |
| 673 | The role settings read returns only stored overrides, so the website cannot show the limits actually in effect. | high |
| 791 | A harness installation can run for ten minutes and the owner cannot cancel it. | high |
| 849 | Text files over 512 kilobytes are not shown, though the feature list promises one megabyte. | high |
| 850 | A binary or large file cannot be downloaded because no request returns a file's bytes. | high |
| 878 | A project lead's subscription cannot be changed after it starts; only model and effort can. | high |
| 879 | A project cannot set the permission level for every agent in it. | medium |
| 880 | A project has no write-tests-first setting in the engine. | high |
| 881 | A project has no agent-review setting in the engine. | high |
| 883 | A project cannot set or approve which harness, model and effort each kind of work uses. | high |
| 888 | When a lead's model or effort change is refused, the owner sees only 'command refused' and not the reason. | high |
| 899 | The Files screen detects a changed file by matching the engine's English refusal sentence, which breaks if the wording changes. | high |
| 1172 | There are no client commands to list, read or save individual role instruction files, so they can only be edited on disk. | medium |
| 1537 | A repository cannot be removed from the registry, so it keeps constraining the workspace folder after its last project is deleted. | high |

### Git (7)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 354 | One git clean command at the repository root would delete every worktree, including unmerged work. | medium |
| 738 | The owner cannot manually edit a hosted pull request's title or description from the page. | medium |
| 1016 | The engine cannot safely remove a worktree, so deleting a project leaves all its folders and branches behind. | high |
| 1135 | The engine stores the approval decision the page sends without checking that the current evidence supports it. | medium |
| 1253 | Stopped workers and deleted teams leave their checkouts and branches behind, and there is no safe command to remove them. | high |
| 1254 | A service crash between creating a checkout and registering it leaves an unregistered checkout that is never reconciled. | high |
| 1514 | When creating a worker fails, its worktree is left behind if it contains a submodule link, because Git refuses to remove it. | medium |

### Security (14)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 91 | The settings cannot express the Claude adapter's only way to deny tools, so it is recorded as having none. | high |
| 104 | Codex, Gemini and Cursor have no verified launch rule stopping them from reading the state folder or writing harness settings. | high |
| 240 | A Claude Code agent's token appears in a process command line, readable by any process of the same user. | high |
| 269 | An account whose login folder equals a stored secret value fails to save and can block later account commands. | medium |
| 312 | A secret typed under an ordinary variable name in an account is written to the log and shown to clients. | medium |
| 321 | Events an agent reads through the subscribe command are not marked as data, so they could be taken as instructions. | medium |
| 323 | An agent in a Herdr pane could read the owner's web password from Herdr's environment. | medium |
| 329 | The permission ceiling is checked when an agent starts but not when it is prompted, unlike the design says. | medium |
| 783 | A hostile program running as the same user can swap the installed harness despite the installation check. | high |
| 817 | Restart runs whatever program is in the writable checkout, so an agent as the same user could change it first. | high |
| 834 | A registered secret inside a compressed design file is not caught by the save check. | medium |
| 1021 | A short registered secret such as "one" can alter a board post's fixed reply mode during redaction, so the post is refused. | medium |
| 1195 | An agent with shell access can write role override files that become the next agent's engine instructions. | medium |
| 1540 | Committing a single file no longer refuses a copied secret file that the repository's ignore rules expose, so it can reach agent reviews. | low |

### Board and roles (8)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 331 | The service keeps every board post's text in memory, so memory grows with history. | medium |
| 346 | During a model-capacity outage the board can still mark a wake undeliverable after two returns. | high |
| 363 | An agent given the name 'owner' would share its board read records with the human owner. | high |
| 520 | The owner's ruling on replacement advice for a stalled lead is not built: no mark on the lead and no workers-done notice. | medium |
| 801 | The saved reviewer count and different-vendor rule do nothing, because no engine code picks reviewers. | medium |
| 1152 | A lead that already received a permission request is never told when the owner answers it first. | medium |
| 1173 | The engine does not enforce that a done report names a real tested branch head, or that merges exclude scratch files. | medium |
| 1364 | A task cannot exist without a team, so a lead must create a placeholder team before its first tasks. | high |

### Harnesses and agent running (14)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 193 | Only four built-in harness names can be recognised as signed out or out of usage; any other harness is never paused. | high |
| 237 | Approval prompts from other tool servers are cancelled inside the adapter instead of reaching LGTM Studio's permission flow. | high |
| 272 | In ask mode, Codex can simply refuse to write a file instead of asking the owner for permission. | high |
| 273 | Terminal output can show a silent gap, grow with mixed status reports, and lag until the next update. | medium |
| 274 | Terminal output that contains a launch secret disappears entirely instead of appearing as a redacted line. | low |
| 516 | Grok cannot be run through Cursor's protocol mode without its Fast setting, which the owner forbids. | medium |
| 792 | Automatic harness installation is refused when the home folder is reached through a symbolic link. | high |
| 865 | A second Cursor account cannot be added because no known way isolates Cursor's login credentials. | medium |
| 906 | The owner cannot watch or take over an agent's terminal, because the engine has no way to attach to it. | high |
| 938 | A Cursor account cannot be given its own separate sign-in folder, so only one Cursor sign-in is possible. | high |
| 942 | The project lead's first reply feels slow, the delay has never been measured, and the page shows only dots while waiting. | medium |
| 1141 | A paused agent cannot be given a fresh session, because the engine refuses resume in the paused state. | medium |
| 1239 | A small Claude lead given long role instructions sometimes does not run the exact commands the owner asks for. | medium |
| 1457 | A review left five small faults in custom harness mode defaults, a session-record document sentence, one test assumption and a lost startup warning. | medium |

### Website (16)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 517 | In a long project list the sidebar does not scroll to the selected agent, so the selection can be out of sight. | medium |
| 615 | The Git tab shows one centred empty message instead of keeping its columns when a project has no worktree. | high |
| 842 | Picking a checkout from the global menu can show old file rows because it skips the fresh Git read. | high |
| 890 | The Project settings screen has no control for the project's shell, though the engine supports it. | high |
| 891 | A goal change from another client silently replaces the owner's unsaved goal draft. | medium |
| 937 | The Add account dialog is confusing in five ways, and account rows show raw model identifiers and no usage figures. | high |
| 940 | A new project is still named from the first words of its goal instead of a name the owner chooses. | medium |
| 1034 | The chat shows a link to a local file as raw brackets and a full path instead of its label. | medium |
| 1146 | An agent that belongs to no project has no chat the owner can reach on the website. | medium |
| 1154 | A merge or sprint alert that names an agent opens that agent's chat instead of the merge or sprint. | medium |
| 1375 | The roster's 'Doing now' can show work from an earlier turn or the wrong task, and one journey check is fragile. | high |
| 1544 | In the draft design, open Define questions are counted in the sidebar but not on Home or the bell, so counts disagree. | low |
| 1552 | Removing the Chat tab from the design left no place for the agent details panel or the permission mode menu. | medium |
| 1560 | With the list hidden in Files or Git, there is no way to open another file without showing the list again. | medium |
| 1567 | The approved Questions view has many open points, is not on the live website, and agents are not told to write its sections. | medium |
| 1571 | Porting the screens found fourteen code faults, mostly in live website paths, and the website build cannot yet use the port. | medium |

### Tests (11)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 264 | A test for a process group that survives a kill may time out before the sweep it waits for can finish. | medium |
| 524 | The live check's Codex tool step fails when the model simply does not call the tool, with no second prompt. | medium |
| 727 | The service-settings journey sometimes never sees the saved state after changing the heartbeat in a full run. | low |
| 732 | The Git browser journey sometimes cannot click Approve without evidence in a full run, and passes alone. | medium |
| 863 | The Mocks journey sometimes misses the short-lived Editor changes saved notice in a loaded full run. | medium |
| 875 | The retired older page's code and tests remain, because many journeys still test the engine through it. | high |
| 966 | Several browser journeys fail their fixed five-second waits or the six-minute limit when the computer is busy, and pass alone. | medium |
| 984 | The saved harness recordings contain only greetings, so no test uses real tool call, edit or question traffic. | medium |
| 1066 | Two engine Git concurrency tests miss a five-second startup marker when the computer is heavily loaded, and pass alone. | medium |
| 1397 | Some tests run with the real home folder, so readiness checks can look at real login paths. | high |
| 1445 | The hosted pull request browser journey sometimes runs past its waits, even when run alone, and the cause is unknown. | medium |

### Documents (3)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 1459 | The roadmap and the mock's introduction still describe connected website actions as not connected or as future work. | medium |
| 1545 | The owner decided mocks are drawn after Define, but the build loop design and default workflow still place them inside Define. | medium |
| 1554 | The documented command for serving the mock lets a browser mix old and new scripts, which can leave a gray page. | high |

### Process (2)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 521 | Finished review seats leave full repository copies in the temporary folder, which can exhaust its file limit and break every shell. | medium |
| 1474 | The change that lets the owner choose a project lead was merged without an independent code review or a whole test run. | medium |

## P3: records, unlikely to be scheduled

### Engine (26)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 48 | The event log and the views modules still import each other, which works only while every use stays inside a function. | high |
| 60 | A retried list command with an old-format receipt would return today's data instead of the first reply; no command reaches this today. | medium |
| 114 | It is not stated or tested whether a parent blocked in a wait also gets a separate crash notice. | low |
| 120 | Leftover agent processes cannot be identified or cleaned up on macOS; recovery leaves them alone there. | high |
| 211 | The account reset timer is tested with one account only, and its immediate recheck has no minimum wait. | high |
| 314 | A phone alert that keeps failing adds one event to the log every ten minutes for as long as the outage lasts. | medium |
| 317 | The secret store reports a failed read the same way as a missing secret, hiding the real cause. | high |
| 318 | Internal projection hands pieces placeholder event details, which would mislead any piece that reads more than the event. | high |
| 340 | Nothing stops a future piece from forgetting its redaction table entries, which would redact its identifiers as text. | medium |
| 348 | Events from agents' runners are recorded as the owner's, so an automatic answer would look like the owner's own. | medium |
| 349 | The turn-started event is declared and read by views but nothing ever writes it. | high |
| 350 | A single tool call's input has no size limit, so one call can make an oversized event. | medium |
| 351 | Permission path checks use blocking file calls, so a slow file system stalls every agent. | high |
| 851 | Files and Git work only for worktrees on this computer, until machine pairing is built. | high |
| 1022 | A terminal can finish opening just after its project is deleted, leaving a shell in an unregistered folder. | medium |
| 1023 | The deletion filter matches field names, not ownership, so replay could drop a surviving record that merely mentions a deleted one. | medium |
| 1028 | Builder folder registrations carry no owning project, so project deletion leaves them behind under a shared worktree. | medium |
| 1029 | Deleting one project could remove a workspace marked for a surviving project if it sits below the removed root. | medium |
| 1030 | After a deletion, a kept workspace can still point to a removed parent, so a later update of it could fail. | medium |
| 1208 | Hung credential file reads no longer block later reads logically, but can still occupy all four system worker threads. | medium |
| 1209 | Every redaction does a blocking check of every account's credential file, including accounts never launched. | medium |
| 1271 | With a very large set of secrets, the first match still builds every spelling at once, costing time and memory. | medium |
| 1283 | Text that repeats the opening characters of many secrets makes the redaction scan about forty times slower than before. | medium |
| 1284 | Scanning a megabyte of text against many long secrets is four to five times slower than the original matcher. | medium |
| 1502 | Copying preparation files safely works only on Linux, so other operating systems refuse configured copying. | high |
| 1539 | The preparation message says the base branch was trusted for submodules even when the repository has no submodules. | high |

### Client API and command line (11)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 51 | Harness settings are not held in the live views, so a client can only read them from a list reply. | medium |
| 66 | A request held by the owner still carries a delivery identifier that points at no delivery. | high |
| 164 | An agent following its own event stream may not see its refused commands or messages queued for it. | low |
| 177 | The agent tool server may report a failed exit when its input simply closes after successful calls. | low |
| 315 | Stopped agents accumulate in the client snapshot without a cap, so it could outgrow its size budget. | medium |
| 319 | A very large reply cannot be read over a very slow connection because heartbeats are missed. | medium |
| 359 | The contract states no largest size for an alert event or an alert-list page. | medium |
| 882 | A project cannot choose to remove agent credit lines when merging. | high |
| 884 | A team's need-to-know setting does not exist in the engine. | high |
| 885 | A project cannot set a prefix for its task labels. | high |
| 1099 | The request named board.read is treated as a plain read but also moves the caller's read marker. | medium |

### Git (5)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 355 | A child's new worktree starts from the last commit, so a lead's uncommitted changes are missing. | medium |
| 600 | Common SSH and HTTPS sign-in refusals from a remote are reported as uncertain instead of as sign-in required. | medium |
| 1427 | GitHub cannot pin the reviewed base during a merge, so the base can move between the check and the merge. | medium |
| 1521 | Ignore rules added for copy patterns stay forever in every checkout, and no command removes them. | high |
| 1541 | A repository with thousands of tracked files matching a copy pattern could make agent file listings, reads and searches fail. | high |

### Security (8)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 49 | The folder limit's duties are met, but SECURITY.md does not state the remaining non-Linux mount limit and worktree limit. | medium |
| 70 | Request identifiers accept any text; the engine refuses secret-bearing ones, but no bounded character set is defined. | high |
| 182 | The client checks the socket and then connects by path, so the same user could swap the socket in between. | high |
| 185 | The client reads the owner credential file without checking it is a regular, private file; a hardening note, not a break. | high |
| 243 | For Codex, the live check cannot prove the ancestry refusal because the shell fails earlier on a socket ownership check. | medium |
| 320 | While the web server is down, another local user could take its port and show a fake page. | medium |
| 793 | An npm configuration file or cache inside the agent-writable install folder can affect or break a harness installation. | medium |
| 1212 | A base64 secret written with escaped slashes or partial percent escapes is not recognised and hidden. | medium |

### Board and roles (4)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 327 | Nothing forces every piece to keep its events under the network message size limit. | medium |
| 330 | The agents view forgets an agent's starting permission ceiling once its mode changes. | medium |
| 343 | A standing permission rule answered outside the engine still costs the holder agent a full wake. | medium |
| 1134 | When standing permission rules are built, the hidden website switch for them must be restored in the same change. | high |

### Harnesses and agent running (8)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 16 | The protocol schema generator script ends with a formatter that is not installed, so it fails after writing its files. | high |
| 93 | The rule for whether a version 2 agent can be reloaded is built, but never confirmed against the real adapters. | medium |
| 128 | No real recording yet proves the form in which an adapter reports when a usage limit resets. | medium |
| 366 | An agent in a very long Claude project folder path gets no cache timing from the transcript fallback. | medium |
| 719 | Model discovery sessions may leave session history in the Claude, Codex and Gemini account folders, which is never cleaned. | medium |
| 761 | Cursor cannot be installed from the page; the owner must run its official installer by hand. | high |
| 1196 | A compaction started by the harness itself is not detected, so instructions are not restored after it. | medium |
| 1210 | A broken default Cursor credential file refuses a Cursor account whose own configured folder is healthy. | medium |

### Website (18)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 613 | Sample data files and one engine test still use the invented agent names Rowan and Sage. | high |
| 614 | The design file has fewer colours and variables than the code and still shows an invented agent name. | medium |
| 616 | The Design page loads a full live copy of the mock for every screen frame, which is slow and heavy. | high |
| 631 | Message post action buttons may be hidden when the message panel is narrow. | low |
| 900 | A file beyond the 500-entry folder listing limit can open without its Commit control or change badge. | medium |
| 905 | A service settings field once came back empty after a reload; the likely cause was fixed but the failure was never reproduced. | low |
| 1026 | A chat tool title still shows the shell wrapper when the command is written as several joined quoted pieces. | medium |
| 1033 | The Git screen sends too many refresh requests; four attempts to rework the scheduling failed review and were not merged. | medium |
| 1098 | Five engine reads the website does not yet use are missing from its list of requests that wait for the connection. | high |
| 1106 | After a cancelled file open, the Files view can keep saying Reading although nothing is being read. | medium |
| 1107 | After a failed terminal settings read, the screen keeps saying Reading terminal settings although the read has ended. | medium |
| 1340 | A plan update rewrites a plan row that sits above later tool calls in the chat. | high |
| 1341 | The starting badge can show old recovery counts for one retry after the service stops answering. | high |
| 1551 | Nine small inconsistencies exist in the screens, such as differing warning thresholds, a stale label and missing search results. | medium |
| 1553 | A tooltip on a button in the row of project views is clipped to a thin dark line. | medium |
| 1556 | Four small gaps remain in the design: a missing paste button, limited unpinning, fixed pin order and a crowded session picker. | medium |
| 1558 | The conflict view in Git cannot have its list resized on its own, because two tests rebuild it from source text. | medium |
| 1570 | Space checks found large empty areas under the lead's conversation and an uneven margin on one document. | medium |

### Tests (31)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 26 | Tests may not prove that a secret inside a malformed-frame or encoding failure stays out of the logs. | low |
| 37 | The fixture scrubber hides every environment value of eight or more characters, which can corrupt ordinary words in recordings. | high |
| 197 | The live check could not search harness session files for agent tokens because it never sees the tokens. | medium |
| 198 | The recorder script does not export two of its types, so the live check derives them indirectly. | high |
| 199 | Two separate copies of the 'is the service answering' probe exist and could drift apart. | high |
| 205 | No test proves the live check spares a process whose number was reused by a stranger. | medium |
| 206 | The live check's last-resort error handler, which hides possible secrets, is not exercised by any test. | high |
| 235 | Some engine tests fail when the machine is heavily loaded; two remain unexplained, including a possible real race in the orphan sweep. | medium |
| 247 | A live-check test waits a fixed 20 milliseconds after killing a process and can fail under load. | high |
| 258 | A spawn or log-file error during the live check crashes it without cleanup and can leave processes running. | high |
| 303 | The per-package test command runs nothing and passes, which gives false confidence. | medium |
| 356 | A recorder test once failed at the base commit in one environment and the cause was never found. | low |
| 360 | Starting two services at once timed out once in a merge gate and the cause was never found. | low |
| 593 | Git wrapper tests time out at five seconds when the machine is heavily loaded. | high |
| 611 | A browser test of the mock preview fails now and then in full parallel runs, with the cause unproved. | high |
| 782 | The older admin page's journey sometimes misses the token-cleared label and passes when rerun alone. | low |
| 839 | A browser journey sometimes clicks a permission answer that never reaches the test runner. | low |
| 901 | The Files screen's offline state is tested only by forcing the status, never by a real network interruption. | medium |
| 902 | No test checks that the Files screen releases an image's temporary address when the image changes or the view closes. | medium |
| 970 | In the retired admin page a background refresh can swallow a click on Clear token, making its journey fail about one run in four. | medium |
| 1114 | The test helper that tracks services started by tests misses several ways of launching a program, so those need manual cleanup. | medium |
| 1124 | The live check's reload step occasionally fails with a socket read error, cause unknown. | low |
| 1198 | The sign-in process cleanup test failed once in a full run and passed alone, attributed to load. | low |
| 1240 | Several browser journeys and one sign-in cleanup test fail when the whole suite runs on a busy computer and pass alone. | medium |
| 1241 | The test of two foreground launches racing for one lock failed once in a whole run under load. | medium |
| 1257 | The installer stops a timed-out recipe without waiting for every child process to exit, so one test sometimes sees a live process. | medium |
| 1295 | A service shutdown test sometimes exits with code 13 in a whole run, and four journeys fail under load. | medium |
| 1387 | A test of stopping the runner while a secret prefix is held failed once in a whole run and passed alone. | medium |
| 1415 | The large-output terminal test can take the echoed command for the finish marker and check too early. | high |
| 1416 | A Git overlap test sometimes fails before its held subprocess starts, also on the base commit. | medium |
| 1442 | The file-editor browser journey fails about one time in five, even on the base commit. | medium |

### Documents (7)

| Issue | What is wrong | Confidence |
| --- | --- | --- |
| 2 | The README says pnpm is needed but does not say Node.js 26 lacks it or how to install it. | high |
| 161 | The engine refuses the owner credential when ancestry headers are missing, but the decision record does not state that rule. | medium |
| 324 | The engine design document still describes device pairing and per-device credentials that were dropped. | high |
| 722 | The build-loop diagram still shows a forced exit after round six, though the owner removed that limit. | high |
| 795 | Install recipes cite vendor web pages with no saved copy, so their claims cannot be checked from the repository. | high |
| 1178 | The foundry guide still tells agents to use two commands that only the owner may run. | high |
| 1573 | The feature list holds two entries for the same usage page idea, and they should be merged into one. | high |

## Reported fixed, not verified

A reviewer found signs that these are fixed, without high confidence.

| Issue | What is wrong | Area | Confidence |
| --- | --- | --- | --- |
| 14 | Copied helpers fall back to the whole service environment, but both LGTM Studio callers now pass an explicit base environment. | Security | medium |
| 30 | Three follow-ups from the unit 8a review: the parse error export, absolute harness paths, and the owner reading the first recording. | Engine | medium |
| 45 | Production startup now turns on the database's write-ahead log before the live views first load. | Engine | medium |
| 234 | Registering very many secrets could make the output redactor crash, and it rebuilt its patterns on every call. | Security | medium |
| 515 | A design critique found fifteen misleading or blocking problems in the mock; those fifteen were fixed. | Website | medium |
| 522 | The mock could not start with no projects and offered no harness choice for a new lead. | Website | medium |
| 535 | An idle agent's configuration dispatch entered the delivery writer with no queued work and logged an extra failure line. | Engine | low |
| 540 | The reservation cancellation test could cancel before its fake agent had started the second turn. | Tests | medium |
| 554 | An empty project requests page could return a reply larger than the allowed size. | Client API and command line | medium |
| 566 | Reading review evidence while the owner approved could leave both calls stuck forever. | Git | medium |
| 588 | Building a combined diff rescanned the whole repository once per untracked file, making it very slow. | Git | medium |
| 601 | The engine could not find the editor image by its digest on the test machine. | Engine | medium |
| 627 | The live board guessed a sprint's column from its phase instead of using the engine's status. | Website | medium |
| 760 | The Git journey once failed to find the Use both button after a conflict and refresh. | Tests | medium |
| 769 | Managed harness programs were run without checking they were unchanged; an installation receipt now guards that. | Security | medium |
| 772 | One unreadable login file used to break every harness section of the status. | Harnesses and agent running | medium |
| 813 | The merged full check failed once while the Git journey waited for the Use both button. | Tests | medium |
| 944 | The first project lead skipped the Define step, went straight to sprints, lacked rename and delete tools, and had a persona name. | Board and roles | medium |
| 945 | The lead's chat showed duplicated text, lost lists, raw tool names and repeated file changes. | Website | medium |
| 1156 | The email notification browser fixture failed when run from packages/web because it looked for the mock relative to the working folder. | Tests | medium |
| 1330 | During agent recovery the website and its sign-in form were unavailable. | Engine | medium |
| 1331 | Reloading a browser tab lost unsent chat messages. | Website | medium |
| 1332 | An account that was merely available was shown as signed in without proof. | Engine | medium |
| 1333 | Each plan update appeared as a new chat row. | Website | medium |
| 1335 | Signing out left unsent drafts in the browser. | Website | medium |
| 1336 | Accounts with unknown sign-in status lost controls that used to work. | Website | medium |
| 1337 | Recovery progress counted agents that were not part of the recovery. | Engine | medium |
| 1338 | A very long saved draft could come back cut short after a reload. | Website | medium |
| 1339 | The first page during recovery looked like an empty installation. | Website | medium |
| 1342 | Recovery tests did not cover bad Host or Origin headers, and the feature list was stale. | Tests | medium |
| 1343 | A first fix let an account become available before ordinary reloads finished. | Engine | medium |
| 1344 | Opening a Setup bookmark skipped the loading guard during recovery. | Website | medium |
| 1345 | The too-long-draft notice stayed silent for the next long draft. | Website | medium |
| 1346 | A missing local credential was taken as proof of sign-out and disabled usable accounts. | Engine | medium |
| 1347 | Automatic account checks had no limit and repeated inconclusive reads. | Engine | medium |
| 1348 | Startup could reload a paused agent that already held a live token. | Engine | medium |
| 1349 | An unreadable stored event stopped ordinary agents from reloading at startup. | Engine | medium |
| 1350 | A refused first snapshot left the page loading forever. | Website | medium |
| 1351 | A sample account added without sign-in looked usable in the mock. | Website | medium |
| 1352 | The accounts header read zero signed in out of zero when every account was unknown. | Website | medium |
| 1377 | Older harness settings had no mapping for the automatic permission mode. | Harnesses and agent running | medium |
| 1378 | Changing HOME or XDG_CONFIG_HOME could put a harness login store inside a worktree. | Security | medium |
| 1394 | Folder documentation left out shared Git settings and clean subfolders. | Documents | medium |

## Open entries that live only in a screen that is being rebuilt

The owner is rebuilding the website's screens.
These 51 entries are about a present screen, so the rebuild decides them: 517, 611, 615, 616, 631, 670, 686, 687, 731, 782, 842, 890, 891, 900, 901, 902, 905, 937, 939, 966, 970, 1026, 1033, 1034, 1098, 1106, 1107, 1161, 1162, 1340, 1341, 1375, 1442, 1445, 1544, 1546, 1547, 1548, 1549, 1551, 1552, 1553, 1554, 1555, 1556, 1558, 1560, 1561, 1566, 1569, 1570.

## Behaviour of the retired page worth keeping in the rebuilt website

Issues 571, 573, 594 and 603 were closed as obsolete, because the fault sat in the retired `packages/web` page.
The reviewer judged the behaviour they ask for worth restating as requirements for the rebuilt website.
They are in `issues-closed.md`.

## 2. Node.js 26 ships without pnpm or Corepack

Triage (2026-11-23): open, P3, documents, high confidence. The README says pnpm is needed but does not say Node.js 26 lacks it or how to install it. Basis: README.md line 73 says only "needs Node.js 26 and pnpm"; no installer step or Corepack note.

Found: 2026-11-01, while installing Node.js 26.13.0 with nvm.
State: worked around on the owner's host on 2026-11-01: pnpm 12.16.1 is
installed with pnpm's standalone installer, in `~/.local/share/pnpm/bin`.
The README's setup steps still need to say this.

What happens: Node.js 26 installs only `node`, `npm` and `npx`. Corepack,
which older Node.js versions used to provide pnpm, is no longer bundled, so
`pnpm` is not available under Node.js 26.
What should happen: the build plan installs pnpm for Node.js 26 at the
version named in the root `package.json` before unit 1 runs
`pnpm install`.
Why it matters: every build step and `pnpm check` need pnpm; without it,
unit 1 fails at its first command.

## 118. A classified pause drops the provider's error text

Triage (2026-11-23): waits for the owner's decision, P3, engine. When an account pauses, the provider's own error text is dropped, so odd limit messages are hard to diagnose. Basis: Entry: "no change planned until the owner asks".

Owner ruling (2026-11-25): The recommendation to keep dropping the text is not taken. A provider's own error code is not dropped. The person who uses the software is told the error that the provider gave. Because the server and the client are being rewritten in Go, this ruling is an input to that design.

Found: 2026-11-01, by engine-u6bb, building unit 6b.
State: open; no change planned until the owner asks.

What happens: the `promptReply` pause outcome carries an `error` string, but the pause path writes only the fixed reasons ("account needs sign-in", "account is out of usage, no reset time known") so that no provider text reaches the log, a view or a reply.
What should happen: if a diagnostic is wanted, unit 6c classifies and redacts it before it is stored, and the owner decides where it is shown.
Why it matters: an owner sees that an account is paused but not what the provider said, which makes odd limit messages harder to diagnose.

## 134. An out-of-usage account still sends work to its idle siblings

Triage (2026-11-23): waits for the owner's decision, P2, engine. When one agent hits a usage limit, idle agents on the same account still get work and each wastes a turn. Basis: Entry: "open question for the owner".

Owner ruling (2026-11-25): When one agent hits a usage limit, the idle agents on the same account are paused too. Because the server and the client are being rewritten in Go, this ruling is an input to that design.

Found: 2026-11-01, in the focused review of unit 6b (finding C3).
State: open question for the owner.

What happens: rows 28 and 53 make only a sign-out account-wide. When one agent reports a usage limit, the account is marked out of usage and that agent pauses, but its idle siblings keep receiving work, and each may hit the limit once before it pauses itself.
What should happen: the owner decides whether idle siblings should pause (and their queued work wait) as soon as the account is known to be out of usage.
Why it matters: each sibling's first turn after the limit is wasted, and a turn that fails with the limit costs a delivery requeue.

## 194. A sent but unaccepted prompt reaches the agent twice after a restart

Triage (2026-11-23): waits for the owner's decision, P2, engine. After a service kill, a prompt sent but not yet accepted is delivered to the agent twice; the owner must confirm this is acceptable. Basis: Entry's own state: allowed by the specification, a decision to confirm; no later mention in docs/issues.md.

Owner ruling (2026-11-25): The recommendation to accept the repeat is not taken. A prompt that may be a repeat is marked as a possible repeat, and only when the transcript cannot prove that it was delivered. The agent must not answer twice. Because the server and the client are being rewritten in Go, this ruling is an input to that design.

Found: 2026-11-02, while writing the acceptance suite (unit 8b).
State: open. Allowed by the specification ("may be sent twice"), so it is a
decision to confirm, not a defect.

What happens: when the service is killed after a prompt was sent to an agent
and before the agent accepted it, recovery requeues the delivery and sends it
again. The agent's transcript then holds the same prompt twice. The log shows
one delivery, so a reader of the log sees nothing wrong.
What should happen: the owner confirms that a double delivery is acceptable,
or the sent event records enough for the engine to tell the agent that the
prompt may be a repeat.
Why it matters: an agent that acts twice on the same instruction can do
harm, for example by repeating a commit or a message to a third party.

## 261. Account replacement drops omitted fields, and removal ignores running agents

Triage (2026-11-23): waits for the owner's decision, P2, engine. Changing an account silently drops fields left out, and an account can be removed while agents still use it. Basis: commands/accounts.ts: set writes the supplied account whole; remove case has no running-agent check. Entry says owner has not chosen the policy.

Owner ruling (2026-11-25): The recommendation to refuse the removal is not taken. An account may be removed while agents use it. A dialog first states that the active agents on it will stop. The dialog links to a list of all agents, filtered to that account. Because the server and the client are being rewritten in Go, this ruling is an input to that design.

Found: 2026-11-03, in the post-build review of commit `8ff4c9b`, finding s13 F-3.
State: open, deferred by the owner on 2026-11-03.

Evidence: `.scratch/foundry-runs/engine-build-1/review-post-build/results/lgtm-engine-s13.md` (not tracked), F-3, confirms the path by source
inspection and hand reasoning.

What happens: `accounts set` in `packages/engine/src/commands/accounts.ts`
writes exactly the supplied account into `AccountChanged`.
In `packages/engine/src/views/apply.ts`, that event replaces the whole record.
Omitting `environment` or `home` therefore drops the old values and references.
Superseded secret values remain in `packages/engine/src/accounts/SecretStore.ts`
until restart collection.
Reusing a secret's name through `set-secret` can also leave the old value stored.
The remove handler checks no running agent's account usage.
Those agents can therefore reference an account that no longer exists.
The review did not establish the later resume outcome.

What should happen: document full replacement or define field merging.
Refuse removal while agents still use the account and collect superseded values.
The owner has not chosen the replacement policy.

Score: MINOR, severity 4 × fallout 3 × probability 6 = 72, band schedule.
Why it matters: an ordinary settings change can surprise the owner and
require setting the account fields or secrets again.

## 272. Codex's ask mode can refuse a write without requesting permission

Triage (2026-11-23): open, P2, harnesses and agent running, high confidence. In ask mode, Codex can simply refuse to write a file instead of asking the owner for permission. Basis: runner/harnesses.ts:56 still maps ask to Codex read-only mode; entry says probe changes do not fix it.

Found: 2026-11-03, in live-check run 4 at commit
`f94dd9996a93cf658ddf3ee52cdbbf7fb5fc1ab9`.
Status: open, recorded; the engine is not changed in fix round 8.

`packages/engine/src/runner/harnesses.ts:60` maps LGTM Studio's `ask` level to
Codex's `read-only` mode.
In `@agentclientprotocol/codex-acp` version 2.5.0, the installed source at
`dist/index.js:40424-40449` gives that mode an `on-request` approval policy
and a read-only sandbox.
The adapter passes the selected mode's approval policy into each turn at
`dist/index.js:42079`.
The policy relies on the model choosing to request approval for a write.
It does not require a permission question before every attempted change.

The lead's event-log inspection reports that run 3 requested approval for
a Python write at event 81, and the live-view criterion passed.
In run 4, event 78 attempted `touch hello.txt`.
Event 80 reported a read-only file-system refusal and exit code 1.
The worker then said it could not create the file because the workspace
was read-only, and event 98 ended its turn without a PermissionRequested.
The person sees a worker that could not write and no permission question.
The failure direction is safe: the sandbox refuses the write.
The original live-view step then waited 300 seconds for a request that
could no longer arrive from that turn.
These observations come from the lead's round-8 task and the run-4 log at
`.scratch/foundry-runs/engine-build-1/live-check-2/live-check-run4.log`.
They are not a new real-adapter run by this worker.

One option to weigh is an approval policy that always asks before a write,
if the adapter can expose that behavior while preserving the sandbox.
The four session presets exposed by version 2.5.0 at
`dist/index.js:40424-40494` and `dist/index.js:40528-40547` offer read-only,
workspace-write, agent, and full-access modes.
Their approval policies are `on-request` or `never`.
None is an always-ask preset.
A future adapter integration change would need separate verification.
Widening the sandbox merely to obtain a passing probe would not establish
ask-before-write behavior.

Fix round 8 changes the live-check prompt to request approval explicitly,
including one retry after a read-only refusal, with an honest failure path.
It makes live-view fail as soon as a worker's turn ends without a request,
and continues collecting independent probe evidence after journey failures.
It still requires a real permission request and a preceding thread item
on the second connection to pass live-view.
These probe changes do not fix the engine's ask-mode semantics or close
this issue.

## 320. Another local user can hold the web server's loopback port while it is down

Triage (2026-11-23): open, P3, security, medium confidence. While the web server is down, another local user could take its port and show a fake page. Basis: Entry open; only the owner being told is decided. No later fix text.

Found: 2026-11-03, while planning the client API plan.
State: open.

What happens: While the web server is down, another local user can hold its loopback port and serve a long-cached page (client API row 167).
What should happen: The owner is told. Not otherwise decided.
Why it matters: A browser could be shown a page that did not come from LGTM Studio.

## 326. Board posts cannot be deleted or purged

Triage (2026-11-23): waits for the owner's decision, P2, board and roles. A board post cannot be deleted, so a secret posted by mistake stays in the log and receipts. Basis: Entry open: 'A purge path is not planned', 'Not decided'.

Owner ruling (2026-11-25): A purge of a board post is recorded as a feature and is not built now. The owner added a direction for secrets: a vault that the server holds. An agent's tool call goes through the client to the server, and the server adds the secret. An agent can use a tool that needs a key without ever reading the key. Because the server and the client are being rewritten in Go, this ruling is an input to that design.

Found: 2026-11-03, while planning the message board plan.
State: open.

What happens: A post's text stays in `board.PostWritten`, in every wake's `DeliveryQueued`, in the engine's `PromptSent`, in client caches and in harness session files. Command receipts copy every committed envelope, including post text and wake bodies. The log is append-only. A purge path is not planned (board review round 1, threat m3, and round 2, R2-TM-4).
What should happen: Not decided. Any purge path must also cover the receipts table.
Why it matters: A secret posted by mistake cannot be removed.

## 336. A refused duty is retried after every later batch that touches it

Triage (2026-11-23): waits for the owner's decision, P3, board and roles. A board duty the engine keeps refusing is retried after each later batch, adding a refusal event each time. Basis: Entry state: open and awaiting the owner's decision, verified against the code on 2026-11-16.

Owner ruling (2026-11-25): Three refusals are not enough as the only measure. The retries back off. After three refusals a background agent of a new kind, an investigation agent, is started. It is a short, quick job on the account with the lowest usage. It finds out what happened and delivers the result to the project lead, so that the project lead's own context is not filled. Because the server and the client are being rewritten in Go, this ruling is an input to that design.

Found: 2026-11-03, while planning the message board plan.
State: open and awaiting the owner's decision, because the board reactor still retries a refused duty after each later batch that touches it, and only the refusal events themselves are ignored. Verified against the code on 2026-11-16.
Earlier state: open.

What happens: With the board's reactor written as level rules, a duty the engine keeps refusing is retried after each later batch that touches it, and each retry writes one `CommandRefused`.
What should happen: Not decided.
Why it matters: A defect that makes a reactor batch always fail would grow the log by one event per touching batch.

## 347. The recorded fixtures hold no tool call and no permission request

Triage (2026-11-23): waits for the owner's decision, P2, tests. The recorded harness fixtures hold no tool call or permission request, so permission matching cannot be tested on real traffic. Basis: No tool-call or permission lines grep-matched in packages/testing/fixtures/*.ndjson; AGENTS.md: rules wait for the owner's harness recordings.

Owner ruling (2026-11-25): Leave it open. A tool call and a permission request are recorded when the owner next uses those harnesses.

Found: 2026-11-03, while planning the foundry roles plan.
State: open.

What happens: `packages/testing/fixtures/claude.ndjson` and `codex.ndjson` hold neither, so no test can pin a harness's shell-permission shape from them.
What should happen: The roles plan adds a recording task (2g).
Why it matters: A permission matcher cannot be tested against real traffic.

## 353. `isHarnessSettings` treats every path under a harness folder as a settings path

Triage (2026-11-23): waits for the owner's decision, P3, security. Every file under a harness folder counts as settings, so edits in worktrees under such folders all wait for the owner. Basis: identity/ceiling.ts:417-422 still matches any path segment .claude/.codex/.gemini/.cursor/.lgtm; narrowing relaxes a protection, so owner's decision.

Owner ruling (2026-11-25): The rule is narrowed to the real settings files. Because many harnesses must be supported, the settings files are named for each harness. How to keep that list for about thirty harnesses is open. Because the server and the client are being rewritten in Go, this ruling is an input to that design.

Found: 2026-11-03, while planning the foundry roles plan.
State: open.

What happens: `isHarnessSettings` at `packages/engine/src/identity/ceiling.ts:317-322` treats every path under a `.claude/`, `.codex/`, `.gemini/` or `.cursor/` folder as a settings path, without regard to case. Every file edit in a worktree under `.claude/worktrees/` goes to the owner (roles row 85).
What should happen: Narrowing the test to the settings files and folders inside a harness folder would fix it, but it relaxes a protection, so it is the owner's decision. Foundry worktrees move to `<repo>/.worktrees/`, which avoids the problem.
Why it matters: Every file edit by an agent in a Foundry worktree waits for the owner.

## 516. LGTM Studio cannot run Grok without Fast through Cursor's Agent Client Protocol

Triage (2026-11-23): open, P2, harnesses and agent running, medium confidence. Grok cannot be run through Cursor's protocol mode without its Fast setting, which the owner forbids. Basis: Entry open, not fixed; an upstream Cursor limit, no Grok handling found in engine or contracts source.

Found: 2026-11-06, while setting up the advisory board on a private engine.
State: open. Not fixed.

Cursor's Agent Client Protocol (ACP) mode offers Grok 4.7 only as
`grok-4.7[context=256k,reasoning_effort=high,fast=true]`. It refused the same
value with `fast=false`, and it refused `grok-4.7-high`. Launch arguments and a
private `CURSOR_CONFIG_DIR` did not change the offered value. The interactive
`cursor-agent --model grok-4.7-high` runs without Fast. The owner's rule is no
fast modes, so a Grok agent cannot run under LGTM Studio's engine today. The board
used Herdr Synapse's team board and interactive panes instead.

## 614. The design file lags the rebuilt mock's tokens and names

Triage (2026-11-23): open, P3, website, medium confidence. The design file has fewer colours and variables than the code and still shows an invented agent name. Basis: Entry state open, checked 2026-11-15 against design/mock/js/screens/design.js:87; design/lgtm.fig still present.

State: open. Checked against the code on 2026-11-15. design/mock/js/screens/design.js:87 FILE_COLORS still lists only 15 colours, so the file still lags the 38 code tokens; later issue 621 does not claim full parity. Kind: internal.

Open: found on 2026-11-10 while building the repository Design page in `design/mock/`.
The design file is `design/lgtm.fig`.
Its `Agent row` variants show the name "Rowan", which breaks the rule that agents are named
by role.
It has 15 colour variables, while `design/mock/css/tokens.css` has 38 colours.
Thirteen of the shared colours were retuned in code, and only `surface` and
`primary-contrast` still agree.
It has no type, space, density, shape or motion variables.
The Design page marks every such value "Only in code" or "Retuned in code" until the file
catches up.
The full list of changes is in `design/mock/feedback/2026-11-10-design-categories.md`,
under "What LGTM Studio's file must change to meet the standard".
The Design lead agent proposes those changes, and the owner approves them.

## 616. The repository Design page draws every screen frame as a live copy of the mock

Triage (2026-11-23): open, P3, website, high confidence. The Design page loads a full live copy of the mock for every screen frame, which is slow and heavy. Basis: design/mock/js/screens/design.js:186 still renders an iframe per frame, lazy loaded. It lives only in a screen that is being rebuilt.

State: open. Checked against the code on 2026-11-15. design/mock/js/screens/design.js:186 still renders an iframe per screen frame, only lazy loaded, so every frame loads a live mock copy. Kind: internal.

Open: found on 2026-11-10 while building the Design page in `design/mock/`.
Each screen frame on the Screens sheets is a frame that loads the whole mock at that
screen's address.
A flow with eight frames starts eight copies of the mock, each with its own data.
The page takes about a second longer to settle on the larger flows, and it uses more memory
than a picture would.
A real build should draw the frames from the design file, or from stored pictures, and load
a live copy only for the frame the owner opens.

## 719. Account homes can retain discovery session history.

Triage (2026-11-23): open, P3, harnesses and agent running, medium confidence. Model discovery sessions may leave session history in the Claude, Codex and Gemini account folders, which is never cleaned. Basis: Entry: cleaning arbitrary account-home history is not implemented; only the Cursor session directory is removed.

State: open. Checked against the code on 2026-11-15. Recorded limitation about account-home discovery history; no later entry or code found that cleans arbitrary account homes beyond the Cursor directory. Kind: internal.

The Agent Client Protocol (ACP) recordings show session identifiers and configuration replies.
They do not record filesystem writes in account homes.
A temporary working folder therefore does not prove that discovery leaves no persistent harness metadata.
No real harness was started for this investigation.

Claude Code documents transcripts under `~/.claude/projects/<encoded-working-directory>/<session-id>.jsonl`.
Its directory documentation also lists per-session debug, tool-result, and memory data.
The documentation establishes storage outside the working folder, but it does not establish whether a prompt-free ACP session always creates a transcript.
The sources are [session storage](https://code.claude.com/docs/en/sessions#export-and-locate-session-data) and [the account directory](https://code.claude.com/docs/en/claude-directory).

The Codex ACP adapter creates a Codex thread during `session/new`.
Codex has a persistent rollout recorder and state index under its configured account home.
The source distinguishes recorder creation from explicit persistence, so it does not prove that every prompt-free discovery produces a rollout file.
LGTM Studio's named-account shadow home also shares entries from its source home.
The sources are [the adapter's new-session implementation](https://raw.githubusercontent.com/zed-industries/codex-acp/main/src/codex_agent.rs), [the rollout recorder](https://raw.githubusercontent.com/openai/codex/main/codex-rs/rollout/src/recorder.rs), and `packages/engine/src/accounts/shadowHome.ts`.

Gemini's ACP new-session handler initializes a chat before returning its model report.
The chat initializes its recording service, which creates a chats directory and writes initial session metadata.
Its documented session location is `~/.gemini/tmp/<project_hash>/chats/`.
A distinct temporary project folder can therefore leave a distinct project history directory outside that folder.
The sources are [the ACP session manager](https://raw.githubusercontent.com/google-gemini/gemini-cli/main/packages/cli/src/acp/acpSessionManager.ts), [chat initialization](https://raw.githubusercontent.com/google-gemini/gemini-cli/main/packages/core/src/core/client.ts), [the recording service](https://raw.githubusercontent.com/google-gemini/gemini-cli/main/packages/core/src/services/chatRecordingService.ts), and [session management](https://geminicli.com/docs/cli/session-management/).

The installed Cursor runtime's `acp-storage.ts` stores its session database beneath `CURSOR_CONFIG_DIR/acp-sessions`.
The existing `cursorMcp.ts` integration redirects that location into the engine's per-agent session folder.
Discovery now removes both its disposable settings and its redirected session directory.
The runtime evidence and version are recorded in `packages/engine/src/runner/cursorMcp.ts`.
The recordings do not establish whether Cursor writes other account-wide session metadata.

Cleaning arbitrary account-home history is not implemented in this change.
Those stores can contain the owner's other sessions and use version-dependent layouts.
The bounded cache reduces repeated discovery without deleting account data or altering login settings.
A future harness-specific discovery mode could disable persistence where its supported interface permits it.

## 728. Workflow actions have no event or receipt.

Triage (2026-11-23): waits for the owner's decision, P2, engine. Workflow changes leave no event or receipt, and the owner must decide how they appear in the audit history. Basis: Entry: 'This is open for the owner'; no later entry resolves it.

State: open. Checked against the code on 2026-11-15. Entry waits for an owner decision on audit history of workflow actions; no later entry resolves it. Kind: waits for a decision.
Owner ruling (2026-11-23): no event and no receipt. A workflow change is recorded as a version beside the workflow file, as described in docs/features.md under "Versions of a workflow, kept beside its file". The owner said that a person who makes their own workflows keeps their own backups, and that the default is cloned, not modified.

This is open for the owner.
Workflow actions operate directly on configuration files.
They write neither an engine event nor an action receipt.
The owner must decide how workflow changes should appear in the audit history.

## 729. Two browser tabs can overwrite a workflow without a warning.

Triage (2026-11-23): waits for the owner's decision, P2, client api and command line. Two tabs editing the same workflow silently overwrite each other; the last save wins. Basis: No revision or etag found in packages/engine/src/workflows or contracts/src/workflows.ts; entry is open for the owner.

State: open. Checked against the code on 2026-11-15. No revision or etag check found in engine workflow code and no later entry resolves the last-save-wins owner question. Kind: waits for a decision.
Owner ruling (2026-11-23): the version number of a workflow file is the revision check. A save names the version it edited, and a stale save is refused. See docs/features.md under "Versions of a workflow, kept beside its file".

This is open for the owner.
The last successful save wins when two tabs edit the same workflow.
The editor has no revision check or conflict warning.

## 731. The visual editor cannot change inner steps.

Triage (2026-11-23): waits for the owner's decision, P3, website. The visual workflow editor shows a block's inner steps but cannot change them; only the API and terminal can. Basis: Entry: open for the owner; workflows.js shows only a count of inner moves. It lives only in a screen that is being rebuilt.

Owner ruling (2026-11-25): Leave it open. The rebuild of the website decides it, because it concerns a screen that is being redesigned.

State: open. Checked against the code on 2026-11-15. design/mock/js/screens/workflows.js line 120 only shows the count of inner moves per block with no step editing control. Kind: waits for a decision.

This is open for the owner.
The editor shows and preserves a block's inner steps.
Only the application programming interface (API) and terminal can edit these steps.


## 737. Git message generation has no configured execution boundary.

Triage (2026-11-23): open, P2, engine, high confidence. The engine cannot generate commit or pull request text because no bounded model task with a chosen account and model exists. Basis: No generate-message request in packages/contracts/src; packages/studio/src/git.ts:48 keeps gitModel as a placeholder.

State: open. Checked against the code on 2026-11-15. packages/studio/src/git.ts line 47 still sets gitModel to an empty placeholder, so Git message generation keeps its refusal. Kind: visible to the owner.

ProjectSettings has no Git text-model or account selection.
The live service mapping's gitModel value is an empty placeholder.
The runner has a temporary discovery operation, but it sends no prompt and returns only choices.
Ordinary prompts require a registered agent, an incarnation, a delivery, and durable thread routing.
There is no bounded short task that returns generated Git text with an owner-selected account and model.
Commit and pull request generation therefore retain their existing refusal.
This assignment adds no implicit account selection and sends no repository content to a model.

## 738. Hosted pull request text editing has no authenticated provider update action.

Triage (2026-11-23): open, P2, git, medium confidence. The owner cannot manually edit a hosted pull request's title or description from the page. Basis: docs/issues.md line 19478 says manual editing in issue 738 remains unavailable; gh pr edit runs only inside Prepare (git/index.ts:1104).

State: open for manual title and description editing.
Checked against the code on 2026-11-17 after the s27 change.
Kind: visible to the owner.

The review originally stored only a local approval record for a reviewed pair of heads.
The s27 change adds an optional GitHub delivery record with the pull request number, provider identity, title, description, and state.
Prepare now creates or finds that pull request with redacted text from the project and reported evidence.
Approval now merges that pull request when GitHub is available.
No authenticated provider text update operation exists in the engine.
The title and description controls therefore retain their refusal of manual live edits.
A bounded authenticated provider update action is still required to connect those editors.


## 849. The Files tab shows text files up to 512 kilobytes, not 1 megabyte

Triage (2026-11-23): open, P2, client api and command line, high confidence. Text files over 512 kilobytes are not shown, though the feature list promises one megabyte. Basis: packages/contracts/src/project/git.ts:40: fileTextLimit = 512 * 1024.

Found: 2026-11-14, while building the Files tab on the branch `area/files-settings`.
State: open.

`docs/features.md` says a file over 1 megabyte is not returned as text.
The service's WebSocket accepts messages of at most 1 mebibyte (`packages/engine/src/client/web/server.ts`).
A save sends the whole text in one message, and a read reply escapes the text as JSON.
The built limit is therefore 512 kilobytes, set by `fileTextLimit` in `packages/contracts/src/project/git.ts`.
A larger text file shows "Too large to show".
Raising the limit needs replies and saves that are split across messages, or a larger message limit.

## 850. The Files tab cannot download a binary or large file

Triage (2026-11-23): open, P2, client api and command line, high confidence. A binary or large file cannot be downloaded because no request returns a file's bytes. Basis: No download request in packages/contracts/src or packages/engine/src; readFile returns only kind and size for large or binary files.

Found: 2026-11-14, while building the Files tab.
State: open.

`docs/features.md` says the client offers a binary or large file as a download, which the service streams from the machine.
No client request returns a file's bytes, so the tab only names the file's kind and size.
A download needs a streamed request with the same path checks as `project.files.read`.

## 857. An image file can carry a registered secret to the page

Triage (2026-11-23): open, P0, security, high confidence. An image file, including a text-based SVG, is sent to the page without the registered-secret check. Basis: packages/engine/src/project/git/index.ts:834-835 returns base64 image bytes directly; entry cites SECURITY.md rule 6; no later fix found.

Found: 2026-11-14, in the review of pull request 47.
State: fixed in unit f3-security. `project.files.read` now checks an image's bytes against the registered secrets, shows a Scalable Vector Graphics file that holds one as its redacted source, and reports any other such image as binary.
The reply-wide redactor already replaced a long secret inside the base64 text, which broke the image, but it missed a secret too short to form an eight-character base64 run.
The check guards against accidents, not against an agent that hides a secret on purpose.
These known forms pass the check:
a Scalable Vector Graphics file encoded as UTF-16, which is not valid UTF-8 and is checked only as Latin-1 bytes;
a secret written with character entities, such as `&#x41;`;
a secret split by markup, such as `ab<tspan/>cd`;
and a secret inside compressed data, such as a PNG `zTXt` or `iTXt` chunk or a compressed image body.

`project.files.read` checks a text file against the service's registered secrets before it replies.
An image is sent as base64 bytes with no check, and a Scalable Vector Graphics image is text.
A registered secret inside such a file reaches the owner's page, which rule 6 of `SECURITY.md` forbids.
The fix is to check the decoded text of a Scalable Vector Graphics file and to report it as private data when it changes.

## 865. Cursor has no established variable for isolating its login credentials.

Triage (2026-11-23): open, P2, harnesses and agent running, medium confidence. A second Cursor account cannot be added because no known way isolates Cursor's login credentials. Basis: Entry: account creation refuses a second Cursor account; no later entry establishes credential isolation.

State: open. Checked against the code on 2026-11-15. packages/engine/src/runner/AcpRunner.ts line 425 still overrides CURSOR_CONFIG_DIR with the tool directory; no later entry establishes credential isolation. Kind: visible to the owner.

Cursor documents `CURSOR_CONFIG_DIR` for its configuration.
Its authentication documentation does not establish that this moves login credentials.
The existing adapter also replaces that configuration directory with its own temporary tool configuration.
The account creation request therefore refuses a second Cursor account with a fixed reason.
A separate Cursor sign-in remains unavailable until the credential isolation can be established.

## 878. A project lead cannot change its subscription.

Triage (2026-11-23): open, P2, client api and command line, high confidence. A project lead's subscription cannot be changed after it starts; only model and effort can. Basis: packages/contracts/src/commands.ts:75-76: configure payload holds only model and effort.

State: open. Checked against the code on 2026-11-15. The configure command in packages/contracts/src/commands.ts still takes only model and effort; no subscription change command exists. Kind: visible to the owner.

The engine reports the lead's account, but `configure` accepts only a model and an effort.
The live subscription picker shows the account and is disabled.

## 882. A project cannot choose to remove agent credits when merging.

Triage (2026-11-23): open, P3, client api and command line, high confidence. A project cannot choose to remove agent credit lines when merging. Basis: Grep of packages/contracts/src finds no project preference for credit removal.

State: open. Checked against the code on 2026-11-15. grep of packages/contracts/src finds no project preference for removing agent credit lines. Kind: visible to the owner.

The engine has no project preference for removing agent credit lines.
The live switch is disabled.

## 883. A project cannot configure or approve the assignment table.

Triage (2026-11-23): open, P2, client api and command line, high confidence. A project cannot set or approve which harness, model and effort each kind of work uses. Basis: No assignment record or apply/approve command in packages/contracts/src/project/commands.ts.

State: open. Checked against the code on 2026-11-15. No assignment table record or apply and approve commands exist in packages/contracts/src/project. Kind: visible to the owner.

The engine has no project work-kind assignment record or commands to apply or approve it.
The live harness, model, and effort choices are disabled for each work kind.
The Every row picker, Apply button, and Approve button are disabled.

## 884. A team cannot change its need-to-know setting.

Triage (2026-11-23): open, P3, client api and command line, high confidence. A team's need-to-know setting does not exist in the engine. Basis: Grep of packages/contracts/src finds no need-to-know record or command.

State: open. Checked against the code on 2026-11-15. grep of packages/contracts/src finds no team need-to-know record or command. Kind: visible to the owner.

The engine has no team need-to-know record or command.
The live team switches are disabled.

## 899. File conflict detection depends on an English engine refusal.

Triage (2026-11-23): open, P2, client api and command line, high confidence. The Files screen detects a changed file by matching the engine's English refusal sentence, which breaks if the wording changes. Basis: design/mock/js/live/files.js:107 still tests e.message.startsWith('the file changed since you opened it').

Found: 2026-11-14, in the first review of the connected Files screen.
State: open.

The Files screen recognizes a stale version by matching the engine's English refusal sentence.
A change to that sentence could prevent the comparison controls from appearing.

## 906. Agent terminal watching and takeover need engine support.

Triage (2026-11-23): open, P2, harnesses and agent running, high confidence. The owner cannot watch or take over an agent's terminal, because the engine has no way to attach to it. Basis: Entry and issue 1129 (checked 2026-11-16) both say unbuilt; terminalRequests.ts opens project owner shells only.

State: open. Checked by s20-controls on 2026-11-16. Watch agent session and Take over agent session remain disabled with Engine work needed. Interactive terminal attachment and keyboard handoff are unbuilt. Agent Client Protocol mode has no terminal to attach. Kind: visible to the owner.

The project terminal API opens private owner shells only.
It cannot attach to an agent's terminal or transfer that terminal's keyboard.
The live Session actions menu draws Watch agent session and Take over agent session disabled.
Both controls show “Engine work needed” on hover.

## 938. A separate sign-in cannot be chosen for a Cursor account.

Triage (2026-11-23): open, P2, harnesses and agent running, high confidence. A Cursor account cannot be given its own separate sign-in folder, so only one Cursor sign-in is possible. Basis: packages/engine/src/accounts/loginHome.ts: no homeVariable for cursor throws the unsupported reason; a second cursor account is refused.

Found: 2026-11-14, by the owner, while adding a Cursor account on the real service.
Status: open. The owner asked for it to be fixed later.

The "Add account" dialog disables "A separate sign-in" for Cursor.
The dialog allows it only for Claude Code, Codex and Gemini CLI, in `design/mock/js/screens/service.js`.
The engine refuses it too, with "Separate sign-in folders are not supported by this harness.", in `packages/engine/src/accounts/loginHome.ts`.
The cause is that those three harnesses have a variable that moves their login folder, and the engine knows none for Cursor.
The owner's view is that every harness only needs its home folder overridden.
Starting Cursor with a different `HOME` would give it a separate login folder.
One cost must be settled first.
A different `HOME` also hides the owner's Git settings, SSH keys and other tool settings from that agent, unless they are linked or copied in.
The dialog does not say why the choice is disabled.
This belongs to the overhaul in `docs/features.md` under "A simpler way to set up harnesses and subscriptions", and to "One agreed layout for the `~/.lgtm` folder".

## 940. A new project took its name from the first words of its goal.

Triage (2026-11-23): open, P2, website, medium confidence. A new project is still named from the first words of its goal instead of a name the owner chooses. Basis: design/mock/js/live/board.js line 49 still calls nameFromGoal(input.goal); the lead instruction now only offers to suggest a rename.

Found: 2026-11-14, by the owner, on the real service.
Status: open.

The owner gave a new project a goal whose first sentence was about wiring up the whole LGTM Studio website.
The project was named "Goal here is fully", after the first words of that goal.
The owner called the name weird, and had expected the goal to be kept as the thing to build.
The name should be chosen by the owner, or be a short sensible title that the owner can change.

## 942. The project lead felt slow to reply.

Triage (2026-11-23): open, P2, harnesses and agent running, medium confidence. The project lead's first reply feels slow, the delay has never been measured, and the page shows only dots while waiting. Basis: Entry says nothing was measured; no later entry records a measurement.

Found: 2026-11-14, by the owner, on the real service.
Status: open. Nothing was measured.

The owner's first messages to a Claude Code lead took long enough that the owner thought the lead was stuck.
The lead did reply in the end.
The time from sending a message to the first visible sign of an answer should be measured, and the page should show more than dots while it waits.

## 946. An agent inside LGTM Studio shares this machine's Claude Code memory and hooks.

Triage (2026-11-23): waits for the owner's decision, P1, harnesses and agent running. An agent in a project reads and writes the owner's ordinary Claude Code memory and runs the owner's hooks. Basis: Status: needs an owner decision; issue text at docs/issues.md line 20700 still cites it; no isolation setting found in packages/engine/src/harnesses.

Owner ruling (2026-11-25): The recommendation of a separate settings home for each agent is not taken as written. All agents have one source for their memory files, possibly a database of memories. The aim is that a change of account, and a fleet of several machines, share the same memories. The owner noted that this may be hard to build. Because the server and the client are being rewritten in Go, this ruling is an input to that design.

Found: 2026-11-14, by reading the same chat.
Status: open. It needs a decision by the owner.

The lead ran with the owner's ordinary Claude Code settings.
It read the memory notes of the sessions that build LGTM Studio in a terminal.
It wrote a new note, "Lead creates no teams unasked", into that same memory folder and its index.
It also ran the owner's session-start hooks and reported their notices in the project chat.
So an agent in a project and a terminal session can change each other's standing rules without either one being told.
The design of the `~/.lgtm` folder should decide which settings, memory and hooks an agent in a project gets.

## 984. The committed harness recordings do not cover tool calls.

Triage (2026-11-23): open, P2, tests, medium confidence. The saved harness recordings contain only greetings, so no test uses real tool call, edit or question traffic. Basis: Entry states open and that tests use constructed protocol inputs; no later entry mentions issue 984.

Found: 2026-11-15, while fixing issue 945.
Status: open.

The Claude Code and Codex recordings in `packages/testing/fixtures/` contain read-only greeting exchanges.
Their prompts explicitly prohibit tools and file changes.
They cannot verify the titles or payloads that current real harnesses send for edits, reads, commands, searches, or questions.
The chat regression tests use the engine contracts and the tool shapes already exercised by the runner tests.
A recorded tool session from each harness remains needed.
For Claude Code in Agent Client Protocol mode, the recording must include an edit with several fragments for one path and its completing update.
It must show whether later updates repeat snapshots or append fragments.
It must also cover a diff-first file write and the raw tool titles and command arguments.
The repository still has no real recording of that multi-hunk shape.
The round 1 tests use explicitly constructed protocol inputs, rather than invented recordings.

Unit s15-chat2 inspected the installed `@agentclientprotocol/codex-acp` version 2.6.0.
Its `commandActionFacts` reports quoted read and list titles.
Its unknown command report retains the full command in `rawInput.command`.
Its `McpToolReporter` names a call `mcp.<server>.<tool>`.
Its renderer sends these fields as Agent Client Protocol tool updates.
The unit also inspected the installed `@agentclientprotocol/claude-agent-acp` version 0.99.1.
Its read reporter supplies a display path, line range and locations.
Its Bash reporter uses the command as the title.
Its renderer carries the tool input as `rawInput`.
The new tests reconstruct these shapes with synthetic paths and arguments.
Their comments distinguish adapter-derived reports from constructed command edge cases and question events.
They are not harness recordings.

A real Codex project-lead recording must include `ask`, its recommendation, the later reply and the owner's answer.
It must include the durable `QuestionAsked` and `ThreadItem` events, with their sequences and times.
The orchestrator supplied the observed three-paragraph message in s15 fix round 1.
It begins with the bold question title, continues with a recommendation, and ends with "Sent through LGTM Studio.".
That final sentence is the lead's own announcement.
No engine delivery code produces it.
The engine's ask planner records a question without writing a board post.
For an owner holder, routing emits only `OwnerNeeded`.
A prompt delivery is queued only when another agent holds the question.
The website maps agent messages only from thread text events.
It does not turn board posts into agent messages.
A board-originated tool result can therefore only appear as lead speech if the harness emits it again as agent text.
A real event export is still needed to confirm the message's tool correlation and turn boundaries.
A real Claude Code question recording is also still needed.

## 1034. The chat shows a markdown link to a local file as raw text.

Triage (2026-11-23): open, P2, website, medium confidence. The chat shows a link to a local file as raw brackets and a full path instead of its label. Basis: Entry states open; grep of design/mock/js and packages/studio/src finds no local file link handling; no later entry mentions it. It lives only in a screen that is being rebuilt.

Found: 2026-11-15, on the real service after pull request 63 was merged.
Status: open.

The project lead wrote a link to a file in its worktree, with a line number after the path.
The chat shows the square brackets, the round brackets and the full path as plain text.
The message is hard to read, because each such link takes three lines.
The chat should show the link's label only, or the label with a short path.
A local file path must not become a clickable address in the browser.

## 1171. Repository role overrides need an owner decision about trust.

Triage (2026-11-23): waits for the owner's decision, P2, security. The owner must decide whether role instruction files inside a repository may be trusted to instruct agents. Basis: State open; overrides load only from the home's .lgtm/roles folder until the owner decides.

Owner ruling (2026-11-25): Role files inside a repository may instruct agents only after the owner approves that repository's role files once, and again when they change. Anything inside a repository needs approval at least once. The repository agent is the part that would handle this. Because the server and the client are being rewritten in Go, this ruling is an input to that design.

State: open.

A repository could carry instructions written by a stranger.
This unit loads role overrides only from the configured home's `.lgtm/roles` folder.
The owner must decide whether repository files may instruct agents before repository overrides are built.

## 1172. Role instruction files have no editor or file-management API.

Triage (2026-11-23): open, P2, client api and command line, medium confidence. There are no client commands to list, read or save individual role instruction files, so they can only be edited on disk. Basis: State open; grep of packages/contracts/src finds no role instruction file list, read or save commands.

State: open.

The owner can replace instruction files on disk.
The existing authenticated role-file command can replace named advice.
There are no commands to list, read or save individual Markdown instruction files.
An editor and those application programming interface (API) actions remain future work.

## 1173. Done reports and product-only commits remain prose rules.

Triage (2026-11-23): open, P2, board and roles, medium confidence. The engine does not enforce that a done report names a real tested branch head, or that merges exclude scratch files. Basis: State open; these remain prose rules in the shipped instructions; no later entry mentions issue 1173.

State: open.

The engine does not require a completion report to name an existing branch head with finished checks.
It does not reject a merge that includes run notes or scratch files.
The shipped instructions require these checks from agents and leads.
Mechanical enforcement remains future work.

## 1195. Agents running as the engine's user can write future role instructions.

Triage (2026-11-23): open, P2, security, medium confidence. An agent with shell access can write role override files that become the next agent's engine instructions. Basis: State: open, pending the planned agent sandbox; exposure documented in docs/roles.md.

State: open, pending the planned agent sandbox.

An agent with shell access or full permission can write an override as the same operating-system user.
The next agent of that role receives the override as engine instructions.
This is the same file-access exposure as `~/.lgtm/workflows`.
Safe file opening does not isolate programs that run as the same user.
The exposure is now stated in `docs/roles.md`.

## 1212. Escaped slashes and mixed percent escapes add unmatched base64 spellings.

Triage (2026-11-23): open, P3, security, medium confidence. A base64 secret written with escaped slashes or partial percent escapes is not recognised and hidden. Basis: State: recorded without a fix; the spelling limits are stated in rule 6.

Found: 2026-11-16, from independent review finding m7.
State: recorded without a fix, as assigned.

Read: `JSON.stringify` leaves base64's alphabet unchanged.
Read: its identity form does not register optional backslashes before slashes.
Read: the percent form encodes the complete base64 value with `encodeURIComponent`.
Read: partly escaping its reserved characters can therefore produce an unmatched spelling.
Read: rule 6 now states those spelling limits.

## 1286. An unreadable login store can refuse a permission request before its event is emitted.

Triage (2026-11-23): open, P2, engine, medium confidence. If a login store becomes unreadable, an agent's permission request is refused with no event, and the turn just fails. Basis: State: reproduced and recorded, fail-closed kept; no fix commit found by git log.

Found: 2026-11-16, while investigating the owner's round-five live-check observation.
State: reproduced and recorded without weakening fail-closed credential coverage.

Read: the owner's three live checks passed thirteen, thirteen, and nineteen of twenty-three steps.
Read: nineteen is the known normal result.
Read: the two shorter runs reported a worker turn ending without a permission request at step four.
Ran: corrupting a fake login store after launch made permission identifier checks return a refusal.
Ran: no permission event was emitted and the fake harness propagated the remote-procedure-call error into a failed turn.
Read: remote procedure call is abbreviated RPC.
Read: this is a possible path rather than a diagnosis of those live runs.
Ran: all four queue-cap tests preserve a healthy permission request until its answer.
Read: those tests cover count and byte caps with and without the redactor's explicit withholding method.
Read: neither those caps nor ordinary tool withholding generate a terminal update themselves.

## 1335. Signing out left composer drafts in the browser.

Triage (2026-11-23): reported fixed, not verified (medium confidence); kept here until someone checks. Signing out left unsent drafts in the browser. Basis: Entry text: sign-out, expiry and unconfirmed logout now clear memory and storage.

The first startup change preserved drafts across every session transition.
Sign-out, expiry, and an unconfirmed logout now clear both memory and per-tab storage.
An outage preserves the drafts.

## 1514. Worker rollback cannot remove a worktree containing a gitlink

Triage (2026-11-23): open, P2, git, medium confidence. When creating a worker fails, its worktree is left behind if it contains a submodule link, because Git refuses to remove it. Basis: packages/engine/src/project/git/index.ts:376 runs `worktree remove` without force; no cleanup policy found; entry state open.

Found in review round 1 of unit s31 on 2026-11-20.
State: open.

Git refuses `git worktree remove` without force when a worktree contains a gitlink.
A worker allocation that fails after creation can therefore leave its worktree behind.
The rollback warning asks for inspection.
Automatic cleanup still needs a safe policy that protects nested work and never forces removal blindly.

## 1537. A repository has no removal command

Triage (2026-11-23): open, P2, client api and command line, high confidence. A repository cannot be removed from the registry, so it keeps constraining the workspace folder after its last project is deleted. Basis: README.md:141 "There is currently no command to remove a repository from the registry"; no remove command found in contracts or engine.

Found in review round 1 of unit s32-workspacesetting on 2026-11-20.
State: Open.

Deleting the last project leaves its repository in the registry.
That repository and its retained registrations still constrain a changed workspace folder.
No command currently removes the repository registration.
The README now states this limit.

## 1545. "Design" names two different things in the build loop and in the project stages

Triage (2026-11-23): open, P2, documents, medium confidence. The owner decided mocks are drawn after Define, but the build loop design and default workflow still place them inside Define. Basis: Entry: build loop design and design/mock/workflows/build-loop.json still place mockups in Define; the phase name "Design and teams" is unsettled.

Found: 2026-11-20, when the owner asked whether screen design is set up in Define or in a Design phase.
State: Open. The owner decided the order on 2026-11-20; the documents and the default workflow still say otherwise.

The build loop design puts screen mockups inside phase 1, Define.
The mockups are made before the end-result page is written, and the owner reads both before answering "Build this?".
Phase 2 of the loop is "Design and teams", which means reading the code, splitting the work by domain, and setting sprints and teams.

The project stages in `design/DESIGN.md` and in the engine are Define, Design, Plan, Build, Review and Hand over.
There the Design stage is the time when a Design team draws the mocks, and "Approve mocks" moves the project to Plan.
A project in the Design stage is therefore still in the loop's Define phase.
The mock's sample project "Phone companion" shows this: its stage is Design and its phase is Define.

The owner decided on 2026-11-20: agree to the end result first, then design.
Agreement ends Define, and the mocks are drawn in the Design stage that follows.
The draft Project view in the mock now follows that order and shows the stages in its top line.
The build loop design and `design/mock/workflows/build-loop.json` still place the mockups inside Define.
The name "Design and teams" for the loop's second phase is still to be settled.

## 1546. The mock's Harnesses and Machines pages tie each account to one machine

Triage (2026-11-23): waits for the owner's decision, P2, website. Two screens and the sample data tie each account to one machine, although accounts are shared by all machines. Basis: Entry state: needs the owner's decision because it changes existing screens; engine accounts code names no machine. It lives only in a screen that is being rebuilt.

Owner ruling (2026-11-25): Leave it open. The rebuild of the website decides it, because it concerns a screen that is being redesigned.

Found: 2026-11-20, while revising the draft Usage page in `design/mock/`.
State: Open. It needs the owner's decision, because it changes existing screens.

The owner said on 2026-11-20 that accounts are signed in through the server, so every machine has the same accounts to choose from.
The mock's sample data gives every account one machine.
The mock's Harnesses page shows that machine on each account, and its Machines page lists accounts under a machine.
`docs/features.md` records a request of 2026-11-06 that says each account "has its own machine".
The engine's account code in `packages/engine/src/accounts/` names no machine.
The draft Usage page no longer shows a machine on an account.
The Harnesses page, the Machines page and the sample data are unchanged.

## 1547. `design/DESIGN.md` and the mock disagree in many places

Triage (2026-11-23): waits for the owner's decision, P2, website. The design document and the screens disagree in thirteen places, and each needs a decision on which side is right. Basis: Entry state: each item needs a decision; items were reported by researchers and not all re-checked. It lives only in a screen that is being rebuilt.

Owner ruling (2026-11-25): Leave it open. The rebuild of the website decides it, because it concerns a screen that is being redesigned.

Found: 2026-11-20, by the screen reference research in `docs/research/2026-11-20-screen-references/`.
State: Open. Each item needs a decision on which side is right.

The researchers compared `design/DESIGN.md` with the mock's code and reported the differences below.
The designer did not re-check every item.
Each research file lists its own items under "What is planned and not built".

- Sidebar: the record says the service pages are one row of icons, the selected project has a second line, and the rail keeps the owner's initials. The code has six text rows, one line for every project, and no owner in the rail.
- Top bar: the record says "Inspecting" has a search field and groups by project. The code has a flat menu.
- Home: the record says filters stay selected on return. The code forgets the search, the menus and the sort.
- First run: the record describes three pages (what it does, what was found, the New project form). The code's steps are Subscription, Repository and First project.
- New project: the record lists a "Project name" field. The code has none.
- Board: the record says a card shows a goal line and a progress bar. The code shows the goal on hover and progress as a count.
- Sprint page: the record says a sprint's status is one line under its title. The code shows a row of seven labelled facts.
- Git: the record describes a worktree rail, sync pinned at the top, a Conflicts section above Staged, "Open in Terminal", and an "All files" view. The code has a worktree menu, an integrate strip, a separate Conflicts view, and none of the other three.
- Terminal: the record says a session is renamed in place by a double click or F2. The code opens a dialog and has no F2 handler.
- Thread: the record describes "Delivery details", "Message not delivered" and "Refresh this request". The code renders none of them.
- Machines: the record has "New project here", "Over limit", Disconnect, and a second placement table. The code has none of them.
- Service settings: the record describes one scrolling page with no Save buttons. The code shows one section at a time, and several forms have Save buttons.
- Notifications: the record says recent notifications are a four-column table. The code has a list.

## 1549. Home opens one request at a time, against the owner's newer rule

Triage (2026-11-23): waits for the owner's decision, P3, website. Home lets only one request be open at a time, against the owner's newer rule that each item opens on its own. Basis: Entry state: needs the owner's decision; design/DESIGN.md still records the one-at-a-time rule. It lives only in a screen that is being rebuilt.

Owner ruling (2026-11-25): Leave it open. The rebuild of the website decides it, because it concerns a screen that is being redesigned.

Found: 2026-11-20, by the screen reference research.
State: Open. It needs the owner's decision.

`design/DESIGN.md` records "Only one request expands at a time" for Home.
The owner said on 2026-11-20, about the Project view, that each collapsible thing opens and closes on its own.
Home still closes an open request when another one is opened.

## 1551. Small inconsistencies in the mock found by the screen research

Triage (2026-11-23): open, P3, website, medium confidence. Nine small inconsistencies exist in the screens, such as differing warning thresholds, a stale label and missing search results. Basis: Entry state open; all items are in design/mock screen code or sample data. It lives only in a screen that is being rebuilt.

Found: 2026-11-20, by the screen reference research. The designer checked the first four.
State: Open.

- The context meter turns amber at 70 percent on the roster (`js/screens/messages.js`) and at 80 percent in the message box (`js/ui.js`).
- The roster's total still reads "Subscriptions in use", although the Harnesses page replaced Subscriptions.
- The Workflow tab's settings stop at six review rounds. The build loop design removed the hard limit on 2026-11-11.
- A comment in `js/screens/git.js` still calls Files "a placeholder until the file view is chosen".
- The switcher cannot find the Usage and Workflows pages, and teams are not results.
- The usage meter turns amber at 80 percent in the code and at 90 percent in `design/DESIGN.md`.
- The end result appears in two places: the Project view and the Workflow tab's End result view.
- The mock's sample data has no General channel, although the feature list says each project starts with one.
- `design/DESIGN.md` says Control B does nothing while the terminal has focus. The researcher did not find that guard in the code.

## 1553. A tooltip in the row of project views is cut off

Triage (2026-11-23): open, P3, website, medium confidence. A tooltip on a button in the row of project views is clipped to a thin dark line. Basis: Entry state open; a layout fault of the present mock screen only. It lives only in a screen that is being rebuilt.

Found: 2026-11-20, while checking the button that hides the conversation in `design/mock/`.
State: Open.

The row of project views scrolls sideways, so it clips anything that leaves its box.
A tooltip on a button in that row opens below the button and is cut to a thin dark line.
The button "Project lead" at the end of the row shows this.
The fault was there before the conversation moved to the left.

## 1555. Git and Files are too narrow beside the conversation

Triage (2026-11-23): waits for the owner's decision, P2, website. Git and Files content is very narrow beside the conversation and their lists, and the layout needs the owner's choice. Basis: Entry state: needs the owner's choice; the list was moved right on 2026-11-21 but the narrow content remains. It lives only in a screen that is being rebuilt.

Owner ruling (2026-11-25): Leave it open. The rebuild of the website decides it, because it concerns a screen that is being redesigned.

Found: 2026-11-20, by the owner, after the conversation moved to the left of every project view in `design/mock/`.
State: Open. It needs the owner's choice.

Git and Files each have their own list beside their content.
With the sidebar open, the page then has four columns: the sidebar, the conversation, the list, and the content.
On a 1440 pixel screen the diff in Git gets about 400 pixels.
On a 1280 pixel screen it gets about 295 pixels.
Both views already have a one-column layout for a phone: the list first, then one file with a back arrow.
That layout follows the width of the window today, not the width of the view.

On 2026-11-21 the owner said the width was not his main complaint.
The list sat in the middle, between the conversation and the content, and drew the eye.
The mock now puts the list of Git and Files on the far right.
The narrow content remains: the list and the conversation still take the same room.

## 1556. Smaller gaps left by the changes of 2026-11-20 in the mock

Triage (2026-11-23): open, P3, website, medium confidence. Four small gaps remain in the design: a missing paste button, limited unpinning, fixed pin order and a crowded session picker. Basis: Entry state open; all four are in design/mock screens. It lives only in a screen that is being rebuilt.

Found: 2026-11-20, while building the divider, the pins and "Paste in terminal" in `design/mock/`.
State: Open.

Another agent's thread in the conversation's column has no "Paste in terminal" button, because it still uses the older thread component.
A pinned project can only be unpinned from the open sidebar, not from its tile in the folded sidebar.
The pinned tiles cannot be put in a different order.
The session picker in the Terminal view shows a plain browser menu and crowds its row when the view is narrow.

## 1560. With its list hidden, Files has no way to open another file

Triage (2026-11-23): open, P2, website, medium confidence. With the list hidden in Files or Git, there is no way to open another file without showing the list again. Basis: Entry state open; the search box lives inside the hidden tree in design/mock. It lives only in a screen that is being rebuilt.

Found: 2026-11-21, while adding the button that hides a view's list in `design/mock/`.
State: Open.

The search box "Go to file" lives inside the tree of Files.
Hiding the list hides the search box too, so the owner must show the list again to open another file.
Git has the same gap for choosing another changed file.

## 1561. Faults the evaluation of the sprint page found

Triage (2026-11-23): waits for the owner's decision, P3, website. Of nineteen sprint page faults, three remain: a tall phone header, faint button edges and a request not naming its blocked task. Basis: Entry state: items 2, 9 and 19 are open and each needs the owner; the rest fixed on 2026-11-22, dates of item 12 excepted. It lives only in a screen that is being rebuilt.

Owner ruling (2026-11-25): Leave it open. The rebuild of the website decides it, because it concerns a screen that is being redesigned.

Found: 2026-11-21, by measuring the sprint page in `design/mock/` against the rules of the UI skills.
State: Open in part. Items 13 to 19 come from the blind review of the same day. The new layout of the sprint page, which the owner chose on 2026-11-22, fixed items 1, 3, 8, 10, 13, 14, 15, 17 and 18 in the mock. The owner asked on 2026-11-22 for all the issues to be addressed, and items 5, 6, 7, 11 and 16 were fixed that day. Item 4 was fixed the same day, after the owner said yes. Item 12 is fixed except for the dates. Items 2, 9 and 19 are open, and each needs the owner. The notes under the list say what was done.

The rules were the eight space checks, the scan and state rules of the screen-build skill, Vercel's Web Interface Guidelines, and the behaviour rules of Vercel's UI SDK.

1. **Open requests push the task list off the first screen.** With two requests the list starts at 71 percent of a 1440 by 900 window. On a phone it starts below the first screen, at 113 percent. The requests sit in the page's header, `design/mock/js/screens/project.js`, above the plan and the tasks.
2. **On a phone the header takes most of the first screen.** The task list starts at 61 to 69 percent. The facts strip alone is 143 pixels in three rows.
3. **A long sprint name is cut and cannot be read.** `design/mock/css/screens.css:216` cuts the name with an ellipsis. A name of 104 characters loses 357 pixels, and the heading has no tooltip. Wrap or cut is the owner's decision.
4. **The coloured left edge is still on other parts.** The owner had it removed from the question dock on 2026-11-20. It is still on a request block (`design/mock/css/base.css:540`), on a blocked task row (`design/mock/css/base.css:181`), on an expanded request row (`design/mock/css/screens.css:38`) and on a post of the message board (`design/mock/css/messages.css:49`).
5. **The menu says nothing to a screen reader while the arrow keys move.** `design/mock/js/ui.js:128` keeps focus on the button and marks the active item only with `data-active`. It sets no `aria-activedescendant`. The key listener at `design/mock/js/ui.js:144` is attached again after each move, so two fast presses can lose one.
6. **A dialog leaves the page behind it reachable.** `design/mock/js/ui.js:174` traps the Tab key by hand. The page behind is not marked `inert`, so a screen reader can still walk into it. The dialog sets no `overscroll-behavior`.
7. **Two requests give two buttons of the same name.** "Deny", "Details" and "Open thread" each appear twice on `/p/console/sprint/sp3`, from `design/mock/js/ui.js:458`. A screen reader user, or an agent that uses the page, cannot tell which request a button belongs to.
8. **The facts strip has uneven padding.** `design/mock/css/screens.css:221` puts the words 7 pixels from the top and 11 from the side. At some widths the last fact wraps alone onto a second row.
9. **A button's edge is too faint to count as an edge.** The border of `.btn` at `design/mock/css/base.css:46` has a contrast of 1.58 to 1 in light mode and 1.91 to 1 in dark mode. The rule for the edge of a control is 3 to 1. The label inside is readable.
10. **The plan pane takes half the page to say "No plan yet".** A sprint without a plan could open on its tasks alone.
11. **The sample contradicts the new rule.** SP-02, SP-03 and SP-04 are in progress or in review and have no plan, and In progress now needs an approved plan.
12. **Smaller gaps against the Web Interface Guidelines.** The mock sets no `touch-action: manipulation`, no tap highlight colour, no `text-wrap: balance` on a heading and no skip link. The choice of Plan or Tasks is kept in the browser and not in the address. The roadmap writes dates with the fixed locale `en-GB` at `design/mock/js/screens/project.js:146`.
13. **The plan and the tasks are two fixed columns, whichever has content.** On a sprint with a plan and no tasks, the plan reads at about 37 characters a line beside a blank column. The blind reviewer of 2026-11-21 found this.
14. **Tasks are two-line rows on a desktop.** They are 55 to 74 pixels tall beside the plan, and have no column headings. "Sprint and task pages" in `design/DESIGN.md` says tasks are one line. The number at the right end of a row has no label.
15. **The Plan and Tasks switch shows no state.** Both are on by default, and both look the same as a button that is off would.
16. **Button heights on a phone favour the wrong action.** A plain button is about 36 pixels tall and the small Accept and Deny of a request are about 28.
17. **A plan repeats the sprint's name as its own first heading.** It is the largest type on the page, about 215 pixels under the same name in the page's title.
18. **Two default values are blue.** They are the "TL;DR:" label and the "Active" pill of a task. Blue is neither the link colour nor the attention colour on this page.
19. **A request block does not name the task it blocks.** The owner matches it by reading "Blocked by a question" in the task list below.

What was done on 2026-11-22, by item:

- **Item 2 is open.** On a phone the task list starts at 40 to 53 percent. The owner said the phone is not the focus for now.
- **Item 4 is fixed.** The owner said yes on 2026-11-22. The coloured left edge is gone from a request block, from every table row, from an expanded request row and from a post of the message board. The rule for a blocked task row was the rule for every table, so the agents tables and the projects table lost the edge too. The edge is still on five parts the item did not name: a subscription row (`design/mock/css/service.css:112`), an agent row of the message board (`design/mock/css/messages.css:160`), a rail of the Usage page (`design/mock/css/usage.css:47`), a list on the Mocks page (`design/mock/css/mocks.css:82`) and a merged pull request on Workflow (`design/mock/css/workflow.css:143`). The request block's padding is 12 pixels on each side.
- **Item 5 is fixed.** The item under the arrow keys now holds the focus, so a screen reader says it. The key listener is attached once while the menu is open. Home and End work, and Tab closes the menu.
- **Item 6 is fixed.** The page behind a dialog is marked `inert`, and the dialog's body sets `overscroll-behavior`.
- **Item 7 is fixed.** Each button of a request block is described by its block's question, through `aria-describedby`. The names stay "Accept", "Deny" and "Details", because the browser journeys of the live website look for those exact names.
- **Item 9 is open.** The edge of a button comes from the approved palette in `design/lgtm.fig`. The change belongs in the design file.
- **Item 11 is fixed.** SP-01, SP-02, SP-03 and SP-04 each have an approved sample plan in `design/mock/plans/`.
- **Item 12 is fixed in part.** The mock now sets `touch-action: manipulation`, a tap highlight colour and `text-wrap: balance` on headings. The first Tab stop is "Skip to content". The open tab of a sprint is in the address. Dates still use the fixed locale `en-GB`. Following the browser's language would change how every date on every screen reads, so it waits for the owner.
- **Item 16 is fixed.** On a phone every button of a request block is 36 pixels tall.
- **Item 19 is open.** The design document says a brief shows the question, the wait and one line. Naming the blocked task adds to it, so it waits for the owner. The Questions view of issue 1567 names the blocked task and links it, so approving that view may close this item.

## 1567. The approved Questions view has open points

Triage (2026-11-23): open, P2, website, medium confidence. The approved Questions view has many open points, is not on the live website, and agents are not told to write its sections. Basis: Entry lists the open points: view not wired live, Define questions absent, no instruction for Background and Impact, several owner preferences.

Found: 2026-11-22, while building the owner's idea of a place for questions.
State: Open. The owner approved the view on 2026-11-22. The points below are still open.

The owner proposed a tab for one question on 2026-11-22. The first prototype put that tab on the sprint page. The owner answered the same day that the tab belongs beside Board, with a list of the questions and a full view of one question, and that a question then has no expanded view. The tab on the sprint page was taken out.

The mock now has a Questions view. It is the third view in a project's row of views, and its tab counts the questions that wait. The middle holds one question as a page to read. The page is a report to skim. The question stands alone at the top. A block of facts follows: who asked, what it blocks, how long it has waited, and "Open thread". Ruled sections follow: "Background" and "Impact" as short points. The answers come last, with the agent's recommended answer first and marked, each with a "Choose" button, and then "Your own answer". The owner asked for this order on 2026-11-22: no Accept button and no recommendation at the top. A first build ended with "Before it asked", the last messages of the asking agent. The owner had it removed the same day, because the list on the right already shows the questions over time. The list of the project's questions is on the far right, in the groups Waiting and Answered, and the list's button hides it. The addresses are `/p/console/questions` and `/p/console/questions/q-open`.

A question's card no longer opens a report in place. Its Details opens the question in the Questions view, and so does Deny, with "Your own answer" focused. This holds for a card in an agent's thread and on the sprint page. In the lead's conversation, a question above the message box has Details in place of "Why it matters" and "Open thread".

The owner approved the view on 2026-11-22, and `design/DESIGN.md` has its rules under "The Questions view". These points are open:

- Approvals are in the view for now, since the owner's yes of 2026-11-22. He said that an approval is an agent's action and not a question, and that it needs a better design of its own. The tab still reads "Questions" although it lists and counts approvals. The owner said on 2026-11-22 not to rename it, because approvals will get a home of their own later.
- An approval's page lists four decisions, each with "Choose". On a card the same four are two buttons, each with a menu. On the page the one-time Allow reads "Allow once", and on a card it reads "Allow".
- A row of Home that is a question or an approval now opens the Questions view. It can no longer be answered on Home. A merge and a failed start still open in place, so Home's rows behave in two ways.
- The questions of the Define phase are not in the list. A project in Define shows "No questions" in the view while the bar above says that questions are open.
- The page leaves out the agent's own wording of the question when the question has a report, because the report says it again. A question with no report shows that wording as its "Background".
- A long answer wraps in the list and is not cut. The owner may prefer it cut to two lines.
- The live website does not have the view. A question's card there still opens its details in place, until builders wire the view.
- In an answered row of the list, the answer stands beside the picture of the agent that asked. It reads as if the agent gave the answer. The owner's picture or a check mark would say it right.
- The two groups of the list run in opposite directions of time. Waiting starts with the longest wait. Answered starts with the newest answer.
- The question page shows "Background" and "Impact" as short points, one claim each. An agent must write them that way. Nothing tells an agent to yet, so a real question would arrive as paragraphs.
- Every answer on the page has an outlined "Choose" button, as the design document says of a request's buttons. The layer rules of the screen-build skill want one filled button in a row of actions.

The blind review of 2026-11-22 added these points. Its table is in `design/builds/questions-view.md`.

- The answers are the last thing on a tall page. With a long question and three answers, "Your own answer" is below the fold at 1440 by 900. The owner asked for the answers at the end.
- A row of the list is 54 pixels high. The design document allows 46 for a record. The asking agent's picture sets the height of the second line.
- An answered question shows an age in the list, such as "4 hr 56 min", and a clock time on its page, such as "16:33".
- Blue marks every "[1]". Green marks "Recommended" and "Your answer", which cannot be pressed, and green is also the colour of a link.
- A reference under "References" is plain text. It does not open the file.
- At 1920 each "Choose" stands far from its answer, and the lower part of both panes is empty.
- On a phone the question's page edge is 13 pixels and the list's is 17. The word "Questions" shows three times above the question.

## 1569. The blind review of the row of views and the stage line found fifteen faults

Triage (2026-11-23): waits for the owner's decision, P2, website. A blind review of the bars above a project found fifteen faults; several were settled, and the rest need the owner's yes. Basis: Entry: findings 1, 3, 4, 7, 8, 10, 11, 14, 15 open plus new points after the stage line removal; both bars are approved screens. It lives only in a screen that is being rebuilt.

Owner ruling (2026-11-25): Leave it open. The rebuild of the website decides it, because it concerns a screen that is being redesigned.

Found: 2026-11-22, by a blind review the owner asked for.
State: Open. Both bars are approved screens, so each change needs the owner's yes.

The owner asked on 2026-11-22 for a review of the two bars under the top bar of a project: the row of views, and the stage line under it. A fresh reviewer was sent nineteen pictures of them, across six views, the widths 1440, 1920, 1100 and 390, dark mode, and three projects in different stages. It read the design document. It did not see the source. Its verdict was "no", with no blocker, eight findings labelled major and seven labelled minor. Nothing was changed.

The findings labelled major:

1. Three amber counts sit in three stacked rows: 7 on the bell, 2 on the Questions tab, and "4 requests" in the stage line. They share one colour and one shape, and none names what it counts. The project's 4 is also in the sidebar, on the Project lead's row, and in "Waiting on 4 answers", in three wordings.
2. Nothing in the stage line shows what can be pressed. The done stages look like unselected tabs, so the line reads as a second row of tabs with "Build" chosen. "4 requests" is drawn like a label, although it opens the waiting decisions.
3. The stage line and the board's own line disagree. For the project "Phone companion" the stage line marks Design, and the board's line 40 pixels below reads "Define · Phase 1 of 8". The stage line has six stages, and the board's line counts eight phases.
4. The conversation button and the list button are tinted green while their panel shows, which is their normal state. The tint is the same as the current stage's. The current view, which the owner needs most, has only dark text and a thin underline.
5. Five ruled rows and about 198 pixels stand above the first line of a diff in Git. The stage line takes 36 of those pixels on every view for one stage and one count, and more than half of its width is empty.
6. At 1100 pixels the word "Board" shows three times in three stacked rows. "Current" is drawn four ways within 120 pixels: an underline, a green pill, and two white raised segments. The conversation's control changes its bar, its end and its shape between 1440 and 1100.
7. The tabs move between projects. Without a count on Questions, every later tab sits 26 pixels to the left. Without Mocks, Agents to Settings sit 64 pixels to the left. Answering the last question would move seven tabs under the pointer. The design document says the tab row stays still.
8. The tabs sit over the wrong column. They span 325 to 1003 pixels, and the pane they change starts at 758. The underlined "Board" stands above the conversation.

The findings labelled minor:

9. "Review" and "Hand over" in the stage line have a contrast of about 3.65 to 1 in light mode. The design document asks for 4.5 to 1.
10. A project with no Mocks tab shows Design with the check of a finished stage. It does not say whether the stage was done or skipped.
11. The left and right ends of the three bars share no line. On the left, six elements start at six places between 276 and 325 pixels. On the right, three end at 1419.5, 1424 and 1428.
12. A dash in the stage line sits 12.5 pixels after the stage before it and 8 to 9.5 pixels before the next.
13. At 1100 pixels "4 requests" starts at 838 on Board and at 856 on Git, because the switch beside it is as wide as the view's name.
14. On a phone "Mock" is cut at the screen's edge with no fade, and the stage line shows only "Build". The "Inspecting" line of the design document is absent.
15. The tab reads "Settings" and the design document's Names table says "Project settings". The first tab reads "End result" and the design document also calls it "the Project tab". The speech-bubble icon at the left end can read as "open chat".

The reviewer also found a gap in the pictures. The worst-case data changes nothing in the two bars, so a long project name, a long branch name and a count of three digits were not judged.

### The stage line was removed on 2026-11-22

The owner said yes on 2026-11-22 to removing the stage line as a row. The stage is now one word at the right end of the row of views, and it opens the list of the six stages. The view below starts 36 pixels higher.

- Findings 2, 5 and 12 are settled. Nothing in the row looks like a second row of tabs, the row is gone, and the dashes are gone.
- Finding 9 is settled. A later stage in the list has the muted colour, not the faint one.
- Finding 13 is settled above 1100 pixels. The stage sits at one place on every view.
- Finding 6 is settled. The owner's window is 1100 pixels or narrower, and he saw the stage on a third line there. That line is gone at every width. The conversation button at the left end of the row switches between the conversation and the view.
- Finding 1 is open. The count of requests still stands in the row, before the stage. Below 1280 pixels it leaves the row.
- Finding 3 is open. The stage has six values, and the board's own line still counts eight phases.
- Finding 10 is open. A skipped Design stage still has the check of a finished one, now in the list.
- Findings 4, 7, 8, 11, 14 and 15 are open and unchanged.

Two new points came with the change.

- The list of stages uses the menu part, with the list in the menu's head and no items. A screen reader hears a menu with nothing to choose. A builder should give it the part for a plain pop-up.
- Below 1280 pixels the count of requests is not in the row. With the conversation hidden, only the Questions tab and the bell then say that something waits.
- Below about 1140 pixels the tabs of the Agent console do not all fit beside the stage. They scroll under it. At 1000 pixels two tabs are out of sight until the row scrolls. The stage takes 77 of those pixels.
- On a narrow screen the switch between the conversation and the view is an icon with no word. The two worded buttons it replaced were easier to find.
- On a phone the stage is not shown at all.
- A tab that scrolls under the conversation button is cut with no fade.

## 1570. The space checks find three older faults in the lead's conversation

Triage (2026-11-23): open, P3, website, medium confidence. Space checks found large empty areas under the lead's conversation and an uneven margin on one document. Basis: Entry state open; three layout measurements at 1440 pixels on design/mock pages. It lives only in a screen that is being rebuilt.

Found: 2026-11-22, while measuring the waiting decisions above the message box.
State: Open.

The space checks were run on three pages at 1440 pixels. They found three faults. The same three show on the commit before the alignment change, so the change did not cause them.

1. On the Board of the Agent console, 308 pixels are empty under the last message of the lead's conversation, in a pane 653 pixels tall.
2. With worst-case data the same pane has 182 empty pixels, in a pane 568 pixels tall.
3. In the Standing permission rules project, the document beside the conversation starts 11.6 pixels from the top and 20 pixels from the left.

## 1572. The owner's review of the website on 2026-11-23

Triage (2026-11-23): waits for the owner's decision, P2, website. The owner's review of every screen left eleven questions awaiting his answers and eight blind review findings open in the new port. Basis: Entry: first list done in design/mock-vite; second list waits for the owner's answers; table in design/builds/review-2026-11-23.md.

Owner ruling (2026-11-25): Leave it open. The rebuild of the website decides it, because it concerns a screen that is being redesigned.

Found: 2026-11-23, by the owner, who read every screen of the mock.
State: Open. The first list is done in the port, `design/mock-vite/`. The second list waits for the owner's answers.

The owner said that nothing in the mock is frozen for this review. All changes are in the port only. The older mock in `design/mock/` and the live website do not have them.

Done in the port:

1. A project opens on the Board. The End result was the first view before.
2. The row of views no longer repeats the count of requests. The Questions tab carries the count.
3. The button that shows and hides the conversation is named "Project lead".
4. The End result is a document. Each statement is one line with its state as a word. The "Needs you" list became one button that opens Questions. A statement names the question that waits on it.
5. A waiting decision above the message box has two lines: the question, then its kind, its asker and its wait. A button beside the fold opens the question in Questions.
6. The separators between waiting decisions are brighter in dark mode.
7. A question's answers are radio buttons, or checkboxes when more than one may be chosen, with one "Send answer" button.
8. "Open thread" is named "Discuss", and it sits beside the asker's name.
9. A reference on a question's page is a link to its file.
10. An approval has two buttons, "Allow" and "Deny". Each has an arrow that offers the lasting answer. No sentence explains them.
11. The question page had three layouts behind a switch. The owner chose on 2026-11-23: the order of the report with the one-line header. The switch is removed.
12. A sprint's lane is one button at the top of its rail. Its menu moves the sprint. The words "Next lane" and "Force to" are gone.
13. A move that stops a working team asks first. The dialog offers "Safe shutdown" and "Terminate".
14. A fix sprint's label has its own column in Workflow, and the columns have space between them.
15. The agents under Waiting and Working keep one width for the name, so the activities start on one line.
16. A review round is a small bar chart. Each reviewer has a bar, a colour and its points. The round's total is under the bars, and everything is centred.
17. A round's findings are rows of two lines: what was found, then its number, its statement and its reviewer.
18. Workflow has no End result tab. The project's own End result view replaces it.
19. The workflow's settings are a page of the project's Settings.
20. A screen's picture in Mocks is whole, and it no longer touches the next one. Its note sits under its name.
21. The preview of the request block on the Components tab is as tall as the other previews.

Open, and each needs the owner's answer before it is drawn:

1. Home. The owner wants a talk about what "Needs attention" is for, and less clutter.
2. The three controls at the top right: "Live", the bell and Home. The owner says all three can be given another job.
3. The two top bars. The branch menu is out of place.
4. The stage. It is too far from the eye at the right end of the row of views. Drawn on 2026-11-23: the Status tab carries the stage, and the control at the right end is gone. It waits for the owner's look.
5. The sidebar. The plus beside "Repositories" adds a project, not a repository. A project needs its own button, and repositories need their own place.
6. The End result. The owner asked whether it should have a short form and a detailed form.
7. The Phases tab of Workflow. It cannot be skimmed within a second. The owner asked what brings a person to this view at all. The owner answered on 2026-11-23 that it is a status page about agents, not about tasks. Drawn the same day: the view is named Status, its first tab is Now, the phases are one strip, and the agents come first. It waits for the owner's look. The owner also suggested a new layout for the command center, and that is not drawn.
8. The Test runs tab of Workflow. The owner gave no change for it at first. The owner decided on 2026-11-23 to reuse the workflow elsewhere and to replace the tests with it. Drawn on 2026-11-23: it is a view of its own named Actions, after Status in the row of views. A run names its workflow file, and a Build action stands beside the test ones. It waits for the owner's look.
9. The Agents view. The owner set it aside. The owner decided on 2026-11-23 that the tab becomes the message board. Drawn the same day, with a page for one agent beside its conversation. Issue 1593 lists what the Agents view held that has no place now.
10. The Design view. A project may change the design too, so the view may belong in a project, where it could clash with Mocks.
11. Where approvals live. They are in Questions for now.

A blind review of the changed screens ran on 2026-11-23. Its table is in `design/builds/review-2026-11-23.md`. These findings stay open:

1. Test runs cuts its step names, its log lines and its run titles while the conversation is open. A "Jobs" column holds one item, and a run's state is an icon with no word. Fixed in part on 2026-11-23: the jobs are one row above the steps when the run is narrow, so no step is cut. A run's title in the list is still cut, and a run's state in the list is still an icon.
2. The deciding control of a question and of an approval is below the fold in the "Report" layout. At 1000 by 680 an approval's "Allow" and "Deny" are out of sight.
3. A state is a pill in some places and a word in others: "Approved" in Mocks, "Being scored" in Review rounds.
4. The sprint's tabs are underlined, and the tabs of Workflow, Mocks and Settings are filled.
5. Mocks says "Approved" in its status line and again on every row.
6. A long answer in the list of Questions is cut after two lines.
7. Two rows of the workflow's settings are facts that cannot be changed, and they look like settings.
8. "Stage" in the row of views and "Phase" in Workflow name one thing. Since 2026-11-23 the Status tab shows the stage, of six, and the strip under it shows the phase, of eight. The two lists are still two.

Three points are about the port's own code.

- The switch between the three layouts of a question was a prototype control. It was removed on 2026-11-23, when the owner chose.
- The colours of the three reviewers are three new tokens, `--color-series-1` to `--color-series-3`. The design document does not name them yet.
- The sample data gives each finding to one of three reviewers in turn. The engine does not record which reviewer made a finding.

## 1573. The feature list holds the usage page twice

Triage (2026-11-23): open, P3, documents, high confidence. The feature list holds two entries for the same usage page idea, and they should be merged into one. Basis: docs/features.md:1919 "A usage page for every connected harness and account" and :2098 "A Usage page for every harness account".

Found: 2026-11-23, while merging `master` into `area/define-redesign`.
State: Open.

`docs/features.md` has two entries for one idea, both from 2026-11-20.
"A usage page for every connected harness and account" came from `master`, and it is short.
"A Usage page for every harness account" came from the Define redesign branch, and it holds the owner's words and the open points.
They should become one entry.

## 1592. The row of views was longer than a window of 1000 pixels

Found: 2026-11-23, in the design of the port.
State: fixed in 4dc13155.

The row held eleven names after Actions became a view, and at 1000 pixels it ended inside the seventh.
The owner said which views are opened often, and three left the row.
End result shows only while a project is in Define, and the board has its place after that.
The message board is a tab of Status.
The terminal is a panel under the view.
The row now holds eight names, and all eight fit a window of 1000 pixels.

## 1593. Facts of the old Agents view have no place in the port

Found: 2026-11-23, when the Agents tab became the message board.
State: open.

The Agents view listed every agent of a project in lanes or in a table.
The Status view lists the agents now, and an agent has its own page beside its conversation.
These facts and controls were only in the Agents view, and the port's mock shows them nowhere now:

1. The tokens the project has used so far, and its count of turns.
2. The subscriptions in use, each with its share used.
3. The count "May be stuck", for agents with no output for ten minutes, and the warning on such an agent's row.
4. The tokens of one agent. Its page shows context and turns, not tokens.
5. The buttons on an agent's row to message it and to stop it. The conversation of an agent still has "Stop agent" where the owner may write to it.
6. The filter by team, and the choice between lanes and a table.

The live mode of the port still has the Agents tab, because its message board is a separate tab there.

One more point is about the agent's page.
In a window under 1100 pixels only one half shows, and the page half does not name the agent. The top bar's path names it, and the path is cut at that width.

A second point is about the agent's page.
With the conversation open at 1440 pixels, the task table is wider than the page. Its Points column is out of sight, and the last owner's name is cut.
The sprint page stacks its task rows at that width, and this page does not.

A third point is about what a worker changed.
A commit on the agent's page opens the Git view, not that commit.
An agent that writes in its team's worktree shows only the changed files that its task names, so a file it changed outside its task is not shown.

## 1594. Open points after the row of views was shortened

Found: 2026-11-23, in the design of the port.
State: open. Item 1 is fixed in 8de408af.

1. The statements of the End result are not on the board. The owner expected them there. Answered on 2026-11-23: a sprint's page lists the statements it delivers, and the End result is a tab of Status after Define. Both are drawn. The owner will have the End result tab redesigned later. In the sample data only four sprints name their statements.
2. The terminal and a change of project. The owner said this needs a discussion. In the port the panel stays open and shows the sessions of the project that is now open.
3. The terminal outside a project. The sidebar's item switches the panel on, and nothing shows until a project is open.
4. The layout of Status. The owner liked the earlier version too: the phases as a vertical line on the left and the facts on the right. The port keeps the strip across the top. Both are not drawn side by side.
5. Mocks and Design. The owner said both are needed and that the mocks will be redone. Whether they become one view is not decided.
6. Files. The owner opens it rarely and still wants it. It stays in the row.
7. A window under 1100 pixels has no button for the conversation with a name. It is an icon, as before.

## 1595. The addresses of the port were checked, and some are still wrong

Found: 2026-11-23, when the owner reported that the back link of a task opened the sprint's Requests tab, and asked for a check of the addresses.
State: open. Seven faults are fixed in 89dbc84e and 3ab7f9da, and seven are open.
Where: `design/mock-vite/src/app.tsx` and `design/mock-vite/src/screens/project.tsx`. The live website has its own addresses and was not checked.
Fifty addresses were opened in a browser, and each one's marked view, marked tab, title and back link were read.

These faults are fixed in the port.

1. The back link of a task opened the sprint's Requests tab. A task now opens inside the Tasks tab of its sprint, so there is no back link.
2. Every page had the same title in the browser's tab and history, "LGTM Studio". A project's page now names itself.
3. Five pages had two addresses: Actions, Status, the End result after Define, the board with the terminal, and a task. Each old address now moves to the one address of its page.
4. A wrong address inside a project showed the board, and a wrong address outside a project showed Home. Both now say "This page does not exist".
5. The board's address in a project that is in Define showed an empty board with no tab marked. It now moves to the End result.
6. The back arrow of an agent's conversation always opened the End result. It now returns to the page the owner came from.
7. The words in the addresses were not the words on the screen. The owner agreed to a rename on 2026-11-23. Status is `status`, the End result is `end-result`, the Message board is `message-board`, and a conversation is `conversation`. The four older words move to the new ones. A check of 648 links on nineteen pages found no old word.

These faults are open.

1. The live website still uses the older words. Its addresses are the builders' work.
2. The End result has one address, and it means two places. In Define it is the first view of the row, and after Define it is a tab of Status.
3. A wrong tab name on a sprint's address opens the first tab, and the address stays wrong.
4. A conversation's address with an agent that does not exist shows the board with the lead's conversation, and says nothing.
5. The team page marks no view in the row.
6. Pages outside a project still have the title "LGTM Studio".
7. A list's filter, a Status phase that is open, and the terminal panel are not in the address, so a link cannot open them.

## 1613. Most of the website's records are not in the contract yet

Found: 2026-11-23, when the owner split the product into a website, a server and a client.
State: open.
Where: `src/frontend/`, `src/contracts/` and `src/mock-server/`.

What happens: the website reads only the session and the machines from a server. Every other record is sample data that the page makes itself and changes in the browser's memory.
What should happen: the website holds no sample data. Every record comes from the server through the contract, and every change is a call.
Why it matters: the owner cannot write the server in Go against the contract until the contract covers what the website does.

The records still inside the page, in the order they should move:

1. Harnesses and their accounts. They belong to a machine, so they follow the machines.
2. Repositories and projects, with creating, renaming and archiving a project.
3. Teams and agents, with stopping and resuming an agent.
4. Questions and approvals, with their answers. Home and the Questions view read them.
5. An agent's conversation, with sending a message. This is the largest stream.
6. The board: epics, sprints and tasks.
7. The End result and Define.
8. Status and review rounds, Actions, and the message board.
9. Git, Files and the terminal.
10. Mocks and Design, notifications, usage, and the settings of the service and of a project.

The port has 395 places that ask `live.on`. They belong to the older live website, for the engine in `packages/`. Each one leaves when its records move.

Open points for the owner:

1. An address with no scheme is `https`, unless it is this computer or port 80. A server on the local network over `http` must be typed with `http://`. The website connects to it, and then blocks the sign-in, because the owner's rule is "HTTPS or loopback". The rule covers both the page's address and the server's address. The owner had HTTPS turned on for the development server on 2026-11-23, with a certificate it signs itself. A browser on another computer signs in at `https://<address>:4179/` with the server address `/`. From that HTTPS page, the address `:4180` fails, because the mock server speaks `http` only.
2. The session is a cookie with `SameSite=Strict`. A website on another site than its server cannot send it. A website and a server on one host with two ports can. A website whose host passes the calls on to the server can too, and the address `/` does that since 2026-11-23. A hosted website for many servers needs another answer.
3. `ReconnectClient` asks the server to call an offline client. A client that dials the server cannot be called. The call may have to go.
4. The Machines page shows the roles "Master" and "Worker". The contract has no roles: one client runs on the server's machine, and the page shows that one as "Master".
5. A client's name may repeat the name of a client that waits for approval. The mock server allows it.

Open points in the code:

1. The website still reads the fonts, CodeMirror, the plans and the default workflow from `design/mock/`.
2. The user interface parts are not a package of their own. `src/frontend/src/ui.tsx` imports the store and the actions, so it cannot be used alone yet.
3. Removing a machine also removes its subscriptions and stops its agents. The page does that itself, because those records are not on the server yet.
4. The mock's menu of preview states sets the session in the page only. The server does not know.
5. No test covers the address rules, the mock server or the contract. The owner asked for no tests during design.
6. The older documents and the hand-over files in `design/builds/` still say `design/mock-vite/`.

## 1614. Open points of the Map view

Found: 2026-11-23, when the Map view was drawn in the website at the owner's request.
State: open.
Where: `src/frontend/src/screens/map.tsx`, `src/contracts/proto/lgtm/v1/map.proto` and `src/mock-server/`.

What happens: the Map view works against the mock server only.
What should happen: the view reads the map of the project's own checkout from the real server.
Why it matters: the owner sees a sample map, not the map of the project that is open.

Open points:

1. The sample map is the map of a private repository. The mock server reads it from that repository's folder by a path in `LGTM_MOCK_MAP`. It is not in this repository, because it describes another product's code. With no path, the view shows a placeholder page. This repository has no map of its own yet.
2. The live website hides the Map view. The engine already has `project.map`, `project.map.open` and `project.map.release`. Joining them to this view is builders' work.
3. The real server must serve the page from a separate hostname, as `SECURITY.md` says. The mock server serves it from its own address with a sandbox only.
4. Floorplan's page has its own "Ask" bar. It cannot work inside the frame, and it says "Asking is unavailable". The conversation with the project lead is beside the map. Hiding the bar would mean changing the page.
5. "Build map" and "Update map" leave no line in the project lead's conversation. In the real product an agent does the work, and the owner should see it there.
6. The line says when the map was built. It cannot say whether the map still matches the code.
7. The row of views now has nine entries on a project with mocks. Issue 1592 is about that row's length.
8. The website has no map icon. The empty state uses the network icon. The icon list is generated from `third_party/lucide/`.
9. The view was checked at 1440 and 1000 pixels in dark and light, in Chromium only. No blind review and no space checks were run.

## 1615. What the Actions view does not have yet, measured against GitHub

Found: 2026-11-23, when the Actions view got a rail of its actions, with GitHub's Actions tab as the yardstick.
State: open.
Where: `src/frontend/src/screens/workflow.tsx`, the part named `Runs`, and `src/frontend/src/actions-data.ts`.

What happens: the view lists the runs and the actions, and it opens an action's file. It leaves out several things GitHub has.
What should happen: the owner decides which of them this product needs.
Why it matters: the owner named GitHub as the yardstick.

The yardstick was GitHub's layout as I know it. Mobbin has no picture of GitHub's Actions tab, and no page of GitHub was read for this change.

Not drawn:

1. Filters by status, branch, event and who started the run. The view filters by action only.
2. Pages of runs. The list shows every run. A project with hundreds of runs needs pages or a "Load more".
3. Stopping a run, and running only the failed jobs again.
4. Turning an action off.
5. A summary of a run: the drawing of its jobs, its notes and the files it left.
6. GitHub's management pages: caches, runners and usage. Machines and Usage in the sidebar cover part of this.

Open points:

1. With the conversation open on a screen 1440 pixels wide, the list of runs is 208 pixels wide. A run's title takes two lines there, and a longer title is cut after the second line.
2. The sample has the same four actions for every repository.
3. The actions and their runs are still sample data inside the page. They are item 8 of issue 1613.
4. No blind review and no space checks were run on this view.

## 1616. Several views forget their choice when Back returns to them

Found: 2026-11-23, when a view's own header got a Back button.
State: open.
Where: `design/flows.md`; `src/frontend/src/lib.tsx`, the part named "where the owner came from"; `Back` in `src/frontend/src/ui.tsx`.

What happens: Back shows on every screen that `design/flows.md` marks for it, after the owner followed a link to get there. It returns to the address they came from. A view that keeps its choice in the page, not in the address, opens at its start.
What should happen: a view opens as the owner left it.
Why it matters: the owner asked that Back takes them to where they came from.

Views that open as they were left: Files (the open file), a sprint (its tab and its task), one question, Actions (the chosen action and the open run).

Views that forget, found by reading the code and not by trying each one:

1. Status: the chosen phase, and on Review rounds the chosen round and its filter.
2. The message board: the search text and its filters.
3. The board: the search text and the chosen epic.
4. Mocks: the open item and the filter of the data.
5. Git: the open file and the open commit. Back from Git to a file works. Back to Git opens its first file.
6. No view returns to where it was scrolled.

Open points of the button itself:

1. A task opened from its own sprint shows the arrow to the board, not Back. The task has a Close button that shows every task again.
2. On a screen 1000 pixels wide, Back in the Git bar leaves less room for the name of the worktree's owner, which is cut.
3. The Git view with no worktrees has no Back. The end result of a project in Define has none either.
4. Back on Review rounds and on one screen of the mocks is built and cannot show today, because no link from another view opens them.
5. A phone has no Back in the file header or above a question. That place holds the arrow to the list.
6. On a wide screen a file chosen in the tree takes the place of the open file in the browser's history. The browser's own Back no longer steps through the files.
7. A move counts as a link when the address changes within one second of a click outside the standing lists of places. A move that a screen makes later than that shows no Back.
8. A move from the search of projects and agents by the keyboard shows no Back.
9. The older layout in the same code, used when the live engine is on, was not checked.
10. All twenty-one flows in `design/flows.md` were walked by hand-written scripts, in Chromium only. No test in the repository covers any of them, and no blind review was run.

## 1617. What the project's Settings does not have yet, after its rework

Found: 2026-11-23, in the owner's review of the views of a project.
State: open. The rework is built in the website and the mock server. The points below remain.
Where: `ProjectSettings` in `src/frontend/src/screens/service.tsx`; `Settings` in `src/frontend/src/screens/workflow.tsx`; `PreviewSettings` in `src/frontend/src/screens/browser.tsx`; `design/builds/project-settings.md`.

What happened: the owner wanted the project settings page reworked, and asked for a critique and an overhaul. An independent reviewer scored the old page 19 of 40. Settings now has four short pages, and `design/builds/project-settings.md` records what changed and why.

What remains:

- An assignment that waits for the owner's approval shows only as a dot on the Settings tab and on its Agents page. The reviewer's advice was to raise it as a question in the Questions view. That is not built.
- "Delete team" is still in Settings, as an icon. The reviewer's advice was to move it to the team's own page.
- The Workflow page names the workflow, "Build loop", as a link to the Workflows page. A project cannot choose another workflow here.
- A project has no settings for its own notifications or for a limit on its usage. The reviewer looked for both.
- The previews come through the contract. Every other setting on these pages is still sample data in the page, as issue 1613 records.
- A preview's command runs on the owner's machine, and the Previews page lets the website set it. Issue 1618 records the rule the real server needs.
- A preview has no worktree of its own. It runs in the project's worktree.
- The older layout, used when the live engine is on, shows General and Agents as one page. It was not opened in a browser after this change.
- At 1000 by 680 three of the four pages scroll, by 40 to 80 pixels.
- The pages were not tried with worst-case data, and the space checks were not run.

Fixed in the same change: the sample data named the real owner's account in the address of the sample repository, in `src/frontend/src/data.ts` and `src/frontend/src/screens/design.tsx`. It names the sample owner now.

Reviewed on 2026-11-23, after the build: one blind reviewer, the space checks and the scripted access checks. `design/builds/project-settings.md` lists each finding and its answer. The reviewer's blocker was real: the port field of a preview was 22 pixels wide and showed half a digit. It is fixed. Left open from that review:

- A row's help covers the row under it while it is open.
- The select beside "Use for Plan, Build, Review and Test" has no visible name.
- "Need-to-know", "Remove agent credits" and "Stuck at" are the product's own words, explained only in the row's help.
- A control that is off, such as "Delete project", gives its reason only as hover text.
- The Previews page is mostly empty, and the General page is a third empty, at 1440 by 900.

## 1618. The Browser page shows a product only when the product works without an origin of its own

Found: 2026-11-23, when the Browser page of the Design view was built.
State: open. The page works on the mock server's sample page.
Where: `src/contracts/proto/lgtm/v1/preview.proto`; `src/mock-server/src/engine.ts` and `serve.ts`; `src/frontend/src/screens/browser.tsx`.

What happens: the product's pages are code that agents wrote, so the website shows them in a frame with `sandbox="allow-scripts allow-forms allow-popups"`. The frame has no origin. That keeps the product's code away from the owner's session. It also means a product cannot use cookies, `localStorage` or a service worker there, and many real products need one of them to start.

What a real server must do before this limit can go:

- Serve each preview from a hostname of its own, apart from the website's, as `SECURITY.md` requires for a codebase map. Only then may the frame have `allow-same-origin`.
- Pass on every path of the product, with its scripts, its styles and its pictures. The mock server answers one address with one page.
- Pass on the WebSocket that a development server uses to reload the page.
- End every open address of a preview when the preview stops. The mock server does this.

Other open points of the page:

- A preview's command runs on the owner's machine. Starting one from the website is the same power as running a command, so the real server needs a rule for which commands a preview may have.
- The sizes are Phone, Tablet and Full. A size cannot be turned on its side, and no size can be typed.
- The page was not tried with a real product, with a game, or with an Expo web build.
- Reload opens a new address and loads the product's first page. It does not reload the page the owner had moved to inside the product.
- The row of pages of Design has seven entries. At 1000 pixels they fit with 0 pixels to spare in the sample, so a longer count or one more page makes the row scroll.
- A link from Status into Design (flow F-25 in `design/flows.md`) was not walked in a browser.

Added on 2026-11-23: the Browser page has a "Pick an element" button. It turns on and off, and it picks nothing. The picker needs a browser extension, as `docs/research/2026-11-23-element-picker-and-browser.md` records. The owner also asked for the Browser page to load a plain address, with no command. That is not built, and the Previews page of Settings still holds a command.

## 1619. The shell fails five access checks on every page

Found: 2026-11-23, by the scripted access checks of the design plugin, run on seven pages of the website.
State: open. Three findings of the same run are fixed, and they are listed at the end.
Where: `src/frontend/src/app.tsx`, `src/frontend/src/ui.tsx`, `src/frontend/src/css/base.css`, `src/frontend/src/screens/files.tsx`.

What happened: the check runs axe-core, walks the page with the Tab key, and applies the text spacing of the Web Content Accessibility Guidelines (WCAG). These failures are in the parts around every view, so every page reports them.

- **The row of views is a list of tabs that holds other things (WCAG 1.3.1).** `.tabrow` has the role `tablist`, and it also holds the "Project lead" button. The views are links, so the row is navigation: a `nav` with `aria-current` on the open view.
- **Faint text is below the contrast bar (WCAG 1.4.3).** The faint colour on the raised surface measures 4.19 to 1 in the dark theme, and the bar is 4.5 to 1. It shows in the head of the chat column and in the context meter, at 11 and 12 pixels.
- **Three menus of the message box have a name that leaves out their words (WCAG 2.5.3).** The buttons are named "Subscription", "Model" and "Effort", and they show "Claude Code · Max", "Opus 5.5" and "High".
- **The file editor holds the Tab key (WCAG 2.1.2).** Tab indents inside the editor, so the keyboard cannot leave it with Tab. The editor's focus ring also changes too few pixels to be seen (WCAG 2.4.7).
- **Seven labels are cut off under the WCAG text spacing (WCAG 1.4.12).** They are in the sidebar and in the row of views.
- **The folder of a worktree is cut off in the side of Files.** The space check reports it. The end of the path shows, and the whole path is hover text only.

Not tested by the script, and not tested by hand: a screen reader, status messages (WCAG 4.1.3), content on hover (WCAG 1.4.13), forced colours, and the keyboard beyond the Tab walk.

Fixed in the same change: a sidebar link said "pressed" where a link is "current"; the "Add a task or a file" button had no name; the pickers of Browser and Files had a name that left out their words; the help mark in a table's header stayed invisible when the keyboard reached it; the "Skip to content" link slid in over 120 milliseconds and now shows at once.

## 1620. What the blind review of the Design view left open

Found: 2026-11-23, by a blind reviewer who read twenty pictures of the Design view, Files and Git.
State: open. Four findings are fixed, and they are listed at the end.
Where: `src/frontend/src/screens/mocks.tsx`, `src/frontend/src/screens/browser.tsx`, `src/frontend/src/screens/map.tsx`, `src/frontend/src/screens/design.tsx`.

What remains:

- **"Open in a new tab" does not show on sample data.** The Browser page and the Architecture page show it only against a server, because a sample page has no address that a new tab can open.
- **One kind of picker has three looks.** Git has a bordered select, Browser has bold text with no border, and Files has code text with its arrow at the far right.
- **"Approved" is a green pill on every row of Screens,** and once more in the line above the table. It is the usual state.
- **"Request changes" does not say on what,** on a Screens page where every screen is approved.
- **The Design file opens at 20 percent in a narrow pane.** The frames are too small to read until the owner zooms.
- **The name of the design file is cut off** in the bar, in a pane of 680 pixels.
- **The line beside Generate is empty while Commit is off.** The text "Write a message first" was removed at the owner's request on 2026-11-23, so this stays.
- **The icon button of the Architecture page has no word.** Its hover text says "Focus on the diagram".
- The reviewer named colour pairs to measure. Only the faint text was measured, in issue 1619.

Fixed in the same change: the Design file opened with its first column of frames cut off, because the framed sign-in screen took the focus and the browser scrolled to it; the row of pages cut "Architecture" when Back stood in it, and Back now gives up its word in a tight row; at 320 pixels the open page was out of sight in the row, and the row now scrolls to it; the worktree menu said "Assigned" where the other rows name a machine.

## 1621. What the command centers and the repository's view leave open

Found on 2026-11-23, while the command centers and the repository's view were drawn in `src/frontend/`.
The owner chose the grid for both on 2026-11-24, and the other layouts were removed.
Three points were closed in the same change: the scripted access checks were run, the worst-case data was tried, and a blind review was done.
What is left is not fixed.

1. **Some numbers are made up.** The tasks finished on each day, the tokens on each day, the sprints merged in each week and the full runs in each week come from the id of the project or the repository. They are not records. They are not in the contract, and neither are the plan of a repository and the repository agent. They join the list in issue 1613.
2. **The command center and Status overlap, and the owner keeps both.** "Needs you", "Working now", the phases and the checks are on Status as well. The owner decided on 2026-11-24 that Status keeps its Overview page. Nothing is left to do here.
3. **A chart's numbers were not heard with a screen reader.** Fixed in part on 2026-11-24: "Show the numbers" under a bar chart puts a table in its place, which a keyboard reaches. The small line of Usage has no table.
4. **A widget cannot be dragged, and the arrangement is not on the server.** Fixed in part on 2026-11-24: "Arrange the widgets" moves a widget, sets its width and hides it, and the browser remembers. Another browser shows the usual arrangement. There is one dashboard for all projects, and one for all repositories.
5. **The Git view of a repository says "Agents never edit it directly".** A repository agent that works in the main checkout does not fit that sentence. The owner has not said whether that agent may commit there.
6. **A repository had no architecture diagram on sample data.** Fixed on 2026-11-24: the sample starts with a diagram of the main checkout of `lgtm-studio`.
7. **The live website keeps the older repository page.** The engine knows no repository agent.
8. **The first address of a project changed.** A project past Define opened on `board`, and it now opens on `center`. The lead's own address shows the command center as well.
9. **The sidebar cuts a very long project name.** Kept on 2026-11-24: the row now says its whole name on hover, and the space check is told that the cut is meant.
10. **The shell around the command center still fails the access checks of issue 1619.** The row of views, the composer and the sidebar have the same findings as on every other page.
11. **The blind review was not repeated after its fixes.** `design/builds/command-center.md` lists its fifteen findings and what was done. The reviewer did not see the worst-case pictures, the empty states, the open menu or a width of 320 pixels.
12. **The contrast of the phase segments and of a meter's empty track was not measured.** The reviewer estimated the track at about 1.2 to 1 against its tile. The track is the website's own `.progress`, so a change reaches every meter.

## 1622. What the lead menu, the arranged widgets and the workflow versions leave open

Found on 2026-11-24, while the three were drawn in `src/frontend/` on sample data. Nothing here is fixed.

1. **Workflow versions are not in the contract.** The Workflows page still asks the engine with its own request names, and the sample keeps the versions in the browser. The requests for the list of versions and for one version do not exist in the engine, so the live website shows no versions. This joins issue 1613.
2. **The owner has not settled three points of the versions.** The number kept is 20, as proposed. Whether the engine adds to an existing `.lgtm/.gitignore` is open. What else that file ignores is open.
3. **The menu of versions shows no difference.** A version must be put in the editor to be read. It does not say what changed.
4. **The lead menu lists only leads.** A builder, a reviewer or a test runner opens from the sidebar or from Status, and stays read only.
5. **The chosen lead is not in the address.** A reload goes back to the project lead.
6. **The arrow of the lead menu scrolls away in a narrow window.** The conversation's button stays at the left end of the row, and the arrow beside it does not.
7. **A repository has no lead menu.** Its conversation is with the repository agent only.
8. **A tile's content is dimmed while the owner arranges.** Its links are not pressed by a pointer, and a keyboard still reaches them.
9. **None of the three had a blind review, worst-case data or the scripted access checks.** The eight space checks pass on the command center while arranging, at 1440 by 900 and at 1000 by 680.
10. **A read-only review of the older open issues is in `docs/research/2026-11-24-website-leftovers-review.md`.** It says which points of issues 1572, 1593 to 1595 and 1613 to 1620 still hold, and which issue texts are out of date. The issue texts were not updated.

## 1623. What adding a repository and the terminal's place leave open, and what the same change fixed

Found on 2026-11-24, while both were drawn in `src/frontend/` on sample data, by the owner's word of that day.

### Open

1. **Nothing of "Add a repository" is in the contract.** The dialog, the tracked state and "Set up" change the sample in the browser. The live website keeps "New project" on the plus. The contract needs a tracked repository with no folder, a request to set one up on a client, and the progress of the clone.
2. **How the server reaches GitHub is not decided.** The owner is not sure. Claude Code in the cloud offers two ways: a GitHub App that is installed on each account or organization, and the token of the owner's own `gh` command, sent from a terminal. The sources are https://code.claude.com/docs/en/web-quickstart and https://code.claude.com/docs/en/claude-code-on-the-web. Either way the server would hold a credential for GitHub. `SECURITY.md` has no rule for that yet, so it needs one before this is built. The owner said on 2026-11-24 that a GitHub App is preferred and that OpenBao holds the secrets. The owner decided on the same day that pushes and pull requests appear as the app's bot by default, and that the owner can choose "Me" for the service or for one project. "Me" relies on a GitHub App's user access token, which acts for a person without a `gh` login on each client. That needs a check against GitHub's documentation before it is built. Whether a commit made on a client gets GitHub's "Verified" mark is a separate question, and it is open.
3. **A link alone does not prove access.** An SSH link works only when the chosen client machine has a key for it. The page does not check that before "Set up".
4. **The sample connects GitHub with one press.** No sign-in is drawn, and neither is the making of the GitHub App. Service settings has a "GitHub" section since 2026-11-24, with the account, the bot's name and "Disconnect". The live website does not show the section.
5. **Only GitHub is drawn.** The owner named other hosts as a later menu.
6. **The owner asked for variants from Mobbin, and one was built.** It follows v0's "Import from GitHub": the link above, the account's list under it. Two others were looked at and not drawn: Render's page with the hosts in a side column, and a three-step wizard as Greptile and Amazon Web Services Amplify have.
7. **The plus of the folded sidebar still adds a project.** Only the plus beside the "Repositories" label changed.
8. **The contract has no word for a machine that only runs the server.** The list of places for a terminal shows every machine. `hosts_server` says that a machine runs the server, and not that it runs nothing else.
9. **A repository on two machines offers one place.** The terminal opens in the first folder of the repository.
10. **The terminal of a machine is a sample shell.** It lists the folders of the repositories on that machine and knows little else.
11. **"Pick an element" stays as it is.** The owner said on 2026-11-24 that it is only drawn for now, and that how it works is still to be decided. This is point 11 of issue 1618.
12. **None of this had a blind review, worst-case data, the scripted access checks or a look in the light theme.** The new faint colour was measured by its numbers on the five surfaces of both themes. The space checks were run again on the command centers, the repository and the workflows page, and they found nothing new.
13. **The board's "empty-pane" findings and one "uneven-padding" finding on Workflows are older.** The space checks report them at 1440 by 900. This change did not cause them, and they are not fixed.

### Fixed in the same change

The read-only review in `docs/research/2026-11-24-website-leftovers-review.md` listed these as still open. The texts of the older issues were not edited.

- **Issue 1594, point 3.** "Terminal" outside a project now asks for a place and opens there.
- **Issue 1572, question O5.** The plus beside "Repositories" adds a repository.
- **Issue 1593, point c.** A commit on an agent's page and on the command center opens that commit in Git's History.
- **Issue 1572, finding B5, and issue 1620, point 3.** The Design table says "Approved" once.
- **Issue 1572, finding B1, and issue 1615, point O1.** A run says its state in a word, and its title wraps.
- **Issue 1593, point a, and issue 1594, point 7.** In a narrow window an agent's page names the agent, and the conversation's button says a word.
- **Issue 1616, points 1 to 3.** Status, the board and the message board keep their choice in the address.
- **Issue 1595, faults 3 to 5.** A wrong sprint tab moves to the tab that opens. An unknown agent says "This agent does not exist". A team's page marks Status.
- **Issue 1619, point 2.** Faint text is at least 4.57 to 1 on every surface.

## 1624. What the move of four pages into Settings leaves open

Found on 2026-11-24, while Machines, Harnesses, Notifications and Workflows moved into Settings in `src/frontend/`, as the owner asked that day. Nothing here is fixed.

1. **The Machines table is wider than its place at 1440 by 900.** The list of Settings takes 208 pixels, so the "Mem" column is cut and the table scrolls sideways.
2. **Two entries have nearly the same name.** "Workflows" is the page of workflow files. "Workflow" is the section of the service's settings for the build loop. They sit in one list now.
3. **Settings opens on "Appearance", the fifth entry.** The first four entries are the pages that moved in.
4. **The list has twelve entries.** In a narrow window it is one row that scrolls sideways.
5. **The live website is unchanged.** Its sidebar keeps the five entries in the foot.
6. **"Usage" is alone in the sidebar's foot.** The owner did not say where it goes.
7. **The move had no blind review, no space checks and no look in the light theme.** It was walked at 1440 by 900 and at 1000 by 680 in the dark theme, and no page was wider than the window.

## 1625. What the board of a repository leaves open

Found on 2026-11-24, while the board of a repository was drawn in `src/frontend/`, as the owner asked that day. Nothing here is fixed.

1. **Two cards could carry the same identifier.** This was closed the same day: every identifier now starts with the letters of its repository and its project.
2. **A drag orders cards across projects.** A card dropped between two cards of another project takes a rank among them. A project's own board then shows its cards in that order.
3. **There is no epic on the repository's board.** The card, the Table and the filter name the project in place of the epic.
4. **The Roadmap lists a project that has no sprint as an empty row.** "Phone companion" and "We're trying issue 940" are such rows in the sample data.
5. **The live website is unchanged.** A repository has no page of this kind there.
6. **Nothing new is in the contract.** The board reads the sprints the website already holds, and the contract does not yet say that a server sends the sprints of every project of a repository in one answer.
7. **The board had no blind review, no space checks and no look in the light theme.** It was walked at 1440 by 900 and at 1000 by 680 in the dark theme, with no page error and no page wider than the window.

## 1626. What the drawn screens of a repository leave open

Found on 2026-11-24, while the "Screens" page was added to a repository's Design view in `src/frontend/`, as the owner asked that day. Nothing here is fixed.

1. **Nothing says how a project's screens reach the main checkout.** The sample data holds the two lists apart. A merge does not move a screen from a project's list to the repository's list.
2. **"Changing in" matches a screen by its identifier.** The contract has no field that ties a project's screen to a screen of the main checkout.
3. **A project's list is not checked against the main checkout.** The owner said that a project shows only what it changed. The sample data of each project already holds only such screens, and no code enforces it.
4. **The owner cannot ask for a change from the repository's screen.** There is no comment box there. A change starts in a project.
5. **A repository has no "Components" and no "Data" page.** A project's Design view has both.
6. **The tools above an open screen wrap to two rows at 1000 by 680.** The arrow to the next screen drops under the name. A project's screen has the same row.
7. **The sample drawing of "Service settings" is the phone's notification screen.** The sample data has five drawings, and none is of the service's settings.
8. **The contract and the live website are unchanged.**
9. **The page had no blind review, no space checks and no look in the light theme.** It was walked at 1440 by 900 and at 1000 by 680 in the dark theme, with no page error and no page wider than the window.

## 1627. What the new identifiers of sprints and tasks leave open

Found on 2026-11-24, while the identifiers changed to the form "LS-AC-12" in `src/frontend/`, as the owner decided that day. Nothing here is fixed.

1. **The form is the designer's reading of the owner's words.** The owner named the repository's letters, the project's letters and a number. The hyphens between them, and "AC" for "Agent console" in place of "AA", are choices the owner has not confirmed. The owner answered the same day: a project has a code given in order, "A01" to "A99" and then "B01", so an identifier is "LS-A01-12". The hyphens are still the designer's choice.
2. **The letters are taken from the name.** The owner's example "AA" may mean letters given in order, "AA" then "AB". The website gives letters from the name and the next free pair on a clash. This was closed the same day for a project, which now has a code given in order. A repository's letters are still taken from its name.
3. **Nobody can change a repository's or a project's letters.** The project's settings only show them. A repository's letters are shown nowhere but in an identifier.
4. **A card no longer says that a sprint is a fix sprint.** "FX" said so. The sprint's own page still says "Fix sprint".
5. **A repository's own sprints and tasks are not drawn.** The owner said a repository makes them too. The form "LS-12" is written in the design and nothing shows it.
6. **The contract is unchanged.** It has no field for a repository's letters, and it does not say that the server gives the numbers. The server has to give them, because two clients can add a task at the same moment.
7. **A team's branch takes the identifier in small letters,** such as `feat/agent-console/ls-ac-3`.
8. **The live website keeps its old labels.**
9. **The change had no blind review, no space checks and no look in the light theme.** It was walked at 1440 by 900 and at 1000 by 680 in the dark theme, with no old identifier left on eleven pages and no page error.

## 1628. What the new "Add a repository" dialog and Connections leave open

Found on 2026-11-24, while the dialog was drawn again and "Connections" was added to Settings in `src/frontend/`, as the owner asked that day. Nothing here is fixed.

1. **Connections lists GitHub only.** The owner said the secrets are in OpenBao. Nothing shows whether the server reaches OpenBao, or at which address. The notification server and the subscriptions of the harnesses are on other pages.
2. **"Connect GitHub" connects at once.** The real step leaves the website for GitHub, where the owner installs the GitHub App and chooses its repositories. That step is not drawn.
3. **Nobody can change which repositories an account shares.** The table says "All repositories" or a count, and GitHub's own page is where it changes. There is no link to that page.
4. **Adding a repository closes the dialog.** The owner who wants three repositories opens the dialog three times.
5. **The search looks in one account at a time.** A word does not find a repository of the other account.
6. **A link to another host than GitHub is taken as it is.** Nothing says whether the server can reach that host.
7. **The address of the old section, `settings?section=github`, now opens the first section.**
8. **The contract and the live website are unchanged.**
9. **The three changes had no blind review, no space checks and no look in the light theme.** They were walked at 1440 by 900 and at 1000 by 680 in the dark theme, with no page error.

## 1629. What the audit of the wording leaves open

Found on 2026-11-24, while conversational headings and labels were renamed in `src/frontend/`, as the owner asked that day. The section "A heading is a noun label" of `design/DESIGN.md` lists every name that changed. Nothing here is fixed.

1. **The new names are the designer's choices.** The owner named one, "Breakdown". The owner has not read the others.
2. **Instructions on screens were removed the same day, except these.** The first-run pages lost the line under each step's heading the same day, when the owner said so. The dialog that adds a folder and the Workflows page lost their sentences the same day too. The Workflows page now does not say that choosing a workflow for a project is not built, so a saved workflow looks as if it applies. The owner has not read the removals.
3. **Sentences that report an event still say "you".** A toast says "You stopped this reply.", and a status says "Waiting for your answer".
4. **The drawn phone screens of the sample project keep the old notification names,** such as "An agent asks you a question". They are sample drawings of another project.
5. **The live website is unchanged.** It is still built from `design/mock/`, which holds the old names.
6. **A project's code cannot be changed, and the contract does not hold it.** The server has to give the code, because two clients can create a project at the same moment.
7. **Older sections of `design/DESIGN.md` and older entries of this file still quote some old names.** Five names were replaced across the documents, and the rest were left as history.
8. **Nothing here had a blind review, a light-theme look or a test.**
9. **Two harnesses of the first-run step show a line that starts with a dot.** "Gemini CLI" and "Cursor" have no models in the sample, so the line under each reads "· ACP mode". This was seen on 2026-11-24 and is older than the audit. It was closed the same day: the step no longer lists models or the run mode.

## 1630. What the first-run list of harnesses leaves open

Found on 2026-11-24, while the first step of the first-run setup was redrawn in `src/frontend/`, as the owner asked that day. Nothing here is fixed.

1. **"Add harness" installed at once.** This was closed the same day: a dialog now shows the commands and asks first. The rest of this point is still open. The step did not show the commands that run on the server, and it did not ask first. The dialog "Add account" in Settings shows the install recipe and its source. A program installed from a web page is a security matter, and `SECURITY.md` has not been read against this step.
2. **The sample installs Cursor like any other harness.** Its recipe in the sample is a script fetched from the internet, and Settings marks it as not automatic. The step should send the owner to the recipe for a harness the server may not install by itself.
3. **"Detected" means two things.** The engine ships its own copy of Claude Code and of Codex with their Agent Client Protocol (ACP) adapters, in `packages/engine/src/harnesses/programs.ts`. Gemini CLI and Cursor are found on the machine's `PATH`. The step shows one list and does not tell the two apart.
4. **Interactive mode will need the terminal program of Claude Code and of Codex.** The adapters do not open it. The step does not say whether that program is on the machine.
5. **A failed install is not drawn.** The row says "Installing…" and then shows a version.
6. **The live first-run page is unchanged.** `LiveFirstRun` in `auth.tsx` still has the heading "Connect a subscription". The contract is unchanged.
7. **The word "subscription" left this step.** Settings still calls a sign-in a subscription or an account.
8. **Nothing here had a blind review, a light-theme look or a test.**
9. **Seven of the nine offered harnesses have never been started by the engine.** They are OpenCode, GitHub Copilot, Pi, Kiro CLI, Grok Build, Google Antigravity and Amp. `docs/research/harnesses.md` says how they were chosen.
10. **The list of supported harnesses is written into the website.** It belongs to the server, which should read the ACP registry and say what it may install. The contract has no call for it.
11. **The install commands in the dialog are the designer's sketch.** The engine's own recipe for Gemini CLI uses `npm ci` with a lockfile. The dialog shows `npm install`, `curl` and `tar` lines that no code runs.
12. **Cursor's archive has no checksum in the registry.** The dialog says "Not published" and still lets the owner install it.
13. **Pi and Amp reach ACP through adapters by other authors.** The dialog does not say so.
14. **The versions and archive addresses are for Linux on x86-64 only.** A machine with another system would need another archive.
15. **An account row on the Harnesses page has a coloured left edge, and a helper sentence under a subscription at its limit.** Both are older than this change and go against the owner's standing rules.
16. **The sign-in drawn on the first-run step is a demonstration, and real harnesses differ.** The owner raised this on 2026-11-24. The step shows a code to compare, for every harness. Claude Code and others give a link to open and no code. How OpenCode signs in was not looked up, and a harness may have no proper sign-in at all. The step has to draw what each harness really does before it is built.

## 1632. What the design of the Go rewrite leaves open

Found on 2026-11-25, while `docs/specs/2026-11-25-go-rewrite-foundation-design.md` was written. Nothing here is fixed.

1. **`AGENTS.md` named the wrong language for new code.** This was closed the same day: the owner had the file rewritten short, and it now names Go. Its "Language" section says TypeScript with the Effect library on Node.js 26. The owner decided on 2026-11-24 that the server and the client are written in Go. A builder who reads the file will write the wrong language.
2. **Rule 4 of `SECURITY.md` kept web sessions in a file.** This was closed the same day: the owner removed `SECURITY.md`, because its rules described the old engine. The design keeps sessions in the database.
3. **`ClientService.ReconnectClient` cannot work as the contract describes it.** A machine dials the server, so the server cannot call a machine that is offline.
4. **`WatchMap` and `WatchPreviews` send the whole record or list on each change.** The design gives every `Watch` call one shape: everything first, then one change at a time.
5. **A plain database sequence does not give commit order.** A check against PostgreSQL 16 showed a reader missing a change that committed late. The change feed must take its positions under a lock, and a test must prove it.
6. **Cursor does not steer or queue over the Agent Client Protocol (ACP).** A second prompt cancels the running turn, starts a new one in the same conversation, stops that turn's subagents, and leaves the interrupted tool call open. Real steering exists only in Cursor's own terminal program. The owner decided on 2026-11-25 that version one uses ACP only.
7. **The Go library for ACP speaks protocol version 1.** The old engine asks for version 2 first. Claude and Codex answer a version 2 greeting with a different shape, which the library does not send.
8. **The terminal library `github.com/creack/pty` has no Windows support.** A client on Windows needs another library or a finished upstream change.
9. **A website hosted on another site than its server cannot sign in with a strict cookie.** The compose stack avoids this by serving both from one address.
10. **A client has no way yet to trust a certificate that no public authority signed.**
11. **The project has no security document.** The owner removed `SECURITY.md` on 2026-11-25. A new one is written when the design has settled. Until then, nothing tells a person how to report a vulnerability.
12. **Older documents still point at `SECURITY.md` and at numbered rules of the old `AGENTS.md`.** They are `docs/remote-access.md`, `docs/features.md`, two files in `docs/research/`, the older files in `docs/specs/`, the plans in `.plans/`, and comments in `packages/`. The three scope files in `.plans/scopes/engine/` name sections of `AGENTS.md` that no longer exist.
13. **Two tests of the old engine read `SECURITY.md`.** The test in `packages/engine/test/harnesses/signin-documentation.test.ts` was removed with the file. The test in `packages/contracts/test/permission-scale.test.ts` now reads only the decisions record.
14. **`README.md` still describes the old engine.**

## 1633. The design of the Go rewrite does not say where encryption ends for the link

Found on 2026-11-25, while the sprints of the Go rewrite were planned. Nothing here is fixed.

1. **The server is reachable only inside the compose stack.** A web server stands in front of it and holds the certificate. The design says the join token carries the fingerprint of the server's certificate. It does not say how the server learns the fingerprint of a certificate that another service holds.
2. **A certificate that a machine presents stops at the web server.** The design says the machine presents a self-signed certificate made from its own key. The server never sees it when the web server ends the encrypted connection.
3. **The challenge that both ends sign already proves the machine.** The design does not say whether the machine's certificate adds anything to it.
4. **The link is one long two-way stream.** The web server must pass it on without cutting it, and no check has shown that yet.

The plans `go-s2-stack-web`, `go-s3-server-machines` and `go-s3-client-link` settle this before sprint 3 is built.

## 1635. The build loop sizes work in points and gives each lead a cap, and no document defines either

Found on 2026-11-25, while the sprints of the Go rewrite were planned. Nothing here is fixed.

`docs/specs/2026-11-05-build-loop-design.md` says that work is sized in points, and that what is over a lead's cap is split.
No document says what a point is worth, or how many points a lead may hold.
The epic of the Go rewrite sizes each work item as low, medium or high instead, and it tries to split a high item first.

## 1639. Wave 1 has no way to replace the server's signing key or the key of its certificate

Found on 2026-11-26, while the contract of the Go rewrite was planned. Nothing here is fixed.

A machine keeps the server's key and the fingerprint of the certificate's key from the moment it joins.
When either is replaced, every machine that joined before has to join again.
The plan `go-s3-server-machines` says what the owner sees then.

## 1641. Wave 1 does not handle a database or a state folder that was restored to an earlier state

Found on 2026-11-26, in the review rounds of the plans of the Go rewrite. Nothing here is fixed.

The design does not promise that a restore works, and the plans of wave 1 name it as outside their scope.

1. **The server's database is restored to an earlier state.** A machine's event numbers then run ahead of the number the server remembers. The server refuses that machine with one code, and the client stops and reports. A machine that was removed after the restored state is known again.
2. **A client's state folder is restored to an earlier state.** Its event numbers and its command receipts then go back, so an event number can be used twice and a command can run twice.

Until a later wave handles it, the owner removes the machine and joins it again after a restore.

## 1642. Two live copies of one machine's state confuse the server

Found on 2026-11-26, in the third review round of the contract plan of the Go rewrite. Nothing here is fixed.

The contract states that one machine has one outbox.
If a machine's state folder is copied and both copies run, both send events under the same numbers.
The server's acknowledgement of one copy's report can then make the other copy forget a different report.
Wave 1 does not detect this, like the restore in issue 1641.
A later wave needs either an acknowledgement that names the report itself, or a way to detect a second copy.

## 1643. Findings of the review of the built contract that wait for the freeze of the link

Found on 2026-11-26, by the review after the build of sprint 0. The report is `.plans/plans/go-s0-contract/attack/post-build-review.md`. Nothing here is fixed.

The link is frozen when the plans `go-s3-server-machines` and `go-s3-client-link` have cleared review. The Contract team settles these findings before that.

1. **The tests hold the shape of the link and none of its rules** (major). A rule that lives in a comment can be wrong, and every contract test passes. The rules are proven by the tests of the server, of the client and of `src/linktest/` in sprint 3.
2. **The word "final" for a code does not say what a client does, and `event_gap` is called final although a later stream continues past it** (major).
3. `COMMAND_OUTCOME_EXPIRED` has two meanings, and the edge of the retention time can produce a false one.
4. A pending `SetState` has no end, and a removal names no end for pending commands.
5. The removal rule does not say whether a pending event of a removed machine is acknowledged.
6. The value rules do not list the numeric limits that the comments of the fields give.
7. The handshake answers about a machine before it checks the machine's signature.
8. A machine that is approved on a live stream never gets a connection token.
9. A lost reply to `Join` cannot be recovered after the token expired.
10. Nothing tells the client to give up a stream that went silent.

Item 8 was repaired on 2026-12-01 in the client, without a change of the contract. When a call beside the stream waits for a token on a stream that was approved after its Welcome, the client sends its queued results, closes that stream, and dials again at once. The next Welcome carries the token, as `link.proto` says. A machine that is approved while no call waits keeps its stream. The paired case `TestSprintFiveHeldStarts/OldInventoryLostWelcome/WaitingApproval` still expects the lead's AgentStarted on the replaced stream, so it stays red until the case follows the new stream.

## 1644. Small findings of the reviews of the built client

Found on 2026-11-26, by the reviews after the build of the plan `go-s1-client-local`. The reports are `post-build-a.md` and `post-build-b.md` in `.plans/plans/go-s1-client-local/attack/`. The two major findings, both gaps in tests, went back to the test writer on the same day. These minor ones are open.

1. `Open` of the state folder fails when a parent folder can be searched but not read.
2. No test fails when the removal of temporary files runs before the lock is taken.
3. No test fixes what `Create` returns after a file was placed and not synced, and a placed file can be reported as a plain failure.
4. Three checks of `Load` and `Open` have no test, and `Load` accepts a key file that the plan calls invalid.
5. `Paths()` on a nil folder panics.
6. `WriteAtomic` can replace the lock file.
7. A store file that cannot be opened for permission reasons is reported as damaged.
8. The test that `Read` copies the payload passes even when the copy is removed, so it proves nothing yet.
9. No test checks that the store file is opened with sync at creation. The test needs a hook in the implementation.

## 1645. Small findings of the review of the built database layer

Found on 2026-11-26, by the review after the build of work items 1 to 3 of the plan `go-s1-server-store`. The report is `.plans/plans/go-s1-server-store/attack/post-build-a.md`. Its verdict was to ship. These minor findings are open.

1. The connection defaults, the isolation level of `Read`, the order of the migration parts and the copy of the configuration in `Open` have no test.
2. Two failures give the operator no useful sentence.
3. A test run without the database setting skips the database tests and looks green.
4. The module asks for Go 1.26.0, and the vulnerability scan reports faults of the standard library that later 1.26 releases fix. A `toolchain` line for the newest 1.26 release removes them.
5. `Close` can block forever, and no test covers it.
6. A nested error loses its outcome when it is sanitized a second time.
7. The test fixture does not check the connection limit of the server.

## 1646. Limits of the installer of the client that are outside wave 1

Found on 2026-11-26, by the second review round of the plan `go-s3-stack-client`. The plan accepts each of them for wave 1.

1. The installer cannot join a machine again after a removal, a changed port, a restore, or another stack on the same port. The owner does it by hand.
2. Two runs of the installer at the same time by one user can join twice, and both write the service file.
3. The installer checks no owner and no mode of the parent folders of the program, of the service unit and of the launch agent.

## 1647. Small findings of the review of the built vault stack

Found on 2026-11-26, by the review after the build of the plan `go-s1-stack-vault`. The report is `.plans/plans/go-s1-stack-vault/attack/post-build-all.md`. Its one major finding and three minor ones are gaps in tests, and went back to the test writer on the same day. These are open.

1. A failure after OpenBao is initialized and before the first start finishes loses the only copy of the root token. The install is then stuck, and the way out is to remove the state and start again.
2. A change of a pinned image gives a diagnostic that does not name the image as the cause.
3. The test of the proof trusts the text that the proof prints.

## 1648. Small findings of the review of the built reader of the vault

Found on 2026-11-26, by the review after the build of work item 8 of the plan `go-s2-server-signin`. The report is `.plans/plans/go-s2-server-signin/attack/post-build-b.md`. A reviewer of the builder's own vendor wrote it, because the reviewer of the other vendor was stopped by that vendor's content filter. Its major finding and two minor ones are gaps in tests, and went to a test writer on the same day. These are open.

1. A load with a pin reports "restore the key" for failures that are not a replaced key.
2. One sentence stands for five different failures at startup, and a database error is swallowed.
3. The code that clears the seed from memory has no effect.
4. The client of the vault has no close, and a token that the vault rejected stays cached.
5. The reader gives the application no way to log whether the key was created or adopted, which the plan asks of work item 9.

## 1649. Small findings of the review of the built transport of the client

Found on 2026-11-26, by the review after the build of work item 1 of the plan `go-s3-client-link`. The report is `.plans/plans/go-s3-client-link/attack/post-build-a.md`. Its verdict was to ship. These minor findings are open.

1. The wrapper of the server's address has no test that can fail, and the check that no proxy is taken from the environment cannot fail.
2. Two layers of defence and the case of a stolen certificate have no test.
3. Host names are loosely bounded, and a trailing dot gives a second spelling of one host.
4. The design says the join token carries the fingerprint of the server's certificate and that a machine presents its own certificate. The contract and the code pin the public key of the certificate, and the machine presents none. The design's sentence waits for the owner (issue 1633).

## 1650. Small findings of the review of the built installer of the client on Linux

Found on 2026-11-26, by the review after the build of work item 2 of the plan `go-s3-stack-client`. The report is `.plans/plans/go-s3-stack-client/attack/post-build-a.md`. Its one major finding is that the user-flow script `deploy/test/checks.sh` and its guide still use `XDG_STATE_HOME`, which went to the test writer of that script on the same day. These minor findings are open.

1. No test fails when the installer never waits for the service, or prints the client's output without removing the token.
2. No test fixes the lines of the service unit's template.
3. `XDG_CONFIG_HOME` is not checked, and a relative value writes the unit into the checkout.
4. The search path of the service keeps empty and relative entries.
5. The messages about the state folder and its comparison are too coarse.
6. A relative `COMPOSE_FILE` is read from another folder than the launcher uses.

## 1651. Small findings of the review of the built sign-in parts of the server

Found on 2026-11-26, by the review after the build of work items 1 to 5 of the plan `go-s2-server-signin`. The report is `.plans/plans/go-s2-server-signin/attack/post-build-a.md`. It found no fault in the code that a user can reach. Its one major finding is a gap in the tests: no test forbids a loopback alias as a browser origin when the public origin uses HTTPS. That gap and the other test gaps went to a test writer on the same day. These minor findings in the code are open.

1. The settings loader refuses `PGSERVICE` and lets other driver settings of the process environment reach the pool, such as `PGOPTIONS` and `PGAPPNAME`.
2. The password file of the standalone mode is read without a size limit.
3. The cookie reader accepts a value in double quotes, because the standard parser removes them.
4. The plan has no register with the heading "Not reviewed before the build". Its unreviewed places are marked in the plan itself.

## 1652. Small findings of the review of the built machine records and join tokens

Found on 2026-11-26, by the review after the build of work items 1 and 3 of the plan `go-s3-server-machines`. The report is `.plans/plans/go-s3-server-machines/attack/post-build-a.md`. Its verdict was to ship. Its one major finding is a gap in the tests: no test fails when the row lock of an approval or a rename is removed. That gap and the other test gaps went to a test writer on the same day. These minor findings are open.

1. A missing signing key of the server is a plain error, which a caller will report as a database outage. The key is better checked once, when the token service is made.
2. The registry accepts two names that look the same, one written with a precomposed letter and one with a combining accent.
3. The schema leaves three rules to the code: one machine per token, a name on every approved machine, and the three columns of a used token set together.

## 1653. Small findings of the review of the built installer of the client on macOS

Found on 2026-11-26, by the review after the build of work item 3 of the plan `go-s3-stack-client`. The report is `.plans/plans/go-s3-stack-client/attack/post-build-b.md`. Its verdict was to ship. The macOS branch ran only on Linux with stand-ins, so the check on a Mac is still owed. These minor findings are open.

1. The search path of the macOS agent is not tested for unsafe entries, and relative and empty entries are copied into the service.
2. The macOS branch is tested only with GNU tools, and the wait for the agent has no test of its timeout.
3. An agent file in another layout makes the installer refuse the right state folder.
4. The process type `Background` may slow the harnesses that the client starts.
5. The installer does not wait for the old agent to stop before it loads the new one.

## 1654. Small findings of the review of the built feed reader, follower and watch

Found on 2026-11-26, by the review after the build of work items 7 to 9 of the plan `go-s1-server-store`. The report is `.plans/plans/go-s1-server-store/attack/post-build-c.md`. Its two major findings are gaps in the tests: the production timer for a stale stream has no test, and no test proves that a notification wakes the reader. Those went to a test writer on the same day. These minor findings are open.

1. The feed reader swallows the errors of its listener. It sleeps and retries, and reports nothing.
2. One snapshot is admitted at a time for the whole server, and that limit has no load budget.
3. Every matching change takes one connection of the main pool for each watcher, so a saturated pool ends streams after two seconds.
4. A callback that ignores its context blocks the serving of a watch for good.

## 1655. Small findings of the review of the built web stack

Found on 2026-11-26, by the review after the build of work items 1, 4 and 5 of the plan `go-s2-stack-web`. The report is `.plans/plans/go-s2-stack-web/attack/post-build-b.md`. Its one major finding went to a test writer and a builder on the same day: the launcher checks the settings file quietly at the start, and a later step reads the file again and passes the error text of Compose through, so a settings file that is damaged while the launcher waits for its lock can print the password. This minor finding is open.

1. The suite of the server image does not check that the server program is the only file added to the base image.

## 1656. Small findings of the review of the repaired router

Found on 2026-11-26, by the review after the repair of two findings in work items 6 and 7 of the plan `go-s2-server-signin`. The report is `.plans/plans/go-s2-server-signin/attack/post-build-e.md`. Both repairs hold. These minor findings are open.

1. A call to a procedure without a registered handler still looks up the session without the time limit of the call. The call then answers `unimplemented` late instead of timing out.
2. No test fails when the router reads the body of a request before it checks the origin. The built router does not read it.

## 1657. Small findings of the review of the frozen link

Found on 2026-11-26, by the review after the build of the amendment that freezes the link at revision 1 (plan `go-s0-contract`, items F1 to F5). The report is `.plans/plans/go-s0-contract/attack/post-build-f.md`. Its verdict was to ship, and it confirmed that the wire did not change. These minor findings are open.

1. The test of the table of codes holds the columns of the table. It accepts a row whose prose says the opposite, such as "stop" in a row that means "dial again".
2. The check of the history trusts the commit it is given as the baseline. A branch that passes its own tip as the baseline can rewrite revision 1 unseen.
3. A new revision must be written on its own line with a leading comma. Neither the guide nor the error text says so.
4. Check 3 of the contract plan still says that a gap in the events stops the client, and the amendment says the client dials again.
5. The cases of an encrypted join with a self-signed certificate were moved out of wave 1, and no issue records them. They are: a join over `https` with a self-signed certificate, and the refusal of a wrong pin.

## 1658. Findings of the review of the built Join

Found on 2026-11-26, by the review after the build of work item 4 of the plan `go-s3-server-machines`. The report is `.plans/plans/go-s3-server-machines/attack/post-build-b.md`. The reviewer was of the same vendor as the builder, so the rule that another vendor reviews was not met. Its one major finding went to a test writer and a builder on the same day: a malformed `Join` body can carry the submitted secret or key into the error text, because the decoder puts the raw value into its error. These minor findings are open.

1. A `Join` that stops on its own time limit or is cancelled is reported with the sentence of a database outage.
2. The host name is decoded before the refusals and the replay are decided, although it is checked only after them.

## 1659. The website shows an empty page after sign-in while the watch of machines fails

Found on 2026-11-26, when the website of the built stack was opened in a browser after the sign-in checks of sprint 2 passed. The sign-in page loads, a wrong password is refused with a sentence, and the right password signs in. After that the page stays empty.

1. The Go server of sprint 2 answers `WatchClients` with `unimplemented`, because the calls of machines are wired in sprint 3. This part ends when work item 7 of the plan `go-s3-server-machines` is built.
2. The website asks again and again and shows nothing meanwhile. Its main element stays marked busy and holds no text. A person sees an empty page with no sentence that says what failed. The same would happen whenever the first watch fails for another reason. A change to what the page shows needs the owner's approval.

Update of 2026-11-26: part 1 has ended. Work item 7 was built in commit `aa633e16`, and the page renders after sign-in. Part 2 stays open.

## 1660. A machine reports the full path of a workspace that lies outside the home folder

Found on 2026-11-26 by the review of the built client reports (finding post-c 2 of the plan `go-s3-client-link`). The client shortens a workspace path that lies under the home folder. A workspace on another volume cannot be shortened, and the client then sends the full local path to the server as a fact of the machine. The contract permits the field, and the plan asks for the path, shortened when possible. The server belongs to the same single user, so this was ruled not a fault of the build. Whether such a path is left out or shown is a choice about what the Machines page shows.

## 1661. The dialog that adds a machine shows the commands of the old engine

Found on 2026-11-26, when the Machines page was opened in a browser against the Go server. The page renders, and "Add machine" gets a real join token from the Go server. The dialog then shows two commands that do not exist for the Go client.

1. Step 1 shows `npm install -g lgtm`. The Go client is installed by `deploy/install-client.sh`.
2. Step 2 shows `lgtm client join <address> --token <token>`. The Go client's command is `lgtm-client join`.

A person who follows the dialog cannot add a machine. A change to what the dialog shows needs the owner's approval.

Update of 2026-11-26: the owner approved the change, and commit `fce76a10` made it. Step 2 now shows `lgtm-client join <address> <token>` with the address that the server put in the token. Step 1 shows a `go build` command that needs a checkout of the repository, because the Go client has no installer for another machine yet. Step 1 stays open until such an installer exists.

## 1663. The launcher has faults when a caller overrides Docker Compose through environment variables

Found on 2026-11-26 by the fourth review of the launcher `deploy/up.sh` (findings post-d 1 to post-d 5 of the plan `go-s2-stack-web`). The default start from the deployment folder passes every check, and so does the way the test scripts call the launcher. Each fault below needs a caller who sets `COMPOSE_FILE`, `COMPOSE_ENV_FILES` or `COMPOSE_PROFILES` in a particular way.

1. With both `COMPOSE_FILE` and `COMPOSE_ENV_FILES` set, and an override file that sets the project name, the launcher starts PostgreSQL in one project and prepares the database in another.
2. With an explicit settings list and an override whose service reads the original settings file as its `env_file`, a settings file damaged during the launch can print the password.
3. A `COMPOSE_PROFILES` value from the working folder is displaced by the launcher's own profile, and services that only that profile enables are missing.
4. The operator guide says to look up the port from the repository root. With `COMPOSE_FILE` set, the lookup must run from the folder of the launch.
5. A termination signal sent to the launcher alone, while it reads a settings source that blocks, leaves the private copy on disk until the read ends.

The review loop on the launcher was stopped here by the orchestrator after four reviews. A simpler rule may serve better than five more repairs: the launcher could refuse a caller's Compose overrides that it does not support, and the test scripts could use one supported way to make a private stack.

## 1664. A refused address of the token issuer is reported as a database outage

Found on 2026-11-26 by the review of the built record calls (finding post-d 3 of the plan `go-s3-server-machines`). The plan names two errors of the issuer of join tokens, an invalid address and a missing certificate pin, and gives neither a public code or sentence. The built handler answers both with the sentence for an unreachable database. The address comes from the server's own settings, so a person meets this only after a wrong setting. The sentence should name the setting.

## 1665. A Machines service without a shared follower starts one follower for each watch

Found on 2026-11-26 by the cross-vendor review of the Machines watch (finding post-c 4 of the plan `go-s3-server-machines`). The server program builds the Machines service with one shared follower of the feed. A service that is built without that option starts its own follower for every call of `WatchClients`, in `src/server/internal/machines/watch.go`. Each of those followers has no function to report an outage, so an outage of the feed is not logged. Each one also holds its own reader, its own listening connection and its own buffer, and all of them share the store's single page connection.

The running server is not affected, because it always passes the shared follower. A test harness or a later program that forgets the option gets a cost that grows with the number of open watches.

The next step is one of two changes. Either the constructor requires a follower, or the path without one is documented as a path for tests and gets a report function that reaches the log.

The same review's finding post-c 8 needs no issue. It said that the plan's test filter also ran a test of the stream plan, which failed then. That test passes since the stream plan's item 9 was built.

## 1666. Ten minor findings of the review of the server program

Found on 2026-11-26 by the review of the server program (findings post-f 1 to post-f 10 of the plan `go-s2-server-signin`, item 9). The review found no major fault and graded the build 8 out of 10. The report is `.plans/plans/go-s2-server-signin/attack/post-build-f.md`. None of the ten blocks the build.

Findings about the program:

1. After a silent loss of the instance lock, the old instance answers until the next probe fails. That is at most six seconds. During a graceful stop nothing probes the lock while the drain runs, for up to five seconds (post-f 4).
2. A failed unlock and a failed close of the store leave no line in the log (post-f 5).
3. An invalid value of `LGTM_ALLOW_PRIVATE_STACK` is reported with the sentence for invalid PostgreSQL settings (post-f 6).

Findings about the tests and the test server:

4. The test server ties a restarted application to the test that calls `Restart`, so a restart from a subtest ends with the subtest (post-f 1).
5. No test separates a busy database from another failure of the lock query (post-f 2).
6. No test fixes the error that `Wait` returns after a lost lock, although the exit code depends on it (post-f 3).
7. The test server reports a refused start with one generic sentence and drops the lines that name the cause (post-f 7).
8. The test server reserves its port, releases it, and binds it again later, so another process can take it in between (post-f 8).
9. Two fields of the test server are written and read by different goroutines without synchronisation (post-f 9).

The tenth finding is about the review's own task file, which named a heading that no file has (post-f 10). It needs no change of the code.

The next step is a small repair pass for points 2, 3, 6 and 9, which are cheap. Points 1 and 8 need a decision on whether the short windows matter.

## 1667. The server's statement about how a replaced stream ends keeps drawing findings

Found on 2026-11-27, in the fifth review of the built server stream (`.plans/plans/go-s3-server-stream/attack/post-build-e.md`).

The link contract says that an older stream ends with `aborted` when a newer stream of the same machine is admitted, and that the current stream ends with `unknown_machine` when its machine is removed.
Reviews b, d and e each found one more rare ordering in which the server gives another status.
The orderings of reviews b and d are repaired.
The ordering of review e is open: the reply to the newer stream's commit is lost, and a removal commits at the same moment. The older stream then ends with `unavailable`.

The client retries after `aborted` and after `unavailable` alike, and its next dial gets the lasting answer, so no machine ends in a wrong state.
By the build loop's rule, a statement that draws a major finding in three rounds is stuck, and the owner keeps, changes or drops it.
Until the owner decides, no further repair round runs on this statement.

Two minor findings of the same review are open with it:

- An approval's reply can show Offline for a machine whose original stream is still live while a replacement that later fails is waiting. The watch shows Joining, and the website discards the approval's reply.
- No test covers a frame of a displaced stream that arrives while the replacement's publication is held.

## 1670. A sign-in of Claude Code that the client cannot read is outside the output filter

Found on 2026-11-27, in the second review round of the design for running an agent (`.plans/designs/running-an-agent/round-2-fit.md`, finding fit 2).

The client and the harness run as one user, by the owner's decision of 2026-11-25.
The client's output filter knows the client's own secrets, and the sign-in of Claude Code where that is a file the client can read.
On macOS the sign-in is in the keychain, and the filter does not know it.
An agent that prints that value sends it into the thread on the owner's own server.

This does not stop the build, by the owner's decision of 2026-11-02 on security problems.
Sprint 9 gives the filter the sign-ins that the server hands out.
The design of the secrets of tools answers whether the sandbox of Claude Code applies when it is driven through the Agent Client Protocol.

## 1671. A harness process that leaves its process group outlives the client's guard

Found on 2026-11-27, while the design for running an agent was rewritten for its third review round.

The client starts each harness under a guard that ends its whole process group when the client stops or dies.
A process that moves itself into another group or another session is not ended.
Nothing in sprint 5 looks for such a process.

The next step belongs to sprint 8: decide whether the service manager's own cleanup covers this on Linux and on macOS, and test it.

## 1674. Five minor findings of the review of the client's last repairs

Found on 2026-11-27, in the review by another vendor of the client's repairs (`.plans/plans/go-s3-client-link/attack/post-build-g.md`, verdict SHIP, grade 8 out of 10).

1. No test fixes the size of the window of 32 events that the client hands over without an acknowledgement. A window of 63 passes every test and leaves no room for a command (post-g 1).
2. No test covers a join token of full length that ends with a carriage return at the end of input. The code is right (post-g 2).
3. The plan of the client's link does not describe the receive queue, the window or the stop `receive_queue_full` (post-g 3).
4. The window relies on one acknowledgement for each event. The contract implies it and does not state it. The design for running an agent adds the sentence in link revision 2 (post-g 4).
5. The test of the acknowledgement ceiling finds its wait point by reading goroutine stacks, which a change of the Go runtime can break (post-g 5).

Points 1 and 2 have their tests since 2026-11-27: `TestReviewGUnacknowledgedEventWindow` and `TestReadJoinTokenAcceptsFullLengthWithFinalCarriageReturn`. Open are one paragraph in the plan for point 3, point 4 with the contract of sprint 4, and point 5, which waits until that test breaks or its file is changed.

## 1675. Five controls of the real website promise more than they do

Found on 2026-11-27 by reading the source, while the list of website features was made ([website-checklist.md](website-checklist.md)). None was run against the stack.

1. "Reconnect now" in the connection menu changes the badge in the browser. The watch of the machines retries by itself, so the entry does nothing real.
2. "Try to reconnect" is offered for an offline machine. The server refuses a restart of a machine that is not connected, so the entry can only fail.
3. "Scan harnesses again" on the Harnesses page reports that nothing changed. It does not compare with the scan that follows.
4. The sign-in screen says that the owner returns to where they were after an expired session. The owner lands on Home.
5. Logging out clears the browser's view also when the server did not confirm the logout.

The next step is to run each one against the stack, and to bring the visible changes to the owner, because the visible website changes only with the owner's approval.

## 1676. A server database set back in time, and a client history that cannot be told from the real one, are not supported

Found on 2026-11-27, in the fold of the first review round of the plan `go-s4-contract`.

Link revision 2 makes a result wait for the events before it, and gives no command to a new client process before its past is applied. Both rules compare the client's event numbers with the mark that the server saved.

1. When the server's database is restored to an earlier state, the server's mark is behind the client's history, and results and events that the server once applied arrive again. No mechanism reconciles the two stores.
2. When a client's saved state is replaced by one whose numbering cannot be told from the real one, the server cannot detect the loss.

3. When the server's database is restored to an earlier state, the website can also hold request keys that the server no longer knows, and repeats a request that the server once answered.

None of these is promised by a check of wave 1 or of sprint 4. Support needs a design for reconciling history and results across the two stores. A client whose history is behind the server's mark is covered: the Machines page names it, and the owner restores the client's saved state or removes the machine and joins it again.

## 1677. A path that the owner types is stored before any filter sees it

Found on 2026-11-27, in the review of the plan `go-s4-server-projects` (threat-r1 04).

The one filter for what leaves a machine runs on the client. A path that the owner types into "Add repository" travels the other way: the website sends it to the server, and the server stores it in the folder operation and in the waiting command before the client reads it.
What must hold: a credential that is pasted into the path field by mistake is not kept by the server longer than the operation needs it, and never reaches a log or a watch.
Sprint 4 keeps the stored path as it is. The operation and its command are retired one day after they settle. Protecting the waiting payload needs encryption of stored commands, which is a design of its own.

## 1678. Two tests of the longest resolved folder path skip on Linux

Found on 2026-11-27, in the build of item 4 of the plan `go-s4-client-folders`.

The contract allows a resolved folder path of up to 8,192 bytes. The subtests `resolved_path_of_8192_bytes` and `resolved_path_of_8193_bytes` of `TestInspectFolderRefusals` in `src/client/internal/folders/checkout_test.go` build a checkout at that depth, and skip when the file system refuses the folder. They skip on the Linux host of the build.
The builder checked the rule that compares the length by itself, and it accepts 8,192 bytes and refuses 8,193.
What is missing: a run of both subtests without a skip on a machine whose file system holds such a path, or a fixture that reaches the boundary another way. The plan asks for a run with no skip.
Since 2026-11-27 the test `TestCheckoutReviewResolvedPathLimit` reaches the boundary without a deep folder, so the rule itself is tested without a skip. The two older subtests still skip.

## 1679. The client hands a checkout's whole Git configuration to a Git process before it removes credentials

Found on 2026-11-27, in the review of item 4 of the plan `go-s4-client-folders` (post-4 5).

The client reads the origin of a checkout by passing the checkout's configuration to the installed `git config` and reading the listing back. A password inside an origin address is removed before the address is reported, and it reaches no log and no report.
What must hold: a credential in a checkout's configuration stays inside the client process. Today it is also present in the memory of the Git process that parses the configuration. Where: `src/client/internal/folders/` (the origin reader).
The fix is to parse and clean the configuration inside the client. It is a minor finding, and it does not block sprint 4.

## 1680. Two gaps in the tests of the Projects tables

Found on 2026-11-27, in the review of item 1 of the plan `go-s4-server-projects` (post-1 1 and post-1 2). The review's verdict was to ship, and the tables themselves are right.

1. No test deletes a repository that a settled operation points at, and then checks that the operation still holds its target identifier and its reply. A change that deleted such operations with their repository would pass.
2. The tests of the two partial indexes of `folder_operations` check the key columns and that a condition exists, and not which condition. The two conditions could be swapped unnoticed.

Where: `src/server/internal/projects/migrate_test.go`. Items 3 and 6 of the plan use both properties, and their tests are the natural place to close the gaps.

## 1681. Four minor findings on the private stack fixture of the tests

Found on 2026-11-27, in the review of item 1 of the plan `go-s4-stack-checks` (post-1c 4, 5, 6 and 8).

1. `deploy/up.sh --until vault` cannot run under the fixture, because that route sets the default port, and the refusal names the wrong cause.
2. The fixture compares the candidate checkout before and after a build, and not the tree of the earlier revision that it also builds from.
3. The guard in front of `curl` accepts a path outside the fixture's folder for a cookie file and for a request body.
4. Closing the fixture removes its two image tags and leaves the build cache and untagged layers. The check of the Compose model reads mounts and bindings only.

Where: `deploy/test/sprint4-fixture.sh`. None of the four lets the fixture act on a stack that it did not create.

## 1682. The Files editor keeps unsaved text outside the workspace

Found on 2026-11-27, in the repair of item 1 of the plan `go-s4-web-repositories`.

The Files editor of the website holds unsaved text in a map that belongs to the page and not to the workspace. The map is keyed by worktree and path. A second sample workspace reuses the identifiers of the first and can show its unsaved text.
Where: `src/frontend/src/screens/files.tsx`. A real server sends no worktree in sprint 4, so the real workspace is not affected today. The map must move into the workspace before Files reads real data.

## 1683. No test requires a replayed held receipt to pass on its callback's error

Found on 2026-11-27, in the review of the Store items of sprint 4 (post-store 1). The review's verdict was to ship, and the code is right.

When a retry finds its held receipt, the Store calls the caller's function under the receipt's lock. If that function fails, the Store returns the error and rolls back what the function wrote. No test requires this. A change that dropped the error and committed the function's writes would pass the whole Store package.
Where: `src/server/internal/store/held_receipts_test.go`. The missing test requires the error, no reply, the first operation and receipt still present, and no row or feed reference from the failed call.

## 1684. A checkout that borrows objects from another repository is refused

Found on 2026-11-27, in the repair of item 4 of the plan `go-s4-client-folders`.

The client refuses a checkout as not readable when its object folder names another object store, or when a folder or file below its Git folders is a link. A clone made with a shared or reference object store is such a checkout. The refusal is deliberate: the client reads no file and no object outside a checkout and its own Git folders.
Where: `checkObjectFolder` in `src/client/internal/folders/checkout.go`. A linked worktree of a normal repository is still admitted. What is missing is a decision of the owner on whether such clones are ever admitted, and how.

## 1685. Three limits of the rule that a checkout cannot make the client read outside itself

Found on 2026-11-27, in the second review of item 4 of the plan `go-s4-client-folders` (post-4b 1, 2 and 3). The first review's cases are closed and tested. The owner's standing decision is that a security finding does not block the build, so these three are recorded and item 4 is closed.

What must hold: the client and the Git process it starts read no file and no object outside a checkout and its own Git folders, from discovery until the last status command has ended.

1. The check of the object folder must classify every entry, also on a file system that does not report the type of an entry with its name.
2. The object folder that Git reads must be the one that was checked, for as long as Git reads it. Today the check ends before Git starts.
3. A Git folder that a checkout names must belong to that checkout before the client reads it. Today only a linked worktree is checked against its main repository; a link at `.git`, a separate Git folder and a submodule are not.

Where: `checkObjectFolder`, `checkoutView.prepare` and `checkoutDirectories` in `src/client/internal/folders/checkout.go`. Item 5 of the plan runs status commands on the same view, so point 2 covers them as well.

## 1687. Some late answers of sample screens can still reach the current workspace

Found on 2026-11-27, in the build of item 2 of the plan `go-s4-web-repositories`.

The website now drops a discovery answer, a sign-in answer and a sample workflow copy that arrive after the server or the workspace changed. The builder looked for other late writers of the same kind and left these, because their files were outside the item:

1. The Map and Browser screens, and the copy action of the terminal, can show a message in the current workspace when an action of an earlier workspace ends.
2. The waiting confirmation dialog and the rename dialog can close the current dialog when an earlier request answers.
3. The sample account helper writes its answer to the current workspace.
4. The Design canvas channel keeps its last state after its view is gone.

Where: `src/frontend/src/screens/` and the shared toast and dialog actions. All of these screens show sample data only in sprint 4. Each must be bound to its workspace before its screen reads real data. Issue 1682 is the same kind of fault in the Files editor.

## 1688. Two gaps in the tests of the server fixture's observers

Found on 2026-11-27, in the review of item 8 of the plan `go-s4-server-link` (post-8 1 and post-8 2). The review's verdict was to ship, and the code is right.

1. No test makes the observer of a claimed send return an error. A change that dropped that error and sent the command anyway would pass.
2. No test faults an inventory event at the observer before its commit. A change that skipped the observer for such events would pass.

Where: `src/server/servertest/link_v2_test.go`. The tests of the paired fixtures in `src/linktest/` use both observers in a later wave, and are the natural place to close the gaps.


## 1689. Four minor findings on the website's session handling

Found on 2026-11-27, in the review of item 2 of the plan `go-s4-web-repositories` (post-2c 1 to post-2c 4). The review's verdict was to ship.

1. No test completes an approval while its own dialog is still open and then checks that the machine rows are exactly what the machine watch last sent. A change that let the approval write a row itself would pass.
2. After an approval, the machine's row is expanded only when the watch delivered the row before the approval answered. The same action gives two different screens.
3. A map or preview request that the server refuses as not signed in shows an error and retries. Only a machine request or the machine watch ends the session. Items 3 and 6 of the plan must send their requests through the same path.
4. A sign-out request that fails or times out is dropped. The page shows Login, and the server may still hold the session. A message for this case is a visible change, and needs the owner's approval.

Where: `src/frontend/src/actions.ts` and `src/frontend/src/server/sync.ts`. The test writer of item 3 adds the tests of points 1 and 2 and the case of point 3 that falls on item 3.

## 1690. No test makes a report callback of a part fail

Found on 2026-11-27, in the review of item 1 of the plan `go-s4-server-link` (post-1 1). The review's verdict was to ship, and the code is right.

A part registers a function that the link calls for a report, inside the link's transaction. When that function fails, the link returns the error, and the write rolls back. The tests fail only an admission function. A change that dropped the error of a report function would pass.
Where: `src/server/internal/link/parts_test.go`. Item 4 of the plan `go-s4-server-projects` wires the first real report function, and its tests are the natural place to close the gap.

## 1691. Three more limits of the same rule, in the status of a checkout

Found on 2026-11-27, in the review of item 5 of the plan `go-s4-client-folders` (post-5 1, 2 and 3). The owner's standing decision is that a security finding does not block the build, so these three are recorded and item 5 is closed. Issue 1685 holds the first three limits.

What must hold: while the client reads the status of a checkout, the Git process it starts reads no file outside that checkout and its own Git folders.

1. The status of a parent checkout must not make Git read the Git folder of a submodule before the client has checked that submodule.
2. The check for content filters must read attribute files only from inside the checkout, also when a folder on the way to a tracked file leads elsewhere.
3. The comparison of tracked files must read the file that was checked, also when the checkout changes during the comparison.

Where: `workingTreeClean` and the status commands in `src/client/internal/folders/status.go`. One repair covers this issue and points 2 and 3 of issue 1685: Git runs on a private copy that the client filled through its own bounded reads, or inside a boundary of the operating system.


## 1692. Two gaps in the tests of the website's watches and folder requests

Found on 2026-11-27, in the review of items 3 and 5 of the plan `go-s4-web-repositories` (post-3 1 and post-3 2). The review's verdict was to ship, and the code is right.

1. No test queues a frame of the machine watch, switches to another signed-in session, and then lets the frame through. A change that applied such a frame to the new session would pass.
2. No test lets a folder request start after its intent has expired. A change that sent such a request anyway would pass.

Where: `src/frontend/e2e/repository-watch.spec.ts` and `src/frontend/e2e/folder-calls.spec.ts`. The test writer of item 6 of the plan, which calls the folder requests from the dialog, adds both.

## 1696. Two smaller points of the client's stop for recovery

Found on 2026-11-27, in the review of item 3 of the plan `go-s4-client-folders` (post-3c 2 and post-3c 3). The major finding of that review, that every failure to open the store counts as damaged history, is repaired in the build and is not part of this issue.

1. A store file that is unsafe, for example one that others can read, ends the client with exit 1 and the one line "Could not use client.db." The line does not say what to change. A service that restarts on failure then retries without end. This was so before item 3.
2. Several checks of the replay validation cover each other, so no test can tell whether one of them is missing. Nothing behaves wrongly today. A comment at each check should say that the overlap is intended.

Where: `stopForStore` in `src/client/internal/link/session.go`, `validateReplay` and `validateReplayBatch` in `src/client/internal/link/replay.go`, and the unit file of the client's service for the restart limit.

## 1697. Three limits of the client's outgoing filter

Found on 2026-11-27, in the review of item 7 of the plan `go-s4-client-folders` (post-7 1 to post-7 3). The owner's standing decision is that security hardening does not block the build, so the item is closed and these are recorded here.

What must hold:

1. Text that the filter has masked contains no registered value, also when the mask marker itself joins the text around it.
2. A command identifier that becomes a registered value while its work runs is not written again into a receipt.
3. When two registered values overlap in a text, the masked span covers both, in whole text and across pieces.

Where: `MaskText`, `TextStream.Push` and the matcher in `src/client/internal/link/filter.go`, and the scan settlement in `src/client/internal/link/commands.go`. Each point needs a test in `src/client/internal/link/filter_test.go` or beside it.

## 1699. Three smaller points of the server's replay and promotion

Found on 2026-11-27, in the review of item 5 of the plan `go-s4-server-link` (post-5c 1 to post-5c 3). The review's verdict was to ship, and the code is right.

1. The tests of the claim fence and of the send fence use a machine that never had a ready run. A change of the readiness query to "some run was ready once" would pass. The case that matters is a machine whose earlier run is ready and whose newer run is admitted and still replays.
2. The recovery test promotes the run in its own fixture unless the variable `LGTM_TEST_LINK_STREAM_PROMOTION` is set to 1, and nothing sets it. Since item 5 the event write promotes the run, so the fixture promotion and the variable can go, and the test then always requires the strict order.
3. The server checks that a stream is still current before it sends an acknowledgement, in a read of its own. A removal that commits between that read and the send still lets one acknowledgement out. An acknowledgement changes nothing on the machine. The contract says that a removed machine receives no acknowledgement after the removal commits; its wording should say that this covers acknowledgements that begin after the commit. The check also costs one database read for each event.

Where: `src/server/internal/link/run_gate_test.go` and `recovery_v2_test.go` for points 1 and 2; `dispatch` in `src/server/internal/link/stream.go` and the Removal section of the link contract for point 3. The test writer of item 7 of the plan makes the changes of points 1 and 2.

Points 1 and 2 were closed on 2026-11-27 by the tests of item 7 of the plan. Point 3 stays open.

## 1702. Four smaller points of the server's folder route and sweep

Found on 2026-11-27, in the review of item 7 of the plan `go-s4-server-link` and of the repair of its item 6 (post-7c 1 to post-7c 4). The review's verdict was to ship.

1. The receive limit of 65,536 bytes is checked against the size on the wire. A request of exactly that size that grows when it is compressed is refused, although the contract says the limit applies after decompression. The client does not compress its requests, and a real event stays near 49,152 bytes. Either the server measures the decoded request, or the contract says that the limit also applies to the size on the wire. A test with padding that does not compress decides it either way.
   Decided on 2026-11-28: the contract says that the limit applies to both sizes. The wording is changed with the contract plan of `docs/specs/2026-11-28-server-authority-on-history-design.md`.
2. The retention pass of the sweep stops at the first machine whose delete fails. The timeout pass already goes on to the other machines; the retention pass should do the same, with a test that fails one machine's delete.
3. No test fails when the sweep tries a failed machine again on every later page. A case with more than 64 due commands for the failing machine closes the gap.
4. A folder report that is applied does not refresh the time the machine was last heard. Facts and harness reports do. Heartbeats keep the time fresh, so the effect is on the Machines screen only.

Where: `src/server/internal/transport/link_stream.go` and the read limit in `src/server/internal/api/server.go` for point 1; `src/server/internal/link/outbox_sweep.go` and `sweep_review_v2_test.go` for points 2 and 3; `src/server/internal/link/inbox.go` for point 4.

## 1703. Three smaller points of the client's bounded screening

Found on 2026-11-27, in the review of the repair after review 10 of the plan `go-s4-client-folders` (post-11c 5 to post-11c 7). The three major points and the test gaps of that review go through a repair.

1. One stalled read of the sign-in file holds the only screening slot. Every later folder command then fails at once until the read returns, and the owner sees no reason. The plan should say that this is the intended bound, the client should give a diagnostic code, and a test should show that the next command recovers after the read returns.
2. The one-second limit for screening a folder report starts before the link's loop picks up the finished screening. A busy loop can fail a report that was screened in time. The result is safe and needlessly lossy.
3. Local text waits while samples overlap. Under a steady stream of overlapping refreshes a log record runs out of time and is dropped without a trace. The client should count dropped records and write one summary line when screening recovers.

Where: `src/client/internal/link/commands.go`, `folder_command.go`, `outbox.go` and `filter.go`, and `Handle` in `src/client/internal/app/outgoing.go`.

## 1704. Two smaller points of the durable Projects operation

Found on 2026-11-27, in the review of item 2 of the plan `go-s4-server-projects` (post-2 1 and post-2 2). The review's verdict was to ship.

1. While a call waits for its result it reads the operation in a read-only transaction. When the database does not confirm that read, the caller is told that the database did not confirm whether the write committed, although the accepting write is committed. A retry with the same key recovers the result. The waiting read should answer with the fixed sentence for an unavailable database.
2. The test of the 25-second wait starts its clock before the acceptance and allows up to 32 seconds. A wait limit of 30 seconds passes. The test should observe the limit from the first read after the acceptance, with a small allowance.

Where: the error mapping in `src/server/internal/projects/errors.go` and the waiting read in `operations.go` for point 1; `TestProjectOperationDeadlineAndDisconnect` in `operations_test.go` for point 2.

## 1705. A watch can start one more frame after its session has ended

Found on 2026-11-27 in the review of item 7 of the plan `go-s4-server-projects` (`attack/post-build-7.md`, post-7 1).
The contract says that a watch needs a session for as long as it is open.
The shared watch checks the session when it reads a change, and then loads the record that it sends.
A sign-out or an expiry that commits between that check and the first write of the frame does not stop the frame.
The watch ends with the fixed answer at the next change.
The point belongs to the shared watch in `src/server/internal/watch/`, so it holds for the machines watch too.
This is security hardening, and it does not block the build.
What must hold: the permission to start a frame is ordered with sign-out and expiry, and a record that finishes loading after the session ended is refused before its first write.

## 1706. Two smaller points of the repository watch

Found on 2026-11-27 in the review of item 7 of the plan `go-s4-server-projects` (`attack/post-build-7.md`, post-7 2 and post-7 3).

1. A watch that falls behind while a large frame is half written ends with a closed connection, not with the fixed answer that the watch fell behind. The website opens the watch again after either ending, and the new watch gets a complete list, so a person sees no difference. A fixed answer cannot follow a frame that was cut off. The contract should say that a closed connection is also a signal to open the watch again, and a test with the real writer should cover both endings. The test goes into item 8 of the plan; the sentence in the contract waits for the next change to the contract.
2. The tests of a watch that is opened without a session, or with an old one, check the status and not the sentence. The code sends the right sentence today. The assertion goes into the tests of item 8. Closed on 2026-11-28: `TestProjectWatchEntryRefusalSentence` checks the sentence.

## 1707. Two gaps in the tests of removing a machine's repositories

Found on 2026-11-27 in the review of item 6 of the plan `go-s4-server-projects` (`attack/post-build-6.md`, post-6 1 and post-6 2).
The code is right in both points today, and the tests would not notice if it stopped being right.

1. The tests pass when the refresh reference of a large removal is committed in a write of its own. It must commit with the removal, so that a removal that fails later leaves no refresh behind. The combined startup case of item 8 should fail a write after the refresh is recorded and require the feed position to stay unchanged.
2. The case without a pending command leaves an open Add and no open Inspect. Both kinds of open operation must fail with the fixed refusal when their machine is removed. Closed on 2026-11-28: `TestProjectMachineRemovalFailsOpenOperationsWithoutCommands` covers both kinds.

## 1708. Three smaller points of the Projects routes

Found on 2026-11-27 in the review of the router part of item 8 of the plan `go-s4-server-projects` (`attack/post-build-8a.md`).
The routes behave as the plan says today.

1. The tests pass when the two unary routes stop requiring the protocol version header. Each unary route needs a case without the header that expects the fixed refusal and no call of the handler. Closed on 2026-11-28: `TestProjectRouterUnaryRequiresProtocolVersion`.
2. The tests count that a write deadline is set and cleared, and do not check its length. A case should require the deadline to lie within the shared send budget. Closed on 2026-11-28: `TestProjectRouterWatchWriteDeadlineWithinSendBudget`.
3. A message above the 32-kibibyte limit is refused only after the transport has read the rest of it. A signed-in sender that pauses after the limit delays the refusal. What must hold: the refusal can be returned before the sender has finished the body. This is hardening, and it does not block the build.

## 1711. Two gaps in the startup tests of Projects

Found on 2026-11-28 in the review of the startup part of item 8 of the plan `go-s4-server-projects` (`attack/post-build-8b.md`).
The code is right in both points today.

1. The startup tests pass when the server's startup discards the error of registering the Projects routes with the link. A case should make a route overlap inside the assembled startup and require the fixed diagnostic, no worker started and no listener opened.
2. The case of lag during a half-written frame on a real socket accepts a frame that is completed before the fixed answer. The watch's own held-writer test does catch a send that ignores cancellation. The socket case should also observe that lag interrupts the write that is in progress.

## 1712. A paired test bounds the server's wait by the test's own clock

Found on 2026-11-28 in the second review of the paired tests of sprint 4 (`attack/post-build-p4.md` of the plan `go-s4-server-projects`, post-p4 2).
The case `TestSprintFourFolderSettlement/R7/DisconnectBeforeDelivery` requires the refusal within 28 seconds of the accepted row, while the server waits 25 seconds.
The test reads its clock after it has received the refusal. A test process that is held for more than three seconds at that moment fails the case, although the server is right.
The reviewer needed a pause of six seconds to show it. The bound stays, because it is what catches a server that waits 30 seconds.
What would close it: a clock that the test controls inside the server's wait, which is a change to the program and not to the test.
Where: the timing assertion of that case in `src/linktest/sprint_four_settlement_test.go`, and the wait of `src/server/internal/projects`.

## 1713. A long machine name pushes the machine detail off a phone screen

Found on 2026-11-28 in a dry run of the deployed repository check, with a machine whose name was 53 characters long.
On a phone, the Machines table becomes as wide as the machine's name, and the detail below the row takes the same width.
The paths of the watched folders then run past the right edge of the screen, although they wrap when the name is short.
On a desktop the same name pushes the last columns of the table out of view.
What must hold: a long name wraps or is shortened inside the screen's width, so that the detail stays readable. The form is a visible change.
Where: the Machines table and `MachineDetail` in `src/frontend/src/screens/service.tsx`.

## 1714. A machine raises its own event mark through the numbers it reports in Hello

Found on 2026-11-28 while designing the rule that the server is the authority on a machine's history.
The server takes the acknowledged number that a client reports in Hello when its own mark is lower.
What must hold: only a stream whose Proof verified can raise a mark, a machine can raise only its own mark, and the raise happens under the lock of that machine in the admitting write. The server checks the reported numbers against each other and against the range of event numbers before it uses them.
A machine that reports a number it never reached harms only its own record. This is security hardening and does not block the build.
Where: the admission of a stream in `src/server/internal/link/`, once the server plan of `docs/specs/2026-11-28-server-authority-on-history-design.md` is built.

## 1715. No rule says what a machine shows when its event numbers are used up

Found on 2026-11-28 in the fold of the plan `go-hist-contract`.
The highest event number is 2^63 - 1. A client that reaches it stops, as it does today, also after a Welcome at that mark.
The history design of 2026-11-28 gives no standing on the website and no way back for that state.
A machine does not reach the number by honest work. It can be reached through a raised mark (issue 1714).
What must hold, once someone decides it: the website says what happened to such a machine, and removing and enrolling it again stays the way out.
Where: `src/client/internal/link/` and the Machines page.

## 1717. Two limits of the server's history reset that the plan leaves outside the build

Found on 2026-11-28 in the fold of the plan `go-hist-server`.

1. The log line of a reset or of a raised mark is written after the admitting write is confirmed. When the database commits and its answer is lost, the write holds and the line is missing. The next admission reads the committed state and finds nothing to do, so it writes no line either. What must hold, if this matters to an operator: a reset can be found afterwards, from the command records that ended as `history_restored`, without the log.
2. A watch that resumes from an earlier position gets the machine's record as it is now, with the failed-request list of now. It does not get the list as it was at each earlier position. This is how the Machines watch works for every field. An entry that arrived and left while a page was away is never shown to that page.

Neither blocks the build.
Where: `src/server/internal/link/handshake.go` for point 1, and the projection of the machine record in `src/server/internal/machines/` for point 2.

## 1718. A folder replaced at the same path with the same first commit is not detected before a lead starts

Found on 2026-11-28 in the review of the plan `go-s5-contract`.

Sprint 5 refuses a start when the reserved folder was redirected to another folder, and when a managed process already owns the folder on disk. The runner opens the reserved folder and starts the lead in that opened folder.
It does not notice a folder that was deleted and made again at the same canonical path from a clone with the same first commit, between the attachment and a later start.

What must hold: a lead starts only in the folder that was attached, or the start is refused with the reason that the folder changed.
Where: the identity of a folder that the client saves at attachment in `src/client/internal/folders/`, and its comparison at the start in `src/client/internal/runner/`.
It does not block the build of sprint 5.

## 1719. A test of the machine records fails under load because it waits 20 milliseconds for a lock

Found on 2026-11-28 in a run of the whole test gate while eleven workers used the computer.

`TestKeyedCallsReplay/lock_timeout_can_be_retried` in `src/server/internal/machines/records_test.go` installs a trigger that sets a lock timeout of 20 milliseconds. After the test releases its lock, the repeated call can still time out when the computer is busy, and the test then reports that the database was busy.
The test passed three times out of three when it ran alone, and in the run of the server's packages alone. The code under test is not at fault.

What must hold: the repeated call of the test does not depend on a wait of 20 milliseconds on a busy computer.
Where: the fixture trigger of that test.
It does not block the build.

## 1720. A test fixture that runs Git follows Git settings of the environment and can write to the developer's checkout

Found on 2026-11-28. A whole-tree test run was started with the Git directory of a scratch copy in its environment. A fixture that makes a repository for a test then wrote a commit named "Fixture" onto the working branch and the setting `core.worktree` into the shared checkout. The branch and the setting were restored the same quarter of an hour, nothing was pushed, and no work was lost.

What must hold: a fixture that runs Git clears the Git variables it inherits (`GIT_DIR`, `GIT_WORK_TREE`, `GIT_INDEX_FILE` and the shared configuration overrides) and works only inside its own temporary folder, so that no environment can turn a test into a write to a real repository.
Where: the fixtures that call `git` in `src/client/internal/folders/`, `src/linktest/` and `deploy/test/`.
It does not block the build.

## 1721. The test of service discovery accepts a comment that says the opposite

Found on 2026-11-28 by the review of item 5 of the contract of sprint 5. The test of the comment on the list of services looks for the two service names, a reply that is not a sample, real-agent mode and a requirement word in one sentence. It does not check which way the sentence points. A comment that says the two names disable real-agent mode passes.

What must hold: the test pins the clause that says the two names enable real-agent mode, as one unit, and a comment that reverses it fails.
Where: `src/contracts/service_discovery_test.go`, the test `TestSprintFiveServiceDiscovery`.
It does not block the build. The comment in the contract is correct today.

## 1724. The adapter reports a sign-in as valid when it has expired

Found on 2026-11-28 by the adapter preflight of the client runner on a host whose Claude Code sign-in had expired. The adapter reported the state authenticated, opened a session and changed its mode. The first prompt then failed with the protocol's authentication error.

What must hold: the server and the website treat a harness description that says signed in as a claim, not as proof. A first goal that fails with the authentication error ends the start with the reason signed out, and the next description of that machine is requested again.
Where: items 5 and 7 of the plan `go-s5-client-runner`; item of the harness choices in the plan `go-s5-server-agents`.
It does not block the build.

## 1725. The test of the binary decode marker does not check that other unknown fields survive

Found on 2026-11-28 by the review of item 8 of the plan `go-s5-server-agents`. The built decoder removes only the reserved marker and keeps every other unknown field. The frozen test checks that the marker disappears and that the handler runs. It does not check what the handler receives beside the marker.

What must hold: a valid request that carries the marker and unrelated unknown fields reaches its handler with exactly those unrelated fields, including a field whose payload contains bytes shaped like the marker. A decoder that clears all unknown fields on a match must fail a test.
Where: `TestAgentRouterRoutesAndDiscovery` in `src/server/internal/api/agents_test.go`; the decoder in `src/server/internal/api/session_decode.go`.
It does not block the build.

## 1726. The test of the link schema of sprint 5 never stages a result for a new action

Found on 2026-11-28 by the review of the schema part of item 1 of the plan `go-s5-server-link`. The migration as built stores a staged result for each of the six new actions. The frozen test probes the staging rule only with the actions of revision 2.

What must hold: for each of the six new actions, a dispatched command can durably stage a result whose last event number is ahead of the mark of the server, and the outcome and the event number read back. A schema that allows staging only for the four older actions must fail a test.
Where: `TestSprintFiveLinkSchema` in `src/server/internal/link/migration_v3_test.go`; the tests of items 2 and 3 of the same plan may cover it instead.
It does not block the build.

## 1727. The test of the unique holder of a folder covers only folders without a saved first commit

Found on 2026-11-28 by the review of item 1 of the plan `go-s5-server-projects`. The index as built is unique for every holder that is set. The frozen fixture leaves the first commit absent on every row, so an index limited to rows without a first commit would also pass.

What must hold: two folders with saved first commits cannot have the same holder, and neither can a folder with a saved first commit and one without. Both attempts fail with the unique violation of PostgreSQL.
Where: `TestSprintFiveProjectSchema/UniqueHolder` and `/Indexes` in `src/server/internal/projects/sprint_five_schema_test.go`.
It does not block the build.

## 1728. Two cases of the project schema test depend on a sibling case for their setup

Found on 2026-11-28 by the review of item 1 of the plan `go-s5-server-projects`. The schema is installed inside the case `Manifest`. Selecting `UniqueHolder` or `HistoricalReferences` alone fails at a missing column, which can be mistaken for the proof of a mutation.

What must hold: the parent fixture applies the manifest, the case `Manifest` keeps the check of the repeated application, and every case passes when selected alone.
Where: `TestSprintFiveProjectSchema` in `src/server/internal/projects/sprint_five_schema_test.go`.
It does not block the build.

## 1729. No browser test observes the session cookie on a request to the agent service

Found on 2026-11-28 by the review of item 1 of the plan `go-s5-web-agents`. The built client of the agent service uses the shared transport with credentials. The frozen tests of item 1 read the capability before sign-in and never observe a signed-in request to the agent service. A client that omitted credentials would pass them.

What must hold: the first signed-in watch of the agent service in a browser test requires the fixture to receive the session cookie before it sends the first snapshot.
Where: the tests of item 2 of the plan `go-s5-web-agents`; `src/frontend/src/server/api.ts`.
It does not block the build. The task of the test writer of item 2 names it.

## 1732. No test of the release of a lead's folder reports the repository's commit against a different saved first commit

Found on 2026-11-28 by the review of item 3 of the plan `go-s5-server-projects`. The release keeps the first commit that the checkout has saved. The frozen tests cover a conflicting report while the repository has no commit, and a repository commit while the checkout has none. No case seeds two different commits and reports the repository's one. A release that overwrote the checkout's commit in that case would pass.

What must hold: a release case seeds different commits on the repository and on the checkout, reports the repository's commit, and requires the cleared hold, both original values and no feed reference.
Where: `src/server/internal/projects/lead_lifecycle_test.go`; `src/server/internal/projects/lead_lifecycle.go`.
It does not block the build.

## 1734. Only the last folder of the path of the guard journal is checked for its owner and mode

Found on 2026-11-28 by the review of item 4 of the plan `go-s5-client-runner`. The guard journal checks the owner and the mode of its own folder. It does not check the folders above it.

What must hold: every folder from the state root down to the journal folder is owned by the user of the service and is not writable by another account.
Where: `src/client/internal/runner/guard_journal.go`; the state package of the client.
It does not block the build.

## 1735. The replay tests of project creation do not vary the machine, the repository, the harness or the model alone

Found on 2026-11-28 by the review of item 2 of the plan `go-s5-server-projects`. The receipt of a creation fingerprints the whole request, and the built code includes all fields. The replay test changes the model and the effort together and never changes the machine, the repository or the harness. A fingerprint that left out those four fields would pass every test.

What must hold: one case per field reuses a committed key with only that field changed, gets the conflict reply and creates no second start.
Where: `src/server/internal/projects/create_project_test.go`; `src/server/internal/projects/create_project.go`.
It does not block the build.

## 1736. The readiness double of the project creation tests ignores which machine was asked about

Found on 2026-11-28 by the review of item 2 of the plan `go-s5-server-projects`. The built code asks about the machine it has locked. The test double discards that argument. A call that passed another identifier would pass every test.

What must hold: the double opens the gate only for the machine chosen for the start, also in the evidence cases that switch machines.
Where: `src/server/internal/projects/create_project_test.go`. Item 5 of the plan `go-s5-server-link` brings the real provider.
It does not block the build.

## 1737. The table of all projects has no decided text for a project whose machine was removed

Found on 2026-11-28 by the test writer of item 2 of the plan `go-s5-web-agents`. A project is kept after its machine and its folder are removed. The table of all projects looks up the machine of every project and expects to find one. The plan names the kept record and the links of the tree, and it does not say what the machine cell shows for such a project.

What must hold: the owner decides what the machine cell shows, and the table renders such a project without an error.
Where: `src/frontend/src/screens/home.ts`; items 7 and 8 of the plan `go-s5-web-agents`.
It is a change of a visible screen and waits for the owner.

Decision of the owner on 2026-11-28: the machine cell shows the name of the removed machine in muted text.
What remains: the project record keeps the name of its machine after the removal, or the website keeps it, and the table shows it muted. Item 7 of the plan `go-s5-web-agents` carries this.

## 1738. A stopped Git helper leaves its temporary folder behind when a repository is made at a long path

Found on 2026-11-28 by the second review of item 2 of the plan `go-s5-client-runner`. For a long path the helper makes the repository in a temporary folder first. That folder is outside the staging folder that the caller retires, and only the helper removes it. When the caller stops the helper after a timeout, one folder named `lgtm-git-init-*` stays.

What must hold: the caller owns the temporary folder and retires it after the helper has exited or was stopped.
Where: `src/client/internal/folders/make_repository.go`, `initLongRepository` and `RunRepositoryInit`.
It does not block the build.

## 1739. No test observes the two directory flushes of repository creation with the default flush

Found on 2026-11-28 by the second review of item 2 of the plan `go-s5-client-runner`. The flush tests replace the flush with their own function. A default that returned success without flushing would pass every test.

What must hold: one native test observes both directory flushes while the option is unset.
Where: `src/client/internal/folders/make_repository_test.go`; `src/client/internal/folders/make_repository.go`.
It does not block the build.

## 1740. No test retries an open repository creation while its machine is offline

Found on 2026-11-28 by the review of item 4 of the plan `go-s5-server-projects`. A retry with the original key waits for the original outcome, also after the machine has disconnected. The built code does that. The frozen test retries an open creation only while the machine is connected, and it disconnects the machine only after the result is saved. A retry that asked for a connected machine first would pass.

What must hold: one case disconnects the machine while the creation is open, retries with the original key, and observes the wait on the original operation.
Where: `src/server/internal/projects/create_repository_test.go`; `src/server/internal/projects/operations.go`.
It does not block the build.

## 1741. No test saves an older project while the project watch is open

Found on 2026-11-28 by the review of item 8 of the plan `go-s5-server-projects`. Each save on the project watch carries the complete record of the project that the feed names. The built code loads that project. The frozen tests save only the newest project, so a loader that returned the newest project for every save would pass.

What must hold: one case saves an older project while two or more projects exist, and the watch delivers the record of that project.
Where: `src/server/internal/projects/project_watch_test.go`; `src/server/internal/projects/project_watch.go`.
It does not block the build.

## 1742. A large tool result ahead of its update kind ends the agent

Found on 2026-11-28 by the third review of item 6 of the plan `go-s5-client-runner`. The decoder of the client skips the large fields of a tool record only after it has read the kind of the update. The pinned adapter writes the kind first, so this order does not occur today. Another adapter, or a later version of this one, that writes a `content` of 20,000 bytes or more before the kind would end the agent.

What must hold: a tool record is classified the same way in any order of its members.
Where: `src/client/internal/runner/acp_decode.go`.
It does not block the build.

## 1744. A large reply or an unknown notification on the output path ends the agent

Found on 2026-11-28 by the third review of item 6 of the plan `go-s5-client-runner`. The output reader of the client bounds every frame the same way. A reply of 100,000 bytes, or a notification of an unknown method with more than about 8,000 bytes of parameters, ends the agent. Nothing calls this reader outside tests yet, so it is not known whether such frames reach it.

What must hold: when item 5 of the plan wires the dispatcher, replies never reach this reader, or an unknown method is skipped without being recorded.
Where: `src/client/internal/runner/output.go`; `src/client/internal/runner/acp.go`.
It does not block the build. Item 5 of the plan carries it.

## 1745. Any failed append of an output record ends the agent

Found on 2026-11-28 by the third review of item 6 of the plan `go-s5-client-runner`. The client ends the agent with the reason other when the event buffer refuses a record. The plan states that rule for a stale screening and for a repeated candidate only. A short local error of the event buffer would end a healthy agent.

What must hold: the plan states which refusals end the agent, and the code ends it for those only.
Where: `src/client/internal/runner/output.go`; `.plans/plans/go-s5-client-runner/plan.md`.
It does not block the build.

## 1746. No test of the lead list uses a lead whose state revision differs from its thread head

Found on 2026-11-28 by the review of item 7 of the plan `go-s5-server-agents`. A lead record carries the thread revision at which its state last changed, so that the browser shows a state after the output that precedes it. The built code reads that revision. The frozen tests use only leads whose thread head and state revision are both 1, so a record that carried the thread head would pass.

What must hold: one case has a lead whose thread head is ahead of its state revision, and requires the state revision on the first snapshot and on a later save.
Where: `src/server/internal/agents/collection_watch_test.go`; `src/server/internal/agents/collection_watch.go`.
It does not block the build.

## 1747. A quit signal kills the guard supervisor before it writes the exit record

Found on 2026-11-28 by the second review of item 4 of the plan `go-s5-client-runner`. The supervisor of the process guard outlives an interrupt, a hangup and a termination signal. A quit signal, which a terminal sends on Control-backslash, still kills it. The group of the adapter then stays alive without an exit record, and recovery on the same boot refuses it.

What must hold: no signal that a terminal or a service manager sends on an ordinary stop ends the supervisor before the exit record is written. The quit signal joins the three that are caught, and the shutdown case of the test covers it.
Where: `src/client/internal/runner/guard.go`; `src/client/internal/runner/guard_test.go`.
It does not block the build.

## 1748. No test tells a caught signal from an ignored signal in the guard supervisor

Found on 2026-11-28 by the second review of item 4 of the plan `go-s5-client-runner`. The supervisor catches its shutdown signals. A caught signal returns to its default in the adapter that the supervisor starts, and an ignored signal would stay ignored there. The tests pass when the signals are ignored instead, although the adapter would then never receive its termination signal.

What must hold: one case requires that the adapter started by the supervisor has the default handling of the interrupt, hangup and termination signals.
Where: `src/client/internal/runner/guard_test.go`; `src/client/internal/runner/guard.go`.
It does not block the build.

## 1749. No test covers the lease check before the proof of an earlier boot is written

Found on 2026-11-28 by the second review of item 4 of the plan `go-s5-client-runner`. Recovery writes the proof for a record of an earlier boot only while it holds the lease that the journal names. The built code checks that. The tests pass when the check is removed.

What must hold: one case replaces the named lease file while recovery holds the old one, and requires that the record of the earlier boot is left without proof.
Where: `src/client/internal/runner/guard_test.go`; `src/client/internal/runner/guard_journal.go`.
It does not block the build.

## 1750. The item number of a lead's output is not checked for overflow before the write

Found on 2026-11-28 by the review of item 3 of the plan `go-s5-server-agents`. The plan asks for a capacity check before an item number is reserved. The built code adds one to a signed 64-bit number without that check, once for an identity and once more for a gap note. At the largest value the number wraps, and PostgreSQL refuses the write and rolls it back, so nothing wrong is saved. The caller gets a database error in place of the fixed error that the plan names.

What must hold: the reducer checks the capacity before it reserves either number and returns its fixed error. The rollback assertions stay at both boundaries.
Where: `src/server/internal/agents/output.go`; `src/server/internal/agents/output_test.go`.
It does not block the build.

## 1751. No test reads the subject of a permission refusal from a live frame of the thread watch

Found on 2026-11-28 by the review of item 3 of the plan `go-s5-server-agents`. A refusal note carries the masked subject of the permission request. The built code delivers it. The frozen tests read the subject from storage and from a replacement snapshot only, so a live frame without the subject would pass, and a viewer would see an incomplete refusal until the watch reopened.

What must hold: one case sends a real refusal report and requires the subject in the next live frame of the watch. The replacement assertion stays as a control.
Where: `src/server/internal/agents/thread_watch_test.go`; `src/server/internal/agents/thread_watch.go`.
It does not block the build.

## 1752. The project of an errored lead opens as a blank page in a workspace of the server

Found on 2026-11-28 by the review of item 2 of the plan `go-s5-web-agents`. Item 2 keeps an errored lead and shows links to its project on the Machines screen and in the All projects table. The project screen still follows the path of the sample data for an errored lead and reads the name of a machine that a workspace of the server does not hold. Following the link throws in the browser and shows no project. The same happens when the error arrives while the project is open. The plan gives the project route and the composer of a real workspace to item 7.

What must hold: item 7 reads the watched phase of the error and treats the machine as optional. Its tests open the project of a lead that errored after its start, once while the project is open and once on a fresh visit after the machine was removed, and require a rendered view and no page error.
Where: `src/frontend/src/ui.tsx`; `src/frontend/src/server/agent-records.ts`; item 7 of `.plans/plans/go-s5-web-agents/plan.md`.
It does not block the build. Item 7 of the plan carries it, and no real workspace is usable before item 7.

## 1754. A project without an assignment record shows the approval badge on its Settings tab

Found on 2026-11-28 by the review of item 2 of the plan `go-s5-web-agents`. A project of the server has no model assignment record. The Settings tab reads the empty assignment as one that waits for approval and shows its badge. The plan says that a badge without a record behind it is not shown.

What must hold: a project of the server without an assignment record shows the Settings tab without the badge, and a test of item 7 requires it.
Where: `src/frontend/src/app.tsx`; `src/frontend/src/server/agent-records.ts`.
It does not block the build. Item 7 of the plan carries it.

## 1755. The title of a tool call is cut before it is screened

Found on 2026-11-28 by the fourth review of item 6 of the plan `go-s5-client-runner`. The client cuts the title of a tool call and the subject of a permission note to their display length, and screens the text after the cut. The screening masks whole registered values only. Before the repair of the long titles, the whole title was screened first.

What must hold: the screening of a title sees the whole title, or the cut stays clear of every registered value, before the text becomes a row that the website shows. A test covers a tool title and a permission subject.
Where: `src/client/internal/runner/acp_decode.go`; `src/client/internal/runner/output.go`; `src/client/internal/link/filter.go`.
It is a security issue, so it does not block the build. It is also in the security list.

## 1756. No test settles a repository creation with one wrong identity

Found on 2026-11-28 by the review of item 5 of the plan `go-s5-server-projects`. The settlement of a creation command closes an operation only when the machine, the operation and the command all match. The built code checks all three. The frozen tests pass when any one of the three checks is removed, so a later change could let a settlement close the wrong operation.

What must hold: three cases settle a creation with a wrong machine, a wrong operation and a wrong command in turn, each with the other two right, and require that the operation stays open.
Where: `src/server/internal/projects/repository_reports_test.go`; `src/server/internal/projects/repository_settlement.go`.
It does not block the build.

## 1757. No test rejects a withdrawn model when the effort is left at the harness default

Found on 2026-11-28 by the review of item 3 of the plan `go-s5-web-agents`. A model that the machine has withdrawn must stay unavailable until the person changes the selection. The built resolver rejects it with any effort. The frozen test checks the withdrawn model with an explicit effort only, so a resolver that rejects it only then would pass.

What must hold: a case asks the resolver for the withdrawn model with the effort omitted and requires no result, at both widths.
Where: `src/frontend/e2e/agent-choices.test.ts`; `src/frontend/src/project-lead.tsx`.
It does not block the build.

## 1758. No test defers a repository creation with another creation's command

Found on 2026-11-28 by the review of item 6 of the plan `go-s5-server-projects`. A deferred settlement marks an operation only when the operation, the command and the machine all match. The built code checks all three. The frozen tests always supply the matching command, so they pass when the command comparison is removed; the wrong operation would then be marked and closed as unknown at the next inventory cutoff. Issue 1756 is the same gap in the ordinary settlement.

What must hold: a case with two open creations on one machine supplies one operation with the other's command and requires both to stay open and unmarked through the cutoff; the matching command then marks only its own operation.
Where: `src/server/internal/projects/repository_history_test.go`; `src/server/internal/projects/repository_settlement.go`.
It does not block the build.

## 1759. A receipt of an earlier cutover run stays after a later run of the same commit fails

Found on 2026-11-28 by the review of the repaired launcher of the plan `go-s5-stack-checks`. The launcher keeps the receipt of a cutover in a folder named by the commit and replaces it only after success. The record has no run identifier and no time, and nothing removes the old file when a run starts. A refused receipt also gives no reason: the validator's error output is discarded.

What must hold: a failed rerun for a commit leaves no receipt that reads as a pass, and a refused receipt names the failed condition without any field value. A test shows both.
Where: `deploy/test/checks-s5.sh`; `deploy/test/checks-s5-assertions-test.sh`.
It does not block the build. The second half of item 1 of the plan carries it, at the joint cutover.

## 1760. The folder of the cutover receipts is only partly checked as private

Found on 2026-11-28 by the same review. The launcher checks the owner and the write bits of the folder of one commit. The base folder above it is created under the process mask without a check, no test asserts a mode, and the file is renamed into place without a flush to disk.

What must hold: every folder of the receipt path below its base is owned by the user and closed to others, a test asserts the modes, and the file is complete on disk before the rename.
Where: `deploy/test/checks-s5.sh`; `deploy/test/checks-s5-assertions-test.sh`.
It is a security issue, so it does not block the build. It is also in the security list.

## 1761. The shape of the cutover receipt has one reader and no writer yet

Found on 2026-11-28 by the same review. The launcher validates a receipt record, and its frozen test writes synthetic ones. The paired Go test that will emit the real record, and the live certificate collector, do not exist yet. A difference of one key or type would fail the first live cutover after the fixture is built.

What must hold: the record shape is kept in one shared file that the paired test and the launcher assertions both read, and the host command of the review runs when the emitter lands.
Where: `deploy/test/checks-s5.sh`; `src/linktest/`; `deploy/test/sprint4-certificate.sh`.
It does not block the build. The joint cutover of wave 9 carries it.

## 1762. No test requires the stop that follows at once when a start or a prompt settles as failed

Found on 2026-11-28 by the review of item 5 of the plan `go-s5-server-agents`. When a held start or a prompt settles with an outcome other than done, the agents part queues the stop in the same write, if the machine is approved and connected. The built code does this. Every test passes when that step is removed, because the sweep asks for the stop within 30 seconds anyway.

What must hold: a case settles a held start as expired on an approved and connected machine and requires one outstanding stop command for the exact intent in the same write; the same case with the machine absent, and with the machine not approved, requires no command.
Where: `src/server/internal/agents/settlement_test.go`; `src/server/internal/agents/settlement.go`.
It does not block the build.

## 1763. The tests cannot tell the turn of a prompt failure note from turn 1

Found on 2026-11-28 by the same review. The note that a message was not delivered takes its turn from the settled command. Every prompt case uses a lead whose active turn is 1, so the tests pass when the turn is replaced by the constant 1.

What must hold: the fixture of the prompt cases uses a lead whose active turn is above 1, and the note carries that exact turn.
Where: `src/server/internal/agents/settlement_test.go`; `src/server/internal/agents/history_test.go`.
It does not block the build.

## 1764. The request time of a stop intent comes from the server process, the deadline from the database

Found on 2026-11-28 by the same review. The agents part writes the request time of a stop intent from the clock of the server process. The sweep reads its clock from PostgreSQL after it takes the lock. Nothing decides by the request time today.

What must hold: the request time is written from the database clock, or from the reading the sweep took, and one sentence in the code says which clock owns the column.
Where: `src/server/internal/agents/settlement.go`; `src/server/internal/agents/sweep.go`.
It does not block the build.

## 1765. Two properties of the machine removal write have no test

Found on 2026-11-28 by the review of item 7 of the plan `go-s5-server-projects`. The removal records its feed refresh once per write, and it stamps the terminal time only on creation operations. The built code does both. Every test passes when the refresh is recorded without the once-per-write guard, and when every kind of operation is stamped.

What must hold: a case with a second hook in the same write that records the same reference requires one refresh; and a case requires that a closed inspection and a closed attachment stay unstamped, or the plan says that their stamp does not matter.
Where: `src/server/internal/projects/sprint_five_removal_test.go`; `src/server/internal/projects/removal.go`.
It does not block the build.

## 1767. The ten-second bound of an exact cancellation starts at execution, not at admission

Found on 2026-11-28 by the review of item 7 of the plan `go-s5-client-runner`. The runner arms the clock for acquiring the writer and delivering a cancellation when the cancellation runs. The plan states the bound from admission. The two are the same as long as a cancellation is never queued behind earlier ordered work.

What must hold: the delivery clock is armed when the cancellation is admitted, or the dispatch of item 8 never queues an exact cancellation; a test states which.
Where: `src/client/internal/runner/turn.go`; `src/client/internal/runner/runner.go`; `src/client/internal/link/`.
It does not block the build. Items 8 and 9 of the plan carry it.

## 1768. The runner reads and writes its journal while it holds the lifecycle lock

Found on 2026-11-28 by the same review. The runner reads the guard journal on admission, saves the journal when it prepares a start, and saves a refusal on a stop before the spawn, all under the lifecycle lock. The release commit and the inventory read, which run inside the numbering gate, take the same lock. A stalled disk during one journal write would hold every admission, every exact stop and the numbering of every release.

What must hold: no journal read or write runs while a numbering callback can wait for the same lock, or the code states the bound.
Where: `src/client/internal/runner/runner.go`; `src/client/internal/runner/turn.go`.
It does not block the build.

## 1769. No test tells the order of covered results by watermark from the order by sequence

Found on 2026-11-28 by the review of item 4 of the plan `go-s5-server-link`. The link reads the covered results of a raised mark ordered by their staged event number and then by sequence. The built code does this. Every test passes when the order is by sequence alone, because no fixture enqueues the later-staged command first.

What must hold: a case covers a prompt and a cancellation of the same turn that were enqueued in the opposite order of their staged event numbers, and requires that the owner receives them by staged event number.
Where: `src/server/internal/link/sprint_five_settlement_test.go`; `src/server/internal/link/inbox.go`.
It does not block the build.

## 1770. The publication bound of one machine write is proved only with doubles of the owners

Found on 2026-11-28 by the same review. The plan names the test `TestServerLinkRevisionThreeFeedBudget` for the real application: a held start, a stored lead that the inventory does not report, and a deferred creation, in one write. No file holds that test. The link's own tests use doubles of the agents part and the project part. Both real owners already read the refresh marker and the defer flag, so the composed test can be written.

What must hold: the composed test exists and shows that one machine write of the real application stays inside the publication bound of the feed.
Where: `src/server/internal/app/` or `src/server/servertest/`; `.plans/plans/go-s5-server-link/plan.md`.
It does not block the build. The composition item of the link's plan carries it, before the joint cutover.

## 1771. The shutdown test of the link streams can fail when the host is busy

Found on 2026-11-28 during a whole-server run beside other test runs. `TestShutdownEndsLinkStreams` reported that the fixture application did not start. The same test passed five times in a row on the same code when it ran alone. The fixture gives the application a short time to start.

What must hold: the test waits for the start of the fixture application on a signal or on a bound that holds on a busy host.
Where: `src/server/internal/app/link_stream_test.go`.
It does not block the build.

## 1772. Five sentences for database outcomes exist in four copies, and three server sentences instruct the person

Found on 2026-11-28 by the review of items 4 and 6 of the plan `go-s5-server-agents`. The mapping of a cancelled request, a deadline, a busy write, an unknown commit and an outage to a public sentence is written out in the project part, in the two watches of the agents part and now in the actions of the agents part. A change of one sentence would leave three screens with the old one. Two of these sentences end with an instruction to retry or to try again. The sentence that asks to sign in is used by the whole server and is an instruction too. Screen texts are statements, by the owner's decision of 2026-11-20.

What must hold: one shared function gives these five outcomes their sentences for both parts; the two database sentences are statements; the sign-in sentence gets one decision of the owner for all its places.
Where: `src/server/internal/agents/errors.go`; `src/server/internal/agents/collection_watch.go`; `src/server/internal/agents/thread_watch.go`; `src/server/internal/projects/errors.go`; `src/server/internal/api/session_check.go`.
It does not block the build. The owner sees the proposed statements on the page of screen texts.

## 1773. Two guards of the agent actions have no test of their own

Found on 2026-11-28 by the same review. A second stop keeps the first attribution through an early return and through a condition of the write; the tests fail only when both are removed. A machine that is held but not approved is refused before its presence is read; every fixture machine is approved, so the tests pass without that clause. The request time of a stop intent written by inventory also comes from the clock of the server process, which is issue 1764.

What must hold: one case with a held machine that is not approved requires the sentence that the machine is not connected and no command; and one case requires that a second stop whose intent already points to a command queues no command.
Where: `src/server/internal/agents/actions_test.go`; `src/server/internal/agents/actions.go`; `src/server/internal/agents/stop_intents.go`.
It does not block the build.

## 1775. One workspace test of the website can fail in the whole browser suite

Found on 2026-11-28. `machine slots count unreleased leads` in `src/frontend/e2e/agent-workspace.spec.ts` failed once at desktop width in a run of the whole browser suite on a busy host. It passed ten times in a row when it ran alone, and in a run of its file beside the creation spec.

What must hold: the case does not depend on timing that a busy host breaks.
Where: `src/frontend/e2e/agent-workspace.spec.ts`.
It does not block the build.

## 1776. Two paths of the fresh inventory in the link have no test

Found on 2026-11-28 by the review of item 5 of the plan `go-s5-server-link`. A covered settlement that errors after both inventory hooks rolls back the hooks, the inventory bit, the mark and the wake, and the retry applies the event once. The built code does this. Every test passes when that error is ignored for a fresh inventory, and a staged prompt would then be marked terminal although its owner refused the settlement. A valid inventory whose start identifiers ascend while its agent identifiers descend is applied; every test passes when the link also demands ascending agent identifiers, because the fixture generates both in one order.

What must hold: a case with a covered settlement that errors once after both hooks requires the full rollback, the command still staged, and one application on the retry; and a positive case with two differing identifier orders requires that both hooks receive the original order.
Where: `src/server/internal/link/sprint_five_inventory_test.go`; `src/server/internal/link/inbox.go`; `src/server/internal/link/agent_readiness.go`.
It does not block the build. Item 6 of the plan may carry both cases, because it changes the same files.

## 1778. Two valid frame shapes from an adapter end the agent or its setup

Found on 2026-11-29 by the same review. A frame whose top-level key straddles the 4,096-byte buffer of the header read ends the session as an invalid frame, although the frame is valid. A blank line between frames does the same. A setup or configuration reply larger than 32,768 bytes ends setup with the general failure, so a long list of choices cannot be cut as the plan describes.

What must hold: a failed read of a header key leaves the method unknown and lets the control reader classify the frame; the plan says whether a blank line ends the agent; and a setup reply over the bound either fits a raised bound or gets its own outcome. Cases cover a discriminating key after 4,096 bytes of small fields and a reply just over the bound.
Where: `src/client/internal/runner/acp_wire.go`.
It does not block the build.

## 1779. The reader of an adapter waits behind a parked prompt write

Found on 2026-11-29 by the same review. The reader answers requests of the adapter through the same writer as the prompt. While a prompt write is parked on a full pipe, the reader stops draining the adapter's output, and a cancellation waits as well, until the prompt's own deadline ends.

What must hold: the reader never waits on the prompt write; its replies have a bounded queue or a short deadline of their own. A case uses an undrained input and a pending request.
Where: `src/client/internal/runner/acp_wire.go`.
It does not block the build.

## 1780. The description of a harness keeps probing after the size cut

Found on 2026-11-29 by the same review. The plan asks for fitting prefixes in one order: modes, efforts of the default model, the default model, the remaining models. The built description cuts each group on its own, and it still sends one configuration call for every remaining model after a model did not fit.

What must hold: probing stops at the first model that does not fit, and the plan says whether the prefix is global or per group. A case cuts in the middle group.
Where: `src/client/internal/runner/describe.go`.
It does not block the build.

## 1781. A describer or session without a display filter screens nothing

Found on 2026-11-29 by the same review. The filter of the describer and of the session is unset by default, and the display functions skip the check when it is unset.

What must hold: every production constructor of a describer or a live session passes the shared filter, and a missing filter refuses to start. A test fails when the filter is absent.
Where: `src/client/internal/runner/describe.go`; `src/client/internal/runner/acp.go`; the constructors of items 7 and 8.
It does not block the build. It is also on the security list.

## 1782. Three wrong forms of session setup pass every test

Found on 2026-11-29 by the same review. The tests pass when the check of the effort after the last mode re-application is removed, when the describe deadline is one hundred times the startup limit, and for any handling of an oversized reply or an unknown notification.

What must hold: a script whose last mode reply resets the effort, a describe case whose command context ends early, and the oversized frames of issue 1778.
Where: `src/client/internal/runner/acp_test.go`; `src/client/internal/runner/describe_test.go`.
It does not block the build.

## 1783. The reserved checkout's Git metadata is not tied from start to release

Found on 2026-11-29 by the review of the repair of item 1 of the plan `go-s5-client-runner`. The repair compares the Git metadata inside one observation. The release resolves the metadata afresh and does not compare it with what the start saw, so a release after the `.git` entry was pointed elsewhere reports a first commit of another repository. The tests also pass when the identity comparison is replaced by a comparison of resolved paths, and when the second check of the `.git` entry is removed, because one other layer catches every swap the tests make.

What must hold: the reserved checkout keeps the identity of its `.git` entry and of its Git and common folders from the start, and the release requires the same identities while allowing new commits. Cases move a different metadata folder onto the same path, swap an in-tree `.git` folder, and swap between two linked worktrees.
Where: `src/client/internal/folders/reserved.go`; `src/client/internal/folders/checkout.go`; `src/client/internal/folders/reserved_test.go`.
It does not block the build. It is also on the security list.

## 1784. The latches of the lead actions on the website have three loose ends

Found on 2026-11-29 by the review of item 6 of the plan `go-s5-web-agents`. The send latch is released when the thread shows the accepted turn, although the agent record can still be idle, so Send is enabled for one gap and a second send is refused by the server. The latches of an accepted send and of an acknowledged stop are released only by watched evidence, so after a restore to a state without that turn or stop they stay set for the session and Send, or Stop agent, stays off with no sentence. The readiness function releases the latches while it is read during rendering.

What must hold: the send latch is held until the shown agent leaves idle or shows the accepted turn; each latch is released when the agent's revision falls below the revision at which it was set, or when the thread attempt is replaced; and the release happens in the watch notification path.
Where: `src/frontend/src/server/agent-actions.ts`.
It does not block the build.

## 1785. Two guards of the lead actions on the website have no test

Found on 2026-11-29 by the same review. Every test passes when the check that the thread shows the current agent record is removed, and when the 23-hour window of a deliberate replay is removed.

What must hold: one case advances the agent watch past the agent that the thread shows and requires no fresh send and no cancel; one case moves the first attempt beyond 23 hours and requires no replay and no call.
Where: `src/frontend/e2e/agent-actions.test.ts`.
It does not block the build. The visible texts of the real composer, which the same review found untested, are covered by the tests of item 7.

## 1786. Two sets of cases for the handoff fences of the link are missing

Found on 2026-11-29 by the review of item 6 of the plan `go-s5-server-link`. The plan asks for the first-frame test to be repeated with a prior handoff. No test sends a row whose handoff marker is already stored, so the second write's checks of the first-frame wait and of the fresh inventory are reached by no case. The conditions of a qualifying result are also untested: a result from a waiting machine, an outcome outside 1 to 5, and a watermark above the bound each have to keep the stored wait. The two cases of issue 1776 are still open as well.

What must hold: a case marks an ordinary row and a start on an earlier stream, admits a stream under a stored wait, and requires no claim and no transport write from both entry points, and again for the start before its inventory; three negative cases beside the positive controls of the first-frame test keep the wait set.
Where: `src/server/internal/link/sprint_five_delivery_test.go`; `src/server/internal/link/outbox_send.go`; `src/server/internal/link/stream.go`.
It does not block the build.

## 1787. A marked handoff is rewritten on every retry, and a live seam sits in a file named as a stub

Found on 2026-11-29 by the same review. The first write of a send marks the row again when the marker is already stored, so each retry rewrites the row and uses two transactions under the machine lock. The key that the send reads on every handoff is declared in `sprint_five_delivery_stub.go`, whose name says it is scaffolding.

What must hold: the first write reads the stored marker and skips the update when it is set, with the two writes kept; and the key is declared beside its use, with the stub file removed.
Where: `src/server/internal/link/outbox_send.go`; `src/server/internal/link/sprint_five_delivery_stub.go`.
It does not block the build. The builder of items 8 and 9 moves the key.

## 1789. The sidebar shows the raw state of a lead while its column holds the ordered state

Found on 2026-11-29 by the same review, by reading. The avatar in the sidebar reflects the raw agent record. During ordered delivery it can show Idle while the lead column still shows Working.

What must hold: the plan says whether the sidebar follows the same presentation barrier as the column; if it does, the avatar takes its state from the thread's eligible agent.
Where: `src/frontend/src/app.tsx`; `src/frontend/src/screens/mission.tsx`.
It does not block the build.

## 1790. No test fixes the order of subscribing before a required report is appended

Found on 2026-11-29 by the review of the repair of item 8 of the plan `go-s5-client-runner`. The built emitter of required action reports takes the signal for freed room before each attempt to append, which is correct. Every test also passes when the emitter appends first and subscribes afterwards. That order can miss the only signal and leave the receipt of a completed action started for good.

What must hold: a case frees room between the refused append and the wait, and requires the report and the done receipt.
Where: `src/client/internal/link/sprint5_dispatch_repair_test.go`; `src/client/internal/link/runner_commands.go`.
It does not block the build.

## 1791. The file screened for the sign-in secret can differ from the file the agent reads

Found on 2026-11-29 by the review of item 9 of the plan `go-s5-client-runner`. The client takes the folder of the sign-in file from one environment variable and falls back to the home folder. The environment that the agent receives does not carry that variable, so the agent always reads the file in the home folder. When the service environment names another folder, the filter screens a different file, or none.

What must hold: the file that the outgoing filter reads is the file that the environment of the adapter resolves. The names and the values of the locale variables in that environment come from one source.
Where: `runnerSignInSource` and `runnerEnvironment` in `src/client/internal/app/client.go`.
It does not block the build. It is also on the security list.

## 1792. A failed runner shutdown hides a store fault and a close error

Found on 2026-11-29 by the review of item 9 of the plan `go-s5-client-runner`. When the shutdown of the runner fails, the client returns the runner failure alone. The error of closing the store, the recovery error and the scan error are dropped, so the log names only the runner.

What must hold: the joined store errors are logged before the return, or the store stop is returned when it has a fault code.
Where: the stop path of `src/client/internal/link/session.go`.
It does not block the build.

## 1794. An unsealed link counts inventory callbacks without checking their owners

Found on 2026-11-29 by the review of items 8 and 9 of the plan `go-s5-server-link`. The startup seal checks which registration owns each inventory callback, and the server always seals before it listens. The guard on the write path only counts the callbacks. In an unsealed test fixture, an unrelated registration can take the place of a missing Projects participant, and the fresh inventory then commits its mark and opens start storage.

What must hold: each inventory registration carries an explicit Agents or Projects role, and the write path requires those roles in order before the first callback, also in an unsealed fixture. A PostgreSQL case replaces a missing participant with an unrelated registration and requires no callback, acknowledgement, mark, readiness or outbox wake.
Where: `dispatchAgentStarts` and `SealSprintFiveParts` in `src/server/internal/link/parts.go`; the two registrations in `src/server/internal/app/`.
It does not block the build. No path of the running server reaches it, because startup refuses an owner set that fails the seal.

## 1795. Six rules of the lead transcript on the website have no test

Found on 2026-11-29 by the review of item 8 of the plan `go-s5-web-agents`. The built transcript follows the reader with a tolerance of one pixel and a size observer, places a cancellation note after the last reply of its turn, resets the reader position on a change of lead, scrolls without animation and shows the speaker header by one rule. Every frozen case also passes when each of these is changed.

What must hold: a case scrolls a few pixels above the end and requires the position to hold through growth; a case narrows the view at the end and requires the end to hold; a turn with two replies and a tool row has its cancellation note after the last of them; a change of lead opens the new transcript at its end; one case fixes the speaker header rule.
Where: `src/frontend/e2e/agent-transcript.spec.ts`; `LeadRows` and `placeLeadNotes` in `src/frontend/src/screens/mission.tsx`; `.mc-lead-thread` in `src/frontend/src/css/mission.css`.
It does not block the build.

## 1796. The lead transcript drops text that follows a fence marker on its line

Found on 2026-11-29 by the same review. The renderer takes the rest of an opening fence line as a language word and does not show it. A closing fence line with text after the marker does not close the block. An agent that writes text on a fence line therefore loses that text on the screen, or sees later prose shown as code.

What must hold: every character of a stored message is visible in the transcript. Only a single language word is taken as the label of a block, and any other opening line is shown.
Where: `LeadText` in `src/frontend/src/screens/mission.tsx`.
It does not block the build.

## 1798. Three smaller gaps of the lead transcript

Found on 2026-11-29 by the same review. A note kind or a tool status that the contract adds later renders as no row or as an empty word, so a stored effect can be missing from the screen with no sign. The transcript shows direction-changing and control characters as they are stored; the filter belongs to the client, and the renderer is the second line. Every row is parsed again on each growth step of the last answer.

What must hold: an unknown note kind shows a fixed neutral sentence, and a case lists every kind of the contract. The frozen case for inert text also carries a string with direction marks. The parse of a row is kept between renders, or a measurement with a long thread shows that it is fast enough.
Where: `leadNoteText`, `leadToolStatus` and `LeadText` in `src/frontend/src/screens/mission.tsx`; the outgoing filter of the client.
It does not block the build. The second point is also on the security list.

## 1799. The receipt of the cutover is visible before the run has finished

Found on 2026-11-29 by the review of the launcher half of item 1 of the plan `go-s5-stack-checks`. The launcher writes the receipt as soon as the cutover test has passed, before the completion check and before the teardown. A launcher that is killed without a chance to clean up, or a computer that loses power at that moment, leaves a receipt that reads as a pass for a run that never finished. The record carries no run identifier and no time.

What must hold: a receipt under its final name exists only after the teardown has passed. The smallest form keeps the file under a staging name and renames it at the end of a clean run.
Where: `s5_cutover_receipt`, the driver and `s5_finish` in `deploy/test/checks-s5.sh`; `deploy/test/README-s5.md`.
It does not block the build.

## 1800. A refused removal of the cutover receipt is silent

Found on 2026-11-29 by the same review. When the launcher cannot open the receipt folders at the end of a failed run, it leaves the file and prints nothing. A folder that became writable by its group during the run is enough.

What must hold: a refusal of the receipt path at the end of a run is named by one fixed sentence, the exit status stays 1, and no receipt that reads as a pass remains without that sentence.
Where: `s5_finish` and `s5_cutover_receipt clear` in `deploy/test/checks-s5.sh`.
It does not block the build.

## 1801. Smaller gaps of the cutover receipt

Found on 2026-11-29 by the same review. The launcher reads the shared shape file only in part: the ordering pairs under `above` are written a second time in the launcher. No assertion fixes the mode of the receipt file. The folder is not flushed after the rename. The folders above the receipt base are created under the caller's mask.

What must hold: the launcher reads the ordering pairs from the shared file, or the file says that the pairs are documentation. The receipt file is closed to others whatever the folder mode, with an assertion. The folder is flushed after the rename.
Where: `s5_cutover_receipt` in `deploy/test/checks-s5.sh`; `src/linktest/testdata/s5-cutover-receipt.json`; `receipt-modes` in `deploy/test/checks-s5-assertions-test.sh`.
It does not block the build.

## 1805. A failed cutover run does not say which step refused

Found on 2026-11-29 on the first live run of `deploy/test/checks-s5.sh --cutover`. The driver discards the error output of the certificate proof and of the Go commands it starts. Two different faults therefore read the same, as "The private Sprint 5 certificate proof did not pass.": helper containers that inherited the Compose labels of the web image, and an installed Go program older than the version `go.mod` names, which the driver's `GOTOOLCHAIN=local` refuses. Each took a traced run on a private stack to find. The synthetic assertions cannot see either fault, because they replace Docker and Go with stand-ins.

What must hold: a refused cutover run names the step that refused, without a password, a token or a key in its output. The launcher checks the installed Go version before it starts a stack and says so in one sentence when it is too old.
Where: `s5_driver` in `deploy/test/checks-s5.sh`; `certificate_live_on_fixture` and `certificate_build` in `deploy/test/sprint4-certificate.sh`; `deploy/test/checks-s5-assertions-test.sh`.
It does not block the build. The guide `deploy/test/README-s5.md` names the Go requirement since 2026-11-29.

## 1806. Two tests of the HTTPS loopback origins leave a gap

Found on 2026-11-29 by the review of item 10a of decision 30 of the plan `go-s5-stack-checks`. The built code is correct. Two wrong versions of it would still pass the tests.

- The startup test checks only readiness and the health answer. The health answer is given before the origin rule applies. A server that validated the listed origins and then served with the public origin alone would pass.
- The origin test names the Internet Protocol version 6 (IPv6) loopback address only as an unlisted origin that is refused. A server that could not admit that address when it is listed would pass.

What must hold: the startup test sends one session discovery call with each configured HTTPS origin and requires an answer from the running server. A separate origin case lists `https://[::1]:8788` and requires the Secure cookie with the Strict same-site rule.
Where: `TestStartWithListedHTTPSLoopbackOrigins` in `src/server/internal/app/start_test.go`; `TestPlainLoopbackPublicAdmitsListedHTTPSLoopbackOrigins` in `src/server/internal/auth/origin_test.go`.
It does not block the build. The deployed test of item 10b signs in through the HTTPS address of a real stack, which covers the first gap from outside.

## 1809. The stack launcher names the settings file when the jq command is missing

Found on 2026-11-29 by the orchestrator when it read the repair of issue 1808. The full launcher now reads the resolved web ports with `jq`. When `jq` is not installed, the preflight fails, and the launcher says that the settings cannot be read. The settings are not the cause.

What must hold: a launcher that lacks `jq` says so in one sentence before its first phase, with a test beside `up_refuses_equal_web_ports`.
Where: `preflight` in `deploy/up.sh`; `deploy/test/stack-up.sh`.
It does not block the build. The guide `deploy/README.md` lists `jq` among the needs of the host, and the client installer already needs it.

## 1811. On macOS, a sign-in to Claude Code made in a remote shell is not seen by the client's background service

Found on 2026-11-29 by the rerun of the adapter preflight on the macOS host. The owner signed in to Claude Code over a remote shell. A prompt through the pinned adapter then passed in that remote shell and failed under the LaunchAgent with "Authentication required", in the same minute and with the same binaries. The client on macOS runs under a LaunchAgent, so a lead on that machine would end signed out. The remote shell cannot open the login keychain, and the sign-in there wrote a credentials file. A process of the desktop session reads the keychain and finds no valid entry: asked from inside a temporary LaunchAgent, Claude Code reports signed out, and the keychain entry was last changed before that sign-in.

What must hold: the guide of the macOS client says that the sign-in to Claude Code is made in the desktop session of that Mac, in its own Terminal, not over a remote shell. A first goal that ends signed out on such a machine shows the reason signed out, as issue 1724 already asks.
Where: the macOS part of the client's guide in `deploy/README.md`; `deploy/dev.lgtmstudio.client.plist`; the record in `.plans/plans/go-s5-client-runner/preflight.md`.
It does not block the build. It blocks the macOS half of the adapter pin until the owner signs in at the Mac's own screen.

Decision of the owner on 2026-11-29: no client asks a person for a sign-in. The person signs in once, on the server, and the server stores the sign-in and hands it to each machine. This is a key feature of the product, and sprint 9 of the design for running an agent builds it. The sign-in on the machine itself, and with it this issue, is a stopgap until then.
Note of 2026-11-29: a sign-in over a remote shell does reach the background service when the login keychain is unlocked first in that same shell, with `security unlock-keychain`. The prompt under the LaunchAgent passed after that. The guide may name this as the way for a Mac without a screen.
What sprint 9 must prove for Claude Code: a long-lived token that Claude Code issues for a subscription, placed in the environment of the adapter and never written to the disk of the machine, starts a session under a LaunchAgent on a Mac whose own Claude Code is signed out.

## 1813. The text catalog leaves 654 strings for a person

Found on 2026-11-29 by the first run of `scripts/texts-extract.mjs`. The script moves a text only where its place proves that a person reads it. It reports the rest and leaves them in the screen files. Every text is unchanged on screen, so nothing is wrong today. A second language would leave these strings in English.

What must hold, before a second language is started:
- The single words and the words in groups of strings, about 550, are each moved by hand or named as code. The script's own lists `TEXT_KEYS` and `TEXT_ATTRS` take a property name that always holds a text.
- The 39 messages of thrown errors that reach a screen carry a text key.
- The 36 sentences that the server sends get a reason code in the contract, and the website picks the text by that code. The comparison of sentences in `src/frontend/src/server/agent-copy.ts` goes.
- The 11 compared sentences and the visible labels among the compared values are compared by a code.
- The 18 texts with two counts, two conditions or a plural of a variable word are written by hand.
- The six declarations of sample content in `SAMPLE_DECLARATIONS` are confirmed to hold sample content only.
- The 88 entries that begin or end with a space lose that space to the code.
Where: `node scripts/texts-extract.mjs --dry-run --report <file>` writes the list with each file and line.
It does not block the build. The script uses an interface of the TypeScript package that is marked unstable; after an upgrade of that package the script may stop, and it then changes nothing.

## 1819. The first real lead failed with "The machine has no adapter for the agent" although the adapter is cached

Found on 2026-11-29 during the check A22 on commit `83d331b5`, with a Linux client run as a user service. The client had downloaded and unpacked the pinned adapter 0.113.0 into its cache. The lead still ended before its start with the reason adapter missing. The client writes nothing to its log about why the start was refused.

The client gives this reason in two places: when the guard refuses the cached adapter files or cannot start them, and when the adapter's first report lists a server, plugin or skill that is not built in.
What must hold: a lead starts on a machine whose adapter is cached and whose harness is signed in. A refused start names its real cause, and the client logs which check refused it.
Where: `runGuardLeader` and `openGuardLaunchMembers` in `src/client/internal/runner/guard.go`, `handleStartReport` in `src/client/internal/runner/acp_wire.go`, and `acpStartReportProof` in `src/client/internal/runner/acp_decode.go`.
It blocks the check A22.

## 1821. The repository form does not show the checkout's current commit

Found on 2026-11-29 during the check R14. The repository form shows the checkout's branch, its remote and whether its working tree is clean. It does not show the commit the checkout is on, so a person cannot confirm the form read the right checkout.

The owner approved on 2026-11-29 adding the current commit to the form, as a change to the visible website.
What must hold: the form shows the short identifier of the checkout's current commit beside the branch, for both entry points of the form.
Where: the folder report of the link carries only the first commit of the history (`first_commit` in `src/contracts/proto/lgtm/link/v1/folders.proto`), so the current commit needs a new field in the link and in the website contract. It belongs to the next revision of the link, in sprint 6. The form is the repository form in `src/frontend/src/dialogs.tsx`.

Note of 2026-11-29 on issue 1819: the failure did not come back. A client built from the same commit with logging of every refusal started the next three leads, and none was refused. The scout found that the earlier refusal came from the adapter's first report, not from the guard: the adapter started, and its report listed a server, plugin or skill outside the built-in lists. Which entry it was is not known. The issue stays open until the client logs the refused names and the cause is found.

## 1823. Three Go tests fail at random

Found on 2026-11-29 while the gate's Go tests moved to the pool. Each was run alone on a clean copy of the commit before the settable limits, and again after them.
- `TestWatchClientsDismissesRestoredRequestsOnRetryAndRemoval` in `src/server/internal/link/` fails in two of three runs alone: "The feed after the barrier contained 1 references, want 0 saved references for the expected machines in order."
- `TestSprintFiveHistoryEffects` in `src/linktest/` fails in about one of three runs: "Timed out waiting for the exact agent_started report at forwarded."
- `TestSprintFiveTermination` in `src/linktest/` fails in about one of two runs after the settable limits: "Timed out waiting for the scripted agent to reach answered."

What must hold: each test passes in ten runs alone and in the whole pool, or its failure is a fault of the product that gets its own issue.
It blocks the gate, so it blocks the close of sprint 5.

## 1825. A stack slot claim can exceed a capacity that fell since an earlier claim

Found on 2026-11-30 during the repair of the re-review of the stack repair. The claim in `deploy/test/test-ports.sh` measures the daemon's free subnets when it starts and allows the slot files numbered below that limit. It does not count the slots that other claims hold at higher numbers. A claim made while the capacity was larger can hold slot 4, and a later claim that measures room for one stack can still take slot 0. The daemon then carries more test stacks than the later measurement allows.
What must hold: a claim succeeds only while the number of held slots stays below the capacity it measured, whatever their numbers.
Where: `test_claim_stack_slot` in `deploy/test/test-ports.sh`. A simple count of held slots in the wait loop still lets two claims pass at the same moment, so the repair needs one lock around the measurement and the claim.

## 1827. On macOS, a pending join to the agent's group can follow the proof that the group is gone

Found on 2026-11-30 by the third review of the macOS guard by the other vendor (finding 3). State: open, deferred.
This is a case of a hostile process. The owner decided that security issues do not block the build, so it is deferred to the penetration testing sprint after sprint 10.

What happens: the guard starts the agent in a new process group inside the session of the client. On macOS, a process of the same session can call `setpgid` to join that group while the group still has a member. The kernel takes its reference to the group before it inserts the process. If the last member is reaped in between, the supervisor's probe can be answered "no such process" while the group is empty, and the pending join then inserts a live process into the same group after the proof.
What must hold: the proof that the group is gone rests on an answer after which no process can join the group, the pending join included. One way is to start the agent in a session of its own, so that no other process can name its group in `setpgid`.
Where: the start of the group in `src/client/internal/runner/guard.go` (the launch with `Setpgid`), and the proof in `terminateAfterReap` in the same file.
Finding of 2026-12-02: since stage 1, part 1, every agent runs in a keeper that leads a session of its own, and the supervisor and the group of that agent start inside it. That session holds only the keeper, the supervisor and the agent's group, so no process of the client or of another agent can name the group in `setpgid`. Only a process of the same agent that left its group can still join it, and such a process already outlives the teardown, as issue 1597 records. Closing that gap needs the sandbox that the owner planned for after the move.

## 1833. Tests of the server still reserve a port and close it before use

Found on 2026-11-30 by the repair of issue 1831. State: open, not examined.
Several tests outside the test support folders reserve a loopback port, close it, and use it later. A test process beside them can take the port in between.
`testAddress` in `src/server/internal/app/start_test.go` gives the listen address of every application that `appConfig` starts. The application binds it only after the database, the migration and the vault are ready. This is the failure of issue 1831, for the tests of `src/server/internal/app/` that do not use `servertest`.
`loopbackAddress` in `src/server/cmd/lgtm-server/main_test.go` gives the listen address of the server command, which runs as a process of its own.
Other tests reserve a port only to have one that refuses: `loopbackAddress` in `main_test.go` for a closed port and a closed PostgreSQL port, `testAddress` in `start_test.go` for a closed OpenBao address, and similar helpers in `src/server/cmd/lgtm-server/join_token_test.go`, `src/server/internal/vault/vault_test.go` and `src/server/internal/store/pool_test.go`. If another process listens on that port, the expected refusal does not come.
What must hold: no test of the server uses a port that it closed before use, or a note beside the test shows that the window is harmless.
Where: the files above. The hold of issue 1831 in `src/server/servertest/port.go`, with the `Listen` seam of `app.LinkSeams`, fits the listen addresses. A held port that never listens fits the cases that need a refusal.

## 1837. Two more tests check a text end that the output filter can hold

Found on 2026-11-30 by the examination of issue 1836. State: open, not repaired.
The output filter holds the end of a text while that end could begin a registered secret, until the agent writes on or the turn ends. The connection token and the machine key are registered secrets, and their first character is random.
These tests check a text end while the agent waits for the test. They fail at once when a secret begins with the last character of that text.
- `TestSprintFiveConversation/GrowingAnswer` in `src/linktest/sprint_five_conversation_test.go` expects the update "first" at line 298. A secret begins with "t" by a chance of about 3.5 percent in a run. The text comes from the scenario of `writeSprintFiveA1Scenario` in `src/linktest/sprint_five_fixture_test.go`.
- `TestSprintFiveOutput/AppliedAckLost` in `src/linktest/sprint_five_output_test.go` expects the committed text "retained answer before the restart, " at line 1982. Only a raw machine key can begin with its final space, by a chance of one in 256.
The evidence, from a scratch copy: a server that made every connection token begin with "t" made `GrowingAnswer` fail. A client that drew its machine key until the key began with a space made `AppliedAckLost` fail in two runs of two.
A wider probe gave the filter one secret that begins with each printable character and ran all of `src/linktest/` once. Only these two tests, the two of issue 1836 and the cases `StartWithRetainedEvidence/Live` and `/TimedOut` failed. Those two cases are the first message of issue 1835, which found the same cause and repaired them.
What must hold: no test checks a text end that a registered secret can begin while the agent waits. The repair of issue 1836 shows one way: the text ends with an emoji, which only a raw key could begin with, by a chance of one in 2^32. The repair of issue 1835 shows another: the test takes the text that the client sent.
Where: the lines above, and the frozen scenario of `writeSprintFiveA1Scenario`.

## 1838. The admission test of a lost commit reply failed once in the pool

Found on 2026-11-30 by the repair of issues 1830 and 1836, in one of three runs of the smoke check C12 on HEAD `df484b91` plus that repair, which changes only tests of `src/linktest/`. State: open, not examined.
`TestAdmissionCommitReplyLost/delete_the_uncertain_candidate` in `src/server/internal/link/` failed after 0.55 seconds at `handshake_test.go:1200` with "The independent reader did not see the committed, unpublished connection."
What must hold: the test passes in ten runs alone and in the whole pool, or its failure is a fault of the product that gets its own issue.
Where: the check of the connection row after the wire barrier in `TestAdmissionCommitReplyLost` in `src/server/internal/link/handshake_test.go`.

## 1839. The outer limits case of the frame budgets failed once in the pool

Found on 2026-11-30 by the repair of issues 1830 and 1836, in one of three runs of the smoke check C12 on HEAD `df484b91` plus that repair, which changes only tests of `src/linktest/`. State: open, not examined.
`TestSprintFiveLinkFrameBudgets/OuterLimits` in `src/server/servertest/` failed after 2.78 seconds at `link_v3_test.go:915` with "The scripted machine could not send its frame." That line sends the frame that decodes above the limit, after a redial with compression.
What must hold: the test passes in ten runs alone and in the whole pool, or its failure is a fault of the product that gets its own issue.
Where: the send of the frame decoded above the limit in `TestSprintFiveLinkFrameBudgets` in `src/server/servertest/link_v3_test.go`.

## 1840. The termination case of an ignored cancel while the buffer is full timed out in the pool

Found on 2026-11-30 by the repair of issue 1835, in one of three runs of the smoke check C12 on HEAD `df484b91` plus that repair, which changes only two test files of the history cases. State: open, not examined.
`TestSprintFiveTermination/CancelIgnoredWhileFull` in `src/linktest/` failed after 55.5 seconds at `sprint_five_lifecycle_test.go:2027` with "Timed out waiting for the scripted agent to reach prefix-written."
That run took 154 seconds, against about 112 seconds for a run without failures, because another pool ran on the same machine at the time.
In the same three runs, `TestProjectStartupRepositoryWatch/LargeRemoval` in `src/server/internal/app/` failed once after 0.66 seconds with "The assembled application did not start." That test starts its application through `appConfig`, whose listen address is a closed port, so issue 1833 is a likely cause. The test discards the start error, so the cause was not confirmed.
What must hold: the case passes in ten runs alone and in the whole pool, or its failure is a fault of the product that gets its own issue.
Where: the wait for the marker `prefix-written` in `src/linktest/sprint_five_lifecycle_test.go`.

## 1841. The runner gives a real agent the whole search path of the client service

Found on 2026-11-30 by the repair of issue 1834, read from the code and not observed. State: open, not repaired.
What happens: when the runner starts an agent, `guardEnvironment` in `src/client/internal/runner/guard.go` passes the service's `PATH` to the adapter. It checks only that each entry is absolute. The adapter starts Claude Code, and Claude Code and the agent's shell commands find `git` and every other tool through that path.
A folder on the service search path that a checkout or another account can write therefore supplies executables to every agent, with the service user's rights, in whatever folder the agent works. This is the exposure of issue 1834, through the agent instead of the version probe.
Why the repair of issue 1834 does not cover it: the same check on the agent's path would remove folders that agents need. On macOS, `/opt/homebrew/bin` is writable by the group `admin`, so every agent there would lose the tools of Homebrew, among them Node. A folder of personal scripts inside a dotfiles checkout would also leave every agent's path. An agent runs the code of its own checkout on purpose, so where an agent may find its tools is a decision of its own.
What should happen: the owner decides which folders an agent may find tools in. One option is the check of the harness scan, with exceptions for package manager folders that the owner names.
Note of 2026-11-30: the rule of the harness scan now has those exceptions (the private group of the user, the group `admin` below `/opt/homebrew` on macOS, and the package manager prefixes; see issue 1834). The runner should take the same rule for the agent's search path, through `walkTrusted` and `servicePolicy` in `src/client/internal/harness/trust.go`. A dotfiles checkout on the path would still be refused.
Where: `guardEnvironment` in `src/client/internal/runner/guard.go`, and `runnerEnvironment` in `src/client/internal/app/client.go`, which reads the service's `PATH`.

## 1843. The browser case of a reader above the end of a growing transcript failed once on the phone

Found on 2026-11-30 by the repair of issue 1842, in one of two runs of the whole browser suite with eight workers on HEAD `9b4848ee` plus that repair, which changes only one test file. State: open, not examined.
`lead follows growth at the end › Grow the last item while the reader is above the end` in `src/frontend/e2e/agent-transcript.spec.ts:288` failed on the phone project at line 347 with "The reader has left the end." The reader's distance from the end was 0 after the case scrolled the transcript to the middle, where the case expects more than 200 pixels.
What must hold: the case passes in 30 runs alone on both projects and in the whole suite, or its failure is a fault of the website that gets its own issue.
Where: the scroll to the middle before line 347 of `src/frontend/e2e/agent-transcript.spec.ts`.

## 1844. The harness scan's trust check can still be passed by a hostile process

Found on 2026-11-30 by the Codex review of the repair of issue 1834, read from the code. State: open, waits for the penetration testing sprint.
What remains: the scan checks the harness program, not the helpers it calls, so a helper in a trusted folder can be a link into a checkout. The path is checked and then run by a new lookup, so it can change in between. The check reads permission bits and not access control lists. The private-group rule does not see members held in a directory service or in nested groups on macOS. The exemption of `~/.nvm` also covers the target of its link.
Each case needs a process or a person that can already write in the user's own folders or change the accounts of the machine.
Where: `src/client/internal/harness/trust.go`, `scan.go` and `accounts*.go`.

## 1850. A Codex session's tools and approvals depend on the owner's own Codex configuration

Found on 2026-12-01 by the builder of sprint 8's client item. State: open.
What happens:
1. A tool server named `lgtm` in the owner's Codex configuration wins over the one the runner names, because the Codex adapter skips a requested server whose name the configuration already defines. The lead then has no LGTM Studio tools, or reaches another program under that name. The runner still allows only the five tools on a server called `lgtm`.
2. In the mode "Automatic review", Codex may decide some approvals itself without asking the client. Which approvals reach the client in that mode is not verified with a real Codex.
3. The tool server's secret travels in the session request, because Codex starts a tool server with an empty environment. Whether the Codex app-server logs that request is not verified.
4. A Codex lead gets no role instructions yet.
What must hold: a Codex session gets exactly LGTM Studio's tools and its role instructions, and no secret reaches a log.
Where: `src/client/internal/runner/acp.go` and the Codex parts of the runner. Items 1 and 3 meet the decision on a private Codex folder, which waits for the sign-in that the server holds.
Item 4 repaired on 2026-12-01: a Codex session gets the start's role instructions as its system prompt in append mode, which the pinned Codex adapter 2.12.1 adds to Codex's developer instructions on a new session and on a resume.
Item 3 repaired on 2026-12-02: the Codex adapter 2.12.1 writes the whole of CODEX_CONFIG, the secret of the tool server included, into the first line of its log. It writes that log only when `APP_SERVER_LOGS` names a folder, and the guard now never passes that name to an adapter. Codex 0.172.0's app-server traces a request by its method only, and its clients of tool servers trace no command and no environment. The check is `TestCodexAdapterGetsNoLogFolder`.
Item 1 read again on 2026-12-02: since the repair of issue 1861, the runner names no tool server in the session request, so the adapter skips nothing. Codex merges the table `lgtm` of CODEX_CONFIG key by key over a table of the same name in the owner's configuration, so the owner's keys such as `enabled`, `enabled_tools` or `url` still apply. The owner's other tool servers stay in every Codex session. Only a Codex home of LGTM Studio's own removes both, and that home waits for the owner's decision on the sign-in that the server holds.
Item 2 read on 2026-12-02: the adapter's mode `agent`, which is "Automatic review", sends its approvals to Codex's own reviewer, by the mode's design. Which requests still reach the client is not verified with a real Codex.

## 1855. A Codex agent reads the owner's own global Codex instructions and skills

Found on 2026-12-01 by check E7 of sprint 10. State: open.
What happens: two Codex workers, one under a Codex lead and one under a Claude Code lead, began by naming a router of the owner's own global instructions, and one offered to review the owner's plugins. The client sets `project_doc_max_bytes` to zero, so Codex reads no AGENTS.md of the repository. Codex still reads the owner's global instructions and skills from its home folder.
What must hold: an agent of LGTM Studio follows its role instructions, and the owner's global harness files apply only as the owner chooses.
Where: the Codex session configuration in `src/client/internal/runner/harness_profile.go`, and the feature of 2026-12-01 on guardrail files and harness settings, global and per project, which is planned after the move.
Read on 2026-12-02: Codex 0.172.0 reads `AGENTS.override.md` or `AGENTS.md` from its home folder, and no setting turns that off (`codex-rs/codex-home/src/instructions/mod.rs`). The setting `skills.include_instructions` hides the list of skills from a turn, but not the global instructions. Only a Codex home of LGTM Studio's own removes both, so the repair waits for the owner's decision on that home and on the sign-in that the server holds.

## 1857. A Codex agent under bubblewrap leaves empty `.git`, `.codex` and `.agents` folders in the shared temporary folder

Found on 2026-12-01 while 34 tests of `src/linktest` failed. State: open.
What happens: empty folders named `.git`, `.codex` and `.agents` appeared in the shared temporary folder at the same moment, during the Codex checks of 2026-12-01. These three names are the mount points that Codex's bubblewrap sandbox binds read-only inside each writable root, and bubblewrap creates a missing mount point on the host. A folder that holds `.git` counts as part of a Git work tree, so the client's scan refused every harness program below the temporary folder as an untrusted folder.
What must hold: an agent's sandbox leaves no files outside the agent's own folders.
Where: the bubblewrap of Codex agents (issue 1854, commit `7d69b609`) and the Codex sandbox settings in `src/client/internal/runner/harness_profile.go`. The tests of `src/linktest` no longer use the shared temporary folder.
Cause found on 2026-12-02. Codex 0.172.0 protects `.git`, `.agents`, `.codex` and `.aws` in every writable root of its sandbox. For a missing name, its sandbox launcher creates an empty mount point on the host and removes it after the command (`codex-rs/linux-sandbox/src/bwrap.rs` and `linux_run_main.rs`). The removal runs in the launcher's supervising process. Codex kills that process with SIGKILL when a command times out, and after a short grace when a turn is cancelled (`codex-rs/core/src/exec.rs`), so the mount points stay. A run of the pinned `codex sandbox` in a private namespace reproduced it: four empty folders stayed in its `/tmp` after the launcher was killed.
`/tmp` is a writable root of every turn at "Edit without asking" and "Automatic review", because the adapter 2.12.1 sends `excludeSlashTmp: false` with each turn. CODEX_CONFIG therefore cannot remove it. The client can keep these folders out of the shared `/tmp` only by giving each Codex agent a private `/tmp`, which belongs to the isolation of agents that the owner placed after the move on 2026-11-30. The defect itself is Codex's.

## 1867. An agent ends when it prints a sign-in value in the seconds after the sign-in changed

Found on 2026-12-02 by item s1-fix-token-leak. State: open.
What happens: the client sends its list of secrets to the keepers every five seconds, and only when the list changed (`refreshKeeperSecrets` in `src/client/internal/runner/keeper_client.go`). The link's filter learns a new sign-in value at its next read. A keeper that has not yet received the value sends it unmasked in a report. The link's final check refuses the report with "Agent output must be screened again." `emitTaken` turns that refusal into `errRunnerReport`, and `takeReport` ends the agent with the reason "other". The value does not leave the machine. `TestSprintFiveOutputFilter/Rotation` times out waiting for the held suffix in the durable buffer for this reason: it changes the sign-in, and the agent prints the new values a moment later.
What must hold: a report that the keeper screened with an older list is screened again with the current list, and the agent goes on.
Where: `takeReport` and `emitTaken` in `src/client/internal/runner/keeper_client.go`, the keeper's filter in `src/client/internal/runner/keeper_filter.go`, and the final check of `ThreadOutput` in `filterReport` in `src/client/internal/link/filter.go`.

## 1868. The keeper's list of secrets can outgrow one keeper frame

Found on 2026-12-02 by item s1-fix-token-leak. State: open.
What happens: the client sends the whole list of secrets in one `Attach` or `FilterSecrets` frame, and a keeper frame holds at most 64 kibibytes (`keeperFrameLimit`). The list holds six forms of each sign-in value: the value, its hexadecimal form and four Base64 forms, about 8.3 times the value's length. The link's filter never forgets a value, so the list grows with every change of a sign-in. A value of 1,500 bytes, the size of a signed web token, takes about 12,500 bytes of the list. A frame above the limit is not written: an attach then fails, and a connection to a keeper that has run for a while closes.
What must hold: the client can always give a keeper its whole list of secrets.
Where: `filterSecrets`, `attachKeeper` and `sendSecrets` in `src/client/internal/runner/keeper_client.go`, `writeKeeperFrame` in `src/client/internal/runner/keeper_frames.go`, and `FilterSecrets` in `src/contracts/proto/lgtm/keeper/v1/`.

## 1869. `TestCodexToolsPermission` fails in a loaded run of the runner package

Found on 2026-12-02 by the orchestrator. State: open.
What happens: in a run of the whole runner package under the race detector, with eight packages at a time and a load average of 30 to 40, `TestCodexToolsPermission` failed on commits 770126c2 and 653e23e3 with "the command did not complete with COMMAND_OUTCOME_DONE at the required boundary". Alone on the same commits, it passed both times.
What must hold: the test passes under the load of a full run, or it states the bound that it needs.
Where: `src/client/internal/runner/codex_tools_test.go` and the waits of its permission flow.

## 1870. A tool call relayed right after a client restart can be refused for good

Found on 2026-12-02 by item s1-surv-X2. State: open.
What happens: in one run of `TestSurvivalCommandsAcrossRestart/ToolCallWhileClientDown`, the lead's `start_worker` returned "LGTM Studio's server did not answer the call within 30 seconds." The other runs passed. When the call reaches the server while the new client's start is not yet known to it, `CallTool` in `src/server/internal/link/unary.go` answers with `wrongUnaryStart()`, and the client retries only `Unavailable`.
What must hold: a tool call that a keeper relays across a client restart is answered once, by the server, within the relay budget.
Where: `src/server/internal/link/unary.go` and the retry in `src/client/internal/runner/tools_socket.go`.

## 1871. A client can exit with status 1 on SIGTERM while a keeper reports

Found on 2026-12-02 by item s1-surv-X2. State: open.
What happens: in one of three runs of `TestSurvivalUpdate/NextIdleMoment` under load, the client of the older build logged `client_stop_failed` with `runner_failed` after SIGTERM, shortly after its lead began a turn. The check now logs a nonzero exit of that client instead of failing on it.
What must hold: a client stops with status 0 on SIGTERM while its keepers keep their agents.
Where: the stop of the client's runner in `src/client/internal/app/` and `src/client/internal/runner/keeper_client.go`.

## 1872. A Steer handed to a keeper across a restart once did not settle

Found on 2026-12-02 by item s1-surv-X2. State: open.
What happens: in one of three runs of `TestSurvivalCommandsAcrossRestart/SteerHandedToKeeper` under load, the Steer stayed open for the whole wait, and the restarted client then did not stop on SIGTERM. Alone, the case passed.
What must hold: a command that a keeper took before a restart settles once after the restart, and the client stops on SIGTERM.
Where: the keeper's settlement of taken commands (`settledAt` in `src/client/internal/runner/keeper.go`) and the client's attach.

## 1875. A client's shutdown waits on a guard's lease while a start's release recovers its guard

Found on 2026-12-02 by item s1-usage-paired. State: open.
What happens: when a check ended right after a refused tool call, while the lead's turn was still ending, the client did not exit within the fixture's limit in two of three runs. A goroutine dump showed `Runner.Shutdown` waiting for a worker that was in `startReleaseLocked`, then `sealRelease`, then `recoverGuard` (`guard_journal.go:319`), waiting for a guard's lease. "Timed out waiting for the client to exit and release its state" also appeared in the permission and output-filter checks of the same pool.
What must hold: a client's shutdown ends within its bound while a start's release recovers its guard.
Where: `Runner.Shutdown` and the release path in `src/client/internal/runner/`, and `recoverGuard` in `guard_journal.go`.

## 1875. A client's shutdown waits on a guard's lease while a start's release recovers its guard

Found on 2026-12-02 by item s1-usage-paired. State: open.
What happens: when a check ended right after a refused tool call, while the lead's turn was still ending, the client did not exit within the fixture's limit in two of three runs. A goroutine dump showed `Runner.Shutdown` waiting for a worker that was in `startReleaseLocked`, then `sealRelease`, then `recoverGuard` (`guard_journal.go:319`), waiting for a guard's lease. "Timed out waiting for the client to exit and release its state" also appeared in the permission and output-filter checks of the same pool.
What must hold: a client's shutdown ends within its bound while a start's release recovers its guard.
Where: `Runner.Shutdown` and the release path in `src/client/internal/runner/`, and `recoverGuard` in `guard_journal.go`.
