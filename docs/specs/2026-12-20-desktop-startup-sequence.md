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
See [the profile table](../../src/client/electron/README.md#choose-what-runs-on-this-computer) and [its code](../../src/client/electron/settings.mjs).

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
3. The main window shows the website from the local server.
4. The app remembers Personal.

### Connect

1. The app asks for the server's website address.
2. The app checks that a Studio server answers at that address.
3. The app stops the local server and its client, if the app itself started them.
4. The app starts a local client and enrolls it with that server.
5. The main window shows that server's website, and the person signs in.
6. The app remembers Connect and the address.

Connect uses the main window.
It opens no second window.

### Sign out or switch

1. The app returns to the welcome.
2. The app stops what it started for the previous choice.
3. The app clears the session on this device and nothing else.

The local database of a Personal installation stays on disk.
The client's enrollment with a server stays on disk.
Choosing Personal again opens the same local installation.
Choosing the same server again reuses the same enrollment.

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
The app stops them and exits.
A separately started server keeps running.
This matches [the present close and quit behavior](../../src/client/electron/README.md#close-the-window-or-quit-studio).

## What happens to the profiles

A person no longer sets a profile.
The remembered choice replaces it.

| Present profile | In this design |
|---|---|
| `local` | Personal. |
| `client` | Connect. |
| `dedicated` | It has no counterpart unless the owner wants a choice that shows a server without a local client. |
| `compose` | It stays as a developer switch for the Docker Compose launcher. |

Nothing has shipped, so no existing configuration file needs to keep working.

## How it behaves in each deployment mode

See [the deployment modes](../modes.md).

- **Single node local mode.** Personal is this mode. The app owns the server and the client, and stops both on Stop and Quit.
- **Multi node local mode.** Connect to a server on the local network is this mode. The app owns only the enrolled client. A plain Hypertext Transfer Protocol (HTTP) address loads through the loopback address of pull request 192 so that the microphone works.
- **Single node remote mode and multi node remote mode.** Connect to a hosted server follows the same steps. The app owns only the enrolled client.
- **The website in a browser.** A browser starts nothing. This design changes nothing for it.
- **The sample website.** It starts no processes. This design changes nothing for it.

## Decisions the owner still has to make

**Connect from the server's own computer.**
That computer usually runs a client already.
Enrolling on every Connect would add a second client on the same computer.
One option is to skip enrollment when the address is a loopback address.

**Switching away from Personal while agents work.**
Stopping the local server stops those agents.
The app can ask for confirmation first, as Quit does today, or it can stop them without asking.

**How enrollment gets its invitation.**
Today a person creates an invitation in Machines and gives the client a file that holds it.
See `enroll` in [the native launcher](../../src/client/electron/native.mjs).
Enrolling without that step means the desktop requests an invitation itself after sign-in.
That needs a call the server does not offer to the website today.

**Whether a choice without a local client exists.**
The owner's present lean, stated on 2026-12-20, is that Connect enrolls a client.
The first decision above may create an exception.

## A proposal that is not decided: loopback names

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
- Signing out returns to the welcome, and choosing Personal again shows the earlier local projects.
- With a server started by hand on the same computer, Connect to it and then Stop and Quit leave that server running.
- A voice call works after Connect to a plain HTTP server on the local network.
