# The LGTM Studio desktop

On 2026-12-12, the owner chose a lightweight local installation and a separate dedicated server distribution.
A fresh desktop opens the bundled website after the local server is ready.
The server keeps SQLite and protected secrets in the private `native/server` directory under the application's data directory.
The desktop protects a random website password with Electron's operating system key store.
The window receives only a session cookie that its scripts cannot read.
On Linux, the server also needs `secret-tool` and an unlocked Secret Service keyring.
If the key store is locked, unlock it and reopen Studio.
Keep the encrypted password and the server's protected files together when preserving an installation.

## Choose what runs on this computer

Set `profile` in `desktop.json` inside Electron's user data directory, or set `LGTM_DESKTOP_PROFILE`.
Environment variables take precedence.
A checkout also reads `local.json` beside `main.mjs` when there is no `desktop.json`.
Quit Studio before changing profiles.

| Profile | What Studio starts |
| --- | --- |
| `local` | The app starts the packaged server and, by default, one client. It serves the website and OpenPencil assets on separate loopback ports. |
| `client` | The app runs one enrolled client and opens the configured website. The existing server keeps its own storage. |
| `dedicated` | The app opens the website of an existing deployment. The operator starts and stops that server separately. |
| `compose` | The development launcher starts the existing Compose project and its local client. The stack keeps its PostgreSQL database and OpenBao vault. |

For a local host, set `role` or `LGTM_DESKTOP_ROLE` to `single`, `both` or `server`.
The default is `single`.
The `server` role omits the client.
The `both` role labels a host with a local client as a multi-node installation.
Use Machines to enable incoming client connections explicitly.
The default tray label changes to “Server + Client” when the host saves that choice.
The website stays on loopback.
The same server keeps its SQLite database.

To run a client against another server, set `url` or `LGTM_DESKTOP_URL`.
Set `clientURL` or `LGTM_DESKTOP_CLIENT_URL` if the invitation names a different machine endpoint.
The default client directory is separate for each server address.
Use `clientDir` or `LGTM_DESKTOP_CLIENT_DIR` for an existing, private enrollment directory.
Stop any other service that owns that directory first.
For a fresh enrollment, set `tokenFile` or `LGTM_DESKTOP_TOKEN_FILE` to a private file containing the one-use invitation.
The app sends it through the client's standard input.
Approve that machine on the server.
The app reuses the enrollment on later launches.
A website address on its own keeps the original window-only behavior.

## Set up local agents and tests on Windows

Use Windows 11 with Windows Subsystem for Linux 2 and mirrored networking already enabled.
The desktop checks the dedicated Linux worker before asking for an invitation.
Choose “Set up Linux worker” to verify and import the bundled distribution named `LGTM-Studio`.
The worker keeps its repositories under its private Linux home.
Windows drives and Windows process execution are disabled in this distribution.
The app checks access to the local server and isolation for agents and test jobs before enrollment.
The worker is the only local client in this mode.

“Cancel” exits without importing a worker.
“Open server only” skips the client for this launch.
“Try again” repeats the checks after a failed prerequisite.
Studio leaves existing distributions and Windows settings alone.
It cannot upgrade an incompatible worker in place.
Preserve the existing installation if an import failed or a version check fails.
The separate client-only profile uses a native Windows client for an existing server.
It does not enable isolated Windows agent or test execution.

## What appears at launch

The desktop opens a centered launch window that measures 576 by 360 pixels.
The window plays the LGTM Studio animation, with the animation, icon and Inter font loaded from the `launch` folder.
The bottom right shows the current startup step.
The Studio window replaces the launch window after the animation finishes and the website paints its first screen.
The system setting for reduced motion skips the animation.

The startup steps differ by profile.
A local or compose profile shows the steps of starting the local services, then the website's steps.
A client or dedicated profile shows the website's steps, including the session check and the sign-in reload.

If the website fails to load, the Studio window replaces the launch window at once and offers **Try again**.
If the website has not painted after 30 seconds, the Studio window replaces the launch window as it is.
Escape closes the launch window.
A local, compose or client profile keeps starting in the background, and the tray reopens it.
A dedicated profile has no tray, so Escape quits Studio, except on macOS, where the Dock reopens it.
Set `LGTM_DESKTOP_DEBUG=true` to label the startup step with `debug true`.

