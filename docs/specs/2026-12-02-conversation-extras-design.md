# Extras of a conversation: part 8 of stage 2

This document is a design.
It is part 8 of stage 2 of the work after the move, in `.plans/epics/go-rewrite/epic.md`, "The work after the move".
It was written on 2026-12-02 against the code at commit `496a3a2c`, after the five parts of stage 1 were built, and it was not reviewed.
Its four extras are compaction, context usage, a change of model and effort, and files and images in a message.

It builds on the design of each part of stage 1 in `docs/specs/2026-12-01-*-design.md`.
"The survival design" is part 1, "the permissions design" is part 2, and "the usage design" is part 4.

## Why this part exists

The owner ordered stage 2 on 2026-12-01, and this part is eighth in that order.
The website's composer was designed with these extras, and the sample mode shows them.
On the Go server, the composer of a lead or a worker hides the model and effort menus, shows no context usage, and answers the paperclip with "not connected".
The agent actions menu of a thread offers only "Stop agent".

Four lines of `docs/website-checklist.md` are placed in this part:

- "Attach files or images, choose an original or smaller image, and open a sent image." (Message composer, Agent thread.)
- "Change the conversation's subscription, model, and effort and see context usage." (Message composer.)
- "Compact an agent's conversation context." (Agent actions, for compaction by hand.)
- "Set the lead's subscription, model, and effort." (Project Settings → Agents.)

## What exists today

These facts were read in the code at `496a3a2c`.

### The website

- `Composer` in `src/frontend/src/ui.tsx` has two branches. The branch of the sample mode has the paperclip, a drop on the box, a paste, the resizing of large photos, the subscription, model and effort menus, and the context meter. The branch of the Go server, with `leadActions`, has only the task and statement picker, the text, and the send and stop buttons.
- The resizing rules of 2026-11-11 are built in that component: a photo whose long edge is over 2,048 pixels, or whose file is over 2 mebibytes, is redrawn as a Joint Photographic Experts Group (JPEG) file at 85 percent quality with a long edge of at most 2,048 pixels. "Send original" keeps the file as it was.
- `Attachments` in `ui.tsx` already draws staged files and sent files, with "Resized from … to …" on a sent picture.
- `agentRecord` in `src/frontend/src/server/agent-records.ts` maps a server agent's context to 0.
- `CONTEXT_WARN_PERCENT` in `src/frontend/src/data.ts` is 80. The composer, the chat aside and the project's agent pages use it.
- `RealAgentThread` in `screens/chat.tsx` and `RealLeadColumn` in `screens/mission.tsx` show the agent actions menu with "Stop agent" only.

### The contract and the server

- `Agent` in `lgtm/v1/agents.proto` carries `model_id` and `effort_id`, which the start report sets. Nothing changes them during a session.
- `SetAgentLevel` and the link command `SetLevel` change a living session's mode. The level waits in `requested_level` until the command settles. This is the model for a change of model and effort.
- `SendMessageRequest` carries text and references. Every web request body is capped by `webReadMaxBytes` in `src/server/internal/api/server.go`, at 256 kibibytes for a message.
- The unary calls of the link are capped at 64 kibibytes by `unaryLinkLimit` in `src/server/internal/link/unary.go`.
- No part of the server stores a file.

### The client and the pinned adapters

- `openSessionWithSetup` in `src/client/internal/runner/acp.go` declares the client's capabilities: form elicitation and the terminal output channel. It declares no compaction capability.
- `setConfig` in `acp.go` calls `session/set_config_option` for the categories `mode`, `model` and `thought_level`. `configure` uses it only at the start of a session.
- `acpSessionStateUpdate` in `acp_session_update.go` treats `usage_update` and `config_option_update` as updates of the session's state. The usage design taps `usage_update` only for Claude Code's rate limits, in `tapRateLimit` in `usage.go`. Its `used` and `size` fields are read by nothing.
- A prompt and a steered message are written as one text block (`promptWithHooks` in `acp.go`, `steer` in `steer.go`).
- The Agent Client Protocol (ACP) adapter of Claude Code reports a compaction as a tool call titled "Compact conversation" of the kind `think`, unless the client declares `session.compaction`. With that capability, it sends `compaction_update` with a `status` of `in_progress`, `completed`, `failed` or `cancelled`. The adapter of Codex sends `compaction_update` with the same capability, and otherwise a line of agent text, "Context compacted to fit the model's context window." This was read in the releases installed in the repository's `node_modules`, Claude Code adapter 0.99.1 and Codex adapter 2.6.0. The pinned releases are 0.113.0 and 2.12.1, and item s2-extras-C1 confirms each fact there.
- Both adapters send `usage_update` with `used`, the tokens of the conversation's context after the last model response, and `size`, the context window of the model.
- Both adapters treat a prompt whose text is `/compact` as the harness's own compaction command, which runs as a turn.
- Both adapters declare `promptCapabilities.image`. Both turn an `image` content block into an image for the model. Both turn a `resource_link` block into a line of text with a link.
- The Codex adapter declares `additionalDirectories` for a new session. Claude Code takes `additionalDirectories` in the session's options inside `_meta.claudeCode.options`.

## What the owner observes when this part is done

