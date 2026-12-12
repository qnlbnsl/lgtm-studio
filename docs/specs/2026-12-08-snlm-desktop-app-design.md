# The SNLM desktop app and debug log shipping

This document designs one install that runs LGTM Studio on one computer.
The first implementation stage ships debug logs from today's development app to a collector.
The later stages package the website, server, client, and their dependencies together.
This document changes no product code.

## Which decisions changed on 2026-12-12

The [current desktop and server design](2026-12-12-desktop-and-server.md) supersedes the storage and packaging proposals below.
The desktop target uses SQLite and protected local secrets, including when this computer accepts additional clients.
Keep PostgreSQL and OpenBao in the dedicated Compose package.
The native database and vault inventory, startup sequence and acceptance tests below record the earlier proposal.
The [current development launcher](../../src/desktop/README.md) still uses Compose.

## Decisions recorded on 2026-12-08

The owner decided on 2026-12-08 that Studio has four modes: SNLM, MNLM, SNRM, and MNRM.
SNLM means single node, local mode.
Its server, client, and window run on one computer.
The glossary being written separately owns the expansions and definitions of the other three names.
This design uses those names without redefining them.

The owner decided on 2026-12-08 to build an Electron app that contains the complete SNLM installation.
Installing the app must remove the need to start a separate stack.
The existing development app in `src/desktop/` is its starting point.

The owner decided on 2026-12-08 that debug mode ships diagnostics from every component that emits logs to a configured address and port.
A small collector on the build server receives the records and writes files that a coordinator can read.
Shipping starts off.
The person using the app turns it on for one launch through a command-line flag.

The owner decided on 2026-12-08, in the second round, that debug mode is a per-launch command-line flag.
The flag supplies the collector address and port.
An ordinary launch ships nothing.
There is no remembered consent or in-app switch.
The app displays the flag's state throughout that launch.

The owner decided on 2026-12-08, in the second round, to ship each component's normal log output in full.
Secret redaction remains in place through the existing secret matchers.
Unknown messages retain their diagnostic text.
The development shipping code is temporary.
Each side keeps it in an isolated module that can be removed easily.

The choices below are design recommendations dated 2026-12-08.
They are separate from the owner's recorded decisions.

## What the source establishes today

The following findings are by reading the cited source at revision `b5b54b5d`.
They describe the starting point rather than completed SNLM functionality.

| Finding | Evidence |
|---|---|
| The desktop app loads a Vite development website and reads a password file. | [1], [2]. |
| The desktop window already isolates page code from Node and restricts navigation. | [2]. |
| The server configuration requires PostgreSQL and an OpenBao credential. | [3]. |
| The store uses PostgreSQL transactions, advisory locks, and notifications. | [4], [5], [6]. |
| OpenBao stores the link signing key and named secrets. | [7], [8]. |
| PostgreSQL pins the public identity of the signing key. | [9]. |
| The deployed OpenBao uses a separate database in the PostgreSQL cluster and a static seal. | [10], [11]. |
| The client has distinct sandbox homes and harness homes for agents. | [12], [13]. |
| The client captures harness sign-in in a pseudo-terminal and screens its output. | [14]. |
| The client verifies pinned adapter assets before launching them. | [15], [16]. |
| Issue 2112 provides a reusable picker that browses the selected client machine. | [17], [18]. |
| The platform fallback has no working Windows sandbox. | [19]. |

A confirmed live search of the fetched `origin/dev` on 2026-12-08 found no issue 2120 entry in either issue file.
The fetched revision was also `b5b54b5d`.
The assignment identifies issue 2120 as terminal-capture work.
This design treats that description as a dependency supplied by the assignment.
An implementer must inspect its actual change before integrating the local sign-in terminal.

The desktop README promises a future local-secret sign-in [1].
The current server configuration still takes `LGTM_WEB_PASSWORD` [3].
The local-secret lifecycle below is proposed work.

## The earlier proposal bundled native services

Bundle native PostgreSQL and OpenBao executables with the Electron app.
Keep OpenBao's encrypted storage in its own database in the bundled PostgreSQL cluster.
Run each service as an unprivileged child of the app's supervisor.
The native services use the persistent guardians defined under crash recovery.
The installed product needs neither Docker nor a separately installed Node runtime.

| Approach | Benefit | Cost | Recommendation |
|---|---|---|---|
| Bundle PostgreSQL and OpenBao as native processes. | The existing server keeps its storage and vault semantics. | The installer grows and the app must supervise both services. | Use this approach. |
| Replace PostgreSQL with an embedded store. | A database daemon could disappear. | The transaction, lock, feed, migration, and domain queries need a separate port. | Defer this approach. |
| Replace OpenBao with an operating-system secret store. | A vault daemon could disappear. | Versioned secrets, application-role authentication, and signing-key continuity need a new implementation. | Use the system store only to protect bootstrap material. |
| Bundle a container runtime. | The existing deployment recipes could run with fewer changes. | A virtual machine and privileged runtime become part of a personal install. | Keep containers for development and server installations. |
| Require externally managed dependencies. | The installer becomes smaller. | First run still depends on a separate stack. | Do not use this approach for SNLM. |

The store is more than a portable query interface.
Its migrations and exclusive server lock depend on PostgreSQL [4], [5].
The change reader uses PostgreSQL notifications [6].
Replacing the store would therefore expand this packaging task into another server implementation.

OpenBao's PostgreSQL backend persists the encrypted vault in PostgreSQL [26].
Keeping that backend also follows the deployed configuration [10].
Use the dependency versions pinned by the tested desktop release manifest.
The current deployment pins PostgreSQL 16.16 and OpenBao 2.7.3 [11].
Those are starting compatibility targets rather than a promise to ship outdated patches.

### The process inventory

| Process or resource | Responsibility | Starts after |
|---|---|---|
| The Electron main process. | It owns the window, launch flags, system credential access, and the supervisor lifecycle. | The single-instance lock. |
| A small Go desktop supervisor. | It owns child processes, readiness, private control pipes, and shutdown. | The main process unlocks the installation. |
| PostgreSQL. | It stores the application database and the separate vault database. | The supervisor validates the data folder. |
| OpenBao. | It provides the signing key and named secrets. | PostgreSQL answers an authenticated query. |
| The Go server. | It serves the built website and the existing contract services. | The vault is active and its application credential works. |
| The Go client. | It enrolls the local machine and runs its agents. | The server reports readiness. |
| Harness adapters, guards, and keepers. | They run the existing agent lifecycle. | The client has usable harnesses and sign-ins. |
| The packaged design editor and its tools. | They preserve the Design screen without an external editor service. | Their dependencies have been verified. |
| The Go debug forwarder. | It redacts and ships normal log output for the current debug launch. | The main process validates the launch flag. |

The server must gain a static-asset handler for the built website.
Requests for contract services keep their existing routing and origin checks.
The static handler must not turn an unknown service request into a Hypertext Markup Language (HTML) response.

The Compose stack also includes OpenPencil and its tool adapter [11], [20].
Package its existing static build, runtime dependencies, and a pinned native Bun executable.
The existing deployment entry point fixes a port and starts a system Caddy executable with a deployment-specific configuration [37].
It is not the native desktop entry point.
Add a separate `src/desktop/editor-native.mjs` entry point during stage 3.
Reuse the adapter's request handler and verified tool definitions without importing the deployment entry point's startup code.
The supervisor supplies an explicit literal loopback hostname and a dynamically allocated adapter port.
The entry point rejects a non-loopback hostname.
It reports its bound port and readiness through the private control pipe.
An occupied candidate port triggers bounded reallocation before the origin is published.
It never falls back to a wildcard bind or a fixed deployment port.

Serve the packaged editor assets through a separate loopback static listener in the Go supervisor.
Resolve its asset root from the signed bundle rather than the working directory.
The static listener serves only verified editor assets with their required content types and security headers.
It rejects path traversal and directory listings.
It has no dependency on Caddy or a system configuration file.
The server's guarded display gateway uses the two reported origins for assets and tool calls.
Preserve the server's guarded document-save and display boundaries.
The release must verify the native dependencies on Apple silicon.
An editor failure should disable Design with a recovery message while other screens remain usable.
The first complete SNLM release includes the editor.

PostgreSQL, OpenBao, and the editor run outside the agents' sandbox.
Their credentials and data folders must remain outside every agent's allowed paths.
The supervisor is lifecycle infrastructure rather than a second store of product state.
The website continues to learn product state through the server contract.

## Data survives app replacement

