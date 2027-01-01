# Run the LGTM Studio stack

## Choose where the server runs

For the dedicated Linux download, follow [the setup and recovery guide](server-setup.md).
It uses the versioned images in the archive.
The existing checkout-based stack keeps its original storage, configuration and startup commands.

A desktop running SQLite can also coordinate other computers.
In **Machines**, select **Add runner**, **This computer**, and **Keep SQLite**.
Select a private address on a trusted network.
Confirm **Enable runner access** to open port 18879 on that address.
The listener uses Transport Layer Security (TLS) for every remote runner connection and installer download.
The interface stays on the local computer.
The desktop and its own runner can still connect over loopback.
These settings leave dedicated servers and their proxies unchanged.

The installation creates a certificate for the selected address.
The command from **Machines** supplies the public certificate and a fingerprint of its key to curl.
Every download must match the certificate, the host, the key fingerprint and the expected checksum.
Copy the command directly from the local Studio window.
Do not bypass a failed check or add the certificate to the system trust store.
The invitation pins the same public key for enrollment, account synchronization and subsequent connections.
A runner from the earlier unencrypted preview needs a new enrollment.

Keep the private file `runner-access.pem` in the server data folder with the rest of the installation.
Never share it with the runner.
The certificate survives a restart.
Studio renews it with the same key when it starts within 30 days of expiry or when you select a different address.
A runner still needs a new invitation to change its saved address.
If the file is damaged, remote access stops.
Restore the original file from a private backup before retrying.

Check the firewall and network route from the runner computer before sharing the invitation.
The server remembers the address across restarts.
It never selects a replacement if that address disappears.
Use **Disable runner access** to disconnect remote runners and forget the address.
Approved identities remain in the workspace.

For a different server, use **Another computer**.
Connecting opens a separate workspace.
It leaves the local database and keys in place.

## Assemble a dedicated release

On an isolated Linux build host, run the following command from the selected Git revision.
Replace the example version with the release version.
The output archive must be a new file.

```bash
deploy/package-server.sh v1.2.3 "$(git rev-parse HEAD)" LGTM-Studio-server-linux-amd64.tar.gz
```

The command builds the committed source tree and downloads the pinned dependencies.
It saves six images, which include the review browser, and the matching setup guide.
It never publishes a release.
Run `deploy/test/package-server.sh` for an offline fixture check with the Compose parser.
Verify the real archive on a clean host before publication.

## Run this repository's checks by hand

Open **Actions** in LGTM Studio, select a workflow and a machine, and start
the run. Each workflow in the table uses `workflow_dispatch` as its sole trigger
on LGTM Studio and GitHub. The workflow
[Pull request checks](../.github/workflows/pull-request.yml) is the exception,
because GitHub starts it for each pull request into `dev`. LGTM Studio runs the committed workflow on the selected
machine, so commit the workflow files before testing them there.

| Workflow | What it checks |
| --- | --- |
| [Go formatting and vet](../.github/workflows/go-quality.yml) | It checks Go formatting and vet diagnostics across the module. It also vets the runner for macOS from the same machine. |
| [Runner tests](../.github/workflows/runner-tests.yml) | It runs the Go runner test pool with the race detector. The `packages` input can select one package pattern. |
| [Server tests](../.github/workflows/server-tests.yml) | It runs the Go server test pool with the race detector and a disposable PostgreSQL instance. |
| [Protocol contracts](../.github/workflows/contracts.yml) | It lints the Protocol Buffers, regenerates the bindings, runs the contract tests, and checks that generation leaves the bindings clean. |
| [Website checks and build](../.github/workflows/website.yml) | It checks the types of the interface, verifies the text catalog, and uploads the built interface. |
| [Website browser tests](../.github/workflows/website-browser.yml) | It runs the desktop Playwright project, including the narrow-window tests. Set the repository variable `LGTM_TEST_PHONE` to `1` to include the phone project in the same job. The job uploads one report and any test output. |
| [Paired server and runner checks](../.github/workflows/paired-tests.yml) | It runs the paired Go and browser checks with disposable PostgreSQL. Choose `link` to run just the Actions checks across the runner-server link. |
| [Deployment script checks](../.github/workflows/deploy-checks.yml) | It checks the installer, runner provisioning, Docker Compose model, startup, test ports and recovery policy with disposable fixtures. The `editor` job builds the editor and review browser images. It tests the review browser and compares website captures with editor drawings. |
| [Private details check](../.github/workflows/private-details.yml) | It checks tracked files for private details. |

Use a Linux machine for the full set. Put Go 1.26.11, Node.js 26.13.0 and pnpm
12.16.1 on the runner's search path. The test pools use GNU command-line
tools and a C compiler for the race detector. The server and paired checks
use Docker to run the disposable database. The deployment script checks use
the Docker Compose command, `jq`, Python 3 and the `ip` command.

Browser checks need Chromium's system libraries, a writable browser cache,
`ip` and permission to create a network namespace. The paired checks need
a private runtime or cache directory for their test runners. Each parent of
that directory must be writable only by its owner. The full paired run also
uses Bubblewrap for the agent isolation tests.

GitHub restores its dependency caches in the relevant jobs. LGTM Studio
reuses its cache of published actions and the package stores on the machine.
The local runner can receive uploads during the run and records browser test
counts from the reports. GitHub keeps the uploads on the run page.

## Running it every day

