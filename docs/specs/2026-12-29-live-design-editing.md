# Editing a design with a team in Studio

This proposal was written on 2026-12-29.
The first change upgrades OpenPencil to [0.19.0](https://github.com/open-pencil/open-pencil/releases/tag/v0.19.0).
The runner can now perform a subset of OpenPencil operations with the desktop closed.
The live canvas, shared editing across different working folders and agent scheduling are proposed work.
This first step covers part of [design procedures 3 and 11](2026-12-29-design-procedures.md).
The server still checks access and routes calls. It does not run the editor or transfer the drawing for supported calls.
The proposed desktop connection still needs a decision about direct transport.

## How agents edit and save a shared drawing

An operator can [install the optional helper](../../third_party/open-pencil/README.md#running-the-headless-editor-on-a-runner).
When the runner advertises it, the server sends a tool call, the agent identity and the recorded path.
The runner reads the current drawing and keeps a warm editor for that checkout and file.
Each call has its own selection.
On 2026-12-30, the runner limit changed to four open drawings per machine in every deployment mode.
A fifth drawing waits up to three seconds for a slot.
The runner saves an unoccupied drawing immediately when another drawing needs its slot.
An idle editor closes after two minutes.
These limits apply to processes and calls. The scheduler still decides how many designers to launch.

A write requires the version the agent inspected.
The runner accepts a version an agent received during the current generation of the drawing.
The runner prepares a proposed change locally.
It shows the agent’s display name on the affected layers when the edit takes effect.
The server rechecks permission, checkout and revision before it asks the runner to commit.
The runner checks the file again at save time.
A repeated commit with the same call identifier receives its original receipt.
The runner reserves one of two slots before preparing a write.
If both are taken, the next writer waits up to three seconds for a slot without holding a worker or a copy of the file.
If both slots remain occupied, Studio asks the agent to retry later.
The server releases an unused proposal if the permission check fails or the request is cancelled.
A lost commit response cannot trigger a second save through the other editor.
Unclaimed proposals expire after two minutes.
A restart drops these proposals.
The runner records each accepted edit in its private log before acknowledging it.
It exports the drawing after edits settle or after ten seconds of continuous edits.

An `openpencil` edit appears in the shared drawing immediately.
The reply carries a drawing version and reports `saved: false` while the checkout is behind.
After editing, the agent calls `openpencil` with only `{"operation":"save"}` before committing and before calling `record_design` or `record_mocks`.
The call requires permission to edit.
It waits for the file to include every edit accepted before the call.
Calls waiting for the same edits share one export.
The reply reports `saved: true` and gives the file digest in `sha256`.
If another program replaces the file, the runner logs `design_unsaved_edits_kept` with the filename and the retained journal name.
It keeps the five newest journals of unsaved changes for each drawing.

The [runner test](../../src/runner/internal/serve/design_test.go) puts two edits against the same version through an in-memory service stream.
It uses two actor identifiers and the actual OpenPencil helper.
Both edits succeed before the agents request a save.
A cold editor reopens both pages.

Supported calls exchange results and digests instead of transferring the drawing to the server.
The runner checks the file size and modification time before reading the file during periodic inspections.
Before an edit that can reflow text, the helper initializes its offline font and layout support.
The runner returns bounded, screened messages for tool refusals.
A refusal before any mutation keeps the editor warm.
The desktop still uses its existing file editor.
The [server's fallback](../../src/server/internal/mockups/design_session.go) covers tools the helper explicitly declines.
Calling an unavailable runner or getting an uncertain result never triggers a second edit through the fallback.
The current authorization rules still restrict designers to the same recorded checkout.
The next step is to bind distinct authorized task checkouts to a shared drawing and measure two real agents, then add durable updates for the desktop.

## What a designer experiences

Open Checkout in Studio and drag the payment button. The canvas follows the pointer locally.
Two designers can work on the form and the receipt while you edit.
Their changes appear in the same canvas. Selecting a designer follows their work until you take control again.
A participant can delete a frame. Everyone sees the deletion.
Undo should reverse the participant's own edit and preserve unrelated work.

The design lead assigns work on the board. Studio records who changed a layer so the lead can investigate a broken flow.
If the shipping screen disappears, allow time for Undo and check whether the screen moved or was replaced.
If a saved link is still broken, the lead can ask in the sidebar, “You removed Shipping. Payment still links to it. Should I restore Shipping or change the link?”
Show the affected region and offer to restore the screen, inspect the change or keep the deletion.
Check the current state again before restoring anything.
If the author is unknown, say so. Routine edits need no questions.

## What the upgrade establishes

The [offline exercise](../../deploy/editor/tests/shared-document.mjs) opens three writable instances of the editor engine in one process.
It uses OpenPencil's in-memory transport.
It checks edits to separate properties of one layer, selective undo, deletion during an edit, undo of the deletion and a participant leaving and rejoining.
When two editors choose different widths at the same time, all three editors end up with the same width.
The test accepts either width. The design lead still has to judge whether the result fits the screen.
It does not connect a Studio agent, launch a desktop, persist a room or measure network latency.

OpenPencil [exports a room and transport interface](https://github.com/open-pencil/open-pencil/blob/67542b8ea4c1311acab0dc5c2ff3a8d8a0c34294/packages/collab/src/index.ts#L18-L61).
The [embed interface](https://github.com/open-pencil/open-pencil/blob/67542b8ea4c1311acab0dc5c2ff3a8d8a0c34294/packages/embed/README.md#L25-L37) opens, exports and saves files.
It does not expose a writable room.
The [upstream editing bridge](https://github.com/open-pencil/open-pencil/blob/67542b8ea4c1311acab0dc5c2ff3a8d8a0c34294/src/app/automation/execution/lock.ts#L20-L44) orders edits per document and cancels abandoned calls.
[OpenPencil Cloud's design tools](https://github.com/open-pencil/open-pencil/blob/67542b8ea4c1311acab0dc5c2ff3a8d8a0c34294/packages/cloud/src/server/mcp/design.ts#L90-L99) ask a person to keep the document open.

At Studio revision `e3cdc5723`, [the adapter](../../deploy/openpencil-tools/adapter.mjs#L124-L148) still starts a command with a temporary file.
[The server](../../src/server/internal/mockups/service.go#L92-L98) allows two editor calls at a time and only one non-import call.
[The drawing lock](../../src/server/internal/mockups/design_work.go#L34-L62) and [version checks](../../src/server/internal/mockups/openpencil.go#L117-L155) protect writes.
Those limits count calls. Several agents could still start and wait for one file.

## How many agents to start

Start the trial with **two editing agents per active document** and one agent mutation at a time per document.
A lead that edits counts toward the two. A human uses no agent slot.
Keep every existing machine, workflow and owner limit. A lower limit wins.
The scheduler reserves a place before launching a designer. Extra tasks stay on the board.
Do not launch an idle designer for every screen, or spawn another designer to retry an edit.
When work finishes, fails, is cancelled or loses its assignment, release the place.
Recover occupied places from live assignments after a restart.
Use a fair queue, separate wait and execution deadlines, and recheck cancellation and permission immediately before mutation.

Agents can inspect the design and prepare work concurrently. Give each its own identity, selection and undo history.
An agent edits named layers with short operations. Keep model calls outside the write queue.
If two changes to the same property converge to one value, an agent must check whether its intended result still holds.
If its target disappeared, stop that operation and report the affected layer to the lead.
Never replay a stale file or recreate a deliberately deleted screen automatically.

## Implementation order and acceptance tests

### 1. Complete the trial with two real agents on one runner

Build an on-demand helper from the pinned editor core and collaboration package.
Launch it from the Go runner with the same document tools and rendering dependencies as the tested build.
Use one session per runner, authorized checkout and design file. Give that session sole responsibility for writing the file.
Start two real Studio agents with permission to edit only that document.
Their tools must join the live session even when their own tasks use other working folders.
Keep the existing restrictions on tool names, scripts and file access.

Close every desktop, let both agents change the document, then reopen it. Verify that both changes survived.
Cancel a queued edit and confirm that it never runs. Drop an acknowledgment and confirm that retrying applies the operation once.
If the helper requires an open graphical editor, resolve that dependency before replacing the current tool path.

### 2. Add durable recovery before accepting live edits

Persist acknowledged collaboration updates and image data on the runner.
Save a consistent checkpoint with its room identity, update position and checkout file version.
Produce a guarded `.fig` snapshot for Git, imports and delivery. Keep `.pen` read-only.
Use the existing checkout write checks and retain unsaved work if an external process replaces the file.
A restore or branch change starts a new session generation. Old participants must rejoin before writing.
Keep the live editing revision separate from the approved revision used by builders.

Stop the helper during a save. Restore it with no desktop open.
Compare layers, component overrides, images, fonts and prototype links after reopening the file.
Repeat with an external Git change. Preserve both versions and require an explicit choice before replacing the external change.

### 3. Connect the bundled editor through Studio

Studio already [relays tool calls and website requests](../../src/contracts/proto/lgtm/link/v1/link.proto#L276-L300).
Reuse that authenticated connection to the runner.
Define a separate stream for document updates in [the shared contract](../../src/contracts/proto/).
An image transfer must not hold up heartbeats or tool replies.
Include join, initial state, incremental updates, presence, acknowledgments, catch-up and leave.
Bind the participant to its authenticated session, document, permissions and generation.
The server authorizes access and relays messages. The runner validates the scope of every operation.
Carry only approved messages and bound decoded updates, queued bytes and image transfers.
Separate disposable cursor updates from durable changes.
If a participant misses updates, request the missing changes.
On revocation, stop delivery and reject outstanding writes.

Load the [packaged editor](../../src/client/electron/hosting.mjs#L282-L303) on demand in a separate frame in both desktop profiles.
Keep a single edit path for local and remote documents. Use the existing Studio connection without a public share link.
Keep local edits immediate. Show pending changes until the runner acknowledges them.
Test two desktops, delayed packets, interruption during a drag, reconnect and revocation.
Verify no full-file refresh, lost selection, reset viewport or duplicate edit.

### 4. Add the design lead and measure the limit

Show participants, their current screens and an optional Follow action.
Give the lead a short history of meaningful changes with actor, operation, layer, affected links and recovery reference.
Test deletion followed by immediate Undo, a permanent deletion that breaks a link, and two designers changing the same property.
Only the unresolved break should prompt the owner in the deletion tests.

Compare one, two and four editing agents with the same assignments.
Use both a single-area file and the large import from [the design-file study](2026-12-29-tidy-design-files.md).
Measure completion time, memory, bytes transferred, queue wait, retries, time to first editable frame and the delay until another participant sees an edit.
Report the median and the slowest five percent separately. Raise the two-agent limit only if throughput improves without lost edits or degraded interaction.
Keep one file per area as a separate experiment. The version upgrade alone makes no promise about load time.

### 5. Remove the container dependency

Package the tested helper for every supported runner platform. Verify a clean desktop installation without Docker.
Move imports, font checks, rendering and agent edits to the helper before removing the editor container and its startup checks.
Serve the same static editor assets for browser users through their web host.
Remove replaced routes and release steps together. Verify the packaged desktop and the self-hosted website.

## Where the session lives in each deployment mode

| Deployment mode | File, live session and traffic |
|---|---|
| Single node local | The desktop, server and runner share the computer. The editor uses the local Studio connection. |
| Multi node local | The runner with the authorized checkout hosts the session. The local server relays updates to other computers. |
| Single node remote | The runner keeps the file. The remote server relays changes even if the desktop and runner share a computer. |
| Multi node remote | One runner owns each document. The remote server routes authorized participants to it. A disconnected owner pauses durable writes until recovery. |

Direct connections are unnecessary for this rollout.
