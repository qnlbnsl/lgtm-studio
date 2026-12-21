# The desktop's copy of the website: design, state and open findings

On 2026-12-20, the owner decided that the desktop keeps its own copy of the website.
This document records that decision, what the branch `feat/desktop-website-bundle` builds, and what a review found missing.
The branch is pull request 198.
It is not merged, and it is not ready to merge.

## What the owner decided

- The website is published at an address of its own. That address is separate from the server.
- The desktop downloads the website from that address and keeps a copy on the computer.
- When the published website changes, the desktop downloads the new files and uses them.
- During development, the address is the server's own address. In production, it is a domain that the owner publishes.
- The owner decided on 2026-12-20 that another agent continues this work from this document.

## What the branch builds

**The website build writes a list.**
`bundle.json` names every built file with its size and its SHA-256 hash.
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

## Where the copy is used today

| Window | Uses the copy |
|---|---|
| A desktop set to one server at a plain Hypertext Transfer Protocol (HTTP) address on the network | Yes |
| A Connect window to a plain HTTP server on the network | Yes |
| Any window to a server over HTTPS | No |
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

## Findings that are open

An independent review read the branch at `3ac2bff73` on 2026-12-20.
None of these findings is fixed.

### The branch does not meet the decision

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

## Decisions the owner still has to make

**How a server over HTTPS gets the copy.**
One option serves the copy from an Electron protocol handler on the window's session.
Another option loads every server through the desktop, as [the startup design](2026-12-20-desktop-startup-sequence.md) already proposes for one main window.
The second option makes the copy one part of that rework.

**Whether an open window updates itself.**
The desktop can check on a timer and offer a reload.
It can also stay as it is, and update on the next load.

**How the website and the server are paired.**
The list can carry the contract revision that the website was built for.
The desktop can then refuse a copy that does not match the server.

**What happens to pull request 198.**
It can be closed and its code reused in the startup rework.
It can stay open while findings 4 to 9 are fixed.

## How it behaves in each deployment mode

See [the deployment modes](../modes.md).

- **Single node local mode.** Personal shows the website packaged with the app. The copy is not used.
- **Multi node local mode.** A plain HTTP server on the network is the one case where the copy is used today.
- **Single node remote mode and multi node remote mode.** These servers use HTTPS, and the copy is not used. This is finding 1.
- **The website in a browser.** A browser loads the website from its address as before.
- **The sample website.** It has no desktop and no copy.

## How a builder checks the result

- A desktop connected to a server over HTTPS shows the page from the copy, and the server receives no request for a website file.
- A changed file in the copy's folder never reaches a page.
- With the website's address unreachable, the page loads from the last good copy.
- With one stale file at the website's address, the page still loads from the last good copy.
- A page that is open keeps loading its own files after another window loads a newer copy.
- A website address that redirects within its own host still downloads.
- A workflow runs the desktop's copy and forwarder tests.
- A voice call still works after Connect to a plain HTTP server.
