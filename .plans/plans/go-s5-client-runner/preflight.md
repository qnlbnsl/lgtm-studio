# Adapter preflight of the client runner

This file records the adapter preflight that the plan names as a step outside its work items.
The orchestrator ran it on 2026-11-28, on a native Linux host and a native macOS host.
The Linux recipe is accepted. The macOS recipe is accepted since the third run of 2026-11-29, and every control matches Linux.

## What was run

The pinned release is `agentclientprotocol/claude-agent-acp`, tag `v0.113.0`.
A disposable driver verified the digests, started the adapter with pipes in a scratch folder, and spoke Agent Client Protocol (ACP) version 1.
It sent one benign prompt that asks for the content of a file through a relative path.
On Linux it ran under a temporary user service copied from `deploy/lgtm-client.service`. On macOS it ran under a temporary LaunchAgent copied from `deploy/dev.lgtmstudio.client.plist`.
Each temporary service was stopped and removed after its run. No process of the adapter was left.

## Linux, x86-64, GNU C Library: accepted

| Fact | Observation |
|---|---|
| Archive `claude-agent-acp-linux-x64.tar.gz` | The digest matches the pin. |
| Members | Exactly `claude-agent-acp` and `claude`. Sizes and digests match the pins. |
| Launch | The adapter with no arguments, the companion beside it, no override variable. |
| Service user | The driver ran as the user of the service. |
| Environment of the adapter | Only allowed keys were passed. Present on this host: `HOME`, `LANG`, `LOGNAME`, `PATH`, `SHELL`, `USER`. |
| Sign-in | The companion used the service user's Claude Code sign-in. The prompt ended with `end_turn` in about nine seconds. |
| Tool location | The reply held the content of the file in the scratch folder. |
| Protocol | `initialize` answered version 1 and agent version `0.113.0`. No authentication method was offered. |
| Session choices | `session/new` returned `configOptions` with the identifiers `model`, `effort`, `fast`, `ultracode` and `mode`. |
| Modes | `default`, `acceptEdits`, `plan`, `auto` and `bypassPermissions`. |
| Setting the mode | `session/set_config_option` with the identifier `mode`. The reply repeats `configOptions`, and it showed `auto`. |
| Processes | The adapter starts the companion in its own process group. Both had the scratch folder as their working directory before the prompt. |
| Framing | In all 63 text frames of all runs, `method`, `sessionId`, `sessionUpdate` and the `text` content type came before the text payload. |
| Stop | The adapter exited with status 0 when its input closed. No process of its group was left. |
| Wrong digest | With a different expected digest the driver refused, and the execution marker was absent. |

Other kinds of update that arrived: `available_commands_update`, `current_mode_update`, `session_info_update`, `usage_update`, `tool_call`, `tool_call_update`, `auth/status_update` and `_auth/status_update`.
The result of a prompt holds `stopReason`, `usage` and `_meta` with a `quota` entry.
The agent's `initialize` reply lists the capability `sessionFailure` under `_meta.jetbrains.air`. The failure shape itself was not exercised.

## Three findings that change the items

### The session keeps the name of its folder, not the folder

The adapter refuses `session/new` when `cwd` does not exist, with the error code -32602.
It resolves `cwd` once, when the session is created, and uses that name afterwards.
When the folder was moved after the session was created, the tool looked under the old name and did not find the file.
This held for a plain path and for a path through the process directory of the adapter.
A folder that is moved before the session is created is handled: a path through the adapter's working directory then resolves to the moved folder, and the prompt passed.

What this means for item 5: the recipe cannot keep tools anchored to the held folder by itself.
Before each goal, the runner compares the identity of the name that the session holds, the working directory of the adapter and the working directory of the companion with the held descriptor.
A folder that is replaced during a turn stays a residual. Issue 1722 records it.

### The session loads the service user's own Claude Code setup

