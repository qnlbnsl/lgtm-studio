# The four deployment modes

The owner decided on 2026-12-08 that Studio has four deployment modes.
Their names describe the number of client machines and where the server lives.
A client is the program on a machine that runs agents and owns repository folders.
A browser or desktop window that displays the website is not another client node.
Containers that hold the server's dependencies do not add client nodes.

| Mode | Server | Clients |
|---|---|---|
| Single node local mode (SNLM) | The server runs on the person's computer. | The client runs on that same computer only. Personal promises this mode. |
| Multi node local mode (MNLM) | The server runs on the person's computer or local network. | Clients run on several machines on that network. |
| Single node remote mode (SNRM) | The server is hosted elsewhere. | The client runs on one machine of the person's. |
| Multi node remote mode (MNRM) | The server is hosted elsewhere. | Clients run on many machines. |

Every design says how it behaves in each mode where it differs.
The terms local and remote describe the server's placement relative to the person's computers.
They do not describe whether a model vendor runs locally.
The number of accounts, agents, windows or containers does not determine a mode.

## The storage choice is separate from the client count

On 2026-12-12, the owner chose SQLite for a fresh desktop installation.
It can stay in use when the owner adds a second client.
The laptop remains the only server in that configuration.
A dedicated server package uses PostgreSQL and OpenBao through Docker Compose.
See [the proposed installation paths](specs/2026-12-12-desktop-and-server.md) for switching, enrollment and release checks.

## Paths present in the repository on 2026-12-12

This mapping is based on reading the linked source and deployment instructions.
It does not claim that each mode has been tested as a complete product.

| Path | Mode and present boundary |
|---|---|
| [Personal on the welcome](../src/frontend/src/screens/setup.tsx), in `Welcome` | Personal promises SNLM. Today its button records the choice and continues setup against the server behind the website. It does not start a local server or client, and choosing it does not prove that the deployment is SNLM. |
| [The stack in `deploy/`](../deploy/README.md) | The container stack and separately installed clients support deployment across machines. The owner's first-run test used MNLM. Running the stack and its only client on the same computer gives the single node local topology. A stack hosted elsewhere with one client is SNRM, and with many clients is MNRM. |
| [The packaged desktop](../src/desktop/README.md) and [its profile selection](../src/desktop/settings.mjs) | A fresh local installation starts the bundled server and client without Docker in SNLM. Enabling client access in Machines lets another machine join the same server in MNLM. The host must stay awake and Studio must keep running. |
| [The desktop connected to a separate server](../src/desktop/README.md#choose-what-runs-on-this-computer) | The client profile runs an enrolled client. The dedicated profile opens the website only. The location of the server and the number of enrolled clients in use determine the mode. |
| [The desktop development launcher](../src/desktop/single-node.mjs) | The Compose profile still uses Docker. Existing local stacks keep their own database and accounts. Switching to the local profile creates a separate workspace. |
| [Remote access for the stack](../deploy/README.md#reach-the-stack-from-another-computer) | Access over the local network enables MNLM clients. A hosted server with one client is SNRM, and a hosted server with many clients is MNRM. A phone viewing the website does not change the client count or move the server. |

The stack's Remote access instructions cover local-network publication and a proxy for a public address.
[Join-address selection](../src/server/internal/machines/tokens.go), in `joinAddress`, uses the saved public address first, then the page address, then the configured server address.
A join address must be reachable from the joining client.
A loopback address reaches only the computer using it.

## Why the first-run distinction matters

The first-run test on 2026-12-08 used a server in containers and a separately joined client in MNLM.
The person chose Personal, which promises SNLM.
That mismatch explained clones in the client's folder, a machine login shown as signed in, join tokens naming loopback, and folders labelled as belonging to a server machine.
Those observations describe that test, rather than a claim that each problem remains unfixed.

Folders, scans and clones belong to the selected client's filesystem in every mode.
A harness login reported on that machine does not by itself establish a usable Studio sign-in.
The website's location does not identify either the repository machine or the harness account.
