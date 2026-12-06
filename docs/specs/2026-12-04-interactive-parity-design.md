# The interactive mode offers what the Agent Client Protocol mode offers

Date: 2026-12-04.
Status: decided in its main lines by the owner on 2026-12-04, written by the orchestrating session, in build.

This design replaces rules 7 to 12 of [the agent terminal design](2026-12-03-agent-terminal-design.md) and items K5 to K8 of [the final gaps design](2026-12-04-final-gaps-design.md).
Where they disagree with this file, this file wins.

## Why this design exists

An agent can run in two ways.
In the Agent Client Protocol (ACP) mode, the client talks to the harness through an adapter, and the server sees every message, tool call and permission request.
In the interactive mode, the client runs the harness's own terminal program under a pseudo-terminal, and the owner can type in it.

The interactive mode that was merged on 2026-12-04 starts, takes a prompt, and stops.
The server stores nothing of what the agent says, a permission prompt is seen only in the terminal, the stall watch counts the agent as silent, and the terminal has one holder at a time.
Issues 1906, 1907 and 1908 record these gaps.

## Words used in this design

- **The program** is the harness's own terminal program, for example Claude Code's `claude`.
- **The keeper** is the client process that holds the pseudo-terminal of one interactive agent.
- **The transcript** is the file in which the program records the conversation of a session, one record in each line.
- **A hook** is a command that the program runs at a fixed point, for example before a tool call or when a turn ends.
- **The screen** is the text that the program displays now, as a terminal would draw it. It is not the stream of bytes.
- **The stand-in** is the test program in `src/linktest/testdata/stand-in/` that plays a harness.

## Decisions of the owner on 2026-12-04

1. The interactive mode offers the same features as the ACP mode.
2. The run mode is the type of an agent. A change between the modes is a change of type. It is not a hand-over of a terminal, and nothing is given back.
3. An interactive lead can run ACP workers. An interactive agent has every tool of its role, knows its lead and its workers, and exchanges messages with them.
4. The state of an interactive agent is read from what the program displays, from a tail of 30 to 40 lines, and not from the frame buffer.
5. The model, the effort, the permission level and the compaction of an interactive agent are worked in the terminal. The chat page of an interactive agent shows the mode and a button to the terminal.
6. The smaller gaps of the first build are closed in the same work: the signal of a resize, the confirmation of a cancelled turn, and the others in "The rules".

## What the owner observes when this design is built

- A lead in the interactive mode starts workers, reads the board and posts. Its workers run in the ACP mode.
- A worker's finished turn reaches its interactive lead while the owner has the lead's terminal open.
- The thread of an interactive agent holds its messages and tool calls, also for a turn that the owner typed.
- A permission request of an interactive agent shows as a card, is answered by a standing rule, and notifies the owner, as for an ACP agent.
- An interactive agent that waits at a dialog of its program shows as waiting. The stall watch leaves it alone.
- "Change run mode" on an agent moves it between the modes on the same conversation. The worktree and its ignored files stay.

## The rules

### The type of an agent and its change

1. **An agent has a run mode, ACP or interactive, and no holder.** The record of who holds the conversation (`AgentControl` and its fields) is removed. In its place an agent carries the state of a change of run mode: none, changing, or failed with a cause.
2. **One call changes the run mode.** `ChangeAgentRunMode` replaces `TakeOverAgent` and `GiveBackAgent`. The writer fence grows with each change, as today.
3. **A change from ACP to interactive** cancels the running turn, closes the ACP session, and starts the program resumed on the same session. The website asks first, because the running turn stops.
4. **A change from interactive to ACP** makes the keeper refuse further keys, wait until the program is idle by rule 17, close the program, and start the agent in the ACP mode on the same session, idle and without a turn. The wait happens in the keeper, which sees both the keys and the program's state. The server does not guess it.
5. **A change of run mode never removes the checkout.** The stop that a change sends says that the checkout stays. A clean linked worktree with ignored files is kept as it is.
6. **A failed change** leaves the agent in its earlier mode when the earlier mode can be started again. Otherwise the agent is failed with the cause, as a failed start is.
7. **The mode of a new lead is chosen where the lead is created.** Its default is the saved run mode of the harness. A new worker starts in the ACP mode. The owner can change the run mode of any agent afterwards. A team can therefore mix the modes.
8. **The interactive mode is offered only where it is proven,** as `InteractiveSupport` says today.

