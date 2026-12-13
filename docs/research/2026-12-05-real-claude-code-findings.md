# What the real Claude Code terminal program does, for issue 1913

This document answers the sixteen questions of issue 1913, and three later questions of the keeper, from runs of the real program.
Every answer below was observed on Claude Code 2.1.331, which is the companion program of adapter archive 0.113.0.
The digest of the program (Secure Hash Algorithm 2 with 256 bits, SHA-256) is `4c00839cf46beb2b38ec310105f2d538f7f9321fe46c636299b74bcab94626b1`.
That digest matches the pin in `src/client/internal/runner/adapter_pins.go`.
The checks are in `scripts/real-program-check/`, and its `README.md` says how to run them.
The output folder of a run is written as `<out>`.

All nineteen questions are settled by observation.
Four smaller points need a real sign-in, and they are listed near the end.

## How the checks ran

- The program ran against `scripts/real-program-check/mockapi.py`, which is a local substitute of the model's Messages interface on a loopback port.
- Every run used a throwaway home folder and a throwaway profile folder inside `<out>/runs/<check>/`.
- Every run happened inside a network namespace that holds only the loopback interface, so no request could leave the machine.
- No sign-in existed and no token was used.
- The program was started with the arguments that `prepareClaudeNative` builds: `--session-id`, `--setting-sources ""`, `--strict-mcp-config`, `--settings`, `--model` and `--permission-mode`.
- The made-up key reached the program through `apiKeyHelper` and the variable `LGTM_CLAUDE_API_KEY`, as `claudeNativeSettings` does it. A made-up `ANTHROPIC_API_KEY` was not used, because it would make the program ask about the key.
- The program was driven through a pseudo-terminal of 120 columns and 40 rows, and every byte was recorded in `term.bytes`.
- The output folder was mounted at `/mnt/real-program-check` inside a private mount namespace. The reason is in "Other findings", point 6.
- `scripts/real-program-check/run.sh` re-runs the checks from a clean state. The first full run of 33 checks had no failed check.
- The reference worktree was in the middle of a merge while it was read, so this document names functions and not line numbers.

Each run folder `<out>/runs/<check>/` holds these files:

- `result.json` holds what the check observed. `<out>/SUMMARY.txt` prints all of them.
- `hooks.jsonl` holds the input of every hook, with the time of its start and of its end.
- `api/requests.jsonl` and `api/req-NNN.json` hold every request that reached the substitute.
- `api/proxy.jsonl` holds every other host that the program asked for.
- `screens/*.txt` holds the drawn screen at named moments.
- `screen-states.txt` holds what an unchanged copy of `src/client/internal/screen` reads from the recording.
- `transcripts/` holds the program's transcript files.
- `debug-1.log` holds the program's own debug log.

## Contradictions with the code, most important first

Each point names what the code assumes, what the program does, and where the code is.
The file names are below `src/client/internal/` in the reference worktree.

1. **A long or pasted prompt of the keeper is not recognised as its own.**
   `samePrompt` in `runner/interactive.go` expects the hook to report the typed text.
   The program reports a paste of four or more lines, and one line of about 900 or more characters written at once, wrapped as `\n\n<pasted_content id="aca4">\n…\n</pasted_content id="aca4">\n`.
   The program reports a pasted tab as four spaces, and it drops a tab in a prompt of one line.
   By reading `observe` in `runner/interactive_session.go`, the keeper then treats its own prompt as a prompt of the owner, and its own turn stays open and never ends. This consequence was read from the code and was not run.
   See question 8.
2. **The model reads the hook's command line, which holds the hook token.**
   `nativeHookCommand.command` in `runner/native_gate.go` puts the socket and the start's token on the command line.
   After every Stop block the program sends the model a `system` message `Stop hook blocking error from command: "<the full command line>": <reason>`.
   The transcript stores the same command line in `stop_hook_summary` records.
   See question 7.
3. **The program draws its own permission dialog while the gate's hook waits.**
   The design assumes that the card on the website is the only place of the decision.
   About 0.5 seconds after a tool call the program shows "Do you want to proceed?" in the terminal, and the hook's later answer dismisses it.
   The owner can answer that dialog in the terminal before the card is answered.
   `screen/claude.json` reads that dialog as "unknown", not as "waiting".
   See questions 3 and 5.
4. **A failing gate hook does not deny.**
   `claudeNativeSettings` in `runner/interactive.go` sets no `onFailure`.
   Without it, exit status 1 without a decision, exit status 2, a time-out, invalid output, no output and a hook that cannot start all leave the program's own dialog standing.
   The path of `HookMain` that prints a deny decision and exits with status 1 does deny.
   See question 5.
5. **A prompt typed during a turn does not interrupt the turn.**
   `observe` in `runner/interactive_session.go` treats a `UserPromptSubmit` over a submitted turn as proof of an interruption, and it ends the running turn as cancelled.
   The program queues the text, fires `UserPromptSubmit` 0.01 to 0.02 seconds after the Enter, and keeps the turn running.
   See question 13.
6. **An interrupt before any output puts the prompt back into the edit box.**
   `close` in `runner/interactive_session.go` writes Escape and then types `/exit` through `typePrompt`, which waits for an empty box.
   After Escape before any output, the box holds the interrupted prompt, so the box is not empty.
   The same holds for the next prompt after a cancellation by `admitNativeCancel`.
   See question 11.
7. **A prompt that begins with `!` or `/` is not a prompt.**
   `nativeInput` in `runner/interactive.go` types any text.
   A text that begins with `!` runs as a shell command at once, with no `UserPromptSubmit`, no `PreToolUse` and no `PermissionRequest` hook.
   A text that begins with `/` runs as a command of the program or is refused as unknown, with no hook and no turn.
   See question 8.
