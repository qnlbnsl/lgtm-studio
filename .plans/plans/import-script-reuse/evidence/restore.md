# The clean restore and interrupted import checks

These checks ran on 2026-12-30.
The runner opened disposable Git worktrees at the development commit `213aec5ad0a32f5bd11bd72822caa71246cf774b`.
Each temporary repository borrowed the existing Git objects for reading.
All simulated edits and import commits stayed in the disposable repositories.
No connected project took part.

## What the three inventories mean

The original `.lgtm/studio.json` recorded 514 objects and no load edges.
It declared 86 screens.
Seven recorded source or guide objects already differed at the development commit.
The original inventory therefore exposed three screens and left the interface outstanding.

The extended document binds 617 additional site files.
The extension includes the readiness script, the website chunk and the catalog.
The runner found 3,299 load edges from 1,063 parent files, starting with 489 recorded site pages.
The document contains 1,131 objects and occupies 601,531 bytes.
The extension preserves every prior object identifier, including the separately updated repository guide.
It leaves the same seven differences outstanding.

The fresh writer in the disposable checkout recorded the original paths against the current tree.
It accepted all 86 screens.
Before the catalog split, this produced 1,133 objects and 1,065 parents.
This controlled recording checks the writer and reader together.
It grants no browser verdict.

## How the inventory changed

Each row removes a single file from `src/frontend/mockups/site/assets/` in a commit.
The next commit restores its exact bytes.
The table counts screens exposed before removal, during removal and after restoration.

| File | Original | Extended | Fresh writer |
| --- | --- | --- | --- |
| `shared-shell/shared-app-shell.js` | 3 → 3 → 3 | — | 86 → 85 → 86 |
| `shared/chunks/website.js` | 3 → 0 → 3 | — | 86 → 0 → 86 |
| `shared/product/main.js` | 3 → 0 → 3 | — | 86 → 0 → 86 |
| `shared/product/app.js` | 3 → 0 → 3 | — | 86 → 0 → 86 |
| `shared/chunks/website.messages.mjs` | — | 3 → 0 → 3 | 86 → 0 → 86 |

A dash marks a case outside that fixture.
The shell screen was already stale in the original setup.
Removing its entry module still changed the stale marker.
Every missing file changed that marker and blocked a fresh recording with its exact path.
The writer left the branch tip unchanged on refusal.
Restoring each file reproduced the entire prior inventory apart from the commit identifier.
The saved drawing `design/import-interface.fig` retained the Git blob `b3686fa990b3a49d7a0d14f30b21f15369927b2a` throughout.

Before the fix, the original inventory kept its stale marker when the shell, website or main module went missing.
The writer also accepted a missing `main.js` reached through a template literal.
The runner now resolves plain template literals without substitutions.
Computed import paths remain outside this static scan.
A missing script path fails the recording even when the module has no filename extension.
A setup with no record of a dependency scan uses the committed source tree to recover the page dependencies.
A single broken module withholds only the pages that depend on it.
A failed Git blob read reports an unreadable setup.
If the original commit is absent, the runner withholds the unverified pages and keeps the drawing.
The writer records an explicit empty dependency map when every page is self-contained.
A single-branch clone after a squash merge retained the inline test page with no stale marker.
The clone lacked the original source commit.

## What survived interruption

Cancellation before writing left a clean worktree and the same commit.
Cancellation at the file exchange left only the generated setup pending.
The original automatic writer refused a retry in that state.
A reopened checkout now verifies the pending bytes against the regenerated setup and commits the exact match.
The focused tests cover untracked creation, staged and unstaged replacements, a conflicting staged edit, different working bytes and an unrelated file.
An interrupted read returned the unreadable status.
A reopened checkout then read all 86 screens.

The local SQLite import test lost a drawing read reply and a drawing write reply.
It retried both operations and finished with each of 66 routes in the drawing exactly once.
The test used stand-ins for the runner, the browsers and the editor.
The Git tests used the real checkout and file exchange.
These checks cover cancellation and lost replies.
They do not simulate a power loss or a live deployment.
The same checkout code serves local and remote installations.
This run did not exercise a remote database.

## How long the reads and retry took

These are single wall-clock observations from the same run.
Each read measures the runner's `SetupAt` call after Git created the commit.
The measurements exclude the worktree setup and the later drawing checks.
The race-enabled package ran concurrently for part of this check.

| Operation | Elapsed time |
| --- | ---: |
| Read the original setup and rebuild the missing load edges | 1.471 seconds |
| Read the freshly written setup | 174 milliseconds |
| Reach the interrupted exchange | 3.674 seconds |
| Regenerate and commit the exact retry after reopening | 3.768 seconds |
| Reopen the committed result and read all 86 screens | 133 milliseconds |
| Read the extended setup after restoring the catalog | 131 milliseconds |
| Read the fresh recording after restoring the catalog | 166 milliseconds |

The combined overlay passed in 56.120 seconds.
The race-enabled checkout package passed in 9.690 seconds.
The SQLite test passed in 10.771 seconds.

## How to reproduce the checks

Run these commands from the repository root with the development commit and the recorded source commit available locally.
The SQLite test needs permission to open temporary loopback listeners.

```sh
go vet ./src/runner/internal/checkout
go test -race ./src/runner/internal/checkout -count=1
go test -overlay .plans/plans/import-script-reuse/evidence/overlay.json ./src/runner/internal/checkout -run '^Test(CleanScriptRestore|ExtendStudioLoads)$' -count=1 -v
go test ./src/server/internal/app -run '^TestWholeImportWithItsInterface$/^SQLite$' -count=1 -v
```

The overlay leaves the checked-in setup alone by default.
This explicit command extended the setup after the new site files and guide were ready.
A second run found zero additional objects.

```sh
LGTM_WRITE_STUDIO_LOADS=1 go test -overlay .plans/plans/import-script-reuse/evidence/overlay.json ./src/runner/internal/checkout -run '^TestExtendStudioLoads$' -count=1 -v
```
