# The website ships with the desktop

On 2026-12-20, the owner chose to separate the website from the server completely.
This replaces the earlier proposal to download a production website from a separate address.
Keep pull request 198 open for repairs, including the startup and voice work.

## Where the window gets its files

The released Electron app includes the website.
Personal and Connect use that same website for local and remote servers, regardless of transport.
A production server supplies services. It neither publishes the Studio website nor supplies fallback files.
A person installs the desktop to use the released interface.

Development may use a separate website host for hot reload.
The development address is independent of the server selected in Connect.
The sample website remains a development tool.

Removing the static website affects the [server release](../../scripts/release/server.sh) and the [gateway](../../deploy/Caddyfile).
Keep the service routes for sign-in, machine connections, installers, voice, previews and the editor.
After GitHub setup, the person must be able to return to Connections in the desktop.

## How updates and compatibility work

The open window checks periodically and offers the person an update.
A separately served development website can offer a reload.
A released website changes with the installed desktop, so the app offers an installation and restart when needed.
The person can defer it without interrupting work.
An update to an independently installed add-on requires its own action in Add-ons.

The website and server must use exactly the same contract revision.
Check the server's reported revision before switching.
For Connect, compare the proposed update with the selected server before offering it.
For Personal, check the proposed website against the bundled server that will ship with it.
Check again when connecting after an update.
If the revisions differ, show both revisions and explain why the connection cannot proceed.
Choosing an older website is deferred. The app never silently downloads one from the connected server.

The release mechanism still needs platform verification.
[Electron's built-in updater](https://www.electronjs.org/docs/latest/api/auto-updater) covers macOS and Windows.
Linux needs a separate distribution path.

## What the earlier download implementation does

The following sections preserve the review of the code on this branch.
They describe the earlier design so the builder can account for its findings.

**The website build writes a list.**
`bundle.json` names every built file with its size and its 256-bit Secure Hash Algorithm (SHA-256) digest.
The code is in [`bundle-list.ts`](../../src/frontend/bundle-list.ts) and [`vite.config.ts`](../../src/frontend/vite.config.ts).

**The desktop keeps one copy for each website address.**
The copy lives under `website-copies` in the desktop's data folder.
The code is in [`website-bundle.mjs`](../../src/desktop/website-bundle.mjs).

**The copy is brought up to date when a page loads.**
The desktop asks the website's address for the list.
It downloads the files that changed and checks every file against its hash.
It serves the checked bytes from memory, so a later change to the folder cannot reach a page.

**The loopback forwarder serves the copy.**
The forwarder of pull request 192 answers the website's files from the copy.
It forwards every other request to the server.
The code is in [`loopback.mjs`](../../src/desktop/loopback.mjs).

**A setting names the website's address.**
It is `websiteSource` in the configuration file, or `LGTM_DESKTOP_WEBSITE_SOURCE` in the environment.
Without it, the desktop asks the server's own address for the list.
See [the desktop's instructions](../../src/desktop/README.md).

## Where the earlier download code runs

| Window | Uses the copy |
|---|---|
| A desktop set to one server at a plain Hypertext Transfer Protocol (HTTP) address on the network | Yes |
| A Connect window to a plain HTTP server on the network | Yes |
| Any window to a server over Hypertext Transfer Protocol Secure (HTTPS) | No |
| Any window to a server at a loopback address | No |
| The Docker Compose launcher | No |
| Personal, which shows the website packaged with the app | No |

The copy exists only where the loopback forwarder runs.
The forwarder runs only for a plain HTTP network address.

## What was checked

- The unit tests of the list, the copy and the forwarder pass. Two of them fail when an earlier defect is put back.
- The desktop suite, the website tests and both type checks pass with `dev` at `6581dded7` merged in.
- A clean build into another folder writes the list there.
- Two browser specs pass through the suite's setup.
- A run against a real stack on plain HTTP served the page from the copy. That run was made before the four review fixes and was not repeated.

Not checked: a Mac, a packaged build, a website address over HTTPS, and the Connect window with a copy in a browser test.

## The seventeen findings from the original review

An independent review read the branch at `3ac2bff73` on 2026-12-20.
This design change alone closes none of them.

### Gaps against the original download design

1. **A server over HTTPS never gets the copy.** Production servers use HTTPS. The table above shows the gap.
2. **The copy changes only when a page loads.** A window that stays open keeps the old website until a reload. The reload waits for the list and for the whole download.
3. **One website address serves every server.** Nothing pairs the published website with the contract revision of the server it talks to. A mismatch shows the website's wrong-server error.

### Defects in what is built

4. **The download fails through most HTTPS set-ups.** It uses the `fetch` of Node.js and refuses every redirect. A private certificate authority fails, and a system proxy is ignored. The `fetch` of Electron's `net` module would use the system's certificates and proxy.
5. **A failed update sends that page load to the server.** A checked copy is in memory at that moment. A content network that serves a fresh list with one stale file causes this on every load.
6. **Every page on one forwarder shares one pointer to the copy in use.** A later page load changes the files that an open page receives. A part of that page that loads late can then fail.
7. **Two copies on one folder break each other's downloads.** Closing a Connect window during a download and reopening it does this.
8. **After one file fails, the other downloads keep running.**
9. **A server that is down may no longer show the desktop's retry page.** The page now comes from the copy, so the load succeeds. The automatic sign-in with a password file then runs once against a dead server. This one is not verified.

### Smaller points

10. A file of a kind that the desktop's type table does not know is downloaded and never served from the copy.
11. An answer from the copy lacks two headers that Personal's host sets.
12. The build does not check its list against the desktop's rules. One unusual file name makes every desktop ignore the list without a message.
13. Old copies are removed only at a launch.

### Tests that are missing

14. No workflow runs `website-bundle.test.mjs` or `loopback.test.mjs`.
15. The Connect window with a copy has no test.
16. No test runs the Vite step, and none gives the build's list to the desktop's reader.
17. `a server keeps its loopback port across launches when the port is free`, from pull request 192, failed once on a port collision.

## How to account for the earlier findings

Keep [issue 2518](../issues.md) open until the builder records evidence for each finding.
Check findings 1 to 3 against the packaged website, the update prompt and contract matching.
Reproduce the server outage in finding 9 even when the local page loads successfully.
For findings 4 to 8 and 10 to 16, repair and test each retained path.
Where a path disappears, show that the old behavior is unreachable and document the replacement checks.
Retest the port collision in finding 17 if the forwarder remains.

## How it behaves in each deployment mode

See [the deployment modes](../modes.md).

- **Single node local mode.** Personal opens the packaged website and connects it to the bundled server.
- **Multi node local mode.** The same website connects to the selected network server or to a local server with several clients.
- **Single node remote mode and multi node remote mode.** The same website connects to the remote server. The number of clients changes no website files.
- **Development and sample mode.** A development browser may load the separate website. The sample needs no server.

## How a builder checks the result

- A packaged installation opens Personal and Connect without a website download. No request to the selected server asks for a Studio website file, including on reload or failure.
- A server installation works without publishing the website. Sign-in, machine connections, GitHub setup, the editor and previews still work.
- A server outage offers retry even though the local page loads. Recovery restores the sign-in flow.
- A mismatch shows both revisions and blocks incompatible use. A failed compatibility check leaves the previous connection usable.
- An open window offers a compatible update. Deferring it preserves the running session. An approved update opens the matching website.
- A development reload uses the separate development host.
- A voice call works after Connect to a plain HTTP server on the local network.