8. **The field `mcp_server` is an object, not a text.**
   `nativePermissionInput.Server` in `runner/native_gate.go` is a `string`.
   The program sends `"mcp_server": {"name": "probe", "source": "dynamic"}`, so the decoding fails and `gate` returns no decision.
   Today only the tools of the server `lgtm` exist and they are allowed by `--allowedTools`, so no card is lost yet.
   See question 4.
9. **The tools Grep, Glob and LS do not exist in this version.**
   `nativePermission` in `runner/native_gate.go` describes them.
   The program answers "No such tool available: Grep" and tells the model to use `grep` through Bash.
   See question 4.
10. **The input of `ExitPlanMode` holds no plan.**
    `nativePermission` reads `plan` from the tool input.
    The program sends `"tool_input": {}` to the hooks.
    See question 6.
11. **After `/clear` the transcript reader stops.**
    The code knows that the session identifier changes, and `observe` keeps accepting the hooks.
    `useHookPath` in `runner/native_transcript.go` and `drainTranscript` in `runner/native_transcript_session.go` accept only the first identifier, so no transcript record is read after a clear.
    See question 8.
12. **One Ctrl+U does not clear a draft of several rows.**
    `mayAddDraft` in `terminal/agent_screen.go` counts Ctrl+U as an erasure.
    The screen check in `EmptyInput` still protects the draft, so this has no effect today.
    See question 10.

## Question 1: Which instruction files does the program read with `--setting-sources ""`?

**Answer.** It reads none of them. The request to the model holds no text of `AGENTS.md`, of `AGENTS.md` in the parent folder, of `.claude/AGENTS.md`, of `CLAUDE.md`, of `CLAUDE.local.md`, of `.claude/CLAUDE.md`, of `.claude/rules/*.md`, of `CLAUDE.md` in the parent folder, or of `CLAUDE.md` in the profile.

The control runs without the flag show that the check can see a file when it is read.
Without the flag and without any `CLAUDE.md`, the three `AGENTS.md` files arrive in a `user` message.
Without the flag and with a `CLAUDE.md`, the five `CLAUDE` and rules files and the profile's `CLAUDE.md` arrive, and no `AGENTS.md` arrives.

**Program version.** 2.1.331.

**Evidence.** `<out>/runs/instr_agents_flag/result.json`, `<out>/runs/instr_all_flag/result.json`, and the controls `<out>/runs/instr_agents_noflag/result.json` and `<out>/runs/instr_all_noflag/result.json`. The requests are in `api/req-NNN.json` of each run.

**What this means for LGTM Studio's code.** The comment in `prepareClaudeNative` (`runner/interactive.go`) and rule 29 of the interactive parity design are confirmed. No further flag is needed today.

## Question 2: Which switch stops each instruction file when the flag is absent?

**Answer.** Four switches work without `--setting-sources ""`.

- The variable `CLAUDE_CODE_DISABLE_CLAUDE_MDS=1` stops every file.
- The plugin option `pluginConfigs["agents-md@builtin"].options.instructionFiles = "managed-only"` stops every file.
- The same option with the value `"claude-md"` stops the `AGENTS.md` files only.
- The setting `claudeMdExcludes` stops each file that one of its patterns names.

`--setting-sources user` leaves only the profile's `CLAUDE.md`.
`--bare` also switches the hooks off, so it cannot be used.

**Program version.** 2.1.331.

**Evidence.** `<out>/runs/instr_all_noflag_envoff/result.json`, `<out>/runs/instr_agents_noflag_envoff/result.json`, `<out>/runs/instr_all_noflag_managed/result.json`, `<out>/runs/instr_agents_noflag_claudemd/result.json`, `<out>/runs/instr_all_noflag_excludes/result.json` and `<out>/runs/instr_all_noflag_sources_user/result.json`.

**What this means for LGTM Studio's code.** `prepareClaudeNative` needs no change. If a later version reads a file in spite of the flag, `CLAUDE_CODE_DISABLE_CLAUDE_MDS=1` is the one switch that stops all of them.

## Question 3: Is a hook time limit of 86,400 seconds accepted?

**Answer.** It is accepted and it is not shortened. A hook that slept 25 seconds under that limit was not cut, and its allow decision took effect after 25.2 seconds. A limit of 10,000,000,000 seconds is also accepted. A limit of 3 seconds is enforced.

The program's script multiplies the configured number by 1,000 and applies no upper bound.

During the wait the program shows its own permission dialog after about 0.5 seconds.
The reference screen reader reads that dialog as "unknown" for the whole wait.

**Program version.** 2.1.331.

**Evidence.** `<out>/runs/timeout_day/result.json`, `<out>/runs/timeout_huge/result.json`, `<out>/runs/timeout_short/result.json`, and `<out>/runs/timeout_day/screen-states.txt` for the screen state.

**What this means for LGTM Studio's code.** `nativeGateTimeout` of 24 hours in `runner/native_gate.go` is confirmed. The dialog beside the waiting hook contradicts the design; see contradiction 3. `screen/claude.json` has no rule for "Do you want to proceed?", so `nativeState` in `runner/native_screen.go` falls back to the state of the hooks.

## Question 4: What does a `PermissionRequest` hook receive?

**Answer.** The input holds `session_id`, `transcript_path`, `cwd`, `prompt_id`, `permission_mode`, `effort.level`, `hook_event_name`, `tool_name`, `tool_input` and `permission_suggestions`. A tool of a Model Context Protocol (MCP) server adds `mcp_server`, which is an object with `name` and `source`. The input holds no `tool_use_id`; `PreToolUse` and `PostToolUse` do hold it.

The shapes of `tool_input` are these.

- Bash: `command` and `description`.
- Write: `file_path` and `content`.
- Edit: `file_path`, `old_string`, `new_string` and `replace_all`.
- Read: `file_path`. The hook fires only for a path outside the working folder.
- NotebookEdit: `notebook_path`, `new_source`, `cell_type` and `edit_mode`.
- A tool of an MCP server: the arguments of the tool.

