# How the desktop starts the local server

On 2026-12-12, the owner chose SQLite for a new desktop installation.
The storage profile stays fixed when the number of runners changes.

In [single node local mode](../../docs/modes.md), the desktop runs the server and runner on one computer.
In multi node local mode, approved runners can connect to the same server through a separately enabled machine listener.
Only the server computer opens the database and the protected secrets.
In single node remote mode and multi node remote mode, the desktop connects to the selected server.
It starts no local copy of that workspace.

## How the launcher selects storage

Run `lgtm-server` without arguments.
The dedicated profile is the default, including when `LGTM_SERVER_PROFILE` is absent.
It uses PostgreSQL and OpenBao.
An unavailable dependency stops startup.
An existing dedicated installation needs an explicit migration to change storage.

For the local profile, pass these settings to the server process.

| Setting | Purpose |
|---|---|
| `LGTM_SERVER_PROFILE=local` | The server uses SQLite and the current user's protected key. |
| `LGTM_DATA_FOLDER` | Use an absolute path to a private folder for this server alone. The folder must be empty or absent at first launch. |
| `LGTM_LISTEN_ADDR` | Use a literal loopback address and the port reserved for the server. |
| `LGTM_PUBLIC_URL` | Use the loopback origin of the desktop website. Its port may differ from the machine listener. |
| `LGTM_WEB_PASSWORD` | Supply the same protected, randomly generated password on subsequent launches. Changing it revokes existing browser sessions. |
| `LGTM_STOP_ON_STDIN_EOF=true` | Closing the parent pipe sends an end-of-file signal that starts a graceful shutdown. |

Leave the dedicated database, vault and private stack settings unset.
Keep the password out of command arguments and the runner environment.
Wait for the child to log `link_signing_key_loaded`.
Then check that a request to `/healthz` returns status 204.
The local health check authenticates the protected identity with the key held by the running server.
It returns status 503 if the identity becomes unreadable.

Run `lgtm-server join-token --hosts-server` with the same local profile, folder and addresses after startup.
This command needs no website password.
Pipe its single line of output directly into the runner enrollment command.
The invitation names the machine listener and expires in 15 minutes.
It works once.
Approval remains a separate step.

Closing the window leaves the services running.
On explicit quit, keep the server pipe open until the runner has reported its final state.
A server restart requested in Settings exits with status 75 after shutdown.

## What protects the identity and accounts

The server stores a public signing key fingerprint in `studio.sqlite`.
The `secrets` folder holds the encrypted signing seed and separate authenticated records for named credentials.
Each record's name determines its encryption key and its opaque filename.
Protection covers the stored credentials and signing seed.
Transcripts, repository files and ordinary database rows remain outside that protection.

| System | How to unlock the server |
|---|---|
| macOS | Unlock the original user's login Keychain. Studio uses the system security tool. |
| Windows | Sign in with the original user profile on the server computer. The Windows Data Protection Application Programming Interface protects the key file for that user. |
| Linux | Install the Secret Service command `/usr/bin/secret-tool` and unlock the original user's desktop keyring. |

The server keeps the unlocked key in memory until shutdown.
Reopening the desktop window does not require a new key.
Starting the service before user login is outside this profile.

## What to do if startup refuses the key

Unlock the original account and retry.
If the protected files are missing or the fingerprint differs, preserve the workspace and restore the matching files with their original operating system protection.
The server refuses to replace an established identity.
A database copy alone cannot restore account credentials or authenticate the original server to enrolled runners.
There is no supported transfer of the master key to another device.
A replacement workspace requires new account sign-ins and runner enrollment.

If the first launch stops before the operating system saves the key, reopen Studio.
Setup retries only when the key provider reports a missing key, SQLite has no signing fingerprint, and the temporary identity is the only file in the secrets folder.
If the key was saved, the server verifies the original temporary identity before using it.
A locked key store or damaged file stops setup.
Preserve the workspace if the error persists.
