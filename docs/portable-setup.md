# How to move your Studio setup

On 2026-12-12, Studio added a portable setup file.
The same steps apply in all four [deployment modes](modes.md).
You need to sign in to each server separately.

## What the file contains

The file stores the browser check interval in seconds.
It lists the built-in harnesses detected on a machine or represented by a Studio account.
Version 1 supports Claude Code, Codex, Cursor, Antigravity and, since 2026-12-24, OpenCode.
Each active repository contributes its code on the source server and a flag indicating whether you tracked it by link.

The file omits repository names, branches, addresses, local paths, account details, credentials, permissions and custom text.
It contains no code, conversation history or session checkpoints.
Keep the original workspace and your repository backups until you have verified the new setup.

## How to download and review the file

1. On the source server, open **Settings** and select **Portable backup**.
2. Open **Look up repository codes on this server** to identify each repository before moving.
3. Select **Download backup** to save `studio-setup.json`. The download describes the current installation. It excludes reminders from earlier imports.
4. On the destination server, open the same page and select **Choose backup**.
5. Review the browser interval, harnesses and repository codes. Selecting **Cancel** discards the preview. The file stays in your browser until confirmation.
6. Select **Restore setup**. If a checklist already exists, review both lists before selecting **Replace checklist and restore**. A concurrent settings change requires another review.

Studio accepts files up to 64 kibibytes with up to 1,024 unique repository codes.
The browser rejects unknown fields, duplicate keys and unsupported values.
The server validates the submitted settings again.

## How to finish setup

The restore saves a checklist and the browser check interval on the destination server.
It grants no access and starts no work.
Existing accounts and repositories stay as they are.

Sign in again under **Harnesses**.
Use **Add repository** under **Machines** to link each local checkout.
A code can refer to different repositories on different servers.
Studio never matches or clones repositories from these codes.

When you finish, select **Clear checklist** and confirm removal.
This leaves your settings, accounts and folders in place.