- The composer of every lead and worker shows the agent's model and effort as menus, and the share of its context window in use. The share turns to the warning colour at 80 percent.
- The owner picks another model or effort in the composer while the agent is idle or working. The menus show the choice as pending until the machine confirms it, and a working agent finishes its turn with the old choice, as the mock's menus say ("Model, from the next turn"). The thread then holds a note that names the new model and effort. The next turn runs with the new choice.
- The owner picks another sign-in of the agent's harness in the composer's Subscription menu, as the mock offers. The next turn runs with that sign-in, and the thread holds a note that names it.
- A choice that the machine refuses leaves the old one, and the thread holds a note that says so.
- The owner sets the model and effort of a project's lead in Project Settings → Agents. It is the same change as in the composer.
- A stopped or failed agent keeps a new model and effort for its next start, without a note, and its resume uses them.
- The agent actions menu of an idle agent offers "Compact conversation". The thread shows "Compaction requested." and the working row. When the harness has compacted, the thread shows "The conversation was compacted.", and the context share drops.
- When a harness compacts by itself in a long turn, the same note appears in that turn.
- The owner attaches files and images from the paperclip, a drop or a paste, as in the sample mode. Large photos are resized as before, with "Send original". The message is sent, and the thread shows the pictures and the names of the files with their sizes.
- The owner opens a sent picture in a tab of its own.
- The agent sees each picture as an image, and it reads each file from a folder outside its worktree. Its message names each file with its path.
- A reload, another browser, or a restart of the server shows the same pictures and files in the thread.

## Decisions

| Date | Decision |
|---|---|
| 2026-11-11 | The owner asked for files and images with a message, from a paperclip, a drop or a paste. Large photos are resized on the owner's device before they are sent. |
| 2026-11-14 | The owner set the safety requirements of uploaded files in `docs/features.md`, "Safety of uploaded files, required by the owner". Every step from the page to the harness must be safe on its own. |
| 2026-11-28 | Nothing has shipped, so a contract may change in place. |
| 2026-11-29 | Security issues do not block the build. A penetration testing sprint is the very last work. |
| 2026-12-01 | The owner ordered stage 2, with the extras of a conversation as part 8. A designer's additions are not approved by being in a design. |
| 2026-12-02 | What the website mock shows is decided. This design follows the composer of `src/frontend/src/ui.tsx`: model and effort apply from the next turn, the Subscription menu changes the sign-in, a file may have 100 megabytes, and a HEIC photo is converted by the service. |
| 2026-12-02 | The owner settled that a change of model and effort applies from the next turn, as the mock says. This replaces an earlier answer that the change would apply at once, also during a turn. |
| 2026-12-02 | The owner decided that a picture or a file sent to an agent is not screened for registered secrets, as issue 857 asked for pictures. |

## The rules

### A change of model and effort

- **One call changes both.** `SetAgentChoices` names an agent, a model and an effort. The model is required. The effort is absent when the model offers no effort.
- **The choice must be offered on the agent's machine.** The server checks the model and effort against the latest description of the agent's harness on its machine, by the rules of a new lead's choice. A choice that is not offered gets `failed_precondition` with "The selected agent choice is not available on this machine."
- **A living agent gets the command `SetChoices`.** A living agent is one whose start the machine can reach, as for `SetLevel`. The server stores the choice in `requested_model_id` and `requested_effort_id` in the same write. A newer request replaces an older one that has not settled, as for the level.
- **A choice applies from the next turn.** The server sends `SetChoices` to an idle agent at once. For a working agent it keeps the requested values and sends `SetChoices` when the turn ends, before the next prompt of that agent. The runner calls `session/set_config_option` for `model`, then for `thought_level` when an effort is named. Done means the adapter confirmed both values. This follows the mock's menus, "Model, from the next turn" and "Effort, from the next turn".
- **A done command changes the agent.** The server sets `model_id` and `effort_id` to the confirmed values, clears the requested values, and adds the note `THREAD_NOTE_KIND_CHOICES_CHANGED`. Its subject holds the display labels of the model and the effort from the description, joined by " · ".
- **A failed, expired or unsupported command changes nothing.** The server clears the requested values and adds the note `THREAD_NOTE_KIND_CHOICES_NOT_CHANGED`. An interrupted command leaves the run-change rules of the survival design in charge.
- **A final agent stores the choice for its next start.** A stopped or failed agent gets no command and no note. Its `model_id` and `effort_id` change in the write, and the next `StartAgent` carries them, as a resume does today.
- **A change keeps the harness.** A change of harness inside a conversation is not possible, because a session belongs to one harness.
- **The Subscription menu changes the sign-in.** The composer lists the sign-ins of part 6 for the agent's harness, with their machine, and disables one that is not usable there, as the mock's menu does. A choice is stored as the agent's sign-in. A living agent is resumed with it when its current turn ends, or at once when it is idle, by part 6, rule 45, and the thread holds the note of a changed choice with the sign-in's name. A stopped or failed agent keeps it for its next start.
- **Project Settings → Agents uses the same call** for the project's lead.
- **The website offers the choices of the agent's machine.** The model and effort menus list the latest description of the agent's harness on its machine, from `WatchHarnessChoices`. The composer of a stopped or failed agent shows the menus as well.

### Context usage

