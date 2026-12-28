# The four deployment modes

The owner decided on 2026-12-08 that Studio has four deployment modes.
Their names describe the number of runner machines and where the server lives.
A runner is the program on a machine that runs agents and owns repository folders.
A browser or desktop window that displays the interface is not another runner node.
Containers that hold the server's dependencies do not add runner nodes.

| Mode | Server | Runners |
|---|---|---|
| Single node local mode (SNLM) | The server runs on the person's computer. | The runner runs on that same computer only. Personal promises this mode. |
| Multi node local mode (MNLM) | The server runs on the person's computer or local network. | Runners run on several machines on that network. |
| Single node remote mode (SNRM) | The server is hosted elsewhere. | The runner runs on one machine of the person's. |
| Multi node remote mode (MNRM) | The server is hosted elsewhere. | Runners run on many machines. |

Every design says how it behaves in each mode where it differs.
The terms local and remote describe the server's placement relative to the person's computers.
They do not describe whether a model vendor runs locally.
The number of accounts, agents, windows or containers does not determine a mode.

## The storage choice is separate from the runner count

On 2026-12-12, the owner chose SQLite for a fresh desktop installation.
It can stay in use when the owner adds a second runner.
The laptop remains the only server in that configuration.
A dedicated server package uses PostgreSQL and OpenBao through Docker Compose.
See [the design of the installation paths](specs/2026-12-12-desktop-and-server.md) for switching, enrollment and release checks.

## Paths present in the repository on 2026-12-24

This mapping is based on reading the linked source and deployment instructions.
It does not claim that each mode has been tested as a complete product.

| Path | Mode and present boundary |
|---|---|
| [Personal on the welcome](../src/client/ui/src/screens/setup.tsx), in `Welcome` | Personal promises SNLM. In the desktop app, it starts the server and the runner of this computer. On a page from a web server, it connects to the server behind that page, which can be a server of any mode. |
| [The stack in `deploy/`](../deploy/README.md) | The stack serves no page. The desktop connects to it. The container stack and separately installed runners support deployment across machines. The owner's first-run test used MNLM. Running the stack and its only runner on the same computer gives the single node local topology. A stack hosted elsewhere with one runner is SNRM, and with many runners is MNRM. |
| [The packaged desktop](../src/client/electron/README.md) and [its profile selection](../src/client/electron/settings.mjs) | A fresh local installation starts the bundled server and runner without Docker in SNLM. Enabling runner access in Machines lets another machine join the same server in MNLM. The host must stay awake and Studio must keep running. |
| [The desktop connected to a separate server](../src/client/electron/README.md#choose-what-runs-on-this-computer) | The client profile runs an enrolled runner. The dedicated profile opens the interface only. The location of the server and the number of enrolled runners in use determine the mode. |
| [The desktop development launcher](../src/client/electron/single-node.mjs) | The Compose profile still uses Docker. Existing local stacks keep their own database and accounts. Switching to the local profile creates a separate workspace. |
| [Remote access for the stack](../deploy/README.md#reach-the-stack-from-another-computer) | Access over the local network enables MNLM runners. A hosted server with one runner is SNRM, and a hosted server with many runners is MNRM. A phone viewing the website does not change the runner count or move the server. |

The stack's Remote access instructions cover local-network publication and a proxy for a public address.
[Join-address selection](../src/server/internal/machines/tokens.go), in `joinAddress`, uses the saved public address first, then the page address, then the configured server address.
A join address must be reachable from the joining runner.
A loopback address reaches only the computer using it.

## A browser page from your own web server

The interface can also be [a static site on your own web server](../deploy/README.md#host-the-interface-on-your-own-web-server).
The web server passes the calls on to the stack.
The place of the web server does not change the mode.
The place of the Studio server and the number of runners still decide it.

## Why the first-run distinction matters

The first-run test on 2026-12-08 used a server in containers and a separately joined runner in MNLM.
The person chose Personal, which promises SNLM.
That mismatch explained clones in the runner's folder, a machine login shown as signed in, join tokens naming loopback, and folders labelled as belonging to a server machine.
Those observations describe that test, rather than a claim that each problem remains unfixed.

Folders, scans and clones belong to the selected runner's filesystem in every mode.
A harness login reported on that machine does not by itself establish a usable Studio sign-in.
The website's location does not identify either the repository machine or the harness account.
