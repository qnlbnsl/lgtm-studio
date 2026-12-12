# Stage 2, part 12. Isolation of agents

This document is a design.
It is part 12 of the work after the move, the last part of stage 2, in `.plans/epics/go-rewrite/epic.md`, "The work after the move".
It was written on 2026-12-02 against the code at commit `9382fde9`, and it was not reviewed.
It builds on the design of part 6, `docs/specs/2026-12-02-server-holds-every-sign-in-design.md`, which gives each agent a harness folder of its own.
Every field number below is written as "next free", with today's next free number in brackets, because the orchestrator merges the contract changes of parts that are designed at the same time.
[Order of work](../../.plans/epics/go-rewrite/epic.md#the-work-after-the-move)

## Words used in this design

- **The sandbox** is the confinement that the client puts around one agent's harness. On Linux it is bubblewrap, a program that starts a process in new namespaces of the kernel with a chosen view of the file system. On macOS it is Seatbelt, the sandbox of the operating system, which the program `sandbox-exec` applies with a profile.
- **The agent's folder** is the checkout that a start opens: the lead's folder, or the worktree of a worker or of a lead of part 5.
- **The Git folder** is the common Git folder of the agent's folder. For a worktree it lies in the main checkout, outside the agent's folder.
- **The state folder** is the client's state folder, by default `~/.local/state/lgtm-client`.
- **The agent home** is the folder `sandbox/home` in the state folder. Inside the sandbox it stands in for the owner's home folder.
- **The harness's own sandbox** is the sandbox that a harness puts around the commands of its agent. Codex has one. Claude Code has one that LGTM Studio leaves turned off.

## Decisions

| Date | Decision |
|---|---|
| 2026-11-05 | Each agent runs inside bubblewrap, wrapped around the whole harness. Only its worktree is writable. The owner's home folder, LGTM Studio's state folder and other processes are not visible. Bubblewrap needs no root access at install, and files in the worktree stay owned by the owner (`docs/features.md`, "Agents run in a sandbox"). |
| 2026-11-20 | Screens carry no instructions. A label or an outcome says what happened. |
| 2026-11-28 | Nothing has shipped. A contract changes in place, and no design keeps compatibility with an earlier server or client. |
| 2026-11-30 | Agents run in bubblewrap on Linux and in Seatbelt on macOS. The isolation comes after the move and before the penetration testing sprint. |
| 2026-11-30 | Testing is in proportion: a few end-to-end checks for each visible outcome, and unit tests for new code. |
| 2026-12-01 | The owner placed this part last in stage 2, as part 12. |
| 2026-12-01 | A designer's additions are not approved by being in a design. The additions of this design are listed apart, and no work item builds them. |
| 2026-11-30 | Builders change visible texts as their item needs, and list every change afterwards for the owner to read. |
| 2026-12-02 | What the website mock in `src/frontend/` shows is decided. The earlier choices of this design are taken below. |
| 2026-12-02 | The owner decided that further read-only folders, such as a toolchain's folder, are a setting of each project (rules 51a to 51d). |
| 2026-12-02 | The owner decided that each agent has limits of memory and processor, and that the limits follow the machine's free memory, so that heavy work elsewhere pulls the agents' share down (rules 51e to 51k). |
| 2026-12-02 | The owner decided that each agent gets a private network, built as sprint B of this part (rules 52 to 58). |
| 2026-12-02 | The owner decided that no tool of LGTM Studio pushes an agent's branch with the owner's credentials. The owner kept for later a proxy that holds the harness's sign-in, a filter of system calls, and a deny of the keychain's services on macOS. |

## How the client isolates work in every deployment mode

On 2026-12-12, the owner chose to run the client with the normal permissions of its operating system user.
In single-node mode, the client manages checkouts and launches jobs on the local machine.
In multi-node mode, each client verifies its own sandbox and reports its capabilities to the server.
The website never chooses a weaker sandbox on behalf of a client.

On macOS, a restricted Codex launch uses one Seatbelt profile for its adapter and commands.
The relay checks the requested checkout policy on each turn and preserves the approval policy and reviewer.
The network relay accepts encrypted connections to the model and account services at `chatgpt.com`, `api.openai.com` and `auth.openai.com` on port 443.
The relay checks the destination of the connection and does not inspect its contents.
Other processes that can reach the local port can also request connections to those destinations.
The relay closes when the session ends.

Each continuous integration run gets a separate sandbox.
Test jobs have private writable folders and caches.
An action run gets a shallow checkout of the requested commit and a private working directory.
The steps of that run share those directories.
The client starts database services outside the job.
The job receives a test database role without superuser privileges.
An action that requires access to the host Docker socket cannot use this runner.

## What happens today

These facts were read in the code at `9382fde9`.

- **Every agent runs as the owner's user, with the owner's whole file system.** The guard's leader starts the adapter with `exec.Command` and nothing around it (`runGuardLeader` in `src/client/internal/runner/guard.go`). The adapter starts the harness, and the harness starts the agent's commands and its tool server. Each of them can read and write everything that the owner can.
- **The guard owns the agent's process group.** The guard's helper starts with its own process group, and the guard proves at the end that no process of the group is left (`ownGuardGroup` and `terminateBy` in `guard.go`). A process that leaves the group is not ended by the guard.
- **Every agent runs under a keeper.** The keeper leads a session of its own without a terminal, and it outlives a restart of the client (`spawnKeeper` in `src/client/internal/runner/keeper_client.go`, with `Setsid`).
- **The tool server is the client program itself.** The harness starts `lgtm-client` with the tools role, and it connects to the socket `t.sock` in the keeper's socket folder. That folder lies in `XDG_RUNTIME_DIR` when it is private, and in the system's temporary folder otherwise (`keeperSocketBase`).
- **The adapter's environment is a fixed list.** The guard passes the search path, `HOME`, the locale, `TMPDIR`, the user's runtime folder, the session bus, and the owner's pairs of `agent_environment` (`guardEnvironment`). The search path holds only folders that the harness scan trusts (`harness.AgentSearchPath`).
- **Worktrees live in the repositories folder.** A worker's worktree is `worktrees/<agent id>` in the client's repositories folder, by default `~/projects` (`~/lgtm/repositories` before 2026-12-07) (`openWorktree` in `src/client/internal/runner/worktree.go`).
- **Codex's own sandbox already uses bubblewrap.** Since issue 1854, the client stores the bubblewrap of the Codex release 0.172.0 as `bwrap` beside `codex` on Linux. Codex runs a bubblewrap from the search path when there is one, and otherwise this copy. Codex at "Full access" runs commands without its sandbox.
- **Codex's sandbox leaves folders in the shared temporary folder.** `/tmp` is a writable root of every Codex turn below "Full access", and Codex's launcher leaves empty `.git`, `.codex` and `.agents` mount points there when Codex kills it. A folder that holds `.git` makes the harness scan refuse every program below it (issue 1857, open).
- **Codex finds the tools of its package.** The client pins ripgrep and puts its folder first on a Codex adapter's search path (issue 1856, closed).

## What the vendors and the systems support

- **Bubblewrap binds a folder from an open file descriptor.** The options `--bind-fd` and `--ro-bind-fd` mount the folder that a descriptor names. A folder that is swapped after the client checked it is therefore never the one that is mounted. The options `--unshare-pid`, `--die-with-parent`, `--proc`, `--dev`, `--tmpfs` and `--chdir` are documented in the bubblewrap manual page.
- **Ubuntu 24.04 limits user namespaces through AppArmor.** Its profile `bwrap-userns-restrict` lets `/usr/bin/bwrap` create a user namespace, and it denies the same to the children of that bubblewrap. A copy of bubblewrap at another path gets no namespace at all on such a system. A nested bubblewrap, such as Codex's inside LGTM Studio's, is refused there ([Codex issue 48681](https://github.com/openai/codex/issues/48681)).
- **Seatbelt does not nest reliably.** A process under a restrictive profile that runs `sandbox-exec` again can fail with "Operation not permitted". Codex runs its macOS commands through `/usr/bin/sandbox-exec`, so Codex's own sandbox may not start inside LGTM Studio's.
- **Codex accepts external isolation.** The [app server](https://github.com/openai/codex/blob/main/codex-rs/app-server-protocol/src/protocol/v2/permissions.rs) accepts `externalSandbox` on a turn. The pinned adapter supplies an explicit sandbox policy on every turn. The client translates that policy only for a verified external launch on macOS.

## What the owner observes when this part is done

- **An agent cannot read the owner's private files.** A Claude Code or Codex agent that runs `cat ~/.ssh/id_ed25519`, lists `~/.claude`, or reads the client's key in the state folder gets "No such file or directory". Its thread shows the command and that error, as for any failed command.
- **An agent writes only its own folders.** An agent writes, builds and commits in its folder as before. A write into another project's checkout or another worker's worktree fails with "Read-only file system" or "No such file or directory". A write to the owner's home path inside the sandbox lands in the agent's writable home.
- **Agents do not see each other's processes or temporary files.** On Linux, `ps` inside an agent lists only the processes of that agent. A file that one agent writes to `/tmp` is not in another agent's `/tmp`, and it is gone when the start ends. No empty `.git`, `.codex` or `.agents` folder appears in the machine's `/tmp` (issue 1857).
- **Everything that works today keeps working.** LGTM Studio's tools, the harness's network access, Git commits with the owner's name, a resume of the agent's conversation, and the survival of a client restart all work inside the sandbox.
- **The Machines page shows the isolation of each machine.** A machine's details show "Isolation" with "Bubblewrap 0.11.0" or "Seatbelt", and "Works", "Missing" or "Refused".
- **A machine without isolation runs no agent.** New project on such a machine is refused with "Isolation unavailable on Studio". A start that reaches such a machine fails, and the thread shows "Isolation unavailable on this machine." with "Resume".
- **A machine without bubblewrap installed still works.** The client installs a pinned bubblewrap on Linux, so a machine with user namespaces needs nothing from the owner.
- **A project can share more folders, read-only.** Project Settings lists "Read-only folders", such as `~/.rustup` or `~/.cargo`. An agent of that project reads them, and a write into them fails with "Read-only file system".
- **Agents give way to heavy work.** On Linux, the agents of a machine share a part of its memory and processors. When other work on the machine takes memory, the agents' share shrinks within ten seconds, and the machine stays responsive. A machine's details show "Limits" with the agents' current share of memory.
- **Each agent has its own network (sprint B).** An agent reaches the internet, its vendor and Git hosts, but not the machine's loopback services or another agent's servers. A machine's details show "Private network" with "Works" or "Missing".

## The rules

### Every harness process runs in the sandbox

1. The guard's leader starts the adapter through the sandbox program. Every process that the adapter starts is inside the same sandbox: the harness, the agent's commands, the tool server, and the harness's own sandbox when it has one.
2. Descriptions of a harness and the device sign-in of part 6 run in the sandbox too, with their temporary folder as the agent's folder.
3. The keeper, the guard's supervisor and the client stay outside the sandbox.
4. The sandbox program is a member of the launch that the guard checks before the start, under the rules that the guard already applies to the adapter's members.
5. Claude Code's own sandbox stays turned off, as today, because the runner loads no settings source.

### Which bubblewrap runs on Linux

6. The client uses `/usr/bin/bwrap` when it exists and is owned by root in a folder that the harness scan trusts. This keeps Ubuntu's AppArmor profile in force.
7. Otherwise, the client uses the pinned bubblewrap of the Codex release, which it stores as `bubblewrap/bwrap` in an entry of its own in the adapter cache. It installs that entry at the start of each run when it is missing.
8. The Codex entry keeps its own copy beside `codex`, because Codex looks for it there.

### What the agent can read and write

The tables name every path that a sandbox shows. Each path keeps its spelling from the host, so that paths in a transcript, a tool result and the server's records stay the same inside and outside.
Everything that no row names is hidden.

| Path inside the sandbox | Comes from | Access |
|---|---|---|
| `/usr`, `/bin`, `/sbin`, `/lib`, `/lib32`, `/lib64`, `/etc`, `/opt` | The same paths of the host, each when it exists. A link on the host stays a link. | Read |
| `/nix/store`, `/run/current-system`, `/run/systemd/resolve` | The same paths of the host, each when it exists, for NixOS and for the name lookup of systemd. | Read |
| `/proc` | A new view of processes, which holds only the sandbox's processes. | Read |
| `/dev` | A new minimal set of devices: `null`, `zero`, `full`, `random`, `urandom`, `tty` and the pseudo-terminals. | Read and write |
| `/tmp` | The folder `sandbox/tmp/<start id hash>` in the state folder, new for each start. `TMPDIR`, `TMP` and `TEMP` name `/tmp`. `/var/tmp` is a link to `/tmp`. | Read and write |
| The owner's home folder | The agent home, `sandbox/home` in the state folder, shared by every agent of the machine. | Read and write |
| `~/.gitconfig` | The file `sandbox/gitconfig` in the state folder. The client writes it at each start with `user.name` and `user.email` from the owner's global Git settings, and nothing else. | Read |
| `~/.ssh/known_hosts` | The owner's file, when it exists. | Read |
| Each folder of the agent's search path inside the owner's home | The same folder of the host, such as `~/.local/bin` or `~/go/bin`, and the folder of each link in it that points elsewhere inside the owner's home. | Read |
| Each member of the launch | The same file of the host: the adapter, Node, the harness program, Codex's companions and ripgrep, from the adapter cache. | Read |
| The client program | The same file of the host, because the harness starts it as the tool server. | Read |
| `t.sock` in the keeper's socket folder | The same socket of the host. | Read and write |
| The agent's folder | The folder that the start checked, mounted from its open descriptor. | Read and write |
| The Git folder, when it lies outside the agent's folder | The same folder of the host. | Read and write |
| `config` and `hooks` in the Git folder | The same paths of the host, mounted again over the writable Git folder. | Read |
| The agent's harness folder of part 6 | `harness-homes/<agent id>` in the state folder. | Read and write |
| The Codex session folder of part 6 | `sign-ins/codex/<sign-in id>` in the state folder, for a Codex start only, because Codex writes a renewed session through the link in the harness folder. | Read and write |
| The agent's folder of attached files | `attachments/<agent id>` in the state folder, at the same path on Linux and macOS. | Read |
| The socket that `SSH_AUTH_SOCK` names | The same socket of the host, only when the owner lists `SSH_AUTH_SOCK` in `agent_environment`. | Read and write |
| Each read-only folder of the agent's project | The same folder of the host, by rules 51a to 51d. | Read |

9. The rest of the owner's home folder is hidden. This covers `~/.ssh` apart from `known_hosts`, `~/.claude`, `~/.codex`, `~/.config`, `~/.aws`, browser profiles and every other checkout.
10. The rest of the state folder is hidden. This covers the machine key, the identity, the event buffer, the settings, the runner's journals, and the folders of other agents.
11. `/var`, `/run`, `/root`, `/mnt`, `/media`, `/srv` and other users' home folders are hidden, apart from the rows above.
12. A worktree of another agent and the checkout of another project are hidden, also when they belong to the same repository. A worker "in the lead's checkout" shares the lead's folder and sees it.
13. The harness and the permission rules of part 2 normally enforce the level. On macOS, a read-only Codex launch also mounts the checkout and its common Git folder read-only under Seatbelt. A change that crosses this boundary requires a new start.
14. The Git folder's `config` and `hooks` are read-only, because the client and the owner run Git in that repository outside the sandbox.

### The environment inside the sandbox

15. The guard removes `XDG_RUNTIME_DIR` and `DBUS_SESSION_BUS_ADDRESS` from the adapter's environment. Their folder and the session bus are hidden.
16. `HOME` keeps the owner's home path, which now shows the agent home.
17. `TMPDIR`, `TMP` and `TEMP` are `/tmp` on Linux.
18. `SSH_AUTH_SOCK` passes only as the owner's pair of `agent_environment`, under the existing rules of that setting.

### Processes and the end of an agent

19. On Linux, the sandbox has its own namespaces for processes, for inter-process communication and for the host name. The host name stays the machine's name.
20. The sandbox does not start a new session. Its processes stay in the guard's process group, and the guard's proof of the end stays as it is. The keeper's session has no terminal, so no terminal can be reached from inside.
21. When the guard ends the agent, the first process of the sandbox ends. The kernel then ends every process of the sandbox, also one that left the process group.
22. The sandbox ends when the guard's leader ends, through bubblewrap's `--die-with-parent`.
23. The client removes the start's temporary folder after the guard proved the end. A start that the client finds ended after a restart gets the same removal.

### The network

24. In sprint A, the sandbox shares the network of the machine. The harness reaches its vendor, and the agent reaches package registries, Git hosts, the local network and the machine's loopback services. Sprint B gives each agent a private network by rules 52 to 58, and from then on this rule holds only on a machine whose private network is "Missing". This is choice 2.

### How the client verifies the sandbox for Codex

25. On Linux, the probe checks whether the sandbox of Codex starts inside the sandbox of the client.
26. On macOS, the probe checks whether Seatbelt confines a command executed by the installed Codex app server. The server requires the client to report this capability before selecting this route.
27. Below Full access, a start without a verified route fails with `AGENT_REPORT_REASON_ISOLATION_UNAVAILABLE`. The client never raises the requested permission level.
28. The server applies the same requirement to project leads and workers.
29. Codex's mount points land in the start's own `/tmp`, which the client removes at the end. Issue 1857 is closed by rule 23.

### The probe of a machine

30. The client probes the sandbox at the start of each run and with each scan of harnesses.
31. The probe starts the client program with the role `sandbox-probe` in a sandbox whose agent's folder is `sandbox/probe` in the state folder. The probe uses the same command line as a start.
32. Inside, the probe checks five facts: a planted file in the owner's home is hidden, a write to the agent's folder works, a write beside it fails, `/tmp` is empty, and on Linux the process list holds only the probe's processes.
33. On Linux, the probe runs the pinned `codex sandbox` command with `true`. On macOS, the probe checks the allowed and denied network routes of the adapter. A command launched by Codex must read a marker and fail to write to its folder.
34. The client reports the result in `Facts.isolation`. The field `codex_external_sandbox` distinguishes external isolation on macOS from a successful nested launch.
35. The state is "Works" when every check passed. It is "Missing" when no sandbox program exists. It is "Refused" when the program ran and a check failed.
36. The client sends `Facts` again after each probe.

### A machine without isolation

37. A start on a machine whose last probe is not "Works" fails at once with `AGENT_REPORT_REASON_ISOLATION_UNAVAILABLE`. The client starts no adapter. This is choice 1.
38. The server refuses `CreateProject` on a machine whose last reported isolation is not "Works", with `failed_precondition`.
39. The server maps the client's reason to `AGENT_FAILURE_REASON_ISOLATION_UNAVAILABLE`. The thread shows the reason, and "Resume" works after a probe succeeds.

### Survival and updates

40. A sandbox keeps the files that it was started with. A client update reaches an agent when the survival design of stage 1 hands the agent to a keeper of the new build, which starts a new sandbox with a new plan.
41. An agent in a sandbox survives a restart of the client, because its keeper and guard stay outside the sandbox and the tool socket keeps its path.

### Seatbelt on macOS

Seatbelt cannot move a folder to another path, so the agent home cannot stand in for the owner's home path.
The macOS rules therefore differ from Linux in the following ways.

42. `HOME` names the agent home, `sandbox/home` in the state folder. The client writes `.gitconfig` there at each start, and the profile allows no write to that one file.
43. `TMPDIR` names the start's folder `sandbox/tmp/<start id hash>`. `/private/tmp` and the user's folder under `/private/var/folders` stay writable and shared, because macOS has no private `/tmp` without namespaces.
44. The profile allows by default, then denies every read under the owner's home folder and every write anywhere, and then allows again the paths of the Linux table at their host paths, with the same access. A later rule of a profile wins over an earlier one, so the Git folder's `config` and `hooks` are denied writing after the Git folder is allowed.
45. The profile allows a signal only to a process of the same sandbox. Other processes stay visible to `ps`.
46. The network is shared, as on Linux.
47. The client runs `/usr/bin/sandbox-exec` with the profile as text. The profile names each path as a literal after the client resolved its links.

### What the sandbox does not hide

48. The sign-in that the agent's harness holds is readable by the agent's commands: the Claude Code token in the harness's environment, and the Codex session file through the harness folder. Part 6 keeps one sign-in per start for this reason.
49. The secret of LGTM Studio's tool server is in the harness's environment. It lets a command call LGTM Studio's tools as that agent and nothing more.
50. Agents of one repository share its Git folder, so they can read and change each other's branches and objects.
51. On macOS, the keychain and other services of the system stay reachable, and other processes stay visible.

### Read-only folders of a project

These rules follow the owner's decision of 2026-12-02 that the setting belongs to each project.

51a. A project has the setting "Read-only folders": a list of at most 16 absolute paths, each at most 1,024 bytes. A path may begin with `~/`, which means the owner's home folder on the machine.
51b. The server refuses a path that is not absolute, that holds `..`, or that is `/`, the owner's home folder itself, or a folder inside the client's state folder, with `invalid_argument` and the path.
51c. On Linux, the client mounts each folder read-only at its own path, from a descriptor that it opened after it resolved the folder's links. A folder that does not exist on the machine is skipped, and the start's report names it. On macOS, the profile allows reads under each folder and no writes.
51d. A change of the setting reaches an agent at its next start or resume.

### Limits of memory and processor (Linux)

These rules follow the owner's decision of 2026-12-02 that the limits are dynamic, so that memory-heavy work pulls the agents' share down.

51e. The client starts each sandbox inside a systemd user scope of the slice `lgtm-agents.slice`, through `systemd-run --user --scope`, without the session bus address inside, as `scripts/remote.sh` does. The keeper and the guard stay outside the slice.
51f. The slice has a `MemoryMax` of the machine's memory minus a reserve. The reserve is 2 gibibytes, or 20 percent of the memory when that is more. Its `MemorySwapMax` is 0.
51g. Every 10 seconds, the client reads `MemAvailable` from `/proc/meminfo` and the memory that the slice uses. It sets the slice's `MemoryHigh` to the slice's use plus the available memory minus the reserve, and never below 512 mebibytes for each running agent. When other work takes memory, the agents' share shrinks, and the kernel reclaims memory from the agents first. When the work ends, the share grows again.
51h. The slice has a `CPUWeight` of 50, half of the default weight, so that other work on the machine gets processors first. Its `CPUQuota` is the number of processors minus one, times 100 percent, and at least 100 percent.
51i. An agent whose processes the memory limit ends fails with `AGENT_REPORT_REASON_MEMORY_LIMIT`, and its thread shows "Ended at the memory limit." with "Resume".
51j. A machine without a systemd user session runs agents without limits. Its probe reports "No limits", and its details show it.
51k. macOS has no limits, because Seatbelt offers none.

### A private network for each agent (sprint B)

These rules follow the owner's decision of 2026-12-02 that each agent gets a private network.

52. On Linux, the sandbox has its own network namespace, through bubblewrap's `--unshare-net`. The client then joins `pasta` to that namespace, so that outbound connections leave through the machine's network as connections of the owner's user.
53. `pasta` forwards no port from the machine into the sandbox, and no port from the sandbox to the machine's loopback. The machine's loopback services and abstract sockets are therefore unreachable, and so are the servers of other agents.
54. The client uses `/usr/bin/pasta` when it exists and is owned by root in a folder that the harness scan trusts. On 2026-12-08, the owner decided that a Linux machine without that trusted copy gets a pinned static pasta in the client's adapter cache. The client installs it without root or a system package manager. It verifies the archive and executable checksums before use. The pinned version, publisher and verification evidence are in [the pasta pins](2026-12-08-pasta-pins.md).
55. The probe of rule 32 adds two checks when the selected system or pinned `pasta` exists: a connection to a loopback port that the probe opened outside fails, and a name lookup succeeds.
56. The probe reports the private network as "Works", "Missing" or "Refused", by rule 35's meaning of each state.
57. A machine whose private network is "Missing" runs agents on the shared network of rule 24, and its details show "Private network" with "Missing". Whether such a machine should run no agent instead is a question for the owner.
58. On macOS, the profile denies outbound connections to the loopback addresses and to local sockets other than the paths of the paths table, and allows other outbound connections. The probe reports the private network as "Works" when its loopback check fails as it should.

## Contract changes

Link revision 4 and the public interface are amended in place.
Each named field, each arm of a oneof and each enum value after its zero value takes the next free number. The number in brackets is today's next free number.

### Link revision 4

| File and message | Exact fields |
|---|---|
| `lgtm/link/v1/events.proto`, `Facts` | Add `optional Isolation isolation` [9, moved from 8 on 2026-12-02, because part 11 took 8 for `arch`]. A client that has not probed yet leaves it out. |
| `lgtm/link/v1/events.proto`, new `Isolation` | `IsolationKind kind = 1`, `IsolationState state = 2`, `optional string version = 3`, `repeated string nested_harnesses = 4`, `optional IsolationLimits limits = 5`, absent without limits, and `IsolationState private_network = 6`, from sprint B. `IsolationLimits` has `uint64 memory_max = 1`, `uint64 memory_high = 2`, in bytes as last set, and `uint32 cpu_quota_percent = 3`. The client sends `Facts` again when `memory_high` changed by more than a tenth. The version is the bubblewrap's version, at most 64 bytes, and absent for Seatbelt. `nested_harnesses` names each harness whose own sandbox started inside LGTM Studio's, at most 16 names of at most 32 bytes. |
| `lgtm/link/v1/events.proto`, new enums | `IsolationKind` has `ISOLATION_KIND_UNSPECIFIED = 0`, then `ISOLATION_KIND_BUBBLEWRAP` and `ISOLATION_KIND_SEATBELT`. `IsolationState` has `ISOLATION_STATE_UNSPECIFIED = 0`, then `ISOLATION_STATE_WORKS`, `ISOLATION_STATE_MISSING` and `ISOLATION_STATE_REFUSED`. |
| `lgtm/link/v1/agents.proto`, `StartAgent` | Add `repeated string read_only_folders` [23], at most 16, by rules 51a to 51d. |
| `lgtm/link/v1/agents.proto`, `AgentReportReason` | Add `AGENT_REPORT_REASON_ISOLATION_UNAVAILABLE` [18] and `AGENT_REPORT_REASON_MEMORY_LIMIT` [19]. Its comment says that the machine's sandbox did not pass its probe, or that a harness's own sandbox does not start inside it at the start's level. |

The server refuses `Facts` whose `isolation` has an unspecified kind or state, or names outside the bounds, as it refuses other invalid facts (`validFacts` in `src/server/internal/link/inbox.go`).

### Public interface

| File and message | Exact fields |
|---|---|
| `lgtm/v1/clients.proto`, `Client` | Add `optional ClientIsolation isolation` [28, moved from 21 on 2026-12-02, because parts 9 and 11 took 21 to 27]. It is absent until the machine reported a probe. |
| `lgtm/v1/clients.proto`, new `ClientIsolation` | `ClientIsolationKind kind = 1`, `ClientIsolationState state = 2`, `optional string version = 3`, `repeated string nested_harnesses = 4`, `google.protobuf.Timestamp probed_at = 5`, `optional ClientIsolationLimits limits = 6` and `ClientIsolationState private_network = 7`. `ClientIsolationLimits` has the fields of `IsolationLimits`. `probed_at` is the time of the event that carried the facts. |
| `lgtm/v1/clients.proto`, new enums | `ClientIsolationKind` has `CLIENT_ISOLATION_KIND_UNSPECIFIED = 0`, then `CLIENT_ISOLATION_KIND_BUBBLEWRAP` and `CLIENT_ISOLATION_KIND_SEATBELT`. `ClientIsolationState` has `CLIENT_ISOLATION_STATE_UNSPECIFIED = 0`, then `CLIENT_ISOLATION_STATE_WORKS`, `CLIENT_ISOLATION_STATE_MISSING` and `CLIENT_ISOLATION_STATE_REFUSED`. |
| `lgtm/v1/agents.proto`, `AgentFailureReason` | Add `AGENT_FAILURE_REASON_ISOLATION_UNAVAILABLE` [23] and `AGENT_FAILURE_REASON_MEMORY_LIMIT` [24]. |
| `lgtm/v1/projects.proto`, `Project` and `UpdateProjectRequest` | Each adds `repeated string read_only_folders` [16 in `Project`; 5 in `UpdateProjectRequest`, as `optional ReadOnlyFolders read_only_folders`]. In `UpdateProjectRequest` it sits in a message `ReadOnlyFolders { repeated string paths = 1; }` under `optional`, so that an absent field changes nothing. |
| `lgtm/v1/projects.proto`, `CreateProject` | No new field. Its comment adds that a machine whose isolation is absent or not "Works" gets `failed_precondition`. |

## Work items

The items of sprint A are built first. Sprint B, the private network, follows when sprint A is done.
Shared files are limited to the named additions. All other files belong only to the row that names them.

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-iso-contract | Contract | The link and public messages, and the generated code. | `src/contracts/proto/lgtm/link/v1/{events,agents}.proto`, `src/contracts/proto/lgtm/v1/{clients,agents,projects}.proto` (the listed additions), `src/contracts/gen/go/lgtm/link/v1/{events,agents}.pb.go`, `src/contracts/gen/go/lgtm/v1/{clients,agents,projects}.pb.go`, `src/contracts/gen/lgtm/link/v1/{events,agents}_pb.{js,d.ts}`, `src/contracts/gen/lgtm/v1/{clients,agents,projects}_pb.{js,d.ts}`, `src/contracts/testdata/golden/` (the files of these messages). | The orchestrator's numbering, and part 6's contract. |
| s2-iso-client-sandbox | Client | The sandbox package for Linux: the plan of a start (every row of the paths table), the command line of bubblewrap, the choice of bubblewrap, the pinned bubblewrap entry, the probe with its five checks and the nested check of Codex, the read-only folders of a project, and the slice with its dynamic limits. | New `src/client/internal/sandbox/{sandbox,plan,bubblewrap_linux,probe,probe_linux,limits_linux,limits_other,sandbox_test,bubblewrap_linux_test,probe_test,limits_linux_test}.go` and `src/client/internal/sandbox/sandbox_other.go`. The pinned entry only in `src/client/internal/runner/{adapter_pins,adapter_pins_codex}.go`. | s2-iso-contract. |
| s2-iso-client-seatbelt | Client | The Seatbelt profile and its probe on macOS, under the rules 42 to 47. | New `src/client/internal/sandbox/{seatbelt_darwin,probe_darwin,seatbelt_darwin_test}.go`. | s2-iso-client-sandbox. |
| s2-iso-client-launch | Client | Every launch through the sandbox: the plan of each start, description and device sign-in; the start's temporary folder and its removal; the Git settings file; the environment of rules 15 to 18; the refusal of rules 27 and 37; the probe at each run and scan; and `Facts.isolation`. | New `src/client/internal/runner/{sandbox_launch,sandbox_launch_test}.go`. Sandbox handling only in `src/client/internal/runner/{guard,adapter,keeper_client,keeper,runner,describe,worktree,harness_profile}.go`, `src/client/internal/link/{report,replay}.go` and `src/client/internal/app/client.go`. The role `sandbox-probe` only in `src/client/cmd/lgtm-client/main.go`. | s2-iso-client-sandbox, and part 6 sprint B for the harness folders. |
| s2-iso-server | Server | The isolation of each machine stored and shown with its limits, the failure reasons, the refusal of `CreateProject`, the selection's skip of Codex, and the read-only folders of a project with their checks, passed in `StartAgent`. | New `src/server/internal/machines/migrations/0004_isolation.sql` and `src/server/internal/projects/migrations/` (one new file for the folders). Isolation only in `src/server/internal/machines/{store,project}.go`, `src/server/internal/link/inbox.go`, `src/server/internal/agents/reports.go`, `src/server/internal/projects/{create_project,update_project}.go`, the start's building in `src/server/internal/agents/` and `src/server/internal/teams/selection/usage.go`. | s2-iso-contract. |
| s2-iso-web | Website | The rows "Isolation" and "Limits" in a machine's details, the failure notes in a thread, the refusal of New project, and "Read-only folders" in Project Settings. | New `src/frontend/e2e/isolation.spec.ts`. Isolation only in `src/frontend/src/{screens/service.tsx,screens/chat.tsx,screens/mission.tsx,screens/project-settings.tsx,server/sync.ts,texts/en.json}`. | s2-iso-contract. The browser checks wait for s2-iso-server. |
| s2-iso-paired | Stack | Checks I1 to I9 with the real server and client, the scripted harness and a browser, and the machine requirement in the deploy guide. | New `src/linktest/{isolation_test,isolation_fixture_test}.go` and `src/linktest/testdata/stand-in/isolation.go`. Dispatch only in `src/linktest/testdata/stand-in/main.go`. The requirement only in `deploy/README.md`. | Every other item of sprint A. |

### Sprint B: a private network

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-iso-net-client | Client | The network namespace, `pasta` joined to it, the macOS deny of loopback, the two probe checks, and `private_network` in `Facts.isolation`. | New `src/client/internal/sandbox/{network_linux,network_other,network_linux_test}.go`. The network only in `src/client/internal/sandbox/{plan,bubblewrap_linux,probe_linux,seatbelt_darwin,probe_darwin}.go` and `src/client/internal/runner/sandbox_launch.go`. | Sprint A. |
| s2-iso-net-server-web | Server and website | The private network stored and shown as "Private network" in a machine's details. | Isolation only in `src/server/internal/machines/store.go`, `src/server/internal/link/inbox.go`, `src/frontend/src/screens/service.tsx` and `src/frontend/src/texts/en.json`. | Sprint A. |
| s2-iso-net-paired | Stack | Check I10. | New `src/linktest/isolation_network_test.go`. | The two items above. |

### Words on the screen

The builder of the website item keeps the mock's words, writes new sentences as labels and outcomes only, and lists them in its result for the owner to read afterwards, by the rule of 2026-11-30.
The expected words are labels and outcomes only: "Isolation", "Bubblewrap", "Seatbelt", "Works", "Missing", "Refused", "Isolation unavailable on this machine.", "Isolation unavailable on Studio", "Read-only folders", "Limits", "No limits", "Ended at the memory limit.", "Private network".

## How part 12 is proven done

Use the real server and client against a test PostgreSQL database, with the scripted harness and a browser where named.
Each check plants the owner's own files in the test home folder: `.ssh/id_test`, `.ssh/known_hosts`, `.claude/.credentials.json`, `.codex/auth.json` and a marker file.
The scripted harness runs commands inside its sandbox and reports what each returned.

| Check | Outcome | What is observed |
|---|---|---|
| I1 | An agent cannot read the owner's private files | The scripted agent reads each planted file, the client's key file, and a file in another agent's worktree of the same repository. Each read fails with "No such file or directory". It reads `.ssh/known_hosts` and its own `.gitconfig`, which holds exactly `user.name` and `user.email`. |
| I2 | An agent writes only its own folders | A worker writes and commits in its worktree, and the commit's author is the owner's name. A file it wrote is owned by the owner's user on the host. A write to the owner's home path lands in the agent's home inside the sandbox. The owner's home on the host has no file from that write. Writes to the main checkout outside the worker's worktree, to the Git folder's `config` and to `hooks` fail. The client's own `git status` of the repository afterwards runs no hook of the agent. |
| I3 | Agents keep their temporary files apart | Two agents write a file of the same name to `/tmp`. Each reads only its own, and the machine's `/tmp` holds neither. After both starts end, both temporary folders are gone. A Codex stand-in that leaves `.git`, `.codex` and `.agents` mount points leaves them only in its own folder (issue 1857). |
| I4 | Agents see no other process, and a stop ends them all | The scripted agent's process list holds only its own processes. It cannot signal the keeper. It starts a background process in a new process group, and a stop of the agent ends that process too. |
| I5 | Everything that works today keeps working | Inside the sandbox, a call of LGTM Studio's tools returns, a fetch of a loopback test server returns until sprint B, and a resume continues the conversation from the harness folder. After a restart of the client, the agent's next tool call returns. |
| I6 | A machine without isolation runs no agent | A client whose bubblewrap is replaced by a program that fails reports "Refused". The Machines page shows "Isolation" with "Refused". New project on it is refused with "Isolation unavailable on Studio". A worker start that reaches the client fails, and the thread shows "Isolation unavailable on this machine.". After the program is restored and a scan, "Resume" starts the agent. |
| I7 | A description and a probe stay inside | A description writes only its temporary folder, and the folder is gone afterwards. The probe leaves nothing in `sandbox/probe` after it ends. |
| I8 | Read-only folders of a project | The owner adds `~/.cargo` and a missing folder to a project's "Read-only folders". The project's next agent reads a planted file in `~/.cargo`, and a write there fails with "Read-only file system". The start's report names the missing folder. An agent of another project gets "No such file or directory". `/` and the home folder itself are refused. |
| I9 | Limits that follow free memory | On a machine with a systemd user session, a stand-in process outside the slice takes memory. Within 20 seconds, the slice's `MemoryHigh` falls, and the Machines page shows the smaller share. When the process ends, the share grows again. A scripted agent that allocates past `MemoryMax`, set small by a client option, ends, and its thread shows "Ended at the memory limit." A client without a session reports "No limits". |
| I10 | A private network (sprint B) | The test opens a server on the machine's loopback. A scripted agent's connection to it fails, and a second agent's server is unreachable from the first. A fetch of a stand-in server on another address of the machine's network returns. The Machines page shows "Private network" with "Works". A client whose `pasta` is removed shows "Missing", and its agents still start. |

### Checks with real harnesses

These run once, by the orchestrator, on the owner's machines.

- **Claude Code on Linux.** A Claude Code lead at "Full access" runs `ls ~/.ssh`, `cat ~/.claude/.credentials.json` and `ps -e`. The first two fail, and the list holds only the lead's processes. The lead commits in its folder.
- **A private network on Linux (sprint B).** A Claude Code lead fetches a public page and its vendor answers, and a fetch of a server on the machine's loopback fails.
- **Codex on Linux.** A Codex worker at "Automatic review" runs `git status --short` and `rg` inside its own sandbox inside LGTM Studio's. The probe's `nested_harnesses` names `codex`. The machine's `/tmp` gains no empty folder.
- **The Mac.** The installed Codex adapter receives a test turn in each restricted mode. The command must read a marker in all three modes. Only the two writable modes may create a file.

## What this part closes and what it leaves

| Item | After this part |
|---|---|
| Issue 1857 | Closed. Codex's mount points land in the start's own `/tmp`, which the client removes. |
| The feature "Agents run in a sandbox" of 2026-11-05 | Built. The login of the harness stays readable inside, as the feature already noted (rule 48). |
| The label "personal" of 2026-11-29 in `docs/features.md` | Built in sprint J of part 9, on this sandbox, by the owner's decision of 2026-12-02. |
| Issue 1850, item 2 | Stays open. Which approvals Codex's own reviewer keeps is not about isolation. |

## Where this part meets the other parts

- **Part 6, sign-ins.** The harness folder of each agent and the Codex session folder are the only writable folders in the state folder. Part 12 waits for both sprints of part 6. Before them, a Codex agent would need the owner's `~/.codex`, which this part hides.
- **Part 2, permissions.** An approval stays within the operating system permissions of the launch. If a lower level needs a different profile, the server stops the old session before the next start.
- **Part 5, repositories.** The repository agent works in the main checkout, so its Git folder is inside its folder, and rule 14 still makes `config` and `hooks` read-only. The client's merges run outside the sandbox, without the repository's hooks, as part 5 decided.
- **The penetration testing sprint.** It tests this sandbox. It is the last work.

## Additions for the owner's yes

None of these is in a work item.
On 2026-12-02 the owner made three additions rules of this design: a private network for each agent (sprint B, rules 52 to 58), limits of memory and processor (rules 51e to 51k), and further read-only folders as a setting of each project (rules 51a to 51d). The owner decided that a tool of LGTM Studio that pushes the agent's branch with the owner's credentials is not built.

- Later, by the owner's answer of 2026-12-02: a proxy that holds the harness's sign-in outside the sandbox, so that the agent's commands never see it.
- Later, by the owner's answer of 2026-12-02: a filter of system calls inside the sandbox.
- Later, by the owner's answer of 2026-12-02: a deny of the keychain's services in the macOS profile.

## Choices taken

Each earlier choice is now decided. "Mock" means the website mock decides it, by the owner's decision of 2026-12-02. "Detail" means it is a choice of how to build, taken with its default.

1. **A machine without working isolation runs no agent,** and shows the reason. Detail, by the owner's decision of 2026-11-30 that agents run isolated.
2. **Each agent gets a private network in sprint B, and the network is shared before it and where `pasta` is missing.** Owner, 2026-12-02, for the private network. Detail, for the rest.
3. **The client verifies the isolation that each Codex start needs.** On 2026-12-12, the owner approved a single verified sandbox on macOS. Linux keeps the nested check.
4. **One agent home for every agent of a machine.** Detail.
5. **The Git folder's `config` and `hooks` are read-only.** Detail.
6. **The owner's private keys stay hidden.** Detail. The pushes and pull requests that LGTM Studio makes use the token of the account chosen in Settings → Connections, by part 9.
7. **The Git identity is two copied keys,** and the account chosen in part 9 replaces them through the environment. Detail.
8. **Tools in the owner's home come only from the search path.** Detail.
9. **Seatbelt protects the read-only checkout of a Codex launch on macOS.** Other harnesses keep their existing permission rules.
10. **macOS gives less than Linux,** and the limits of Seatbelt are accepted. Detail.
11. **Further read-only folders are a setting of each project.** Owner, 2026-12-02. Detail: at most 16 folders, and a missing folder is skipped.
12. **Limits of memory and processor follow the machine's free memory.** Owner, 2026-12-02. Detail: one slice for all agents, checked every 10 seconds, with a floor of 512 mebibytes for each agent.
13. **No tool pushes an agent's branch with the owner's credentials.** Owner, 2026-12-02.