Grep and Glob are not tools of this version, so the question about their search folder has no object.
A call of either returns "No such tool available" to the model.

`cwd` follows the shell: after `cd sub` the hooks report the subfolder, and Bash keeps running there.
`cd sub && pwd` itself needed no permission.

**Program version.** 2.1.331.

**Evidence.** `<out>/runs/perm_inputs/result.json` and `<out>/runs/perm_inputs/hooks.jsonl`.

**What this means for LGTM Studio's code.** `nativePermissionInput` in `runner/native_gate.go` is contradicted for `mcp_server` (contradiction 8). The kinds for Glob, Grep and LS in `nativePermission` never arrive (contradiction 9). The use of `cwd` in `nativePermission` is confirmed, with the note that `cwd` is the shell's current folder and not always the checkout's root.

## Question 5: What happens when the gate hook fails?

**Answer without `onFailure`, which is today's configuration.** Exit status 1 with text on the standard error, exit status 2, a time-out, invalid output with exit status 0, no output with exit status 0, and a hook that cannot start all leave the program's own dialog on the screen. Nothing is allowed and nothing is denied. When the dialog is refused with Escape, the model receives "The user doesn't want to proceed with this tool use."

**Answer with `onFailure: "block"`.**

- Exit status 1 denies at once. The model receives `[<the hook's command line>]: failed; blocking because onFailure is "block"` and the text of the standard error.
- A time-out denies when the limit ends. The model receives `[<the hook's command line>]: timed out; blocking because onFailure is "block"`.
- A hook that cannot start denies at once. The model receives the same "failed" text and the shell's "not found" line.
- Exit status 2, invalid output with exit status 0, and no output with exit status 0 still leave the program's dialog.

In both configurations a deny decision in the output is honoured even with exit status 1, and the model receives the message of that decision.
In both configurations an allow decision runs the tool.

**Program version.** 2.1.331.

**Evidence.** `<out>/runs/onfail_unset/result.json`, `<out>/runs/onfail_block/result.json`, `<out>/runs/onfail_nostart_unset/result.json` and `<out>/runs/onfail_nostart_block/result.json`.

**What this means for LGTM Studio's code.** `HookMain` in `runner/native_gate_hook.go` is confirmed: a deny decision with exit status 1 denies. `claudeNativeSettings` in `runner/interactive.go` is contradicted where the design expects a failing hook to deny (contradiction 4). `onFailure: "block"` closes three of the six cases, and its deny text shows the hook's command line to the model (contradiction 2).

## Question 6: Which hooks do `AskUserQuestion` and `ExitPlanMode` fire?

**Answer.** Each of them fires `PreToolUse` and then `PermissionRequest`. The matchers `AskUserQuestion` and `ExitPlanMode` work on both events.

The input of `AskUserQuestion` is `{"questions": [{"question", "header", "options": [{"label", "description"}], "multiSelect"}]}`.
When no hook decides, the program draws its own question dialog, and the reference screen reader reads it as "waiting" with the dialog's text.
After the answer the model receives `Your questions have been answered: "<question>"="<label>".`

The input of `ExitPlanMode` is `{}`, and `permission_mode` is `plan`.
The plan's text is not in the hook input.
The program draws "Exit plan mode?", and the reference screen reader reads it as "unknown".

**Program version.** 2.1.331.

**Evidence.** `<out>/runs/ask_question/result.json`, `<out>/runs/ask_plan/result.json`, and `screen-states.txt` in both folders.

**What this means for LGTM Studio's code.** `nativePermission` in `runner/native_gate.go` is confirmed where it leaves `AskUserQuestion` without a description. Its reading of `plan` is contradicted (contradiction 10). The rule for the question dialog in `screen/claude.json` is confirmed. `screen/claude.json` has no rule for "Exit plan mode?".

## Question 7: Where do `additionalContext` and a Stop block reach the model?

**Answer.** `additionalContext` of `PostToolUse` reaches the next request as a message of the role `system` after the tool result, with the text `PostToolUse:Bash hook additional context: <text>`.

The reason of a Stop block reaches the next request twice.

- A `user` message holds `<system-reminder>`, the line "The text below is the output of a hook, not a message from the user.", the line "Stop hook feedback:" and the reason.
- A `system` message holds `Stop hook blocking error from command: "<the hook's full command line>": <reason>`.

`stop_hook_active` is false on the first Stop of a turn and true on every later one.

A Stop hook that always blocks runs nine times. Eight blocks are honoured and the ninth is overridden with the warning "A hook blocked the turn from ending 9 consecutive times—overriding and ending turn".
The count starts again after a tool call, and a failed tool call counts too.
The reason of the overridden block is still in the request of the next turn.
A continuation after a block fires no `UserPromptSubmit`.

In the transcript the feedback is a `user` record with `isMeta: true`, together with `attachment` records.

**Program version.** 2.1.331.

**Evidence.** `<out>/runs/inject_context/result.json`, `<out>/runs/stop_cap_plain/result.json`, `<out>/runs/stop_cap_tool/result.json` and `<out>/runs/stop_cap_failed_tool/result.json`. The requests are in `api/req-NNN.json` of each run.

**What this means for LGTM Studio's code.** `postToolOutput` and `stopBlockOutput` in `runner/native_gate.go` are confirmed: both texts reach the model. `take` in `runner/native_inbox.go` must expect that a ninth block in a row without a tool call is overridden; the message is not lost, but the turn ends. `prompt()` in `runner/native_transcript.go` is confirmed where it skips records with `isMeta`. `nativeHookCommand.command` is contradicted by the command line in the `system` message (contradiction 2).

## Question 8: What does `UserPromptSubmit` report, and which sessions do hooks name?

