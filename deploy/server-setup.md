# Set up the dedicated server on Linux

Use the Linux amd64 server archive from the same release as this guide.
It includes the server, its web server, the editor, the review browser, PostgreSQL and OpenBao.
The server image also contains the installer and runner downloads.
The host needs neither a source checkout nor a compiler.
Startup uses local images and does not pull from a registry.

This creates a separate workspace.
It leaves the desktop's SQLite workspace and existing Compose installations in place.
One server coordinates the workspace.
It can run with no runners, with a runner on this host, or with runners on other computers.
The server host must stay awake for those runners to coordinate.
It serves no website, because the desktop carries the interface.
Connecting the desktop to this server does not move local history, keys or approvals.

## Check the host and the release

Use a trusted Linux amd64 host with a local Docker Engine 28 or later and Docker Compose 5.5 or later.
Use Bash, GNU core utilities, tar, gzip, awk, grep, curl, jq, flock, Python 3 and the `ip` command.
Install missing prerequisites through your usual system administration process.
The launcher never installs Docker or requests elevated privileges.
Access to Docker grants extensive control over the host and access to the server password.
Use a private directory and a trusted operator account.

Compare the archive's `sha256sum` with the checksum published for this release before extracting it.
Keep the original archive for recovery.
In a new private directory, extract the archive with `tar -xzpf` followed by its filename.
Preserving permissions lets the OpenBao container read its configuration.
Enter the extracted `lgtm-server-vX.Y.Z` directory and run these commands.

```bash
sha256sum --check SHA256SUMS
./server.sh init
```

The first command checks the extracted files.
The second creates a private sibling directory called `lgtm-data`.
It generates a unique project name and a server password.
Open `../lgtm-data/stack.env` privately in an editor to get the password.
Keep the file at mode 600 and its directory at mode 700.
Never put the password in a command, diagnostic report or log.

## Choose ports and start the services

The server defaults to port 8787 for Hypertext Transfer Protocol (HTTP).
It uses port 8788 for Hypertext Transfer Protocol Secure (HTTPS).
The encrypted display ports default to 8790 through 8809.
The plain display ports default to 8830 through 8849.
If another installation uses these ports, append unused values to `stack.env`.
For example, a second installation could use these ranges.

```text
LGTM_WEB_PORT=17887
LGTM_WEB_HTTPS_PORT=17888
LGTM_DISPLAY_PORTS=17890-17909
LGTM_DISPLAY_PLAIN_PORTS=17930-17949
```

The display ranges should have the same length, up to 20 ports.
Keep one assignment per setting.
The launcher ignores exported Studio and Compose settings.
For a replacement password, use a long, random string of letters, digits, dots, underscores, tildes and hyphens.

Run `./server.sh` to review the changes.
Starting loads six versioned images, creates the project networks and a persistent database volume, and starts the services.
The containers restart with Docker unless you stop them.
An upgrade may also change the database schema.
Confirm the start with the following command.

```bash
./server.sh start --confirm
```

The launcher waits for healthy services and prints the server addresses.
The first start may take several minutes.
In the desktop, choose **Connect**, enter a printed address and sign in with the generated password.
For HTTPS, trust the local root certificate `../lgtm-data/state/web-root.crt` on the desktop's computer first.
A remote administrator can forward the two server ports to the same local ports through a Secure Shell tunnel.
Use `./server.sh stop --confirm` to remove the containers and networks while keeping the state and database.
Always use the release launcher to start the stack again.

## Connect another machine

The default start publishes ports only on loopback.
For runners on other computers, prefer an HTTPS proxy on the same host with a certificate the runners trust.
Set `LGTM_WEB_PUBLIC_ORIGIN` in `stack.env` to the public HTTPS origin.
Use a lowercase host name and omit the path and trailing slash.
Forward to the loopback HTTP port using cleartext HTTP version 2.
Preserve the host header and stream both directions without buffering.
Run `./server.sh start --confirm` again.
Configure the proxy and firewall separately.

On an isolated, trusted local area network (LAN), `./server.sh start --lan --confirm` publishes the server and plain display ports on every interface.
Anyone with network access to the host can reach these ports.
Plain HTTP can expose credentials and invitations to interception or tampering.
Keep it off untrusted networks and the public internet.
A subsequent `./server.sh start --confirm` returns the stack to loopback.