- **The runner reads `used` and `size` of every `usage_update`** of the agent's own session, inside a turn and outside it. It reads them from the same frame that the usage design taps for Claude Code's rate limits.
- **A reading is valid** when `size` is from 1 through 10,000,000 and `used` is from 0 through 10,000,000. An invalid reading is dropped with a fixed local diagnostic.
- **The runner sends `ContextObserved` when the reading changed.** It sends at most one report every 10 seconds for a start. It always sends the newest unsent reading before the `TurnEnded` of a turn.
- **Context usage never enters the token ledger** of the usage design, which counts turns from the prompt response.
- **The server keeps one reading per agent.** `Agent.context` holds the tokens in use, the context window and the server time of the reading. A newer report replaces it. A replayed report that is older than the stored reading changes nothing, by the order of the event numbers.
- **A new session clears the reading.** A start that opens a new session, and not a resume of the saved one, clears `Agent.context` in the write that applies its `AgentStarted`.
- **The website shows the share as a whole percent.** It is `used` divided by `size`, rounded to the nearest whole number and capped at 100. It shows "—" without a reading. It uses the warning colour from `CONTEXT_WARN_PERCENT`, which is 80.

### Compaction

- **The runner declares the client capability `session.compaction`.** The pinned adapters then report a compaction as `compaction_update` instead of a tool call or a line of text.
- **A compaction becomes a note.** A `compaction_update` with the status `completed` becomes the output note `OUTPUT_NOTE_KIND_COMPACTED`. The status `failed` becomes `OUTPUT_NOTE_KIND_COMPACTION_FAILED`. The status `in_progress` and `cancelled` add nothing. The summary and its pieces are not shown, because they repeat the conversation.
- **Only the first terminal update of one compaction identifier counts.** The adapters can repeat a terminal update.
- **A compaction outside a turn is dropped** with a fixed local diagnostic, as other output outside a turn is.
- **The owner compacts an idle agent by hand.** `CompactAgent` stores the note `THREAD_NOTE_KIND_COMPACTION_REQUESTED`, which begins a turn, and the command `Compact` for that turn, in one write. The agent becomes working.
- **`CompactAgent` refuses an agent that is not idle.** It checks the machine and the agent as `SendMessage` does. A working agent gets `failed_precondition` with "The agent is already answering."
- **The runner writes the harness's own compaction command as the turn's prompt.** The command's text belongs to the harness profile in the client, never to the server. For both pinned harnesses it is `/compact`. The turn then ends with `TurnEnded` as any turn does, and its usage counts enter the ledger.
- **`Compact` follows the rules of `Prompt`.** It expires after 2 minutes. Done means the text was written. A message that the owner sends during the compaction steers by the existing rules.
- **A harness without a compaction command refuses `Compact` as unsupported.** The server then ends the turn with the note `THREAD_NOTE_KIND_COMPACTION_FAILED`, and the agent becomes idle.

### Files and images in a message

#### The path of a file

A file goes from the page to the server, from the server to the machine that runs the agent, and from the machine to the harness.
Each step checks the file by itself.

#### On the page

- **The page uploads a file in parts of at most 1 mebibyte.** It calls `CreateAttachment` with the name, the size and the declared type, then `PutAttachmentPart` for each part in order.
- **The page uploads when the owner sends.** It uploads the form that the owner chose, resized or original. It then calls `SendMessage` with the attachments' identifiers.
- **A message with attachments may have blank text.**
- **The composer keeps its resizing rules of 2026-11-11.** A photo that the browser cannot read is sent as a file. A High Efficiency Image Container (HEIC) photo is converted by the service, as the mock's note "Converted by the service" says (rule on the machine below).
- **A sent picture is read back in parts** with `ReadAttachmentPart`. The page assembles the parts into a blob of the stored type, and shows it through an object address of that blob. A picture loads when its row comes into view.
- **Only a picture of the four raster types is drawn.** The types are Portable Network Graphics (PNG), JPEG, Graphics Interchange Format (GIF) and WebP. Every other file, also a Scalable Vector Graphics (SVG) drawing, shows as a name and a size.
- **"Open" opens the picture's blob in a new tab.** No other file is opened by the page.

#### On the server