**Answer for prompts.** The input holds `session_id`, `transcript_path`, `cwd`, `prompt_id`, `permission_mode`, `hook_event_name` and `prompt`.

- A typed prompt of one line is reported as typed, without white space at its end.
- Lines joined by a backslash and Enter, or by a line feed, are reported joined by `\n`.
- A paste of three lines is reported as its text, with each tab turned into four spaces.
- A paste of 4, 8, 12, 16, 24 or 30 lines is reported wrapped in `<pasted_content id="…">`, and the box shows `[Pasted text #1 +3 lines]`.
- One line of 700 characters is reported as its text. One line of 900, 1,500 or 6,000 characters is reported wrapped, also when it is written to the terminal as plain keys in one write.
- A tab typed in a prompt of one line is dropped.
- A prompt with `@name` of a file is reported unchanged.
- The program's own code of version 2.1.331 makes a paste a pasted block when it holds more than two line breaks or more than 800 characters. On a screen of fewer than 12 rows, fewer line breaks make a block, and on a screen of 10 rows or fewer, every line break does. This was read in the program and decided on 2026-12-05 as the keeper's rule.
- The wrapper's identifier is four hexadecimal digits that the program chooses.
- The editor drops invisible characters, such as a byte order mark or a zero-width space, before it reads a leading `!` or `/`. The keeper removes those characters before it decides whether to prefix a space to a leading `!` or a backslash to a leading `/`.
- The program writes a backslash after the opening bracket of a tag named `pasted_content`, in typed text and inside a wrapped paste, and it reports the escaped text in the hook and in the transcript. It leaves the word alone when no bracket begins a tag with it. The keeper matches the escape for literal tag names with an underscore or a hyphen and keeps all other backslashes. The program's other tag spellings can still leave a delivery unconfirmed.
- The program also wraps a short paste that names `ultraplan`. The keeper does not model this case, so such a delivery stays unconfirmed.

**Answer for texts that are not prompts.**

- `!command` runs the command in a shell at once. No `UserPromptSubmit`, no `PreToolUse` and no `PermissionRequest` fires. A request to the model and a Stop hook follow. A paste of two lines that begins with `!` runs both lines as a shell script.
- `/model`, `/model opus`, `/cost` and an unknown command fire no hook and send no request. An unknown command draws "Unknown command". A paste of two lines that begins with `/` is read as a command too.
- `/init` fires `UserPromptSubmit` with the prompt `/init`.

**Answer for sessions.**

- The first `SessionStart` has the source `startup`.
- `/clear` fires `SessionEnd` with the reason `clear` and the old identifier, and then `SessionStart` with the source `clear` and a new identifier. The transcript continues in a new file with the new name.
- `/compact` fires `PreCompact`, then `SessionStart` with the source `compact` and the same identifier, then `PostCompact`.
- `/exit` fires `SessionEnd` with the reason `prompt_input_exit`.

**Turns without `UserPromptSubmit`.** A turn after `!command`, and each continuation after a Stop block, run without it.

**Program version.** 2.1.331.

**Evidence.** `<out>/runs/prompt_submit/result.json`, `<out>/runs/prompt_edge/result.json`, and `hooks.jsonl` in both folders.

**What the first runs found in the code.** `samePrompt` and `nativeInput` in `runner/interactive.go` disagreed with the program for long prompts, pastes and tabs (contradiction 1). `nativeInput` also disagreed for a leading `!` or `/` (contradiction 7). `claudeNativeSignal` in `runner/interactive.go` matched the event names and `source`. `observe` accepted hooks of a new identifier after `/clear`, but `useHookPath` and `drainTranscript` read nothing (contradiction 11). `prompt()` in `runner/native_transcript.go` read the `<bash-input>` and `<bash-stdout>` records of a `!command` as prompts.

**What the keeper compares now.** The keeper compares the prompt hook with the typed text after the program's literal wrapper-tag escapes. It preserves leading white space and the white space inside a wrapped paste. It trims trailing white space from the expected text of a short prompt. All other backslashes must match exactly.

## Question 9: How long is it from Enter to `UserPromptSubmit`, and does the hook run before the request?

**Answer.** The hook starts 0.013 to 0.043 seconds after the Enter, in nine samples. The request to the model is sent only after the hook has ended: a hook that slept 2 seconds delayed the request to 2.11 seconds.

**Program version.** 2.1.331.

**Evidence.** The row "timing summary" in `<out>/runs/prompt_submit/result.json`.

**What this means for LGTM Studio's code.** `nativeSubmitPause` of 500 milliseconds and `nativeHookPoll` of 100 milliseconds in `runner/interactive_session.go` are confirmed as generous. The hook can hold the turn back, which the admission of a prompt may rely on.

## Question 10: What do Ctrl+U, Ctrl+C, Escape and Ctrl+K do to a draft?

**Answer.**

- Ctrl+U clears a draft of one row. On a draft of three rows it deletes to the start of the current row, and the next press joins rows; five presses emptied three rows.
- Ctrl+K at the end of a draft does nothing. After Ctrl+A it erases the current row only.
- Escape pressed twice with a second between leaves the draft. Two Escapes in one write clear the draft.
- Ctrl+C clears the whole draft. The footer then shows only "Press Ctrl-C again to exit" for 0.8 seconds, also when the box was empty, and the program stays alive.

The idle footer in the default mode is `⏸ manual mode on · ← for agents`, and with a draft it is `⏸ manual mode on`.
The reference screen reader reads "idle, empty" and "idle, occupied" correctly, and it reads "unknown" during the Ctrl-C notice.

**Program version.** 2.1.331.

**Evidence.** `<out>/runs/keys_idle/result.json`, `<out>/runs/keys_idle/screens/`, `<out>/runs/keys_idle/screen-states.txt`, and the row "idle-two-quick-escapes" in `<out>/runs/keys_more/result.json`.

