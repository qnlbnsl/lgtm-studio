# A local desktop and a dedicated server

On 2026-12-12, the owner chose a desktop that can run without Docker, PostgreSQL or OpenBao.
The same computer may host additional clients while keeping SQLite.
The owner also wants a separate server distribution based on Docker Compose.
This replaces the proposal to bundle database and vault daemons in the [December 8 desktop design](2026-12-08-snlm-desktop-app-design.md).
The implementation boundaries below are proposals for the leads to reconcile.

## Three ways to use the same application

| What the user chooses | Where the server runs | Where the state lives | What happens when the laptop stops |
| --- | --- | --- | --- |
| Use this computer | The app starts a local server and one client. | The local server owns SQLite and protected local secrets. | Studio resumes from local state on the next launch. |
| Add clients to this computer | The same local server accepts approved remote clients after the user enables access. | SQLite stays on the server computer. Clients never open its database file. | Other clients lose coordination until that server returns. |
| Use a dedicated server | A Compose stack runs on this computer or another host. | PostgreSQL stores records and OpenBao protects secrets. | A separate host can keep coordinating its connected clients. A stack on the laptop stops with the laptop. |

The [four deployment modes](../modes.md) still count clients and describe the server's location.
Adding a client changes the topology.
Changing the storage provider is a separate operation.
Connecting a window to an existing server leaves that server in charge of its own data.

## What the server must change

