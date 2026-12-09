# The SNLM desktop app and debug log shipping

This document designs one install that runs LGTM Studio on one computer.
The first implementation stage ships debug logs from today's development app to a collector.
The later stages package the website, server, client, and their dependencies together.
This document changes no product code.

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
The person using the app must turn it on.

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

## The app bundles native services

Bundle native PostgreSQL and OpenBao executables with the Electron app.
Keep OpenBao's encrypted storage in its own database in the bundled PostgreSQL cluster.
Run each service as an unprivileged child of the app's supervisor.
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
| The Electron main process. | It owns the window, consent, system credential access, and the supervisor lifecycle. | The single-instance lock. |
| A small Go desktop supervisor. | It owns child processes, readiness, private control pipes, and shutdown. | The main process unlocks the installation. |
| PostgreSQL. | It stores the application database and the separate vault database. | The supervisor validates the data folder. |
| OpenBao. | It provides the signing key and named secrets. | PostgreSQL answers an authenticated query. |
| The Go server. | It serves the built website and the existing contract services. | The vault is active and its application credential works. |
| The Go client. | It enrolls the local machine and runs its agents. | The server reports readiness. |
| Harness adapters, guards, and keepers. | They run the existing agent lifecycle. | The client has usable harnesses and sign-ins. |
| The packaged design editor and its tools. | They preserve the Design screen without an external editor service. | Their dependencies have been verified. |
| The Go debug forwarder. | It sanitizes and ships diagnostics while consent is active. | The person enables debug mode. |

The server must gain a static-asset handler for the built website.
Requests for contract services keep their existing routing and origin checks.
The static handler must not turn an unknown service request into a Hypertext Markup Language (HTML) response.

The Compose stack also includes OpenPencil and its tool adapter [11], [20].
Package its existing static build, runtime dependencies, and a pinned native Bun executable.
Serve the editor assets from a separate loopback origin owned by the supervisor.
Run the existing tool adapter on a separate loopback listener.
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

The supervisor checks process ownership using a launch nonce, executable identity, and a live control handshake.
A reused process identifier is insufficient evidence of ownership.
On a main-process crash, the supervisor's parent pipe closes.
It then performs the same bounded shutdown as Quit.
If the supervisor itself crashes, the next launch checks the ownership records before adopting or stopping surviving children.
An uncertain owner blocks a second stack.

Closing the last macOS window keeps the app and work running.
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
No sign-in keystrokes, terminal text, authorization links, or captured tokens enter debug shipping.
Only attempt lifecycle and fixed outcome codes enter diagnostics.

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
It sends all components' records to the one destination selected in the app.
The collector has no dependency on the Studio server, PostgreSQL, OpenBao, or machine enrollment.

### One setting and visible consent

Settings contains one Debug log shipping configuration.
Its fields are `enabled`, `address`, `port`, `collector_certificate_pin`, and a reference to the collector credential.
The credential value lives in protected storage.
The address and port are the destination chosen by the person.
There is no hard-coded build-server address.

Debug shipping starts disabled on every new install.
Enabling it shows the destination, the categories sent, and the retention limits.
The person must explicitly start the debug session.
Environment variables may prefill a development destination.
They must not bypass that consent step.
Remember the destination across launches.
Require renewed consent after a full app restart.

While active, the app shows a persistent Debug shipping indicator.
It distinguishes Connected, Reconnecting, and Dropping records.
It shows buffered bytes and the dropped-record count.
Stop shipping is always available from the indicator.
Stopping closes the uplink, deletes pending records, and revokes the local debug generation.
Already received collector files follow their stated retention policy.
Changing destination requires another explicit Start action.

The main process creates one random debug session identifier for each consent period.
The session contains no user name, host name, repository name, or account identifier.
Child restarts keep that session and receive a fresh process identifier.
An app restart or a new consent period creates a new session.

The app passes one immutable debug configuration and its generation to every Studio-owned child.
The configuration includes the selected destination address and port, the debug session, and a local forwarding handle.
Each process acknowledges activation or revocation over its control channel.
The renderer receives the enabled flag, the session identifier, and a narrow diagnostic bridge.
It receives the destination address and port as read-only display values.
It receives no collector credential or general network bridge.

Harnesses and agents are observed at Studio's capture boundary.
Their adapter or keeper sends records on their behalf.
They receive no collector credential or permission to reach local services.
The client strips Studio debug variables from the untrusted agent environment.
This preserves the existing sandbox network policy.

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
| `process_instance` | It is a fresh random identifier for one process lifetime. |
| `sequence` | It is a strictly increasing unsigned sequence within that process. |
| `component` | It is an enumerated category such as desktop, renderer, server, client, adapter, agent, database, vault, editor, supervisor, or forwarder. |
| `level` | It is trace, debug, info, warn, or error. |
| `time` | It is the source's wall-clock time in Coordinated Universal Time. |
| `elapsed_ms` | It is monotonic elapsed time in milliseconds since that process started. |
| `event` | It is a fixed identifier from the diagnostic catalogue. |
| `message` | It is a fixed catalogue sentence after screening. |
| `attributes` | They are event-specific, typed, allowlisted scalar fields. |
| `correlation` | It contains optional opaque attempt, run, or request identifiers. |
| `build` | It identifies the release and component build revision. |

