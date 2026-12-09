# Stage 2, part 10. Guardrail files and harness settings

This document is a design.
It is part 10 of the work after the move, in `.plans/epics/go-rewrite/epic.md`, "The work after the move".
It was written on 2026-12-02 against the code at commit `9382fde9`, and it was not reviewed.
It builds on the design of part 6, `docs/specs/2026-12-02-server-holds-every-sign-in-design.md`, which is called "the sign-in design" below.
Every field number below is written as "next free", with today's next free number in brackets, because the orchestrator merges the contract changes of parts that are designed at the same time.
[Order of work](../../.plans/epics/go-rewrite/epic.md#the-work-after-the-move) · [Feature entry](../features.md#guardrail-files-and-harness-settings)

## Words used in this design

- **A guardrail text** is the text that tells an agent the rules of a project, as `CLAUDE.md` and `AGENTS.md` do in a terminal.
- **A harness document** is the settings of one harness in the harness's own format. For Claude Code it is the JavaScript Object Notation (JSON) of `settings.json`. For Codex it is the Tom's Obvious Minimal Language (TOML) of `config.toml`.
- **A skill** is a folder with one `SKILL.md` file in the format that Claude Code and Codex share, front matter with a `name` and a `description` and then Markdown, and the further files beside it, such as scripts and references.
- **A level** is the global level, the level of one repository, or the level of one project. The global level applies to every project on every machine. A repository's level applies to every project on that repository.
- **The agent files of a start** are the files that the client writes into the agent's harness folder before the harness starts. The harness folder is the folder of each agent from the sign-in design.
- **The repository file** is the instruction file that a repository holds itself, `CLAUDE.md` or `AGENTS.md` at the root of the agent's working folder.

## Decisions

| Date | Decision |
|---|---|
| 2026-11-20 | The owner asked that the instruction files of projects stay very short, because every agent loads them at every start. Guardrails from the Usage page must not grow these files. |
| 2026-11-20 | The owner said that a general rule belongs in the built-in role text, and that a repository's own facts belong in its `AGENTS.md`, `CLAUDE.md` or `.lgtm` folder. |
| 2026-11-25 | The owner ruled on issue 1171 that instruction files inside a repository may instruct agents only after the owner approves them once, and again when they change. Rules 34a to 34e follow this. |
| 2026-11-20 | Screens carry labels and outcomes, never instructions. |
| 2026-11-28 | Nothing has shipped. A contract changes in place, and no design keeps compatibility with an earlier server or client. |
| 2026-12-01 | The owner added this part: LGTM Studio manages, from the website, the guardrail files and the settings of each harness, at a global level and per project, for every harness. The feature entry lists the questions that this design settles. |
| 2026-12-01 | The owner kept five lines of `docs/website-checklist.md` for this part. |
| 2026-12-01 | Each agent gets a harness folder of its own, so that the owner's personal settings no longer reach it (issue 1855). The sign-in design builds that folder. |
| 2026-12-01 | A designer's additions are not approved by being in a design. The additions of this design are listed apart, and no work item builds them. |
| 2026-11-30 | Builders change visible texts as their item needs, and list every change afterwards for the owner to read. |
| 2026-12-02 | What the website mock in `src/frontend/` shows is decided. This design follows it: "Install on" shows the install recipe and its output, the run mode of a harness is built, a project lead proposes the models of each kind of work for the owner's approval, and "Add guardrail" on Usage stays with its own target. |
| 2026-12-02 | The owner decided that every setting of every harness is visible, and is set globally and for each repository. This design therefore adds a level for each repository between the global level and a project's, gives Gemini and Cursor documents of their own, and shows LGTM Studio's own keys beside each document (rules 1a, 5a, 5b and 15a). |
| 2026-12-02 | The owner decided that a skill may hold several files (rule 6), and that a tool server's settings may name a secret kept in OpenBao (rules 15b to 15g). |
| 2026-12-02 | The owner decided that importing the owner's own settings of a harness is a step of installing that harness (rules 53c to 53f). |
| 2026-12-02 | The owner accepted, after an explanation, a history of each level with the difference between two revisions (rules 38a to 38d), and one button that restarts the agents whose Setup changed, each at its next idle moment and on its saved conversation (rules 38e to 38i). |
| 2026-12-02 | The owner kept for later a size figure of the guardrail text on Usage, and would rather see on Usage a breakdown of an agent's context and how it was used. |

## Repository instructions decisions, added on 2026-12-08

The owner decided that the first-run approval belongs in the repository agent's conversation after import.
The agent says that the repository has an instructions file and summarises what it says.
It asks the owner to let agents use it, with the choices "Approve", "Refuse" and "Open file".
Opening the file does not approve it.
The bell and Needs attention keep the same request as a fallback, labelled "Let agents use this repository's instructions file?".
The request asks permission to use the file, rather than presenting an edit waiting for review.
The [guided onboarding design](2026-12-07-guided-onboarding-design.md#repository-instructions-after-import-decided-on-2026-12-08) records the conversation.
Issue 2124 records the required implementation.

The owner also decided that one repository file applies equally to every harness.
The selection rule is `AGENTS.md` first, then `CLAUDE.md` if `AGENTS.md` is absent.
This is the recommended precedence recorded in rule 30.
Rule 31 keeps its one-level `@` import replacement and its restriction to regular files inside the working folder.
Every harness receives the same selected text after that replacement and approval.
Issue 2125 records the required implementation.

On the same day the owner added how the repository agent tidies the two files.
Most harnesses read `AGENTS.md`, so it is the one real file.
When the repository has only `CLAUDE.md`, the agent recommends renaming it to `AGENTS.md` and adding `CLAUDE.md` as a symbolic link to it.
When the repository has both files with different text, the agent shows the difference and recommends merging them into `AGENTS.md`, with `CLAUDE.md` becoming the link.
When `CLAUDE.md` already only imports `AGENTS.md` with an `@` line, the agent says the setup already works and offers the link as optional.
The agent proposes this change and makes it only after the owner agrees, on a branch through the repository's normal route to its base branch.
The first-run report itself still changes no file.
Studio reads a `CLAUDE.md` that is a symbolic link only when the link resolves to a regular file inside the working folder, under the same limit as rule 31.
A checkout on a system without symbolic links, such as Windows without Git's `core.symlinks`, keeps the `@AGENTS.md` import line instead.

The approval requirement in rules 34a to 34e stays in force.
The owner approves the exact expanded text for the repository by its content hash.
A summary, an import or opening the file grants no approval.
A changed text needs its own approval.
Agents start without an unapproved file.
These decisions apply equally in all four [deployment modes](../modes.md).
File selection happens in the agent's working folder on the client that runs it.

## What happens today

These facts were read in the code at `9382fde9`.

- **An agent reads no guardrail file at all.** The runner opens a Claude Code session with empty `settingSources` (`acpNewSessionParams` in `src/client/internal/runner/acp.go`), so Claude Code loads no `CLAUDE.md` and no settings file. Codex gets `project_doc_max_bytes = 0` through `CODEX_CONFIG` (`codexSessionConfig` in `src/client/internal/runner/harness_profile.go`), so Codex reads no `AGENTS.md` of the repository.
- **Codex still reads the owner's global instructions and skills.** Codex reads `AGENTS.md` and the skills of its home folder, and no setting turns that off (issue 1855). The sign-in design gives each Codex agent its own home folder and so ends it.
- **The role instructions reach both harnesses as an addition to the system prompt.** The server composes one fixed line that names the agent and the role's file (`Compose` in `src/server/internal/teams/roles/roles.go`). It stores the text in the table `role_instructions` and puts its Secure Hash Algorithm 256-bit (SHA-256) hash into `StartAgent.instructions_sha256`. The runner fetches the text with `GetStartInstructions`, checks the hash, and passes it as `_meta.systemPrompt.append` to Claude Code and as `systemPrompt` in append mode to Codex. The text is at most 32,768 bytes.
- **A role's text can be replaced only on disk.** A file of the same name in the folder that `LGTM_ROLES_FOLDER` names replaces the shipped file (`src/server/internal/config/config.go`). No call lists, reads or saves a role's text (issue 1172).
- **LGTM Studio's own settings of each harness are fixed in the client.** Claude Code gets `disableRemoteControl`, `remoteControlAtStartup`, `disableClaudeAiConnectors` and `autoMemoryEnabled` inline in the session's options, and `strictMcpConfig`. Codex gets `notify`, `project_doc_max_bytes` and the tool server `lgtm` through `CODEX_CONFIG`.
- **The start report proves a clean session.** The client compares the tool servers, plugins and skills that Claude Code reports at the start with a fixed list of built-ins (`acpStartReportProof` in `src/client/internal/runner/acp_decode.go`, `adapterBuiltinsForVersion` in `adapter_pins.go`).
- **The model of each kind of work comes only from the shipped registry.** `selection.Shipped()` reads `src/server/internal/teams/selection/registry.json`, which holds the model and effort of each harness, role and complexity. Nothing overrides it.
- **The scan sends only a harness's name and version.** `Found.Path` stays on the machine (`src/client/internal/harness/scan.go`). The server describes a harness only when the scan found its program on the search path, although every start runs the pinned programs that the client installs itself (`adapter.go`, `adapter_codex.go`).
- **The website has no page for any of this on the Go server.** The Harnesses page of the Go server shows each harness on each machine (`RealHarnesses` in `src/frontend/src/harnesses.tsx`). Project Settings of the Go server shows only the lead's permission level (`RealProjectSettings` in `src/frontend/src/screens/service.tsx`). The sample mode shows "Defaults for new project leads", a run mode, and a default model and effort for each harness.

## What the harnesses support

The builder of each client item confirms each fact below against the pinned releases, Claude Code adapter 0.113.0 and Codex 0.172.0 with its adapter 2.12.1, and records the confirmation in a fixture test.

- **Claude Code reads its user settings and user skills from its configuration folder.** With `settingSources` set to `["user"]`, Claude Code loads `settings.json` and the folder `skills` of the folder that `CLAUDE_CONFIG_DIR` names. The source `project` would also load the repository's `.claude/settings.json`, with its hooks and permissions, so this design never turns it on.
- **Claude Code's inline settings win over every settings file.** The adapter passes `_meta.claudeCode.options.settings` as the settings of the highest tier below a managed policy. LGTM Studio's fixed keys therefore stay inline and win.
- **Claude Code loads only the tool servers of the session while `strictMcpConfig` is true.** A tool server of the owner must therefore be named in `session/new`.
- **Codex reads `config.toml` and the folder `skills` of the folder that `CODEX_HOME` names.** The keys of `CODEX_CONFIG` win over `config.toml` key by key.
- **Codex loads a repository's `.codex/config.toml` only for a trusted project.** The agent's own `config.toml` names no trusted project.
- **Both adapters take a system prompt in append mode.** The role instructions already use it, so the guardrail text can travel with them.

## What the owner observes when this part is done

### Sprint A: agent files

- **Settings has a page "Agent files".** It shows one guardrail text, the list of skills, the Claude Code settings, the Codex configuration, the Gemini settings and the Cursor settings of the global level, each in an editor with "Save", and the secrets by name.
- **Each repository and each project has "Agent files" in its settings.** It shows the same parts for the repository or the project. The guardrail text and each harness document have a switch between adding to the level above and replacing it.
- **Every harness's settings are visible.** The page shows a document for each of Claude Code, Codex, Gemini and Cursor, and beside each one LGTM Studio's own keys of that harness, read-only.
- **Secrets stay in OpenBao.** The owner stores a secret by name on the page, and a tool server's settings name it. The secret's value is never shown again, and it reaches the harness only in memory.
- **A new agent follows the rules of every level.** The owner writes a rule into the global text, and a new worker of Claude Code and a new worker of Codex both follow it. A rule in the project's text reaches only the agents of that project.
- **An agent follows the repository's own file.** A repository with `AGENTS.md` at its root gives that file to every agent that works in it. Its `.claude/settings.json` and its hooks do not reach the agent.
- **Settings reach the harness.** A hook, a permission rule and a tool server in the Claude Code settings reach every new Claude Code agent. A tool server in the Codex configuration reaches every new Codex agent.
- **A setting that belongs to LGTM Studio is refused.** "Save" of a document that sets the model, the permission mode or the tool server `lgtm` is refused, and the editor names the key.
- **Skills reach both harnesses.** A global skill appears in the skills of every new agent. A repository's or a project's skill of the same name replaces it there. A skill holds its scripts and references beside `SKILL.md`, and a script keeps its permission to run.
- **A running agent keeps what it started with.** After a change, the agent's Setup shows "Changed since this start". "Resume" after "Stop agent" starts it with the new files.
- **One button restarts the changed agents.** "Restart changed agents" on the page "Agent files" shows how many running agents have a changed Setup. Each of them starts again at its next idle moment, continues its conversation, and gets the new files. Its thread holds a note of the restart.
- **Each level has a history.** "History" lists the revisions of a level with their times and the parts they changed. The owner compares two revisions line by line, and "Restore" saves an old revision as the newest one.
- **A repository file needs the owner's approval.** A repository's `CLAUDE.md` or `AGENTS.md` reaches an agent only after the owner approved its current content. A new or changed file comes to the owner as a request with its text, "Approve" and "Refuse", and agents start without it until the owner approves.
- **The owner sees what an agent received.** "Setup" in the agent actions of a thread shows the role instructions, the guardrail text, the repository file with its name and size, each harness file and each skill, exactly as the start received them.
- **The owner edits the text of each role.** "Roles" on the page "Agent files" shows each role's text. The owner changes it, and the next start of that role gets it. "Restore shipped text" returns the shipped text (issue 1172).

### Sprint B: models and harness defaults

- **New project preselects the lead's harness, model and effort.** The owner sets them under "Defaults for new project leads" on the Harnesses page.
- **Each harness has a default model and effort.** A start that no request, registry, or sign-in gives a model gets the harness's default.
- **The model of each kind of work can be changed.** The Harnesses page has "Models of each kind of work", a table with a row for each role and complexity and a column for each harness. Each project has the same table under Project Settings → Agents → Models, and a changed cell there applies to that project only. "Reset" returns a cell to the level above.
- **A harness shows where its program is.** Each machine's harness row shows the path of the program.
- **A harness is installed from the page.** A machine that lacks Claude Code or Codex shows "Install on" with the machine's name. The install dialog shows the version, the publisher's page, the licence, the checksum and the install commands, as `screens/harness-catalog.tsx` does, and the install output while it runs, as "install output" of Add account does. After the installation, the harness is described there and runs agents. The last step of the install offers to import the owner's own settings of that harness from that machine into the global level, with the keys it leaves out named.
- **Each harness has a run mode.** "Run mode" on the Harnesses page is ACP or Interactive, as the mock shows. New agents of the harness start in that mode.
- **A project lead proposes models, and the owner approves them.** Project Settings → Agents → Models shows a lead's proposed row as "Proposed by the project lead" with "Approve assignment", and an approved row as "Approved by you", as the mock does.

## The rules

### The levels and where they are stored

1. The server stores the global level, the level of each repository and the level of each project in PostgreSQL. Nothing is written into a repository.
1a. The levels are ordered: the global level, then the repository's level, then the project's level. The level above a repository is the global level. The level above a project is its repository's level as it combines with the global level. This follows the owner's decision of 2026-12-02 that settings are set globally and for each repository.
2. A level holds one guardrail text, one document for each harness, and a list of skills.
3. The guardrail text is one text for every harness. It is valid UTF-8 of at most 12,288 bytes.
4. A Claude Code document is a JSON object of at most 16,384 bytes. It may hold one key beside the keys of `settings.json`: `mcpServers`, an object in the format of Claude Code's `.mcp.json`.
5. A Codex document is TOML of at most 16,384 bytes that parses as a table.
5a. A Gemini document is a JSON object of at most 16,384 bytes in the format of Gemini's `settings.json`. Its tool servers are under Gemini's own key `mcpServers`.
5b. A Cursor document is a JSON object of at most 16,384 bytes in the format of Cursor's `cli-config.json`. It may hold one more key, `mcpServers`, in the format of Cursor's `mcp.json`.
6. A skill has a name of 1 to 64 bytes of lowercase letters, digits and dashes. Its `SKILL.md` is valid UTF-8 of at most 16,384 bytes. It starts with front matter whose `name` equals the skill's name and whose `description` is not empty. A skill may hold up to 32 further files beside `SKILL.md`, by the owner's decision of 2026-12-02. Each has a relative path of at most 256 bytes, whose elements are letters, digits, dots, dashes and underscores, begin with no dot, and are not `SKILL.md`. Each file is at most 65,536 bytes, of any content, and is marked as a program or not. A skill is at most 262,144 bytes in all. A level holds at most 16 skills.
7. A repository's or a project's guardrail text and each of its documents have a mode, "Add" or "Replace", over the level above. "Add" is the default. The page names the level above, as in "Add to global" or "Replace repository".
8. Each level has a revision. Every saved change raises it by one. A save names the revision it started from, and a save from an older revision is refused with `aborted`.
9. The removal of a project removes its level, and the removal of a repository removes its level.
10. A document that sets a reserved key is refused with `invalid_argument`, and the error names the key's path. The reserved keys are in one constant list on the server:
    - Claude Code: `model`, `effortLevel`, `permissions.defaultMode`, `apiKeyHelper`, `forceLoginMethod`, `forceLoginOrgUUID`, `enabledPlugins`, `extraKnownMarketplaces`, `autoMemoryEnabled`, `disableRemoteControl`, `remoteControlAtStartup`, `disableClaudeAiConnectors`, `mcpServers.lgtm`, and each name under `env` that the guard refuses in `agent_environment`.
    - Codex: `model`, `model_reasoning_effort`, `model_provider`, `model_providers`, `profile`, `profiles`, `projects`, `approval_policy`, `sandbox_mode`, `sandbox_workspace_write`, `notify`, `cli_auth_credentials_store`, `project_doc_max_bytes`, `project_doc_fallback_filenames`, `developer_instructions`, `model_instructions_file`, and `mcp_servers.lgtm`.
    - Gemini: the keys that part 7, rule 13, sets, apart from its usage statistics, as the pinned release names them; `model`; and `mcpServers.lgtm`.
    - Cursor: `version`, `editor`, `permissions`, `approvalMode`, `attribution`, `model`, and every tool server under `mcpServers` whose name begins with `lgtm`.
11. Documents and skills are not secret. They appear in the database, in a start's Setup and on the website. A secret is named by reference only (rules 15b to 15g).

### How the levels combine

12. A level's guardrail text with "Add" is the text of the level above, a blank line, and the level's own text. With "Replace" it is the level's own text alone. An empty part and its blank line are left out. The repository's level combines with the global level first, and the project's level then combines with that result.
13. A level's document with "Add" is merged over the document of the level above. Two objects or two tables merge key by key, recursively. Any other value of the lower level replaces the value above, an array included. With "Replace" the level's document is used alone.
14. The skills of a project are the global skills, the repository's skills and the project's skills. A skill of a lower level replaces a skill of the same name above it, with all its files.
15. LGTM Studio's own keys are applied last and win over every level. They are the inline settings of Claude Code, the keys of `CODEX_CONFIG` that the client sets today, and the keys that part 7 writes for Gemini and Cursor. The usage statistics of Gemini and Cursor are no longer among them: from this part, they are a key of the shipped global documents of Gemini and Cursor, turned off, which the owner sees and may change on any level.

### Every setting is visible

15a. The page "Agent files" shows, beside each harness document of a level, LGTM Studio's own keys of that harness as a read-only document, by the owner's decision of 2026-12-02. The Setup of a start shows LGTM Studio's own keys as the start passed them, beside its files. No setting reaches an agent that the owner cannot read on the website.

### Secrets of tool servers

15b. The owner keeps secrets for tool servers in OpenBao, under `agent-secrets/<name>`. A name is 1 to 64 bytes of capital letters, digits and underscores. A value is 1 to 4,096 bytes. The server keeps at most 64 secrets. The website lists the names and their times of change, and never shows a value again.
15c. A document names a secret with the text `${secret:NAME}`, as the whole value of a key under `env` or `headers` of a tool server. A reference anywhere else, or to a name that does not exist, is refused with `invalid_argument` and the key's path.
15d. At a composition, the server replaces each reference with the form that the harness reads from its own environment, as each harness profile names it. The builder of s2-guard-client-files records the form of each pinned release in a fixture. A harness without such a form refuses a save that names a secret in its document.
15e. The client fetches the values of a start's references with `GetStartSecrets`, a call beside the stream, for the current start only. It keeps them in memory and passes them in the harness's environment. It never writes them into a file, a journal, a launch record or a log. The setting `agent_environment` refuses the names that these variables use.
15f. The output filter masks every value of a start's secrets, in every form that `secretForms` makes.
15g. A secret's value is readable by the agent's commands, as the harness's own sign-in is (part 12, rule 48). A changed value reaches an agent at its next start or resume, as any change does (rule 36).
16. The repository file is read last. It comes after the composed text in the system prompt.

### What a start receives

17. The server composes the role instructions of a start as today, followed by a blank line and the guardrail text of the agent's project. The agent of a repository gets the repository's text, and an agent without either gets the global text. The composed text is at most 53,248 bytes. The text and its hash travel as today through `instructions_sha256` and `GetStartInstructions`.
18. The server composes the agent files of each start when it stores the start. For Claude Code they are `settings.json`, `mcp.json` when the document has tool servers, and each skill's files under `skills/<name>/`. For Codex they are `config.toml` and each skill's files under `skills/<name>/`. For Gemini they are `.gemini/settings.json`, merged under the keys of part 7, rule 13, and each skill's files under `.gemini/skills/<name>/` when the pinned release reads skills. For Cursor they are `cli-config.json`, merged under the keys of part 7, rule 17, `mcp.json` merged with the tool server of part 7, rule 33, and skills when the pinned build reads them. The preflight of part 7 records whether each reads skills.
19. `settings.json` holds the composed Claude Code document without its key `mcpServers`. It is `{}` when the document is empty. `mcp.json` holds `{"mcpServers": …}` with that key's value.
20. `config.toml` holds the composed Codex document and the key `cli_auth_credentials_store = "file"` of the sign-in design.
21. The server stores the agent files of each agent's latest start with the start, as it stores the composed instructions. It puts their hash into `StartAgent.files_sha256`. The hash is defined in "Contract changes".
22. The composed agent files of a start are at most 1,048,576 bytes in all. A save that would make the composition of any project larger is refused with `failed_precondition`.
23. The client fetches the agent files with `GetStartFiles`, a call beside the stream, in pages of at most 262,144 bytes, and checks their hash. A start whose files cannot be fetched, or do not match, within the start's 120 seconds fails with the existing reason `AGENT_REPORT_REASON_INSTRUCTIONS_MISSING`.
24. The client writes the agent files into the agent's harness folder before it launches the adapter, or before it hands the launch to a keeper. Each file has mode 0600, and a file marked as a program has mode 0700. This replaces rule 24 of the sign-in design, by which the client wrote nothing into a Claude Code folder, and rule 25, by which `config.toml` held one key.
25. The client owns `settings.json`, `mcp.json` and `skills` in a Claude Code folder, `config.toml` and `skills` in a Codex folder, `.gemini/settings.json` and `.gemini/skills` in a Gemini folder, and `cli-config.json`, `mcp.json` and `skills` in a Cursor folder. At each start it replaces each owned path with the start's files and removes an owned file that the start does not have. A name under `skills` that begins with a dot is not owned.
26. A Claude Code session opens with `settingSources` set to `["user"]`. `strictMcpConfig` stays true. The session names the tool server `lgtm` of a start with tools and each tool server of `mcp.json`.
27. The start report of Claude Code is clean when its tool servers are `lgtm` and the servers of `mcp.json`, its plugins are the built-ins, and its skills are the built-ins and the skills of the start.
28. A Codex session keeps `CODEX_CONFIG` as today. Its keys win over `config.toml`.
29. Gemini and Cursor get the agent files of rule 18 from this part on. The files that part 7 writes with fixed keys become the composition of the levels under those keys. This follows the owner's decision of 2026-12-02 that every harness's settings are set globally and for each repository.

### The repository file

30. After the working folder of a start is ready and before `session/new`, Studio selects one repository file at the root of the working folder. It selects `AGENTS.md` first, then `CLAUDE.md` when `AGENTS.md` is absent. Every harness receives the same approved text from that selection, through rule 33. The harness does not choose a different repository file. This replaces the per-harness choice by the owner's decision of 2026-12-08.
31. A line of the file that consists only of `@` and a relative path is replaced by the text of that file, when the path names a regular file inside the working folder. This is done once, not for the lines of the imported file. It covers the form `@AGENTS.md` that Claude Code users write.
32. A file larger than 32,768 bytes after the replacement, or not valid UTF-8, is not given to the agent.
33. The runner appends the file's text to the system prompt after the composed instructions, separated by a blank line.
34. `AgentStarted` names the file, its size in bytes, its SHA-256, and whether it was given to the agent. A start without such a file names none.
34a. **The file reaches an agent only when the owner approved its content.** The approval covers the text after the replacement of rule 31, by its SHA-256, for one repository. `StartAgent` carries the SHA-256 values that the owner approved for the repository. The runner gives the file to the agent only when its SHA-256 is one of them. Otherwise the agent starts without it, and `AgentStarted` names the file as not given and not approved.
34b. **A file that is not approved becomes a request to the owner.** When `AgentStarted` names a file whose SHA-256 the owner has neither approved nor refused, the client sends its text with the report, at most 32,768 bytes. The server keeps the text and opens one request for the repository and that SHA-256, shown on the bell and in Needs attention as "Let agents use this repository's instructions file?", with the repository's name, the file's name, the text, and the difference from the last approved text. On the first run after import, the repository agent introduces this request in the conversation, as the guided onboarding design describes. The Needs attention item remains the fallback. A second start with the same file opens no second request.
34c. **"Approve" adds the SHA-256 to the repository's approvals,** and every later start or resume in that repository gets the file. A running agent gets it at its next start or resume, by rule 36. "Refuse" records the SHA-256 as refused, so that no request opens for it again, and agents keep starting without the file.
34d. **A change of the file is a new content.** It needs its own approval, as the ruling says, and the earlier approval keeps serving worktrees that still hold the earlier content.
34e. **The approvals live in PostgreSQL,** with the repository, the file's name, the SHA-256, the decision, its time, and the text. The owner sees them in Project Settings → Agent files under "Repository file", and may withdraw an approval there.
35. The repository's harness settings are never read. Claude Code never gets the source `project`, and Codex keeps `project_doc_max_bytes = 0`.

### A change and a running agent

36. A change reaches an agent at its next start or resume, never during a session. A restart of rules 38e to 38i is such a start. The client never writes the harness folder of a running agent.
37. A change between the moment the server stores a start and the moment the client fetches it does not reach that start, because the start's text and files are stored with it.
38. The server reports, for each agent, whether the composition of its latest start differs from a composition made now. The website shows "Changed since this start" in the agent's Setup.

### The history of a level

These rules follow the owner's decision of 2026-12-02.

38a. Every save of a level stores the level's whole content at its new revision, with the time of the save. The server keeps the last 200 revisions of each level, and the removal of a level removes its history.
38b. "History" lists a level's revisions, newest first, each with its time and the parts it changed: the guardrail text, a harness's document by the harness's name, or a skill by its name.
38c. The owner picks two revisions and sees the difference of each changed part, line by line. A skill's files are compared by path. A file that is not valid UTF-8 shows only that it changed.
38d. "Restore" saves the content of an old revision as a new revision, under rule 8, with the current revision as its base. A document holds secrets only by reference, so no revision holds a secret's value.

### Restarting the changed agents

These rules follow the owner's decision of 2026-12-02.

38e. The page "Agent files" shows "Restart changed agents" with the number of living agents whose Setup shows "Changed since this start". The button is disabled when the number is 0.
38f. The call marks each such agent for a restart. A stopped or failed agent is not marked, because its resume already gets the new files.
38g. A marked idle agent starts again at once. A marked working agent starts again when its current turn ends, before the next prompt is sent. A restart is a new start on the agent's saved conversation, by the same steps as part 6, rule 21, for a new secret, so the conversation continues.
38h. The restart uses a composition made at the moment of the restart, so a later save before it still reaches the agent. The thread holds the note `THREAD_NOTE_KIND_SETUP_RENEWED`.
38i. A restart that fails leaves the agent failed with its reason and "Resume", as any failed start does.

### The text of each role

39. The server stores at most one replacing text for each role in PostgreSQL. A replacing text is valid UTF-8 of at most 24,576 bytes.
40. A start of a role with a replacing text gets that text instead of the shipped file.
41. "Restore shipped text" removes the replacing text.
42. The setting `LGTM_ROLES_FOLDER` is removed. This is choice 7.

### Sprint B: models and harness defaults

43. The server stores one record of harness settings: the harness, model and effort preselected for a new project's lead, and a default model and effort for each harness. Each model and effort is optional.
44. New project preselects the lead's harness, model and effort from that record, when the lead's machine describes them.
45. A start's model is chosen in this order: the request's model, the registry's model, the sign-in's model for new agents, the harness's default model. A start with none of them gets the harness's own default. The effort follows the same order without the sign-in.
46. The server stores one global override of the registry, and one override for each project. An override holds rows, each for one harness, role and complexity, with an ordered list of choices.
47. A row of an override replaces the list of the same harness, role and complexity in the level above. The levels are the shipped registry, the global override, and the project's override.
48. Every place that reads `selection.Shipped()` today reads the registry of the agent's project instead.
49. A choice whose model or effort the harness's description on a machine does not list is skipped on that machine, as an unknown choice is today.
50. The scan reports the path of each program it found, at most 1,024 bytes. The website shows it on the machine's row of the harness.
51. The scan reports Claude Code or Codex as installed when its program is on the search path, or when the pinned parts of that harness are in the client's cache.
52. "Install on" sends `DescribeHarness` with `install` set to the machine. The client installs the pinned parts, as every description does, describes the harness, and scans again. The dialog first shows the recipe of the pinned parts: each part's version, publisher's page, licence, published checksum and install command. While it runs, the client streams the install's output as `HarnessInstallOutput` events, and the dialog shows them. The 2026-12-03 decision limits the output of each event to 32,768 bytes. The encoded event must fit within the ordinary 49,152-byte event budget.
53. "Install on" is offered only for Claude Code and Codex, and only on an online machine where the harness is not installed.
53a. **The run mode is a setting of each harness,** ACP by default. The Go client runs the ACP mode. The interactive mode runs the harness's own terminal program under a pseudo-terminal held by a keeper, and is designed as a part of its own after stage 2. Until that part is built, "Interactive" is shown and refused with "Not built yet."
53b. **A lead proposes a row of models.** The tool `propose_models` takes a kind of work, a complexity, and a harness, model and effort for the lead's project. The row shows as proposed, and the project's agents keep the current row. "Approve assignment" makes it the project's row, and the owner's own change of a row is approved at once. A refused proposal is removed, and the lead hears of both.
53c. **Importing the owner's own settings is a step of installing a harness,** by the owner's decision of 2026-12-02. The install dialog of "Install on", and the install step of the account dialog of part 6, rule 62, end with "Import settings from {machine}" and "Skip". It is offered for each of the four harnesses, and only on that step.
53d. The client reads the owner's own settings of that harness on that machine, outside any sandbox, through the machine call `ReadOwnSettings` of part 9's service stream: `settings.json` of `~/.claude` for Claude Code, `config.toml` of `~/.codex` for Codex, `settings.json` of `~/.gemini` for Gemini, and `cli-config.json` of Cursor's settings folder. It reads at most 65,536 bytes. The builder records the paths of the pinned releases in a fixture.
53e. The server removes from the read document every reserved key of rule 10, every value under `env` and `headers` of a tool server, and every value under the document's own `env`, because a level is not secret. The dialog names each key that it left out. The owner may then keep such a value as a secret of rule 15b.
53f. The dialog shows the result merged over the current global document of that harness, the imported keys winning. "Import" saves it as an ordinary save of the global level, with the revision that the dialog read. "Skip" saves nothing.

## Contract changes

Link revision 4 and the public interface are amended in place.
Each named field, each arm of a oneof and each enum value after its zero value takes the next free number. The number in brackets is today's next free number. Part 6 claims some of the same numbers, and the orchestrator renumbers when it merges.

### Link revision 4

| File and message | Exact fields |
|---|---|
| `lgtm/link/v1/agents.proto`, `StartAgent` | Add `bytes files_sha256` [21], after the fields 19 and 20 that part 9 adds; on 2026-12-02 the contract moved it from 20, because part 6 took 18. It is empty for a harness without agent files and 32 bytes otherwise. |
| `lgtm/link/v1/agents.proto`, `AgentStarted` | Add `optional RepositoryFile repository_file` [10]. |
| `lgtm/link/v1/agents.proto`, new `RepositoryFile` | `string name = 1`, `uint64 size = 2`, `bytes sha256 = 3`, `bool given = 4`, and `optional string text = 5`, sent only for a file that is neither approved nor refused, at most 32,768 bytes. The name is `CLAUDE.md` or `AGENTS.md`. |
| `lgtm/link/v1/agents.proto`, `StartAgent` | Add `repeated bytes approved_repository_files` [22, moved from 21 on 2026-12-02], the SHA-256 values of rule 34a, each 32 bytes. |
| `lgtm/v1/agentfiles.proto`, `AgentFilesService` | Add `rpc ListRepositoryFileApprovals`, `rpc ApproveRepositoryFile` and `rpc RefuseRepositoryFile`. Each names a repository and a SHA-256; a withdrawal is `RefuseRepositoryFile` of an approved SHA-256. The request on the bell is a request of kind `REPOSITORY_FILE`. On 2026-12-02 the contract wrote the file as `lgtm/v1/agent_files.proto`, the name of the other rows. `ListRepositoryFileApprovalsResponse` has `repeated RepositoryFileApproval approvals = 1`, with `bytes sha256 = 1`, `string name = 2`, `RepositoryFileDecision decision = 3` (`WAITING = 1`, `APPROVED = 2`, `REFUSED = 3`), `string text = 4`, `google.protobuf.Timestamp seen_at = 5` and `optional google.protobuf.Timestamp decided_at = 6`. Each of the two other requests has `string repository_id = 1` and `bytes sha256 = 2`. The contract has no enum of request kinds, so the kind `REPOSITORY_FILE` of the bell is not in it. |
| `lgtm/link/v1/agents.proto`, `DescribeHarness` | Add `bool install` [3, moved from 2 on 2026-12-02, because part 6 took 2 for `sign_in_id`]. The comment says that a description of a harness whose program the scan did not find installs the pinned parts and scans again. |
| `lgtm/link/v1/events.proto`, new `HarnessInstallOutput` | `string harness = 1` and `bytes output = 2`. The output has a limit of 32,768 bytes per event. On 2026-12-02 the contract added it as the arm `harness_install_output = 54` of `Event.report`. |
| Harness settings | Add `RunMode run_mode`, with `UNSPECIFIED = 0`, `ACP = 1`, `INTERACTIVE = 2`, prefixed `RUN_MODE_`. On 2026-12-02 the contract added it to `HarnessDefault` as `RunMode run_mode = 4`, the default of each harness. |
| A project's row of models | Add `bool proposed` and `string proposed_by`, the lead's agent. Add `rpc ApproveModelRow` and `rpc RefuseModelRow`, each naming the project and the row. On 2026-12-02 the contract gave `ModelRow.proposed = 5` and `proposed_by = 6`; each request of the two calls has `string project_id = 1`, `string harness = 2`, `string role = 3` and `string complexity = 4`, and each response is empty. |
| `lgtm/link/v1/tools.proto` | Add the tool `propose_models` with the fields of rule 53b. On 2026-12-02 the contract added the arms `propose_models = 45` to `CallToolRequest.tool` and `CallToolResponse.result`. `ProposeModelsRequest` has `string role = 1`, `string complexity = 2`, `string harness = 3`, `string model_id = 4` and `optional string effort_id = 5`, and `ProposeModelsResult` is empty. |
| `lgtm/link/v1/agents.proto`, `AGENT_REPORT_REASON_INSTRUCTIONS_MISSING` | The comment adds the agent files. |
| `lgtm/link/v1/link.proto`, `LinkService` | Add `rpc GetStartFiles(GetStartFilesRequest) returns (GetStartFilesResponse)`, a call beside the stream under the rules of `GetStartInstructions`. Its reply may be 262,144 bytes. |
| `lgtm/link/v1/link.proto`, new messages | `GetStartFilesRequest` has `string agent_id = 1`, `string start_id = 2` and `uint32 page = 3`, from 0. `GetStartFilesResponse` has `repeated AgentFile files = 1` and `uint32 pages = 2`. A page holds whole files of at most 262,144 bytes together. `AgentFile` has `string path = 1`, `bytes content = 2` and `bool program = 3`. |
| `lgtm/link/v1/link.proto`, `LinkService`, secrets | Add `rpc GetStartSecrets(GetStartSecretsRequest) returns (GetStartSecretsResponse)`, a call beside the stream under the rules of `GetStartInstructions`. `GetStartSecretsRequest` has `string agent_id = 1` and `string start_id = 2`. `GetStartSecretsResponse` has `repeated StartSecret secrets = 1`, at most 64. `StartSecret` has `string variable = 1` and `string value = 2`. Like `GetSignInResponse` of part 6, it is never stored or logged. |
| `lgtm/link/v1/serve.proto`, `MachineCall.kind` | Add `ReadOwnSettings read_own_settings` [42, with the reply arm `OwnSettings read_own_settings = 42`] with `string harness = 1`. Its reply `OwnSettings` has `bool found = 1`, `bytes document = 2`, at most 65,536 bytes, and `string source = 3`, the file's name under the owner's harness folder. |
| `lgtm/link/v1/link.proto`, `GetStartInstructionsResponse` | The bound of `text` becomes 53,248 bytes. |
| `lgtm/link/v1/events.proto`, `Harness` | Add `optional string path` [3], at most 1,024 bytes. |

The hash of a start's files is SHA-256 over the files in the order of the reply. The files are sorted by path in ascending byte order, and no path appears twice. Each file adds the path's length as a 4-byte big-endian number, the path, one byte that is 1 for a program and 0 otherwise, the content's length as a 4-byte big-endian number, and the content.
A path is one of `settings.json`, `mcp.json`, `config.toml`, `cli-config.json`, `.gemini/settings.json`, or a file of a skill under `skills/<name>/` or `.gemini/skills/<name>/`, with a skill name and a file path of rule 6.

### Public interface

Add `AgentFilesService` in `lgtm/v1/agent_files.proto`. Every call requires a website session. Each mutation requires `Lgtm-Request-Key` under the rules of `AgentService`. `GetServer` lists `lgtm.v1.AgentFilesService` when the server has it.

| Call or message | Exact fields |
|---|---|
| `WatchLevel(WatchLevelRequest) returns (stream WatchLevelResponse)` | The request has `optional string project_id = 1` and `optional string repository_id = 2`; neither means the global level, and both get `invalid_argument`. The response has `Level level = 1` and `FeedPosition position = 2`. The server sends the whole level on open and after each committed change. On 2026-12-02 the contract gave the response the shared watch shape that every `Watch` call of `lgtm.v1` must have: `oneof change { LevelList all = 1; Level saved = 2; string removed_id = 3; }` and `FeedPosition position = 4`. |
| `Level` | `optional string project_id = 1`, `uint64 revision = 2`, `string text = 3`, `LevelMode text_mode = 4`, `repeated HarnessDocument documents = 5`, `repeated Skill skills = 6`, `google.protobuf.Timestamp changed_at = 7`, `optional string repository_id = 8` and `repeated HarnessDocument fixed = 9`, LGTM Studio's own keys of each harness, read-only (rule 15a). |
| The four save calls below | Each request adds `optional string repository_id` [5 in `SaveTextRequest`, 6 in `SaveDocumentRequest`, 6 in `SaveSkillRequest`, 4 in `RemoveSkillRequest`], under the rule of `WatchLevel`. |
| `LevelMode` | `LEVEL_MODE_UNSPECIFIED = 0`, then `LEVEL_MODE_ADD` and `LEVEL_MODE_REPLACE`. The global level uses `LEVEL_MODE_UNSPECIFIED`. |
| `HarnessDocument` | `string harness = 1`, `string text = 2` and `LevelMode mode = 3`. |
| `Skill` | `string name = 1`, `string text = 2`, the `SKILL.md`, and `repeated SkillFile files = 3`. `SkillFile` has `string path = 1`, `bytes content = 2` and `bool program = 3`. |
| `SaveText(SaveTextRequest) returns (SaveTextResponse)` | The request has `optional string project_id = 1`, `uint64 base_revision = 2`, `string text = 3` and `LevelMode mode = 4`. The response has `Level level = 1`. |
| `SaveDocument(SaveDocumentRequest) returns (SaveDocumentResponse)` | The request has `optional string project_id = 1`, `uint64 base_revision = 2`, `string harness = 3`, `string text = 4` and `LevelMode mode = 5`. The response has `Level level = 1`. |
| `SaveSkill(SaveSkillRequest) returns (SaveSkillResponse)` | The request has `optional string project_id = 1`, `uint64 base_revision = 2`, `string name = 3`, `string text = 4` and `repeated SkillFile files = 5`, which replace the skill's files. The response has `Level level = 1`. Its read limit is 512 KiB. |
| `WatchToolSecrets`, `SetToolSecret` and `RemoveToolSecret` | `WatchToolSecrets` has an empty request, and its response has `repeated ToolSecret secrets = 1` and `FeedPosition position = 2`, which the contract of 2026-12-02 gives the shared watch shape with `ToolSecretList all = 1`, `ToolSecret saved = 2` and the name as `removed_id = 3`. `ToolSecret` has `string name = 1` and `google.protobuf.Timestamp changed_at = 2`, and never a value. `SetToolSecret` has `string name = 1` and `string value = 2`, with an empty response. `RemoveToolSecret` has `string name = 1`; a secret that a document names gets `failed_precondition`. |
| `RemoveSkill(RemoveSkillRequest) returns (RemoveSkillResponse)` | The request has `optional string project_id = 1`, `uint64 base_revision = 2` and `string name = 3`. The response has `Level level = 1`. |
| `WatchRoleTexts(WatchRoleTextsRequest) returns (stream WatchRoleTextsResponse)` | The request is empty. The response has `repeated RoleText roles = 1` and `FeedPosition position = 2`. On 2026-12-02 the contract gave the response the shared watch shape that every `Watch` call of `lgtm.v1` must have: `oneof change { RoleTextList all = 1; RoleText saved = 2; string removed_id = 3; }` and `FeedPosition position = 4`. |
| `RoleText` | `AgentRole role = 1`, `string shipped_text = 2`, `optional string text = 3` and `optional google.protobuf.Timestamp changed_at = 4`. |
| `SaveRoleText(SaveRoleTextRequest) returns (SaveRoleTextResponse)` | The request has `AgentRole role = 1` and `optional string text = 2`; absent restores the shipped text. The response has `RoleText role = 1`. |
| `GetAgentSetup(GetAgentSetupRequest) returns (GetAgentSetupResponse)` | The request has `string agent_id = 1`. The response has `string start_id = 1`, `string instructions = 2`, `repeated StartFile files = 3`, `optional RepositoryFile repository_file = 4`, `bool changed_since = 5`, `google.protobuf.Timestamp composed_at = 6` and `repeated StartFile fixed = 7`, LGTM Studio's own keys as the start passed them. A secret shows as its reference, never its value. An agent that has not started gets `failed_precondition`. |
| `StartFile` | `string path = 1` and `string text = 2`. |
| `ListLevelHistory(ListLevelHistoryRequest) returns (ListLevelHistoryResponse)` | The request has `optional string project_id = 1` and `optional string repository_id = 2`, under the rule of `WatchLevel`. The response has `repeated LevelRevision revisions = 1`, at most 200, newest first. `LevelRevision` has `uint64 revision = 1`, `google.protobuf.Timestamp changed_at = 2` and `repeated string changed = 3`, each `text`, `document:<harness>` or `skill:<name>`. |
| `GetLevelRevision(GetLevelRevisionRequest) returns (GetLevelRevisionResponse)` | The request has `optional string project_id = 1`, `optional string repository_id = 2` and `uint64 revision = 3`. The response has `Level level = 1`, as it was at that revision. A revision outside the history gets `not_found`. The website computes the differences. |
| `RestoreLevelRevision(RestoreLevelRevisionRequest) returns (RestoreLevelRevisionResponse)` | The request has `optional string project_id = 1`, `optional string repository_id = 2`, `uint64 base_revision = 3` and `uint64 revision = 4`. The response has `Level level = 1`. |
| `RestartChangedAgents(RestartChangedAgentsRequest) returns (RestartChangedAgentsResponse)` | The request is empty. The response has `uint32 marked = 1`. |
| `WatchLevelResponse` | Add `uint32 changed_agents = 3`, the number of rule 38e, sent again when it changes. On 2026-12-02 the contract put it in `Level` as `uint32 changed_agents = 10`, because the watch has the shared shape. |
| `lgtm/v1/agents.proto`, `ThreadNoteKind` | Add `THREAD_NOTE_KIND_SETUP_RENEWED` [29]. |
| `RepositoryFile` | A copy of the link's message of the same name. |

Add `HarnessSettingsService` in `lgtm/v1/harness_settings.proto` for sprint B, under the same rules.

| Call or message | Exact fields |
|---|---|
| `WatchHarnessSettings(WatchHarnessSettingsRequest) returns (stream WatchHarnessSettingsResponse)` | The request is empty. The response has `HarnessSettings settings = 1` and `FeedPosition position = 2`. On 2026-12-02 the contract gave the response the shared watch shape that every `Watch` call of `lgtm.v1` must have: `oneof change { HarnessSettingsList all = 1; HarnessSettings saved = 2; string removed_id = 3; }` and `FeedPosition position = 4`. |
| `HarnessSettings` | `optional string lead_harness = 1`, `optional string lead_model_id = 2`, `optional string lead_effort_id = 3` and `repeated HarnessDefault harnesses = 4`. |
| `HarnessDefault` | `string harness = 1`, `optional string model_id = 2` and `optional string effort_id = 3`. |
| `SetHarnessSettings(SetHarnessSettingsRequest) returns (SetHarnessSettingsResponse)` | The request has `HarnessSettings settings = 1`. The response has `HarnessSettings settings = 1`. |
| `WatchModels(WatchModelsRequest) returns (stream WatchModelsResponse)` | The request has `optional string project_id = 1`. The response has `repeated ModelRow effective = 1`, `repeated ModelRow overrides = 2`, `uint64 revision = 3` and `FeedPosition position = 4`. `effective` is the registry of the level after every level above it. `overrides` holds only this level's rows. On 2026-12-02 the contract gave the response the shared watch shape that every `Watch` call of `lgtm.v1` must have: `oneof change { ModelTableList all = 1; ModelTable saved = 2; string removed_id = 3; }` and `FeedPosition position = 4`. `ModelTable` has `repeated ModelRow effective = 1`, `repeated ModelRow overrides = 2` and `uint64 revision = 3`. |
| `ModelRow` | `string harness = 1`, `string role = 2`, `string complexity = 3` and `repeated ModelChoice choices = 4`. The role is `builder`, `test_writer`, `reviewer` or `lead`. The complexity is `low`, `medium` or `high`. |
| `ModelChoice` | `string model_id = 1` and `string effort_id = 2`. |
| `SaveModelRow(SaveModelRowRequest) returns (SaveModelRowResponse)` | The request has `optional string project_id = 1`, `uint64 base_revision = 2` and `ModelRow row = 3`. A row without choices removes this level's row. The response is empty, and the change arrives through the watch. |
| `InstallHarness(InstallHarnessRequest) returns (InstallHarnessResponse)` | The request has `string client_id = 1` and `string harness = 2`. The response is empty. A harness other than `claude` or `codex`, an offline machine, or a harness that is installed gets `failed_precondition`. |
| `lgtm/v1/clients.proto`, `InstalledHarness` | Add `optional string path` [3]. |
| `ReadOwnSettings(ReadOwnSettingsRequest) returns (ReadOwnSettingsResponse)` | The request has `string client_id = 1` and `string harness = 2`. The response has `bool found = 1`, `string merged = 2`, the global document with the import merged over it, `repeated string left_out = 3`, the paths of the keys that rule 53e removed, `string source = 4` and `uint64 base_revision = 5`. It only reads; "Import" is `SaveDocument`. |

Errors: a text, a document, a skill or a role text outside its bounds gets `invalid_argument`. A document with a reserved key gets `invalid_argument` with the key's path in the message. An unknown project or agent gets `not_found`. A save from an older revision gets `aborted`. A save that would make a composition too large gets `failed_precondition`.

## Work items

The items are built in two sprints. Sprint A gives every agent the files and settings of both levels. Sprint B covers the models and the harness defaults of the Harnesses page.
Sprint A waits for sprint A of part 6 for Claude Code and for its sprint B for Codex, because the files go into the harness folder that part 6 makes. Its Gemini and Cursor halves wait for part 7. The import of sprint B uses the service stream of part 9.
Shared files are limited to the named additions. All other files belong only to the row that names them.

### Sprint A: agent files

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-guard-contract | Contract | The link and public messages of both sprints, and the generated code. | `src/contracts/proto/lgtm/link/v1/{agents,link,events,serve}.proto` (the listed changes), `src/contracts/proto/lgtm/v1/agent_files.proto` (new), `src/contracts/proto/lgtm/v1/harness_settings.proto` (new), `src/contracts/proto/lgtm/v1/clients.proto` (the listed field), `src/contracts/gen/go/lgtm/link/v1/{agents,link,events,serve}.pb.go`, `src/contracts/gen/go/lgtm/link/v1/linkv1connect/link.connect.go`, `src/contracts/gen/go/lgtm/v1/{agent_files,harness_settings,clients}.pb.go`, `src/contracts/gen/go/lgtm/v1/lgtmv1connect/{agent_files,harness_settings}.connect.go`, `src/contracts/gen/lgtm/link/v1/{agents,link,events,serve}_pb.{js,d.ts}`, `src/contracts/gen/lgtm/v1/{agent_files,harness_settings,clients}_pb.{js,d.ts}`, `src/contracts/testdata/golden/*` for the changed messages. | The orchestrator's numbering. |
| s2-guard-server-files | Server | The approvals of repository files with their requests, the three levels with the repository's level, the documents of all four harnesses, their validation and reserved keys, skills of several files, the composition of text and files, LGTM Studio's own keys shown read-only, the secrets of tool servers in OpenBao with their references, `AgentFilesService`, `GetStartFiles` in pages, `GetStartSecrets`, the stored files of each start, the Setup of an agent, the history of each level with its restore, the restart of changed agents at their next idle moment, and the role texts. | New `src/server/internal/agentfiles/{levels,records,validate,reserved,compose,fixed,secrets,history,restart,service,watch,setup,migrate,levels_test,compose_test,reserved_test,secrets_test,history_test,restart_test,setup_test}.go`. The restart uses the restart after a turn that part 6's s2-signin-server-starts builds, and adds only its note kind in `src/server/internal/agents/` and `src/server/internal/agentfiles/migrations/0001_agent_files.sql`. Role texts only in `src/server/internal/teams/roles/{roles,store}.go`, new `src/server/internal/teams/roles/texts.go` and `roles/migrations/<next>_role_texts.sql`. The project's text and the files hash only in `src/server/internal/agents/{workers,resume,service}.go` and `src/server/internal/projects/create_project.go`. The call and the hash only in `src/server/internal/link/{unary,agent_actions}.go` and `src/server/internal/link/migrations/<next>_start_files.sql`. The repository file only in `src/server/internal/link/parts.go`. The folder setting's removal only in `src/server/internal/config/config.go`. Wiring only in `src/server/internal/app/start.go` and `src/server/internal/api/server.go`. | s2-guard-contract, and part 6's s2-signin-server-starts for the restart. |
| s2-guard-client-files | Client | The fetch of the agent files in pages, their writing into the harness folder with programs at mode 0700, the files of Gemini and Cursor, the source `user`, the owner's tool servers in `session/new`, the clean start report, the fetch of a start's secrets into the harness's environment with the filter's masks and the refused names, the form of a secret reference of each pinned release in a fixture, the repository file with its check against the approvals, and the larger bound of the instructions. Each confirmation of "What the harnesses support" as a fixture test. | New `src/client/internal/runner/{agent_files,agent_files_test,start_secrets,start_secrets_test,repository_file,repository_file_test}.go`. The fetches only in `src/client/internal/link/calls.go`. Agent file handling only in `src/client/internal/runner/{acp,acp_decode,harness_home,harness_profile,profiles,profile_gemini,profile_cursor,instructions,runner,keeper_client}.go`, `src/client/internal/link/filter.go` and `src/client/internal/config/config.go`. Wiring only in `src/client/internal/app/client.go`. | s2-guard-contract, and part 6's s2-signin-client-claude. The Codex half waits for part 6's s2-signin-client-codex, and the Gemini and Cursor halves for part 7's client items. |
| s2-guard-web-files | Website | The request of a repository file with its text, difference, "Approve" and "Refuse", and the approvals under "Repository file" in Project Settings → Agent files; the page "Agent files" with the guardrail text, the skills with their files, the four documents each beside LGTM Studio's own keys, the secrets by name, and the roles; "Agent files" in a repository's settings and in Project Settings with the modes; "History" of each level with differences and "Restore"; "Restart changed agents" with its count; and "Setup" in the agent actions of a thread with LGTM Studio's own keys. | New `src/frontend/src/agent-files.tsx`, `src/frontend/src/server/agent-files.ts` and `src/frontend/e2e/agent-files.spec.ts`. Agent file changes only in `src/frontend/src/{app.tsx,screens/service.tsx,screens/repo.tsx,screens/chat.tsx,server/api.ts,css/service.css,texts/en.json}`. | s2-guard-contract. The browser checks wait for s2-guard-server-files. |
| s2-guard-paired-a | Stack | Checks H1 to H8, H13 to H15, H17 and H18 with the real server and client, the scripted harnesses, and a browser. | New `src/linktest/{agent_files_test,agent_files_fixture_test}.go` and `src/linktest/testdata/stand-in/agentfiles.go`. Dispatch only in `src/linktest/testdata/stand-in/main.go`. | Every item of sprint A. |

### Sprint B: models and harness defaults

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-guard-server-models | Server | The run mode, the proposed rows of models with their approval and the tool `propose_models`, the harness settings, the order of models of rule 45, the overrides of the registry, `HarnessSettingsService`, `InstallHarness`, `ReadOwnSettings` with the keys it leaves out, and the program's path. `ReadOwnSettings` only in new `src/server/internal/harnesssettings/{import,import_test}.go`. | New `src/server/internal/harnesssettings/{settings,service,watch,migrate,settings_test}.go`, `src/server/internal/harnesssettings/migrations/0001_harness_settings.sql`, and `src/server/internal/teams/selection/{override,override_test}.go`. The registry of a project only in `src/server/internal/teams/selection/registry.go`, `src/server/internal/agents/workers.go`, `src/server/internal/teams/project_tools.go` and `src/server/internal/board/reviews.go`. The default model only in `src/server/internal/agents/{lead,resume}.go`. The install only in `src/server/internal/agents/choices.go` and `src/server/internal/machines/commands.go`. The path only in `src/server/internal/machines/store.go`. Wiring only in `src/server/internal/app/start.go` and `src/server/internal/api/server.go`. | Sprint A. |
| s2-guard-client-install | Client | The recipe of the pinned parts, the stream of the install's output, the path in the scan, pinned parts that count as installed, a description with `install`, and the machine call `ReadOwnSettings` with the paths of the four harnesses in a fixture. | The scan only in `src/client/internal/harness/scan.go` and `src/client/internal/link/report.go`. The install only in `src/client/internal/runner/describe.go` and `src/client/internal/link/runner_commands.go`. The machine call only in new `src/client/internal/harness/{own_settings,own_settings_test}.go` and `src/client/internal/serve/dispatch.go`. New `src/client/internal/harness/pinned_test.go`. | s2-guard-contract, and part 9's s2-rest-A-C for the service stream. |
| s2-guard-web-models | Website | The install dialog with its recipe, its output and its last step "Import settings from {machine}" with the keys left out, also in the install step of the account dialog, "Run mode", "Proposed by the project lead" with "Approve assignment", "Defaults for new project leads" and the default of each harness on the Harnesses page, the preselection in New project, the table "Models of each kind of work" globally and in Project Settings → Agents → Models, the path, and "Install on". | New `src/frontend/src/models.tsx`, `src/frontend/src/server/harness-settings.ts` and `src/frontend/e2e/harness-settings.spec.ts`. Changes only in `src/frontend/src/{harnesses.tsx,dialogs.tsx,screens/service.tsx,server/api.ts,texts/en.json}`. | s2-guard-contract. The browser checks wait for s2-guard-server-models. |
| s2-guard-paired-b | Stack | Checks H9 to H12 and H16. | New `src/linktest/harness_settings_test.go`. Install frames only in `src/linktest/testdata/stand-in/agentfiles.go`. | Every item of sprint B. |

### Words on the screen

The builder of each website item keeps the mock's words, writes new sentences as labels and outcomes only, and lists them in its result for the owner to read afterwards, by the rule of 2026-11-30. The expected words are labels and outcomes only, with no instructions: "Agent files", "Guardrail text", "Skills", "Add skill", "Remove skill", "Claude Code settings", "Codex configuration", "Add to global", "Replace global", "Save", "Saved", "Not saved: changed since it was opened", "Reserved by LGTM Studio: model", "Roles", "Restore shipped text", "Setup", "Changed since this start", "Repository file", "Not given: too large", "None", "Defaults for new project leads", "Default model", "Default effort", "Models of each kind of work", "Reset", "Install on Studio", "Program", "Add to repository", "Replace repository", "LGTM Studio's keys", "Secrets", "Add secret", "Import settings from Studio", "Skip", "Left out", "History", "Restore", "Restart changed agents".

## How part 10 is proven done

Use the real server and client against a test PostgreSQL database, with the scripted harnesses and a browser where named.
The scripted harness reports its environment, the parameters of `session/new`, and the files of its harness folder.
Each check plants the owner's own `.claude` and `.codex` folders in the test home folder, and a repository with `CLAUDE.md` that holds `@AGENTS.md`, an `AGENTS.md`, and a `.claude/settings.json` with a hook.

| Check | Outcome | What is observed |
|---|---|---|
| H1 | The guardrail text reaches every new agent | The owner saves a global text in the browser. A new Claude Code lead and a new Codex worker report it in their system prompt after the role instructions. The owner's `.claude` and `.codex` folders are unchanged. |
| H2 | A project adds to or replaces the global level | With "Add to global", the project's agent gets the global text and then the project's text, and `settings.json` holds the keys of both documents merged. With "Replace global", it holds only the project's. An agent of another project gets only the global level. |
| H3 | Settings and tool servers reach the harness | A hook and a permission rule of the Claude Code settings are in the agent's `settings.json`. A tool server of its `mcpServers` is in `session/new` beside `lgtm`, and the start report is clean. A tool server of the Codex configuration is in the agent's `config.toml`, which also holds `cli_auth_credentials_store`. A document with `model` is refused, and the editor names `model`. |
| H4 | Skills reach both harnesses | A global skill and a project's skill of the same name are saved. The project's agent has only the project's version under `skills`, and the start report is clean. An agent of another project has the global version. A removed skill is gone from the next start's folder. |
| H5 | The repository file reaches the agent, its settings do not | A first Claude Code agent starts without the repository file, and one request with the file's text reaches the bell. A second start opens no second request. After "Approve", the next agent gets the text of `AGENTS.md` through the import line of `CLAUDE.md`, after the guardrail text. A change to `AGENTS.md` opens a new request, and agents start without the file until it is approved. Its Setup names `CLAUDE.md` with its size. The repository's hook does not run. A repository file over 32,768 bytes is named in Setup as not given. |
| H6 | A change waits for the next start | While a lead runs, the owner changes the global text. The lead's harness folder is unchanged, and its Setup shows "Changed since this start". After "Stop agent" and "Resume", the lead has the new text and files, and the mark is gone. |
| H7 | Setup shows what a start received | The role instructions, the guardrail text and each file in Setup equal, byte for byte, what the scripted harness reports. A start whose files the server cannot serve fails with "instructions missing". |
| H8 | The owner edits a role | The owner saves a builder's text. The next builder gets it. After "Restore shipped text", the next builder gets the shipped text. |
| H9 | Lead defaults and harness defaults | New project preselects the saved harness, model and effort. A start that names no model, on a harness with a default model and a sign-in without one, gets the harness's default. |
| H10 | Models of each kind of work | A global row changes the model of a new builder of medium complexity. A project's row changes it again in that project only. "Reset" on the project's row returns the global row's model. The scripted lead's `propose_models` shows a proposed row, a new builder keeps the old model, and after "Approve assignment" the next builder takes the proposed one. "Interactive" as the run mode is refused. |
| H11 | The program's path | The machine's row of each harness shows the path that the scan found. |
| H12 | Install on a machine | A machine without Codex on its search path shows "Install on". The dialog shows the recipe, and the install's output grows while it runs. After it, the scripted pinned parts are installed, the harness is described, and a Codex lead starts there. |
| H13 | The repository's level | A repository's text with "Add" reaches every project of that repository after the global text and before the project's text. A repository's Codex document with "Replace" is used alone under a project with "Add". A project of another repository gets neither. A Gemini and a Cursor document of the global level reach a Gemini and a Cursor agent merged under LGTM Studio's keys, and the page shows those keys read-only beside each document. The usage statistics of Gemini are off by default, and a project that turns them on gets them on. |
| H14 | Skills of several files and secrets | A skill with `SKILL.md`, a reference and a script reaches the agent's folder, the script at mode 0700, and the start report is clean. The owner stores a secret and names it under `env` of a tool server. The scripted harness reports the secret's value in its environment, and no file of its folder, no reply of the public interface, no log and no table holds it. Setup shows the reference. A reference outside `env` and `headers` is refused. |
| H15 | Large compositions | A composition of 600 KiB arrives in three pages of `GetStartFiles` and matches its hash. A save that would pass 1 MiB is refused. |
| H16 | Import at install | The test home holds a Claude Code `settings.json` with a hook, a reserved key `model`, and a tool server with a value under `env`. The install of Claude Code ends with the import step. The dialog shows the hook merged over the global document, and names `model` and the tool server's `env` value as left out. "Import" saves it as the global level's next revision, and the next agent gets the hook. "Skip" saves nothing. |
| H17 | The history of a level | The owner saves the global text three times and a skill once. "History" lists four revisions with the parts they changed. The difference of the first and third revision shows the changed lines. "Restore" of the first revision makes a fifth revision with its content, and a new agent gets that text. A restore from an older base revision is refused. |
| H18 | Restart changed agents | An idle lead and a working worker run when the owner changes the global text. The page shows 2 changed agents. After "Restart changed agents", the idle lead starts again at once on its conversation and reports the new text. The worker finishes its turn first and then starts again the same way. Both threads hold the note of the restart, a stopped agent is not counted, and the count returns to 0. |

### Checks with real harnesses

These run once on real accounts, by the orchestrator.

- **Claude Code.** A worker with a global rule, a skill, a hook and a tool server follows the rule, lists the skill, runs the hook, and calls the tool server. Its first answer names no instruction, hook or skill of the owner's own Claude Code.
- **Codex.** A worker with the same rule, the same skill and a tool server in its configuration does the same. It reads this repository's `AGENTS.md`.

## What this part closes and what it leaves

| Item | After this part |
|---|---|
| Issue 1171 | Closed as a design requirement: rules 34a to 34e give a repository file to agents only after the owner approved its content. |
| Issue 1172 | Closed by the role texts of sprint A. |
| Issue 946 | The owner's hooks no longer reach an agent since part 6. The hooks that the owner gives agents on the website do. The shared source of memories stays with the feature of memories. |
| Issue 1855 | Closed by part 6. This part gives the owner's chosen global instructions and skills back to Codex agents through the website. |
| Feature entry "Guardrail files and harness settings" | Built. Rules 1 to 16 settle where each level is stored and which one wins. Rules 17 to 29 settle how a setting reaches a session. Rules 36 and 37 settle a running agent. Rule 38 and Setup show what a session received. |
| Feature entry "Role instruction editor and file commands" | Built as the roles of the page "Agent files". |

The website checklist places five lines in this part.

| Line | After this part |
|---|---|
| See supported harnesses, installation status, version, executable path, and available models. | Built: the path is shown (choice 10). |
| Check the harness inventory again or add a supported harness with its installation instructions. | Built as "Scan harnesses again", which exists, and "Install on" with the recipe and output of the mock (choice 11). |
| Set the starting harness, model, and effort for new project leads. | Built. |
| Set the run mode and default model and effort for a harness. | Built. The interactive mode itself is a part of its own (choice 12). |
| Change or approve the proposed harness, model, and effort for each kind of work. | Built as the table "Models of each kind of work", with the lead's proposals and the owner's approval (choice 13). |

## Additions for the owner's yes

None of these is in a work item.
On 2026-12-02 the owner made four additions rules of this design: secrets of tool servers kept in OpenBao (rules 15b to 15g), skills of several files (rule 6), a level for each repository (rule 1a), and the import of the owner's own settings as a step of installing a harness (rules 53c to 53f). After an explanation, the owner also made two more additions rules: a history of each level (rules 38a to 38d) and one button that restarts the changed agents (rules 38e to 38i).

- Later, by the owner's answer of 2026-12-02: a size figure of the guardrail text and the repository file on the Usage page, with a finding when one grows. The owner would rather see on Usage a breakdown of an agent's context and of how it was used.

## Choices taken

Each earlier choice is now decided. "Mock" means the website mock decides it, by the owner's decision of 2026-12-02. "Detail" means it is a choice of how to build, taken with its default.

1. **Both levels are stored on the server, and the repository keeps its own file.** Detail.
2. **One guardrail text serves every harness.** Detail.
3. **Agents read the repository's own instruction file after the owner approved its content, and never its harness settings.** Detail, by the owner's direction of 2026-11-20 and the owner's ruling of 2026-11-25 on issue 1171.
4. **The guardrail text travels in the system prompt, and settings and skills travel as files.** Detail.
5. **A harness document is the harness's own format, edited as text.** Detail.
6. **A change reaches a running agent at its next start,** with "Changed since this start", or at a restart that the owner asks for with "Restart changed agents". Detail, and owner, 2026-12-02, for the restart.
7. **The text of each role lives in the database.** Detail.
8. **The levels are global, per repository and per project.** Owner, 2026-12-02: every setting of a harness is set globally and for each repository. The project's level stays as this design had it.
9. **Plugins of Claude Code are refused.** Detail.
10. **The program's path leaves the machine.** Mock: "Install location" on the Harnesses page.
11. **"Install on" installs the pinned programs and shows their recipe and output.** Mock: "install recipe" and "install output" of Add account, and the install dialog of `screens/harness-catalog.tsx`.
12. **The run mode is built as a setting.** Mock: "Run mode" with ACP and Interactive. Detail: the interactive mode is a part of its own, and is refused until it is built.
13. **A lead proposes rows of models, and the owner approves them.** Mock: "Proposed by the project lead", "Approve assignment" and "Approved by you" in Project Settings.
14. **A level's documents are not secret.** Detail.
15. **"Add guardrail" on Usage keeps its own target,** such as the build loop or a role's instructions, for one repository or every repository. Mock: the guardrail form of `screens/usage.tsx`. It never writes into the guardrail text, by the owner's rule of 2026-11-20.
16. **A skill holds several files.** Owner, 2026-12-02. Detail: at most 32 files of 64 KiB beside `SKILL.md`, and 256 KiB for a skill.
17. **A tool server's secret is kept in OpenBao and named by reference.** Owner, 2026-12-02. Detail: the harness reads it from its environment, so the agent's commands can read it.
18. **The owner's own settings are imported only as a step of installing a harness.** Owner, 2026-12-02. Detail: values under `env` and `headers` and the reserved keys are left out and named.
19. **Every setting of every harness is visible.** Owner, 2026-12-02: LGTM Studio's own keys show read-only beside each document and in Setup.
20. **Each level keeps a history of 200 revisions,** with differences and "Restore". Owner, 2026-12-02. Detail: the website computes the differences.
21. **One button restarts the changed agents, each at its next idle moment, on its saved conversation.** Owner, 2026-12-02.