The current [startup sequence](../../src/server/internal/app/start.go#L258) requires PostgreSQL and acquires an exclusive server lock.
It [opens OpenBao and loads the signing identity](../../src/server/internal/app/start.go#L342).
The [health check](../../src/server/internal/app/start.go#L907) reads a vault probe.
The [identity loader](../../src/server/internal/vault/identity.go#L44) binds a saved public identity to a signing key.
Skipping one connection at startup would leave the other dependencies intact.

Propose one server program with two explicit configuration profiles.
The desktop selects local storage by default.
Compose selects PostgreSQL and OpenBao.
The startup code validates the requested combination before opening anything.
Existing installations keep their configured backend until an explicit migration succeeds.
A failed dedicated server must report the unavailable dependency and preserve its data.

### The first integration boundary

The first lead can isolate the current server dependencies before a complete SQLite port exists.
Make the dedicated profile select the existing implementations explicitly.
Use a test double to show that the local path never constructs an external provider.
If a required local provider is missing, stop with an explanation before opening the workspace.
That check proves selection only.
The app is ready for local use once real data, identity, enrollment and restart pass together on the embedded store.

Keep storage selection independent of whether the server accepts connections from other machines.
A second client should change only the reachable address, enrollment and machine permissions.
The website reads these choices from the server.
The desktop can start or reconnect to the local services. Closing a window leaves the services running.
The client must never infer which database to open from a count of machines.

### The runtime lead owns selection and local secrets

- Construct only the selected providers. Local startup, readiness, sign-in, enrollment, recovery and shutdown must make zero requests to OpenBao. Local mode must also work with no Docker socket or PostgreSQL settings.
- Provide protected local storage for the server identity, harness accounts, GitHub connections and other stored secrets. Preserve the existing separation between accounts. Decide how each platform protects and recovers the key before shipping.
- Keep secret values out of ordinary database fields, logs and release artifacts. If the local store is locked, tell the user which action needs it. Never replace the existing identity to get past a failed unlock.
- Give the website a description of available features and why any feature is unavailable. The server enforces the same limits. A remote client cannot change the server's storage by joining it.

### How local secrets could work

The choice of platform storage remains a proposal.
Give a local server a random encryption key and keep its protection separate from the database.
Store an encrypted record for each account and for the server identity.
Protect the key with [Keychain on macOS](https://developer.apple.com/documentation/security/keychain-services), [user-scoped data protection on Windows](https://learn.microsoft.com/en-us/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata) or a [Secret Service provider on Linux](https://specifications.freedesktop.org/secret-service-spec/latest/).
This protects the selected secret records.
The scope does not include encrypting every transcript or repository file.

The background server must be able to use this key independently of the window.
A client connected to another server keeps its own device identity locally.
It does not receive the server's storage key.
An ordinary relaunch should reuse the existing identity after the user's operating system session unlocks.
If the store is unavailable, explain how to unlock it and retry without creating a replacement identity or saving plaintext.

Test the same installation after closing the window, updating the signed app, restarting the service and logging out and back in.
Check a machine without a usable desktop secret store separately.
Before promising recovery on another computer, decide how to transfer the protected identity.
A database copy alone should be insufficient to recover secrets.
Distinguish restoring accounts from restoring chat history and explain when a new sign-in or client enrollment is required.

### The database lead owns SQLite behavior

The current [database layer](../../src/server/internal/store/pool.go#L162) uses PostgreSQL connections and transactions.
The [change writer](../../src/server/internal/store/feed.go#L245) orders updates under a database lock.
The [reader](../../src/server/internal/store/read_feed.go#L249) waits for database notifications.
Changing the database name in a flag cannot reproduce that behavior.

Start with one local database writer, durable change positions and a way to wake connected readers after commit.
Test a crash between saving a change and notifying the website.
A reconnecting browser must see the saved change once.
Check schema upgrades, concurrent client updates, job ownership, cancellation, backup and restoration on both stores.
Use the same server rules for account selection, approvals, chat state and test evidence.

## What keeps running after the window closes

On 2026-12-12, the owner confirmed that the server module is the lightweight background service on a computer hosting Studio.
In the local installation the server and client keep running after the last window closes, even with no other machines attached.
The local client continues to own agent processes and test jobs.
A computer that only supplies a client keeps that client running without starting a second server.
Reopening the window connects to the existing services.
Closing the window does not keep a sleeping or powered-off machine available.

Show one Studio icon in the macOS menu bar or the Windows notification area on a desktop running either role.
A headless deployment must also work without a desktop session.
Use the configured roles to name the icon, even while a connection is down.

| Desktop configuration | Proposed accessible name and menu heading |
| --- | --- |
| Single node | `lgtm-studio` |
| Multi node, hosting the server only | `lgtm-studio · Server` |
| Multi node, running the client only | `lgtm-studio · Client` |
| Multi node, running both roles | `lgtm-studio · Server + Client` |

Offer a way to reopen Studio and an explicit Quit action.
Before quitting, identify running work and warn if other machines depend on this server.
Let the user cancel or stop the work and quit.
Keep the server reachable until the local client has sent its final status.
Quit stops only the local components managed by this installation.
Disconnecting a client must leave its remote server and other clients running.

On both desktop platforms, close the last window during a turn, verify that the turn progresses and reopen the same thread.
Check that reopening creates no duplicate client, server or icon.
Repeat on a client-only computer and on a host with a remote client attached.
Verify that cancelling Quit leaves the work alone and that confirmed Quit reports the interruption.
Starting at system boot or login is a separate decision.

## What the desktop and client each start

The app starts the local server and local client, waits for readiness and opens the bundled website.
The desktop also needs a native way to serve the editor assets that currently come from a [separate image](../../src/client/electron/README.md).
A clean install should open without a source checkout, a compiler or a container engine.
Optional harness downloads and provider authorization can still require a network connection.

The client owns repository access, agents and isolated test jobs.
It uses the same server connection on the laptop and on another machine.
It never needs direct database or vault access.
On a lost connection it should report the loss, stop accepting new work and reconcile existing work with the same server before accepting new assignments.
The leads need to decide how long an already running job may continue offline.

## What Add client does

1. From Machines, ask whether this computer or another computer will host the server.
2. For this computer, offer to keep the current local installation or set up the dedicated stack. Explain the availability of each choice. Check for Docker only when the user chooses the stack.
3. For another computer, allow connection to an existing server or show the server setup guide. Until a hosted setup page exists, use the versioned instructions supplied with the server release. The proposed installer should explain any system changes before installing Docker.
4. Confirm a reachable server address before offering enrollment. The existing [address selection](../../src/server/internal/machines/tokens.go#L123) and [client installer](../../deploy/install-runner.sh) are starting points.
5. Offer one installation command for the chosen platform. Use a versioned download of the actual installer and a short-lived, single-use enrollment invitation. Keep the invitation out of public downloads and diagnostic output. The user approves the new client on the website.

A local installation starts with access limited to this computer.
Adding a client should not silently expose the website to the entire network.
A change of server must distinguish connecting to a separate workspace from moving the current workspace.
For a move, stop new writes, take a recoverable backup, transfer records and protected material, verify identity and counts, then switch clients.
If verification fails, preserve the original installation and prevent two servers from accepting writes for the same workspace.

## What a release must contain

The owner asked for a manually started GitHub Actions workflow using `workflow_dispatch`.
The build host should coordinate one selected revision.
The workflow should assemble and verify every required artifact before publishing a versioned GitHub Release and marking it latest.
A failed build leaves the previous latest release available.

| Download | What to verify |
| --- | --- |
| macOS disk image (`.dmg`) | The user can install the application bundle (`.app`), launch it, reopen saved state and upgrade it. Validate signing and notarization on macOS. |
| Windows executable (`.exe`) | The installer and the local client both work on Windows. The current [fallback sandbox](../../src/runner/internal/sandbox/sandbox_other.go) reports missing isolation there. Verify an actual agent and a test job before claiming support. |
| Linux desktop download | AppImage is a proposal. Verify installation, desktop launch, isolation and upgrade on a clean supported distribution. |
| Dedicated server bundle | Supply a Compose file with versioned, prebuilt images, configuration instructions, client downloads, backup and upgrade steps. Start it without a source checkout. |

The [current client installer](../../deploy/install-runner.sh) lists Linux on two processor architectures and macOS on Apple silicon.
Windows support needs a client installation and isolation path of its own.

Cross-compile portable components on the build host where supported.
Use a target machine for platform-specific packaging, signing and launch checks when needed.
Publish checksums and identify the source revision and supported processor architectures.
Keep the release command separate from tests that run inside Studio.

## Where distributed work ends and multiple servers begin

One server can dispatch work to many development and test clients.
The current [exclusive server lock](../../src/server/internal/app/start.go#L275) admits one active coordinator for a database.
The first dedicated package keeps that rule.
Operators can place services on separate machines and manage their own networks and backups.

Several active coordinators behind a load balancer require a separate design.
It must define which server owns each client connection and job, how a replacement rejects old writes and how a browser resumes a live feed.
Verify that losing a server during a turn or test cannot create duplicate work before claiming that capability.