**What this means for LGTM Studio's code.** `EmptyInput` in `terminal/agent_screen.go` is confirmed, because it reads the screen. `mayAddDraft` is contradicted for Ctrl+U on several rows (contradiction 12). The footer rule of `screen/claude.json` is confirmed for the idle footer. The 0.8 seconds of "unknown" after Ctrl+C lie below `nativeCancelLimit` of 3 seconds.

## Question 11: Does Escape during a turn restore the prompt?

**Answer.** It depends on the output and on the box.

- Escape before any output brings the editor back in 0.1 to 0.2 seconds with the interrupted prompt in the box, for one row and for three rows.
- Escape after output began leaves the box empty and draws "Interrupted · What should Claude do instead?".
- Escape while the box holds a draft interrupts the turn and keeps the draft; the prompt is not restored.
- Ctrl+C during a turn behaves like Escape, and the program stays alive.

No Stop hook and no other hook fires for an interrupted turn.

**Program version.** 2.1.331.

**Evidence.** `<out>/runs/keys_working/result.json`, `<out>/runs/keys_more/result.json`, and `screen-states.txt` in both folders.

**What this means for LGTM Studio's code.** The comment in `observe` that an interrupt runs no Stop hook is confirmed. `cancelConfirmed` in `runner/native_screen.go` is confirmed: the screen goes from "working" to "idle". `close` in `runner/interactive_session.go` and the next `typePrompt` are contradicted, because the box is occupied after an early interrupt (contradiction 6).

## Question 12: What does `/exit` do while a turn works, and in a box with other text?

**Answer.** `/exit` and Enter while a turn works end the program in 0.35 seconds with exit status 0. `SessionEnd` fires with the reason `prompt_input_exit`, and no Stop fires. `/exit` typed behind other text is submitted as part of an ordinary prompt, and the program does not exit.

**Program version.** 2.1.331.

**Evidence.** The row "/exit while a turn works" in `<out>/runs/keys_working/result.json`, and `<out>/runs/keys_exit_text/result.json`.

**What this means for LGTM Studio's code.** `close` in `runner/interactive_session.go` does not need the Escape before `/exit`: `/exit` ends a working program by itself. `nativeExitGrace` of 3 seconds is confirmed as enough. `SubmitIfEmpty` in `terminal/agent_screen.go` is confirmed as necessary, because `/exit` behind a draft becomes a prompt.

## Question 13: What happens to text typed while a turn works?

**Answer.** The program queues it and draws "Queued · ctrl+x ctrl+s to send now". `UserPromptSubmit` fires 0.01 to 0.02 seconds after the Enter, while the turn still runs.

- When no tool call follows, the text is sent after the turn as a request of its own, and a second Stop follows.
- When a tool call follows, the text is delivered inside the same turn beside the tool result, with the lead "The user sent a new message while you were working:". One Stop fires.

While the box holds a draft during a turn, the footer loses "esc to interrupt", and the reference screen reader reads "idle, occupied".

The prompt hook of the queued text carries the `prompt_id` of the running turn. The transcript records the queued text with a new `promptId` when the queued turn starts, and that turn's Stop carries the new identifier.

**Program version.** 2.1.331.

**Evidence.** The rows "typed-while-working" in `<out>/runs/keys_working/result.json`, and `<out>/runs/keys_working/screen-states.txt`.

**What this means for LGTM Studio's code.** `observe` in `runner/interactive_session.go` is contradicted (contradiction 5). The "working" rule of `screen/claude.json` depends on "esc to interrupt", which is absent while the owner has a draft; `nativeState` covers this only because the state of the hooks wins.

## Question 14: Does the program redraw after a change of the window size?

**Answer.** Yes. After a change to 100 columns and 30 rows the program redraws with rules of 100 characters, and after a change back it redraws with rules of 120 characters. The signal for a changed window size (SIGWINCH) without a change of size writes nothing.

**Program version.** 2.1.331.

**Evidence.** The rows "resize" and "SIGWINCH" in `<out>/runs/keys_idle/result.json`.

**What this means for LGTM Studio's code.** `resizeAgent` in `terminal/agent_screen.go` is confirmed. A redraw cannot be forced by the signal alone.

## Question 15: Where is the transcript, what does it hold, and how late is it?

**Answer.** The transcript is `<profile>/projects/<working folder with every character that is not a letter or a digit replaced by ->/<session>.jsonl`, and `transcript_path` of every hook names that file.

The record types are `mode`, `permission-mode`, `user`, `assistant`, `attachment`, `system`, `file-history-snapshot`, `last-prompt`, `cost-state`, `atis-latch`, `api-request`, `api-request-shape` and `api-request-blob`.

- A `user` record of a prompt holds `message.content` as text, `promptId`, `promptSource`, `origin`, `permissionMode`, `uuid`, `timestamp` and `sessionId`.
- An `assistant` record holds one content block. A response with a text block and a tool call gives two records with the same `message.id` and the same `message.usage`.
- A `user` record of a tool result holds `toolUseResult`.
- A `system` record has the subtype `stop_hook_summary`, `turn_duration` or `informational`.

The `prompt` of `UserPromptSubmit` is equal, byte for byte, to the text of the `user` record, also for a wrapped paste.
`last_assistant_message` of the Stop hook is equal to the text of the last `assistant` record.

In five of six turns of the last full run, the file held the last `assistant` record about 10 milliseconds before the Stop hook started.
In one turn, with four checks running side by side, the file held it 132 milliseconds after the Stop hook started.
The program writes one more group of records 80 to 120 milliseconds after the Stop hook ended.

**Program version.** 2.1.331.

**Evidence.** `<out>/runs/transcript/result.json`, `<out>/runs/transcript/transcript-growth.jsonl` and `<out>/runs/transcript/transcripts/`.