### One conversation with two writers

9. **The owner's page always sends its keys to an interactive agent's terminal.** There is no read-only watch and no take-over of the input.
10. **Posts, messages, notices and prompts reach an interactive agent as they reach an ACP agent.** Nothing is held because the owner is at the terminal.
11. **During a turn, a message arrives through a hook.** The hook after a tool call adds the message to the conversation, and the hook at the end of a turn hands over what waits and lets the turn continue. The input box is not touched.
12. **While the program is idle, the keeper types the message and submits it, but only when the input box is empty** by rule 16. Text that the owner has typed and not sent is never changed. The message waits until the box is empty or a hook of rule 11 runs.
13. **A steering message uses rules 11 and 12.** It is delivered or it stays queued. It is no longer refused as unsupported.

### What the server knows

14. **The keeper reads the transcript of the session and reports what the ACP runner reports,** through the same screening: `ThreadOutput` for text, tool calls, tool output and notes, `TurnEnded` with its outcome, `TurnModelUsage`, and `ContextObserved`.
15. **A turn that the owner typed is a turn.** Its prompt is stored as the owner's message, and its end is reported as any other. The answer of an interactive worker therefore reaches its lead's notice. It is a turn for every part: the permission gate of rule 21 asks in it, a message of rule 11 is admitted into it, and its end retires a request that still waits.
16. **The keeper keeps the screen.** A terminal emulator in the client reads the same bytes as the page and holds the displayed lines. Rules of one file for each harness, kept with the pinned version of the harness, read regions of the bottom 40 lines and name a state: working, waiting, idle, or unknown. A rule can say that the screen shows an overlay, for example a transcript viewer, a model picker or a recap line, and then the last state stays. The same rules say whether the input box is empty.
17. **The state of the program comes from its hooks first and from its screen second.** Hooks say when a turn starts and ends. The screen is the only source for "waiting" and for "the input box is empty".
18. **"Waiting" is a state of the terminal report.** It carries the text of the dialog. The server shows the agent as waiting in its terminal, lists it for the agent's lead, and counts it for the owner's notification, as issue 1904 describes for a request.
19. **The stall watch reads real progress.** An interactive agent is stalled when it works, its transcript and its hooks have been still for the stall time, and it does not wait. A redraw of a spinner or a timer is not progress.
20. **The model, the effort, the permission mode and a compaction that the owner sets in the terminal are read back** from the transcript and the hooks, and the server shows them. The website offers no control for them on an interactive agent, and offers no composer. The chat page shows the thread, the word "Interactive", and a button to the terminal. A decision of 2026-12-04 makes a model or an effort that is read back an observation of one start. The server keeps it beside the chosen value, which every start of the agent carries. It also becomes the chosen value when the description of the harness offers it, so that it survives a change to the ACP mode. An interactive agent shows the observed value where one exists, and an ACP agent shows the chosen value. A confirmed start clears the observations. The permission mode is saved as it is read, because no start carries it and the website does not show it.

### Permission requests

21. **A permission prompt of the program is a request.** The hook that the program runs when it would show a permission dialog asks the keeper. The keeper reports `RequestAsked`, and the server answers it by a standing rule, by the owner's card, or by a lead under issue 1904. The answer returns through the hook as allow or deny with its reason.
22. **The level of the agent binds in both modes.** The program starts in the permission mode of the agent's level, as today, and the folder rules of the permissions design apply to a request of an interactive agent as to any other.
23. **A request that outlives the hook's time limit is denied with a text that says so,** and the request closes. The time limit is the longest that the pinned program allows.
24. **A dialog that no hook covers shows as waiting by rule 18** and is answered in the terminal.

### Smaller gaps

25. **The hooks call the client's own program,** not `cat`, so a start does not depend on the search path.
26. **A resize sends the window-size signal to the program.**
27. **A cancelled turn is reported when the program confirms it** by its hook or by its screen, not after a fixed second. A cancel that is not confirmed in its time limit is reported as a fault.
28. **A page that attaches to a terminal gets the current screen first** and the live bytes after it.
29. **An interactive agent reads the same instruction files as an ACP agent,** and no file that the owner has not approved.