The collector adds its own `received_at` timestamp.
The table uses schema field names.
JSON uses the generated lower-camel-case names and decimal strings for 64-bit counters [36].
Timestamps use the Internet timestamp format defined by Request for Comments 3339.
Order by process sequence when laptop and collector clocks disagree.
Do not claim a total order across processes.
Use the session and correlation fields to relate records.
The forwarder stamps process identity for untrusted renderer submissions.
It must not let page code impersonate the server.

Limit a record to 16 kibibytes after encoding.
Limit a batch to 64 records and 256 kibibytes.
Limit an attribute string to 256 bytes.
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
An explicit advanced public-destination option requires another consent explanation and the same TLS authentication.
Do not automatically publish the collector or configure a router.

Bind the collector to the named interface rather than every interface.
Restrict its operating-system firewall to the intended senders.
The app shows the chosen destination before sending.
The repository contains placeholders for deployment addresses rather than a real network address.

### Every component has a defined capture boundary

| Component | Capture boundary | What reaches the collector |
|---|---|---|
| Electron main. | Its logger and uncaught failure handlers. | Catalogue messages, lifecycle events, and screened error codes. |
| Website renderer. | Its logger, console hooks, uncaught errors, and unhandled rejections. | Recognized catalogue events and sanitized source locations. |
| Server. | A structured logging handler and startup diagnostics. | Approved events and typed database or vault failure codes. |
| Client. | Its logger, reconnection state, and recovery diagnostics. | Approved lifecycle, command-state, and recovery events. |
| Harness adapters and guards. | Their structured diagnostics and captured standard error. | Recognized diagnostic codes and output-suppression counts. |
| Agents. | The keeper's existing output capture boundary. | Safe protocol events, byte counts, timings, and exit information. |
| PostgreSQL and OpenBao. | Supervised diagnostic output. | Approved startup, health, and failure categories. |
| Editor and its tools. | Supervised output and editor-console hooks. | Safe lifecycle and tool-outcome events. |
| Supervisor and forwarder. | Their own fixed diagnostic events. | Health, queue, retry, and loss information. |

Instrument before opening the first website page.
Attach the preload error hooks before website scripts run.
Console capture must handle child frames and workers with their origin category retained.
Only the product main frame receives the desktop bridge.
Main-process console observation covers the other frames without adding privileges.
Deduplicate a console event seen through both hooks.

The development app keeps its current Vite address, certificate pin, and password-file sign-in in the first shipping stage.
The debug forwarder is independent of those settings.
If no server or client is a child of that app, it must report those sources as Not attached.
The development stack and client can opt into the same session through an explicitly configured local forwarding handle.
This prevents the app from claiming that it captured remote processes it does not supervise.
Source logs enter the forwarder at the machine where they are emitted.
The existing machine link must not carry a second unredacted debug stream.

### Secrets and file contents are excluded before transport

Arbitrary console text, process output, and exception objects are untrusted data.
A matcher for known secrets cannot prove that such text contains no file contents.
The shipper therefore accepts only a fixed diagnostic catalogue and event-specific allowlisted fields.
It converts an unknown console or process message into a content-omitted event with its level and byte count.
It converts an agent's output into protocol-state and timing diagnostics.
Every captured source contributes records even when its content must be omitted.
This retains coverage without exporting terminal transcripts or tool results.

Exclude prompts, completions, source text, diffs, documents, tool arguments, tool results, environment dumps, and credential documents.
Exclude terminal input and sign-in output.
Exclude request and response bodies, cookies, authorization headers, private keys, and passwords.
Keep native crash dumps outside debug shipping because process memory can contain those values.
Exclude arbitrary filesystem paths and address query strings.
Represent source locations with allowlisted module identifiers, line numbers, and build identifiers.
Represent project and account context with session-scoped opaque identifiers.
Do not hash secret values or file contents as a substitute for omitting them.

Reuse the existing client's `SecretSpan` and `ContainsSpelling` matchers [31].
They cover overlapping secrets and supported escaped spellings.
Reuse the keeper's streaming holdback and secret-generation rules [32].
Register a newly acquired credential before publishing a related event.
Keep the sign-in token scanner ahead of diagnostic emission [14].
If a stream ends with an unresolved possible secret, discard that suffix from diagnostics.

Extract the reusable matching implementation during the shipping stage.
Keep a single Go implementation for the client, server, and forwarder.
The server and client share no domain logic through that package.
Its only responsibility is screening.
Keep the current tests as regression evidence when moving it.
Electron sends catalogue candidates to the Go forwarder rather than implementing a weaker second matcher in JavaScript.
The renderer never needs the registry of secret values.