**What this means for LGTM Studio's code.** `claudeTranscriptPath` and `useHookPath` in `runner/native_transcript.go` are confirmed. The fields of `nativeTranscriptRecord` are confirmed. `flushTranscriptEnd` in `runner/native_transcript_session.go` is confirmed where it takes `last_assistant_message` because the transcript may lag. `nativeTranscriptSettle` of 300 milliseconds covers the lateness that was seen. The counting of usage must keep counting once per `message.id`, because two records repeat the same usage.

## Question 16: How do a change of model and Shift+Tab show up?

**Answer for the model.** `/model opus` asks "Switch model?" when the conversation has history, and Enter confirms. It writes three `user` records that begin with `<local-command-caveat>`, `<command-name>` and `<local-command-stdout>`. The next request names the new model, and so do `message.model` of the next `assistant` record and `model.id` of the status line. The model picker of `/model` without an argument is read as an overlay by the reference screen reader. The dialog "Switch model?" is read as "unknown".

**Answer for Shift+Tab.** Shift+Tab cycles from the default mode to `acceptEdits`, then `plan`, then `auto`. It writes no record at once. The next `UserPromptSubmit` and Stop report the new `permission_mode`, the next `user` record holds the new `permissionMode`, and a `permission-mode` record is written with the next turn. The footers are `⏵⏵ accept edits on`, `⏸ plan mode on` and `⏵⏵ auto mode on`.

**Program version.** 2.1.331.

**Evidence.** The rows about `/model` and Shift+Tab in `<out>/runs/transcript/result.json`, the rows "slash-model" in `<out>/runs/prompt_submit/result.json`, and `screen-states.txt` in both folders.

**What this means for LGTM Studio's code.** `prompt()` in `runner/native_transcript.go` is confirmed where it skips `<local-command-` and `<command-name>`. `transcriptProgress` may rely on the `permission_mode` of a hook and on `permissionMode` of a `user` record. The model picker rule of `screen/claude.json` is confirmed. `screen/claude.json` has no rule for "Switch model?".

## Question 17: In which form is a text that begins with `!` or `/` an ordinary prompt?

**Answer.** A fixed first line `Message:` makes any such text an ordinary prompt.
The keeper puts that line before a message whose first character after white space is `!` or `/` (decision of 2026-12-05).

- A leading space makes a text of one line that begins with `!` a prompt, but ` /cost` still runs the command `/cost`.
- A leading line feed in a paste does not help: `\n/cost`, ` \n/cost` and `\n\n/cost` all run `/cost`.
- A pasted text of four lines, or one long line, that begins with `!` runs as a shell script.
- A leading tab is dropped, so the `!` after it runs a command.
- Every text in the form `Message:\n…` fired one `UserPromptSubmit`, reached the substitute as text and ran nothing. The forms that were tried include `/cost`, `/model opus`, `  /model opus`, `\n/exit`, a wrapped paste of four lines and a wrapped line of about 1,000 characters.

**Evidence.** `<out>/runs/command_forms/result.json`, `<out>/runs/command_forms_more/result.json`, and the row "each message reached the model as text, once, and ran nothing" in `<out>/runs/keeper_forms/result.json`.

## Question 18: How does the keeper close the program without Escape?

**Answer.** One Ctrl+C discards a draft, and `/exit` then ends the program with `SessionEnd`.

- On an idle draft of three rows, one Ctrl+C emptied the box, and `/exit` ended the program with the reason `prompt_input_exit` and the exit status 0.
- During a turn with a draft, the first Ctrl+C interrupted the turn and kept the draft. A second Ctrl+C 1.5 seconds later, after the notice "Press Ctrl-C again to exit" was gone, emptied the box. `/exit` then ended the program with `SessionEnd`, and no Stop fired for the interrupted turn.
- During a turn with an empty box, `/exit` ended the program at once with `SessionEnd`.
- A long prompt that an interrupt before any output puts back into the box shows as `[Pasted text #2 +3 lines]`. The number counts the pastes of the session. One Ctrl+C emptied that box after the notice of 0.8 seconds.

**Evidence.** `<out>/runs/close_idle_draft/result.json`, `<out>/runs/close_working_draft/result.json`, `<out>/runs/close_working_empty/result.json`, and `<out>/runs/restored_long_prompt/result.json` with its `screen-states.txt`.

## Question 19: How long does the screen read "idle, empty" inside a turn?

**Answer.** For 10 milliseconds after each permission dialog closes, in a turn with two dialogs.
The keeper counts a state only when two readings at least 100 milliseconds apart show it, so these readings do not count.

**Evidence.** `<out>/runs/dialog_close/screen-states.txt`, at 5.30 and at 7.46 seconds.

## Other findings

1. **The program asks for two outside hosts in every run.** With the off switches for the updater, telemetry, error reports and non-essential traffic set, the program still asked the proxy for two outside hosts on the secure web port: the host that serves the program's own downloads, and the code-hosting service that holds the official plugin marketplace. It also tried to fetch that marketplace with Git, first over the web and then over Secure Shell (SSH). The local recordings name both hosts. All of this failed inside the namespace. Evidence: `api/proxy.jsonl` and `debug-1.log` of every run.
2. **Without `--permission-mode` the program starts in the mode `auto`.** The screen says that the auto mode is the default. Evidence: `<out>/runs/smoke/screens/ready.txt`. The keeper now always passes the mode: `prepareClaudeNative` in `runner/interactive.go` refuses a start without a known permission level with a statement, and it passes `--permission-mode` on every other start.
3. **The auto mode asked no hook.** In the mode `auto` a Bash command that creates a file ran with no `PermissionRequest` hook and with no extra request to the substitute. Evidence: `<out>/runs/perm_auto/result.json`. This concerns the fourth entry of `levelModes` in `runner/profiles.go`.
4. **The dialog appears only when the hook is slow.** A hook that answers within about 0.4 seconds shows no dialog. Evidence: the rows `dialog_after_seconds` in `<out>/runs/onfail_block/result.json`.
5. **The screen reader sees "idle, empty" for an instant inside a turn.** When a permission dialog closes, the reference reader reads "unknown", then "idle, empty" for 10 to 40 milliseconds, then "working". `cancelConfirmed` in `runner/native_screen.go` takes "idle" after "working" as the end of an interrupted turn. Evidence: `<out>/runs/perm_inputs/screen-states.txt`.
6. **The program refuses instruction files below a scratch folder of a session.** Its debug log says that it does not load a file that lies in a folder laid out like a session's scratchpad. The checks therefore run from a mount at `/mnt/real-program-check`. A check inside LGTM Studio's own test folders is not affected.