## Contract changes

- `lgtm/v1/agents.proto`: `ChangeAgentRunMode` and the state of a change replace `TakeOverAgent`, `GiveBackAgent` and `AgentControl`. The request that creates a lead carries a run mode.
- `lgtm/link/v1/agents.proto`: `AgentTerminalState` gains "waiting", and the report carries the dialog's text. `StopAgent` says whether the checkout stays. The link gains the command and the report of rule 4.
- `lgtm/link/v1/agents.proto`, for rules 14, 15, 19 and 20: `ThreadOutput` gains the optional field `terminal_turn_id` (tag 11), the parts `owner_prompt` (tag 12) and `interactive_progress` (tag 13), and the optional fields `observed_model_id` (tag 14), `observed_effort_id` (tag 15) and `observed_mode_id` (tag 16). `TurnEnded` gains the optional field `terminal_turn_id` (tag 8). `RequestAsked` in `lgtm/link/v1/requests.proto` gains the optional field `terminal_turn_id` (tag 9). A turn that the owner typed has no number on the client, so its reports name it by this identifier, and the server gives it the next number of the thread. The part `owner_prompt` opens such a turn. The part `interactive_progress` adds no item to the thread: it moves the stall clock of the running turn and carries the settings that the keeper read back. The field of `RequestAsked` lets the permission gate of rule 21 ask in a turn that the owner typed.
- No new message for output, usage, context or requests: the interactive keeper sends the messages of the ACP runner.

## Work items

Each item has its own builder and its own worktree. The files named are the item's own; another item touches them only where the table says so.

| Item | What | Owns | Rules |
|---|---|---|---|
| X1 | The transcript reader, the owner's turns, read-back of model, effort and mode, and real progress for the stall watch. | New files `native_transcript*.go` in `src/client/internal/runner/`; the server's `agents/output.go` and `agents/stall_watch.go`. | 14, 15, 19, 20 |
| X2 | The hook program, the permission gate, and delivery during a turn. | The `hook` command in `src/client/cmd/lgtm-client/`; new files `native_gate*.go` and `native_inbox*.go` in the runner; the hook list in `interactive.go`. | 11, 13, 21 to 25 |
| X3 | The screen, the state rules, "waiting", typed delivery into an empty box, resize, cancel and replay. | A new package `src/client/internal/screen/`; `src/client/internal/terminal/agent.go`; `AgentTerminalState` in the link contract. | 12, 16, 17, 18 (client), 24, 26, 27, 28 |
| X4 | The change of run mode, the mode of a new agent, delivery without a holder, the kept checkout, and "waiting" on the server. | `lgtm/v1/agents.proto`; the server's `agents/interactive.go`, `lead.go`, `workers.go`; `StopAgent` and the command of rule 4 on the link and in the keeper. | 1 to 8, 10, 18 (server) |
| X5 | The website: the chat page of an interactive agent, the terminal that always takes keys, "Change run mode", and the mode in the form of a new lead. | `src/frontend/`. It starts when X4 has merged. | 3, 9, 20 |
| X6 | The paired check of the whole mode and the rewritten check C6. | `src/linktest/`. It starts when X1 to X4 have merged. | all |

## How this design is proven done

- Each rule has a unit test in its item.
- The stand-in plays the program: it writes a transcript, runs its hooks, and draws recorded screens.
- A paired check proves an interactive lead with two ACP workers: the lead starts them, a worker's finished turn reaches the lead with its answer while keys arrive from a page, a worker's permission request is answered by a rule, and the lead changes to ACP and back with its ignored files kept.
- Check C6 is rewritten from rules 9 to 13 and is no longer skipped.
- No paired check starts the real program. The checks in `scripts/real-program-check/` start the pinned program without a sign-in. The points that need a sign-in, which only the owner can make, stay in issue 1913.

## What the owner asked for, and what this design adds

### What the owner asked for

The six decisions above.

### Decisions of the owner on 2026-12-06

The orchestrating session made the five choices below, and the owner confirmed them as decisions on 2026-12-06.

