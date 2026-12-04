# Preflight of the interactive run mode

These fixtures are item K1 of `docs/specs/2026-12-04-final-gaps-design.md`.
They record what the pinned harness programs do when a keeper holds them under a pseudo-terminal.
The test `interactive_preflight_test.go` in the runner package reads them.
The repository's tests never start a harness.

## How the Claude Code fixtures were made

The builder of item K1 ran `scripts/preflight/claude-interactive.sh` on 2026-12-04 on a Linux host.
The shell that ran it loaded the key from the repository's `.env` file and nothing else.
The script verified the pinned adapter archive 0.113.0 of the Agent Client Protocol (ACP) and both of its members by their digests in `adapter_pins.go`.
The native program is the adapter's companion, Claude Code 2.1.331.
Every run used a disposable home folder that the script deleted afterwards.

The script runs four phases.

1. **Native start.** The program starts with `--session-id` and an identifier that the keeper chose. It receives a prompt, and the keeper kills its process group with SIGKILL after it is idle.
2. **Recovery.** A new program starts with `--resume` and the same identifier. It shows the earlier prompt, receives a second prompt, and leaves through `/exit`.
3. **Give back.** The ACP adapter opens the same session with `session/resume` and receives a third prompt. The session's one transcript holds all three prompts.
4. **Take over.** The ACP adapter creates a session with `session/new` and receives a prompt. The native program resumes that session, receives the owner's prompt, and leaves through `/exit`. The ACP adapter then opens the session with `session/load`, and the replay holds both prompts.

`observations.jsonl` holds one masked observation on each line.
`acp.jsonl` holds the adapter's frames in wire order.
Session identifiers read `session-1` and `session-2`, and the scratch folder reads `/preflight`.

## What the preflight proved

- **Creation.** The program accepts a session identifier from the keeper, and its `SessionStart` hook reports that identifier with the source `startup`.
- **Initialisation.** A fresh profile shows three dialogs: the text style, the question about a key in the environment, and the folder's trust. The keeper avoids all three by writing `hasCompletedOnboarding`, `theme` and the worktree's `hasTrustDialogAccepted` into the profile's `.claude.json`, and by passing the key through the `apiKeyHelper` setting from a variable other than `ANTHROPIC_API_KEY`. No part of the key is then written into the profile.
- **Prompt delivery.** Typed text followed by a carriage return reaches the program as one `UserPromptSubmit` hook with the exact text.
- **Idle.** Every prompt ends in a `Stop` or `StopFailure` hook, after which the prompt box is back on the screen. The hooks come from the `--settings` argument, which the program reads even with an empty `--setting-sources`.
- **Recovery.** After SIGKILL, `--resume` reports the source `resume` on the same identifier and continues the same transcript file.
- **Closing.** `/exit` ends the program with exit code 0 and a `SessionEnd` hook with the reason `prompt_input_exit`.
- **Handover in both directions.** The adapter resumes a session that the native program wrote, and the native program resumes a session that the adapter created. The conversation has one transcript file for each session.

## What the preflight did not prove

- **A normal end of a native turn.** Every native turn on the key ended with the API's error "Credit balance too low". The adapter's turns on the same key and the same program ended normally. The error came both through `apiKeyHelper` and through `ANTHROPIC_API_KEY`, with the default model and with Haiku. A `Stop` hook after a normal answer is therefore unobserved. The script reports which hook ended the native turns.
- **macOS.** The run was on Linux only.
- **A subscription sign-in.** The keeper of the product may receive `CLAUDE_CODE_OAUTH_TOKEN` instead of a key. Its dialogs are unobserved.

## Codex

The repository holds no OpenAI key.
The Codex native preflight therefore needs the owner's sign-in, and it was not run.
`scripts/preflight/interactive.py codex` says so and exits with status 2.