## Close the window or quit Studio

Closing a window with a managed role hides it and leaves the services running.
Use “Open Studio” from the tray or launch the app again to return to the same window.
The tray identifies the configured roles even while a client is disconnected.
A window that only displays a dedicated website has no background role.

“Quit” checks for work and other clients before asking for confirmation.
“Cancel” keeps the services running.
“Stop and Quit” requests a stop for local agents and test runs assigned entirely to this computer.
Shared test runs rely on local client shutdown to avoid cancelling other machines' work.
The native server stays available until the local client exits.
A remote server or a separately managed Compose stack keeps running.
Sleep and power loss still make this computer unavailable.

## Run the desktop from a checkout

Run `npm ci` in `src/desktop`.
For a native development launch, set `LGTM_DESKTOP_RESOURCES` to the absolute path of the unpacked release resources and run `npm start`.
The directory contains `bin/lgtm-server`, `bin/lgtm-client`, `bin/lgtm-log-forwarder`, `web/index.html`, `editor/index.html` and `client-downloads/`.
Windows binaries use the `.exe` extension.
Windows also needs `worker/rootfs.tar` and its adjacent `.sha256` file.
The static editor runs through the server's frame handler.
The separate headless editor tools are outside this bundle.

For development with Docker Compose, run `LGTM_DESKTOP_PROFILE=compose npm start`.
Existing `single-node` stack files and staged image manifests keep selecting the Compose launcher.
A packaged app without that launcher preserves the old profile and explains how to reopen it.
An explicit `local` choice starts a separate workspace.
Changing profiles never transfers the database, protected secrets or client identity.

Run `node --test *.test.mjs` in this directory on Linux with loopback sockets available.
The launch window test, `launch.test.mjs`, also needs the root dependencies of the repository for Playwright.
Set `STUDIO_TEST_WEB` to the production website build directory to exercise its actual assets during the startup tests.
The Windows fixtures simulate the client program and its guest status.
They never import a distribution.

## Stage an unpacked desktop with local images

Use a trusted checkout and matching images already installed in the local Docker engine.
The server and website share a tag.
The editor has its own tag and runs on Linux x86-64, including on Arm hosts with emulation.
The other images must match the host architecture.
Docker must also have the exact PostgreSQL and OpenBao images pinned in `deploy/compose.yaml`.

From the repository root, substitute the installed tags and a new output directory.
Use an installed Electron executable and Docker Compose with support for `!reset`.

```sh
bash deploy/stage-desktop.sh ./studio-app SERVER_AND_WEB_TAG EDITOR_TAG
electron ./studio-app/src/desktop
```

Staging records the local image identifiers in `studio-app/deploy/desktop.images`.
It does not bundle images, Electron, or user data.
Keep the directory layout intact.
Launch stops before database preparation if a required image is missing or has changed.
The staged app never builds or pulls stack images.
It uses the same application data directory as the checkout.
Close the other desktop before starting it.
A configured website still bypasses local startup.

Run `bash deploy/test/desktop-prebuilt.sh` for the offline test with simulated Docker commands.
Set `COMPOSE_BIN` to the absolute path of a standalone Docker Compose executable to also check the merged configuration offline.

## Switch between Personal and a running Studio server

In the packaged local app, choose Connect and enter the full server website address, including its protocol and port.
The desktop opens a separate window for that server.
Use the server password in that window.
The window uses the server website and has no local desktop integrations or Personal cookies.
Sign out and close that window to return to the chooser.
Choose Personal on this computer to open the local installation.
If you signed out of Personal, use “Sign in to local Studio” in the desktop menu.
Connecting the website does not enroll the laptop as a worker.
Use Machines to add a worker.