1. **Rule 7, a worker starts in the ACP mode.** The saved run mode of a harness is the default of a new lead only. A lead has no use for a worker's terminal, and the owner can change one worker when wanted.
2. **Rule 9, no read-only watch.** A key reaches the program only as typed text until the owner submits it, so an open terminal does no harm.
3. **Rule 12, a message waits for an empty input box.** The other choice was to type into the owner's unsent text.
4. **Rule 20, the chat page keeps the thread.** The thread is the agent's history, and it continues when the type changes.
5. **Rule 23, a request that outlives the hook is denied.** The other choice was to let the program show its own dialog.

## Delivery receipt

This section was added on 2026-12-05 for issues 1992 to 1995 and 1999, and changed the same day for the review of that work.
The owner decided on 2026-12-06 that the marker line goes away, and this section was rewritten for that decision on the same day.
The marker line existed from 2026-12-05 until that change.
The runs behind this section are in `docs/research/2026-12-05-real-claude-code-findings.md`, in the section on the delivery receipt and in the section added on 2026-12-06.

**Why a receipt is needed.** The keeper types a message of the server into the program's editor and writes the Return. The owner can type into the same editor. The program's identifier of a prompt cannot tell the keeper's prompt from the owner's. At idle the program chooses the identifier. A queued prompt's hook carries the identifier of the running turn.

**The keeper takes turns with the owner.**

- By rule 9, every key of the owner's page passes through the keeper.
- From the moment the keeper decides to paste a message, it holds the owner's keys.
- The hold lasts until the program's prompt hook names the message, or until the keeper gives the delivery up.
- The held keys wait in order, and they reach the program right after the hold, unchanged.
- A resize and the other control frames are not held.
- The delivery's deadline of rule 6 bounds the hold.
- A hold usually lasts about 0.54 seconds: the keeper's pause of half a second before its Return, and the program's hook a few hundredths of a second after it. Eight deliveries to the pinned program on 2026-12-06 held from 0.53 to 0.69 seconds.
- A change to the ACP mode refuses new owner keys by rule 4. The keeper keeps the active receipt eligible and drains accepted keys after the hold ends.
- A full input queue makes the next input frame wait for the hold to end.
- If the keeper abandons a paste before Return, it clears its reserved draft and waits for an empty redraw. The held keys go through in order even if erasure remains unconfirmed at the deadline. The keeper reports an unconfirmed delivery as withheld and the terminal keeps accepting input.

**What the keeper types.**

- The keeper types the message as one bracketed paste into an empty input box (rules 12 and 16).
- Two first characters are special to the pinned program's editor, and the keeper changes the smallest part of such a text.
- A text whose first character is `!` switches the editor to its shell mode, also in a pasted block. The keeper types one space before the `!`, and the model reads that space.
- A text whose first character after white space is `/` runs as a command of the program, unless the program draws it as a pasted block. The keeper types one backslash before the `/`, and the model reads that backslash.
- A text ending in `[I` or `[O` gets a trailing space so the paste handler preserves that suffix. The editor trims that space on a short prompt.
- Every other first character reaches the model as it is. The runs tried `#`, `?`, `&`, `@`, `%`, `$`, `>`, `:`, `*`, `-`, `~`, `+`, `=`, `|`, a backslash and a period.

**What counts as a receipt.**
The review of 2026-12-05 decided that what the agent can write is never a receipt by itself.
The agent can write into its harness folder, so a transcript record is only corroboration.

- The receipt is the program's prompt hook, which reaches the keeper over the keeper's own hook socket.
- The hook must arrive during the hold, after the keeper wrote the Return, and its prompt must be the pasted text.
- A long paste counts inside the program's one wrapper `<pasted_content id="…">`.
- The comparison preserves leading white space. It trims trailing white space from the expected short prompt and preserves white space inside a wrapped paste.
- The comparison expects the program's backslash after the opening bracket of a literal wrapper tag with an underscore or a hyphen in its name. It preserves other backslashes.
- Every prompt hook outside a hold is the owner's.
- At idle, the receipt also gives the program's identifier of the turn, and the keeper binds it.
- A queued delivery's prompt hook says that the program queued it, and names the running turn's identifier.
- The pinned program runs no second hook when it takes a queued prompt into a turn. The program-side evidence is then the queued hook together with the transcript's `user` record of the prompt.
- That record must have the source `queued`, an identifier of its own that is not the one the hook named, and the delivery's text.
- When a tool result takes a queued delivery into the running turn, the evidence is the queued hook, a `PostToolUse` hook that arrived after the keeper's Return, and the transcript's `queued_command` record with the delivery's text.
- A `queued_command` record whose hooks have not arrived yet waits, eight at most, until a hook completes its evidence.
- Two queued prompts with the same text, one of the keeper and one of the owner, are named in the order of the program's queue, because the program takes its queue in order.

