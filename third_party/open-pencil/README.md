# OpenPencil in LGTM Studio

LGTM Studio builds the OpenPencil browser editor from [the upstream source](https://github.com/open-pencil/open-pencil) at commit `67542b8ea4c1311acab0dc5c2ff3a8d8a0c34294`, version 0.19.0. OpenPencil is developed by Danila Poyarkov and the OpenPencil contributors. The unchanged [Massachusetts Institute of Technology (MIT) licence](LICENSE) comes from that commit. Its Secure Hash Algorithm 256-bit digest is `38ac54d3b48ccb6b3c0044b37bec1d75c21c3dc38b34a5a8c52a3cea34ba514b`.

[The deployed editor recipe](../../deploy/editor.Dockerfile) applies [the integration patches](../../deploy/editor/install.mjs) to the pinned source, then builds the public packages and the browser editor, so the patches to the packages are built in. The recipe also disables OpenPencil Cloud and feedback.

## What the 0.19 build checks

The build checks the upstream lockfiles and licence before compiling the editor.
It fetches CanvasKit and Taffy using the checksums in the release manifests and keeps the manifests with the build records.
The [shared document test](../../deploy/editor/tests/shared-document.mjs) opens three writable editors on an in-memory connection.
It checks simultaneous edits to both separate and identical properties, undo, deletion and a new participant joining after another leaves.
The test exercises OpenPencil itself.
[The Studio integration plan](../../docs/specs/2026-12-29-live-design-editing.md) describes how the runner and the desktop share the drawing.

## How the upgrade handles files

The [installer](../../deploy/editor/install.mjs) gives a restored layer its own child list before adding its first child.
This keeps the children separate from empty text styles that shared a list in a checkpoint.
The exporter writes assigned slot content once even when a nested instance refers to it twice.
The [import checks](../../deploy/openpencil-tools/ui-spec.mjs) track overrides by the component layer path.
The checks disregard new default values when comparing a reopened drawing with the saved record of an import.

## The browser patches

- `src/app/document/io/web-link.ts` accepts a desktop drawing on the editor's own local origin when the frame keys match.
- `src/app/document/io/save/actions.ts` sends Save As to the editor's download path. The embedded editor cannot open a file picker.
- `src/views/WorkspaceView.vue` suppresses the first-run artificial intelligence welcome dialog. The installer removes `.github/FUNDING.yml` to suppress the delayed donation prompt.
- `src/views/WorkspaceView.vue` skips desktop bridge startup in the embedded browser. `src/app/automation/mcp/health.ts` also skips its health request. The bridge uses the Model Context Protocol.
- `src/app/editor/fonts/index.ts` defaults online providers to off. `src/app/editor/fonts/browser-fetch.ts` blocks fetches to external font hosts. The editor serves the bundled fonts and stand-ins from the image.
- `src/app/shell/menu/files.ts` records the version of the file it fetched. `src/app/tabs/open/file.ts` attaches [the checkout binding](../../deploy/editor/lgtm-design-file.ts) when the tab takes the file, so a Save during loading uses that version. `src/app/document/io/source/actions.ts` clears the binding when the tab changes documents.
- Prototype links are LGTM Studio's own code, written against OpenPencil's interfaces and applied before the packages are built, since the tools and the command line run from the built packages. The installer copies [the link model](../../deploy/editor/prototype.ts) to `packages/scene-graph/src/prototype.ts` and exports it from the package, so the tools, the saving step and the copying of layers share one model. A link is an entry in a layer's raw `prototypeInteractions` field, in the form Figma writes, so unknown fields of an entry are kept and a link made in Figma shows here. The flow start is the raw `prototypeStartingPoint` of a top-level frame, which `packages/fig/src/node-change/convert.ts` now reads from a file into the raw fields too.
- [The four prototype tools](../../deploy/editor/prototype-tools.ts) are copied to `packages/core/src/tools/prototype.ts` and listed in `packages/core/src/tools/registry/extended.ts`. They are `set_prototype_link`, `remove_prototype_link`, `list_prototype_links` and `set_flow_start`. The editor's tool adapter in LGTM Studio offers them like any other tool.
- `packages/fig/src/node-change/export/node.ts` calls [the saving step](../../deploy/editor/prototype-export.ts), copied to `packages/fig/src/node-change/export/prototype.ts`. It replaces each link's destination, including those inside conditional actions, with the identifier the destination layer is saved under, since a layer made in the editor gets its identifier only when saved.
- `packages/scene-graph/src/transfer/copied.ts` gives a copied layer new link identifiers and sends a link to a layer copied with it to the copy. `packages/fig/src/instance-overrides/materialize-instance.ts` keeps the links of a layer read from an instance's records. A layer inside an instance cannot hold a link, since the file format keeps none for it.
- `packages/core/src/canvas/renderer/overlay-pass.ts` draws [a connector](../../deploy/editor/prototype-overlay.ts), copied to `packages/core/src/canvas/overlays/prototype-links.ts`, from each selected layer to the frame its link opens.

## Licences and build records

The deployed image keeps the upstream licence, the generated dependency notices, the bundled font licences and the distribution checksums in `/usr/share/lgtm-editor-provenance`. [BUILD.md](BUILD.md) records the earlier plain pinned build and its source archive, source manifest, output and image identity. [Its frozen recipe](Dockerfile.editor) is retained with that record.

## Running the headless editor on a runner

The published runners for Linux x64, Linux arm64 and macOS arm64 carry the [editing worker](../../deploy/openpencil-tools/session.mjs), the [drawing worker](../../deploy/openpencil-tools/ui-worker.mjs) and the [check worker](../../deploy/openpencil-tools/ui-check.mjs).
The server downloads and desktop releases use the same pinned engine.
The managed updater verifies and replaces the entire runner.
On first use of a build, the runner unpacks its archive under `openpencil/<digest>` in its private state folder.
It renames the finished directory into place and removes old versions while holding the state lock.
It checks the scripts, the rendering libraries and the fonts before using either a fresh or a cached bundle.

In all [four deployment modes](../../docs/modes.md), the runner that owns the checkout draws the interface.
The runner starts the drawing worker on demand without Docker.
The desktop carries its own Node.js runtime on Linux and macOS.
On Windows, the desktop runs the Linux runner and its runtime in the isolated guest.
A separately installed runner searches the trusted Node.js installations it uses for agent tools.
It checks for the Zstandard compression functions that the drawing reader and writer use.
Node.js 24 and 26 passed the worker tests on 2027-01-01.
An older installation can still support ordinary editing with Node.js 22.14 or later.
The runner logs a warning if the installation only supports editing.
A plain `go build` leaves out the engine.
For development, use the exported bundle described below.

### What an agent can do on the runner

The [tool module](../../deploy/openpencil-tools/tools.mjs) runs the editor's document tools on a recorded working `.fig` file.
It supports text with the bundled fonts, inline artwork and pictures of a page or layer.
The server editor still handles `.pen` files and drawings kept on a branch.
The runner supplies the drawing as bytes and restricts file reads to the worker bundle.
Network access is disabled.
The [worker build](../../deploy/openpencil-tools/build-session.mjs) replaces the upstream markup compiler with a reader for drawing elements, literal values and built-in drawing helpers.
It rejects program statements.

The caller of `runTool(graph, { tool, arguments, canSave })` owns the graph and serializes operations.
The function returns a result or an error and a `changed` flag.
The flag covers possible partial writes on failure, so the caller must discard or roll back a failed edit.
The caller saves successful edits.
The build compares tool permissions, a text edit and pictures of the same drawing against the server editor.

In both deployment modes, the [shared drawing](../../deploy/openpencil-tools/room.mjs) runs the same tools on the graph that the editor sees.
The runner records each accepted edit in its private journal before acknowledging it.
A separate process exports the drawing while the room continues to accept edits.
The runner checks the checkout version before replacing the file.
It keeps up to four drawings open and closes an unoccupied drawing after two idle minutes once its edits are saved.

The runner opens the first page and shares more pages when a person or a tool visits them.
A checkpoint keeps the original archive and the loaded pages so the exporter can preserve unvisited pages.
A whole-document read can populate a private copy without sending all its layers to each member.
A restart resumes an interrupted save from the journal.

In both deployment modes, the editor opens the checkout read-only while the runner prepares the room.
The room supplies the latest edits when it joins.
A page switch starts the local reader and asks the runner for the same page.
Only the runner publishes the page to the room.
The initial synchronization still carries the shared state because the file has no Yjs clocks.
A reconnect exchanges the missing updates.
The runner keeps opening a drawing when one waiting editor leaves.

The runner retries a failed opening or restore on the next join.
In both deployment modes, the editor allows ordinary file editing if the connected runner reports no room support for 20 consecutive seconds.
Going offline restarts the wait.
An editor that already joined the room keeps reconnecting.
File saves still require the current save token.
The next opening tries the room again.

A confirmed size limit also allows ordinary file editing.
A page with more than 131,072 layers in its dependency closure exceeds the room budget.
The worker checks that count before building the layers.
It also checks the encoded size of the shared state and the checkpoint.
The runner remembers a refusal by file digest when the checkout contains every accepted edit.
It then writes each agent edit through the ordinary guarded file operation.
An editor with pending changes keeps a separate copy available for download.

Each agent appears once beside the layer it edited.
It leaves when its session ends or one minute after its last edit.
In both deployment modes, the drawing shows a generated chat name as Chat or Architecture without its identifier.
When several active chats have the same kind, the drawing numbers them in order of their first edit.
The stored agent names stay unchanged.

An agent supplies the version it read in the current drawing.
An accepted edit reaches the shared drawing immediately and reports `saved: false` while the checkout is behind.
After editing, call `openpencil` with `{"operation":"save"}` before committing and before calling `record_design` or `record_mocks`.
The operation requires edit permission and returns the file digest once the checkout includes the accepted edits.

A version remains valid across intervening edits in the same drawing generation.
An edit targeting a deleted layer is refused.
An external file replacement begins a new generation.
A save from an agent that last worked on the previous generation reports that the drawing was replaced.

In both deployment modes, the interface import works from the checkout without opening a room.
If a room has accepted edits that are missing from the file, the runner refuses the upload and exports those edits.
The import reads the new file and rebuilds the capture.
The room pauses new edits during export and for up to 15 seconds afterward.
A successful replacement ends the pause immediately.

### What a standalone worker costs on large drawings

On 2026-12-30, a Linux x64 check used Node.js 26.13.0 and the packaged worker.
The first answer included process startup, opening the drawing and listing its pages.
Each edit included exporting the whole drawing to the caller.
The times exclude the server link and checkout write.

| Drawing | First answer | Create a text layer | Two changes to its text | Peak resident memory |
| --- | ---: | ---: | ---: | ---: |
| Generated drawing with 400 screens and 40 layers per screen | 4.1 seconds | 5.4 seconds | 5.1 and 4.5 seconds | 509 mebibytes |
| [Imported interface](../../docs/specs/2026-12-29-tidy-design-files.md) with 435 states of 86 screens | 46.4 seconds | 10.3 seconds | 6.4 and 5.8 seconds | 2.42 gibibytes |

These are single runs, and other builds ran during the import check.
These figures describe individual tool calls that export the file on every edit.

### Building and testing a development runner

From the repository root, `bash deploy/build-runner.sh -o /tmp/lgtm-runner` builds a runner with the archive.
The script uses Docker Buildx, jq and Go.
To test a separate worker, export the bundle from the pinned editor build.

```sh
source_ref=$(sed -n 's/^        openpencil: //p' deploy/compose.yaml)
docker buildx build --platform linux/amd64 -f deploy/editor.Dockerfile --target design-worker \
  --build-context "openpencil=$source_ref" \
  --build-context integration=deploy/editor \
  --build-context openpencil_adapter=deploy/openpencil-tools \
  --output type=local,dest=out/design-worker third_party/open-pencil
```

Keep the whole output folder together outside the project being edited.
For development, `LGTM_OPENPENCIL_WORKER` overrides the embedded worker with an absolute path to the exported `openpencil-worker.mjs` or a standalone executable.
A standalone executable supports ordinary editing only.
The tests use separate variables to select the exported worker and its drawing bundle.

```sh
export IMPORT_WORKER="$PWD/out/design-worker"
export LGTM_TEST_OPENPENCIL_WORKER="$IMPORT_WORKER/openpencil-worker.mjs"
go test -count=1 -run TestRunnerImportDrawing ./src/runner/internal/designsession
go test -count=1 -run TestDesignSessionOpenPencil ./src/runner/internal/serve
bash deploy/test/with-postgres.sh -- go test -count=1 -run TestOpenPencilRunnerAgents ./src/server/integration/link
```

The [Linux integration test](../../src/server/integration/link/live_editor_linux_test.go) exercises the embedded worker with the desktop forwarder, Chromium and two scripted agents.
Use the `worker-archive` build target and the Go overlay from [the runner build](../../deploy/build-runner.sh).
Set `LGTM_TEST_WEBSITE_ROOT` to the website build made with `VITE_LGTM_SERVER=/`.
Set `LGTM_TEST_EDITOR_ROOT` to the packaged editor directory.
Set `LGTM_TEST_EDITOR_FIG` to the 400-screen drawing generated by running `packages/mcp/room.test.mjs` with `ROOM_MEASURE=1` and `ROOM_FIXTURE` set to the output filename.
For the real import test, copy [the archive checker](../../deploy/editor/tests/import-pages.mjs) into the installed OpenPencil workspace and set `LGTM_TEST_IMPORT_CHECK` to its absolute path.
The real import test keeps the editor offline for 90 seconds with a pending edit.
For the size test, set `LGTM_TEST_ONE_PAGE` to a local drawing with an oversized first page.
The test records a small placeholder before putting the large drawing in the temporary checkout.
Set `LGTM_PRESENCE_DIR` to an output directory to save dark pictures of both layouts for the other tests.

```sh
bash deploy/test/with-postgres.sh -- go test -count=1 -v -tags openpencil -overlay "$overlay" \
  -run '^Test(Imported|Oversized)?LiveEditorOverOneAddress$' ./src/server/integration/link
```

## Opening a smaller copy of an import

The organizer runs locally with Node.js and the files in its build folder.
It uses the same pinned OpenPencil source as the editor.
Build it once from the Studio repository root.

```sh
source_ref=$(sed -n 's/^        openpencil: //p' deploy/compose.yaml)
docker buildx build -f deploy/editor.Dockerfile --target design-organizer \
  --build-context "openpencil=$source_ref" \
  --build-context integration=deploy/editor \
  --build-context openpencil_adapter=deploy/openpencil-tools \
  --output type=local,dest=out/design-organizer third_party/open-pencil
```

Keep the build folder together. The export needs no running container or web server.
Use a new output directory for each export.
This command reads the grouped Studio drawing and produces a searchable index and smaller files.

```sh
node --max-old-space-size=8192 out/design-organizer/openpencil-organize.mjs \
  design/import-interface.fig --grouped out/areas
```

Open `out/areas/index.html` locally to find a screen and its states.
Open the corresponding drawing in OpenPencil.
Each area includes the components it uses.
Links between files appear in the index and in `areas.json`.
The exports are independent copies. Save edits to the registered source in Studio to share them.

For the original Studio import with two pages and fingerprinted layer names, replace `--grouped` with the matching `.lgtm/studio.json` path.
The organizer matches each sample page and state exactly once.
It stops on missing or ambiguous samples.
The organizer remembers the original position and name of each imported layer.
After reopening it recomputes all the original edit checks from the actual artwork.
It stops before writing any files if an earlier check cannot be reproduced.
On the first import, this adds two passes over all the layers. Allow several minutes for the full export.
It also writes a complete grouped `all.fig` and an `inventory.json` report after checking the links on reopen.
It leaves the input file, registration and recorded checks untouched.
