# The agent terminal: agents' sessions move to the interactive mode

This document is a design.
It was written on 2026-12-03 against the working tree at commit `b144c270`, in a design session with the owner.
It changes part 9 of stage 2, `docs/specs/2026-12-02-rest-of-the-website-design.md`, which is called "the website design" below.
It hands requirements to the interactive mode, which rule 53a of `docs/specs/2026-12-02-guardrail-files-design.md` makes a part of its own after stage 2.

## Why this design exists

Sprint C of the website design builds terminals.
Its check C6, "An agent's session", assumes that a harness runs its shell commands through the Agent Client Protocol (ACP) call `terminal/create`.
With that call, the client would own the terminal, so the website could show it and hand it over.
Neither pinned adapter makes that call.
C6 was therefore skipped with that reason.
This design records what watching and taking over an agent's session mean, as decided with the owner on 2026-12-03.

## Words used in this design

- **An agent's session** is a session of the terminal panel that belongs to an agent, as the mock's "Watch agent session" shows.
- **The ACP mode** runs a harness through its ACP adapter. The Go client runs only this mode today.
- **The interactive mode** runs the harness's own terminal program under a pseudo-terminal, which a keeper holds.
- **A keeper** is the client program in a role that holds a process across a restart of the client. Agents and the owner's shells each have keepers.

## Decisions

| Date | Decision |
|---|---|
| 2026-12-01 | Agents run in ACP mode first. The interactive mode follows as a setting of each harness. |
| 2026-12-02 | What the website mock in `src/frontend/` shows is decided. Designs follow the mock. |
| 2026-12-02 | The interactive mode is a part of its own after stage 2 (guardrail design, rule 53a). |
| 2026-12-03 | Agents' sessions in the terminal panel, which are check C6, move to the interactive mode. Stage 2 builds nothing for them. |
| 2026-12-03 | "Take over agent session" hands the owner the agent's own conversation in the harness's terminal program. "Give back" returns it to the ACP mode. Rules 6 to 12 record this for the interactive mode. |

## What happens today

These facts were read in the working tree named above.

- **Neither pinned adapter calls `terminal/create`.**
  - The Claude Code adapter 0.113.0 and the Codex adapter 2.12.1 each bundle the protocol library's `createTerminal` helper, and no code calls it.
  - No code reads the client capability `terminal`.
  - The record is `src/client/internal/terminal/testdata/adapters-terminal-create.json`, and the installed copies of both adapters were searched again in this session.
- **The harness runs an agent's commands itself.** Both adapters send a command's output as `_meta.terminal_output_delta` of `tool_call_update`, which the runner declares (`src/client/internal/runner/acp.go`, `initialize`) and reads (`toolMeta` in `src/client/internal/runner/tool_details.go`). The output shows in the agent's thread.
- **An ACP terminal takes no input.** ACP's terminal methods are `terminal/create`, `terminal/output`, `terminal/wait_for_exit`, `terminal/kill` and `terminal/release` ([Terminals](https://agentclientprotocol.com/protocol/terminals)). None of them writes to the terminal, so even an adapter that used them would not give the owner a keyboard.
- **The owner's terminals work.** Shells run under pseudo-terminals in keepers (`src/client/internal/terminal/shell.go`). The server passes the bytes and holds the input for one page (`TerminalService` in `src/contracts/proto/lgtm/v1/terminals.proto`, `src/server/internal/terminals/`). The website renders them with xterm.js (`src/frontend/src/server/terminals.ts`, `src/frontend/src/screens/terminal.tsx`). Checks C1 to C5 pass.
- **The contract has no agent's terminal.** `Terminal` has no field that names an agent, and no message lets a client report an agent's terminal.
- **The website guesses an agent's session from a name.** `agentSession` in `src/frontend/src/screens/terminal.tsx` treats a terminal as an agent's when its place is that agent's worktree and its name is the agent's name. An owner's terminal named "Builder 1" in Builder 1's worktree is then shown as Builder 1's session. A second page reads "Builder 1 works in this session. You are watching, and your keys are not sent." and offers "Take over agent session". The browser test "An agent's session is watched, and "Take over agent session" asks first" in `src/frontend/e2e/terminals.spec.ts` checks that guess.
- **C6 is skipped.** `TestStageTwoRestC6AgentSession` in `src/linktest/stage_two_rest_c_terminals_test.go` skips with a reason that names `.foundry/go-rewrite/results/s2-rest-C-C.md`.
- **The agent calls that the interactive mode needs exist.** `StopAgent`, `ResumeAgent` and `CancelReply` are in `src/contracts/proto/lgtm/v1/agents.proto`. A resumed agent that was idle becomes idle again without a turn. A post to an agent that cannot receive it waits and is delivered later.

## What the owner observes when this part is done

### In stage 2

- An owner's terminal is always the owner's, whatever its name.
- A second page that watches it reads "Another page holds this terminal." and offers "Take over".
- The terminal panel on the Go server shows no agent's session.
- An agent's commands and their output show in its thread, as today.

### When the interactive mode is built

- An agent in the interactive mode has a session in the terminal panel, named after the agent, in its worktree. The owner watches the harness's own screen read-only.
- "Take over agent session" on an agent in the ACP mode opens that agent's conversation in the harness's own program, at the point where it stopped. The owner works in it directly.
- "Give back" lets the program finish its running work, then closes it, and the agent continues in the ACP mode with the owner's turns in its history.
- The owner may instead keep the agent in the interactive mode.