- **Only the owner's signed-in page can upload.** `AttachmentService` requires an owner session. No tool of an agent names it.
- **The upload is parsed by the existing Connect and Protocol Buffers decoders.** No parser of multipart forms is added. This is the choice of a parsing library that the requirements of 2026-11-14 ask to write down.
- **Limits hold while the bytes arrive.** One file is at most 100 mebibytes, as the mock's limit of 100 MB says. One message names at most 10 attachments, of at most 200 mebibytes together. One agent holds at most 10 unsent attachments, of at most 200 mebibytes together. `CreateAttachment` refuses a declared size above a limit. `PutAttachmentPart` refuses a part that would pass the declared size. The read limit of `PutAttachmentPart` is 1 mebibyte and 4 kibibytes, so no request can carry more.
- **Parts arrive in order.** A part at the offset of the bytes received so far is stored. A part that repeats stored bytes at their offset is answered with the same reply. Any other offset, or other bytes at a stored offset, gets `failed_precondition` with "The part does not match the upload."
- **The server never trusts the name, a folder or the declared type.** It keeps the last element of the name, with every slash, backslash, control character and zero byte replaced by "_", cut to 255 bytes at a whole character. This name is display text and never a path.
- **The server finds the type from the bytes.** When the last part arrives, it sniffs the first 512 bytes with the standard library's `net/http.DetectContentType`. The four raster types make the kind image. A file whose bytes 4 to 11 read `ftypheic`, `ftypheix`, `ftyphevc` or `ftypmif1` is stored with the type `image/heic` and the kind file. Every other result makes the kind file, and keeps the sniffed type. The server decodes no image.
- **The server stores an upload in PostgreSQL.** Its parts are rows of their own, with the attachment's Secure Hash Algorithm 256-bit (SHA-256) digest beside them. No upload touches a folder of the server's disk, a project folder or a served folder. Nothing runs an upload or unpacks an archive.
- **An attachment belongs to one agent, and one message names it once.** `SendMessage` refuses an attachment of another agent, an unfinished upload, or one that a message already named, with `failed_precondition` and "An attachment is not ready to send."
- **An unsent attachment is deleted after 24 hours** by the server's sweep.
- **A sent attachment lives as long as its thread.**
- **The thread item carries the attachments' records.** The stored text of the message stays the owner's text.
- **`Prompt` and `Steer` carry the attachments' records** to the machine: the identifier, the name, the stored type, the kind, the size and the SHA-256 digest.
- **The machine reads an attachment with `ReadAttachment`**, a call beside the stream. The server answers only for an attachment that a `Prompt` or `Steer` of the same agent and start names. A reply holds at most 1 mebibyte. The call has a read limit and a reply limit of its own, apart from the 64 kibibytes of the other unary calls.
- **No attachment is screened for registered secrets.** The owner chose its files, and the owner decided on 2026-12-02 against a screening of pictures (issue 857).
- **A served part carries no type for a browser to guess.** The page receives bytes inside a Protocol Buffers message, so no header of the server can make the browser run them.

#### On the machine

- **The client fetches each attachment before it hands the command to the keeper.** It writes it into a folder of the message, `<client state folder>/attachments/<agent>/<item>/`, as `<n><extension>`. The number is the attachment's place in the message, from 1. The extension comes from the stored type: `.png`, `.jpg`, `.gif`, `.webp`, `.pdf`, `.txt`, or `.bin` for every other type.
- **The folders are readable only by the user,** with the mode 0700, and the files have the mode 0600.
- **The client checks every file again.** The size and the SHA-256 digest must match the command, and the sniffed type, by the same rule as the server's, must match the stored type. A mismatch fails the command, and the server adds the existing note that the message did not reach the agent.
- **A restart of the client fetches again** a file that is missing or that does not match.
- **The client converts a HEIC photo.** It runs the operating system's converter under the guard, `sips` on macOS and `heif-convert` of libheif on Linux, with a limit of 30 seconds, and writes a JPEG beside the original. The JPEG must pass the same sniff, and it is given to the model as a picture by the rule of 5 mebibytes. Without a converter, or when the conversion fails, the photo goes as a file, and the fixed block says so.
- **A message with attachments has more time.** A `Prompt` or `Steer` that names attachments expires 10 minutes after it was stored, instead of 2, so that a fetch of 200 mebibytes fits a slow link.
- **The keeper checks the size and the digest of each file** before it writes the prompt.
- **The prompt holds the owner's text, then one fixed text block that lists the files,** then one `image` block for each picture of at most 5 mebibytes. The fixed block names each file's number, display name, size, type and path. A larger picture goes only as a file.
- **The agent can read the folder.** The runner adds `<client state folder>/attachments/<agent>/` to the session's additional directories when it opens, resumes or loads a session. Item s2-extras-C1 confirms the option on both pinned releases.
- **A file never lands in the worktree** unless the agent copies it there.
- **A steered message carries the same blocks.** When the adapter refuses them in a running turn, the existing rule writes the message as a prompt when the turn ends.
- **The client removes an agent's attachment folder 30 days after its newest file was written,** in a sweep when the client starts.

## Contract changes

Nothing has shipped, so link revision 4, the keeper protocol and the public interface are amended in place, by the decision of 2026-11-28.
The field numbers below are the next free numbers at `496a3a2c`.
The keeper protocol stays at version 1, because its changes are added fields and arms, by the rule at the top of `keeper.proto`.

### Link revision 4

