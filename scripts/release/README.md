# Build and verify Studio downloads

The [release workflow](../../.github/workflows/release.yml) implements the [manual release decision of 2026-12-12](../../docs/specs/2026-12-12-desktop-and-server.md#what-a-release-must-contain).
Run it from GitHub Actions with a trusted branch or tag and a new stable version such as `v1.2.3`.
Every job checks out the commit selected at dispatch.
The workflow never starts on a push or as part of a Studio test job.

Leave **publish** unchecked for a candidate.
The run produces downloadable artifacts and checksums without creating a GitHub Release.
A candidate has no distribution signature.
The Apple silicon candidate has a local ad hoc signature so its executables can run.

## What the build produces

| File | Purpose |
| --- | --- |
| `LGTM-Studio-linux-amd64.deb` | Install the desktop on Debian for x86-64. |
| `LGTM-Studio-macos-arm64.dmg` | Copy the application to Applications on a Mac with Apple silicon. |
| `LGTM-Studio-windows-amd64.exe` | Install the desktop for the current user on Windows for x86-64. |
| `LGTM-Studio-server-linux-amd64.tar.gz` | Run the dedicated Docker Compose stack on Linux for x86-64. |
| `server-setup.md` | Follow the instructions for that server version. |
| `release.json` | Check the source commit, version, build mode, file names, sizes and digests. |
| `SHA256SUMS` | Verify the five downloads and the manifest with the 256-bit Secure Hash Algorithm. |

In either local mode, the desktop can host the server and its embedded store.
A second runner receives its installer from the hosting computer.
In either remote mode, use the dedicated distribution on the server and connect the desktop to it.
The package selection is independent of the number of runners.

The Linux builder extracts the editor, editor notices and runner downloads from the same images as the dedicated server.
It builds the interface with `src/client/packaging/interface.sh`, because the dedicated server serves no website.
The desktop also receives native server and runner executables.
The Linux and macOS packages include the pinned `act` program beside the runner.
The desktop includes the editor's static files only.
The dedicated server also includes the headless editor service.
The bundled installer supports Linux on x86-64 and Arm64 and macOS on Apple silicon.
The Windows desktop installer is a separate download.
Do not count a native Windows enrollment as proof that isolated work can run.

## How the Windows installer carries the Linux worker

The Linux builder exports a Debian x86-64 filesystem for Windows Subsystem for Linux 2 (WSL 2).
It uses the Linux desktop runner because the guest and Windows runner must report the same release version.
The builder checks the guest account, tools, runner bytes and permissions.
The guest configuration disables Windows drive mounts and Windows process interoperation.
Only the Windows job downloads this export.
It checks `worker/rootfs.tar` and `worker/rootfs.tar.sha256` against the Linux job's digest before packaging and again after a test installation.
The installer and the automated tests never import a distribution.

For a local Windows host that also runs a runner, use Windows 11 with WSL 2, mirrored networking and working Linux user namespaces.
The desktop asks for permission before importing the dedicated `LGTM-Studio` distribution.
Declining leaves the system unchanged.
An explicit server-only launch needs no worker.
The remote viewer and separate client profiles retain their own startup paths.
The installer leaves an existing distribution and its private data alone.
An incompatible guest blocks local work until a compatible upgrade path is available.

## Prepare the runners and protect publication

Use a disposable Linux x86-64 self-hosted runner with the additional label `lgtm-release`.
Give it its own local Docker Engine and no access to live installations.
Reserve a core for operations in the host or virtual machine allocation for that engine.
The Linux build shell also excludes one physical core from its allowed set when the topology is visible.
On a single core it leaves one logical processor free when possible.
It removes its private temporary directory after each step.
A separate Docker daemon does not inherit the shell's processor limits.
The build leaves versioned image tags in this engine.
Use Docker Engine 28 or newer, Compose 5.5 or newer, BuildKit, Git, Bash, taskset, setsid, GNU tar and core utilities, Python 3, jq, curl, file, flock and dpkg-deb.
Install bubblewrap with support for `--bind-fd` and `--ro-bind-fd` and enable unprivileged user namespaces on the isolated builder.
The build fails if the worker isolation test is skipped.
Allow enough disk space for the editor build, six server images, the worker image and extracted copies of both bundles.
The workflow sets up Go and Node.js.
The native jobs use Ubuntu, macOS with Xcode tools and Windows with the Windows signing tools.
The Windows job installs the Nullsoft Scriptable Install System.

Restrict the `release-build`, `release-linux-amd64`, `release-macos-arm64`, `release-windows-amd64` and `release` environments to trusted refs.
Configure required reviewers on `release` before enabling publication.
The workflow depends on the repository's environment protection rules for the human approval step.
Keep the `candidate` and build environments free of signing secrets.

- In `release-macos-arm64`, store the base64-encoded Developer ID Application certificate and key in `MAC_CERTIFICATE_BASE64`.
  Set the secrets `MAC_CERTIFICATE_PASSWORD`, `APPLE_ID`, `APPLE_TEAM_ID` and `APPLE_APP_SPECIFIC_PASSWORD`.
- In `release-windows-amd64`, store the base64-encoded signing certificate and key in `WINDOWS_CERTIFICATE_BASE64`.
  Set the secret `WINDOWS_CERTIFICATE_PASSWORD` and the variable `WINDOWS_TIMESTAMP_URL` for the timestamp service.
- Allow the publication job to write repository contents using the run's GitHub token.
  Use a fresh version tag.
  An existing tag must point directly to the selected commit.

## Check the downloads before approving publication

Select **publish** for a fresh run that signs the macOS and Windows builds.
The macOS job checks the signed application and disk image after notarization.
The Windows job verifies Authenticode signatures and runs the installer in a temporary directory.
The Linux job extracts the Debian package.
Each job probes the packaged Electron runtime and native programs.
The server job starts a disposable Compose project outside the checkout and checks the health address and the installer.
It also checks that the server serves no website.

Before approving the `release` environment, download the four `download-` artifacts and the `checksums-` artifact for that attempt.
Extract them together and run `sha256sum --check SHA256SUMS` on Linux.
Keep the run pending until the platform checks below pass on these files.

1. Install each desktop on a clean machine and launch it from the desktop.
   Verify that the interface and editor load without a checkout or Docker.
2. Start an isolated agent and a test job on each supported setup.
   On Windows, cancel setup once and confirm that no distribution was imported.
   Then approve setup and verify the isolated worker and its connection to the local server.
   Confirm that a restart reuses the same enrolled worker.
   Confirm that closing and reopening the window leaves the work running once.
3. Quit and restart each installation.
   Upgrade an earlier version with saved state and verify that the data and identity survive.
4. Follow `server-setup.md` on a clean host.
   Enroll a second machine and verify backup and upgrade with disposable data.

The final job regenerates the checksums and compares them with the approved run.
It uploads only the listed files to a new draft.
It checks the draft's revision and every remote file's name, size, upload state and digest.
One final request publishes the draft and marks it latest.
A failed build or incomplete draft leaves the previous latest release available.
If the connection fails during the final request, inspect the release before retrying.
A failed upload can leave an unpublished draft for inspection.
Restart all jobs together so the workflow never reuses files from another attempt.

## Exercise the release checks offline

From the repository root on Linux, use Node.js 26.13.0 and the tools listed above.
The tests use synthetic signing, deployment and GitHub responses.

```sh
node --test scripts/release/*.test.mjs
bash scripts/release/server.test.sh
bash scripts/release/worker.test.sh
actionlint -config-file scripts/release/actionlint.yaml .github/workflows/release.yml
```

To check a native build without publishing, use a new output directory for each target.

```sh
bash scripts/release/build.sh v1.2.3 linux-amd64 ./linux-amd64
bash scripts/release/build.sh v1.2.3 macos-arm64 ./macos-arm64
bash scripts/release/build.sh v1.2.3 windows-amd64 ./windows-amd64
```
