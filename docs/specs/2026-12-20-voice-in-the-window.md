# Voice runs in the window, and the server only signs it in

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
- The server's part in a call is authentication. The provider key stays in the server's protected storage on a self-hosted server.
- When voice needs something from Studio, it makes a tool call. The window passes the call to the server, the server reaches the client that runs the agent, and the answer returns the same way.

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

**The adapter** is the add-on's code.
It runs in the window.
It builds the provider's sign-in request, holds the provider's event format, and translates between that format and Studio's frames.
The two built-in adapters are the code of `live.go` and `grok.go`, rewritten in TypeScript inside the website.

**The window** is Studio in the browser or the desktop.
It owns the microphone, the speaker, the permission prompt and the call bar, as today.
It now also owns the connection to the provider, and it runs the adapter.

**The server** keeps three jobs.
It signs the call in with the key.
It runs the rules of a call.
It runs the tools.
It makes no lasting connection to the provider, and it receives no audio.

### How a call runs

1. The owner presses Start. The window opens the connection to the server at `/lgtm.v1.Voice/Call` and sends the start message, as today.
2. The server checks the lead, the add-on, the session and the permit, as today.
3. The server sends the window a `Configure` frame with the voice, the instructions and the tool descriptions.
4. The adapter builds the provider's sign-in request from that frame. For GPT-Live this is the session settings and the SDP offer. For Grok Voice this is the token request.
5. The window sends that request to the server. The server adds the key and sends it to the provider's fixed address for that provider. The server returns the provider's answer to the window.
6. The window connects to the provider with that answer. Audio now flows between the window and the provider.
7. The adapter turns the provider's events into `ProviderFrame` messages. The window sends every frame except audio to the server.
8. The server applies its present rules and runs any tool. It answers with `HostFrame` messages, and the adapter turns them into the provider's events.
9. A proposal to the page and the page's receipt stay as they are today.
10. The call ends when the owner ends it, when the server ends it, or when either connection drops. The window closes the provider connection and releases the microphone.

### What moves, what stays and what goes

| Piece | After this change |
|---|---|
| The translation of provider events, `live.go` and `grok.go` | Moves into the website as two adapters. |
| The dial to the provider, `provider.go` | Goes. One sign-in request for each call replaces it. Its error messages for a rejected key, a denied project, a usage limit and an unavailable provider stay. |
| The rules of a call, `call.go` | Stay on the server. Their input comes from the window instead of a provider socket. |
| The tools, `tools.go` and `leads.go` | Stay on the server, unchanged. |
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
| Window to server | `sign_in` | The adapter's sign-in request, at most 64 kibibytes. |
| Server to window | `signed_in` | The provider's answer, at most 256 kibibytes. |
| Window to server | `frame` | One `ProviderFrame` without audio: ready, transcript, interrupt or tool call. |
| Server to window | `frame` | One `HostFrame`: tool result or close. |
| Server to window | `ready`, `proposal`, `error` | As today. |
| Window to server | `receipt`, `end` | As today. |

Nothing has shipped, so the old fields are removed and not kept beside the new ones.

### The sign-in step

The server chooses the destination from the provider's identifier, as `provider` in `server.go` does today.
The window never supplies an address.
The server follows no redirect.
The server returns the provider's answer body and nothing else of the response.
A failure reaches the window as one of the fixed sentences that `provider.go` holds today.
The server makes one sign-in request for each start message.
The key is read for that request and is not kept after it.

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
The window is the signed-in person's own Studio, so this is accepted.
The server still checks the session, the add-on and the lead every two seconds, and it still checks access on every tool call.
When a check fails, the server sends an error and closes its connection, and the window ends the provider connection.

## The key

On a self-hosted server, the key stays in the server's protected storage.
The server uses it for the sign-in request only.
The key never reaches the window.
A hosted offer is outside this document.

## What changes for add-ons

The built-in voice add-ons stop declaring `where: server`.
They run in the window, as the built-in widgets already declare with `browser`.
After the Model Context Protocol endpoint is also settled, the manifest schema and [the add-on design](2026-12-14-addon-interface.md) drop the server location.

The disclosure of a voice add-on changes with the facts.
The person's device sends the call audio to the provider.
The server sends one sign-in request with the key.

A voice adapter from another author is still not accepted.
[The lead voice design](2026-12-18-lead-voice-design.md) requires that such an adapter runs apart from the website's page.
A design for that separation inside the window does not exist yet.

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

## Decisions the owner still has to make

**How much of the sign-in request the server checks.**
The adapter builds the request, and the server adds the key.
The server can limit only the destination and the size.
It can also compare the instructions and the tools in the request with the `Configure` frame it sent.
The second choice puts a provider's request format back on the server.

**Which Grok Voice connection to use.**
The token and WebSocket route is documented and keeps today's audio code in the page.
The WebRTC route would give both providers one kind of connection, and its example has not been read.

**Whether the first build covers both providers.**
GPT-Live is the provider in use.
Grok Voice can follow as a second step, and it is unavailable in between.

## How a builder checks the result

- During a call, the server holds no connection to the provider. Its only request to the provider is the sign-in request.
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
6. Move the Grok Voice adapter.
7. Change the add-on declarations and the disclosure text.
