# A private network for each preview

Status: **agreed, not started.**
The owner agreed on 2026-12-31 that Studio hides ports from the teams, and that the work happens in two steps.
The way to build each step below is a proposal, and the last section lists what is still open.

A preview is a website that Studio starts from a working folder, so that agents and people can look at it.
A port is the number at which a program on a machine accepts connections.
Only one program can use a port in one network at a time.

## The problem: teams choose ports that others already use

Each team lead passes a port to `start_import_preview`, and the tool tells it to use a dedicated one.
No part of Studio knows a free port or tells the lead which ports are taken.
During an import on 2026-12-31, five teams started previews within about two minutes.
Two teams chose port 4392, and the second preview failed.
The message said that another process used the port, although it was a preview of the same import.
The lead started the preview again with a new name and another port.

Previews of two projects on one machine can collide in the same way.
[Issue 2890](../issues.md) records that case, and the first step resolves it for previews that Studio starts.

## What a team sees afterwards

A team starts its application on the port that the application normally uses.
Every team of an import can use the same command and the same port.
No team learns about the port of another team.
A port can no longer be the reason that a preview fails on Linux.

Several programs of one preview still find each other.
A website on port 3000 reaches its own server at `localhost:4000`, because both run in the same private network.

## What exists today

- On Linux, each agent already has its own network when the machine supports it. The program `pasta` connects that network to the internet, and it forwards no port. See rules 52 to 57 of [the isolation of agents](2026-12-02-isolation-of-agents-design.md) and `src/runner/internal/sandbox/network_linux.go`.
- A preview runs in a sandbox for files, but it shares the network of the machine. `isolatePreview` in `src/runner/internal/previews/isolation.go` calls `WrapJobContext` without a private network.
- The runner refuses a second preview with the same port in `Admit`, and it refuses a port that already answers in `start`. Both are in `src/runner/internal/previews/run.go`.
- Pages of a preview reach agents and people through the runner. `probeSite` in `src/runner/internal/previews/http.go` creates the only connection to the preview, so one place decides where a preview is.
- The runner sets the variable `PORT` for each preview. A command runs through a shell, so it can contain `$PORT`.

## Step 1: each preview gets its own network

### On Linux

1. The runner starts each preview in a network namespace of its own, which is a separate network inside the same machine.
2. The runner joins `pasta` to it, as it does for an agent. The preview needs the internet, because Studio can install packages inside the same sandbox.
3. A small program of the runner, called the gate here, starts first inside the sandbox. It listens on a socket file in the preview's own temporary folder and passes each connection to the preview's port on loopback.
4. The runner connects to the socket file instead of a port of the machine. The rest of `http.go` stays as it is, including the discovery of HTTPS and WebSocket connections.
5. `Admit` and `start` no longer compare ports for a preview with its own network.

The gate opens no port on the machine.
Other programs of the machine therefore no longer reach a preview by its port.
A manual trial on 2026-12-31 ran two servers on port 4391 in two networks at the same time.
Each one answered through its own socket file, and neither opened a port on the machine.
The trial used a short script without `pasta`, so it does not prove the installation of packages or the speed of large pages.

The gate must meet these conditions:

- It tries the IPv4 and the IPv6 loopback address, because some development servers listen on only one of them.
- It ends with the preview, and a stop of the preview ends both.
- The path of the socket file stays below the limit of 107 bytes on Linux.
- Only the account of the runner can open the socket file.

### On a machine without private networks

macOS has no network namespace, and a Linux machine can lack `pasta`.
There the preview keeps the network of the machine.

1. The runner tries the requested port first.
2. When the port is taken, the runner chooses a free port and passes it in `PORT`.
3. The runner reports the port that it chose, and every later connection uses that port.
4. A program that ignores `PORT` still collides. The failure then names the preview that holds the port, or says that a program outside Studio holds it.

The instructions of `start_import_preview` should ask for a command that reads `$PORT` when the application allows it.

### What stays unchanged

A site that a person already runs and shares with Studio stays on the network of the machine.
Studio did not start it, so Studio cannot move it.
The registration in `src/runner/internal/previews/register.go` keeps its checks.

### Changes to the tool and the messages

- The description of `start_import_preview` in `src/runner/internal/agents/tools.go` stops asking for a dedicated port. It asks for the port on which the application listens.
- `failureSentence` in `src/server/internal/previews/failure.go` names the holder of the port when Studio knows it.
- The stored port of a preview means the port inside its network. A chosen port of the machine is a fact of one run and is not saved as the preview's port.

## Step 2: a local address for each preview

One preview sometimes has to reach another, for example a website and the server of a different team.
Step 1 separates them, so this needs an address that Studio provides.

- Each preview gets a name, such as `sample-overlays.localhost`. A name is easier to read than a number, and it keeps the cookies and sign-ins of two previews apart in a browser.
- The runner answers at that name and passes the connection to the right preview.
- A program that does not speak HTTP, such as a database, cannot be found by a name in this way. It needs a numeric loopback address of its own.
- An agent's private network reaches no port of the machine today. Reaching a preview by its name from there needs a second gate inside the agent's sandbox, with access to the previews of the same project only.

Step 2 starts when a real project needs it.
No import has needed it as of 2026-12-31.

## Behaviour in each deployment mode

The runner owns the previews and their networks, so the place of the server changes nothing.
See [the deployment modes](../modes.md).

| Mode | Step 1 | Step 2 |
|---|---|---|
| Single node local mode (SNLM) | The network belongs to the runner on the person's computer. On a Mac, the free port applies. | A name works in the browser of the same computer. |
| Multi node local mode (MNLM) | Each machine separates its own previews. | A name reaches only previews on the same runner. A browser on another computer keeps using Studio's own preview address. |
| Single node remote mode (SNRM) | As in SNLM, on the person's one machine. | As in SNLM when the browser runs on that machine. Otherwise as in MNLM. |
| Multi node remote mode (MNRM) | As in MNLM. | As in MNLM. |

## How to check step 1

1. Two previews with the same command and the same port run at the same time on Linux. Each one shows its own page.
2. Two projects on one runner do the same.
3. A program of the machine that already uses the port does not stop a preview on Linux.
4. A website and its own server in one preview reach each other through `localhost`.
5. A preview that installs its packages first still finishes the installation.
6. HTTPS, WebSocket connections, a server that listens only on IPv6, and a response of 64 MiB pass the gate.
7. Stopping a preview, a crash of the runner and a memory limit leave no gate, no `pasta` and no socket file.
8. Without `pasta`, and on macOS, a second preview gets a free port, and a program that ignores `PORT` gets a message that names the holder.
9. An import starts five previews at the same time with the same port, and none of them fails.

## Open questions

- Should a Linux machine without a trusted `pasta` install the pinned copy for previews, as it does for agents, before it falls back to a free port? The proposal is yes.
- Do test runs and actions that start servers need the same separation? They use the same sandbox for jobs, and this design covers previews only.
- Does the page of a preview still show a port? The number no longer identifies the preview, so a picture of the page comes before a change.
- What does a preview on Windows do? The runner has separate code for Windows processes, and nobody has checked it for this design.