Voice works over HTTPS and over plain HTTP, in Connect mode and with a configured website.
A server over HTTPS needs a certificate this computer trusts.
Chromium offers the microphone only to a secure page, and a plain HTTP network address is not one.
The desktop therefore opens such a server from a loopback address on this computer.
Each port of the server's host gets a loopback port of its own, so preview frames stay on the same site as the website and keep their cookies.
The server still receives its own address, and the window title, the sidebar and the microphone prompt name the server.
The loopback ports close with the connected window, or with the app for a configured website.
An enrolled client still joins the server at the server's own address.
This applies to a server on the local network in multi node local mode.
A hosted server uses HTTPS and opens at its own address.
Keep the connected window in focus when you start the call and approve the microphone prompt.
On a Mac, approve Studio’s prompt and the separate macOS microphone request.
If macOS has already refused access, enable LGTM Studio in System Settings under Privacy & Security, Microphone.
Quit Studio completely and reopen it after changing that setting.

## Where the website's files come from

The owner decided on 2026-12-20 that the desktop downloads the website and keeps its copy current.
The website is published separately from the server.
Set `websiteSource` in `desktop.json`, or `LGTM_DESKTOP_WEBSITE_SOURCE`, to the address where the website is published.
Without that setting, the desktop takes the website from the server it connects to.

A website build writes `bundle.json` beside `index.html`.
That list names every file of the website with its size and its SHA-256 hash.
Each time the page loads, the desktop asks the website's address for the list.
If the list changed, the desktop downloads the changed files before it shows the page.
It checks every file against its hash, and it never serves a file that does not match.
It serves the checked files from memory, so a later change to the folder on disk cannot reach a page.
The copy lives in `website-copies` inside Electron's user data directory, with one folder for each website address.

The desktop serves the copy from the loopback address described above.
Calls, streams, the voice connection and previews still go to the server.
If the website's address cannot be reached, the desktop uses the last copy that passed every check.
If that address answers without a usable list, or an update cannot be downloaded, the server serves its own website for that page load.
The last good copy stays in place for a later load that cannot reach the address.

This applies where the desktop opens a server from a loopback address, which is a plain HTTP server on the local network in multi node local mode.
A server over HTTPS serves its own website to the desktop.
Personal uses the website files packaged with the app, in single node local mode.
A browser always loads the website from the address it was given.

## Connect the desktop to a configured website

The app installs on its own with npm, outside the pnpm workspace.
A link to another website opens in the user's browser.
For a configured website or a development stack, the password file signs the window in through an isolated execution context.
The website's own code cannot read the password.
The window permits clipboard writes for the website's copy buttons.
The certificate setting pins the development website's Secure Hash Algorithm 256-bit fingerprint for its own host.
A computer that only runs the app needs Node and this folder, and no other package of the repository.

1. On the computer that serves the website, start the server stack, then start the website with the server behind it:

   ```
   cd src/frontend
   LGTM_SERVER_BEHIND=http://127.0.0.1:<server port> pnpm dev
   ```

   The server must accept the website's origin.
   For the stack in `deploy/`, set `LGTM_WEB_PUBLIC_ORIGIN` to the Vite server's address, such as `https://<host>:4179`.

2. On the same computer, print the fingerprint of the Vite server's certificate:

   ```
   openssl x509 -in src/frontend/.cert/cert.pem -outform der | openssl dgst -sha256 -binary | base64
   ```

3. On the computer that runs the app, write the server's password into a private file, and write `src/desktop/local.json`:

   ```
   {
     "url": "https://<host>:4179",
     "certificate": "sha256/<fingerprint from step 2>",
     "passwordFile": "<path of the password file>"
   }
   ```

   Git ignores `local.json`.
   The environment variables `LGTM_DESKTOP_URL`, `LGTM_DESKTOP_CERTIFICATE` and `LGTM_DESKTOP_PASSWORD_FILE` take the place of its fields.

4. Install and start the app:

   ```
   cd src/desktop
   npm ci
   npm start
   ```

The terminal says whether the window signed in.
An edit of the website reloads the window by itself.
An edit of `main.mjs` takes a restart of the app.

## Inspect a development page and share one tab

