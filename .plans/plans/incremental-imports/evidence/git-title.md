# The Git title regression test

Run the following command from the repository root.

```sh
node .plans/plans/incremental-imports/evidence/git-title.mjs
```

Use Node.js 26.13 or a later 26 release with the repository dependencies installed.
The test needs a working Playwright Chromium sandbox and the Go toolchain from `go.mod`.
Docker must have the local editor image `lgtm-editor:lgtm-stack`.
Set `LGTM_UI_EDITOR_IMAGE` to select another matching local image.
The editor container runs without network access.

The test captures all eleven shared Git states twice.
It changes the merge title in the shared script in memory.
A third capture of the dialog checks a title that wraps.
The test checks both the visible heading and the accessible name.
It compares a single-layer edit with a fresh editor drawing.
The Go overlay checks the server's classification using the editor's original layer identifiers.
The test creates a new temporary directory for its captures and removes it after the check.

The standalone drawings have no imported component masters or saved review history.
A pass means the rendered images, placement results and comparison regions agree.
Both versions can report the same differences from the browser.
The test does not exercise a database release or grant approval to reuse a previous check.