## The rules

### In stage 2

1. **The runner does not declare the client capability `terminal`.** No pinned adapter would use it, and a declaration promises handlers for the four other terminal methods.
2. **The website shows no agent's session on the Go server.** The website does not derive an agent from a terminal's name or place. A terminal of `TerminalService` is an owner's terminal. Its watching bar and its "Take over" are those of another page.
3. **The mock keeps its sample agent's session.** The sample data's "Watch agent session" and "Take over agent session", with their texts, stay in the mock as the design of the interactive mode.
4. **Check C6 stays skipped,** and its reason names this design.
5. **No byte of an agent's command output is copied into a terminal.** The command output stays in the thread, where it is today.

### Handed to the interactive mode

These rules are requirements of the interactive mode's own design. Stage 2 builds none of them.

6. **An agent in the interactive mode has a terminal record that names it.** The harness's terminal program runs under a pseudo-terminal in a keeper, in the agent's worktree, with the agent's sign-in, harness folder and sandbox. The contract gains a field of `Terminal` that names the agent, set only by the server.
7. **The owner watches an agent's session read-only.** The agent's keeper holds the input. A page attaches through the same path as an owner's terminal, and its keys are not sent, as the mock's "You are watching, and your keys are not sent" says.
8. **"Take over agent session" asks first,** with the mock's dialog: the running command stops before it finishes, and the agent is told.
9. **Taking over an agent in the ACP mode** cancels its turn, closes its ACP session, and starts the harness's terminal program resumed on the same session. Claude Code resumes with `claude --resume` and Codex with `codex resume`, each with the agent's session identifier. The page that took over holds the input. The agent's record shows that the owner holds it.
10. **Taking over an agent in the interactive mode** only moves the input to the owner's page.
11. **While the owner holds an agent,** posts and messages to it wait and are delivered later, as for any agent that cannot receive them.
12. **"Give back" waits for the program's running work to end,** then closes the program and resumes the agent in the ACP mode, idle and without a turn. The owner may leave the agent in the interactive mode instead, and the agent then stays in it.
13. **Check C6 is rewritten for the interactive mode** from rules 6 to 12.

## Contract changes

None in stage 2.
Rule 6 adds a field of `Terminal` in the interactive mode's own design.

## Work items

The rule of 2026-11-30 holds: each item is built from this design, its builder writes the few tests it needs first, and one reviewer of the other vendor checks it.
"Waits for" names the only items that an item waits for.

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-agentterm-W | Website | Rule 2: the removal of `agentSession` and of the branches that use it on the Go server's path, so that every terminal shows the watching bar and "Take over" of another page. The browser test of the agent's session is replaced by T1. | `src/frontend/src/screens/terminal.tsx` (the Go server's path only, from `agentSession` to the end of the tab's bar), `src/frontend/e2e/terminals.spec.ts` (the agent's session test only) | Nothing |
| s2-agentterm-X | Stack | Rule 4: the skip reason of `TestStageTwoRestC6AgentSession` names this design. | `src/linktest/stage_two_rest_c_terminals_test.go` (the skip line only) | Nothing |

The entry of rules 6 to 12 in `docs/features.md`, under "Interactive mode", was written in the design session.

## How this design is proven done

| Check | Outcome | What is observed |
|---|---|---|
| T1 | A terminal named after an agent is the owner's | In the browser, with the test server, a terminal named "Builder 1" in Builder 1's worktree is held by another page. The panel reads "Another page holds this terminal." and not "Builder 1 works in this session". The bar's button is "Take over", and the session menu has no "Take over agent session". "Take over" calls `TakeOverTerminal` once. |
| T2 | C6 names its reason | `go test -run TestStageTwoRestC6AgentSession -v ./src/linktest/` reports a skip whose reason names `docs/specs/2026-12-03-agent-terminal-design.md`. |

## What the owner asked for, and what this design adds

### What the owner asked for

- On 2026-12-03, that "Take over agent session" opens the agent's conversation in the harness's own interactive program, resumed where it was cut off. The owner works in it, "Give back" lets its work finish and then resumes the agent over ACP, and the owner may keep it in the interactive mode instead.
- On 2026-12-03, that all of C6 waits for the interactive mode, because the takeover leans on it.

### Additions of this design

The owner approved both with this design on 2026-12-03.

1. **Rule 2, the removal of the guess from a name.** It guards against an owner's terminal that the website presents as an agent's. Owner cost: none.
2. **Rule 11, held messages while the owner holds an agent.** It guards against an agent that is woken while the owner works in its conversation. Owner cost: none.

## Choices taken

1. **Rule 9 resumes the harness's program on the agent's own session,** not on a copy. The ACP session is closed first, so the conversation has one writer at a time.
2. **The read-only log of an agent's commands was not chosen.** The owner's choice of 2026-12-03 defers all agents' sessions. A log of `terminal_output_delta` in the panel could not be taken over, because the command runs inside the harness.
3. **`terminal/create` is not offered.** It gives no keyboard, and no pinned adapter would call it.

## What this design leaves open

- **Whether the Gemini and Cursor adapters of `docs/specs/2026-12-02-cursor-gemini-harnesses-design.md` call `terminal/create`.** Their builders record it, and it does not change rule 1 while ACP terminals take no input.
- **The interactive mode's own questions:** how a post reaches an interactive agent, which part of the harness's sign-in a resumed program reads, and what the record of an agent shows while the owner holds it.