| File and message | Change |
|---|---|
| `lgtm/link/v1/agents.proto`, new `MessageAttachment` | `string attachment_id = 1`, a version 7 universally unique identifier (UUID); `string name = 2`, masked display text of at most 255 bytes; `string media_type = 3`, at most 128 bytes; `AttachmentKind kind = 4`; `uint64 size = 5`; `bytes sha256 = 6`, 32 bytes. |
| `lgtm/link/v1/agents.proto`, new enum `AttachmentKind` | `ATTACHMENT_KIND_UNSPECIFIED = 0`, `ATTACHMENT_KIND_IMAGE = 1`, `ATTACHMENT_KIND_FILE = 2`. |
| `Prompt` | `repeated MessageAttachment attachments = 5`, at most 10. With attachments, `text` may be blank. |
| `Steer` | `repeated MessageAttachment attachments = 6`, at most 10. With attachments, `text` may be blank. |
| `lgtm/link/v1/agents.proto`, new `SetChoices` | `string agent_id = 1`; `string start_id = 2`; `string model_id = 3`; `optional string effort_id = 4`. Expires after 2 minutes. Done means the adapter confirmed both values. |
| `lgtm/link/v1/agents.proto`, new `Compact` | `string agent_id = 1`; `string start_id = 2`; `uint64 turn = 3`, the item number of the note that began the turn. Expires after 2 minutes. Done as for `Prompt`. Unsupported when the harness has no compaction command. |
| `lgtm/link/v1/agents.proto`, new `ContextObserved` | `string agent_id = 1`; `string start_id = 2`; `string run_id = 3`; `uint64 used_tokens = 4`; `uint64 window_tokens = 5`. Must match the agent, start and producing run. |
| `OutputNoteKind` | `OUTPUT_NOTE_KIND_COMPACTED = 3`; `OUTPUT_NOTE_KIND_COMPACTION_FAILED = 4`. |
| `lgtm/link/v1/commands.proto`, `Command.action` | `SetChoices set_choices = 48`; `Compact compact = 49`. On 2026-12-02 the contract moved them from 45 and 46, because part 6 took 45 to 47. |
| `lgtm/link/v1/events.proto`, `Event.report` | `ContextObserved context_observed = 49`. On 2026-12-02 the contract moved it from 46, because part 6 took 46 to 48. After stage 2 the comment's open range starts at 60. |
| `lgtm/link/v1/link.proto`, `LinkService` | `rpc ReadAttachment(ReadAttachmentRequest) returns (ReadAttachmentResponse)`, a call beside the stream. |
| `ReadAttachmentRequest` | `string agent_id = 1`; `string start_id = 2`; `string attachment_id = 3`; `uint64 offset = 4`. |
| `ReadAttachmentResponse` | `bytes data = 1`, at most 1,048,576 bytes; `uint64 size = 2`, the whole size. An offset at the size returns empty data. An offset past it gets `out_of_range`. |

### The keeper protocol

| Message | Change |
|---|---|
| `AgentCommand.command` | `lgtm.link.v1.SetChoices set_choices = 8`; `lgtm.link.v1.Compact compact = 9`. A `Prompt` or `Steer` with attachments is handed over only after the client wrote and checked every file. |
| `Report.report` | `lgtm.link.v1.ContextObserved context_observed = 10`. |

### The public interface

| File and message | Change |
|---|---|
| `lgtm/v1/agents.proto`, `AgentService` | `rpc SetAgentChoices(SetAgentChoicesRequest) returns (SetAgentChoicesResponse)` and `rpc CompactAgent(CompactAgentRequest) returns (CompactAgentResponse)`. Both require `Lgtm-Request-Key` and follow the service's rules of receipts. |
| `SetAgentChoicesRequest` | `string agent_id = 1`; `string model_id = 2`; `optional string effort_id = 3`; `optional string sign_in_id = 4`, a sign-in of part 6 of the agent's harness. `SetAgentChoicesResponse` is empty. |
| `CompactAgentRequest` | `string agent_id = 1`. `CompactAgentResponse` has `uint64 turn = 1`. |
| `Agent` | `optional string requested_model_id = 28`; `optional string requested_effort_id = 29`; `ContextUse context = 30`, absent without a reading. On 2026-12-02 the contract moved them from 27 to 29, because part 6 took 27 for `sign_in_id`. |
| New `ContextUse` | `uint64 used_tokens = 1`; `uint64 window_tokens = 2`; `google.protobuf.Timestamp observed_at = 3`. |
| `SendMessageRequest` | `repeated string attachment_ids = 4`, at most 10. With attachments, `text` may be blank. |
| `ThreadItem` | `repeated Attachment attachments = 15`, for a user item of the owner. |
| `ThreadNoteKind` | `THREAD_NOTE_KIND_CHOICES_CHANGED = 24`, with the labels as subject; `THREAD_NOTE_KIND_CHOICES_NOT_CHANGED = 25`; `THREAD_NOTE_KIND_COMPACTION_REQUESTED = 26`; `THREAD_NOTE_KIND_COMPACTED = 27`; `THREAD_NOTE_KIND_COMPACTION_FAILED = 28`. On 2026-12-02 the contract moved them from 23 to 27, because part 6 took 23 for `THREAD_NOTE_KIND_SIGN_IN_RENEWED`. |
| New file `lgtm/v1/attachments.proto`, `AttachmentService` | `rpc CreateAttachment(CreateAttachmentRequest) returns (CreateAttachmentResponse)`, which requires `Lgtm-Request-Key`; `rpc PutAttachmentPart(PutAttachmentPartRequest) returns (PutAttachmentPartResponse)`, which takes no key because a part is idempotent by its offset; `rpc ReadAttachmentPart(ReadAttachmentPartRequest) returns (ReadAttachmentPartResponse)`, which only reads. Every call requires an owner session. |
| `CreateAttachmentRequest` | `string agent_id = 1`; `string name = 2`; `uint64 size = 3`, from 1 through 33,554,432; `string declared_media_type = 4`, kept for nothing but a diagnostic; `optional uint64 resized_from_bytes = 5`, the size of the original when the page resized a photo. |
| `CreateAttachmentResponse` | `string attachment_id = 1`; `uint32 part_size = 2`, which is 1,048,576. |
| `PutAttachmentPartRequest` | `string attachment_id = 1`; `uint64 offset = 2`; `bytes data = 3`, from 1 through 1,048,576 bytes. |
| `PutAttachmentPartResponse` | `uint64 received = 1`; `Attachment attachment = 2`, present once every byte has arrived. |
| `ReadAttachmentPartRequest` | `string attachment_id = 1`; `uint64 offset = 2`. |
| `ReadAttachmentPartResponse` | `bytes data = 1`, at most 1,048,576 bytes; `uint64 size = 2`; `string media_type = 3`. |
| `Attachment` | It is declared in `lgtm/v1/agents.proto` beside `ThreadItem`, with `AttachmentKind`, so that `agents.proto` keeps its two imports. `string id = 1`; `string name = 2`; `uint64 size = 3`; `string media_type = 4`, the sniffed type; `AttachmentKind kind = 5`; `optional uint64 resized_from_bytes = 6`. |
| `AttachmentKind` | `ATTACHMENT_KIND_UNSPECIFIED = 0`, `ATTACHMENT_KIND_IMAGE = 1`, `ATTACHMENT_KIND_FILE = 2`. |