On Linux, `deploy/stack-service.sh` runs the stack as the systemd user service
`lgtm-stack.service`. The service starts the stack when the computer starts,
and it retries a start that failed. Docker restarts a container that stopped
on its own. When such a restart fails, for example because the computer ran out
of memory, Docker does not try again. The service `lgtm-stack.recover.service`
then starts the container again. It looks at every container of the stack every
15 seconds. When a start fails, it waits longer before the next try, up to 10
minutes. It also connects a container to a network that Docker dropped after
the failed restart. It never removes, creates or restarts a container, and it
changes no data.

A stop by you always wins. A container that you stopped by hand stays stopped,
and so does a stack that you stopped. A failed container also stays down when
you stopped or restarted any other container of the stack after the failure.
The recovery writes that to its log, and it waits until you start the
container with `docker start`.

The recovery runs only while `lgtm-stack.service` runs. It cannot bring back a
container or a network that was removed. Run
`systemctl --user restart lgtm-stack.service` in that case. The restart creates
the containers again and keeps the data.

The everyday stack answers over Hypertext Transfer Protocol (HTTP) on the
loopback port 8790 and over HTTP Secure (HTTPS) on the loopback port 8791. The
old service keeps the ports 8787 and 8788.

The data stays in two places. PostgreSQL, which also holds the OpenBao vault,
keeps its files in the Docker volume `lgtm-stack_pgdata`. The keys, passwords,
certificates, settings and backups are in the data folder
`$HOME/.local/state/lgtm-stack`. A stop of the service keeps both.

Run every command from the repository root.

```bash
deploy/stack-service.sh install
deploy/stack-service.sh update
deploy/stack-service.sh backup
deploy/stack-service.sh restore "$HOME/.local/state/lgtm-stack/backups/<time>"
deploy/stack-service.sh runner
```

- **install**: The first run writes the settings file `stack.env` in the data
  folder and stops. Set `LGTM_WEB_PASSWORD` in that file with a text editor,
  and run the command again. It builds the images, installs and starts the
  service, and prints the server's addresses.
- **update**: It builds new server and web server images while the old stack
  still serves. It then stops the service, takes a backup and starts the
  service with the new images. Every project, machine, agent record and
  sign-in stays. A managed runner gets its update from the server when
  it connects. The update uses the runner installer for an older local
  installation, and for a managed runner of this computer whose link revision
  differs from the new stack's. A runner of this computer that was stopped
  before the update stays stopped, and the command says so.
  Pass `--no-backup` to skip the backup. Pass `--no-runner`
  to skip the local installer. The server still manages enrolled runners.
  An update removes the nightly backup timer that an earlier version installed.
- **backup**: It stops the service for a moment, copies the volume and the
  state folder into a new folder under `backups/`, and starts the service
  again. The runners reconnect, and the agents keep running. The folder's
  name is the time in Coordinated Universal Time (UTC). A backup holds the
  stack's passwords and keys, so keep it private. Remove an old backup
  folder by hand.
