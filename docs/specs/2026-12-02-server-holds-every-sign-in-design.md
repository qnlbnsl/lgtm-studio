# Stage 2, part 6. The server holds every sign-in of a harness

This document is a design.
It is part 6 of the work after the move, the first part of stage 2, in `.plans/epics/go-rewrite/epic.md`, "The work after the move".
It was written on 2026-12-02 against the code at commit `bfee9370`, and it was not reviewed.
Every field number below is written as "next free", with today's next free number in brackets, because the orchestrator merges the contract changes of parts that are designed at the same time.
[Order of work](../../.plans/epics/go-rewrite/epic.md#the-work-after-the-move) · [Website checklist, part 6](../website-checklist.md#harnesses-subscriptions-and-usage)

## Words used in this design

- **A sign-in** is one account of one harness that the server keeps. Its secret lives in OpenBao, the vault of the stack.
- **A harness folder** is the folder that a harness uses as its home for settings, sign-in and history. Claude Code finds it through `CLAUDE_CONFIG_DIR`, and Codex through `CODEX_HOME`.
- **A Codex session** is the sign-in document `auth.json` that one Codex sign-in has on one machine.

## Decisions

| Date | Decision |
|---|---|
| 2026-11-25 | The vault is OpenBao in the compose stack, on the same machine as PostgreSQL. No design adds a backup of the vault to another machine. |
| 2026-11-25 | The owner ruled on issue 946 that all agents should share one source of memories, which may be a database. That source is the separate feature of memories, and this part builds none of it. |
| 2026-11-25 | The owner ruled on issue 261 that an account may be removed while agents use it, after a dialog that says the active agents on it will stop and links to a list of them. Rule 12 follows this. |
| 2026-11-28 | Nothing has shipped. A contract changes in place, and no design keeps compatibility with an earlier server or client. |
| 2026-11-29 | Only the server asks for a sign-in of a harness, and clients receive it. A sign-in made on one machine is a stopgap. Claude Code comes first, then Codex and the other harnesses. |
| 2026-11-30 | Builders change visible texts as their item needs, and list every change afterwards for the owner to read. |
| 2026-12-01 | The owner placed this part first in stage 2. Each agent gets a harness folder of its own, so that the owner's personal settings no longer reach it (issue 1855). This newer decision replaces the part of the ruling on issue 946 that refused a separate settings home for each agent. |
| 2026-12-01 | A designer's additions are not approved by being in a design. The additions of this design are listed apart, and no work item builds them. |
| 2026-12-02 | What the website mock in `src/frontend/` shows is decided. This design follows the mock's account dialogs in `src/frontend/src/screens/service.tsx` (`AddSubscription`, `HarnessSignIn`, `SubRow`) and `src/frontend/src/live/signin.tsx`: the sign-in terminal, the login folder with "Use my existing sign-in", the account for new agents on each machine, the account's identity, "Sign out", and the limits on the account's row. Rules 62 to 74 hold them. |
| 2026-12-02 | The owner decided that every harness accepts every sign-in method that its vendor offers, such as a key of the vendor's programming interface. Rules 75 to 84 hold this, and sprint C builds it. |
| 2026-12-02 | The owner decided that a changed secret reaches a running agent after its current turn ends, and not only new starts. Rule 21 holds this. |
| 2026-12-02 | The owner decided that agents that existed before this part need not keep their conversations, because nothing has shipped. A resume must keep working from this part on, also across updates of the client. Rules 59 to 61 hold this. |
| 2026-12-02 | The owner confirmed the sign-in terminal on the website, which the mock shows, and a harness folder that lives as long as the client's state folder. |

## What happens today

These facts were read in the code at `bfee9370`.

- **An agent of Claude Code uses the owner's folder `.claude`.** The guard passes the service's home folder and removes an inherited `CLAUDE_CONFIG_DIR` (`guardEnvironment` in `src/client/internal/runner/guard.go`). Claude Code therefore reads its sign-in from `.claude/.credentials.json` in the home folder, or from the keychain on macOS. It writes each conversation into `.claude/projects` of the owner.
- **The owner's Claude Code settings are already kept out.** The runner opens each session with empty `settingSources` (`src/client/internal/runner/acp.go`), and the guard sets `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1`. The owner's settings, hooks and `CLAUDE.md` are not loaded, and no memory is written.
- **An agent of Codex uses the owner's folder `.codex`.** The guard removes an inherited `CODEX_HOME`. Codex merges the owner's `config.toml` with the runner's `CODEX_CONFIG` key by key, so the owner's tool servers and the owner's keys of the table `lgtm` apply (issue 1850, item 1). Codex reads the owner's global `AGENTS.md` and skills (issue 1855). Its conversations appear in the owner's list of Codex sessions.
- **A description runs in a private working folder, but with the owner's harness folder.** A description can therefore leave history there (issue 719).
- **The output filter reads the owner's sign-in files.** `runnerSignInSource` in `src/client/internal/app/client.go` reads `.claude/.credentials.json` and `.codex/auth.json` in the home folder. On macOS the filter does not know the value in the keychain (issue 1670).
- **A sign-in is known only per machine and harness.** The server keeps one `HarnessChoice` for each machine and harness, from the last description. Usage keys an account by machine and harness (`SlotID` in `src/server/internal/usage/accounts.go`).
- **The server already keeps secrets in OpenBao.** `WriteSecret`, `ReadSecret` and `DeleteSecret` in `src/server/internal/vault/secrets.go` store a value under `lgtm/data/server/<name>`. The Connections part keeps GitHub tokens this way, and no token reaches a client, a log or a reply (`src/server/internal/connections/service.go`).
- **The website cannot sign a harness in.** The Harnesses page shows each harness on each machine with "Signed in" or "Signed out", and a scan checks it again (`src/frontend/src/harnesses.tsx`).

## What the vendors support

- **Claude Code has a long-lived token for scripts.** `claude setup-token` opens the same browser authorization as `/login` and prints a one-year token, which it does not save. A process that has `CLAUDE_CODE_OAUTH_TOKEN` in its environment authenticates with the owner's subscription. The token ranks above a sign-in made with `/login`. [Anthropic, generate a long-lived token](https://code.claude.com/docs/en/authentication#generate-a-long-lived-token) · [Authentication precedence](https://code.claude.com/docs/en/authentication#authentication-precedence)
- **`CLAUDE_CONFIG_DIR` moves Claude Code's settings, history and sign-in.** Each folder has its own settings, session history and sign-in, and the keychain entry on macOS is keyed to the folder. [Anthropic, log in with multiple accounts](https://code.claude.com/docs/en/authentication#log-in-with-multiple-accounts)
- **A Codex sign-in with ChatGPT renews itself and must not be shared.** Codex refreshes the tokens of `auth.json` when they are about eight days old, or after a refused request, and writes the new tokens back. The vendor's rule is one `auth.json` per machine or per serialized stream of jobs, because a renewal on one copy invalidates the others. [OpenAI, maintain Codex account auth in CI/CD](https://learn.chatgpt.com/docs/auth/ci-cd-auth)
- **The pinned Codex app-server signs in with a device code.** Codex 0.172.0 answers `account/login/start` with `type: "chatgptDeviceCode"` with a `verification_url` and a `user_code`, and sends `account/login/completed` when the person approved it. `account/login/cancel` ends a waiting sign-in. The login type `chatgptAuthTokens` is marked for the vendor's internal use, and this design does not use it. [Login parameters, lines 77–116](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/app-server-protocol/src/protocol/v2/account.rs#L77-L116) · [Login response, lines 158–181](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/app-server-protocol/src/protocol/v2/account.rs#L158-L181) · [Completion, lines 920–927](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/app-server-protocol/src/protocol/v2/account.rs#L920-L927) · [Methods, lines 1403–1442](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/app-server-protocol/src/protocol/common.rs#L1403-L1442)
- **Codex 0.172.0 follows a link named `auth.json` when it saves a renewal.** It resolves the link before it replaces the file, and it locks the file `auth.lock` in its home folder for the write. Several Codex homes whose `auth.json` and `auth.lock` are links to one folder therefore share one session and one lock. [Lock, lines 194–212, and save, lines 274–296](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/login/src/auth/storage.rs#L194-L296) · [Link resolution, lines 10–32](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/login/src/auth/storage_file.rs#L10-L32)
- **Codex stores its sign-in in a file when told so.** The setting `cli_auth_credentials_store = "file"` keeps the sign-in in `auth.json` under `CODEX_HOME`, also on macOS, where the default may use the keychain. [OpenAI, credential storage](https://learn.chatgpt.com/docs/auth#credential-storage)

## What the owner observes when this part is done

- **Claude Code, sprint A.** The Harnesses page has a list of sign-ins for each harness. The owner adds a Claude Code sign-in with a name in the mock's "Add account" dialog. "Sign in here" opens the sign-in terminal on the chosen machine, where `claude setup-token` runs; the owner approves in the browser, and the server keeps the token. The owner may instead run the command in a terminal of the owner's own and paste the token. Within a minute, the sign-in shows "Works" for every online machine that has Claude Code.
- **The login folder of the mock.** "Use my existing sign-in" takes the sign-in that the chosen machine already has in the owner's harness folder, and an absolute login folder takes the sign-in of that folder. The server then holds that sign-in as the machine's session, and agents still get folders of their own.
- **The account's row follows the mock.** It shows the account that the harness reports, the machine, the state, the 5-hour and weekly limits, and the agents that use it. "Use for new agents on Studio" marks the account for new agents on that machine. "Sign out" removes the secret and keeps the account, which shows "Signed out" until the owner signs in again.
- **No machine needs a sign-in of its own.** A machine that just joined runs a Claude Code lead, although nobody signed Claude Code in on it. This holds on a Mac whose client runs as a LaunchAgent and whose own Claude Code is signed out (issue 1811).
- **The owner's own Claude Code and the agents no longer see each other's conversations.** An agent's conversation does not appear in the owner's own Claude Code history. A resumed agent continues its own conversation.
- **The owner manages each sign-in.** The owner renames a sign-in, turns it off and on, moves it up or down, gives it a model for new agents, checks it again, replaces its token, and removes it. Before a removal, the dialog says that the active agents on it will stop and lists them, each linked to its agent. The removal stops those agents, by the owner's ruling of 2026-11-25 (issue 261).
- **New project offers the sign-in of the lead.** The preferred sign-in of the harness is selected.
- **A refused sign-in is named.** A start that the harness refuses fails with the existing reason "signed out". The thread names the sign-in, and the sign-in shows "Refused" for that machine. After the owner replaces the token, "Resume" works.
- **A new token reaches running agents.** After "Replace token", a working agent finishes its turn, and its next turn runs with the new token. An idle agent takes it before its next message. The thread holds a note that names the sign-in.
- **Usage lists a sign-in once.** Readings from every machine that uses the sign-in appear in one row, under the sign-in's name.
- **The first run offers a sign-in.** The first run's step "Harnesses" opens the same dialog, and the owner can skip it.
- **Codex, sprint B.** The owner adds a Codex sign-in with a name and picks a machine. The dialog shows the vendor's address as a link and a one-time code. The owner approves the code in the browser, and the machine shows "Works". The owner signs the same sign-in in on another machine with "Sign in on" and that machine's name.
- **A Codex agent follows only its role.** A Codex worker no longer names the owner's global instructions or offers to review the owner's plugins (issue 1855). It has only LGTM Studio's tool server (issue 1850, item 1). Its conversations do not appear in the owner's own list of Codex sessions.
- **Every sign-in method, sprint C.** "Add account" offers every method that the harness's vendor offers. For Claude Code these are the subscription, a key of Anthropic's programming interface, Amazon Bedrock, Google Vertex AI and Microsoft Foundry. For Codex they are the ChatGPT account and a key of OpenAI's programming interface. A lead starts with each kind, and Usage shows the tokens of a key's sign-in with its windows as unknown.

## The rules

### The server keeps each sign-in

1. A sign-in belongs to one harness. In this part the harness is `claude` or `codex`. Cursor and Gemini use the same records in part 7.
2. The secret of a sign-in lives only in OpenBao. PostgreSQL keeps its identifier, harness, name, place in the order, enabled state, model for new agents, revision and times.
3. No reply of the public interface, no log line, no stored command, no event and no file of the server holds a secret.
4. The secret of a Claude Code sign-in is one token from `claude setup-token`. It is one to 4,096 bytes of printable ASCII without spaces. It comes from the sign-in terminal (rule 64) or from the owner's paste, and the website never shows it again. A sign-in taken from a login folder (rule 66) holds a session for each machine instead.
5. A Codex sign-in is one ChatGPT account with one Codex session for each machine. Each session comes from the vendor's device-code sign-in on that machine. The server never hands one machine's session to another machine.
6. OpenBao keeps a Claude Code token under `sign-ins/<sign-in id>`, and a Codex session under `sign-ins/<sign-in id>/machines/<machine id>`.
7. Each change of a secret raises the sign-in's revision by one. For Codex, each session has a revision of its own.
8. The sign-ins of one harness have an order. The owner may mark one sign-in of a harness as the one for new agents on a machine, as the mock's "Use for new agents on {machine}" does. The preferred sign-in of that harness on that machine is the marked one while it is enabled and usable there, and otherwise the first enabled sign-in in the order that can be used there. A Claude Code sign-in with a token can be used on every machine. A sign-in with sessions, such as a Codex sign-in, can be used on a machine that has its session.
9. A name is one to 64 bytes and is unique within its harness.
10. A sign-in that is turned off is handed to no new start. Agents that already run with it keep running.
11. The model for new agents is optional. A start whose request and whose registry name no model gets it, when the harness's description on that machine lists it.
12. A removal first stops every agent that runs with the sign-in, as the owner's Stop does, and each stopped agent's thread records that its sign-in was removed. It then deletes the secrets of the sign-in from OpenBao and its records from PostgreSQL. A stopped agent keeps its conversation, and a resume uses the preferred sign-in of rule 8. The owner ruled on 2026-11-25 that a removed account's agents stop (issue 261).
13. The removal of a machine deletes that machine's Codex sessions and their state rows.

### A machine receives a sign-in

14. A command names a sign-in by its identifier. It never carries the secret.
15. The client fetches a secret through `GetSignIn`, a call beside the stream that presents the connection token of the current stream.
16. The server answers `GetSignIn` only for an enabled sign-in that a command of this machine names, while that command is unsettled, or that the current start of an agent of this machine names. Any other request gets `permission_denied`. A Codex request gets only this machine's session.
17. The client keeps a Claude Code token in memory only. It passes the token to the adapter in the environment as `CLAUDE_CODE_OAUTH_TOKEN`. It never writes the token into a file, a journal, a launch record or a log.
18. The client keeps a Codex session as `auth.json` in the folder `sign-ins/codex/<sign-in id>/` of its state folder. The folder has mode 0700, and the file has mode 0600. A file `revision` beside it holds the session's revision.
19. When Codex rewrites a session file, the client sends the new document with `PutSignIn` and the revision it started from. The server stores it when that revision is current and answers with the new revision. When the server has a newer revision, it answers with that revision and stores nothing, and the client fetches the newer document and replaces its file.
20. The client fetches a Codex document only when it has no file for the session, or when the server's revision is newer than its own. A document that waits to be sent with `PutSignIn` is never overwritten by an older one.
21. A changed secret reaches a running agent after its current turn ends, by the owner's decision of 2026-12-02. The server records the revision of the sign-in that each start received. When the secret of a sign-in changes, through "Replace token", a new sign-in on a machine (rule 58), or a sign-in of rule 66 again, every living agent of that sign-in whose start holds an older revision takes the new one. A working agent takes it when its current turn ends, and an idle agent at once. The server ends the start and starts the agent again on its saved conversation with the new secret, as a resume does by rule 45. A message that the owner sends in between waits, and it begins the first turn of the new start. The thread holds the note `THREAD_NOTE_KIND_SIGN_IN_RENEWED` with the sign-in's name. A renewal that a harness writes itself into the machine's session file (rule 19) restarts no agent, because every agent of that session reads the same file through its link (rule 25).

### Each agent has a harness folder of its own

22. Each agent gets the folder `harness-homes/<agent id>/` in the client's state folder at its first start on that machine. The folder has mode 0700.
23. The folder stays through every start of the agent, so that a resume finds its conversation. It is removed with the client's state folder.
24. A Claude Code agent runs with `CLAUDE_CONFIG_DIR` set to its folder. The client writes nothing into the folder. The empty `settingSources` and `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1` stay as they are.
25. A Codex agent runs with `CODEX_HOME` set to its folder, from sprint B. The client writes `config.toml` with exactly one key, `cli_auth_credentials_store = "file"`. It links `auth.json` and `auth.lock` in the folder to the machine's session folder of the start's sign-in. `CODEX_CONFIG` stays as it is.
26. Every agent of one Codex sign-in on one machine therefore shares one session and one lock, as every Codex agent shares the owner's folder today.
27. Each description and each device sign-in uses a new harness folder in the client's state folder. The client removes that folder when the work ends, whatever its outcome.
28. The guard takes `CLAUDE_CONFIG_DIR`, `CODEX_HOME` and `CLAUDE_CODE_OAUTH_TOKEN` only from the client's launch. It never takes them from the service's environment, and `agent_environment` keeps refusing them.
29. An agent of a harness that this part covers never runs with the machine's own sign-in or the owner's harness folder. Codex keeps the owner's folder until sprint B is built. Cursor and Gemini keep it until part 7.
30. A start whose sign-in cannot be fetched, or whose harness refuses the sign-in, fails with the existing reason `AGENT_REPORT_REASON_SIGNED_OUT`.
31. Issue 1857 stays open. Codex's sandbox still writes empty mount points into the shared temporary folder, and a private temporary folder belongs to the isolation of agents in part 12.

### The filter knows every sign-in that the client holds

32. The output filter masks each Claude Code token that the client holds, in every form that `secretForms` makes.
33. The filter masks the tokens of each Codex session file of the machine. It reads a file again when the file changes.
34. The filter keeps masking the owner's own `.claude/.credentials.json` and `.codex/auth.json`, because agents still run as the owner's user.
35. The client sends each new list to the keepers through `FilterSecrets`, as it does today.

### Descriptions and the state of a sign-in on each machine

36. `DescribeHarness` names the sign-in that the description uses.
37. The server describes each machine and harness with the preferred sign-in there. It does so after each scan, and after a change of the sign-ins changes the preferred sign-in of a machine.
38. A harness that this part covers and that has no sign-in usable on a machine is not described there. Its choice shows "Signed out".
39. The server keeps, for each sign-in and machine, the last outcome and its time: "Works", "Refused" or "Not checked". A Codex sign-in without a session on a machine shows "No session" there.
40. A signed-in description and an `AgentStarted` of a start with the sign-in record "Works". A description that reports signed out and a start that fails as signed out record "Refused".
41. "Check" on a sign-in describes the harness with that sign-in on each online machine where it can be used.

### Which sign-in a start gets

42. A lead gets the sign-in that New project names. Without one, it gets the preferred sign-in of its harness on its machine.
43. A worker gets the first sign-in in the order that is enabled, usable on its machine, and not excluded by the usage filter. The choice is made under the same machine lock that records the worker's start today.
44. A harness without such a sign-in is skipped in the same way as a harness whose accounts are all near their limit. The usage refusal applies when no harness remains.
45. A resume uses the agent's recorded sign-in while it is enabled and usable on the machine. Otherwise it uses the preferred sign-in, and the agent's record names the new one.
46. A failed start names its sign-in in the thread, and its note opens that sign-in on the Harnesses page.

### Usage counts a sign-in once

47. An observation of usage from a description or a start that used a sign-in names that sign-in.
48. The server keys the usage account of such an observation by the sign-in, not by the machine and harness. The newest observation of a window wins, whichever machine sent it.
49. The account identifier of the usage design stays as it is. When the harness reports another account under the same sign-in, the readings of the old account are dropped, as for a changed sign-in today.

### The device sign-in of Codex

50. The owner starts it on the website for one Codex sign-in and one machine that has Codex.
51. The server sends `BeginSignIn`, which expires after 15 minutes.
52. The client starts the pinned Codex app-server under the guard, with a new harness folder and `cli_auth_credentials_store = "file"`. It sends `account/login/start` with `type: "chatgptDeviceCode"`.
53. The client accepts only an `https` address on the host that the pinned Codex's device sign-in uses. A builder records that host in a fixture from the pinned version. A pin update checks it again.
54. The client reports the address, the code and the expiry in the event `SignInCode`.
55. The client waits for `account/login/completed` with `success: true`. It then reads `auth.json` from the harness folder, sends it with `PutSignIn` and the attempt's identifier, and reports `SignInFinished`.
56. `CancelSignIn` sends `account/login/cancel` and ends the attempt. An expiry does the same.
57. A failure reports a reason from a fixed list. On 2026-12-04, issue 118 directed the client to pass the vendor's own message through its secret filter and carry it with a failed sign-in when the vendor supplies it.
58. A new attempt for a machine that already has a session replaces the session when it succeeds.

### Agents that existed before this part

59. An agent whose earlier start used the owner's harness folder has no folder of its own yet. Its conversation is not copied, by the owner's decision of 2026-12-02. This is choice 5.
60. A resume of such an agent finds no conversation in its new folder and fails with `AGENT_REPORT_REASON_SESSION_MISSING`, as today. The owner starts a new agent instead.
61. A harness folder of this part survives every update of the client, because it lives in the client's state folder (rule 23). A resume after an update finds its conversation.

### The account dialogs of the mock

These rules follow the mock's "Add account" and "Sign in" dialogs and the account's row, by the owner's decision of 2026-12-02.

62. "Add account" names the harness, the sign-in's name, the machine, and the login folder: "Use my existing sign-in", "A separate sign-in", or an absolute folder under "Advanced login folder". A harness that is not installed on the machine shows the mock's install step first (part 10, rule 52).
63. "Sign in here" starts a sign-in attempt on the chosen machine, by rules 51 to 58 with the method "terminal". The client runs the harness's own sign-in program under the guard, in a new harness folder, in a pseudo-terminal. The page shows the program's output in the sign-in terminal panel and sends the owner's keys to it, as `src/frontend/src/live/signin.tsx` does.
64. For Claude Code the program is `claude setup-token`. The client reads the token from the program's output, masks it in the output that it relays, and stores it with `PutSignIn` as the sign-in's token.
65. For Codex the program is the pinned Codex app-server's device sign-in of rules 52 to 55. The panel shows its address as a link and its code, as the mock's sign-in dialog does (`SignIn` in `src/frontend/src/dialogs.tsx`). Part 7 names the programs of Gemini and Cursor.
66. "Use my existing sign-in" and an absolute login folder take the sign-in that the folder already holds on the chosen machine. The client reads it once: `.credentials.json` of a Claude Code folder, or `auth.json` of a Codex folder. It sends the document with `PutSignIn`, and the server keeps it as that machine's session of the sign-in, by rules 6, 18 to 20 and 33. Item s2-signin-client-claude records in a fixture how Claude Code renews such a document, and on macOS how the client reads it from the keychain entry of that folder.
67. The client never gives the owner's folder itself to an agent. An agent of a sign-in with sessions gets links to the machine's session files in its own harness folder, as rule 25 says for Codex. Issue 1855 stays closed.
68. "Run the command in your own terminal" stays as the second way. For Claude Code the owner pastes the token from `claude setup-token` into the dialog's token field. For a harness with sessions the owner runs the program in the chosen login folder, and "Check again" takes the folder's sign-in by rule 66.
69. A description reports the account that the harness signed in with, as the harness names it, at most 256 bytes. The server keeps it for each sign-in and machine, and the account's row shows it beside the machine. This replaces choice 8 and the usage design's rule that kept the account address on the machine.
70. "Sign out" removes the secret of the sign-in, or the session of the chosen machine for a sign-in with sessions. The record stays and shows "Signed out" there. "Sign in" opens the sign-in dialog again. Agents that run with the sign-in keep running until they end.
71. "Use for new agents on {machine}" marks the sign-in by rule 8. A sign-in that is turned off or signed out loses its mark.
72. The account's row shows the 5-hour and weekly windows of its usage account, as the Usage page does, and the agents that use it.
73. A failed start offers "Sign in on {machine}" in its thread and composer, as the mock does. It opens the sign-in dialog of the start's sign-in on that machine.
74. The output filter masks the token of an attempt from the moment the client reads it, and an attempt's output is kept in memory only, at most 64 kibibytes, and never logged.

### Every sign-in method of a vendor (sprint C)

These rules follow the owner's decision of 2026-12-02 that every harness accepts every sign-in method that its vendor offers.

75. A sign-in has a kind: a subscription, a key, or a cloud platform. The kinds of rules 1 to 74 are subscriptions. The kind is chosen in "Add account" and never changes.
76. Each harness offers the kinds and methods that its vendor documents for its pinned release. Item s2-signin-methods-preflight records them in a fixture, and a pin update records them again. A method that the pinned release does not accept is not offered.

| Harness | Subscription | Key | Cloud platform |
|---|---|---|---|
| Claude Code | The token of `claude setup-token`, or a login folder (rules 62 to 68) | A key of Anthropic's programming interface, passed as `ANTHROPIC_API_KEY` | Amazon Bedrock, Google Vertex AI and Microsoft Foundry, each with the variables that Anthropic's page names for it |
| Codex | The ChatGPT account (rules 50 to 58), or a login folder | A key of OpenAI's programming interface, through the app-server's login type `apiKey` | None today |

77. A key is one to 4,096 bytes of printable ASCII without spaces. It serves every machine, as a Claude Code token does. The client keeps it in memory only and passes it in the harness's environment, or through the app-server's login for Codex. For Codex the client then stores nothing in `auth.json`.
78. A cloud platform sign-in holds the platform's name, its variables as name and value pairs from the fixed list of the preflight, and at most one credentials file of up to 32,768 bytes, such as a service account file of Google. OpenBao keeps it as one document under `sign-ins/<sign-in id>`. The client passes the variables in the harness's environment, writes the credentials file with mode 0600 into the folder `sign-ins/<harness>/<sign-in id>/` of its state folder, and names that file in the platform's variable. The file is removed when the sign-in or its secret is removed.
79. The guard takes the variables of rules 77 and 78 only from the client's launch. The setting `agent_environment` refuses the prefixes `ANTHROPIC_`, `CLAUDE_CODE_USE_`, `AWS_`, `GOOGLE_`, `CLOUD_ML_` and `OPENAI_`.
80. The output filter masks every key, every value of a cloud platform sign-in that the preflight marks secret, and the private key of a credentials file, in every form that `secretForms` makes.
81. A key or a cloud platform sign-in has no limit windows. Usage shows its tokens of today, this week and 30 days, with its windows as unknown. A turn that the vendor refuses for a spent quota marks the sign-in denied, as part 7, rules 46 and 47, say for a harness without limit readings.
82. "Add account" shows the kinds of the chosen harness. A key is pasted. A cloud platform shows the fields of its variables and a field for the credentials file. The website never shows a secret again.
83. "Check" describes the harness with the sign-in, as for a subscription. A description that the vendor refuses records "Refused".
84. Rules 8, 10 to 12, 21, 42 to 46 and 70 apply to every kind. The order of rule 8 mixes the kinds, so the owner can place a key after the subscriptions as a fallback.

## Contract changes

Link revision 4 and the public interface are amended in place.
Each named field, each arm of a oneof and each enum value after its zero value takes the next free number. The number in brackets is today's next free number.

### Link revision 4

| File and message | Exact fields |
|---|---|
| `lgtm/link/v1/signins.proto`, new | `BeginSignIn` has `string attempt_id = 1`, `string sign_in_id = 2` and `string harness = 3`. `CancelSignIn` has `string attempt_id = 1`. `SignInCode` has `string attempt_id = 1`, `string verification_url = 2`, `string user_code = 3` and `google.protobuf.Timestamp expires_at = 4`. `SignInFinished` has `string attempt_id = 1` and `SignInOutcome outcome = 2`. `SignInOutcome` has `SIGN_IN_OUTCOME_UNSPECIFIED = 0`, then `SIGN_IN_OUTCOME_SIGNED_IN`, `SIGN_IN_OUTCOME_EXPIRED`, `SIGN_IN_OUTCOME_CANCELLED`, `SIGN_IN_OUTCOME_HARNESS_MISSING` and `SIGN_IN_OUTCOME_OTHER`. `GetSignInRequest` has `string sign_in_id = 1`. `GetSignInResponse` has `uint64 revision = 1` and `oneof material { string claude_token = 2; bytes codex_session = 3; }`. `PutSignInRequest` has `string sign_in_id = 1`, `uint64 base_revision = 2`, `optional string attempt_id = 3` and `bytes codex_session = 4`. `PutSignInResponse` has `uint64 revision = 1` and `bool stored = 2`. |
| `lgtm/link/v1/link.proto`, `LinkService` | Add `rpc GetSignIn(GetSignInRequest) returns (GetSignInResponse)` and `rpc PutSignIn(PutSignInRequest) returns (PutSignInResponse)`. Both are calls beside the stream under the rules of `GetStartInstructions`: the header `Lgtm-Link-Token` names the current stream of an approved machine. |
| `lgtm/link/v1/commands.proto`, `Command.action` | Add `BeginSignIn begin_sign_in` [45] and `CancelSignIn cancel_sign_in` [46]. |
| `lgtm/link/v1/events.proto`, `Event.report` | Add `SignInCode sign_in_code` [46] and `SignInFinished sign_in_finished` [47]. |
| `lgtm/link/v1/agents.proto` | Add `optional string sign_in_id` [18] to `StartAgent`. Add `optional string sign_in_id = 2` to `DescribeHarness`. The comment of `StartAgent` says that a start of a covered harness without a sign-in fails as signed out. |
| `lgtm/link/v1/usage.proto`, `AccountUsageObserved` | Add `optional string sign_in_id` [7]. |

Bounds: a sign-in or attempt identifier is a lowercase UUID of 36 bytes. A Claude Code token is one to 4,096 bytes of printable ASCII without spaces. A Codex session is one to 32,768 bytes of JSON with an object `tokens` that holds `access_token` and `refresh_token`. A `verification_url` is at most 512 bytes and uses `https`. A `user_code` is one to 32 bytes of letters, digits and dashes. The server refuses a `PutSignIn` without `attempt_id` for a machine that has no session of that sign-in, and one with an `attempt_id` that does not name a waiting attempt of this machine.

A `GetSignInResponse` and a `PutSignInRequest` are the only link messages that hold a secret. Neither is stored in the client's event buffer, the server's command table, or a log. The server logs neither call's body.

### Public interface

Add `SignInService` in `lgtm/v1/signins.proto`. Every call requires a website session. Each mutation requires `Lgtm-Request-Key` under the rules of `AgentService`. `GetServer` lists `lgtm.v1.SignInService` when the server has it.

| Call or message | Exact fields |
|---|---|
| `WatchSignIns(WatchSignInsRequest) returns (stream WatchSignInsResponse)` | The request is empty. The response has `repeated SignIn sign_ins = 1` and `FeedPosition position = 2`. The server sends a whole snapshot on open and after each committed change. On 2026-12-02 the contract gave the response the shared watch shape that every `Watch` call of `lgtm.v1` must have: `oneof change { SignInList all = 1; SignIn saved = 2; string removed_id = 3; }` and `FeedPosition position = 4`, with `SignInList` holding `repeated SignIn sign_ins = 1`. |
| `SignIn` | `string id = 1`, `string harness = 2`, `string name = 3`, `bool enabled = 4`, `uint32 position = 5`, `optional string default_model_id = 6`, `google.protobuf.Timestamp added_at = 7`, `google.protobuf.Timestamp secret_changed_at = 8`, `repeated SignInMachine machines = 9` and `optional SignInAttempt attempt = 10`. |
| `SignInMachine` | `string client_id = 1`, `SignInMachineState state = 2` and `google.protobuf.Timestamp checked_at = 3`. `SignInMachineState` has `SIGN_IN_MACHINE_STATE_UNSPECIFIED = 0`, then `SIGN_IN_MACHINE_STATE_NOT_CHECKED`, `SIGN_IN_MACHINE_STATE_WORKS`, `SIGN_IN_MACHINE_STATE_REFUSED` and `SIGN_IN_MACHINE_STATE_NO_SESSION`. |
| `SignInAttempt` | `string id = 1`, `string client_id = 2`, `SignInAttemptState state = 3`, `optional string verification_url = 4`, `optional string user_code = 5` and `google.protobuf.Timestamp expires_at = 6`. `SignInAttemptState` has `SIGN_IN_ATTEMPT_STATE_UNSPECIFIED = 0`, then `SIGN_IN_ATTEMPT_STATE_STARTING`, `SIGN_IN_ATTEMPT_STATE_WAITING_FOR_OWNER`, `SIGN_IN_ATTEMPT_STATE_SIGNED_IN`, `SIGN_IN_ATTEMPT_STATE_EXPIRED`, `SIGN_IN_ATTEMPT_STATE_CANCELLED` and `SIGN_IN_ATTEMPT_STATE_FAILED`. The watch shows the latest attempt of a sign-in for one hour after it ends. |
| `AddSignIn(AddSignInRequest) returns (AddSignInResponse)` | The request has `string harness = 1`, `string name = 2` and `optional string claude_token = 3`. A Claude Code sign-in requires the token. A Codex sign-in refuses it. The response has `SignIn sign_in = 1`. A new sign-in goes last in the order. |
| `ReplaceClaudeToken(ReplaceClaudeTokenRequest) returns (ReplaceClaudeTokenResponse)` | The request has `string sign_in_id = 1` and `string claude_token = 2`. The response has `SignIn sign_in = 1`. |
| `UpdateSignIn(UpdateSignInRequest) returns (UpdateSignInResponse)` | The request has `string sign_in_id = 1`, `optional string name = 2`, `optional bool enabled = 3`, `optional uint32 position = 4` and `optional string default_model_id = 5`. A present empty `default_model_id` clears it. A position past the end moves the sign-in last. The response has `SignIn sign_in = 1`. |
| `RemoveSignIn(RemoveSignInRequest) returns (RemoveSignInResponse)` | The request has `string sign_in_id = 1`. The response is empty. |
| `CheckSignIn(CheckSignInRequest) returns (CheckSignInResponse)` | The request has `string sign_in_id = 1`. The response is empty. The outcomes arrive through the watch. |
| `StartMachineSignIn(StartMachineSignInRequest) returns (StartMachineSignInResponse)` | Sprint B. The request has `string sign_in_id = 1` and `string client_id = 2`. The response has `SignInAttempt attempt = 1`. A sign-in of another harness than `codex` gets `failed_precondition`. A machine without Codex or offline gets `failed_precondition`. A second waiting attempt of the same sign-in gets `already_exists`. |
| `CancelMachineSignIn(CancelMachineSignInRequest) returns (CancelMachineSignInResponse)` | Sprint B. The request has `string attempt_id = 1`. The response is empty. |
| `lgtm/v1/agents.proto` | Add `optional string sign_in_id` [27] to `Agent`. Add `optional string sign_in_id` [6] to `HarnessChoice`. Add `THREAD_NOTE_KIND_SIGN_IN_RENEWED` [23] to `ThreadNoteKind`, with the sign-in's name as its subject (rule 21). |
| `lgtm/v1/projects.proto`, `CreateProjectRequest` | Add `optional string sign_in_id` [11]. A sign-in of another harness, a sign-in that is turned off, or one not usable on the machine gets `failed_precondition`. |
| `lgtm/v1/usage.proto`, `AccountUsage` | Add `optional string sign_in_id` [9]. The website labels such a row with the sign-in's name. |

### Fields for the account dialogs of the mock

| Place | Exact fields |
|---|---|
| `lgtm/link/v1/signins.proto` | `BeginSignIn` adds `SignInMethod method` and `optional string login_folder`. `SignInMethod` has `SIGN_IN_METHOD_UNSPECIFIED = 0`, then `SIGN_IN_METHOD_TERMINAL`, `SIGN_IN_METHOD_DEVICE_CODE` and `SIGN_IN_METHOD_EXISTING_FOLDER`. New event `SignInOutput` with `string attempt_id = 1`, `uint64 offset = 2` and `bytes data = 3`, at most 16,384 bytes, masked. New command `SignInInput` with `string attempt_id = 1`, `uint64 sequence = 2` and `bytes data = 3`, at most 4,096 bytes. `PutSignInRequest` adds `optional string claude_token` and `optional bytes session_document`, which replaces `codex_session` for every harness. Numbers given on 2026-12-02: `BeginSignIn.method = 4` and `login_folder = 5`; `Command.action` gains `sign_in_input = 47`; `Event.report` gains `sign_in_output = 48`; `PutSignInRequest` holds `oneof document { bytes session_document = 4; string claude_token = 5; }`, which also replaces the Gemini arm of part 7. |
| `lgtm/link/v1/agents.proto`, the description report | Add `optional string account` [9], at most 256 bytes. |
| `lgtm/v1/signins.proto` | `SignInMachine` adds `optional string account`, `bool preferred` and `SignInMachineState` value `SIGN_IN_MACHINE_STATE_SIGNED_OUT`. `StartMachineSignIn` adds `SignInMethod method` and `optional string login_folder`, and is offered for every harness. New calls `WatchSignInOutput(attempt_id)` as a stream of output with offsets, `SendSignInInput(attempt_id, sequence, data)`, `SignOut(sign_in_id, optional client_id)` and `SetMachinePreferred(sign_in_id, client_id, bool preferred)`. `SignIn` adds the usage windows of its account as in `AccountUsage`. Numbers given on 2026-12-02: `SignInMachine.account = 4` and `preferred = 5`; `SIGN_IN_MACHINE_STATE_SIGNED_OUT = 5`; `StartMachineSignInRequest.method = 3` and `login_folder = 4`; `SignIn.limits = 11`, a `repeated AccountUsageLimit`. The output stream is named `FollowSignInOutput`, because a call whose name starts with `Watch` must have the shared watch shape. `SignOut` takes `SignInServiceSignOutRequest` and `SignInServiceSignOutResponse`, because `SessionService` already has `SignOutRequest`. |

### Fields for every sign-in method (sprint C)

| Place | Exact fields |
|---|---|
| `lgtm/link/v1/signins.proto`, `GetSignInResponse.material` | Add `string api_key` [the arm 4 that part 7 adds, now for every harness] and `PlatformSecret platform` [6]. `PlatformSecret` has `string platform = 1`, `repeated SecretVariable variables = 2` and `optional bytes credentials_file = 3`. `SecretVariable` has `string name = 1` and `string value = 2`. A platform is one of `bedrock`, `vertex` and `foundry`, at most 16 variables, each name at most 64 bytes and each value at most 4,096 bytes. |
| `lgtm/v1/signins.proto`, `SignIn` | Add `SignInKind kind` [12]. `SignInKind` has `SIGN_IN_KIND_UNSPECIFIED = 0`, then `SIGN_IN_KIND_SUBSCRIPTION`, `SIGN_IN_KIND_KEY` and `SIGN_IN_KIND_PLATFORM`. Add `optional string platform` [13]. |
| `lgtm/v1/signins.proto`, `AddSignInRequest.secret` and `ReplaceSignInSecretRequest.secret` | The oneof of part 7 gains `PlatformSecret platform` [6 in `AddSignInRequest`, 5 in `ReplaceSignInSecretRequest`]. Its `api_key` serves every harness. A Codex sign-in accepts `api_key` and refuses the others. |
| `lgtm/v1/signins.proto`, new `WatchSignInMethods` | The request is empty. The response has `repeated HarnessSignInMethods harnesses = 1`. `HarnessSignInMethods` has `string harness = 1`, `repeated SignInKind kinds = 2` and `repeated PlatformFields platforms = 3`. `PlatformFields` has `string platform = 1`, `repeated string variables = 2`, `repeated string secret_variables = 3` and `bool credentials_file = 4`. It comes from the preflight's fixture. On 2026-12-02 the contract gave the response the shared watch shape: `oneof change { HarnessSignInMethodsList all = 1; HarnessSignInMethods saved = 2; string removed_id = 3; }` and `FeedPosition position = 4`, with `HarnessSignInMethodsList` holding `repeated HarnessSignInMethods harnesses = 1`. |

Errors: an unknown harness, a name or token outside its bounds, and a token for a Codex sign-in get `invalid_argument`. A kind or a platform that the harness does not offer, and a variable outside the platform's list, get `invalid_argument`. A name that its harness already has gets `already_exists`. An unknown sign-in or attempt gets `not_found`. OpenBao out of reach gets `unavailable`, and the database keeps no half of the change.

## Work items

The items are built in three sprints. Sprint A gives Claude Code its sign-ins and every agent of Claude Code its folder. Sprint B does the same for Codex. Sprint C adds the keys and cloud platforms of rules 75 to 84.
The account dialogs of the mock (rules 62 to 74) are built in sprint A for Claude Code. The attempts of rules 50 to 58 therefore move into sprint A: s2-signin-server-records builds the attempts, the terminal relay and `SignOut`; s2-signin-client-claude builds the terminal method, `claude setup-token`, and the existing folder; s2-signin-web builds the mock's "Add account" and "Sign in" dialogs on the server. Sprint B adds the Codex method to them.
Shared files are limited to the named additions. All other files belong only to the row that names them.

### Sprint A: Claude Code

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-signin-contract | Contract | The link and public messages of the three sprints, and the generated code. | `src/contracts/proto/lgtm/link/v1/signins.proto` (new), `src/contracts/proto/lgtm/link/v1/{link,commands,events,agents,usage}.proto` (the listed additions), `src/contracts/proto/lgtm/v1/signins.proto` (new), `src/contracts/proto/lgtm/v1/{agents,projects,usage}.proto` (the listed fields), `src/contracts/gen/go/lgtm/link/v1/{signins,link,commands,events,agents,usage}.pb.go`, `src/contracts/gen/go/lgtm/link/v1/linkv1connect/link.connect.go`, `src/contracts/gen/go/lgtm/v1/{signins,agents,projects,usage}.pb.go`, `src/contracts/gen/go/lgtm/v1/lgtmv1connect/signins.connect.go`, `src/contracts/gen/lgtm/link/v1/{signins,link,commands,events,agents,usage}_pb.{js,d.ts}`, `src/contracts/gen/lgtm/v1/{signins,agents,projects,usage}_pb.{js,d.ts}`. | The orchestrator's numbering. |
| s2-signin-server-records | Server | The sign-in records, their secrets in OpenBao, `SignInService` without the two calls of sprint B, the two calls beside the stream, and the removal of a machine's sessions. | New `src/server/internal/signins/{signins,records,service,watch,handover,migrate,signins_test,handover_test}.go` and `src/server/internal/signins/migrations/0001_sign_ins.sql`. The calls only in `src/server/internal/link/{unary,parts}.go`. Wiring only in `src/server/internal/app/start.go` and `src/server/internal/api/server.go`. The removal hook only in `src/server/internal/machines/records.go`. | s2-signin-contract. |
| s2-signin-server-starts | Server | The sign-in of each start, resume and description, the revision that each start received and the new start after a turn when the secret changed (rule 21), the state of each sign-in on each machine, the worker's choice of sign-in, and usage keyed by sign-in. | New `src/server/internal/signins/{choice,choice_test,states}.go` and `src/server/internal/agents/migrations/<next>_sign_in.sql`. Sign-in fields only in `src/server/internal/agents/{choices,lead,resume,workers,reports,thread,service}.go`, `src/server/internal/projects/create_project.go` and `src/server/internal/link/agent_actions.go`. The sign-in filter only in `src/server/internal/teams/selection/usage.go`. Keying by sign-in only in `src/server/internal/usage/{accounts,watch}.go`. Wiring only in `src/server/internal/app/agents_hooks.go`. | s2-signin-server-records. |
| s2-signin-client-claude | Client | The fetch of a sign-in, the harness folder of each agent and of each description for Claude Code, the guard's three new names, and the filter's held tokens. | New `src/client/internal/runner/{harness_home,harness_home_test}.go` and `src/client/internal/app/sign_ins_test.go`. The fetch only in `src/client/internal/link/calls.go`. Sign-in handling only in `src/client/internal/runner/{guard,describe,runner,acp_resume,usage}.go`, `src/client/internal/link/runner_commands.go` and `src/client/internal/app/{client,outgoing}.go`. | s2-signin-contract. |
| s2-signin-web | Website | The list of sign-ins on the Harnesses page with every action of sprint A, the sign-in in New project, the note of a refused start, the first run's step, and the count on a machine's details. | New `src/frontend/src/signins.tsx`, `src/frontend/src/server/signins.ts` and `src/frontend/e2e/sign-ins.spec.ts`. Sign-in changes only in `src/frontend/src/{harnesses.tsx,dialogs.tsx,screens/auth.tsx,screens/chat.tsx,screens/service.tsx,screens/live-usage.tsx,server/api.ts,css/service.css,texts/en.json}`. | s2-signin-contract. The browser checks wait for both server items. |
| s2-signin-paired-a | Stack | Checks G1 to G6 with the real server and client, the scripted Claude Code, and a browser. | New `src/linktest/{sign_ins_test,sign_ins_fixture_test}.go` and `src/linktest/testdata/stand-in/signins.go`. Dispatch only in `src/linktest/testdata/stand-in/main.go`. | Every item of sprint A. |

### Sprint B: Codex

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-signin-server-codex | Server | Attempts of the device sign-in, `StartMachineSignIn` and `CancelMachineSignIn`, the commands `BeginSignIn` and `CancelSignIn`, the reports `SignInCode` and `SignInFinished`, and `PutSignIn` with an attempt. | New `src/server/internal/signins/{attempts,attempts_test}.go` and `src/server/internal/signins/migrations/0002_attempts.sql`. Attempt handling only in `src/server/internal/signins/{service,handover,watch}.go`. Report handlers only in `src/server/internal/link/{parts,inbox}.go`. | Sprint A. |
| s2-signin-client-codex | Client | The harness folder of each Codex agent with its two links, the machine's session files and their renewal through `PutSignIn`, the device sign-in, and the filter's session files. | New `src/client/internal/runner/{signin_codex,signin_codex_test}.go`. Codex handling only in `src/client/internal/runner/{harness_home,harness_profile,guard,describe,usage_codex,runner}.go`, `src/client/internal/link/{commands,runner_commands,session,replay,filter,calls}.go` and `src/client/internal/app/{client,outgoing}.go`. | Sprint A. |
| s2-signin-web-codex | Website | The Codex sign-in dialog with the address and the code, "Sign in on" a machine, and its cancellation. | New `src/frontend/e2e/sign-ins-codex.spec.ts`. Codex changes only in `src/frontend/src/{signins.tsx,server/signins.ts,texts/en.json}`. | s2-signin-contract. The browser checks wait for s2-signin-server-codex. |
| s2-signin-paired-b | Stack | Checks G7 to G9 with the real server and client, a stand-in for the pinned Codex app-server, and a browser. | New `src/linktest/sign_ins_codex_test.go`. Device sign-in frames only in `src/linktest/testdata/stand-in/{codex,signins}.go`. | Every item of sprint B. |

### Sprint C: every sign-in method

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-signin-methods-preflight | Stack | The once-only record of the kinds, platforms and variables of rule 76 for the pinned Claude Code and Codex, from the vendors' pages and one real start with a key, run by the orchestrator. | New `src/server/internal/signins/testdata/methods.json` and `src/client/internal/runner/testdata/signin-methods/README.md`. | Nothing. |
| s2-signin-methods-server | Server | The kinds, the key and platform secrets in OpenBao, `WatchSignInMethods`, the checks of variables, and usage without windows for a key or platform. | New `src/server/internal/signins/{methods,methods_test}.go`. Kind handling only in `src/server/internal/signins/{signins,records,service,handover}.go` and `src/server/internal/usage/accounts.go`. | Sprint B and s2-signin-methods-preflight. |
| s2-signin-methods-client | Client | The key in the environment or the Codex login `apiKey`, the platform variables and credentials file, the guard's refused prefixes, and the filter's new secrets. | New `src/client/internal/runner/{signin_methods,signin_methods_test}.go`. Kind handling only in `src/client/internal/runner/{guard,describe,harness_profile,signin_codex}.go`, `src/client/internal/link/filter.go` and `src/client/internal/config/config.go`. | Sprint B and s2-signin-methods-preflight. |
| s2-signin-methods-web | Website | The kinds and the platform fields in "Add account", "Replace", and the kind on the account's row. | Changes only in `src/frontend/src/{signins.tsx,server/signins.ts,screens/service.tsx,texts/en.json}`. New `src/frontend/e2e/sign-ins-methods.spec.ts`. | s2-signin-contract. The browser checks wait for s2-signin-methods-server. |
| s2-signin-paired-c | Stack | Check G11 with the real server and client, the scripted harnesses, and a browser. | New `src/linktest/sign_ins_methods_test.go`. Method frames only in `src/linktest/testdata/stand-in/signins.go`. | Every item of sprint C. |

### Words on the screen

The builder of each website item keeps the mock's words, writes any new sentence as a label or an outcome only, and lists every new or changed sentence in its result for the owner to read afterwards, by the owner's rule of 2026-11-30. The expected new words are: "Sign-ins", "Add sign-in", "Name", "Token", "Replace token", "Check", "Works", "Refused", "Not checked", "No session", "Turned off", "Model for new agents", "Used by 2 agents", "Remove sign-in", "Sign in on Studio", "Code", "Waiting for approval", "Signed in", "Expired", "The new sign-in of {name} took effect.", "Subscription", "Key", "Cloud platform", "Credentials file".

## How part 6 is proven done

Use the real server and client against a test PostgreSQL database and a test OpenBao, with the scripted harnesses and a browser where named.
Each check plants the owner's own files in the test home folder: `.claude/.credentials.json`, `.claude/projects`, `.codex/auth.json`, `.codex/AGENTS.md`, a skill under `.codex/skills`, and a `.codex/config.toml` with a tool server named `lgtm` and one other tool server.

| Check | Outcome | What is observed |
|---|---|---|
| G1 | A Claude Code sign-in reaches every machine | Two machines run the scripted Claude Code, and neither has a sign-in of its own. The owner adds a sign-in in the browser. Both machines show "Works". A lead starts on each. The scripted harness reports the token in `CLAUDE_CODE_OAUTH_TOKEN` and a `CLAUDE_CONFIG_DIR` inside the client's state folder. A dump of the database, the client's event buffer and journals, the logs of both programs, and the thread hold no form of the token. |
| G2 | The owner's Claude Code folder stays apart | After a turn of a lead, the owner's `.claude/projects` is unchanged. The agent's folder holds its conversation. A resume continues it, also after the client is replaced by a newer build. A description leaves no folder behind. |
| G3 | A refused sign-in is named and repaired | The scripted harness refuses the token. The start fails as signed out, the thread names the sign-in, and the sign-in shows "Refused" for that machine. After "Replace token", "Resume" starts the lead with the new token. A second lead that was working during the replacement finishes its turn with the old token; its next turn reaches the scripted harness with the new token, on the same conversation, and its thread holds the note of rule 21. An idle third lead takes the new token before its next message. |
| G4 | The owner manages the sign-ins | With two sign-ins, the first turned off, a new worker gets the second. With the first turned on and above the usage threshold, a worker gets the second. A model for new agents reaches a start that names none. The removal dialog says that the active agents on the sign-in will stop and lists them. After the removal, those agents are stopped, their threads record why, and a resume uses the preferred sign-in. New project starts a lead with the chosen sign-in. |
| G5 | Usage counts a sign-in once | Two machines report readings for one sign-in. Usage shows one row under its name, with the newer reading of each window. |
| G6 | The first run and the machine's details | A fresh server's first run offers the sign-in dialog and lets the owner skip it. A machine's details show how many sign-ins of each harness work there. |
| G7 | A Codex sign-in through the device code | The owner adds a Codex sign-in and picks a machine. The browser shows the stand-in's address as a link and its code. When the stand-in completes, the machine shows "Works", and a Codex lead starts there. A second machine shows "No session" until its own device sign-in. A cancelled attempt and an expired attempt leave no session. |
| G8 | The owner's Codex folder stays apart | The stand-in reports a `CODEX_HOME` inside the client's state folder, a `config.toml` with exactly one key, and no `AGENTS.md` or skills. The session holds one tool server, `lgtm`, with the runner's keys. The owner's `.codex` folder is unchanged after a turn. |
| G9 | A Codex renewal reaches the server | The stand-in rewrites `auth.json` through the link, as a renewal does. The server's revision of that session rises by one. A second Codex agent on the same machine reads the renewed document. The logs and the thread hold no form of the new tokens. After a reinstall of the client's state folder, the machine fetches the renewed session from the server. |
| G10 | The account dialogs of the mock | "Sign in here" runs a scripted `claude setup-token` in the sign-in terminal; the page shows its output and its keys reach it; the token is stored and never appears in the relayed output, a log or the database. "Use my existing sign-in" on a machine whose test home holds `.claude/.credentials.json` stores it as that machine's session, and a lead there starts with a link to it in its own folder. The row shows the reported account and both windows. "Sign out" shows "Signed out", and "Use for new agents on" changes the sign-in of the next worker on that machine only. |
| G11 | Every sign-in method | The owner adds a Claude Code key, a Claude Code sign-in of each cloud platform with the fixture's variables and a credentials file, and a Codex key. A lead starts with each. The scripted Claude Code reports the key or the platform's variables in its environment and the credentials file at the named path with mode 0600. The Codex stand-in receives `account/login/start` with the type `apiKey`. A dump of the database, the client's event buffer and journals, the logs and the thread hold no form of a key, a secret variable or the credentials file. Usage shows each key's tokens with unknown windows. A variable outside the platform's list is refused. |

### Checks with real harnesses

These run once on real accounts, by the orchestrator, with the owner's approvals where a vendor asks a person.

- **Claude Code with a real token.** A lead starts with a token from `claude setup-token` in a harness folder of its own. The check records whether the usage reading of the usage design (the native identity and `get_usage`) works with such a token. If it does not, Usage shows the sign-in's plan windows as unknown until the rate-limit events of a turn arrive, as the usage design already allows.
- **A Mac without its own sign-in.** On the Mac Mini, a client that runs as a LaunchAgent, with Claude Code signed out, runs a lead with the server's token (issue 1811).
- **Codex with a real device sign-in.** The owner approves one device code. A Codex worker starts, and its first answer names no instruction or skill of the owner (issue 1855).

## What this part closes and what it leaves

| Item | After this part |
|---|---|
| Issue 1850, item 1 | Closed by sprint B. The owner's `config.toml` no longer reaches a Codex session. |
| Issue 1850, item 2 | Stays open. Which approvals Codex's own reviewer keeps is not about sign-ins. |
| Issue 1855 | Closed by sprint B. |
| Issue 719 | Closed by rule 27 for Claude Code in sprint A and for Codex in sprint B. |
| Issue 946 | The owner's Claude Code memory and hooks no longer reach an agent. The shared source of memories that the owner asked for on 2026-11-25 stays with the feature of memories. |
| Issue 1670 | The filter knows every token that the server hands out. The owner's own keychain value on macOS is still unknown to it. |
| Issue 261 | Closed as a design requirement: rule 12 stops the agents of a removed sign-in, after a dialog that names them. |
| Issue 1811 | Closed by sprint A. |
| Issue 1857 | Stays open for part 12. |

The website checklist places 12 lines in this part.

| Line | After this part |
|---|---|
| See how many sample accounts are signed in on a machine. | Built: a machine's details count the sign-ins that work there. |
| Add an account with a name and login folder and see installation and sign-in instructions. | Built as the mock's "Add account", with the login folder of rules 62 and 66, the install step, and the sign-in command. |
| Open the account sign-in terminal, see its output, and send input. | Built by rules 63 to 65. |
| Sign an account in or out, or check whether it is still signed in. | Built as "Sign in", "Sign out" (rule 70) and "Check sign-in again". |
| Enable or disable an account for starting agents. | Built. |
| Choose the account preferred for new agents on its machine. | Built by rules 8 and 71. |
| Choose an account's model for new agents. | Built. |
| Rename or remove an account after seeing its affected agents. | Built. |
| See account identity, machine, sign-in state, limits, and agents using the account. | Built by rules 69 and 72. |
| Choose the lead's account, model, and effort before starting the project. | Built in New project. |
| See a failed start, run the sign-in flow, or resume once the account is ready. | Built through the note of a refused start. |
| See detected harnesses and sign in to an account or skip this setup step. | Built in the first run. |

## Additions for the owner's yes

None of these is in a work item.
The owner made the sign-in with a key of a vendor's programming interface a rule on 2026-12-02 (rules 75 to 84), so it left this list.

- A bell entry 14 days before a Claude Code token is one year old.
- One Codex session shared by several machines, with the server coordinating each renewal.
- The removal of the harness folders of agents that have not started for a long time.

## Choices taken

Each earlier choice is now decided. "Mock" means the website mock decides it, by the owner's decision of 2026-12-02. "Detail" means it is a choice of how to build, taken with its default.

1. **A Claude Code sign-in comes from the sign-in terminal or a paste.** Mock: "Sign in here" and "run the command in your own terminal" of `AddSubscription`. Rules 4, 63, 64 and 68.
2. **A Codex sign-in has one session per machine.** Mock: the device code of `SignIn` in `dialogs.tsx`, on an account of one machine. The vendor's rule forbids sharing `auth.json`.
3. **The preferred sign-in is marked per machine.** Mock: "Use for new agents on {machine}" of `SubRow`. Rule 8, with the order as the fallback.
4. **A machine's own sign-in is taken, never used in place.** Mock: "Use my existing sign-in" of `AddSubscription`. Rules 66 and 67. Without such a sign-in, a covered harness runs only with a server-held sign-in.
5. **Agents that existed before this part start over.** Owner, 2026-12-02: nothing has shipped, so no conversation is copied (rules 59 to 61).
6. **A harness folder lives as long as the client's state folder.** Owner, 2026-12-02.
7. **A changed secret reaches a running agent after its current turn.** Owner, 2026-12-02 (rule 21).
8. **The identity on the screen is the account that the harness reports.** Mock: the account and machine line of `SubRow`. Rule 69.
9. **The sign-in terminal is built.** Mock: `TerminalPanel` in `live/signin.tsx`, confirmed by the owner on 2026-12-02. Rules 63 to 65.
10. **The model for new agents applies last.** Detail: a model in the request or from the selection registry wins over it.
11. **Every harness accepts every sign-in method of its vendor.** Owner, 2026-12-02 (rules 75 to 84).

## Deployment modes, added on 2026-12-08

The owner's [four deployment modes](../modes.md) distinguish the machine that reports a login from the computer displaying the website.
They do not replace the server's ownership of sign-ins or the existing rules for secrets and machine sessions.

| Mode | Sign-in behavior |
|---|---|
| Single node local mode (SNLM) | The server and its only client run on the person's computer. The sign-in terminal and login-folder operations use that computer. A machine selector is unnecessary. The future desktop app's local server secret signs the person into Studio; it does not sign a harness into its vendor. |
| Multi node local mode (MNLM) | The sign-in terminal and login-folder operations run on the selected client on the local network. A reported machine login belongs to that client, which may differ from the computer displaying the website. |
| Single node remote mode (SNRM) | The hosted server keeps the sign-in records. The sign-in terminal and login-folder operations use the person's one client machine. A folder on the hosted server is not that client's login folder. |
| Multi node remote mode (MNRM) | The hosted server keeps the sign-in records. Each operation names its client machine. A working account or machine session on one client does not establish usability on another. |

A machine-reported login alone must not appear as a usable Studio sign-in in any mode.
Issues 2118 and 2119 record the same-day correction to the misleading readiness and disabled-button behavior.
These mode notes do not approve a new import method or the automatic reuse of a machine's login folder.
The existing vendor-specific token and per-machine session rules still govern which clients can use a server-held sign-in.
