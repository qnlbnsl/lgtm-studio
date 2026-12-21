# Voice runs in the window while Studio authorizes sign-in and tools

On 2026-12-20, the owner decided where a voice call runs.
This document records that decision as a design for a builder.
Nothing in it is built.
The owner also decided on 2026-12-20 that this work starts from a written design and is built by another agent.

It revises [the lead voice design of 2026-12-18](2026-12-18-lead-voice-design.md) in one respect.
That design keeps what the owner hears, the tools and the call bar.
This document changes where the provider's connection lives.

## What the owner decided

- No add-on runs on the server. A thing that must run on the server is part of Studio and is not an add-on.
- Voice is an add-on. Its code therefore runs in the window that the person works in.
- The person's device talks to the voice provider itself. The server carries no call audio.
- Studio signs the call in, enforces the rules of the call and authorizes tools. The provider key stays in protected storage for Personal and self-hosted installations.
- When voice needs something from Studio, it makes a tool call. The window passes the call to the server, the server reaches the client that runs the agent, and the answer returns the same way.

On 2026-12-20, the owner chose GPT-Live for the first build.
Grok Voice can use a WebSocket later.
Studio must check the instructions and tools at sign-in and authorize each tool call.
The mechanism below is a proposal for meeting those requirements.

## What exists today

The server makes the provider connection and carries the audio.

| Today | Where |
|---|---|
| The page opens one WebSocket to the server at `/lgtm.v1.Voice/Call` and sends microphone audio on it as 16-bit samples. | [`lead-voice.ts`](../../src/frontend/src/server/lead-voice.ts) and [`voice_call.proto`](../../src/contracts/proto/lgtm/v1/voice_call.proto) |
| The server reads the provider key and dials the provider with it. | [`server.go`](../../src/server/internal/voice/server.go) and [`provider.go`](../../src/server/internal/voice/provider.go) |
| The server translates between each provider's events and Studio's own frames. | [`live.go`](../../src/server/internal/voice/live.go) and [`grok.go`](../../src/server/internal/voice/grok.go) |
| The server runs the rules of a call: readiness, the hands-free guard, waiting decisions and waiting questions. | [`call.go`](../../src/server/internal/voice/call.go) |
| The server runs the tools and checks access on each request. | [`tools.go`](../../src/server/internal/voice/tools.go) and [`leads.go`](../../src/server/internal/voice/leads.go) |
| The built-in voice add-ons declare that they run on the server. | [`voice.go`](../../src/server/internal/addons/voice.go), `Run.Where` |

Studio's own frames are in [`voice.proto`](../../src/contracts/proto/lgtm/voice/v1/voice.proto).
A `HostFrame` goes from Studio to the translation code, and a `ProviderFrame` comes back.
This document calls the translation code **the adapter**.

## What each provider offers for a direct connection

Both built-in providers document a way for a device to connect without an application server in the audio path.
The pages were read on 2026-12-20.