`mcpServers` was empty in `session/new`.
The companion still started a tool server from the service user's own Claude Code configuration, as a child in the adapter's process group.
The default model, effort and mode of the session also came from that configuration.
So "no external tools" does not hold by leaving `mcpServers` empty.
Whether a lead loads the user's own setup or starts clean is a choice of the owner. Issue 1723 records it. Item 5 freezes after that choice.

### The sign-in status report is not proof of a sign-in

On the macOS host the sign-in had expired.
The adapter still sent `auth/status_update` with the state `authenticated`, and `session/new` and the mode change succeeded.
The first prompt then failed with the error code -32000 and the message "Authentication required".
What this means for items 5 and 7: a description can report signed in while the first goal ends signed out. The mapping of this error to signed out is the only reliable signal. Issue 1724 records it.

## macOS, arm64: waits for a sign-in

| Fact | Observation |
|---|---|
| Archive `claude-agent-acp-darwin-arm64.zip` | The digest matches the pin. |
| Members | Exactly `claude-agent-acp` and `claude`. Sizes and digests match the pins. |
| Launch under the LaunchAgent | The adapter started, opened a session, and set the mode `auto`. |
| Environment of the adapter | Present on this host: `HOME`, `LC_CTYPE`, `LOGNAME`, `PATH`, `SHELL`, `TMPDIR`, `USER`. |
| Processes | The companion beside the adapter ran in its process group, with the scratch folder as working directory. |
| Framing | The one text frame had the required order. |
| Prompt | Failed with "Authentication required". Claude Code installed on the host fails the same way on a direct request: its sign-in expired and cannot be refreshed. |
| Stop | One process was still alive two seconds after the adapter exited in the service run, and none in a run outside the service. The rerun records which. |

Still to run on macOS after the sign-in: the prompt, the wrong-digest control, and the moved-folder controls.

### Rerun of 2026-11-29, after the owner signed in over a remote shell

| Fact | Observation |
|---|---|
| Sign-in | Claude Code on the host reports signed in with a subscription. |
| Prompt in a remote shell, outside the LaunchAgent | Ended with `end_turn` in about thirteen seconds. The reply held the content of the file in the scratch folder. |
| Prompt under the LaunchAgent | Failed with the error code -32000 and the message "Authentication required", in the same minute, with the same binaries and the same user. |
| Wrong digest, under the LaunchAgent | The driver refused, and the execution marker was absent. |
| Folder moved before the session, outside the LaunchAgent | `session/new` with the old name was refused with the error code -32602, as on Linux. A relative `cwd` was refused too: it must be an absolute path. |
| Folder moved after the session, outside the LaunchAgent | The prompt ended with `end_turn` and the reply did not hold the content of the file, as on Linux. |
| Stop | In the remote shell run, one process of the adapter's group was still alive two seconds after the adapter exited. It was the second child, which is not the companion: the tool server from the user's own setup. It was gone shortly afterwards. The clean launch of issue 1723 removes that child. |

The LaunchAgent does not see a sign-in that was made in a remote shell.
The remote shell cannot open the login keychain of the host, and the sign-in there wrote a credentials file instead.
A second look on the same day confirmed the cause. Asked for its sign-in status from inside a temporary LaunchAgent, Claude Code answered signed out, for the pinned companion and for the installed program alike. The keychain entry of Claude Code was last changed on 2026-11-28, before the sign-in in the remote shell. Issue 1811 records it.

### Third run of 2026-11-29: accepted

The owner unlocked the login keychain in the remote shell and signed in again in the same shell. The keychain entry changed at that moment.
Asked from inside a temporary LaunchAgent, Claude Code then answered signed in with a subscription.
The prompt under the LaunchAgent ended with `end_turn` in about fourteen seconds, and the reply held the content of the file in the scratch folder.
The adapter got only the allowed environment keys, exited with status 0 when its input closed, and left no process.

The macOS recipe is accepted. Its controls for a wrong digest and a moved folder are in the rerun above.

