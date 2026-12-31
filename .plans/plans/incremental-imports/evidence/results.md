# What the incremental import tests measured

These trials ran on 2026-12-30 in an isolated checkout.
They measure which work remains after an edit.
They do not predict the duration of the next complete import.

## A change to one component in a shared file

The original file-level comparison kept 3 of the 86 screens in the saved setup.
The test restores the exact source tree, writes a fresh setup and changes one expression in the Composer function.
The setup writer recorded 1,079 Git objects.
It recorded which files 1,018 of them load.
The new comparison kept 43 of the 86 screens.
The other 43 were exactly the screens associated with Composer.
One run took 1.73 seconds to write the setup and 1.25 seconds to read it after the edit.

Run this command at the repository root in a checkout with the original Git history.

```sh
go test -count=1 -v -overlay .plans/plans/incremental-imports/evidence/overlay.json ./src/runner/internal/checkout -run '^TestSavedStudioComposer$'
```

The saved setup still reports outstanding interface work.
An active refresh also requires evidence about imported sources at both commits.
The runner limits the active comparison to six seconds.
An unresolved package alias, a shared layout, mutable state, incomplete history or several changed modules can require a wider refresh.
The 43 retained entries therefore measure the saved inventory alone.

## A title in one of eleven Git states

The trial substitutes a translation in memory.
It captures each state before and after the substitution in Chromium.
The drawing comparison can reuse ten unchanged captures.
The new title needs 265 pixels of the 810 pixels available, rounded up from the measured width.
Only that title qualified for a patch.
The two-line replacement required the ordinary checks.

The editor preserved the layer identifier.
The patched render matched a complete rebuild byte for byte.
The standalone fixture omits the shared component masters.
Both renders had the same logo placement failure and the same six regions of visual disagreement.
Neither result earns approval on that basis.
The editor tests exercise the separate checks for placements and active and deferred links.

Run the trial with Node.js 26, Chromium for Playwright, Go and the editor image for this checkout.
Set `LGTM_UI_EDITOR_IMAGE` to that image.

```sh
node .plans/plans/incremental-imports/evidence/git-title.mjs
```

A fresh capture still checks the current state.
The drawing can avoid recreating unchanged layers.
Only a clean previous comparison can narrow the next pixel comparison to the changed strips.
The independent browser review needs fresh evidence for a state that loaded a changed executable file.
The first trial included translations in that script.
Later on 2026-12-30, the [separate catalog trial](../../import-script-reuse/evidence/results.md) kept ten browser observations after the same edit.
The reproduction script now edits the separate catalog.
Issue 2927 still applies to text embedded in executable code.

## Evidence that must stay current

- The component tests exercise shared helpers, side effects, changed styles, indirect cycles, missing imports and the comparison budget.
- The refresh tests exercise overlapping assignments, a second interruption, unrelated commits, incomplete evidence and incoming links.
- The drawing tests cover clipped or wrapped text, accessible labels, changed targets, manual edits and changes outside the title.
- The browser tests cover individual states, shared scripts, removed dependencies, themes, missing files, reassignment and late failures.
- The upgrade test seeds an earlier drawing and review on SQLite and PostgreSQL. It checks that the upgrade preserves the drawing without inventing a baseline.
- The contract tests compare the generated files with the checked-in sources.

The same evidence rules apply to local and remote installations with one or several machines.
No active project was restarted or reimported for these tests.

The [review log](review.md) lists the defects found during implementation and their regression coverage.