Use the operating system's per-user application-data location.
Call its installation-specific Studio directory `DATA` in this document.
On macOS, it is the `LGTM Studio` directory under the user's Library application-support location.
On Linux, it is under the user's configured application-data directory.
On Windows, it is under the user's local application-data directory.
The installer never places mutable state inside the application bundle.

| Relative location | Contents | Retention |
|---|---|---|
| `DATA/install.json` | The installation identifier, data-format versions, and release metadata. | It survives updates. |
| `DATA/postgres/16/` | The complete PostgreSQL cluster. | It survives updates and includes both databases. |
| `DATA/server/` | Server-owned files, workflows, and protected application-role credentials. | It is backed up with the databases. |
| `DATA/client/` | The machine key, identity, local database, harness homes, and keeper state. | It survives updates. |
| `DATA/runtime/` | Control sockets, short-lived credentials, and process ownership records. | It is regenerated after ownership checks. |
| `DATA/tools/` | Verified, versioned harness and adapter installations. | It is a replaceable cache. |
| `DATA/logs/` | Bounded, sanitized local diagnostics. | It follows the debug retention policy. |
| `DATA/backups/` | Encrypted recovery archives. | It retains the last three successful automatic backups. |

Directories holding private state use owner-only permissions.
Secret files use owner-only read and write permissions.
The Windows implementation must use equivalent access control lists.
Reject symlinks and unsafe parent ownership before creating credentials.
These rules preserve the client and vault checks already in the source [7], [21].

The app uses its own `LGTM_CLIENT_STATE_DIR`.
It does not silently claim a client state directory belonging to an existing service.
Repositories stay in locations chosen by the person.
The current new-install default is the `projects` directory under the user's home [22].
Keep that default for SNLM.
Show the resolved location in first run before creating a clone.
Agent clones and worktrees remain under the client's existing repository layout.
The server holds their metadata rather than their working files.

### Vault bootstrap and recovery material

Protect the static-seal key through the operating system's credential store.
The Electron main process unlocks it only for a supervised vault start.
On macOS, use the app's Keychain-backed storage.
Electron documents the platform differences of its protected storage [27].
Refuse a Linux plaintext fallback.
When no secure credential store is available, ask for a passphrase to unlock an encrypted bootstrap envelope.
Store no passphrase beside that envelope.

OpenBao supports a file-provided static seal [28].
Materialize its key only in an owner-only runtime file for the vault's lifetime.
Remove the file after the vault stops.
Never put the key in a command argument or an inherited agent environment.
This protects stored bootstrap material while acknowledging that the running vault needs the key.
The app does not promise isolation from a compromised account that owns the processes.

Initialize the vault once through a resumable bootstrap state machine.
Create the existing key-value mount, application role, and server policy.
Preserve the current application-role privilege boundaries [7], [10].
Store recovery material in the encrypted bootstrap envelope.
Keep administrative material away from the server process.
Temporary root authority exists only for a specific bootstrap or maintenance operation.
An incomplete initialization requires recovery rather than a second initialization.
Port the deployment bootstrap's safety properties into Go rather than running its Linux-specific shell script on macOS [10].

The public signing-key pin and the vault's private key form one identity [9].
A missing established key must stop startup.
The app must never repair that condition by silently creating a new identity.

### Backups, restore, and database upgrades

Provide a Back Up action before the first automatic update is offered.
It pauses new work and asks the client to reach a recoverable stop.
It stops the server and vault before taking the backup.
It then shuts down PostgreSQL cleanly.
Copy the whole stopped cluster and the server files into an encrypted recovery archive.
Include the encrypted bootstrap envelope and its recovery metadata.
Include a consistent copy of the stopped client's state.
Mark repository working trees as outside the archive.
Show that exclusion before the person relies on the backup.

PostgreSQL requires a complete, consistent cluster for this file-based backup [29].
Use a passphrase-protected archive that can be unlocked on a different computer.
The local Keychain wrapping alone is insufficient for a portable restore.
Keep the recovery passphrase outside the archive.
Verify the archive's checksums before recording success.
Offer an additional destination outside `DATA` because local automatic backups do not survive a lost disk.
Never delete the last verified backup to make room for an update.
If space is insufficient, leave the installed version usable and explain the required space.

Restore into a fresh staging directory while the existing installation is stopped.
Validate the archive manifest and the signing-key pin before switching the active data directory.
Invalidate restored website sessions.
Reconcile client identity before enabling agent starts.
An older client event journal must not replay against a newer server database.
An inconsistent server and client restore requires explicit re-enrollment.
Preserve the previous installation until the restored installation passes readiness.

A PostgreSQL minor update uses the tested replacement binaries after a clean stop and backup.
A major update creates a new cluster beside the old cluster.
Use a logical export and restore of both databases under one quiesced installation.
PostgreSQL documents dump and restore as a major-version upgrade method [30].
Validate the new cluster before changing the active pointer.
Keep the old cluster and the matching old app until the migration is accepted.
Do not attempt to run an old binary against a migrated cluster.
OpenBao format changes receive the same backup and restore rehearsal.
Schema rollback means restoring a matching backup with its matching binaries.

## Startup and shutdown have one owner

The main process holds the desktop single-instance lock.
The supervisor also locks `DATA` independently.
A second launch focuses the existing window.
It must not start another database or client.

Use private inherited control pipes between the main process and supervisor.
Add the typed control messages under `src/contracts/proto/lgtm/desktop/v1/` during implementation.
Messages include a protocol revision and a random launch identifier.
The readiness reply distinguishes a bound listener from a healthy service.
Never discover credentials or ports by scraping human-readable logs.

### Startup order and health

1. The main process validates the release manifest and unlocks bootstrap material.
2. The supervisor validates ownership, obtains the data lock, and checks for previously owned processes.
3. On a fresh install, the supervisor initializes the cluster and separate application and vault roles.
4. PostgreSQL starts with loopback listeners and authenticated local access.
5. An authenticated query confirms each required database and role.
6. OpenBao starts and completes initialization or automatic unsealing.
7. A vault probe confirms an active vault and a working server application-role credential.
8. The server acquires its existing database instance lock and completes migrations and reconciliation [23].
9. The server reports its bound origin and local-secret bootstrap through the private control channel.
10. The supervisor verifies the existing `/healthz` response and the release compatibility fields.
11. The local client joins once through the existing machine enrollment protocol.
12. The server confirms that the expected local machine is online.
13. The main process signs the window in and opens the product screen.

The startup screen names the stage that is running.
It offers Retry and Open diagnostics when a stage fails.
It never leaves a blank renderer while a database initializes.
Allow ten minutes for first initialization and migration.
Respect the server's existing five-minute migration budget [23].
Ordinary child readiness has a sixty-second budget unless a measured platform requirement changes it.

Use a scoped, short-lived join token for the local machine.
Send it through private process input.
The client keeps its normal machine key and pinned server identity after enrollment.
An existing local machine reconnects instead of creating another machine row.
No privileged database insertion may bypass enrollment proof.

### Ports and origins

Every SNLM listener binds only to literal loopback addresses.
Keep `LGTM_ALLOW_PRIVATE_STACK` false.
The debug collector's remote destination is the explicit exception described below.

Choose available ports dynamically instead of inheriting the Compose display-port defaults.
The supervisor retries a bounded allocation race for executables that cannot inherit a bound socket.
A failed bind never causes a wildcard fallback.
For the Go server, pass or retain the bound listener and report its actual port.
The static website and contract services share that server origin.
The vault and database use separate ports.
Preview frames and the editor use separate origins with no desktop privileges.
Allocate display ports before publishing their configuration.
Keep them stable during one app launch.

Use plain Hypertext Transfer Protocol (HTTP) only on literal loopback for local service traffic.
Use the server's existing loopback cookie policy and exact-origin checks [24].
The window uses an in-memory session partition for its installation.
Only its main frame gets the narrow desktop bridge.
External links open through the existing browser policy [2].
Preview frames receive neither the bridge nor the local sign-in secret.
Block arbitrary top-level navigation into a preview origin.
Cookies are scoped to a host rather than a port.
Keep the display gateway's existing removal of Studio cookies and refusal of protected cookie writes [35].
Direct editor listeners must not receive the window's session cookies.
Load editor content through the guarded display gateway.

The app supports one local installation per user in the first release.
Future profiles must use different data locks and session partitions.
Loopback binding is an exposure boundary rather than authentication.
Database passwords, vault credentials, and the website session remain necessary.

### The window uses the server's local secret

Add an explicit local-desktop server mode.
It requires a private bootstrap descriptor from the supervisor.
It refuses a non-loopback listener.
It is mutually exclusive with the configured web password.