## What the items may freeze now

- Item 3: the Linux pins, member names and launch without arguments or override are confirmed.
- Item 4: the allowed environment is enough for sign-in on Linux.
- Item 6: the header order of text frames is confirmed on both hosts.
- Item 5: the mode and choice calls are confirmed. Its folder proof follows the first finding. Its tests about external tools wait for the owner's choice in issue 1723.

## The clean session of issue 1723: accepted on both hosts

The owner decided on 2026-11-28 that a lead starts clean and keeps the sign-in.
A study of the adapter's source at the pinned tag found the inputs, and the orchestrator ran them on 2026-11-29 under the temporary service on Linux and under the temporary LaunchAgent on macOS.

The recipe:

- The adapter gets three more variables in its environment: `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1`, `ENABLE_CLAUDEAI_MCP_SERVERS=false` and `DISABLE_AUTOUPDATER=1`.
- `CLAUDE_CONFIG_DIR` stays unset. A fresh configuration folder would lose the sign-in on both systems.
- `session/new` carries `mcpServers` as an empty list, and under `_meta.claudeCode` these two members:
  - `options` with `settingSources` as an empty list, `strictMcpConfig` true, and `settings` with `disableRemoteControl` true, `remoteControlAtStartup` false, `disableClaudeAiConnectors` true and `autoMemoryEnabled` false.
  - `emitRawSDKMessages` with one filter, `{"type": "system", "subtype": "init"}`.

The adapter then sends one notification with the method `_claude/sdkMessage` for each turn. Its message of type `system` and subtype `init` names the working directory that the tools use, the tool servers, the plugins, the skills, the model and the permission mode.

| Fact | Ordinary session | Clean session |
|---|---|---|
| Prompt | Passed on both hosts. | Passed on both hosts, with the sign-in of the service user. |
| Tool servers in the start report | 15 on Linux, 19 on macOS. | None on both. |
| Plugins | 10 on Linux, 17 on macOS. | 4 on both, all built into Claude Code. |
| Skills | 99 on Linux, 109 on macOS. | 20 on both, all built into Claude Code. |
| Tools | 369 on Linux, 423 on macOS. | 27 on both. |
| Children of the adapter before the prompt | Two: the companion and a tool server of the user. | One: the companion. |
| Processes left after the adapter exits | One on Linux, after two seconds. | None on both. |
| Working directory in the start report | The held folder. | The held folder, compared by device and file number. |

What the recipe does not close:

- The adapter itself still reads the user's settings file for the default mode, model and effort. The start report showed the user's model and the mode `auto`. Item 5 sets the mode and the choices by its own calls, so these defaults do not reach a lead.
- Claude Code always reads its account file in the home folder, and a managed policy always applies.
- Transcripts of the session are written under the user's own Claude Code folder.
- The four plugins, twenty skills and six agent kinds that are built into Claude Code stay.

What this gives item 3 and issue 1777: the start report is a statement of the adapter about the folder its tools use. The client can compare it with the held folder before the goal is delivered. The report arrives with the first prompt of a session, not with `session/new`.

### The pinned built-in set of decision 38

The clean runs on Linux and on macOS reported the same names on 2026-11-29, for the adapter of tag `v0.113.0`.
This list is the pinned set of that adapter, and a later pin of the adapter records its own list.

The four built-in plugins are `cc-plugin-agents-md`, `cc-plugin-plugin-authoring`, `cc-plugin-privacy` and `cc-plugin-telemetry`.

The twenty built-in skills are `batch`, `claude-api`, `claude-approvals`, `code-review`, `dataviz`, `debug`, `deep-research`, `design`, `design-sync`, `doctor`, `fewer-permission-prompts`, `loop`, `plugin-authoring`, `run`, `run-skill-generator`, `schedule`, `simplify`, `update-config`, `verify` and `workflow-authoring`.

Both runs reported no tool server.
