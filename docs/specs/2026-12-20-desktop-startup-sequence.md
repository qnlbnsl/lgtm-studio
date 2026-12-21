# What the desktop starts, and when

On 2026-12-20, the owner described how the desktop app starts.
The app starts only what the person's choice needs.
It remembers that choice for the next launch.
This document records that description as a design for a builder.
Nothing in it is built yet.

The owner also decided on 2026-12-20 that this work is separate from the microphone fix in pull request 192.

## Why this design exists

The desktop today selects what it starts from a setting named `profile`.
A person sets it in a configuration file or an environment variable and restarts the app.
No screen offers it.
See [the profile table](../../src/desktop/README.md#choose-what-runs-on-this-computer) and [its code](../../src/desktop/settings.mjs).

The owner did not ask for profiles.
The owner's intent is one choice on the first screen, which the app then remembers.

The present behavior differs from that intent in four ways.

- A fresh installation starts the bundled server and client before the welcome appears.
- Connect opens a second window beside a hidden Personal window, and the local server keeps running behind it.
- The Connect window forgets its session when it closes, and the app returns to Personal.
- A desktop that always opens one existing server needs a hand-edited configuration file.

The second point also means that two separate pieces of code show a server's website.
A fix has to be made in both, and the first version of pull request 192 missed one.

## The startup sequence

1. The app opens and shows the launch window. It starts no server and no client. It reads the remembered choice.
2. With no remembered choice, the app shows the welcome. The welcome offers Personal and Connect. Team joins the welcome when it is built.
3. With a remembered choice, the app repeats that choice without asking.

### Personal

1. The app starts its bundled server and one client.
2. A first run goes through setup.
3. The main window loads the website packaged with the desktop and connects it to the local server.
4. The app remembers Personal.

### Connect and approve this computer

On 2026-12-20, the owner separated signing in from approving a machine.
Connect always uses the main window.
A person can use the server without running a client on this computer.

1. The person enters the server address. Studio checks the product and the contract revision before leaving the current server. A failed check leaves the current session in place.
2. If the person is switching, the app completes the exit steps below. Cancel keeps the original session.
3. The desktop opens its own website and signs the person in to the chosen server. It remembers Connect and the address after successful sign-in, independently of machine approval. If sign-in fails after exit, the proposed recovery is to offer Retry or the welcome. The previous services have already stopped.
4. The server checks whether this computer already has a client. It reuses a valid enrollment. If a client already runs on the server's own computer and this is that computer, the server refuses a duplicate and returns the existing machine identifier. Machines shows one entry for this computer regardless of who started the client.
5. If a request is pending or canceled, Studio shows its current state. When there is no client or request, Studio requests an invitation automatically after sign-in if the person's permissions allow it. Machines shows the new request as pending. The person does not have to transfer an invitation file.
6. **Approve** completes enrollment and allows the local client to work. **Cancel** invalidates the pending invitation and leaves a **Canceled** entry. **Request again** starts a fresh request. Reopening Connect preserves that choice.

The server must check for a duplicate again when it accepts enrollment, including simultaneous attempts.
The address of the desktop window alone cannot identify this computer because the desktop can also forward a remote server through loopback.
The builder must establish how the server verifies that this is the same host.
The [machine contract](../../src/contracts/proto/lgtm/v1/clients.proto) distinguishes a trusted server host from an address used for display.

[Machines](../../src/frontend/src/screens/add-client.tsx) already requests invitations and approves clients.
Revoking a token removes a waiting client under the current contract.
The design therefore needs a record of the canceled request that survives revocation.
An unapproved request never authorizes agent work.

### Sign out or switch

On 2026-12-20, the owner chose a warning before leaving a session when local work would stop.
The warning names the affected work and what an immediate stop could lose.
It appears before the app stops services or clears the session.

- **Stop now** stops the services the app started, even if the leads have unfinished work.
- **Clean exit** asks all affected leads to save the state needed to resume and close down their work. The app waits for confirmation before stopping its services. A request to stop alone does not prove the work was saved.
- **Cancel** leaves the session and its services in place.

If a lead cannot finish, the proposed behavior is to show which lead is still waiting and offer Cancel or Stop now.
Cancel prevents further shutdown steps. It cannot undo work a lead has already saved or closed.

After exit, the app clears this device's session for the previous server.
Sign out clears the remembered choice and returns to the welcome.
Switch continues with the new choice.
The Personal database and approved enrollments stay on disk.
Returning to Personal opens the same installation.

## Rules that hold in every step

**The app stops only what it started.**
A server that a person or another program started is an address for Connect and nothing more.
This holds when that server runs on the same computer at a loopback address.
The app never stops, restarts or reconfigures it.

**One server at a time.**
The local server and a connected server are never both in use by one desktop.
The owner stated on 2026-12-20 that a person works with one server at a time.
A session cookie of one server therefore never meets another server's cookie.

**Closing the window keeps the work running.**
The app stays in the tray, and its services keep running, so agents continue.

**Stop and Quit ends the services that the app started.**
When work would stop, the proposal is to offer the same three choices as Sign out.
The app exits only after Stop now or a completed Clean exit.
With no affected work, the app stops its services and exits directly.
A separately started server keeps running.
See [the present close and quit behavior](../../src/desktop/README.md#close-the-window-or-quit-studio).

## What happens to the profiles

A person no longer sets a profile.
The remembered choice replaces it.

| Present profile | In this design |
|---|---|
| `local` | Personal. |
| `client` | Connect. |
| `dedicated` | Connect works without an approved local client. |
| `compose` | It stays as a developer switch for the Docker Compose launcher. |

Nothing has shipped, so no existing configuration file needs to keep working.

## How it behaves in each deployment mode

See [the deployment modes](../modes.md).

- **Single node local mode.** Personal is this mode. The app owns the server and the client, and stops both on Stop and Quit.
- **Multi node local mode.** Connect to a server on the local network is this mode. The app stops only a client it started after approval. A plain Hypertext Transfer Protocol (HTTP) address loads through the loopback address of pull request 192 so that the microphone works.
- **Single node remote mode and multi node remote mode.** Connect to a hosted server follows the same steps. The app stops only a client it started after approval.
- **The website in a browser.** A development browser starts nothing. The released interface ships in Electron.
- **The sample website.** It starts no processes. This design changes nothing for it.

## Deferred on 2026-12-20 — names for loopback previews

The owner kept the current port arrangement for this work.
The [feature list](../features.md) records the proposal for later.

Pull request 192 gives each port of a plain HTTP server a loopback port of its own.
The owner suggested on 2026-12-20 that the desktop could use loopback names instead.
Chromium treats a name that ends in `.localhost` as this computer and as a secure address.
The desktop could then answer on one port and choose the server's port by name.
Each preview would get a name and cookies of its own.
The server would keep one port for each preview and would not change.
A browser without the desktop would keep using ports.

One point is unchecked.
The website and its preview frames must count as one site, or a frame loses its cookie.
Names under one shared parent name are expected to count as one site.
A builder checks this in the pinned Electron before relying on it.

This proposal touches the same code as the startup sequence, so it fits the same piece of work.
It is not needed for the startup sequence.

## What this design leaves out

- Team has no behavior here, because Team is not designed.
- The steps a person follows to deploy a server are a separate document.
- The launch window and its animation stay as they are.

## How a builder checks the result

- A fresh installation shows the welcome with no server process and no client process running.
- Choosing Personal starts both, and the next launch opens Personal without the welcome.
- Choosing Connect from Personal ends the local server process, and the main window shows the connected server.
- The next launch after Connect opens that server without the welcome and starts no local server.
- A canceled request survives a restart. Request again and Approve enroll the machine once.
- Failed product or contract checks leave the previous session running. A later sign-in failure offers a way back to the welcome.
- A remote server reached through a local forwarder does not claim the desktop is the server host.
- Cancel during a switch, sign-out or quit leaves Personal and its leads running. Stop now exits immediately. Clean exit waits for leads and restores their saved work on return.
- Signing out returns to the welcome, and choosing Personal again shows the earlier local projects.
- With a server started by hand on the same computer, Connect to it and then Stop and Quit leave that server and its existing client running. Machines shows the existing client once.
- A voice call works after Connect to a plain HTTP server on the local network.