Screen the final encoded attributes as well as the input fields.
Screen before buffering, writing local debug files, or opening the uplink.
Reject an entire record if a field cannot be classified safely.
Allowed string fields have catalogue-specific enum or identifier validation.
An arbitrary string does not become safe because it fits the length limit.
Use fixed error sentences for database and vault failures, following the current server pattern [4], [7].
The collector enforces the same field catalogue as a second boundary.
It cannot redact a secret it has never been given.
Never send the sender's secret registry to the collector.

The debug service fails closed when screening is unavailable.
It counts omitted records and leaves Studio's product operations running.
A debug queue must not apply backpressure to the agent output path.

### Buffering and loss have hard limits

Use a memory-only forwarder queue capped at 8 mebibytes and 10,000 records.
Each producer has an additional 256-kibibyte nonblocking queue.
Discard records older than sixty seconds.
Drop the oldest low-severity records first when capacity is exhausted.
If only high-severity records remain, drop the oldest record to preserve the hard bound.
Keep cumulative loss counters outside the evictable queue.
Send a fixed loss-summary event after reconnection.
The forwarder's own transport errors update counters without recursively logging another transport failure.

Batch every 200 milliseconds or when a batch fills.
Use a two-second connection timeout and a five-second request deadline.
Retry with jittered exponential backoff from one second to thirty seconds.
The collector's unavailability never blocks app startup, agent output, or shutdown.
There is no disk spool of unsent network records in the first version.
An app crash can lose the memory queue.
The indicator describes this best-effort behavior.

Retry unacknowledged batches with the same session, process, and sequence identifiers.
The collector suppresses duplicates within its active sequence state.
After a collector crash, duplicate records may remain in files.
Their identifiers let a reader deduplicate them.
Do not claim exactly-once delivery.
On consent revocation, the forwarder rejects stale-generation writes and erases its queues.
The indicator reports Stopped only after the worker connections close.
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
Enforce the tighter disk limit when either limit would otherwise permit more files.
Return explicit invalid-schema, unauthorized, throttled, and full-storage outcomes.
Never echo a rejected payload in an error or collector log.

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
| The collector protocol. | It handles batches, sequences, clock disagreement, duplicates, oversized records, unknown fields, wrong credentials, and partial writes. |
| Collector storage. | It resists unsafe paths and symlinks, rotates each component, preserves acknowledged records, and obeys every disk and session cap. |
| Debug consent. | No connection occurs before consent, after revocation, or from a stale child generation. |
| Destination policy. | Public destinations, changed name resolution, invalid pins, redirects, and proxies cannot bypass the configured policy. |
| Secret screening. | Planted passwords, keys, cookies, overlapping secrets, escaped spellings, split chunks, and late credential registration never appear in buffers or files. |
| Content exclusion. | Console messages, agent output, tool results, stack messages, and synthetic source-file text become omitted-content events. |
| Outages and load. | A down collector, stalled disk, full queue, and noisy agent preserve bounded memory and responsive product operations. |
| Source coverage. | Main, renderer errors, worker failures, server, client, adapter, agent, database, vault, and editor events retain their correct component and session. |
| Desktop authentication. | No password file is required, bootstrap secrets stay private, stale secrets fail, and Sign Out survives reload. |
| Process supervision. | A cold start, occupied port, second launch, child crash, parent crash, reused process identifier, sleep, wake, and forced stop do not create a second owner. |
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

### Stage 1 ships the development app's diagnostics

Define the debug contract, catalogue, and shared screening package.
Build the collector and forwarder as independent Go executables.
Add visible consent and connection status to the current development app.
Ship Electron main diagnostics and website console and error diagnostics through the forwarder.
Keep the existing remote website and sign-in behavior intact.
Support a developer build of the helper without requiring packaged SNLM.
Prove collector-down behavior and secret and content exclusion before a laptop trial.
The exit condition is that the coordinator can read main and renderer files while the owner uses today's development app.

### Stage 2 adds all existing process sources

Add structured server and client producers.
Add adapter, keeper, agent-output, database, vault, and editor capture mappings.
Preserve source filtering ahead of every enqueue.
Add explicit attachment configuration for development processes that the app does not own.
The exit condition is a verified source-coverage matrix for one consent session.

### Stage 3 starts an isolated local installation

Build the desktop control contract and supervisor.
Bundle the database, vault, server, client, website, and editor resources for Apple silicon.
Implement bootstrap recovery, dynamic loopback ports, and automatic enrollment of one local client.
Implement the server-generated local secret and desktop session exchange.
The exit condition is a clean local start without Docker, Vite, or a password file.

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
| Should debug sessions resume automatically after relaunch? | Require consent again while remembering the destination. | Before stage 1. |
| Are suppressed arbitrary log messages acceptable when necessary to exclude file contents? | Ship fixed diagnostics and output metadata from every component. | Before the first collector trial. |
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