For a proxy, save its full address in **Settings** under **Remote access**.
Include the path prefix if the proxy serves Studio under one.
For the trusted LAN, connect the desktop to the printed network address or save that address in **Remote access**.
Verify the route from the runner computer before issuing an invitation.
To install a runner on the server host itself, keep the stack on loopback and select **Install on the server computer** in the dialog.

1. In **Machines**, choose **Add runner**.
2. Choose Linux on amd64 or arm64, or macOS on Apple silicon.
3. Confirm the address that the runner will use.
4. Run the displayed command in a terminal as the user who will run the agents.
   It checks the downloaded installer and the files it installs.
   It sets up a systemd user service on Linux or a launch agent on macOS.
   Use a Linux session with a running systemd user manager or a signed-in macOS desktop session.
5. At the hidden prompt, paste the private invitation from the dialog.
   It works once and expires after 15 minutes.
   Keep it out of commands, chats and logs.
   Clear the clipboard after pasting.
6. Verify the pending machine, choose its name and roles, and approve it.
   Closing the dialog before approval cancels the pending invitation when the server receives the cancellation.

A runner needs no database password or vault key.

## Choose what a runner may do

As of 2026-12-24, the Machines and Tests screens offer Agents, Tests and Preview.
At least one role must stay on.
The invitation and approval forms start with all three roles selected.
Preview follows Agents until you change Preview yourself.
Switching off Agents leaves only Tests selected by default.
The upgrade enables Preview on existing agent runners and their open invitations.
Personal setup enables all three roles on its own computer.
The same permission checks apply in all four [deployment modes](../docs/modes.md).

Preview alone can share an existing local website.
A command in a checkout requires both Agents and Preview.
A Test runner needs no agent harness.
Removing Preview closes the frames and stops the commands that Studio started.

## Share a running website

1. Start the site on the Linux runner under the runner account.
   The site can listen on loopback or on all interfaces, using Internet Protocol version 4 or 6.
   The runner always connects over loopback.
2. In the project's Settings, open Previews.
   Select the machine and “Already running”.
   Enter the name and port, then add the preview.
3. Open the preview and run the displayed `lgtm-runner share-preview <preview-id> <port>` command on that machine.
   Use the same state directory as the running runner.
4. Choose “Share site”.
   Anyone with access to the frame can interact with the application.

The registration covers one listening socket.
If multiple local listeners share the port, registration fails.
Signing out, changing the password or reaching the session expiry closes that session’s display ports and sockets.
A site restart needs a fresh registration.
Stopping the share leaves the application running.
Run `lgtm-runner unshare-preview <preview-id>` on the runner to withdraw the registration.
The runner checks the registration every second.
Other operating systems refuse local registration because the runner cannot verify the socket owner there.

Keep the display ports available to the viewer.
A proxy in front of those ports must preserve the frame origin and pass WebSocket upgrades for hot reload.
The runner's application port stays private.

## Back up and upgrade

Finish outstanding work and pause runners first.
Run the following command from the current release.

```bash
./server.sh backup --confirm
```

This stops the project and leaves it stopped.
It saves the PostgreSQL volume, including the vault database, together with the state directory, website settings and release identity.
The state includes the vault key, credentials, certificates and workflows.
Keep the printed backup directory private.
Check its `SHA256SUMS` and store an encrypted copy off the host.
Never delete the volume or the state directory to repair a start.

For an ordinary backup, start the current release again.
For an upgrade, verify and extract the newer release alongside the old one.
Enter the new release directory and run `./server.sh start --confirm` without another `init`.
Repeat the LAN option only if you still want it.
The launcher requires a stopped backup before changing versions.
It refuses a downgrade.
Check sign-in, machine identities, project history and runner connections before resuming work.
If a migration or health check fails, leave the original backup intact.
Stop the project from the new release and diagnose the failing phase before retrying.

## Recover on an empty host

Keep the original server and runners offline.
Use a trusted, verified backup and the matching release archive.
Extract the release under a new private parent directory.
From inside the extracted release, run the following command with the backup directory in place of the placeholder.
Skip `init` during recovery.

```bash
./server.sh restore BACKUP_DIRECTORY --confirm
```

Recovery creates a new project and restores both parts of the backup.
It refuses to overwrite an existing installation.
A failed restore must remain offline.
Retry in a fresh directory with a verified backup.
Start the restored project on loopback and verify its identity and records before reconnecting runners.
Never run two servers with the same restored identity.
Rolling back server or runner history is unsupported and can repeat completed work.
After any loss of history, remove revoked enrollments and remove and re-enroll every affected runner with fresh state.