**What the hold does not decide.**
A prompt of the owner that reached the program before the hold began can name the same text as the delivery.
Its hook can then arrive during the hold, after the keeper's Return.
The keeper takes that hook as the receipt, and it takes the delivery's own hook, which follows, as a prompt of the owner that the program queued.
The message is then counted once, and no prompt is lost.
Only the thread's order of the two equal texts is swapped.
The keeper does not type into an editor that does not read idle and empty for 0.1 seconds, and the program draws its turn at once after an Enter, so this case needs the program's hook to come late by more than half a second.
No marker decides this case, because it changes nothing that the server counts.

**The hook socket's token.**
The hook socket is protected by a token, and the token is in the agent's environment (issue 1928).
The agent's own shell could therefore send a hook that names a delivery's text during a hold.
That case is left to the penetration test.

**The rules.**

1. A prompt is the keeper's exactly when its evidence names a delivery whose Return the keeper wrote, during that delivery's hold. Every other prompt is the owner's, also one with the same text.
2. The write of the Return and the handling of a hook happen in one order. A hook that names the text of a delivery whose Return is being written waits for the write's result.
3. The Return is decided under the same lock as a cancellation. A cancellation, the end of the attempt or the end of the command's validity before the Return abandons the delivery, and the keeper erases its paste from the editor before the held keys follow.
4. A delivery is reported only on its evidence. A tool result, a Stop of the owner or a turn's end reports no delivery by itself.
5. One turn of the program is one turn of the server. The delivery that opens the turn is reported as having begun it, and that turn holds the answer and ends once. Every other delivery that the program takes into a running turn is reported as steered into it. A turn of the owner keeps its end, its requests and its notice.
6. A delivery whose Return the keeper wrote and that no hook named within ten seconds is reported as withheld, and its hold ends. A start's goal, also a resumed goal, has the same deadline; when it passes, the start ends as errored with the reason of a start that did not finish in time. Nothing waits for ever.
7. A Stop names the last prompt of its turn. A Stop whose identifier belongs to a turn that ended, or to none of the running turn's prompts, ends nothing.
8. A clear of the conversation ends the running turn as cancelled. The deliveries that the old session queued and did not use are withheld, and none opens a turn. A late hook of the old session changes nothing.
9. A withheld delivery waits at the server, which sends it again with the line of a possible repeat. When the withheld prompt opened the message's own turn, that turn ends with no answer before the message goes out again. A prompt to an idle agent has no waiting row until the keeper withholds it, and the row then counts that first send. The keeper admits a newer dispatch of the same item once the earlier attempt left the session.
10. The server sends one message as a prompt at most three times. Each dispatch counts, and so does each copy that an automatic resume carries or queues again as a notice. A message whose sends are spent is settled as not delivered, with the note that says so.
11. A steered message stays at its place in the thread when the running turn is later than the message's item. A thread item's turn is never later than its number.

## What this design leaves open

- **Other harnesses and macOS.** The transcript reader and the screen rules are written for one harness behind an interface. Codex and macOS follow when Claude Code on Linux is proven.
- **A question that the program asks in its own dialog** shows as waiting by rule 18 and is answered in the terminal. It gets no card with options.
- **The real program.** Hook kinds, the time limit of a hook, typed input during a turn, and the shapes of the transcript are taken from the pinned version's documentation and its recorded files. Issue 1913 keeps the check with the real program.
- **The idea of screen rules in one file for each harness** comes from the terminal manager Herdr. No code of it is used.