In that mode, the server generates a random 256-bit local secret on every server start.
It sends that secret only through the private bootstrap channel.
The secret acts as the transient credential for the existing session sign-in operation [25].
The main process performs the origin-checked request and installs the returned host-only, HTTP-only cookie in the window's session partition.
The page receives neither the secret nor the cookie value.
This removes the person's password file from packaged SNLM.
The implementation must add this server behavior before removing the development password path.

Keep bootstrap messages separate from stdout and diagnostic streams.
Rotate the secret after a server restart.
Reissue the window session only after the replacement server proves the same installation identity.
Register the secret and cookie with redaction before any request can be logged.
Sign Out clears the session and suspends automatic sign-in until the person chooses Reopen Studio.
Reloading a signed-out page must not undo Sign Out.

### Crashes, sleep, and shutdown

Probe service readiness every five seconds while the app is active.
Suspend failure timers during system sleep.
On wake, reconcile the existing processes before starting replacements.

A renderer crash recreates its window without restarting healthy services.
A server crash restarts only the server after its prerequisites pass.
A client crash reconnects to existing keepers through the current recovery path.
It must not launch replacement agents before that reconciliation completes.
A vault failure pauses work that needs secrets.
A database failure stops dependent services before PostgreSQL recovery.

Retry an unexpected child exit after one, two, four, eight, and sixteen seconds.
After five failures within five minutes, stop that component's automatic restart.
Show its fixed failure reason and a Retry action.
Reset the failure count after ten healthy minutes.
Migration failures, identity mismatches, and corrupted state require repair rather than a restart loop.

The supervisor checks Studio-controlled processes using a launch nonce, executable identity, and a live control handshake.
A reused process identifier is insufficient evidence of ownership.
On a main-process crash, the supervisor's parent pipe closes.
It then performs the same bounded shutdown as Quit.
Native PostgreSQL and OpenBao do not implement that handshake.
Stage 3 therefore adds a persistent Go service guardian for each native service.
The guardian is a mode of the bundled supervisor executable.
It remains alive when the supervising process dies.

Each guardian holds an exclusive service lock for its child's entire lifetime.
It owns the child's standard streams and retains its parent-child relationship.
Before starting the child, it durably records the installation identifier, generation nonce, executable digest, and canonical data or configuration path.
It then records the child's operating-system process identifier and start time.
The guardian exposes an owner-only local control socket with a random control credential in an owner-only runtime file.
Its challenge-response handshake proves possession of that credential and binds the reply to the installation and generation.
The native child receives no invented control protocol.

After supervisor death, a replacement first takes the installation lock.
It authenticates each surviving guardian and checks the recorded executable identity and operating-system process start time.
It can then adopt the guardian or request a clean service stop.
The guardian allows thirty seconds for authenticated reattachment after losing its supervisor pipe.
Without reattachment, it stops and reaps its native child before releasing the service lock.
Recovery waits for that bounded shutdown instead of starting another service beside it.

For PostgreSQL, the guardian cross-checks the canonical cluster directory and `postmaster.pid` against the child's process identity.
It uses the bundled `pg_ctl` with that data directory for status and a fast, thirty-second clean stop [38].
For OpenBao, the guardian verifies its directly owned child against the recorded executable and unique configuration path.
It sends the normal termination signal to that child and waits up to fifteen seconds for exit.
Only a still-verified child may receive a forced stop after the budget expires.
The vault's runtime seal file stays present until that child exits.
Neither a health response nor a reused port proves ownership.

An uncertain owner blocks a second stack with a named repair state after a ninety-second recovery budget.
It does not leave startup waiting indefinitely.
The recovery screen identifies the service whose identity could not be proved.
Never remove a live guardian's lock or signal an unrelated process to escape that state.