**GPT-Live** documents [a browser connection over Web Real-Time Communication (WebRTC)](https://developers.openai.com/api/docs/guides/voice-webrtc?api=live).

- The browser creates an offer in the Session Description Protocol (SDP).
- A trusted server sends that offer and the session settings to `POST /v1/live/sessions` with the project key, and returns the answer to the browser.
- Microphone audio and generated speech then travel on media tracks between the browser and the provider.
- A data channel carries the events: transcripts, session commands and the nested events that hold tool calls.
- The request starts the session, so the browser does not send `session.start`.
- The audio format is negotiated, so the session settings carry none.
- A call ends with `session.close`, and the browser waits for `session.closed`.
- The provider bills 15 seconds of voice time while a WebRTC session starts and credits them once it runs.

**Grok Voice** documents [a browser WebSocket with a short-lived token](https://docs.grok.com/developers/model-capabilities/audio/speech-to-speech#authentication).

- A server creates the token with the key.
- The browser passes the token in the WebSocket protocol field, because a browser cannot set a header on a WebSocket.
- Audio travels on that WebSocket as 16-bit samples.
- The same page links a WebRTC example. That example was not read for this document.

In both cases one short request needs the key, and nothing else does.

## The design

### Three parts

**The adapter** runs the enabled add-on's code in an isolated part of the window.
It chooses the provider connection from the transports available to it under the permissions Studio grants.
It translates provider events and Studio messages.
Studio does not require every add-on to use the same transport.

**The window** provides a voice interface to the adapter.
It grants microphone access for an authorized call, controls mute and the speaker, and owns the call bar.
It passes the permitted tool descriptions to the adapter, forwards tool requests to Studio and returns their results.
The adapter receives no general access to the page, the signed-in session or the vault.
Ending the call or disabling the add-on releases the microphone and closes the adapter's connection.

**The server** keeps three jobs.
It signs the call in with the key.
It runs the rules of a call.
It runs the tools.
It makes no lasting connection to the provider, and it receives no audio.

### How a call runs

1. The owner presses Start. The window opens the connection to the server at `/lgtm.v1.Voice/Call` and sends the start message, as today.
2. The server checks the lead, the add-on, the session and the permit, as today.
3. The server sends the window a `Configure` frame with the voice, the instructions and the tool descriptions.
4. For GPT-Live, the adapter supplies the SDP offer for this call. The window sends the offer to Studio.
5. The server constructs the sign-in request from the saved configuration and the offer. It uses the key once at the approved provider address and returns the session answer.
6. The window connects to the provider with that answer. Audio now flows between the window and the provider.
7. The adapter turns the provider's events into `ProviderFrame` messages. The window sends every frame except audio to the server.
8. The server applies its rules and runs only authorized tools. It answers with `HostFrame` messages, and the adapter turns them into the provider's events.
9. A proposal to the page and the page's receipt stay as they are today.
10. The call ends when the owner ends it, when the server ends it, or when either connection drops. The window closes the provider connection and releases the microphone.

### What moves, what stays and what goes

| Piece | After this change |
|---|---|
| The translation of provider events, `live.go` and `grok.go` | Moves to an isolated adapter in the window for GPT-Live first and Grok Voice later. |
| The dial to the provider, `provider.go` | Goes. One sign-in request for each call replaces it. Its error messages for a rejected key, a denied project, a usage limit and an unavailable provider stay. |
| The rules of a call, `call.go` | Stay on the server. Their input comes from the window instead of a provider socket. |
| The tools, `tools.go` and `leads.go` | Stay on the server behind the grant and argument checks. |
| Microphone capture as samples, `voice-capture.js` | Stays for Grok Voice. GPT-Live uses a media track. |
| The audio fields of `VoiceInput` and `VoiceOutput` | Go. |
| `InputAudio` and `OutputAudio` in `voice.proto` | Go. |

### The messages between the window and the server

The connection at `/lgtm.v1.Voice/Call` stays, with the same origin and session checks.
Its content changes.

| Direction | Message | Holds |
|---|---|---|
| Window to server | `start` | As today. |
| Server to window | `configure` | The `Configure` frame. |
| Window to server | `sign_in` | Only the connection data required by the approved sign-in method, at most 64 kibibytes. |
| Server to window | `signed_in` | The provider's answer, at most 256 kibibytes. |
| Window to server | `frame` | One `ProviderFrame` without audio: ready, transcript, interrupt or tool call. |
| Server to window | `frame` | One `HostFrame`: tool result or close. |
| Server to window | `ready`, `proposal`, `error` | As today. |
| Window to server | `receipt`, `end` | As today. |

Nothing has shipped, so the old fields are removed and not kept beside the new ones.

### How Studio can validate the instructions and tools

The proposed design uses the server's own copy of the settings for each call.
[The call code](../../src/server/internal/voice/call.go) already assembles the instructions, the lead directory and the [tool definitions](../../src/server/internal/voice/tools.go).

1. Save the exact configuration for this session, lead, approved add-on revision and call. Send the adapter the configuration it needs.
2. Accept one bounded offer for that active call. Reject unexpected fields, including replacement instructions, tools, model settings, headers or destinations.
3. Recheck the grant before reading the key. Studio builds the provider request from the saved settings, including any nested instructions and tool schemas. The provider-specific sign-in format belongs to Studio. No add-on code runs on the server.
4. Send the request once to the fixed destination without following redirects. Return only the expected session answer. Map failures to the existing fixed error messages. Discard the key after the request.

This check establishes what Studio authorized at sign-in.
It cannot guarantee what an adapter sends directly to the provider afterward.
For each tool request, Studio checks the active session and grant, the tool name, argument schema, target lead and request identifier before acting.
Reject a repeated request even if it describes an allowed tool.
For example, a call allowed only to read status cannot send work by requesting `send_instruction`.

A later provider may use a different transport without changing Studio's tool interface.
A new way to use a stored key needs a sign-in method Studio understands.
A token alone may not bind the provider's subsequent instructions or tools.
Before enabling Grok Voice, verify which settings its sign-in can enforce.

### Switching speakers

Today a handoff opens a second connection to the server and keeps the microphone.
That stays.
Each speaker gets a provider connection of its own, with a fresh provider context.
The window closes the earlier provider connection when the new one is ready.

### Mute, interruption and the call bar

Mute disables the microphone track for GPT-Live and stops sending samples for Grok Voice.
With a media track, the provider stops its own speech when the owner interrupts.
The window still reports the interruption to the server as a frame, because the hands-free guard uses it.
The moving bars and the ring of the call bar read the levels of the two audio streams in the window.

### What the server can no longer see

The server learns about speech only from the frames that the window reports.
The hands-free guard in `call.go` relies on a recent transcript before it sends work or switches speakers.
That transcript now comes from the window.
The first build trusts the built-in adapter for this signal.
A transcript supplied by third-party code alone cannot prove the person ordered work.
Before allowing such adapters to act hands-free, design a trusted way to confirm that intent.
The server checks the session, the add-on and the lead every two seconds, and it still checks access on every tool call.
When a check fails, the server sends an error and closes its connection, and the window ends the provider connection.

## How Studio separates add-on keys and updates

On 2026-12-20, the owner chose a distinct vault entry for each installed add-on that needs a key.
The add-on declares the label for the key field.
Add-ons displays that label beside the add-on's identity, such as a publisher and package name.
The label is display text. A matching label gives another add-on no access.

The proposed lookup uses the authorized account or installation, the verified add-on source and identity, and a stable key field.
Studio derives these from the approved installation. An adapter cannot choose a vault path.
The current [manifest schema](../../src/contracts/schemas/addon.schema.json) uses a short identifier without a slash.
A publisher and package name can be displayed together without changing that field.

Personal and self-hosted servers keep the usable provider key in protected storage.
A one-way hash cannot supply the original key for provider sign-in.
The window clears the entry field after saving and never receives the stored key back.
An add-on receives only the connection answer needed for its call.

When a newer Git revision appears, Add-ons shows an update.
The installed revision stays in use until the person chooses to update.
Studio shows any changes in permissions and destinations before approval.
The approved package must be the exact revision the person reviewed.
A repository change alone cannot replace the installed code or gain access to a saved key.

## What changes for add-ons

The built-in voice add-ons stop declaring `where: server`.
They run in the window, as the built-in widgets already declare with `browser`.
After the Model Context Protocol endpoint is also settled, the manifest schema and [the add-on design](2026-12-14-addon-interface.md) drop the server location.

The disclosure of a voice add-on changes with the facts.
The person's device sends the call audio to the provider.
The server sends one sign-in request with the key.

A voice adapter from another author is still not accepted.
[The lead voice design](2026-12-18-lead-voice-design.md) requires that such an adapter runs apart from the website's page.
The first build uses the isolated interface for the trusted built-in adapter.
Loading arbitrary third-party code still needs a reviewed isolation and permission design.

## How it behaves in each deployment mode

See [the deployment modes](../modes.md).
The call's audio goes from the device that shows Studio to the provider in every mode.

| Mode | The sign-in request and the tools |
|---|---|
| Single node local | The local server signs in and runs the tools against its local client. |
| Multi node local | The server on the local network signs in. It routes a tool to the client that runs the agent. |
| Single node remote | The remote server signs in and routes a tool to the connected client. |
| Multi node remote | The remote server signs in and follows each lead to its own client. |

The device needs a route to the provider, which it did not need before.
A browser on a plain Hypertext Transfer Protocol (HTTP) address of the local network still cannot use the microphone.
The desktop opens such a server from a loopback address, so a call works there.
The sample website places no call.

## Scope of the first build

The owner deferred Grok Voice on 2026-12-20.
Until its adapter is available, the interface marks it unavailable and does not route calls through the old server connection.
The first build exercises GPT-Live in Electron.
A separately served development website can also exercise the browser path.

## How a builder checks the result

- A sign-in that tries to change a tool or the instructions fails before Studio uses the key. The accepted request uses the saved configuration throughout.
- A tool outside the grant, a malformed argument, a repeated request and a revoked grant cannot start work.
- Two add-ons with the same field label cannot use each other's key. A new Git revision waits for approval.
- During a call, the server holds no lasting connection to the provider. Its only request to the provider is the sign-in request.
- No audio bytes travel on the connection at `/lgtm.v1.Voice/Call`.
- A real call with the GPT-Live key reaches Listening from a browser on a loopback address and from the desktop connected to a plain HTTP server.
- A status question completes through a tool call, and the server's record shows the tool ran once.
- An explicit instruction is sent once in a hands-free call. A repeated provider request does not send it twice.
- Interrupting the speech stops it, and the work continues.
- Switching to another lead changes the voice and the destination of the next instruction.
- Turning the add-on off, or signing out, ends the call and releases the microphone.
- A rejected key, a usage limit and an unreachable provider each show their fixed sentence.
- The first eight checks of [the lead voice design](2026-12-18-lead-voice-design.md#what-the-first-working-call-must-prove) still pass.
- On a Mac, the desktop asks for the microphone and the call's audio reaches the provider.

## A suggested order of work

1. Change the messages in the contract and regenerate.
2. Move the GPT-Live adapter into the website, with its tests.
3. Replace the dial on the server with the sign-in request, and feed `call.go` from the window's frames.
4. Change the page to a media connection for GPT-Live.
5. Run the checks above against a real stack.
6. Update the add-on declarations and disclosures for the first release.
7. Move the Grok Voice adapter in a later release.
