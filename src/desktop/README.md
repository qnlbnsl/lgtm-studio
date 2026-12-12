# The desktop app of LGTM Studio

The desktop app opens the website in a window of its own.
It signs in with the server's password from a file, so the owner types no password.
A link to another site, such as GitHub's device page, opens in the owner's browser.

With a checkout and Docker Compose running, the desktop starts its own website, server, PostgreSQL database, and OpenBao vault.
It installs and enrolls its local client under the desktop application data directory.
On the first launch the desktop downloads the prebuilt OpenPencil editor from the project's GitHub releases.
It verifies the archive checksum before loading the image into Docker.
It reuses that image across Studio updates and builds the website and server separately when their images are missing.
An editor with different build inputs uses a local source build until a matching release is available.
Later launches reopen the same accounts.
The local client runs while the desktop is open.
Selecting a harness in the website starts its installation and login on the chosen client.

Setting a website address opens that website and uses its connected clients.
This also supports a Vite development server on another computer.

## What the window trusts

The Vite server signs its own certificate.
The window trusts that certificate only for the website's host, and only when its SHA-256 fingerprint matches the setting `certificate`.
Every other certificate gets Chromium's own check.

The sign-in runs in an isolated world of the window.
The request carries the website's origin, so the server sets the session cookie that the website uses.
The website's own code never sees the password.

The window may write to the clipboard for the website's copy buttons.
It asks for no other permission.

## Start the single-node desktop

From a checkout, run `npm ci` and `npm start` in `src/desktop` with Docker Compose available.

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

## Connect the desktop to a configured website

The app installs on its own with npm, outside the pnpm workspace.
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

## Debug log shipping

This is temporary development tooling.
An ordinary `npm start` ships nothing, including when debug environment variables are present.
The native window title displays `Debug off` or the destination and connection state throughout the launch.
The server, client, agents, and native services display `Not attached` in this stage.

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
Quit and relaunch to change the debug destination or turn shipping off.
No website setting enables shipping.
The title shows buffered bytes and cumulative losses when the collector is unavailable.
The bounded queue is held only in memory.
Shipping adds at most two seconds to a graceful quit.

The collector writes redacted normal output into `development/<session>/desktop.jsonl` and `renderer.jsonl` below its output directory.
Rotated files retain the record identifiers.
Reconstruct complete messages by process, message identifier, and contiguous fragment indices.
A missing fragment means the message is incomplete.
Collector access permits append only.
Read the files through the receiving computer's ordinary filesystem access.

Delete `debug-shipping.mjs`, the website's `debug-shipping.ts`, their installation calls, and the `start-debug` script to remove desktop shipping.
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
It does not start the later packaged single-node installation.

## What comes later

- The app reads the local secret of the server instead of a password file.
- The app is packaged for macOS, Windows and Linux.