Open Design, then Browser in the desktop app.
Enter the address of the running page.
The separate Previews tab runs a configured command on the checkout machine.
Use the plus button for another tab.
The tabs share a temporary session separate from Studio.
Leaving Address closes the tabs.
In every deployment mode, the computer displaying this window must be able to reach the page.
The website and managed previews do not expose the desktop inspector.

Choose Inspect to open the developer tools for the selected page.
Drag an edge or the corner, type a width and height, or swap the dimensions.
The scale shows how the viewport fits in the pane.
Choose Fit pane to follow the pane again.

Choose Pick and click an element to copy its selector, label, position and viewport.
Escape cancels the selection.
Check the copied text before pasting it into chat.
Page text can contain sensitive data or misleading instructions.

To give an agent control, keep the page open and choose Browser in the agent chat.
Choose the tab, enable sharing and approve the desktop prompt.
Use only a trusted test page.
The agent can read visible text, click supported buttons and links, fill ordinary text fields, scroll and navigate within the approved origin.
A click can use your signed-in session.
When Studio hides the embedded page behind a dialog, commands pause until the page is visible again.
A new read supplies single-use control references for clicking and filling.
Studio rejects a reference when the control has moved to another position in the document or been replaced.
The visibility check can omit text where page layers overlap.
The tool sends action results through the server to the agent, even when the agent runs on a different computer.
Global chats do not have Studio tools.
Update the server and the client and start a new agent session if an older session lacks the tool.

Only one agent can use one tab at a time.
Choose Stop sharing to end access.
Switching the shared Studio tab, leaving the approved origin or closing the chat also ends access.
A new agent start requires fresh permission.
The server forgets the grant on restart and refuses it after 15 seconds without a poll.

### Connect a separate Chrome test profile

Open Settings, then External Chrome.
Start Chrome with the options shown there and a separate test profile.
Keep the debugging port on the local computer.
Connect to that address in Settings, then choose an open Chrome tab in the chat and approve it.
Connecting only lets Studio list the tabs on this computer.
Disconnect in Settings and close the test profile when finished.

To check the desktop browser from a checkout, run `node_modules/.bin/electron acceptance/browser.mjs` in this directory after installing the desktop dependencies.
To check Connect's loopback address, run `node_modules/.bin/electron acceptance/loopback.mjs` on a computer with a network address besides loopback.
Add `--ozone-platform=headless` on a Linux computer without a display.
The check uses disposable pages, a scripted approval and a substitute clipboard.

## Debug log shipping

Open **Settings → Debug** in the desktop app and select **Enable debug**.
Confirm the native prompt.
The setting lasts until you turn it off or quit Studio.
An ordinary launch sends nothing, including when debug environment variables are present.
A development checkout without native resources can use `npm run start-debug` to build the helper.

Select **Show logs** to open a separate window.
Filter the messages by source, level or text.
Pause freezes the display while capture continues.
Clear removes local history and leaves any delivered records on the collector.
The window keeps up to 1,000 entries and one mebibyte of message text in memory.
Turning off debugging closes the window and clears its history.

Every desktop profile can record the Studio console and request status.
Request events omit query strings, headers and bodies.
The native profiles also include selected structured events from the server and client processes that the app starts.
A dedicated website viewer cannot read the logs of a server on another machine.
Separate containers and remote clients need their own capture settings.
The embedded development browser and raw agent conversations are outside this capture.
The helper screens registered secrets, but console messages may still contain private information.

### Send new desktop logs to a collector

Run this command from the repository root on the receiving computer.
Replace the placeholders with a private interface, a port and paths that belong to the receiver.

```sh
go run ./src/debuglog/cmd/lgtm-log-collector --listen <private-interface>:<port> --dir <private-log-directory> --pairing-file <new-pairing-file>.json
```

Transfer just the pairing file to the desktop over a trusted channel.
Keep the file private to its owner.
On macOS and Linux, use `chmod 600` on the file if needed.
The file contains an upload credential, the collector address and the certificate fingerprint.
Enter the exact printed address and port under **Remote logging**.
Select **Choose pairing file** and confirm the destination in the desktop prompt.
Studio sends only new records.
**Disconnect** returns to local capture.
The collector never receives control of the browser.
The settings are local to the desktop in every deployment mode.
The ordinary website has no desktop controls.

