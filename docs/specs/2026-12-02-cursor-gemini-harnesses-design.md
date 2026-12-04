# Stage 2, part 7. Cursor and Gemini as harnesses

The Gemini CLI portions are superseded by the [Antigravity CLI design of 2026-12-03](2026-12-03-antigravity-harness-design.md).

This document is a design.
It is part 7 of the work after the move, in `.plans/epics/go-rewrite/epic.md`, "The work after the move".
It was written on 2026-12-02 against the code at commit `ebb1476f`, and it was not reviewed.
It builds on the design of part 6, `docs/specs/2026-12-02-server-holds-every-sign-in-design.md`, which is not built yet. Where this design changes a message of part 6, it says so, and the two are built as one contract.
Every field number of an existing file is written as "next free", with today's next free number in brackets, because the orchestrator merges the contract changes of parts that are designed at the same time.
[Order of work](../../.plans/epics/go-rewrite/epic.md#the-work-after-the-move) · [Website checklist, part 7](../website-checklist.md)

## Words used in this design

- **Gemini** is Google's Gemini command-line interface (CLI), the program `gemini`.
- **Cursor** is Cursor's command-line agent, the program `agent`, also installed as `cursor-agent`.
- **A harness profile** is the one row of the client that says everything about one harness: how it is launched, which variables it gets, which files its harness folder holds, how a permission level maps to its mode, and how its usage and its questions are read.
- **A harness folder** is the folder of part 6 that a harness uses as its home for settings, sign-in and history. Each agent has one of its own.
- **A Gemini sign-in document** is the file `oauth_creds.json` that Gemini writes after a sign-in with a Google account.
- **A pinned part** is one archive that the client downloads, checks by its Secure Hash Algorithm 256-bit (SHA-256) digest and keeps in its cache, as it does for Claude Code and Codex today.

## Decisions

| Date | Decision |
|---|---|
| 2026-11-06 | The owner allows no fast mode of a model. Issue 516 records this for Grok through Cursor. |
| 2026-11-17 | The owner allows no attribution line in a commit or a pull request. |
| 2026-11-25 | The four harnesses are Claude Code, Codex, Gemini and Cursor (foundation design). |
| 2026-11-28 | Nothing has shipped. A contract changes in place, and no design keeps compatibility with an earlier server or client. |
| 2026-11-29 | Only the server asks for a sign-in of a harness, and clients receive it. Claude Code comes first, then Codex and the other harnesses. |
| 2026-12-01 | The owner ordered the parts of stage 2. Cursor and Gemini are part 7, after the sign-ins of part 6. |
| 2026-12-01 | A designer's additions are not approved by being in a design. The additions of this design are listed apart, and no work item builds them. |
| 2026-11-30 | Builders change visible texts as their item needs, and list every change afterwards for the owner to read. |
| 2026-12-02 | What the website mock in `src/frontend/` shows is decided. The mock signs in Gemini with `gemini` and Cursor with `agent login` in the sign-in terminal of Add account, so this design follows it. |
| 2026-12-02 | The owner decided that every harness accepts every sign-in method that its vendor offers. Gemini therefore also signs in with a key and through Vertex AI (rules 21c and 21d), under rules 75 to 84 of part 6. |
| 2026-12-02 | The owner decided that the usage statistics that Gemini and Cursor send to their vendors are turned off (rules 13 and 17). The owner also decided that every setting of a harness is visible and is set globally and for each repository; part 10 builds those levels for all four harnesses. |
| 2026-12-02 | The owner decided that a message during a turn does not cancel the turn by itself, for Cursor or any harness. An explicit "Send now" beside the ordinary send cancels the running turn and sends the message at once, for every harness (rules 52 to 56). |
| 2026-12-02 | Cursor's notices of to-do lists, subtasks and images, and Grok Build, stay additions for later. |

## What happens today

These facts were read in the code at `ebb1476f`.

- **The scan finds all four harnesses.** `Definitions` in `src/client/internal/harness/registry.go` looks for `gemini`, and for Cursor as `cursor-agent` or `agent`. The event `HarnessesFound` carries their versions, and the Machines page shows them.
- **Nothing can run them.** The client's runner knows only `claude` and `codex` (`knownHarness` in `src/client/internal/runner/harness_profile.go`). The link refuses a description of another harness (`describedHarness` in `src/client/internal/link/replay.go`). The server refuses it too: `agentHarness` in `src/server/internal/link/agent_actions.go`, `leadHarnesses` in `src/server/internal/agents/models.go`, the checks in `src/server/internal/projects/{create_project,setup}.go`, `usageHarnesses` in `src/server/internal/usage/accounts.go`, and `LEAD_HARNESSES` in `src/frontend/src/harnesses.tsx`.
- **The client treats every harness that is not Codex as Claude Code.** About twenty branches ask only "is it Codex": the guard's environment and launch check (`guard.go`), the session's parameters (`acp.go`), the permission modes (`harness_profile.go`), the questions (`elicitation.go`), the tool approvals (`tools.go`), the usage readers and turn rows (`usage.go`), the resolver (`runner.go`), the scripted launch (`sprint5_fixture_launch.go`) and the filter's required mode (`link/filter.go`). A third harness added beside them would get Claude Code's variables and Claude Code's session options.
- **The client reads choices only from `configOptions`.** It changes a mode or a model only with `session/set_config_option` (`acp.go`, `level.go`). It does not read the older shape of the Agent Client Protocol (ACP), in which `session/new` answers with `modes` and `models` and the client calls `session/set_mode`.
- **A pinned part holds one member.** `adapterPart` in `adapter_pins_codex.go` stores exactly one file of an archive. The Claude Code pin stores two.
- **The selection registry knows two vendors.** `defaultVendors` in `src/server/internal/teams/selection/registry.go` names `anthropic` and `openai`. A choice may already name the vendor of its own model, and every choice must name an effort.
- **The old engine ran both harnesses.** It launched `gemini --acp` and `agent acp` from the search path (`packages/engine/src/runner/harnesses.ts`). It found that Cursor keeps its ACP sessions under `CURSOR_CONFIG_DIR/acp-sessions`, and on Linux its sign-in in `XDG_CONFIG_HOME/cursor/auth.json` (`packages/engine/src/runner/cursorMcp.ts`, Cursor build 2026.10.14-941492e). It never isolated a Cursor sign-in (issues 865 and 938).

## What the vendors publish

These facts come from the vendors' public sources on 2026-12-02. No program was run.

### Gemini

- **Gemini speaks ACP itself.** `gemini --acp` starts it; `--experimental-acp` is an older name. It implements `initialize`, `authenticate`, `session/new`, `session/load`, `session/prompt`, `session/cancel`, `session/set_mode` and a change of model, and not `session/set_config_option`. [Flag, lines 373–381](https://github.com/google-gemini/gemini-cli/blob/v0.72.0/packages/cli/src/config/config.ts#L373-L381) · [Methods, lines 40–235](https://github.com/google-gemini/gemini-cli/blob/v0.72.0/packages/cli/src/acp/acpRpcDispatcher.ts#L40-L235)
- **Its modes are `default`, `autoEdit` and `yolo`, and `plan` when plan mode is turned on.** `session/new` answers with `modes`, and with `models` that hold `availableModels` and `currentModelId`. Gemini has no effort levels. [Modes, lines 268–296](https://github.com/google-gemini/gemini-cli/blob/v0.72.0/packages/cli/src/acp/acpUtils.ts#L268-L296) · [Models, lines 162–172](https://github.com/google-gemini/gemini-cli/blob/v0.72.0/packages/cli/src/acp/acpSessionManager.ts#L162-L172)
- **Gemini takes tool servers in `session/new`.** It accepts a server that runs as a program, with its environment as name and value pairs. It adds them to the tool servers of its settings files and does not replace those. [Lines 384–426](https://github.com/google-gemini/gemini-cli/blob/v0.72.0/packages/cli/src/acp/acpSessionManager.ts#L384-L426)
- **A permission request of a tool server names the server.** `toolCall._meta["gemini-cli"].mcp` holds `server_name` and `tool_name`. [ACP mode, lines 73–79](https://github.com/google-gemini/gemini-cli/blob/v0.72.0/docs/cli/acp-mode.md#L73-L79)
- **`GEMINI_CLI_HOME` moves Gemini's home.** Gemini then keeps its settings, sign-in, extensions, skills, global context file and conversations in `$GEMINI_CLI_HOME/.gemini`. Conversations live under `tmp/<project>/chats` there. [Paths, lines 22–28](https://github.com/google-gemini/gemini-cli/blob/v0.72.0/packages/core/src/utils/paths.ts#L22-L28) · [Storage, lines 54–200](https://github.com/google-gemini/gemini-cli/blob/v0.72.0/packages/core/src/config/storage.ts#L54-L200)
- **The global context file is named by a setting.** Gemini reads `<home>/.gemini/<context.fileName>`, `GEMINI.md` by default, and the same name in the working folder's parents and children. [Memory discovery, line 317](https://github.com/google-gemini/gemini-cli/blob/v0.72.0/packages/core/src/utils/memoryDiscovery.ts#L317)
- **A Google sign-in is a refreshing document.** Gemini keeps it in `.gemini/oauth_creds.json`, refreshes the access token, and writes the new tokens back into the file. [Location, lines 255–257](https://github.com/google-gemini/gemini-cli/blob/v0.72.0/packages/core/src/config/storage.ts#L255-L257) · [Write-back, lines 143–147 and 828–860](https://github.com/google-gemini/gemini-cli/blob/v0.72.0/packages/core/src/code_assist/oauth2.ts#L143-L147)
- **Gemini has no device-code sign-in.** With `NO_BROWSER=true` it prints an address and reads an authorization code from the terminal. [Lines 260–280](https://github.com/google-gemini/gemini-cli/blob/v0.72.0/packages/core/src/code_assist/oauth2.ts#L260-L280)
- **Gemini also signs in with an application programming interface (API) key**, through `GEMINI_API_KEY`, or through Vertex AI. [Authentication](https://github.com/google-gemini/gemini-cli/blob/v0.72.0/docs/get-started/authentication.mdx)
- **A prompt's answer carries token counts.** The result of `session/prompt` holds `usage` and `_meta.quota` with a list per model. Gemini reads the remaining quota only for its own terminal screen `/stats`, not over ACP. [Lines 399–427](https://github.com/google-gemini/gemini-cli/blob/v0.72.0/packages/cli/src/acp/acpSession.ts#L399-L427) · [Quota and pricing, lines 17–39 and 188–196](https://github.com/google-gemini/gemini-cli/blob/v0.72.0/docs/resources/quota-and-pricing.md)
- **Gemini is published as a Node package and a bundle.** The release v0.72.0 publishes `gemini-cli-bundle.zip`, with a SHA-256 digest in the release record. Linux has no program of its own; it runs the bundle with Node 20 or newer. [Release v0.72.0](https://github.com/google-gemini/gemini-cli/releases/tag/v0.72.0)

### Cursor

- **Cursor's web pages now announce "Cursor is now Grok Build".** Every page of Cursor's command-line documentation redirects to `docs.grok.com`, and `cursor.com/cli` installs the program `grok`. The installer at `cursor.com/install` still installs `agent` build `2026.12.02-5c6ebdc`, and it holds a step that switches the host to Grok. Choice 1 is about this.
- **Cursor speaks ACP itself.** `agent acp` starts it. Root options go before the word `acp`, such as `agent --api-key <key> acp`. [Cursor ACP page, copy of 2026-11-12](https://web.archive.org/web/20261112201905/https://cursor.com/docs/cli/acp.md)
- **Its modes are `agent`, `plan` and `ask`.** Plan and ask do not change files.
- **It asks for permission with the options `allow-once`, `allow-always` and `reject-once`.**
- **It adds methods of its own.** `cursor/ask_question` and `cursor/create_plan` wait for the client's answer. `cursor/update_todos`, `cursor/task` and `cursor/generate_image` are notices.
- **It reads tool servers from a file, not from `session/new`.** The page names the project's or the user's `.cursor/mcp.json`.
- **It signs in with a key in its environment.** `CURSOR_API_KEY` or `--api-key` sign it in without a browser. `agent login` opens a browser. [Cursor authentication, copy of 2026-11-04](https://web.archive.org/web/20261104/https://cursor.com/docs/cli/reference/authentication)
- **`CURSOR_CONFIG_DIR` moves its settings file `cli-config.json`.** On Linux, `XDG_CONFIG_HOME` moves it as well. The file holds `approvalMode` (`allowlist`, `auto-review` or `unrestricted`), `permissions.allow` and `permissions.deny`, and `attribution.attributeCommitsToAgent` and `attribution.attributePRsToAgent`, which add a "Made with Cursor" line by default. [Cursor configuration, copy of 2026-10-27](https://web.archive.org/web/20261027/https://cursor.com/docs/cli/reference/configuration.md)
- **A build is one archive for each platform.** The installer downloads `downloads.cursor.com/lab/<build>/<linux|darwin>/<x64|arm64>/agent-cli-package.tar.gz`. A file `.sha256` lies beside each archive, which the installer does not check.
- **Cursor reports no token counts and no limits** in its documented output.

## What the owner observes when this part is done

- **Gemini, sprint A.** The owner adds a Gemini sign-in on the Harnesses page with "Sign in here": the sign-in terminal of part 6 runs `gemini`, shows Google's address, and takes the code that the owner pastes into it, as the mock's sign-in command `gemini` shows. A pasted Gemini sign-in document is the other way. A Gemini key and a Vertex AI sign-in are the further kinds of part 6, sprint C. Within a minute, the sign-in shows "Works" on every online machine. New project offers Gemini for the lead, with its models. A Gemini lead answers in its thread, asks for permission on the website, uses LGTM Studio's tools, and resumes its own conversation after "Resume".
- **A Gemini worker.** A lead starts a worker on Gemini. A Gemini reviewer counts as Google's vendor for the rule of reviews by another vendor.
- **Gemini on Usage.** Usage shows the Gemini sign-in with its tokens of today, this week and 30 days. Its windows show as unknown. When Gemini refuses a turn because its daily quota is spent, the thread shows the usage outcome, the sign-in shows as refused for usage, and new workers go to a fallback.
- **Gemini keeps to its role.** An agent's own instructions reach it, and the owner's `.gemini` folder, its `GEMINI.md`, extensions and tool servers do not. The owner's own Gemini history does not list the agents' conversations.
- **Cursor, sprint B.** The owner adds a Cursor sign-in on a machine with "Sign in here", where the sign-in terminal runs `agent login`, as the mock's sign-in command shows, or with a name and a Cursor key. A Cursor lead and Cursor workers run as Gemini's do. A question that Cursor asks shows in the thread as a question with its options, and the owner's answer reaches Cursor. A model with a fast setting is never offered. A commit of a Cursor agent carries no "Made with Cursor" line.
- **Four harnesses everywhere.** The Harnesses page, New project, a machine's details and the search list Claude Code, Codex, Gemini and Cursor in that order.
- **No usage statistics leave.** The harness folder of a Gemini or Cursor agent turns off the usage statistics that the harness sends to its vendor.
- **"Send now" stops a turn.** While any agent works, the composer offers "Send now" beside the ordinary send. The ordinary send waits as before. "Send now" cancels the running turn, and the message begins the next turn at once.

## The rules

### Each harness has one profile in the client

1. The client holds one harness profile for each of `claude`, `codex`, `gemini` and `cursor`. Every place that today asks whether a harness is Codex reads the profile instead.
2. A harness without a profile is refused at every entry: a description, a start, a resume and a launch check. No harness falls back to Claude Code's profile. The empty name stays Claude Code's, as today.
3. A profile names: the pinned parts and the launch; the fixed variables; the files of its harness folder; the shape of its choices; the mode of each permission level; how the start's tools and role instructions reach it; how questions and permission requests are read; how its turn usage and its limits are read; and whether it offers steering.
4. The client reads both shapes of choices. It reads `configOptions` when the answer holds it. Otherwise it reads `modes` as the choice `mode` and `models` as the choice `model`, and it changes them with `session/set_mode` and the pinned release's method for a change of model. A harness that reports no efforts has an empty list of efforts.
5. A signed-in description of Gemini must offer the mode of "Automatic review" for Gemini (rule 27). A signed-in description of Cursor must offer `agent`.

### Pinned parts

6. The client runs only pinned parts, never a Gemini or a Cursor from the search path. A description installs a missing part, and a start only resolves an installed one, as for Codex.
7. A pinned part may hold several members. The pin lists every member that the launch needs, each with its size and digest. A member that is not listed is not stored.
8. Gemini runs as the pinned Node of Codex's parts with the bundle of Gemini v0.72.0. Gemini is offered on Linux with the GNU C Library on amd64 and arm64, and on macOS on arm64, as Codex is.
9. Cursor runs as the pinned build `2026.12.02-5c6ebdc` of `agent-cli-package.tar.gz` for Linux amd64 and arm64 and macOS arm64. The builder records each archive's digest from its `.sha256` file and checks it against a download.
10. The preflight of work item s2-harness-preflight records the members of both archives, the program to start, and the frames of rules 4, 15, 19, 35 and 42. A pin update repeats the preflight.
11. Gemini finds ripgrep as the pinned ripgrep of Codex's parts, first on its search path, so that it downloads no program of its own. The preflight records whether Gemini looks for ripgrep.

### Each agent has a harness folder of its own

12. Gemini and Cursor agents get the harness folder of part 6, rules 22 and 23, from their first start. Descriptions use a new folder each time, as in part 6, rule 27.
13. A Gemini agent runs with `GEMINI_CLI_HOME` set to its folder. The client writes `.gemini/settings.json` there with exactly these settings, named as the pinned release names them: the sign-in type for a Google account, the context file name `lgtm-role.md`, plan mode turned on, extensions turned off, automatic updates turned off, usage statistics turned off, and the allowed tool servers limited to `lgtm`. The owner decided on 2026-12-02 that the usage statistics are turned off.
14. The client writes the agent's role instructions into `.gemini/lgtm-role.md` of the folder before each start. No instruction goes into the first prompt. A repository's `GEMINI.md` is not read, as Claude Code reads no `CLAUDE.md`.
15. Gemini is started with `--acp`, and with `-e none` when the preflight shows that the setting of rule 13 does not turn extensions off.
16. A Cursor agent runs with `CURSOR_CONFIG_DIR` set to its folder. On Linux it also runs with `XDG_CONFIG_HOME` set to the subfolder `xdg` of its folder, so that Cursor reads no sign-in file of the owner (issue 1210).
17. The client writes `cli-config.json` in the Cursor folder before each start, with `version`, `editor`, `permissions` and `approvalMode` for the agent's level (rule 28), and with `attribution.attributeCommitsToAgent` and `attribution.attributePRsToAgent` set to false (decision of 2026-11-17). It also turns off the usage statistics that Cursor sends to its vendor, by the owner's decision of 2026-12-02, with the setting that the preflight records for the pinned build. When the pinned build has no such setting, the preflight says so, and the result of s2-harness-client-cursor names it for the owner. Cursor may rewrite fields of its own, and the client writes the file again before the next start.
18. The client never writes a file that switches Cursor's host to Grok. A pinned build that switches its host or replaces itself fails the preflight.
19. The guard takes `GEMINI_CLI_HOME`, `CURSOR_CONFIG_DIR`, `XDG_CONFIG_HOME`, `CURSOR_API_KEY` and `NO_BROWSER` only from the client's launch. The setting `agent_environment` refuses the prefixes `GEMINI_`, `GOOGLE_`, `CURSOR_` and `XAI_`, and the name `XDG_CONFIG_HOME`.

### Sign-ins follow part 6

20. Gemini and Cursor use the sign-in records of part 6. Rules 1 to 21 and 36 to 49 of part 6 apply to them unchanged, except where this section says otherwise.
21. The secret of a Gemini sign-in is one Gemini sign-in document. It is a JavaScript Object Notation (JSON) object of one to 32,768 bytes that holds a nonempty `refresh_token`. The website never shows it.
21a. "Sign in here" for Gemini runs `gemini` in the sign-in terminal of part 6, rule 63, with `NO_BROWSER=true` and `GEMINI_CLI_HOME` set to a new empty folder of the attempt. Gemini prints Google's address and reads the authorization code from the terminal, which the owner types or pastes there. When `oauth_creds.json` appears in that folder, the client reads it, stops the program, removes the folder, and sends the document with `PutSignIn`. The preflight records the prompts of the pinned release that come before the address, and the client answers them as the fixture says.
21b. The owner may instead paste a Gemini sign-in document, made by `gemini` on any computer with a browser.
21c. A Gemini sign-in may be a key of Google's Gemini programming interface, a sign-in of the kind "Key" of part 6, rule 75. The client passes it as `GEMINI_API_KEY`, and the agent's `settings.json` names the sign-in type for a key instead of a Google account. It bills at the vendor's prices for the programming interface, or uses its small free tier.
21d. A Gemini sign-in may be Vertex AI, a sign-in of the kind "Cloud platform" with the platform `vertex`. Its variables and credentials file are the ones that Gemini's authentication page names, as the preflight records them, and the agent's `settings.json` names the sign-in type for Vertex AI.
21e. The preflight records every sign-in method that the pinned Gemini and Cursor document, by part 6, rule 76. Cursor's key and its `agent login` are the methods known today.
22. One Gemini sign-in document serves every machine. OpenBao keeps it under `sign-ins/<sign-in id>`. A Gemini sign-in can be used on every machine, as a Claude Code sign-in can. The real check of this part confirms that two machines can refresh one document side by side; choice 3 is the fallback if they cannot.
23. The client keeps a Gemini document as `oauth_creds.json` in the folder `sign-ins/gemini/<sign-in id>/` of its state folder, with the modes of part 6, rule 18. Each Gemini agent's `.gemini/oauth_creds.json` is a link to that file. The preflight checks that Gemini writes a renewal through the link; otherwise the client copies the file before a start and copies it back after each change.
24. When Gemini rewrites the document, the client sends it with `PutSignIn` under part 6, rules 19 and 20. A newer revision on the server replaces the machine's file.
25. The secret of a Cursor sign-in is one Cursor key of one to 4,096 bytes of printable ASCII without spaces, or one Cursor session of a machine. The client keeps a key in memory and passes it as `CURSOR_API_KEY`. It never writes it into a file, a journal, a launch record or a log.
25a. "Sign in here" for Cursor runs `agent login` in the sign-in terminal with `NO_BROWSER=1` and `CURSOR_CONFIG_DIR` set to a new empty folder of the attempt. The terminal shows the address, and the owner signs in in a browser. The file that the program writes there is sent with `PutSignIn` as that machine's session, as a Codex session of part 6 is kept for one machine. The preflight records the file's name and whether a renewal rewrites it. Each Cursor agent's harness folder links to the machine's copy, as for Gemini (rule 23).
26. The output filter masks every Cursor key and the `access_token` and `refresh_token` of every Gemini document that the client holds, in every form that `secretForms` makes. It keeps masking the owner's own `.gemini/oauth_creds.json` and, on Linux, the owner's Cursor sign-in file.

### Permission levels map to modes

27. A Gemini agent's mode follows its level:

| Level | Gemini mode |
|---|---|
| Read only | `plan` |
| Ask before every change | `default` |
| Edit without asking | `autoEdit` |
| Automatic review | `autoEdit` |
| Full access | `yolo` |

28. A Cursor agent's mode and the `approvalMode` of its `cli-config.json` follow its level:

| Level | Cursor mode | `approvalMode` | `permissions.allow` |
|---|---|---|---|
| Read only | `ask` | `allowlist` | empty |
| Ask before every change | `agent` | `allowlist` | empty |
| Edit without asking | `agent` | `allowlist` | writes of every file, as the pinned build spells it |
| Automatic review | `agent` | `auto-review` | empty |
| Full access | `agent` | `unrestricted` | empty |

29. A change of a living Cursor agent's level changes its mode at once. When the change also changes `approvalMode`, the client writes the file, and the preflight records whether Cursor reads it again during a session. If it does not, the new `approvalMode` applies from the agent's next resume, and the thread names that.
30. The permission requests of both harnesses go through the permissions of stage 1, part 2. The standing rules answer them as for Claude Code and Codex.

### The start's tools and role instructions

31. A Gemini start with tools gets the tool server `lgtm` in `session/new`, with the secret's value in its environment pairs. The value travels over the standard input of Gemini, never on a command line.
32. The client allows a Gemini permission request of a tool only when its `server_name` is `lgtm` and the start was granted tools.
33. A Cursor start with tools gets the tool server in `mcp.json` of its harness folder, under a name of its own for each agent that nobody can guess, and an allow rule for that name in `cli-config.json`. The old engine found that Cursor folds the case of a server's name and matches it loosely, so a fixed name could collide with a server of the repository.
34. The secret of the Cursor tool server is a reference to the variable that the guard sets, when the pinned build expands a reference in `mcp.json`. Otherwise the file holds the value, with mode 0600, and the client removes the file when the agent's process ends. The preflight decides which.
35. Cursor gets the role instructions as a block before the first prompt of a new conversation. The thread shows only the owner's or the lead's text. A resumed conversation already holds the block. Choice 6 is about this.

### Questions and plans of Cursor

36. `cursor/ask_question` becomes a question in the thread with its options and its multiple flag, through the path of a form elicitation. The answer returns as `answered` with the chosen option identifiers. A question that the owner dismisses returns `skipped`. A stopped turn returns `cancelled`.
37. `cursor/create_plan` becomes a question with the plan as its text and the two options "Accept plan" and "Reject plan".
38. The notices `cursor/update_todos`, `cursor/task` and `cursor/generate_image` are dropped. Showing them is an addition for later, by the owner's answer of 2026-12-02.

### Models and the selection registry

39. A Cursor model whose identifier sets `fast=true` is never offered. The description drops it, and a start or a change of model that names it is refused (decision of 2026-11-06).
40. Cursor's efforts are part of its model identifiers. A Cursor description has no efforts.
41. The selection registry gains `gemini`, with the vendor `google`, and `cursor`, with the vendor `cursor`. A choice of Cursor names the vendor of its model.
42. A choice of the registry may have an empty effort for a harness whose description reports no efforts. The first registry choices of both harnesses are their default models, as the preflight records them. Choice 5 is about this.
43. The order of the registry's harnesses is Claude Code, Codex, Gemini, Cursor. The pick of a reviewer by another vendor therefore does not change for work that is done today.

### Usage

44. A Gemini turn's tokens come from `_meta.quota` of the prompt's answer, read as for Claude Code. Gemini reports no cache writes. Cursor reports no tokens, and its turns have no usage rows.
45. Neither harness reports limit windows. A description reports no `account_usage`, and Usage shows the windows as unknown.
46. A turn that the harness ends because its quota is spent, as the preflight records that error for each harness, reports one reading with `LIMIT_SIGNAL_REJECTED`, no window and no reset. The server marks the sign-in denied, as the usage design does for an exhaustion without a window.
47. A harness without limit readings cannot clear a denial with a reading. Its denial clears when a later turn of the same sign-in ends without that error, or 60 minutes after the denial. Choice 4 is about the time.

### Steering

48. Neither harness offers steering over ACP. The client holds a message for a running turn until the turn ends, as the contract already says for such a harness. A message during a Cursor turn therefore never cancels the turn by itself, by the owner's decision of 2026-12-02. Choice 7 is about Cursor.

### The server and the website accept four harnesses

49. The server accepts `gemini` and `cursor` wherever it accepts `claude` and `codex`: a description, a lead, a worker, a fallback, a project, a sign-in and a usage account.
50. The default mode of "Automatic review" is `autoEdit` on Gemini and `agent` on Cursor, on the server and in the client's filter.
51. The website lists the four harnesses in the order of rule 43.

### Send now, for every harness

The owner decided on 2026-12-02 that the owner can override a running turn, for example to stop a harmful command at once.

52. The composer of every agent offers "Send now" beside the ordinary send while the agent works. The ordinary send keeps its behaviour: it steers where the harness can, and otherwise waits for the turn's end.
53. "Send now" is `SendMessage` with `send_now` set. On an idle agent it is an ordinary send.
54. On a working agent, the server stores the message and, in the same write, the owner's cancellation of the running turn, as `CancelReply` does. It sends `CancelTurn` for that turn. The message is never steered into the cancelled turn.
55. When the cancelled turn has ended, the server sends the message as a `Prompt` that begins a new turn, before any other waiting message. Permission requests and questions of the cancelled turn close as they do for `CancelReply`.
56. When the cancellation fails or the harness ignores it, the rules of `CancelReply` apply as they are, and the message waits as an ordinary message does. This holds for Claude Code, Codex, Gemini and Cursor, because it uses only `CancelTurn` and `Prompt`.

The server sends ordinary follow-ups as `Steer` with `steer_only` set. The runner can deliver one into its named turn while that turn still accepts steering. If the runner needs a new turn, it completes the steering command and leaves the message waiting on the server.

After applying `TurnEnded`, the server selects the oldest "Send now" message, followed by ordinary messages in item order, one `Prompt` per turn. Each selected prompt carries the thread revision at selection as `dispatch_order`. The runner uses that revision to admit prompts in dispatch order even when the next prompt names an older thread item. The runner reports delivery before any output of the selected prompt. Output and cancellation address the turn by its item number.

## Contract changes

Link revision 4 and the public interface are amended in place.
The messages of part 6 in the new files `lgtm/link/v1/signins.proto` and `lgtm/v1/signins.proto` are changed in place, because neither is built.

### Link revision 4

| File and message | Exact change |
|---|---|
| `lgtm/link/v1/signins.proto`, `GetSignInResponse` | The oneof `material` holds `string claude_token = 2`, `bytes codex_session = 3`, `string api_key = 4` and `bytes gemini_document = 5`, and the `PlatformSecret platform` of part 6, sprint C. An `api_key` is a key of any harness: a Cursor key, a Gemini key, or a key of part 6, rule 77. A Gemini platform is `vertex`. |
| `lgtm/link/v1/signins.proto`, `PutSignInRequest` | `bytes codex_session = 4` becomes `oneof document { bytes codex_session = 4; bytes gemini_document = 5; }`. A Gemini document is sent without `attempt_id`. On 2026-12-02 the contract followed part 6, sprint C, which replaces `codex_session` by `session_document` for every harness: the oneof is `oneof document { bytes session_document = 4; string claude_token = 5; }`, and a Gemini document travels as `session_document`. |
| `lgtm/link/v1/agents.proto`, `StartAgent.harness` and `DescribeHarness.harness` | The comments name `claude`, `codex`, `gemini` and `cursor`. A start or description of another harness is refused. |
| `lgtm/link/v1/agents.proto`, `HarnessDescription` | The comment says that the efforts may be empty for a harness that has none, and that a Cursor description never lists a model whose identifier sets `fast=true`. |
| `lgtm/link/v1/tools.proto`, `StartWorkerRequest.harness` and `fallback_harnesses` | The comments name the four supported slugs. |

Bounds: a Cursor key is one to 4,096 bytes of printable ASCII without spaces. A Gemini document is one to 32,768 bytes of JSON with a nonempty string `refresh_token`. The server refuses a `PutSignIn` with a Gemini document for a sign-in of another harness.

A `GetSignInResponse` and a `PutSignInRequest` stay the only link messages that hold a secret, under part 6's rule.

### Public interface

| File and message | Exact change |
|---|---|
| `lgtm/v1/signins.proto`, `AddSignInRequest` | `optional string claude_token = 3` becomes `oneof secret { string claude_token = 3; string api_key = 4; string gemini_document = 5; }`. A subscription of Claude Code requires `claude_token`, a Cursor key `api_key`, and a Gemini subscription `gemini_document`. A sign-in of the kind "Key" of part 6, sprint C, requires `api_key` for every harness, and a cloud platform requires `platform`. A Codex subscription refuses every secret. |
| `lgtm/v1/signins.proto`, `ReplaceClaudeToken` | It is renamed `ReplaceSignInSecret`. `ReplaceSignInSecretRequest` has `string sign_in_id = 1` and `oneof secret { string claude_token = 2; string api_key = 3; string gemini_document = 4; }`. `ReplaceSignInSecretResponse` has `SignIn sign_in = 1`. A secret of another harness than the sign-in's gets `invalid_argument`. |
| `lgtm/v1/agents.proto`, `HarnessChoice.harness` and `Agent.harness` | The comments name the four slugs. |
| `lgtm/v1/projects.proto`, `CreateProjectRequest.harness` | The comment names the four slugs. |
| `lgtm/v1/agents.proto`, `SendMessageRequest` | Add `bool send_now` [5, after `attachment_ids = 4` of part 8]. Its comment holds rules 53 to 56. |

No other message changes. A Gemini or Cursor usage account uses the messages of the usage design and part 6 as they are.

## Work items

The items are built in two sprints. Sprint A makes the client's profiles, accepts the four harnesses on the server and the website, and runs Gemini. Sprint B runs Cursor.
Shared files are limited to the named additions. All other files belong only to the row that names them. Every item waits for part 6's items that touch the same files.

### Sprint A: profiles and Gemini

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-harness-preflight | Stack | The once-only run of the pinned Gemini and Cursor releases by the orchestrator, with test accounts, which records the archives' members and the frames of rule 10 as fixtures. No test starts a real harness; the tests read these fixtures. | New `src/client/internal/runner/testdata/harnesses/{gemini,cursor}/*.jsonl` and `src/client/internal/runner/testdata/harnesses/README.md`. | Nothing. |
| s2-harness-contract | Contract | The changes of the contract above, and the generated code. | `src/contracts/proto/lgtm/link/v1/{signins,agents,tools}.proto`, `src/contracts/proto/lgtm/v1/{signins,agents,projects}.proto`, `src/contracts/gen/go/lgtm/link/v1/{signins,agents,tools}.pb.go`, `src/contracts/gen/go/lgtm/v1/{signins,agents,projects}.pb.go`, `src/contracts/gen/go/lgtm/v1/lgtmv1connect/signins.connect.go`, `src/contracts/gen/lgtm/link/v1/{signins,agents,tools}_pb.{js,d.ts}`, `src/contracts/gen/lgtm/v1/{signins,agents,projects}_pb.{js,d.ts}`, `src/contracts/testdata/golden/*.txt` (the changed messages only). | s2-signin-contract of part 6, and the orchestrator's numbering. |
| s2-harness-client-profiles | Client | The harness profile of rules 1 to 5, with Claude Code's and Codex's behaviour unchanged; both shapes of choices; parts with several members; the refused names of rule 19. | New `src/client/internal/runner/{profiles,profiles_test,acp_choices,acp_choices_test}.go`. Profile lookups only in `src/client/internal/runner/{harness_profile,guard,acp,acp_resume,level,elicitation,tools,usage,runner,describe,keeper,keeper_client,sprint5_fixture_launch,adapter,adapter_codex,adapter_pins_codex}.go`, `src/client/internal/link/{replay,filter}.go` and `src/client/internal/config/config.go`. | s2-harness-contract. |
| s2-harness-client-gemini | Client | Gemini's profile: its pinned part, launch, harness folder files with the usage statistics turned off, the sign-in in the terminal of rule 21a, sign-in document and its write-back, the key and Vertex AI of rules 21c and 21d, tool server, modes, turn usage, quota refusal and filter. | New `src/client/internal/runner/{adapter_pins_gemini,adapter_gemini,profile_gemini,profile_gemini_test,signin_gemini,signin_gemini_test}.go`. Gemini entries only in `src/client/internal/runner/{profiles,harness_home,usage,keeper_filter}.go`, `src/client/internal/link/{calls,runner_commands,filter}.go` and `src/client/internal/app/{client,outgoing}.go`. | s2-harness-client-profiles, s2-harness-preflight, and part 6's s2-signin-client-codex and s2-signin-methods-client. |
| s2-harness-server | Server | The four harnesses on the server (rule 49), their default modes, the registry's vendors and entries with empty efforts, the secrets of both new sign-ins, the Gemini write-back, and the end of a denial without readings. | Harness lists only in `src/server/internal/link/agent_actions.go`, `src/server/internal/agents/models.go`, `src/server/internal/projects/{create_project,setup}.go` and `src/server/internal/usage/accounts.go`. Vendors and entries only in `src/server/internal/teams/selection/{registry.go,registry.json,registry_test.go}`. Secrets only in `src/server/internal/signins/{signins,records,service,handover}.go` and new `src/server/internal/signins/secrets_test.go`. The end of a denial only in new `src/server/internal/usage/{denial,denial_test}.go` and `src/server/internal/usage/watch.go`. | s2-harness-contract, s2-harness-preflight, and part 6's server items. |
| s2-harness-web | Website | The four harnesses in the website's lists, the secret field of each harness in the sign-in dialog and in "Replace", and the names of the harnesses. | Harness lists only in `src/frontend/src/{harnesses.tsx,project-lead.tsx,data.ts}`. Secret fields only in `src/frontend/src/{signins.tsx,server/signins.ts,texts/en.json}`. New `src/frontend/e2e/harnesses-four.spec.ts`. | s2-harness-contract and part 6's s2-signin-web. The browser checks wait for s2-harness-server. |
| s2-harness-send-now | Server and website | "Send now" of rules 52 to 56: the stored cancellation and message in one write, `CancelTurn`, the prompt after the turn's end, and the control beside the ordinary send in every composer. | New `src/server/internal/agents/{send_now,send_now_test}.go`. Send now only in `src/server/internal/agents/{actions,steer}.go`, `src/frontend/src/ui.tsx` (`Composer` only), `src/frontend/src/server/agent-actions.ts` and `src/frontend/src/texts/en.json`. New `src/frontend/e2e/send-now.spec.ts`. | s2-harness-contract, and part 8's s2-extras-W2 for `ui.tsx`. |
| s2-harness-paired-a | Stack | Checks H1 to H5 and H9 with the real server and client, a stand-in that plays Gemini's frames from the fixtures, and a browser. | New `src/linktest/{harnesses_gemini_test,harnesses_fixture_test,send_now_test}.go` and `src/linktest/testdata/stand-in/gemini.go`. Dispatch only in `src/linktest/testdata/stand-in/main.go`. | Every item of sprint A. |

### Sprint B: Cursor

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-harness-client-cursor | Client | Cursor's profile: its pinned part, launch, harness folder files, key, the sign-in in the terminal of rule 25a with its session per machine, tool server, levels, questions and plans, the role block, and the filter of fast models. | New `src/client/internal/runner/{adapter_pins_cursor,adapter_cursor,profile_cursor,profile_cursor_test,cursor_methods,cursor_methods_test}.go`. Cursor entries only in `src/client/internal/runner/{profiles,harness_home,elicitation,level,keeper_filter}.go`, `src/client/internal/link/{runner_commands,filter}.go` and `src/client/internal/app/client.go`. | Sprint A. |
| s2-harness-paired-b | Stack | Checks H6 to H8 with the real server and client, a stand-in that plays Cursor's frames from the fixtures, and a browser. | New `src/linktest/harnesses_cursor_test.go` and `src/linktest/testdata/stand-in/cursor.go`. Dispatch only in `src/linktest/testdata/stand-in/main.go`. | Every item of sprint B. |

### Words on the screen

The builder of s2-harness-web keeps the mock's words, writes new sentences as labels and outcomes only, and lists them in its result for the owner to read afterwards, by the rule of 2026-11-30. The expected words are labels and outcomes only: "Gemini CLI", "Cursor", "Sign-in document", "Cursor key", "Replace sign-in document", "Replace key", "Accept plan", "Reject plan", "Refused for usage", "Gemini key", "Vertex AI", "Send now".

## How part 7 is proven done

Use the real server and client against a test PostgreSQL database and a test OpenBao, with stand-ins that play the recorded frames and a browser where named.
Each check plants the owner's own files in the test home folder: a `.gemini` folder with `settings.json`, `GEMINI.md`, an extension, a tool server and `oauth_creds.json`, and on Linux a Cursor sign-in file under `.config/cursor`.

| Check | Outcome | What is observed |
|---|---|---|
| H1 | A Gemini lead runs with a server-held sign-in | The owner adds a Gemini sign-in in the browser with "Sign in here": a stand-in `gemini` in the sign-in terminal prints an address, takes the code typed into the terminal, and writes `oauth_creds.json`, which reaches the server. Two machines show "Works". New project offers Gemini and its models with no effort. A lead starts, and the stand-in reports a `GEMINI_CLI_HOME` inside the client's state folder, a `settings.json` with exactly the settings of rule 13, the usage statistics among them turned off, the role instructions in `lgtm-role.md`, and one tool server, `lgtm`. The owner's `.gemini` folder is unchanged after a turn. A dump of the database, the client's event buffer and journals, the logs and the thread hold no form of the document's tokens. A second Gemini sign-in with a key starts a lead whose stand-in reports the key in `GEMINI_API_KEY` and the sign-in type for a key in `settings.json`, and a Vertex AI sign-in reports the fixture's variables and its credentials file. |
| H2 | Gemini's levels and permissions | A lead at each of the five levels runs in the mode of rule 27. A change of level changes the mode. A permission request of a shell command waits on the website, and a standing rule answers the next one. A tool call of `lgtm` is allowed, and one of another server is refused. |
| H3 | Gemini resumes and renews | "Resume" continues the lead's conversation. The stand-in rewrites `oauth_creds.json` through the link as a renewal does. The server's revision rises by one, and the second machine's next start reads the renewed document. |
| H4 | Gemini workers and usage | A lead starts a worker on Gemini without a model, and the worker gets the registry's first choice. A review of a Gemini builder's work goes to a harness of another vendor. Usage shows the sign-in's tokens of the turn and unknown windows. The stand-in ends a turn with the recorded quota error. The thread shows the usage outcome, the sign-in is refused for usage, and the next worker goes to the fallback. A later turn without the error clears the denial. |
| H5 | Four harnesses on the website | The Harnesses page, New project, a machine's details and the search list the four harnesses in order. A machine without Gemini shows it as not installed. |
| H6 | A Cursor lead runs with its key | A stand-in `agent login` in the sign-in terminal writes its file, which the server keeps as that machine's session. The owner adds a Cursor sign-in with a key. A lead starts, and the stand-in reports the key in `CURSOR_API_KEY`, a `CURSOR_CONFIG_DIR` inside the client's state folder, on Linux an `XDG_CONFIG_HOME` inside it, a `cli-config.json` with the agent's `approvalMode`, both attribution fields false and the usage statistics turned off, and one tool server under an unguessable name. No file of the client's state folder holds the key. The owner's Cursor sign-in file is not read. |
| H7 | Cursor's questions, plans and levels | A `cursor/ask_question` shows in the thread with its options, and the owner's answer reaches the stand-in as `answered` with the chosen identifiers. A `cursor/create_plan` shows with "Accept plan" and "Reject plan". The five levels set the modes and files of rule 28. A message sent during a turn waits and is sent after the turn. |
| H8 | No fast model, and the vendor of a model | The stand-in offers a model with `fast=true`. New project does not list it, and a start that names it is refused. A Cursor reviewer that runs a model of Anthropic counts as Anthropic for the rule of reviews by another vendor. |
| H9 | "Send now" overrides a turn | A Claude Code stand-in and a Gemini stand-in each run a long turn. An ordinary send reaches the Claude Code stand-in as a steered message and waits for the Gemini turn's end. "Send now" on each makes the stand-in receive `session/cancel` for the running turn, then the message as the prompt of a new turn. An open permission request of the cancelled turn closes. On an idle agent, "Send now" is an ordinary send. |

### Checks with real harnesses

These run once on real accounts, by the orchestrator, with the owner's approvals where a vendor asks a person.

- **The preflight of s2-harness-preflight**, on Linux and on the Mac Mini, with the pinned releases.
- **One Gemini document on two machines.** Two machines run Gemini agents with one sign-in document for an hour, and both refresh their tokens. If one machine's refresh ends the other's sign-in, choice 3 applies.
- **Cursor on macOS.** A Cursor lead starts with the server's key on a Mac whose own Cursor is signed in to another account, and the lead uses the server's account.
- **Whether the Cursor key draws on the Cursor plan.** One turn with the key, and the owner reads the Cursor account's usage.

## What this part closes and what it leaves

| Item | After this part |
|---|---|
| Issue 38 | Stays open. A recording of a real Cursor greeting is replaced by the preflight's fixtures, and the owner decides whether that closes it. |
| Issue 104 | Stays open for part 12, the isolation of agents. |
| Issue 516 | Stays open. Rule 39 keeps fast models away, so Grok through Cursor can still not run. |
| Issue 719 | Closed for Gemini by rule 12. |
| Issue 761 | Closed. The client installs the pinned Cursor itself. |
| Issue 794 | Closed. The client installs the pinned Gemini itself, and the preflight tries it for real. |
| Issues 865 and 938 | Closed. Each Cursor sign-in is a key, and each agent has its own folder. |
| Issue 1210 | Closed on Linux by rule 16. On macOS it depends on the real check. |

The website checklist places no line in this part.

## Additions for the owner's yes

None of these is in a work item.
On 2026-12-02 the owner made the Gemini key and the usage statistics rules of this design (rules 13, 17 and 21c), and replaced the cancelling reply of Cursor with "Send now" for every harness (rules 52 to 56). The cancelling reply of Cursor is not built.

- Later, by the owner's answer of 2026-12-02: Cursor's notices of to-do lists, subtasks and images shown in the thread. The owner wants to use Cursor first and then judge whether they are worth it.
- Later, by the owner's answer of 2026-12-02: Grok Build as a fifth harness, or as Cursor's replacement (choice 1).

## Choices taken

Each earlier choice is now decided. "Mock" means the website mock decides it, by the owner's decision of 2026-12-02. "Detail" means it is a choice of how to build, taken with its default.

1. **Cursor is the `agent` program, pinned at build `2026.12.02-5c6ebdc`.** Mock: the Cursor harness installs from `cursor.com/install` and signs in with `agent login`. Grok Build stays an addition.
2. **A Gemini sign-in runs `gemini` in the sign-in terminal,** and a pasted document is the other way. Mock: the sign-in command `gemini` with "Sign in here" in Add account.
3. **One Gemini document serves every machine,** with one per machine as the fallback if the real check shows otherwise. Detail.
4. **A denial without readings ends after 60 minutes or a good turn.** Detail.
5. **The registry's choices for Gemini and Cursor are their default models,** after Codex in the order. Detail.
6. **Cursor gets its role as a block before the first prompt,** hidden in the thread. Detail.
7. **A message during a Cursor turn waits** until the turn ends, and "Send now" cancels the turn for every harness. Owner, 2026-12-02 (rules 48 and 52 to 56).
8. **"Automatic review" on Gemini edits without asking.** Detail.
9. **A repository's own tool servers do not reach Gemini or Cursor agents,** as far as Cursor allows. Detail.