The [December 12 lifecycle decision](2026-12-12-desktop-and-server.md#what-keeps-running-after-the-window-closes) applies to macOS and Windows.
Closing the last window leaves the background services and work running.
The following shutdown sequence describes the earlier native service proposal.
Quit names the number of active agents and offers Cancel or Stop and quit.
An update uses the same stop path.
First stop new starts and cancel sign-in attempts.
Then stop agents and their keepers through the client while the server is reachable.
Allow up to two minutes for a recoverable agent stop.
Stop the client after its final reports are durable.
Drain the server for its existing five-second request budget [23].
Stop the editor, then the vault, then PostgreSQL.
Give PostgreSQL thirty seconds for a clean shutdown.
Flush diagnostics for at most two seconds before closing the debug forwarder.

If an owned process will not exit, offer Force quit with the recovery consequence stated.
An operating-system logout uses the same sequence within the remaining system deadline.
Never signal an unverified process tree.
Never delete a database lock file as a substitute for proving that its owner stopped.

## First run uses the one local machine

The first screen says that Studio runs on this computer.
It shows local initialization progress before account setup.
The person's machine needs no address, enrollment code, or machine choice.
The local client still has a normal machine identity internally.

After initialization, show harness readiness, sign-in, and repository selection.
Keep the existing guided first-run stages where they apply.
Show a missing harness as an install task rather than a missing machine.
Provide a visible installation action with download progress and cancellation.
The app installs verified, pinned harness bundles into its private tools cache.
It does not execute a shell installer copied from a website.

Preserve the current adapter digest and executable-identity checks [15].
Bundle the required runtime for each adapter rather than relying on the graphical app's search path.
Codex currently needs its pinned Node runtime and companion programs [16].
An installed harness in the person's own home does not imply a usable Studio sign-in.
The readiness screen must preserve the distinction recorded by issue 2118 [17].

Install harnesses when selected rather than putting all large harness downloads in the first installer.
The base install still contains everything required to run Studio itself.
State clearly when a first harness installation needs network access.
An offline app can browse existing local state and use already installed harnesses.
Redistribution rights and upstream signature requirements must be checked for each bundled harness.

Keep separate persistent harness homes for each agent [13].
Keep the separate sandbox home and per-start temporary folder [12].
Never give an agent the person's real home as its writable home.
Never infer permission to import a personal sign-in from the fact that the app is local.

On macOS, run the existing Seatbelt probe before enabling starts.
On Linux, install the pinned bubblewrap and network helper when required, then run the existing probe.
SNLM must preserve isolation from the local server, vault, and database.
A failed probe blocks agent starts and gives the person a repair action.
The app must never silently reduce isolation to make first run succeed.

Reuse issue 2112's picker in the folder, clone destination, and add-repository flows [17], [18].
Supply the installation's local machine identifier without rendering a selector.
Keep breadcrumbs, Up, hidden-folder control, typed navigation, and repository markers.
Keep the existing disconnected and truncated-list messages.
If the local client is restarting, show that state instead of offering an empty machine list.
Adding a folder still requires the person to choose which repositories Studio may use.

## Harness sign-in opens a local terminal

Keep the server as the owner of the sign-in attempt and its result.
Keep the client as the owner of the harness process and credential capture.
The client already creates a pseudo-terminal and stores captured credentials through the normal sign-in operation [14].

In SNLM, let the app open a dedicated local sign-in window attached directly to that client-owned pseudo-terminal.
Use the same capture and masking implementation as the website relay.
Do not launch a second login program in the person's normal terminal.
That would separate the sign-in from Studio's managed home and token capture.

Add a single-use, attempt-scoped local attachment capability through the desktop control contract.
It expires with the existing attempt deadline.
It authorizes terminal input and size changes for that attempt only.
The local transport uses a private socket with owner checks.
The ordinary website continues to receive attempt status through the server.
Only one terminal attachment may own input at a time.
Cancelling either view ends the same attempt.

The harness's browser sign-in link opens locally through the existing external-link policy.
An unsupported local attachment falls back to the website's existing relay with an explicit explanation.
MNLM retains the relay when the harness runs on another machine.
Issue 2120's capture change must be reconciled with this shared code before local attachment is added.
The local presentation does not create a new credential-storage policy.
Sign-in keystrokes are not an additional log source.
Sign-in output that already enters normal logs follows the same full-output policy as other components.
The existing token scanner and registered-secret matchers mask captured credentials before that output enters shipping queues.

## Debug shipping works before packaged SNLM

Build the collector and forwarder as small Go programs in this repository.
Use the root Go module.
Proposed entry points are `src/debuglog/cmd/lgtm-log-collector/` and `src/debuglog/cmd/lgtm-log-forwarder/`.
Place their wire messages under `src/contracts/proto/lgtm/debug/v1/`.
Generate the Go and TypeScript definitions from that contract.
This design creates none of those implementation files yet.

The forwarder is a local helper launched by Electron.
It receives diagnostics over private pipes or authenticated local sockets.
It is the only process that needs collector authentication material.
It sends all components' records to the one destination supplied for that launch.
The collector has no dependency on the Studio server, PostgreSQL, OpenBao, or machine enrollment.

### A launch flag enables shipping for that process lifetime

Accept `--debug=<collector-host>:<collector-port>` at the desktop command line.
The placeholder names in this syntax are not a deployment address.
Support bracketed Internet Protocol version 6 literals when parsing the destination.
A proposed `npm run start-debug -- --debug=<collector-host>:<collector-port>` script passes the same flag to Electron.
A bare `--debug` is valid only when that invocation also supplies explicit destination arguments.
Reject duplicate flags, an empty host, an invalid port, and destination strings containing credentials, paths, or queries.
Resolve the host and apply the destination policy before opening any collector connection.
Run destination resolution and helper setup asynchronously so the product window does not wait for them.
Validate the certificate pin and credential reference before starting the forwarder.
An invalid configuration leaves the product usable with Debug unavailable and a named error.
It opens no collector connection.

An invocation without the flag does not start a forwarder or install output capture hooks.
It performs no collector name resolution or network request.
Neither an environment variable nor a stored destination enables shipping.
Provision the collector credential in an owner-only local file for development.
Pass its reference and the collector certificate pin through launch arguments or development environment variables.
Never put the credential value in a command argument.
These supporting values do nothing without the debug flag.
Protected-storage provisioning can follow with packaged SNLM.

The debug flag is the complete activation action for that launch.
There is no Settings entry, remembered enablement, Start action, or Stop switch.
Changing the destination or disabling shipping requires quitting and relaunching with different arguments.
A second invocation must not alter the running instance's debug state.
The existing instance reports that a relaunch is required.

The window title or a persistent status strip always displays Debug off or Debug on with the destination.
The active indicator distinguishes Connecting, Connected, Reconnecting, Dropping records, and Unavailable.
It shows buffered bytes and cumulative dropped fragment and byte counts.
An invalid flag displays Debug unavailable rather than Debug off.
This display remains visible after page reload and renderer recovery.

The main process creates one random debug session identifier for each debug launch.
The session contains no user name, host name, repository name, or account identifier.
Child restarts keep that session and receive a fresh process identifier.
An app restart creates a new session.

The app passes one immutable debug configuration and its generation to every Studio-owned child.
The configuration includes the selected destination address and port, the debug session, and a local forwarding handle.
Later process producers acknowledge their launch configuration over their control channels.
On quit, the main process revokes the generation and rejects stale writes.
The website receives only a display flag for the desktop launch.
The main process supplies that value as a dedicated query parameter on the website's launch URL.
That value cannot activate main-process capture or authorize a collector connection.
The renderer receives no collector credential or general network bridge.

Harnesses and agents are observed at Studio's capture boundary.
Their adapter or keeper sends records on their behalf.
They receive no collector credential or permission to reach local services.
The client strips Studio debug variables from the untrusted agent environment.
This preserves the existing sandbox network policy.

### The temporary modules have explicit removal boundaries

Keep Electron's flag parsing, output observation, helper lifecycle, and status display in `src/desktop/debug-shipping.mjs`.
Keep the website's debug-only error hooks in `src/frontend/src/debug-shipping.ts`.
Each entry point has one installation call that returns a disposer.
The website installation call returns a no-op disposer when the desktop debug display flag is absent.
The desktop installs its module before opening the first website page.
The website installs its module before other application modules run.
Keep the Go collector, forwarder, and debug-only tests under `src/debuglog/`.
The debug contract stays in its own `debug/v1` namespace.

The website module preserves complete error messages and stacks in console output.
The Electron module observes that console output through the window's main-process console events [39].
It also observes ordinary console messages without requiring catalogue identifiers.
The website module does not open a collector connection or add a privileged preload bridge in stage 1.
Native window status is sufficient for the stage 1 flag indicator.
Later multi-process coverage can add narrowly typed diagnostic control messages.

Removing the two modules, their installation calls, and the debug launch script restores the ordinary development app.
Removing `src/debuglog/` and the debug contract then removes the shipping service.
No product behavior may depend on a debug acknowledgement, collector availability, or the forwarder.
Do not spread transport calls through screen components, authentication handlers, or domain logic.
The existing secret matcher remains production code if it is moved into a reusable package.

### The records and transport are deliberately small

Use HTTP with Transport Layer Security (TLS) for the remote uplink.
Use `POST /v1/records` with a bounded batch body.
The body is newline-delimited JavaScript Object Notation (JSON).
Each line follows the Protocol Buffers JSON representation of `DebugRecord`.
HTTP frames the batch.
A newline frames each record within it.

| Field | Meaning and bound |
|---|---|
| `schema_version` | It is 1 for the first format. |
| `session_id` | It is a random 128-bit hexadecimal debug-session identifier. |
| `process_instance` | It is a fresh random 128-bit hexadecimal identifier for one process lifetime. |
| `sequence` | It is a strictly increasing unsigned sequence within that process. |
| `component` | It is an enumerated category such as desktop, renderer, server, client, adapter, agent, database, vault, editor, supervisor, or forwarder. |
| `level` | It is trace, debug, info, warn, or error. |
| `time` | It is the source's wall-clock time in Coordinated Universal Time. |
| `elapsed_ms` | It is monotonic elapsed time in milliseconds since that process started. |
| `event` | It is an optional structured event identifier rather than an admission requirement. |
| `message_id` | It is a random 128-bit hexadecimal identifier for one normal log message within a process. |
| `fragment_index` | It is a zero-based contiguous index within that message. |
| `final_fragment` | It marks the last fragment of that message. |
| `message` | It contains the redacted normal output text for this fragment. |
| `stream` | It distinguishes standard output, standard error, console output, and runtime errors. |
| `attributes` | They contain redacted structured log fields when the normal logger provides them. |
| `correlation` | It contains optional opaque attempt, run, or request identifiers. |
| `build` | It identifies the release and component build revision. |

The collector adds its own `received_at` timestamp.
The table uses schema field names.
JSON uses the generated lower-camel-case names and decimal strings for 64-bit counters [36].
Timestamps use the Internet timestamp format defined by Request for Comments 3339.
Order by process sequence when laptop and collector clocks disagree.
Do not claim a total order across processes.
Use the session and correlation fields to relate records.
The Electron module stamps renderer source identity before forwarding it.
It must not let page code impersonate the server.

Limit a record to 16 kibibytes after encoding.
Limit a batch to 64 records and 256 kibibytes.
There is no 16-kibibyte limit on a logical message.
Screen the message as a stream before fragmenting it.
Emit fragments with the same message identifier and consecutive fragment indices.
Each fragment has its own process sequence number.
Choose fragment boundaries by the final encoded size, including JSON escaping and envelope fields.
Preserve Unicode characters and embedded newlines when joining fragment text.
Empty messages still emit one final fragment.
Do not truncate a stack, arbitrary message, or structured field to make it fit one record.
Serialize normal structured fields into the message stream if they cannot fit in one envelope.
Redaction continues across source chunks and fragment boundaries.

The collector appends fragments without assembling whole messages in memory.
The coordinator reconstructs a message by its sender, session, process, message identifier, and fragment index.
Only a contiguous set starting at zero and ending with a final fragment is complete.
Missing fragments produce an explicit incomplete-message result.
A final fragment alone must never imply that a message arrived whole.
Disk rotation does not change these identifiers.
Reject unknown schema versions and unexpected fields.
The collector's response identifies the exact durable sequence ranges accepted from that batch for each process.
The response contains at most sixty-four ranges.
An intentionally dropped sequence must not prevent acknowledgement of later records.
The sender discards a record only after that acknowledgement or its local retention limit.
Acknowledgement follows a flushed append and a successful file synchronization.

Authenticate the uplink with an installation-scoped, revocable collector bearer credential.
Send it only inside TLS.
Pin the collector certificate or use a configured private certificate authority.
Never disable certificate verification globally.
Refuse redirects and system proxy forwarding for this connection.
The collector credential authorizes append only.
It authorizes neither file reads nor remote commands.
Provision its value separately from the logs.

### The destination stays on the local network by default

The collector starts with a loopback bind unless an operator explicitly supplies a private interface address.
The operator must select the build server's private interface to receive laptop logs.
The sender accepts loopback and private local-network destinations by default.
It rejects unspecified, multicast, link-local, and publicly routed destinations.
Validate the actual connected address as well as any resolved name.
Recheck each connection after a network change.
An explicit per-launch public-destination flag is required to relax that default.
It uses the same TLS authentication.
Do not automatically publish the collector or configure a router.

Bind the collector to the named interface rather than every interface.
Restrict its operating-system firewall to the intended senders.
The launch flag names the destination before sending.
The app also displays the validated destination while it runs.
The repository contains placeholders for deployment addresses rather than a real network address.

### Every component has a defined capture boundary

| Component | Capture boundary | What reaches the collector |
|---|---|---|
| Electron main. | Its standard streams, logger, and uncaught failure observation. | The complete normal output, including arbitrary errors and stacks, after secret redaction. |
| Website renderer. | Its logger, console hooks, uncaught errors, and unhandled rejections. | The complete normally formatted console and error output after secret redaction. |
| Server. | A structured logging handler and startup diagnostics. | The full normal log messages and structured fields after secret redaction. |
| Client. | Its logger, reconnection state, and recovery diagnostics. | The full normal log output after secret redaction. |
| Harness adapters and guards. | Their diagnostics and captured standard error. | The full captured output after secret redaction. |
| Agents. | The keeper's existing output capture boundary. | The captured normal output after the existing stream redaction. |
| PostgreSQL and OpenBao. | Supervised diagnostic output. | The full normal service logs after secret redaction. |
| Editor and its tools. | Supervised output and editor-console hooks. | The full normal console, tool, and error output after secret redaction. |
| Supervisor and forwarder. | Their own diagnostic output. | The normal health, queue, retry, and loss messages after secret redaction. |

Instrument before opening the first website page.
Install the website's error hooks before its other modules execute.
Preserve the logger's normal formatting rather than replacing error objects with empty JSON objects.
Observing an exception must not change the app's existing crash or rejection behavior.
The shipping path leaves the original local logging behavior intact.
Stage 2 extends console capture to child frames and workers with their origin category retained.
Those sources receive no new desktop privileges.
Deduplicate a console event seen through both hooks.

The development app keeps its current Vite address, certificate pin, and password-file sign-in in the first shipping stage.
The debug forwarder is independent of those settings.
If no server or client is a child of that app, it must report those sources as Not attached.
The development stack and client can opt into the same session through an explicitly configured local forwarding handle.
This prevents the app from claiming that it captured remote processes it does not supervise.
Source logs enter the forwarder at the machine where they are emitted.
The existing machine link must not carry a second unredacted debug stream.

### Full normal output is redacted before shipping

Arbitrary console text, process output, and exception objects remain untrusted data.
They retain their normal diagnostic text after secret redaction.
There is no fixed-message catalogue or content-category allowlist.
Stacks, paths, tool results, and source text that already occur in normal logs remain in the shipped output.
Do not replace unknown messages with omission events.
Do not add new collection of files, terminal keystrokes, request bodies, or native memory dumps.
The flag enables temporary development log shipping rather than extra product instrumentation.
Known passwords, tokens, authorization credentials, cookie values, and private keys are masked wherever they occur in normal output.

Reuse the existing client's `SecretSpan` and `ContainsSpelling` matchers [31].
They cover overlapping secrets and supported escaped spellings.
Reuse the keeper's streaming holdback and secret-generation rules [32].
Register a newly acquired credential before publishing a related event.
Keep the sign-in token scanner ahead of diagnostic emission [14].
If a stream ends with an unresolved possible secret, discard that suffix from diagnostics.

Extract the reusable matching implementation during stage 1 without changing its semantics.
Keep a single Go implementation for the client, server, and forwarder.
The server and client share no domain logic through that package.
Its only responsibility is screening.
Keep the current tests as regression evidence when moving it.
Electron sends captured output to the Go forwarder rather than implementing a weaker second matcher in JavaScript.
The renderer never needs the registry of secret values.

Screen structured fields as well as message text.
Only the bounded transient input and redaction buffers may hold unscreened output.
No shipping queue, debug file, retry payload, or remote connection may receive unscreened output.
Register the development password, collector credential, and session cookies before the corresponding operation can emit diagnostics.
Preserve the existing token scanner for newly detected sign-in credentials.
Before each send, rescreen queued records if the secret generation has changed.
Rescreen each message across its fragment boundaries rather than screening each fragment in isolation.
If fragments of that message were already discarded, discard its remaining unsafe fragments with a screening-failure count.
Bound the registry to 4,096 values and 1 mebibyte of secret bytes.
Bound each registered value to 16 kibibytes.
Bound each stream's undecided redaction suffix to 64 kibibytes.
If a screening limit is exceeded, disable shipping with a counted screening failure rather than emitting unscreened text.
The collector validates the envelope and fragment bounds as a second boundary.
It cannot redact a secret it has never been given.
Never send the sender's secret registry to the collector.

The debug service fails closed when screening is unavailable.
It counts those drops and leaves Studio's product operations running.
A debug queue must not apply backpressure to the agent output path.

### Buffering and loss have hard limits

Use a memory-only forwarder queue capped at 8 mebibytes and 10,000 records.
The byte cap counts encoded records, including the one in-flight batch and retry payloads.
Retries retain a reference to that batch rather than another copy.
Each of the two stage 1 sources has a 256-kibibyte nonblocking input budget.
That budget includes local pending chunks, pipe capacity, and redaction holdback attributed to that source.
There is no unbounded helper pipe or renderer message queue outside those budgets.
Admission fails immediately when no input capacity is available.
Assign a message identifier and source-chunk index before admission so rejected input can be counted without retaining its contents.
The failed source chunk contributes its byte count to the input-loss counters.
Discard records older than sixty seconds.
Drop the oldest low-severity records first when capacity is exhausted.
If only high-severity records remain, drop the oldest record to preserve the hard bound.
Keep cumulative loss counters outside the evictable queue.
Count dropped fragments and bytes by admission failure, age, capacity, screening failure, and shutdown.
Report input-chunk loss separately from encoded-fragment loss.
Retain no per-message loss map that grows with process churn.
Send a fixed loss-summary event after reconnection.
The forwarder's own transport errors update counters without recursively logging another transport failure.

Batch every 200 milliseconds or when a batch fills.
Use a two-second connection timeout and a five-second request deadline.
Retry with jittered exponential backoff from one second to five seconds.
The collector's unavailability never blocks app startup, agent output, or shutdown.
There is no disk spool of unsent network records in the first version.
An app crash can lose the memory queue.
The indicator describes this best-effort behavior.

With no new output, a crash or immediate quit can lose at most 8.5 mebibytes of retained stage 1 output.
That bound is the 8-mebibyte queue plus the two 256-kibibyte input budgets.
It includes unacknowledged in-flight data.
For a temporary outage of at most thirty seconds, at most 4 mebibytes and 5,000 fragments fit without loss when both inputs drain normally.
Recovery must acknowledge those fragments before the oldest reaches sixty seconds.
This guarantee assumes no new output during recovery and no source burst above its input budget.
The recovered collector must durably accept at least 256 kibibytes per second, including synchronization time.
The five-second maximum retry delay leaves time to drain that backlog before expiry.
For longer or higher-volume outages, cumulative loss is not bounded by 8.5 mebibytes.
A nonblocking sender with finite storage cannot promise a fixed total loss for an unlimited outage.
Instead, loss for any measured interval is bounded by that interval's produced bytes plus the 8.5 mebibytes retained at its start.
Every discarded fragment is counted while the sender remains alive.
Apply the sixty-second expiry to input chunks as well as queued records.
Cancel an expired in-flight batch and ignore any late acknowledgement for its locally discarded records.
The retained unsent window is always at most sixty seconds and 8.5 mebibytes.

Retry unacknowledged batches with the same session, process, and sequence identifiers.
The collector suppresses duplicates only within the capped sequence state defined below.
After eviction or a collector crash, duplicate records may remain in files.
Their identifiers let a reader deduplicate them.
Do not claim exactly-once delivery.
On quit, the forwarder rejects stale-generation writes and attempts a flush for at most two seconds.
It then counts and discards the remaining queue before closing its connections.
Bytes already accepted by the collector cannot be recalled through this control.

## The collector writes bounded files

The collector is a standalone Go executable on the build server.
Its settings are a listen address, port, TLS certificate, private key, credential file, and output directory.
It also accepts explicit retention limits.
It requires no database.
Its health endpoint reveals only readiness.
It exposes no log-reading or administration endpoint.

Use one directory per provisioned sender and debug session.
Use one active newline-delimited JSON file per component within that session.
Records from several agent processes share `agent.jsonl` and keep distinct process identifiers.
Rotate each component file before it exceeds 10 mebibytes.
Keep at most five rotated files plus the active file for each component.
Name rotated files with monotonically increasing segments.
Seal the file after an append error and report failure rather than acknowledging unwritten records.

Apply a 256-mebibyte aggregate cap per session.
Apply a 2-gibibyte cap across the collector output directory.
Expire files after seven days by default.
Before accepting another batch, remove the oldest expired or closed files until the limits permit it.
If active files prevent safe eviction, refuse the batch with a full-storage diagnostic.
The sender then applies its bounded loss policy.
Never exceed the disk cap merely to preserve an error record.
Reserve room for one bounded collector status file within the same global cap.

Limit each sender to two concurrent requests and 1 mebibyte per second.
Bound header sizes, body sizes, connections, idle time, and session creation.
Use a maximum of sixteen active senders and sixty-four retained sessions by default.
Allow at most eight simultaneous requests across all senders.
Each request has a 512-kibibyte allocation budget for its body, parsed records, and acknowledgement.
Reject a request before allocating beyond that budget.
Enforce the tighter disk limit when either limit would otherwise permit more files.
Return explicit invalid-schema, unauthorized, throttled, and full-storage outcomes.
Never echo a rejected payload in an error or collector log.

### Duplicate tracking and process churn have memory limits

Key duplicate state by the provisioned sender, session, and process identifier.
Limit the table to 4,096 process entries globally.
Apply tighter limits of 512 entries per sender and 256 entries per session.
Limit each entry to thirty-two disjoint accepted sequence ranges.
Limit the entire duplicate table to 4 mebibytes, including keys, indexes, ranges, and allocation overhead.
Use bounded storage rather than relying on disk rotation to reclaim a map.
Coalesce adjacent ranges only after the corresponding records become durable.
Sequence gaps remain gaps rather than becoming silently acknowledged records.

Expire an entry after ten minutes without activity.
Run expiration at least every thirty seconds and before admitting another process entry.
At any entry or byte limit, evict the least recently used entry before allocating its replacement.
If one process exceeds thirty-two disjoint ranges, evict its oldest retained range.
Pin entries referenced by an in-progress durable append only for that request's bounded deadline.
If all eligible entries are pinned, refuse the request as throttled before appending.
The request path must not create an uncapped side map for rejected identifiers.

After an entry or range is evicted, treat a retry as new input.
Append it and acknowledge it only after synchronization succeeds.
It may duplicate an older disk record.
The stable sender, session, process, and sequence identifiers let the coordinator remove that duplicate.
Eviction never acknowledges a sequence that the collector has not durably appended.
Deleting a retained session also removes its duplicate state.
Removing a component file for retention conservatively evicts that session's duplicate state.
This prevents a retry from being suppressed solely because a deleted file once held it.

Cap all application-controlled collector buffers and metadata at 32 mebibytes in aggregate.
The duplicate table consumes part of that budget.
Request buffers consume at most 4 mebibytes of that budget across eight requests.
The file-handle cache holds at most thirty-two handles.
Its indexes and the bounded sender and session indexes consume at most 2 mebibytes.
Do not retain decoded message bodies or assembled messages after an append completes.
Refuse new work before exceeding any allocation budget.
The churn acceptance check separately measures runtime heap and resident memory.

Derive the sender directory from the provisioned credential identity.
Validate session identifiers as fixed-length hexadecimal values.
Map component enums to fixed filenames.
Never join a sender-supplied path into the filesystem.
Create private directories and reject symlink substitution.
The coordinator receives filesystem access separately through normal build-server administration.
Installing the collector must not grant a sender access to those files.

## Packaging starts with Apple silicon

Build a native macOS Apple silicon app first.
Produce a signed application bundle, a notarized disk image, and a signed update archive.
Use Electron Forge for the first packaging pipeline.
Electron documents its signing and notarization integration [33].
Pin the packaging tools in the desktop package's lockfile.
Record exact dependency versions and hashes in the release manifest.

Build the server, client, supervisor, database, vault, and editor runtime for the same architecture.
Package native executables outside Electron's application archive.
Make native library lookup independent of a developer's shell configuration.
Sign nested executables and dynamic libraries before signing the containing app.
Use the hardened runtime with only the entitlements each executable requires.
Verify the final signature, notarization, and stapled ticket on a clean Mac.
Keep the release bundle immutable after signing.
Installing a harness writes its cache rather than modifying the signed bundle.
Preserve upstream signatures or produce a tested signed distribution whose verified digests match what Studio launches.

Distribute directly rather than through the Mac App Store for the first release.
Test Seatbelt, pseudo-terminals, Keychain access, helper launches, and the chosen folder flows in the notarized artifact.
A development build passing those tests is insufficient evidence about the distributed app.
Include the required licenses and notices for all bundled dependencies.
Any copied upstream source follows the repository's `third_party/` and `NOTICE` rules.

### Updates replace a tested set of parts

Use Electron's signed macOS update mechanism with a secure feed [34].
The updater downloads in the background.
It offers Restart to update only after a successful backup and recoverable stop.
It must never replace a client executable while keepers still depend on that release's files.
Keep the previous release available until the new release passes readiness.

The release manifest contains the Studio version, component revisions, contract revision, database major version, migration versions, and harness compatibility pins.
The desktop checks that every bundled part matches that manifest.
Fail with a named repair action if the installation is mixed.
The website and server use one release.
The local client uses that release too.
Harness upgrades remain separately pinned and receive the existing adapter compatibility tests.

Negotiate advertised capabilities when a remote client later joins.
An incompatible client may reconnect to receive an upgrade explanation.
It may not receive agent starts.
Do not assume that sharing a display version proves contract compatibility.
Keep the first collector format at version 1 while the app evolves.
Add fields only through a negotiated format revision.

If startup fails before a data migration commits, the app can return to the previous tested release.
After a committed incompatible migration, rollback requires the matching pre-update data backup.
Explain the work lost since that backup before performing such a restore.
Automatic crash recovery must not silently roll user data backwards.

### Linux follows the same native model

Publish native Linux packages after macOS passes the lifecycle tests.
Start with the architectures and runtime baseline supported by the pinned harness assets.
Include or install the tested bubblewrap and private-network helper through the verified tools path.
Keep all app services under the user's app lifecycle.
Do not install a conflicting global client service.
Use the distribution's package update channel for the first Linux release.
Electron has no built-in Linux auto-updater [34].
The app still coordinates backup and a clean stop before a new version starts.
Test secure credential-store absence and locked-store recovery explicitly.

### Windows requires an isolation implementation

The present fallback returns a missing sandbox [19].
The client also uses Unix process, file-permission, and pseudo-terminal facilities [14], [21].
Packaging Electron for Windows would not by itself deliver a complete SNLM client.

Treat Windows as a later implementation stage with its own native process and isolation work.
Recommend native Windows binaries with an AppContainer-based isolation design.
Require verified filesystem, credential, network, process-tree, and terminal boundaries before enabling agents.
Do not label an installer complete SNLM while agent isolation is absent.
If native isolation proves impractical, return the virtual-machine alternative to the owner as a separate decision.

Use Authenticode signing for the app, helpers, and installer.
Use a signed Windows installer channel supported by the selected Electron update mechanism [34].
Add the Windows credential-store, access-control, process ownership, terminal, and upgrade tests before release.
Windows support does not gate the collector or the macOS SNLM release.

## Migration keeps the existing test setup recoverable

Today's development app can keep using the MNLM test setup while stage 1 debug shipping is added.
It must not change the existing stack's ports, state, or service ownership.
The packaged SNLM install starts with a separate local data directory and machine identity.
Opening it must never reconfigure a running external stack.

Offer two explicit migration choices.
Recommend a fresh local installation for the first laptop trial.
The person can select existing repository folders without moving them.
They sign in to harnesses for the new local installation.
The development app keeps its remote configuration separately.

For a full state migration, add a deliberate export and import workflow.
The operator must quiesce the source's server and clients through that workflow.
Export both the application and vault databases, the vault seal and recovery envelope, server files, and release metadata.
Repository files move through a separate verified copy chosen by the person.
Use logical database export for a cross-platform move.
Do not copy a live database directory from Linux to macOS.

The destination validates database versions and the existing public signing-key pin.
Preserve machine identities only where their private state is migrated consistently.
Otherwise enroll a new local client and reconcile the old machine explicitly.
Mark source-specific repository paths for reassignment.
Do not resume an imported agent against an unverified path.
The source remains stopped once the destination assumes its identity.
Running both as the same installation would create conflicting authority.
Keep the export available for a deliberate rollback.

## Adding another machine grows SNLM into MNLM

The local client remains the first ordinary enrolled machine.
The existing server stays the authority for projects and sign-ins.
Add a second machine through the current enrollment protocol.
This does not require a database conversion or a special class of local agent.

SNLM does not become reachable just because a second-machine dialog opens.
Provide an explicit Enable other machines action.
It configures a separately authenticated network gateway with TLS and approved interface bindings.
Keep PostgreSQL and OpenBao on loopback.
Keep the desktop local-secret bootstrap restricted to the original computer.
Remote administration uses a separate configured credential or enrollment policy.
Show the network exposure change before enabling it.

After a second machine is enrolled, use MNLM capability and machine-selection behavior.
The picker gains a machine choice only where the person has more than one eligible machine.
Existing projects retain their machine bindings.
The app explains that closing its window leaves the local server running.
Quitting the app takes this server offline for the other machines.
A later always-running server is a separate deployment choice.
SNRM and MNRM remain outside this implementation's scope.

## Tests prove the boundaries and recovery paths

The implementation writes failing tests for the following behavior before adding each stage.
This design-only assignment runs document checks rather than product tests.

| Test group | Required evidence |
|---|---|
| The collector protocol. | It handles batches, sequences, clock disagreement, duplicates, message fragments, unknown fields, wrong credentials, and partial writes. |
| Collector storage. | It resists unsafe paths and symlinks, rotates each component, preserves acknowledged records until retention expires, and obeys every disk and session cap. |
| Debug launch flags. | An ordinary launch opens no collector connection, and stale-generation writes fail after quit. |
| Destination policy. | Public destinations, changed name resolution, invalid pins, redirects, and proxies cannot bypass the configured policy. |
| Secret screening. | Planted passwords, keys, cookies, overlapping secrets, escaped spellings, split chunks, and late credential registration never appear in shipping queues, requests, or files. |
| Full normal output. | Arbitrary console messages, ordinary exceptions, stacks, and synthetic tool and source text arrive unchanged apart from secret masking. |
| Outages and load. | A down collector, stalled disk, full queue, and noisy agent preserve bounded memory and responsive product operations. |
| Source coverage. | Main, renderer errors, worker failures, server, client, adapter, agent, database, vault, and editor events retain their correct component and session. |
| Desktop authentication. | No password file is required, bootstrap secrets stay private, stale secrets fail, and Sign Out survives reload. |
| Process supervision. | A cold start, occupied port, second launch, child crash, parent crash, reused process identifier, sleep, wake, and forced stop do not create a second owner. |
| Surviving native children. | Terminating the supervisor while PostgreSQL and OpenBao run leaves their guardians reachable and permits authenticated adoption without a second native child. |
| Guardian timeout. | Without a replacement supervisor, both guardians stop and reap their children within their stated budgets, and a later launch succeeds. |
| Native editor. | A clean Mac without Caddy loads and edits a document while the deployment adapter's former fixed port is occupied. |
| Agent continuity. | A client restart reconnects to keepers without duplicate agents or lost durable output. |
| First run. | One machine has no selector, the picker browses it, and an unusable machine sign-in is never marked ready. |
| Local sign-in. | One attempt owns one pseudo-terminal, input is exclusive, cancellation works, and both presentations report the same captured result. |
| Isolation. | Agents cannot read server state or reach the database and vault, and a failed sandbox probe blocks starts. |
| Backup and update. | Restoring on a clean machine preserves vault identity, detects a mismatched pair, and refuses an unsafe database downgrade. |
| Distributed artifacts. | The signed installer works on a clean Apple silicon Mac without Docker, Node, or an external stack. |

Run PostgreSQL integration tests only through the repository's disposable test wrapper.
Use isolated test directories and ports for desktop lifecycle tests.
Use synthetic credential and file-content canaries for collector assertions.
Rehearse a restore before accepting an automatic-update release.
Test Windows boundaries independently when that stage begins.

## The implementation order leaves a usable result at each stage

### Stage 1 ships the development app's full normal output

Define only the debug envelope, fragmentation rules, and shared screening package needed by these two sources.
Build the collector and forwarder as independent Go executables.
Add the per-launch flag and visible flag and connection status to the current development app.
Ship Electron main output and website console and error output in full after secret redaction.
Keep the temporary code within the two removable modules defined above.
Keep the existing remote website and sign-in behavior intact.
Support a developer build of the helper without requiring packaged SNLM.
Do not build the SNLM supervisor, native-service guardians, editor entry point, local-secret authentication, or packaging in this stage.
Do not wait for server, client, worker, or agent instrumentation.
Those sources remain visibly Not attached until stage 2.
The exit condition is that the coordinator can read main and renderer files while the owner uses today's development app.

### Stage 1 acceptance checks are executable boundaries

Use disposable directories, synthetic credentials, and isolated collector listeners for these checks.
Record the observed queue, table, and memory high-water marks with the test results.

| Check | Exact pass condition |
|---|---|
| An ordinary launch. | Run the ordinary start command with a stored destination and debug-related environment variables present, but no debug flag. Observe for thirty seconds while producing main and renderer logs. There are zero collector resolution attempts, connection attempts, requests, and forwarder children. The window displays Debug off. |
| A valid debug launch. | Supply one valid destination flag, credential reference, and pin. Both main and renderer records arrive without an in-app activation action. The persistent indicator names the destination and displays Debug on. |
| An invalid destination. | Try a missing host, an invalid port, duplicate flags, a rejected public destination, and a mismatched certificate pin. Each case displays its named configuration or connection error. No log payload reaches a rejected destination. Syntax and policy failures open no collector connection. |
| A relaunch and a second invocation. | Reload the website and recover its renderer without changing the launch state. Start a second invocation with different debug arguments and verify that it cannot reconfigure the first. Quit and launch normally, then verify zero shipping and a new session only when a later debug launch occurs. |
| Full messages larger than a record. | Emit a 96-kibibyte message from each source with embedded newlines, Unicode characters, a stack, and a secret crossing the first fragment boundary. Reassemble the collector fragments and compare them byte for byte with the expected redacted normal output. Every encoded record is at most 16 kibibytes. Neither message is truncated or replaced by an omission event. Repeat with a forced retry and file rotation between fragments. |
| Unknown normal output. | Emit an uncatalogued console string, an exception with a cause and stack, and synthetic source and tool text through the ordinary loggers. Their normal formatted text arrives in full after masking planted credentials. No fixed-message catalogue is required. |
| Secret redaction. | Test the existing matcher's overlap and escaped-spelling cases across input chunks and record boundaries. Register a new secret while a batch is queued, then verify that rescreening masks it before transmission. Scan shipping queues, encoded requests, and collector files for the planted secret spellings. Only the bounded transient redactor input may contain them. |
| A bounded recoverable outage. | Keep the collector down for thirty seconds. Produce exactly 4 mebibytes in 5,000 encoded fragments, with no individual source burst above 128 kibibytes and a smooth aggregate rate. Stop production and restore a collector that durably accepts at least 256 kibibytes per second. Acknowledge every fragment before sixty seconds from the first emission. The maximum permitted loss is zero fragments. The app still loads, signs in, and responds to input throughout. |
| A prolonged outage. | Keep the collector down for ten minutes while generating 256 kibibytes per second. The forwarder never retains more than 8 mebibytes or 10,000 records. Each input stays within 256 kibibytes. No retained fragment exceeds sixty seconds. Every admission, age, or capacity discard increments its fragment and byte counters. After reconnection, the loss summary reconciles all produced fragments with acknowledged, pending, and dropped fragments. |
| An interrupted debug launch. | During a collector outage, kill the app with its queues full. The unsent data at risk is at most 8.5 mebibytes, including both input budgets and the in-flight batch. In the graceful-quit variant, shipping adds at most two seconds to quit. |
| A responsive app during failure. | Repeat the outage while the collector stalls writes and while the helper stops reading. Main and renderer logging never await a network operation, acknowledgement, or pipe write. A 100-millisecond heartbeat in each process has no shipping-caused gap above 250 milliseconds under the synthetic load. Startup completes without waiting for a collector timeout. |
| Sustained collector process churn. | Send 100,000 distinct process identifiers through one sender and one session over at least thirty minutes, with each process contributing forty disjoint sequence ranges. Sample counters every second. The process-entry count never exceeds 256 for that session or 4,096 globally. No entry retains more than thirty-two ranges. Duplicate state stays within 4 mebibytes. All application-controlled allocations stay within 32 mebibytes. After warm-up, garbage-collected live heap stays within 64 mebibytes and resident memory stays within 160 mebibytes. Repeat across the maximum sender and session counts. |
| Eviction and expiration. | Retry an acknowledged record after its process entry and one sparse range have been evicted. It may append a duplicate, but it is never acknowledged without durable storage. Advance an idle process beyond ten minutes and verify removal within the next thirty seconds. Hold append requests open and verify that pinned-entry exhaustion throttles rather than growing a side table. |
| Partial writes and storage limits. | Interrupt a batch append and retry it. Every acknowledged sequence is present durably. Unknown schema versions and over-limit records are rejected. Rotation, session retention, request concurrency, and disk-full handling stay within their stated limits. |
| Removability. | Remove the two temporary modules and their installation calls in a throwaway checkout. The normal development app still builds, opens its website, and signs in. No product path imports the collector or waits for a debug service. |

The outage checks state a bounded no-loss envelope and a separate bound on retained data at risk.
They do not assert a finite cumulative loss for an unlimited collector outage.

### Stage 2 adds all existing process sources

Add structured server and client producers.
Add adapter, keeper, agent-output, database, vault, and editor capture mappings.
Preserve source filtering ahead of every enqueue.
Add explicit attachment configuration for development processes that the app does not own.
The exit condition is a verified source-coverage matrix for one debug launch.

### Stage 3 starts an isolated local installation

Build the desktop control contract and supervisor.
Bundle the database, vault, server, client, website, and editor resources for Apple silicon.
Add the native-service guardians and separate native editor entry point specified above.
Implement bootstrap recovery, dynamic loopback ports, and automatic enrollment of one local client.
Implement the server-generated local secret and desktop session exchange.
The exit condition is a clean local start without Docker, Vite, or a password file.
Kill the supervisor while both native services remain alive under their guardians.
Verify that a replacement adopts them without changing their child identities or starting duplicates.
Also delay replacement beyond the guardian timeout and verify a clean later start after both children exit.
An unrelated process with a reused identifier or occupied port must remain untouched.
Run the editor check on a clean Mac without Caddy or deployment configuration files.
Occupy the deployment adapter's former fixed port before launch.
Verify that both editor listeners use different available loopback ports and that a guarded edit and save succeeds.

### Stage 4 makes the local agent workflow complete

Wire the one-machine first run and the shared folder picker.
Install pinned harnesses through the existing verification path.
Reconcile issue 2120 before attaching the local sign-in terminal.
Prove Seatbelt isolation, keeper recovery, and shutdown behavior.
The exit condition is a complete local repository and agent workflow on the laptop.

### Stage 5 makes the macOS app distributable

Implement encrypted portable backups and restore.
Build signing, notarization, provenance, and the update feed.
Add release-manifest compatibility checks and migration recovery.
Rehearse installation and update on a clean Mac.
The exit condition is a verified signed install and a rehearsed restore from its backup.

### Stage 6 adds migration, Linux, and a second machine

Build deliberate state export and import after local recovery works.
Package Linux with its sandbox and credential-store checks.
Add the explicit network gateway and normal second-machine enrollment.
Verify the MNLM picker and version negotiation.
The exit condition is a local app that can deliberately become the server for another machine.

### Stage 7 implements Windows support

Port the client facilities that depend on Unix.
Design and verify native Windows agent isolation before enabling starts.
Add signed installation, updates, recovery, and credential-store tests.
The exit condition is the same complete local workflow and isolation guarantee required on macOS.

## Open choices for the owner

These choices do not block stage 1.
Each recommendation is a proposed default rather than a recorded owner decision.

| Choice | Recommendation | When an answer is needed |
|---|---|---|
| Should the larger base installer preserve PostgreSQL and OpenBao? | Accept bundled native services for the first SNLM release. | Before stage 3. |
| Should the first laptop trial import all existing test state? | Start fresh and select existing repository folders. | Before the first packaged trial. |
| Should closing the macOS window leave work running? | Keep work running until the person chooses Quit. | Before stage 3 lifecycle behavior is finalized. |
| Should all harnesses ship in the base installer? | Download only selected, verified harnesses. | Before stage 4. |
| Which backup destination and unlock method should first run offer? | Offer a portable passphrase-encrypted archive and an external destination. | Before stage 5. |
| Who supplies the release signing identities and update-feed hosting? | Use project-controlled signing identities and a secure release channel. | Before stage 5 distribution. |
| Should Windows use native isolation or a bundled virtual machine? | Test the native isolation design first. | Before stage 7. |

## Source references

Repository references point to the source inspected for this design.
Line anchors identify the relevant starting point at revision `b5b54b5d`.
External references were checked on 2026-12-08.
Electron's available documentation describes the current release rather than a complete archive for the desktop's pinned 45.4.1 version.
The signed release tests must therefore verify the chosen runtime's exact behavior.

1. [The desktop README and its future work](../../src/desktop/README.md#L1).
2. [The development Electron main process](../../src/desktop/main.mjs#L70).
3. [The server configuration](../../src/server/internal/config/config.go#L77).
4. [The store's connection and transaction policies](../../src/server/internal/store/pool.go#L159).
5. [The migrations and PostgreSQL lock](../../src/server/internal/store/migrate.go#L66).
6. [The feed notification listener](../../src/server/internal/store/read_feed.go#L288).
7. [The vault client and protected credential file](../../src/server/internal/vault/vault.go#L72).
8. [Named vault secrets](../../src/server/internal/vault/secrets.go#L44).
9. [The signing identity and its public pin](../../src/server/internal/vault/identity.go#L44).
10. [The deployed vault storage](../../deploy/openbao.hcl#L1) and [bootstrap](../../deploy/openbao-init.sh#L156).
11. [The deployed services and dependency pins](../../deploy/compose.yaml#L1).
12. [The sandbox homes](../../src/client/internal/sandbox/sandbox.go#L175) and [Seatbelt policy](../../src/client/internal/sandbox/seatbelt_darwin.go#L38).
13. [Persistent harness homes](../../src/client/internal/runner/harness_home.go#L149).
14. [The sign-in pseudo-terminal](../../src/client/internal/runner/signin_terminal.go#L321) and [token scanner](../../src/client/internal/runner/signin_terminal.go#L608).
15. [The verified adapter cache](../../src/client/internal/runner/adapter.go#L69).
16. [The pinned Codex runtime and companions](../../src/client/internal/runner/adapter_pins_codex.go#L10).
17. [Issue 2112 and issue 2118](../issues.md#L2151).
18. [The shared folder picker](../../src/frontend/src/folder-picker.tsx#L12).
19. [The unsupported-platform sandbox](../../src/client/internal/sandbox/sandbox_other.go#L7).
20. [The editor build and native runtime inputs](../../deploy/editor.Dockerfile#L1).
21. [The private client state and lock](../../src/client/internal/state/folder.go#L76).
22. [The client's repository default and state override](../../src/client/internal/config/config.go#L114).
23. [The server startup, budgets, and shutdown](../../src/server/internal/app/start.go#L258).
24. [The server origin policy](../../src/server/internal/auth/origin.go#L20) and [session cookie](../../src/server/internal/auth/cookie.go#L49).
25. [The website session contract](../../src/contracts/proto/lgtm/v1/session.proto#L8).
26. [OpenBao's PostgreSQL backend](https://openbao.org/docs/configuration/storage/postgresql/).
27. [Electron protected storage and platform behavior](https://www.electronjs.org/docs/latest/api/safe-storage).
28. [OpenBao static-seal configuration](https://openbao.org/docs/configuration/seal/static/).
29. [PostgreSQL file-system backup requirements](https://www.postgresql.org/docs/16/backup-file.html).
30. [PostgreSQL major-version upgrade methods](https://www.postgresql.org/docs/16/upgrading.html).
31. [The shared secret spelling matchers](../../src/client/internal/runner/secret_match.go#L1).
32. [The keeper's secret frames and streaming filter](../../src/client/internal/runner/keeper_filter.go#L14).
33. [Electron code signing and notarization](https://www.electronjs.org/docs/latest/tutorial/code-signing).
34. [Electron updater platform requirements](https://www.electronjs.org/docs/latest/api/auto-updater).
35. [The display gateway's cookie boundaries](../../src/server/internal/display/cookies.go#L15).
36. [The Protocol Buffers JSON mapping](https://protobuf.dev/programming-guides/json/).
37. [The deployment-specific editor entry point](../../deploy/openpencil-tools/editor.mjs#L48).
38. [PostgreSQL 16 process control](https://www.postgresql.org/docs/16/app-pg-ctl.html).
39. [Electron console observation](https://www.electronjs.org/docs/latest/api/web-contents#event-console-message).
