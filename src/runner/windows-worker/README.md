# Running a local Studio worker on Windows

On 2026-12-12, the Windows desktop work adopted a dedicated Windows Subsystem for Linux 2 (WSL 2) distribution for local agents and tests.
The web server runs as a native Windows program.
The Windows runner starts the matching Linux runner inside the distribution.
The Linux runner owns the checkouts, agent homes, credentials and test jobs.
The website sees one Linux machine for this worker.

## What the computer needs

Use Windows 11 with WSL 2 already installed and [mirrored networking](https://learn.microsoft.com/windows/wsl/networking#mirrored-mode-networking) enabled.
The worker must be able to reach the local server through loopback.
Linux must allow the unprivileged user namespaces that Bubblewrap needs.
The application data and the bundled image must be on trusted local drives.
The import needs room for both the image and the Linux virtual disk.

Studio does not enable Windows features or edit global network settings.
The worker image disables Windows drive mounts and Windows program interoperation in its own distribution.
Use a repository cloned into the worker.
A Windows checkout or a Windows sign-in directory is never mounted into an agent home.

## What the desktop starts

For a new local installation, Studio shows the prerequisites and asks before importing the bundled image.
Cancelling leaves the distribution uninstalled.
Choosing to run the server alone skips local agents and tests for this launch.
The installation checks the image against its packaged checksum.
It imports a distribution named `LGTM-Studio` into a new private folder.
The runner records the Windows registration identifier there.
It refuses to use a distribution with the same name and a missing or different identifier.

The runner checks the guest account, home, Windows interoperation, drive mounts and runner version.
It runs the agent isolation probe and a separate job inside Bubblewrap.
The job must write to its own folder without reading the adjacent private file.
The desktop checks the local server from inside the worker before obtaining an invitation.
It sends the invitation through standard input.
It uses the returned machine identifier and address for local approval.
The machine key stays in the guest.

On restart the desktop reuses the existing enrollment.
An incomplete import, lost key or incompatible guest stops startup.
Studio preserves the installation for recovery.
The launcher does not automatically replace or upgrade the guest.
Closing the last window leaves the worker running.
Explicit Quit ends the agents and closes the runner input before stopping the server.

## What changes in other modes

Adding runners to the local server keeps the same local worker.
A server-only host does not import a distribution.
A viewer connecting to a dedicated server does not need a local worker.
The standalone native Windows runner supports enrollment, repository operations and owner terminals.
It refuses local agent and test execution because Windows job objects alone cannot isolate a checkout.
Use a separately enrolled Linux or macOS worker for those jobs.
The dedicated server distribution and existing Compose installations keep their own startup paths.

## What to verify before release

On a clean target, cancel setup and confirm that no distribution appears.
Test the server-only choice without WSL 2.
Test a mismatched checksum, an occupied name and a missing loopback connection.
Confirm that none starts an unconfined process or consumes a fresh invitation.
Then accept setup and verify one online machine, an isolated agent turn and a test job.
Close the window during the turn and reopen the same conversation.
Quit and restart the application.
Check that the machine identifier and the checkout survive.
Verify recovery and an upgrade separately before advertising support.