- **restore**: It replaces the volume and the state folder with the backup and
  starts the service. Use it to recover the matching stack files after a loss.
  See [Recover when saved history has rolled back](#recover-when-saved-history-has-rolled-back)
  if machines have connected since the backup was taken.
- **runner**: It runs `deploy/install-runner.sh` against the everyday stack,
  with any arguments you add. Run it again to update the runner. An update
  keeps the runner's state folder, its machine key, its repositories and its
  settings.

The update of the runner restarts it, and the agents of this machine keep
running. Each agent runs in a keeper process of its own, which outlives the
runner, and the new runner attaches to it again. An agent moves onto the new
runner program when its current turn has ended. The local installer updates only a
runner that joined this stack. Updating a second stack on the same computer
leaves the runner alone.

The service starts the images that exist and builds nothing, so a change in
the checkout reaches the stack only through an update. The service runs the
scripts of the checkout that installed it, so keep that checkout in place.
The images are tagged `lgtm-stack`, so a test run that builds the tag `local`
does not change them.

Read the service's starts and stops with
`journalctl --user -u lgtm-stack.service`. Read each failure and each try of
the recovery with `journalctl --user -u lgtm-stack.recover.service`. Read a container's output with
`docker logs lgtm-stack-server-1`. Run `deploy/stack-service.sh remove` to
stop and remove the service; it keeps the data. To reach the everyday stack
from another computer, forward the ports 8790 and 8791 as described in
[Reach the stack from another computer](#reach-the-stack-from-another-computer).
On macOS, only the runner runs, as the launch agent that
`deploy/install-runner.sh` installs.

## Start only PostgreSQL and OpenBao

Run `deploy/up.sh --until vault` from the repository root to start just
PostgreSQL and OpenBao. The launcher prints `postgres and openbao are healthy`
when both services are ready. OpenBao reads the same seal key on subsequent
launches.

If an existing network needs replacement, `--until vault` refuses the start
before making changes. Run a full start with the same project and settings
so that the website also comes back.

The Compose project defaults to `lgtm` and the state directory defaults to
`deploy/.state`. To use a separate installation, set `COMPOSE_PROJECT_NAME`
and set `LGTM_STACK_STATE_DIR` to an absolute path. Use the same settings
for every launch and shutdown of that installation.

## Stop the stack and keep its data

Run the following command from the repository root with the same project and
state settings you used to launch the stack.

```bash
docker compose -f deploy/compose.yaml down
```

This command keeps the named PostgreSQL volume and the state directory.

## Administer OpenBao

Manual policy administration uses the protected local administrator response
at `admin/init-response.json` within the state directory. Keep its contents
out of logs, shell history, and server mounts.

## Keep the website administration key

The launcher keeps the website administration key in the file
`website-admin.key` in the state directory, beside `web-root.crt`. The first
full start creates the key, readable only by its owner. The launcher gives the
server the digest of the key, never the key itself. At each start, the launcher
uses the key to apply the saved website listener settings. The user service of
`deploy/stack-service.sh` keeps its key beside its settings file instead. Keep
the key with the state directory.

## Rebuild an unfinished disposable installation

Confirm the Compose project and its state directory before deleting any
data. For a known unfinished disposable installation, run
`docker compose -f deploy/compose.yaml -p <project> down -v` with the same
state setting. Remove that project's state directory as its owner or an
administrator, then run `deploy/up.sh` again.

Keep both the PostgreSQL volume and the state directory after the stack has
held data. Deleting either can make the data unusable.

## Recover when saved history has rolled back

Restoring the server database or a runner state folder to an earlier point is unsupported.
The server and runner record the events and commands they have already processed.
Rolling back either history can cause a refusal to connect or repeat work that already ran.

After a server rollback, remove and re-enroll every affected machine.
Review the restored machine list and remove any enrollment that had already been revoked.
After a runner rollback, remove and re-enroll that machine with fresh state.
Follow [Remove the runner or join again](#remove-the-runner-or-join-again) for each affected machine.

## What the host needs

Use Linux with Docker Engine 28 or newer, Docker Compose 5.5 or newer, and the
`flock`, `python3` and `ip` commands. The full stack launcher uses `jq` to check the resolved web
ports. Older Docker Engine releases can expose a published loopback port to
other hosts on the same local network.

## Settings

The launcher reads `deploy/.env` by default and applies the saved binding from
`deploy/stack.env`. An exported shell setting takes precedence over both files.

The launcher always uses `deploy/compose.yaml`. If you set `COMPOSE_FILE` in
the shell, give it the absolute path of that file. The launcher selects its own
Compose profiles. To select another settings file, set `COMPOSE_ENV_FILES` in
the shell to one regular file. Keep `COMPOSE_FILE`, `COMPOSE_ENV_FILES`, and
`COMPOSE_PROFILES` out of the settings file.

### A private network range for each stack

On 2026-12-24, Studio assigned the seven Docker bridges separate /28 subnets within one private /24 range.
The `LGTM_STACK_NETWORK_PREFIX` setting gives the first three octets of that range.
The default is `10.253.247`.
Use a different private range for each stack on the same computer.
Before startup, `deploy/up.sh` checks the range against the host's routes, including routes through a virtual private network.
The default route and the stack's own connected bridge routes are allowed.
If another route overlaps, choose an unused prefix in the settings file.
The first start after this update can replace networks that Docker assigned automatically.
A prefix change can also require replacement.
Before starting PostgreSQL, the launcher compares the project's existing subnets with the resolved Compose settings.
If they differ, a full start checks the settings and prepares the images while the old stack still serves.
It builds the local images and fetches missing PostgreSQL and OpenBao images.
With `--no-build`, all six images must already be available locally.
A failed build, download or image check leaves the running stack up.

The launcher checks every project bridge before preparing the images and again just before shutdown.
If a container outside the project is attached, the launcher stops and names the container and network.
Move that container off the network before retrying.
After these checks pass, the website goes offline while Compose removes the project's containers and networks and starts the stack again.
The database volume and the state folder are kept.
If the change is interrupted, run the same start command again with the same project and settings.
The installed service uses the same launcher.
A service restart or update already takes the project down before startup.
Personal mode does not use these networks.

### A database on another computer

The stack runs its own PostgreSQL by default.
A busy stack can use a PostgreSQL of the same version on another computer instead.
Set both of these settings in the settings file:

```sh
LGTM_DATABASE_ADDRESS=192.0.2.10:5432
LGTM_DATABASE_NETWORK=outbound
```

The service `postgres` then passes every connection on to that address.
The other database holds both `lgtm_app` and `lgtm_bao`, with the passwords in the stack's state folder.
The connections are not encrypted, so use a network that you trust, and let only this computer connect.
Stop the stack before you move the data, because both databases must never take writes at the same time.
`deploy/stack-service.sh backup` and `restore` refuse such a stack, because its own volume holds no current data.
Update it with `deploy/stack-service.sh update --no-backup`.
Team and Enterprise stacks that run from this Compose file can use these settings.
The packaged server and personal mode do not read them.

### Website ports

The stack serves Hypertext Transfer Protocol (HTTP) and Hypertext Transfer
Protocol Secure (HTTPS) on separate loopback ports.

| Setting | Default | Effect |
| --- | --- | --- |
| `LGTM_WEB_PASSWORD` | The value is empty. | This is the password you enter in Studio. The server refuses to start with an empty password. |
| `LGTM_WEB_PORT` | The port is 8787. | This sets the published HTTP port. Enter one number from 1 to 65535. Choose another port if the old engine already uses 8787. |
| `LGTM_WEB_HTTPS_PORT` | The port is 8788. | This sets the published HTTPS port. Enter one number from 1 to 65535. Choose a port different from the HTTP port. |
| `LGTM_WEB_PUBLIC_ORIGIN` | The value is empty. | This is the public HTTPS origin of a proxy on the same computer, such as `https://studio.example.net`. The web server accepts its host name, and the server accepts its origin. See [Reach the server through a proxy](#reach-the-server-through-a-proxy). |

## Start everything and sign in

On the first launch, create the settings file from the repository root.
Reuse that file on subsequent launches.

```bash
install -m 600 deploy/example.env deploy/.env
```

Set `LGTM_WEB_PASSWORD` in `deploy/.env` using a text editor. Keep the
password out of shell commands and logs. Run the launcher from the repository
root.

```bash
deploy/up.sh
```

The launcher prints a start line and a done line for each phase. The usual order
is `database`, `seal`, `vault`, `images`, `editor`, `server`, `web`, and `ready`.
When networks need replacement, the `images` phase runs once, before shutdown.
After startup it prints `postgres and openbao are healthy`. It then prints
the HTTPS address, the path to the copied root certificate, and the HTTP
address.

The stack serves no website. The desktop carries the interface and connects to
one of these addresses. A browser that opens an address gets status 404.
Choose **Connect** on the desktop, enter the address and sign in with the
configured password. If the desktop runs on another computer, follow the steps
to [reach the stack from another computer](#reach-the-stack-from-another-computer).

## Trust the local root certificate once

The desktop refuses a certificate that its computer does not trust. The HTTPS
address uses a certificate of the stack's own local authority. Trust that
authority once, or connect to the HTTP address on the same computer. A trusted
root can sign a certificate for any name.

Use the `web-root.crt` file at the path printed by the launcher. Its default
location is `deploy/.state/web-root.crt`. If the desktop runs on another
computer, run this copy command there first. Replace `stack-host` with the host
name you use for Secure Shell (SSH). Replace `stack-checkout` with the path to
the checkout on that host. If you set a custom state directory, use the
certificate path the launcher printed.

```bash
scp stack-host:stack-checkout/deploy/.state/web-root.crt .
```

On macOS, run this command from the folder containing `web-root.crt` to trust
it in your login keychain.

```bash
security add-trusted-cert -r trustRoot -p ssl \
  -k "$HOME/Library/Keychains/login.keychain-db" web-root.crt
```

On Linux, add the file to the certificate authorities of the system. On Debian
or Ubuntu, copy it to `/usr/local/share/ca-certificates/lgtm-stack.crt` and run
`update-ca-certificates` as an administrator. Restart the desktop afterwards.

## Installing the runner

Run `deploy/install-runner.sh` from the repository root with the stack
running on this computer. Use one account per computer.
Run the installer as the user who runs the coding agents. The installer refuses
to start while another install or removal for the same user holds the lock.
If an interrupted installer left the lock behind, confirm that no installer
is running and remove the empty directory `$HOME/.lgtm-runner-install.lock`.
The installation paths must use directories owned by you or root and protected
from writes by other users. A root-owned sticky directory such as `/tmp` may
be an ancestor of a protected directory. Use the physical paths of directories
with symbolic links in their paths.
On Linux, that user needs a running systemd user manager.
On macOS, run it from a logged-in desktop session.

The installer needs `go`, `docker`, `curl`, and `jq` on your shell's search
path. Use the same Docker Compose settings that you used to start the stack.
The installer builds the runner from this checkout. After a fresh install,
approve the waiting machine on the Machines page. The page shows when the
runner comes online.

The program is installed at `$HOME/.local/bin/lgtm-runner`. The state folder
defaults to `$HOME/.local/state/lgtm-runner`. To use another folder, set
`LGTM_RUNNER_STATE_DIR` to an absolute path on the first install.
A later install uses the folder recorded in the installed service.
The runner creates `~/studio-test` for working checkouts in the home folder of the user running the runner. An earlier install whose
`~/lgtm/repositories` folder exists keeps that folder. To use another location, pass `--repositories-folder PATH`
with an absolute path or a path that starts with `~/`. Create the custom
folder before installing. Later installs keep the saved location unless
you pass a new one.

Run the installer again to update the program. The installer restarts
the service with the same machine identity. If a coding agent is installed
in a new directory, add that directory to your shell's search path and run
the installer again so the service can find it.

### What a machine needs to run agents in a sandbox

Every agent runs in a sandbox that the runner puts around its harness. The
sandbox hides the owner's home folder, the runner's state folder and the
other checkouts, and it lets the agent write only its own folders. A machine
whose sandbox does not work runs no agent. Its details on the Machines page
show "Isolation" with "Missing" or "Refused", and New project on it is
refused.

On 2026-12-18, the owner decided to protect environment files at every agent permission level.
In every deployment mode, keep real secrets outside the checkout.
The runner hides existing `.env` and `.env.*` files at every depth in the project when it starts an agent, a test job, an action or a sandboxed preview.
Only `.env.example` and `.env.sample` are public templates.
Keep placeholders in both.
A symbolic link with a protected name or a protected file with multiple hard links prevents a start.
A preview needs a working job sandbox and runs with a private home.

On Linux, stop agents and previews before adding a new environment file.
Start them again after the change so the runner can mask the new name.
Restarting the runner alone leaves running agents in their original sandboxes.
On macOS, the sandbox also checks filenames at access time.
The rule cannot remove a secret from Git history, a copy under an unrelated name or a variable explicitly passed to an agent.

On Linux, the sandbox is bubblewrap, and it needs user namespaces of the
kernel for the user who runs the runner. The runner uses `/usr/bin/bwrap`
when root owns it. Otherwise, the runner installs the bubblewrap of the Codex
release in its own cache and uses that copy. Ubuntu 24.04 and later allow a
user namespace only to `/usr/bin/bwrap`, through the AppArmor profile
`bwrap-userns-restrict`, so install the distribution's `bubblewrap` package
there. On other distributions, the installed copy works when the kernel
allows user namespaces, which is the default. The runner checks its sandbox
at each start and at each scan of the machine's harnesses, and a scan after a
repair is enough.

On 2026-12-08, the owner decided that the Linux runner also installs pasta
when a trusted system copy is absent. Pasta gives each agent a private network.
The runner prefers a trusted `/usr/bin/pasta` and otherwise installs a pinned
static copy in its adapter cache without root or a system package manager.
The runner verifies the archive and executable checksums before use.
The publisher and verification evidence are in
[the pasta pins](../docs/specs/2026-12-08-pasta-pins.md).
Pasta also needs the kernel's network tunnel (TUN) device at `/dev/net/tun`.
A machine or container that does not expose that device cannot create the
private network, even when pasta is installed.
The probe checks that the machine's loopback services are unreachable and that
a name lookup works. If installation or the probe fails, the machine reports
its private network as unavailable, and launches share the machine's network.

A Codex agent below "Full access" also needs Codex's own sandbox to start
inside the runner's. The machine's details name the harnesses whose own
sandbox starts there. Where Codex's sandbox does not start, a Codex agent
runs only at "Full access".

On Linux, the agents of a machine share a part of its memory and processors
through the systemd user slice `lgtm-agents.slice`. The limits need the
running systemd user manager that the runner's service already needs. Without
it, the agents run without limits.

On macOS, the sandbox is Seatbelt, which the system's `/usr/bin/sandbox-exec`
applies. It needs no installation.

### The agents' limit and environment

In every deployment mode, the runner counts complete blocks of 256 mebibytes
of total memory when it starts.
It reserves the first block and allows two agents for each remaining block.
For example, a machine with 16 gibibytes allows 126 agents.
The minimum is one agent.
The maximum is 8,192 agents so that a complete inventory fits in one message.
If the memory size is unknown, the default is four agents.

Pass `--agent-limit N` with a number from 1 to 8192 to set a fixed local limit.
An override on the Machines page takes precedence until you clear it.
Lowering a limit leaves running agents in place.

An agent receives the runner service's search path, home folder, user, shell,
language, terminal, temporary folder and time zone. The sandbox hides the
user's runtime folder and session bus. The guard removes `XDG_RUNTIME_DIR`
and `DBUS_SESSION_BUS_ADDRESS` from the agent's environment. Pass
`--agent-env NAME` to give every agent of this machine the value that the
variable `NAME` has in the shell that runs the installer. Repeat the option
for each name, up to 32 names. A value holds at most 4096 bytes. Every agent
of the machine receives these values, so name no secret that an agent should
not read.

The installer refuses `PATH`, `HOME`, and every name that starts with
`LGTM_`, `CLAUDE_`, `CODEX_`, `ANTHROPIC_` or `OPENAI_`. The runner keeps
these away from its agents on purpose. The runner also keeps
`APP_SERVER_LOGS` away from a Codex agent, because the Codex adapter's log
would hold the secret of LGTM Studio's tool server. A run without the options keeps the
limit and the names saved earlier, and a later `--agent-env` adds a name
beside them. Both are saved in `settings.json` in the runner's state folder,
as `agent_limit` and `agent_environment`.

An agent that pushes over the Secure Shell (SSH) needs `SSH_AUTH_SOCK`. The
socket of an SSH agent in a remote shell disappears when that shell ends, so
name a socket that lasts, such as the SSH agent that the user's service
manager runs.

```bash
systemctl --user enable --now ssh-agent.service
ssh-add
SSH_AUTH_SOCK=$XDG_RUNTIME_DIR/ssh-agent.socket \
    deploy/stack-service.sh runner --agent-env SSH_AUTH_SOCK --agent-limit 8
```

The unit `ssh-agent.service` and the socket's path depend on the system. Use
the ones that your system's OpenSSH package provides.

### What each harness can do at each level

Check E7 of sprint 10 ran a real lead of each harness on 2026-12-01, on a
private stack and a clone of this repository whose `origin` was a bare
repository on the same disk. Each lead started one builder, the builder ran
the Go check and one package of tests against PostgreSQL in Docker, and the
lead committed the builder's file and pushed the builder's branch.

- **Claude Code at "Automatic review".** The lead started a builder in its own
  worktree on a branch that the server named. The builder ran the Go tests and
  the PostgreSQL tests in Docker. The lead committed in the builder's worktree
  and pushed the branch. Nothing asked for a permission.
- **Claude Code at "Full access".** The same steps worked. The repository's
  commit hook refused the lead's first commit message, because it held an
  attribution trailer, and the lead's commit without it worked.
- **Codex at "Automatic review" and "Full access", before a repair.** The lead
  could not start a builder at either level. Its call of the tool
  `start_worker` failed, because the runner did not install Codex's companion
  program `codex-code-mode-host`. The runner now installs it beside Codex
  (issue 1852, closed).

A second run on 2026-12-01, after that repair, checked teams that use Codex,
with every lead at "Full access":

- **A Codex lead with a Codex builder.** The lead started the builder on a
  branch that the server named. The builder ran at "Automatic review", the
  default level of a builder, and wrote its file. Its next shell command
  failed, because Codex's sandbox needs bubblewrap and the machine had none
  (issue 1854). The lead committed the file and pushed the branch.
- **A Claude Code lead with a Codex builder.** The lead passed the harness
  `codex` and the level "Full access" to `start_worker`. The builder wrote its
  file and ran `git status`, and the lead committed and pushed the branch.

The runner now installs the bubblewrap of the Codex release beside Codex on
Linux (issue 1854, closed). Codex runs a bubblewrap from the search path when
the machine has one, and otherwise this copy. macOS uses Seatbelt and needs
none. A third run on 2026-12-01 checked the repair on a machine without
bubblewrap:

- **A Claude Code lead at "Full access" with a Codex builder at "Automatic
  review".** The builder wrote its file, ran `git status --short` inside
  Codex's sandbox and answered with its output. The builder's call of `rg`
  failed, because the runner does not install the `rg` of a Codex package
  (issue 1856), and the builder used `find` instead.

The runner now installs the ripgrep 15.2.0 that Codex 0.172.0's own package
pins, in an entry of its own, and puts that folder first on a Codex agent's
search path (issue 1856, closed). No run with a real Codex has checked it yet.

A Codex agent reads the owner's own global Codex instructions and skills
(issue 1855). The server accepts a Codex builder once the selection registry's
change of the worker rules is in place; before it, the server refused every
builder that does not run on Claude Code.

A builder does not commit or push, by its role. The lead commits a builder's
work in the folder that `read_worker` names, and pushes the builder's branch.
The script `scripts/check-go.sh` needs `LGTM_LINK_BASE`, the commit of the
link's freeze, in a clone whose history holds the frozen link record. Without
it, the script stops with an error after every test has passed.

Pushing to `origin` over SSH needs `SSH_AUTH_SOCK`, as the section above
says. The check pushed to a repository on the same disk, so it did not
exercise SSH.

### Update a runner that the server does not manage

The server updates a managed and approved runner when it connects. The service
file of a managed runner sets `LGTM_MANAGED_RUNNER`. A runner of an older local
installation takes its update from `deploy/install-runner.sh`.

The server and the runner must speak the same revision of the link, which is
revision 9 on 2026-12-25. The server never opens the link to another revision.
It gives a managed runner of another revision only the signed update, and the
runner installs it and starts again. It refuses every other runner with
`link_revision_mismatch`. That runner stops, and the machine shows as offline
until a matching runner connects. The Machines page does not show this reason.

The signed update is the way for a managed runner on another computer. A runner
of revision 7 allows 14 seconds for the download. When the download takes
longer, for example over a slow network, that runner tries again without end
and stays offline. Run the installer on that computer then, as in step 3.
A managed runner that has stopped needs one start:
`systemctl --user restart lgtm-runner.service` on Linux. For a runner that is not managed, update the stack first, and then the
runner:

1. Take a backup with `deploy/stack-service.sh backup`.
2. Run `deploy/stack-service.sh update`. It also runs the runner's installer
   for a runner of this computer that joined this stack.
3. Run `deploy/install-runner.sh --server ADDRESS` as the service user on every
   other computer with such a runner, where `ADDRESS` is the address of this
   server. Without `--server`, the installer expects the stack on the same
   computer. The installer keeps the state folder and restarts the runner.
4. Read the Machines page, and check that each machine is online again.

#### Recover from an interrupted update

If a start leaves it unclear whether the database changed, stop the new
server. Read the numbered changes in the installation's PostgreSQL database.

```sql
SELECT part, version FROM schema_migrations ORDER BY part;
```

Compare the list with the migrations of the old and the new checkout. When no
new change was written, the old images can start with the same settings. When
one was written, keep the database and the state folder, and run the update
again with the same settings.

If the installer stops after it replaced the program, check the service
definition, the installed program and the running process, and run the same
installer again as the service user.

For a revision mismatch, install a matching runner and keep its state. For
damaged runner history, recover the complete history from immediately before
the damage, or remove the machine and enroll it again with fresh state. Keep
backups and credentials private throughout the recovery.

### Linux service and logs

The systemd user unit is installed at
`$HOME/.config/systemd/user/lgtm-runner.service` by default.
If `XDG_CONFIG_HOME` is set to an absolute path, the unit is installed under
that directory at `systemd/user/lgtm-runner.service`. The installer ignores a
relative value, as the Base Directory Specification of the X Desktop Group (XDG) asks.
Read the runner's output with `journalctl --user -u lgtm-runner.service`.

If the runner refuses an unsafe `runner.db`, it exits with status 78 and
systemd leaves it stopped. Repair the file as described in the journal, then
run `systemctl --user start lgtm-runner.service`.

The unit sets `KillMode=process`, so a stop or a restart of the service ends
only the runner. The agents' keepers keep running, and the next runner
attaches to them. Each keeper runs its agent's processes below it, and they
stay in the service's control group. At a stop, systemd writes a line for
each process that it left running. At the next start, it writes "Found
left-over process" for each of them, with a second line about an unclean
termination. These lines are expected.

The runner can reconnect after a reboot before you log in when lingering
is enabled for its user and Docker starts at boot. Lingering lets the
user's services start at boot. The installer reports an error if it cannot
enable lingering, even though the runner is installed.

### macOS launch agent and logs

The launch agent is installed at
`$HOME/Library/LaunchAgents/dev.lgtmstudio.runner.plist`.
The agent starts the runner when its user logs in.
Read the runner's output in `$HOME/Library/Logs/lgtm-runner.log`.

The launch agent sets `AbandonProcessGroup`, so a stop of the runner leaves
the agents' keepers running, and the next runner attaches to them.

### Remove the runner or join again

Run `deploy/install-runner.sh --remove` to stop the runner and remove its
program and service. This command keeps the state folder.
The removal ends every agent of this machine. It stops the runner first,
and then ends the agents with the installed program's role `end-agents`.
When an agent cannot be ended, the command exits with an error and keeps the
program and the service, so that a second run can end the agent. A stop of
the service by itself ends no agent.

Join again if the machine was removed on the Machines page, the published
port changed, or a previous join did not finish.

1. Run `deploy/install-runner.sh --remove`.
2. Remove the old machine on the Machines page if it is still listed.
3. Move the state folder aside by hand. Keep the moved folder's private
   permissions until you delete it, because it contains the machine's
   private key.
4. Run `deploy/install-runner.sh` again. If you used a custom state folder,
   set `LGTM_RUNNER_STATE_DIR` again when you install.

### Join token access

Anyone who can run a command inside the server's container can make a
join token. The installer sends the token to the runner on standard input.
It passes a dash as the token argument. A manual join that supplies the
token as an argument exposes it in the process list while the command runs.

## Change the password

Edit `LGTM_WEB_PASSWORD` in `deploy/.env`. Run `unset LGTM_WEB_PASSWORD`
in the shell so the file supplies the replacement. Run `deploy/up.sh` again
to apply the change. The change ends all existing sessions. Sign in
again with the replacement password.

## Remove the password

Complete any network replacement with a valid password first.
If a network change is pending, a start without a password leaves the old
server running and its sessions active.

Delete `LGTM_WEB_PASSWORD` from `deploy/.env` and run
`unset LGTM_WEB_PASSWORD` in the shell. Run `deploy/up.sh` again. The
launcher reports the server's `Session revocation committed.` diagnostic
when all existing sessions have ended. It reports
`LGTM_WEB_PASSWORD is missing or invalid.` and stops the server.
If it reports `Session revocation was not confirmed.`, run `deploy/up.sh`
again before setting a password.

## Reach the stack from another computer

The stack publishes its ports on loopback by default. Pass `--lan` to
`deploy/stack-service.sh install`, `deploy/stack-service.sh update` or
`deploy/up.sh`, or set `LGTM_WEB_ADDRESS=0.0.0.0` in the environment or in
`stack.env`, to publish both server ports and the plain display ports on
every Internet Protocol version 4 (IPv4) address. The standalone launcher saves
the address in `deploy/stack.env`, and the installed service uses `stack.env`
in its data folder. Use `--loopback` to save the loopback address again.

Connect the desktop to one of the addresses listed by the launcher, or use the
stack computer's host name.
Port 8790 is the everyday stack's HTTP port. If your `stack.env` sets
another `LGTM_WEB_PORT`, use that number. The
stack answers every host name over plain HTTP. The server accepts a request
whose origin names the host that it was sent to, and it sends the
session cookie without the secure attribute. "Add a machine" there
gives a join token for that address, and the machine connects there over
plain HTTP. The mockups open at the address of the server, below `/frames/`.
The previews and the design editor open in frames on
the plain display ports `LGTM_DISPLAY_PLAIN_PORTS`, 8830 to 8849 by default,
at the host of the page. The stack publishes them on the same address as the
server, so another computer reaches them too.

The HTTPS display ports stay on the loopback address. From another computer,
the desktop can also show a running preview through the one HTTPS address of
the server. It tries the display port first. If the port is unreachable, the
desktop gives the preview a separate local address and forwards its requests
through the server's `/frames/` path. The same frame still uses one display
port on the server. Closing the viewer releases both addresses. The design
editor of the desktop always works this way. A preview opened in a separate tab
still needs a reachable display port.

Without that setting, forward both loopback ports with SSH. Replace `stack-host`
with the host name you use to connect to the computer running the stack.

```bash
ssh -N -L 8787:127.0.0.1:8787 -L 8788:127.0.0.1:8788 stack-host
```

If you changed either port, use its configured number at both ends of its
forward. The server checks the origin against the configured port.
Connect the desktop to the forwarded address.

## Reach the server through a proxy

A desktop or a machine elsewhere reaches the server under a public name,
through an HTTPS proxy that you run on the computer of the stack. The stack
still publishes its two ports on the loopback address only, and it never asks
for a public certificate. The proxy ends the encryption with a certificate that
the other computers trust, and it forwards to one of the stack's loopback ports.

1. Choose the public name, such as `studio.example.net`, and point it at the
   computer of the stack. Give the proxy a certificate for that name.
2. Set the public origin in the settings file `stack.env` of the data folder.
   Write the scheme `https://`, the host name in lowercase, and the proxy's
   port only when it is not 443. Write no path and no trailing slash.

   ```bash
   LGTM_WEB_PUBLIC_ORIGIN=https://studio.example.net
   ```

3. Run `deploy/stack-service.sh update`, so that the stack reads the setting.
4. Let the proxy forward the public name to the stack's plain loopback port,
   which is 8790 on the everyday stack. The proxy speaks cleartext HTTP/2
   (h2c) to that port, because a machine's link is a stream in both
   directions, which HTTP/1.1 does not carry. The proxy keeps the
   `Host` header and passes a streamed answer on at once. With Caddy as the
   proxy, the site reads as follows.

   ```text
   studio.example.net {
       @socket header Upgrade websocket
       reverse_proxy @socket 127.0.0.1:8790
       reverse_proxy h2c://127.0.0.1:8790 {
           flush_interval -1
       }
   }
   ```

   The proxy must pass every path of the server, also `/frames/*`, which holds
   both recorded pages and the requests of desktop previews. Keep the
   `Content-Security-Policy` header on these answers. It keeps an agent's page
   out of the website's origin. Pass the `X-Lgtm-Frame` request header and the
   `X-Lgtm-Frame-Policy` and `X-Lgtm-Frame-Cache` response headers unchanged.
   Use HTTP/1.1 for WebSocket upgrades so that hot reload reaches the preview.
   Forward streamed responses as they arrive.

   A proxy that serves the stack under a path, such as
   `https://studio.example.net/lgtm`, removes that path before it forwards.
   Save that address as the public address in Remote access, and the join
   tokens carry the path to the machines. With Caddy, the route reads as
   follows.

   ```text
   studio.example.net {
       handle_path /lgtm/* {
           @socket header Upgrade websocket
           reverse_proxy @socket 127.0.0.1:8790
           reverse_proxy h2c://127.0.0.1:8790 {
               flush_interval -1
           }
       }
   }
   ```

   A proxy may forward to the HTTPS loopback port, 8791 on the everyday stack,
   instead. It then sends no server name, and it trusts the stack's local root
   certificate.

5. Connect the desktop to `https://studio.example.net`, and sign in.

Over HTTPS, the stack answers the public name and the loopback names. It
refuses every other host name with status 421. The server accepts the public origin beside
the loopback origins, and it sends the secure session cookie with
the strict same-site rule. A request from any other origin is refused. Keep
the proxy on the same computer, because the stack's ports answer only there.

## Host the interface on your own web server

The interface is a static site, so your own web server can hand it out to a
browser. The stack needs no change for it. This way works in every deployment
mode in which a browser reaches the web server. The desktop never needs it,
because it carries the interface.

1. Build the interface from the commit that the server runs. The interface and
   the server must speak the same contract revision.

   ```bash
   pnpm install --frozen-lockfile
   VITE_LGTM_SERVER=/ pnpm --filter @lgtm/ui build
   ```

   The value `/` means the address of the page itself, so the page never asks
   for a server. The files are in `src/client/ui/dist`.
2. Copy that folder to the web server, such as to `/srv/lgtm-studio`.
3. Set `LGTM_WEB_PUBLIC_ORIGIN` to the address of the page, as
   [Reach the server through a proxy](#reach-the-server-through-a-proxy)
   describes. The server refuses a sign-in from another origin.
4. Pass the paths of the service to the stack, and serve the folder for every
   other path. With Caddy, the site reads as follows. Voice has a line of its
   own because it is a WebSocket, which starts over HTTP/1.1. The path `/frames/*`
   carries mockups and desktop previews. It also accepts WebSocket upgrades.

   ```text
   studio.example.net {
       handle /lgtm.v1.Voice/Call {
           reverse_proxy 127.0.0.1:8790
       }
       handle /frames/* {
           reverse_proxy 127.0.0.1:8790 {
               flush_interval -1
           }
       }
       @service path /lgtm.v1.* /lgtm.link.v1.* /mcp /github/app/* /install/*
       handle @service {
           reverse_proxy h2c://127.0.0.1:8790 {
               flush_interval -1
           }
       }
       handle {
           root * /srv/lgtm-studio
           file_server
       }
   }
   ```

The addresses inside the interface follow a `#`, so the web server needs no
rule for them. Build and copy the folder again after each update of the stack.
In a browser without the desktop, a preview or the design editor still needs
a reachable HTTPS display port. Mockups need no display port.

## Find the published ports from another tool

Run the following commands from the repository root after the launcher
finishes. Use the same project settings and shell as the launcher.

```bash
docker compose -f deploy/compose.yaml port web 8080
docker compose -f deploy/compose.yaml port web 8443
```

The first command reports the HTTP address. The second reports the HTTPS
address. Compose reads the ports and project name from `deploy/.env` when
they are set there. If you launched with `COMPOSE_ENV_FILES` set, keep its
value for both commands.

## Read server and runner diagnostics

On 2026-12-24, Studio replaced the temporary log collector with an opt-in activity history.
Capture starts off in every deployment mode.
Ordinary operational logs continue independently.
In Personal mode, **Studio → Show Personal logs** and the tray menu open the [desktop log window](../src/client/electron/README.md#read-diagnostics-in-studio).
A terminal launch also shows these screened events on standard error.

Open **Settings → Diagnostics** and turn on **Capture diagnostics for 30 minutes**.
Only the signed-in session that enabled capture can read or stop it.
Choose **Server** for sent commands, accepted reports, refusals and disconnections.
Choose **Runner** for the last event sent, the number of goroutines and pauses caused by credential screening.
Both components show command outcomes, refused starts, message delivery, warnings and errors.
Filter by the runner or agent identifier to follow one failure.
A withheld message has the code `withheld` and its thread item number.
The time filter uses the server's receipt time.
The viewer refreshes every five seconds during capture.
An approved runner answers on its next heartbeat after receiving a request, so the first sample can take twenty seconds.

Personal mode uses the local server.
Connect and the browser use the selected server and its approved runners.
No deployment needs a separate listener or an additional credential.
The runner sends only screened event names, levels, codes, identifiers, counters and the replay flag through the authenticated link.
The runner can send up to 64 records on each heartbeat.
A disconnected runner can report its own warning if it reconnects within thirty seconds of the last request.
The server adds the runner identifier from that connection.
The history excludes free-form output, prompts, arguments and credentials.
Agents have no access to the owner's diagnostic history.

The server keeps the latest 512 records per component for each runner in memory.
The viewer counts records lost to the limits since capture began.
Turning off capture clears both histories and stops new sample requests.
The server rejects late samples from earlier captures.
Capture also ends when the session expires or signs out, when the server stops, or after thirty minutes.