The sentences of the new refusals are these.
An unknown attachment gets `not_found` with "The attachment was not found."
A size over a limit gets `invalid_argument` with "{name} is larger than 100 MB", the mock's words, and a count or total over a limit gets `resource_exhausted` with "The message holds too many files."
An empty or invalid name gets `invalid_argument` with "The request body is invalid."

## Work items

The rule of 2026-11-30 holds: each item is built from this design, its builder writes the few tests it needs first, and one reviewer of the other vendor checks it.
"Waits for" names the only items that an item waits for.
A file named with "only" may be edited only for what the row says.

### Sprint 1: model and effort, context usage and compaction

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-extras-K1 | Contract | Every contract change of both sprints, with the generated code. | `src/contracts/proto/lgtm/link/v1/{agents,commands,events,link}.proto`, `src/contracts/proto/lgtm/keeper/v1/keeper.proto`, `src/contracts/proto/lgtm/v1/agents.proto`, a new `src/contracts/proto/lgtm/v1/attachments.proto`, the generated code under `src/contracts/gen/`, and the generation list in `scripts/` for the new file | Nothing |
| s2-extras-C1 | Client | First, a confirmation on the pinned adapters 0.113.0 and 2.12.1, written into the result file: `session/set_config_option` between turns, `used` and `size` of `usage_update`, `compaction_update` under `session.compaction`, `/compact` as a prompt, `image` blocks, and `additionalDirectories`. Then: the capability `session.compaction`; `SetChoices`; `Compact` with the compaction command in the harness profile; the reading of the context and its reports; the compaction notes. | `src/client/internal/runner/acp.go` (capability, `setConfig` between turns), `acp_session_update.go`, `acp_decode.go` (`compaction_update`), `acp_wire.go`, `harness_profile.go`, `turn.go` (`Compact` as a prompt), `keeper.go` and `keeper_client.go` (the new arms and report), `usage.go` (the shared tap only), new `src/client/internal/runner/{choices,context_use,compaction}.go`, `src/client/internal/link/runner_commands.go`, `src/client/internal/link/filter.go` (bounds of `ContextObserved` and `SetChoices`), and their tests | s2-extras-K1 |
| s2-extras-S1 | Server | `SetAgentChoices` with its command held to a turn's end, the sign-in of the Subscription menu, settlement and notes; `CompactAgent` with its note, turn and command; the application of `ContextObserved`; the clearing of the reading on a new session; the output notes' mapping. | New `src/server/internal/agents/{agent_choices,compact,context_use}.go` and `src/server/internal/agents/migrations/0015_conversation_extras.sql`; in `src/server/internal/agents/output.go`, `threadNoteKind`; in `src/server/internal/agents/reports.go`, `ApplyAgentStarted` for the clearing; `src/server/internal/link/parts.go` and `src/server/internal/link/agent_actions.go` (the two command kinds); `src/server/internal/link/inbox.go` (the report arm); `src/server/internal/app/agents_hooks.go` (settlement wiring); and their tests | s2-extras-K1 |
| s2-extras-W1 | Website | The model and effort menus and the context share in the composer of the Go server, also in the box of a stopped or failed agent; "Compact conversation" in the agent actions menu; the five note sentences; the lead's model and effort in Project Settings → Agents; the context of a server agent's record. | `src/frontend/src/ui.tsx` (`Composer` only), `src/frontend/src/screens/chat.tsx`, `src/frontend/src/screens/mission.tsx`, `src/frontend/src/screens/service.tsx` (`ProjectSettings` agents page only), `src/frontend/src/server/{agent-actions,agent-records,agent-copy}.ts`, `src/frontend/src/texts/en.json`, a new `src/frontend/e2e/conversation-extras.spec.ts` | s2-extras-K1. Browser checks wait for s2-extras-S1. |
| s2-extras-X1 | Stack | The paired checks E1 to E5, with the stand-in taught `set_config_option` between turns, `usage_update`, `compaction_update` and `/compact`. | New `src/linktest/stage_two_extras_{fixture,choices,context,compaction}_test.go`, a new `src/linktest/testdata/stand-in/extras.go`, and its dispatch only in `src/linktest/testdata/stand-in/{main,codex}.go` | s2-extras-C1, s2-extras-S1, s2-extras-W1 |