## Added on 2026-12-05: what follows an answer in the program's own permission dialog

The checker of part B of issue 1913 ran the pinned program 2.1.331 three times, with no sign-in.
In each run a permission hook waited, and the program drew its own permission dialog.
The owner's answer was then given in that dialog.

1. **The hook process stays alive.** The program does not end the waiting `PermissionRequest` hook when the dialog is answered. This holds for every answer.
2. **Enter is followed by `PostToolUse`.** After Enter, the `PostToolUse` hook follows after about 0.15 seconds.
3. **A refusal is followed by no hook at all.** After Escape, or after the choice "No", the program fires no hook.

**What this means for LGTM Studio's code.** The keeper can learn of an allow in the terminal from `PostToolUse`. It cannot learn of a refusal from any hook, which is issue 1970. An answer in the dialog does not end the waiting hook, so the hook's end tells the keeper nothing.

## Added on 2026-12-05: the delivery receipt of issue 1992

The check `receipt_probe` answered four questions about the receipt of a delivery.
The check `keeper_receipt` then proved the receipt in the keeper's own form.
Both checks ran on the pinned program 2.1.331 in the same network namespace as the other checks.
The probe used marker lines of the form `[r 7f3a9c2e]`.
The keeper used the form `[lgtm 7f3a9c2e]` until 2026-12-06.

### When the program assigns a prompt's identifier, and where the keeper reads it first

**At idle.**

- The `UserPromptSubmit` hook fires 0.03 to 0.06 seconds after Enter.
- Its `prompt_id` is the identifier of the turn.
- The transcript's `user` record of the prompt follows about 0.1 seconds after the hook.
- That record carries the same identifier as `promptId`, with `promptSource: "typed"`.
- The turn's Stop carries the same identifier.
- So the hook is the first place where the keeper can read the identifier.

**Queued behind a running turn.**

- The program fires the `UserPromptSubmit` hook at once.
- That hook carries the identifier of the running turn, not an identifier of the queued prompt.
- About 0.12 seconds later the transcript holds a `queue-operation` record with `operation: "enqueue"` and the text.

**Queued, with no tool call in the running turn.**

- At the running turn's end, the transcript holds a `queue-operation` record with `operation: "dequeue"` and no text.
- A `user` record of the prompt follows, with `promptSource: "queued"` and a new `promptId`.
- A second Stop follows, with that new identifier.
- No second prompt hook fires.

**Queued, with a tool call in the running turn.**

- At the tool's result, the transcript holds a `queue-operation` record with `operation: "remove"` and `reason: "absorbed_mid_turn"`.
- It also holds an `attachment` record whose `attachment.type` is `queued_command` and whose `attachment.prompt` is the text.
- Only one Stop fires, with the running turn's identifier.

**Two queued prompts.**

- The program runs both prompts in one turn and one request.
- The transcript holds one `user` record for each prompt, each with its own `promptId`.
- One Stop follows, with the identifier of the last prompt.

**A queued prompt, and Escape on the running turn.**

- The queued prompt runs at once as a turn of its own, with a new identifier.
- No Stop fires for the interrupted turn.
- The program does not put the queued prompt back into the editor.

**What this means.** At idle, only the text can tell the keeper's hook from a hook of the owner with the same text. For a queued prompt, the hook carries another turn's identifier. The program's identifier alone therefore cannot bind a delivery with certainty.

### Whether a prompt hook can change what the model receives

- `additionalContext` reaches the model as a system message, `UserPromptSubmit hook additional context: …`.
- Plain standard output reaches the model as `UserPromptSubmit hook success: …`.
- The program ignores unknown fields, such as `updatedPrompt` or `prompt`, and sends the original prompt.
- `decision: "block"` with `suppressOriginalPrompt` sends no request and fires no Stop. The prompt stays in the editor.

**What this means.** A hook can add to what the model receives, or block the prompt. It cannot remove a line from the prompt.

### Whether a bracketed marker line stays byte for byte

- The marker line stayed byte for byte in the prompt hook, in the `user` record and in the request to the model.
- That held for a marker on a line of its own, at the start of a typed line, and inside the `<pasted_content>` wrapper of a five-line paste.
- The `last-prompt` record joins the lines with a space, so the keeper does not read it.

### The keeper's form with the marker, proven on 2026-12-05

This subsection records the keeper's form until 2026-12-06. The check `keeper_receipt` now proves the form of the next section.
The check `keeper_receipt` typed two kinds of delivery in the keeper's form, each as one bracketed paste with a new marker.

- **At idle**, the prompt hook named the marker line once. Its identifier was the identifier of the `user` record and of the turn's Stop.
- **Two deliveries queued behind a running turn** each had a prompt hook with the running turn's identifier. Each then had a `user` record with `promptSource: "queued"` and an identifier of its own. The last Stop named the identifier of the second delivery.

The check `keeper_forms` typed each message of question 17 in the keeper's new form, with the marker line first. Each reached the model as an ordinary prompt, with one prompt hook, and none ran as a command. The marker line replaced the earlier first line `Message:`.

