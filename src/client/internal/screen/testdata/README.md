# Pinned Claude Code terminal recordings

These recordings hold the bytes Claude Code 2.1.331 wrote to a 120-column, 40-row pseudo-terminal on Linux.
The program came from the verified 0.113.0 adapter archive used by the interactive preflight.
The recordings used disposable profiles and synthetic inputs.
An isolated local application programming interface produced an error response and an `AskUserQuestion` response.
The recordings mask temporary paths and documentation links.
Tests read the recordings without starting the program.

`idle`, `draft`, `space-draft` and `cleared` show the same input box in different states.
`space-home` shows the cursor at the beginning of a single-space draft, where the viewport looks empty.
`model` shows the model picker over the terminal.
`working` and `cancelled` show a working turn and the return to its editor after an interrupt.
`restored-multiline` and `restored-wrapped` show explicit line breaks and a long line after an interrupt.
`cleared-multiline` shows the same editor after Ctrl+C clears the entire restored prompt.
After that key the program shows `Press Ctrl-C again to exit` for a short time, and the rules read no state from that screen.
`error` shows that an error below the conversation can leave the editor ready.
`question` shows a question during a turn.
`dialog` shows the workspace trust dialog before a session starts.
