# Recover a conversation in a new project

Studio keeps the live transcript in the original project.
For Claude Code and Codex, the runner also checks for a changed session file when it connects and every five minutes thereafter.
The server encrypts the saved file.
The checkpoint can be older than the last message on the screen.

## Choose a checkpoint

1. Open **New project** and choose the repository and the machine that will run the agent.
2. Select the original harness and the same verified account.
3. Under **Conversation**, choose the earlier project. Each entry shows its machine and the age of its checkpoint.
4. Enter the next instruction and create the project.

The new agent loads the saved session in its own checkout.
The original checkout keeps all uncommitted files.
The new conversation omits any messages sent after the checkpoint.
Check the original transcript for information the new agent might need.

## When the original machine is offline

In both multi-node modes, another connected machine can take over an offline session.
The original agent may still be working while disconnected.
Creating the new project tells Studio to ignore late replies and stop the old agent when it reconnects.
If the original machine reconnects before the takeover, choose **Check again**.
Stop a connected agent and wait for it to release the checkout before moving its session.

In both single-node modes, reconnect the runner first.
You can recover a released session on that same machine.
The server's location does not change these rules.

## If a conversation is missing

Cursor and Antigravity keep their Studio transcripts but cannot transfer native sessions between checkouts.
For Claude Code and Codex, check that the machine has verified the account and that the repository is linked.
The runner skips incomplete files and files larger than 16 mebibytes.
Choose **Check again** after the next checkpoint.

If the destination fails before opening the saved session, wait for cleanup before trying again.
After a successful transfer, use the new project's checkpoints for any further move.