## Added on 2026-12-06: a delivery without a marker, and the first characters of a text

The owner decided on 2026-12-06 that the marker line goes away, and that the keeper holds the owner's keys while it delivers.
The checks `first_characters`, `keeper_forms`, `keeper_receipt` and `restored_long_prompt` ran on the pinned program 2.1.331 on 2026-12-06, in the same network namespace as the other checks.

### Which first characters the editor treats as a command or a mode

The check `first_characters` pasted 18 first characters, each as one line and as a paste of four lines, and 11 forms of a text that begins with `!` or `/`.

- A first character `!` switches the editor to its shell mode, also in a paste of four lines. The text ran as a shell command, and no prompt hook fired.
- A first character `/` runs the text as a command of the program, in one line and in two lines. An unknown command after `/` fired no hook and sent no request either.
- A first `/` in a paste of four lines, or in a line of more than 800 characters, was an ordinary prompt, because the editor draws such a paste as a placeholder.
- A text that begins with a path, `/etc/hostname`, was an ordinary prompt.
- A space, or a no-break space, before the `/` did not help, in one line or in two lines.
- A space before the `!` made an ordinary prompt, in one line and in two lines. The second review's runs of 2026-12-05 showed the same for four lines and for a long line.
- A backslash before the `/` or before the `!` made an ordinary prompt. A second `/` made an ordinary prompt too.
- The first characters `#`, `?`, `&`, `@`, `%`, `$`, `>`, `:`, `*`, `-`, `~`, `+`, `=`, `|`, a backslash and a period were ordinary prompts, in one line and in four lines.
- The program reported each ordinary prompt as it was pasted, with the leading space or the backslash, and the model received the same text.

**The keeper's choice.** The keeper types one space before a first `!`, and one backslash before a first `/` after white space. A text that ends in `[I` or `[O` gets one trailing space to prevent the paste handler from removing that suffix as a focus report. The editor trims the added space from a short prompt before the hook.

### The keeper's form, proven

The check `keeper_forms` typed the 14 messages of question 17 in the new form. Each reached the model as an ordinary prompt with nothing added, with one prompt hook whose text was the typed text, and none ran as a command.

The check `keeper_receipt` played the keeper: it pasted the text, waited half a second, wrote the Return, and held the owner's keys until the prompt hook named the text.

- **At idle**, for a short text, a paste of four lines and a line of about 900 characters, the prompt hook named the text with nothing added, inside the wrapper for the two long ones. Its identifier was the identifier of the `user` record and of the turn's Stop.
- **Owner's keys during the hold** were written right after the receipt. They reached the program after the delivery, in order, and stayed a draft in the box during the turn.
- **Two deliveries queued behind a running turn** each had a prompt hook with the running turn's identifier and the delivery's text. Each then had a `user` record with `promptSource: "queued"`, an identifier of its own and the text. The last Stop named the identifier of the second delivery.
- **A delivery queued beside a tool result** had a prompt hook with its text, a `PostToolUse` hook after the Return, and one `queued_command` record with the text. One Stop fired.
- **A turn that began between the keeper's look and its Return**, from an owner's prompt submitted just before the paste, gave the owner's hook with the owner's text, and then the delivery's hook with the running turn's identifier. The delivery then had a queued `user` record with an identifier of its own.
- **The hold** lasted from 0.53 to 0.69 seconds in eight deliveries, and 0.54 seconds in the middle. The prompt hook came 0.015 to 0.17 seconds after the Return.

The check `restored_long_prompt` now types a text of four lines, which the editor shows as `[Pasted text #2 +3 lines]` after an early interrupt.

## Needs a real sign-in

1. **What the auto mode asks.** The record of the model's answer names a classifier on the service's side. The smallest run is one prompt in the mode `auto` that asks for one risky Bash command, with the `PermissionRequest` hook recording.
2. **A compaction with a real summary.** The hooks and the identifier were observed, but the summary came from the substitute. The smallest run is `/compact` after two short turns, with a look at the record `isCompactSummary`.
3. **The real shape of usage and of thinking blocks in the transcript.** The substitute sends plain text and tool calls only. The smallest run is one prompt with one tool call, and a look at the `assistant` records.
4. **Tools and skills that depend on the account.** The list of offered tools was observed without an account. The smallest run is one prompt, with the `tools` of the first request compared to `<out>/runs/perm_inputs/result.json`.

## Proof that nothing left the machine

- Every run happened in a network namespace with only the loopback interface.
- The substitute received 164 requests in the last full run, and all of them were `POST /v1/messages?beta=true`.
- The refusing proxy logged the two hosts of "Other findings", point 1, in each of the 33 runs, and it refused each of them.
- The fetch of the plugin marketplace failed in every run, as `debug-1.log` shows.
- No file of a real profile and no real credential was read, copied or changed.

## What was cleaned up

- Each check deletes its throwaway profile and its temporary folder when it ends.
- `run.sh` deletes its copy of the program when it ends.
- No process of the checks runs.
- The copy of the scripts, the recordings and the logs remain in `<out>`.

## What the account sync check showed on 2026-12-12

In a two-client installation, a remote start reported skills in the `anthropic-skills` namespace.
The client rejected the unexpected skills even though it had verified the sign-in.
A second start with the same account succeeded before the change.

Studio now passes `syncClaudeAiSkills: false` and `syncClaudeAiPlugins: false` when it starts a managed session.
See the [Claude Code settings reference](https://code.claude.com/docs/en/settings-reference) for the terminal settings.
The pinned Claude Code 2.1.331 program completed the isolated `smoke` check with these settings.
The check used the local model substitute and a disposable profile.
The program reported the start, prompt, stop and end hooks and exited successfully.
It did not use a signed-in account.
The same launch policy applies in single-node and multi-node mode.
A live account with synchronized skills is still needed to verify the effect on the adapter's startup report.