### Sprint 2: files and images

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-extras-S2 | Server | `AttachmentService`, the store of parts, the sniffing, the limits, the sweep of unsent attachments, `SendMessage` with attachments, the attachments of `Prompt`, `Steer` and the thread item, and `ReadAttachment` of the link. | New `src/server/internal/attachments/{service,store,sniff,limits,sweep,migrate,attachments_test}.go` and `src/server/internal/attachments/migrations/0001_attachments.sql`; in `src/server/internal/agents/actions.go`, `SendMessage`; in `src/server/internal/agents/steer.go`, the building of `Steer`; in `src/server/internal/agents/thread.go`, the items' attachments; `src/server/internal/link/unary.go` and `src/server/internal/link/service.go` (`ReadAttachment` with its own limits); `src/server/internal/api/server.go` (the service, its procedures and read limits); `src/server/internal/app/start.go` (wiring); and their tests | s2-extras-K1 and s2-extras-S1 |
| s2-extras-C2 | Client | The fetch through `ReadAttachment`, the folder of a message, the second check, the prompt's blocks, the additional directory, the steered blocks, the keeper's check, and the 30-day sweep. | `src/client/internal/link/calls.go` (`ReadAttachment`), `src/client/internal/link/filter.go` (bounds of `MessageAttachment`), `src/client/internal/link/runner_commands.go` (fetch before hand-over), new `src/client/internal/runner/{attachments,attachments_test}.go`, `src/client/internal/runner/acp.go` (`promptWithHooks` blocks and `sessionParams`), `src/client/internal/runner/acp_resume.go` (the directory on resume and load), `src/client/internal/runner/steer.go`, `src/client/internal/runner/keeper.go`, `src/client/internal/app/client.go` (the sweep at start), and their tests | s2-extras-K1 and s2-extras-C1 |
| s2-extras-W2 | Website | The upload in parts when the owner sends, the composer's attachments on the Go server, the pictures and files in the thread's rows, the lazy read of a picture, and "Open". | `src/frontend/src/ui.tsx` (`Composer` and `Attachments` only), a new `src/frontend/src/server/attachments.ts`, `src/frontend/src/server/agent-actions.ts` (`sendMessage` with identifiers), `src/frontend/src/screens/chat.tsx` and `src/frontend/src/screens/mission.tsx` (the rows' files), `src/frontend/src/texts/en.json`, a new `src/frontend/e2e/attachments.spec.ts` | s2-extras-K1 and s2-extras-W1. Browser checks wait for s2-extras-S2. |
| s2-extras-X2 | Stack | The paired checks E6 and E7, with the stand-in taught to record the blocks of a prompt and to read a file from the additional directory. | New `src/linktest/stage_two_attachments_{fixture,test}_test.go`, `src/linktest/testdata/stand-in/extras.go` | s2-extras-C2, s2-extras-S2, s2-extras-W2, s2-extras-X1 |

Two items share files with each other, and the order above keeps them apart: s2-extras-C2 follows s2-extras-C1 in `acp.go`, `keeper.go`, `filter.go` and `runner_commands.go`, and s2-extras-W2 follows s2-extras-W1 in `ui.tsx` and the two screens.
No item edits the Projects part, the Teams part or the routes of the website.

## Paired checks

The paired checks run the real server and the real client against a real PostgreSQL database, with the stand-in for the harness, as in stage 1.
The browser checks of E1, E3, E4 and E6 run in the loopback namespace of the browser suite.

| Check | Outcome | What is observed |
|---|---|---|
| E1 | The model and effort of a living agent change | The owner picks another model and effort in the composer of an idle lead. The stand-in receives `set_config_option` for `model` and then for `thought_level`. The menus show the choice as pending, then as current. The thread holds the note with both labels, and the next prompt reaches the stand-in after the change. A working lead finishes its turn with the old choice, and the stand-in receives `set_config_option` after `TurnEnded` and before the next prompt. A change of sign-in in the Subscription menu resumes the stand-in with the new sign-in after the turn. A choice that the stand-in refuses leaves the old values and adds the note that they did not change. |
| E2 | A final agent keeps the choice for its next start | A stopped worker gets a new model in its composer. No command is sent and no note is added. Its resume's `StartAgent` carries the new model. In Project Settings → Agents, a new effort of the lead arrives at the stand-in as in E1. |
| E3 | Context usage shows | The stand-in sends `usage_update` with 50,000 of 200,000 tokens, then with 170,000. The composer shows 25 percent, then 85 percent in the warning colour. Eleven readings within 10 seconds produce at most two reports, and the last reading of a turn is stored before its end. A restart of the client does not change the stored reading. A resume that opens a new session shows "—" until the next reading. |
| E4 | Compaction by hand | The owner chooses "Compact conversation" on an idle lead. The thread shows "Compaction requested." and the working row. The stand-in receives `/compact` as a prompt and sends `compaction_update` with `in_progress`, then twice with `completed`, then a `usage_update` with fewer tokens. The thread shows one note "The conversation was compacted.", the turn ends, and the share drops. The menu item is disabled while the lead works, and the call is refused with "The agent is already answering." |
| E5 | A harness compacts by itself | Inside an ordinary turn, the stand-in sends `compaction_update` with `completed`. The note appears in that turn. A `failed` status gives the note that the compaction failed. |
| E6 | Files and images reach the agent | The owner attaches a PNG picture, a JPEG photo of 6,000 by 4,000 pixels, a Portable Document Format (PDF) file and an SVG drawing, and sends them with a line of text. The photo is resized before the upload. The stand-in receives the text, the fixed block with four paths, and two `image` blocks. The four files exist under the agent's folder outside the worktree, with the sizes and digests of the upload. The stand-in reads one of them through the additional directory. The thread shows two pictures, with "Resized from" on the photo, and two files with names and sizes. "Open" shows the photo in a new tab. After a reload and a restart of the server, the thread shows the same. |
| E7 | Each step checks a file by itself | A file named `../../a.png` whose bytes are HyperText Markup Language (HTML) is stored with the name `a.png`, the type `text/html` and the kind file, and the page shows it as a file and draws no picture. An upload whose part would pass 100 mebibytes is refused at that part, and nothing of it is sent. A part at a wrong offset is refused. The client's test hook flips one byte of a fetched part: the message gets the note that it did not reach the agent, and no prompt reaches the stand-in. An attachment of another agent is refused by `SendMessage`. An attachment left unsent is gone after the sweep's next run with a controlled clock. |
| E8 | All of them, for real | On the everyday stack with the real Claude Code and Codex, the owner changes a model, watches the context share, compacts a lead by hand, and sends a photo and a file. This is the owner's own check. |

## What the owner asked for, and what this design adds

### What the owner asked for

- The order of 2026-12-01 names compaction, context usage, a change of model and effort, and files and images in a message.
- The four lines of the website checklist placed in this part.
- The resizing rules of 2026-11-11 and the safety requirements of 2026-11-14 for files.

### What this design adds to meet them

- The notes in the thread for a change of choices and for a compaction, so that the owner sees what changed and when.
- A compaction by the harness itself becomes the same note, because the capability that reports compaction by hand reports it too.
- The upload in parts through the contract, because the link and the web requests are capped far below a photo's size, and the contract is the only meeting point of the three parts.

### Additions for the owner's yes

These are not in the work items.

- Compaction timed to the prompt cache, which the old engine had: an idle Claude Code agent with a large context is compacted two minutes before its prompt cache expires.
- "Compact me when I am next idle", an agent's own request through LGTM Studio's tools.
- A rule for automatic compaction, clearing or handover of long-running sessions, from `docs/features.md`.
- A compaction of a working agent queued for the end of its turn, instead of the refusal.
- Resizing on the server for clients other than the website.
- A total limit of the server's stored attachments, with a page that lists them.
- Files with the message of a resume, and files from the task and file picker.
- A change of the harness of a conversation through a handoff file.

## Choices taken

Each earlier choice is now decided. "Mock" means the website mock decides it, by the owner's decision of 2026-12-02. "Detail" means it is a choice of how to build, taken with its default.

1. **The account of a conversation changes in the composer.** Mock: the Subscription menu of `Composer` in `ui.tsx`. The change uses the sign-ins of part 6, which comes first.
2. **A change of model and effort applies from the next turn.** Mock: "Model, from the next turn" and "Effort, from the next turn" of `Composer`. Owner, 2026-12-02: settled.
3. **A choice of a stopped or failed agent is stored without a note.** Detail.
4. **Compaction by hand only for an idle agent.** Detail: the menu item is disabled while the agent works.
5. **The compaction's summary is not shown.** Detail.
6. **Context reports at most every 10 seconds of a start, and always at a turn's end.** Detail.
7. **File limits.** Mock: 100 megabytes per file, `FILE_LIMIT` of `ui.tsx`. Detail: 10 files and 200 mebibytes per message, and 10 minutes for a command with attachments.
8. **HEIC photos are converted by the service.** Mock: "Converted by the service" of `Composer`. Detail: the conversion runs on the agent's machine, so the server holds no image decoder.
9. **Uploads live in PostgreSQL.** Detail: rows of 1 mebibyte.
10. **Unsent uploads are deleted after 24 hours, and a machine's attachment folders after 30 days.** Detail.
11. **A picture goes to the model as an image only up to 5 mebibytes.** Detail.
12. **The security review with real malicious samples moves to the penetration testing sprint.** Detail, by the owner's plan of one penetration testing sprint at the end.
13. **New sentences follow the owner's rule of 2026-11-30.** Detail: the builder keeps the mock's words, writes new ones as labels and outcomes only, and lists them in its result for the owner to read afterwards. The expected new sentences are "Model and effort changed to {labels}.", "The model and effort could not be changed.", "Compaction requested.", "The conversation was compacted.", "The compaction failed.", "Compact conversation", "An attachment is not ready to send.", "The message holds too many files." and "The part does not match the upload." The mock's own words stay, among them "{name} is larger than 100 MB", "Converted by the service" and "Sent as a file".