### Start a development session from the command line

Start a collector from the repository root on the receiving computer:

```sh
go run ./src/debuglog/cmd/lgtm-log-collector --listen <private-interface>:<port> --dir <private-log-directory>
```

Choose a literal private interface that the laptop can reach.
Restrict the computer's firewall to the intended laptop.
The directory must be new or private to its owner.
The collector provisions a private certificate and credential in a sibling directory ending in `-credentials`.
Keep that directory to preserve the pin across collector restarts.
The collector prints one complete command to paste into a shell in `src/desktop` on the Mac.
Paste the whole command, including its credential input block.
The launcher writes that input into a private temporary file.
The credential never becomes a process argument.
The file is removed when the app exits.

The debug launcher needs a full repository checkout and Go in addition to the ordinary desktop prerequisites.
The temporary helper supports Linux and macOS.
It builds the temporary helper before launching the existing development app.
The printed command uses `npm run start-debug -- --debug=<host>:<port>` with the certificate pin and credential provisioning included.
A developer who already has a private credential file can instead run:

```sh
npm run start-debug -- --debug=<host>:<port> --debug-pin=sha256/<certificate-fingerprint> --debug-credential-file=<private-credential-file>
```

The website address, its certificate setting, and the password-file sign-in keep their existing behavior.
The password file must also be private to its owner for debug screening.
The desktop settings can disconnect a running session.
Changing launch arguments requires a relaunch.
The title shows buffered bytes and cumulative losses when the collector is unavailable.
The bounded queue is held only in memory.
Shipping adds at most two seconds to a graceful quit.

The collector writes redacted normal output into `development/<session>/desktop.jsonl` and `renderer.jsonl` below its output directory.
Rotated files retain the record identifiers.
Reconstruct complete messages by process, message identifier, and contiguous fragment indices.
A missing fragment means the message is incomplete.
Collector access permits append only.
Read the files through the receiving computer's ordinary filesystem access.

The independent helper, collector, tests, and contract live under `src/debuglog/` and `src/contracts/proto/lgtm/debug/v1/`.

### Attach the server and client to this launch

The collector's printed command includes `--debug-session=<32-lowercase-hex-session-identifier>`.
The desktop title also displays that session identifier throughout the debug launch.
Use the same identifier when starting the server and client as documented in `deploy/README.md`, under "Temporary debug log shipping".
A manually assembled desktop command can supply that flag too.
Without it, the desktop creates a fresh session identifier for its own launch.
An ordinary desktop launch still ignores debug environment variables and ships nothing.
The server and client accept an explicit destination environment variable for their foreground launches.

The collector's `server.jsonl`, `client.jsonl`, `adapter.jsonl`, and `agent.jsonl` files then sit beside `desktop.jsonl` and `renderer.jsonl` in the same session directory.
The client attaches captured adapter reports and agent and tool text.
Agent records retain the agent and start identifiers.
Existing database, vault, editor, and keeper streams have explicit capture commands in the deployment instructions.
These processes do not attach merely because the desktop has a debug flag.
This development attachment behavior is the same in all deployment modes.

## Browser permissions for a lead

On 2026-12-15, Studio added a desktop listener for the active repository,
project or team lead. The import agent uses the repository lead's role.
The lead can request a new tab with the browser tool's `open` action and a web address.
By default, the desktop switches to the Browser view.
An explicit `focus: false` leaves the new tab in the background and does not grant access.

In Personal mode, the desktop can remember read permission for a site.
A rule belongs to one Studio server, protocol, hostname and port.
The owner can include subdomains or trust local development sites in Settings.
Each new share needs separate permission to interact, except for verified managed previews.
Switching tabs, closing the share or leaving the site revokes the active grant.
A site permission never grants access to Chrome.
External Chrome requires the owner's connection in Settings and explicit tab sharing.

Connect uses a dedicated browser bridge.
It cannot expose Personal settings, logging or external Chrome.
An agent's remote loopback address needs a verified preview route.
The desktop must never substitute the laptop's loopback for a remote client's service.
A website opened outside the desktop has no native browser bridge.
