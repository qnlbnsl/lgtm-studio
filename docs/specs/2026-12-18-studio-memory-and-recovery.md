# Studio memory and recovery

Design discussion, 2026-12-18.
Decision on 2026-12-18. Offer regular backups of the entire Studio server database to a dedicated private Git repository.
Generate recovery codes during setup and encrypt each backup before upload.
Exclude OpenBao, the operating system keyring and all client worktrees.
An agent should be able to continue a conversation on a different harness without asking the owner to explain the work again.
The schedule and the screens below are proposals.

## What the owner sees

> **Back up Studio automatically?**
>
> Keep an encrypted copy of your entire Studio database in a private repository.
> Save your recovery codes somewhere safe. You will need a code and access to that repository to restore Studio.
> Your source files and sign-in keys stay on their machines.
>
> **Set up backups** · **Later**

Offer to create a private repository named `lgtm-studio-data` or select an empty private repository.
Explain where the copy will live.
Warn if the destination shares the machine or disk the owner wants to protect.
Keep the data repository out of ordinary project discovery, indexing and agent checkouts.

Give the owner recovery codes to save separately, for example in a password manager.
Keep the codes out of the database, Git history, logs and agent conversations.
Check that a saved code can open the first remote backup.
Explain that losing the installation and all recovery codes prevents recovery.
Show the last verified remote backup, the latest change it covers and any outstanding gap.
Offer **Back up now**, **Test restore** and **Restore Studio**.

## What Studio remembers

| Scope | What belongs there | Example |
| --- | --- | --- |
| Studio | The owner's durable preferences, shared rules and workflow defaults. | Show a short summary before the details of a proposal. |
| Repository | The product, architecture, entry points, commands, constraints and links to relevant sources. | The orders screen reads updates directly from a live service. |
| Agent | A continuing role's goals, decisions, attempts, evidence and next action within its assignment. | The mockups lead tried a local service and the owner chose separate screens. |

Use the [repository guide](2026-12-18-existing-project-imports.md) for facts that can travel with the source.
Keep private context and owner decisions in Studio.
Give a lead a stable identity independent of its harness, model and machine.
Scope its memory to the appropriate repository and project.
Separate the lead's responsibilities from the private working context of its team.
The project record owns task status, accepted requirements and pending questions.
Agent memory references those records so an old summary cannot reopen a resolved decision.

## How another harness continues the work

Save progress as decisions arrive, tasks change and evidence is recorded.
Persist a short handoff at the end of each turn and before a planned switch.
If the process dies mid-turn, rebuild from the last handoff and subsequent recorded events.

1. Load the owner's relevant preferences and the repository guide.
2. Fetch the current assignment, accepted decisions, last verified result, unresolved questions and next action.
3. Include source revisions and links to supporting messages, files and checks.
4. Verify the checkout, available tools and actions already taken before resuming.
5. Continue from the first unfinished action. Retrieve older detail only when needed.

For example, a lead moving from Claude to Codex should know which preview failed and why.
It should know the owner ruled out production edits.
It should check for an existing recommendation before creating one.
It should avoid repeating a completed trial unless its inputs changed.

Keep the visible conversation available across the switch.
Allow the owner to inspect and correct durable memories.
Treat recalled content as context with a source and date.
Never use it to grant permissions or infer a new approval.
Compare outcomes across harnesses by checking retained decisions, correct next actions and avoided duplicate work.
Identical phrasing or reasoning is outside the guarantee.

## The database defines the backup

Take a consistent snapshot of the whole Studio database, including the schema and every table.
New tables participate automatically.
Include every attachment, transcript, handoff and session record stored in the database.
Where the database holds only a reference, the backup contains only that reference.
Never follow a reference into an external file, OpenBao or the operating system keyring.

The backup job never reads a worktree, commits product files or pushes a project branch.
Uncommitted edits and unpushed commits remain on the client.
The import workflow remains responsible for pushing its own branch.

A recovery code opens the database backup independently of the original server.
Data already encrypted inside the database retains its own encryption.
If a native session needs a missing external key, preserve its record and mark the session unavailable.
After sign-in, start a fresh session with the same lead's saved conversation and handoff.

## How automatic backups work

Start with an hourly backup when data changed and a backup after major milestones such as a completed import.
Encrypt each snapshot on the server before it enters the backup repository.
Commit and push the encrypted backup to the dedicated data repository.
Verify the published copy before reporting success.
Keep the prior verified copy available when a transfer fails.
Retry when the server reconnects and show how much recent work is unprotected.
Periodically restore into an isolated temporary instance to test recovery.

In both local server modes, catch up after the server wakes.
In both remote server modes, continue backups when the owner's laptop closes.
In either multi-client mode, the server backs up the shared state once.
Only data received by the server before the snapshot is included.

## Restore on a blank machine

Offer **Restore Studio** before asking the owner to configure a new workspace.
Choose the backup repository, enter a recovery code and select a verified recovery point.
Show the date, project count, missing assets and expected sign-ins.
Validate the data in isolation before switching to the restored installation.
Preserve any existing installation if verification fails.
Require fresh sign-ins and client pairing when the original secrets are unavailable.
Recover work as paused until Studio reconciles active clients, branches and outstanding actions.
Never replay a push, merge or external action just because its last confirmation is missing.

### What must pass

1. Back up a disposable installation with a new table, a stored attachment, an external file reference and an unfinished conversation with a recorded owner decision.
2. Check that the backup repository contains encrypted data. Verify that the backup leaves a dirty checkout and an unpushed branch untouched.
3. Recover on a blank machine using the repository and a saved code. Compare every table with the original snapshot before migrations or startup changes.
4. Verify that the external file, OpenBao and the keyring remain absent. Confirm that a missing session key leaves the rest of Studio usable.
5. Reconnect a checkout and sign in to a different harness. Confirm the lead respects the original decision and resumes the correct task.
6. Test an interrupted upload, an incorrect code and a damaged latest snapshot. Preserve the last good recovery point.

## Existing recovery paths

By reading the development branch at `ea06b7aba`, the [portable setup](https://github.com/qnlbnsl/lgtm-studio/blob/ea06b7aba/src/frontend/src/texts/en.json#L1338-L1339) covers settings and a checklist.
The [client](https://github.com/qnlbnsl/lgtm-studio/blob/ea06b7aba/src/client/internal/link/session_backups.go#L19-L35) checks for native session backups every five minutes.
The [database](https://github.com/qnlbnsl/lgtm-studio/blob/ea06b7aba/src/server/internal/agents/migrations/0039_native_session_backups.sql#L1-L11) holds the encrypted session data.
The [server](https://github.com/qnlbnsl/lgtm-studio/blob/ea06b7aba/src/server/internal/link/session_backups.go#L53-L83) reads session encryption keys from its secret store.
The [session list](https://github.com/qnlbnsl/lgtm-studio/blob/ea06b7aba/src/server/internal/projects/session_backups.go#L14-L29) matches the repository, harness and account.
The [repository chat summary](https://github.com/qnlbnsl/lgtm-studio/blob/ea06b7aba/src/server/internal/chats/context.go#L54-L65) provides a starting point for portable context.
