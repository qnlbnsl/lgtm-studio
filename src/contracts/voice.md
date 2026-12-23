# Writing the translation code for a voice add-on

Studio owns lead selection, access, confirmations and tool execution.
The add-on translates between the provider and the [voice protocol](proto/lgtm/voice/v1/voice.proto).
The first provider ships with Studio in both personal and shared installations.
That provider exchanges its audio with the window directly, so the audio frames below are for an add-on that carries audio itself.
The protocol defines the messages an add-on may exchange.
It grants no installation rights.

## Run the examples offline

From the repository root, run the following command.

```sh
go test ./src/contracts -run '^TestVoice(Envelope|Tools|Translations|Refusals)$' -count=1 -v
```

[The examples](voice_test.go) translate a [named tool request](testdata/voice/named.json) and a [delegated question](testdata/voice/delegated.json).
They use synthetic events and a simulated Studio host.
Neither example opens a microphone or contacts a provider.

The generated Go package is in [gen/go/lgtm/voice/v1](gen/go/lgtm/voice/v1).
The JavaScript module and its TypeScript declarations are in [gen/lgtm/voice/v1](gen/lgtm/voice/v1).
These files are independent of the website package exports.

## Start a conversation

1. Studio opens a new call with a nonempty call identifier and a positive generation.
   It sends a `HostFrame` with `hello`, version 1 and the supported sample rates.
2. The add-on echoes that call and generation in a `ProviderFrame` with `capabilities`.
   List voices by stable identifier and display name.
   Declare the available sample rates, interruption support and the ability to make named calls.
3. Studio selects a voice and a shared sample rate in `configure`.
   Studio supplies scoped instructions and the permitted tool names, descriptions and input schemas.
   An incompatible version, a missing voice, incompatible audio or a transcription-only offer prevents conversational startup.
   Begin a new negotiation after a failed setup.
4. The add-on sends `ready` after the provider accepts the configuration.
   Only then may Studio send microphone audio.
   The example uses 24,000 mono samples per second with signed 16-bit little-endian values.
   Send complete samples in order.
5. Both sides use one payload per frame and reject an unknown or missing payload.
   The call and generation must match the active connection.
   Studio increments the generation on a handoff or reconnect and discards earlier frames.
   A `close` from Studio or a lost connection ends the exchange.

## Request work

Use a fresh, nonempty request identifier for a new operation.
Retain it when retrying within the same connection.
Studio returns a `ToolResult` with that identifier for either request style.

For a named call, translate only tools advertised in the current configuration.
Use the matching alternative in `ToolCall`.
References come from Studio and expire with their scope.
The [message limits](proto/lgtm/v1/agents.proto#L56-L59) apply to delegated instructions.
Send at most 32,768 bytes of decoded text.
Blank instructions and zero bytes are invalid.
Respect tighter limits in the advertised input schema and never truncate an instruction silently.

| Tool | What Studio can return |
|---|---|
| `list_leads` | Studio returns reachable speakers. Use `team_number` to find a numbered team and `after_ref` to continue the same list. Ask which project when a number has multiple matches. |
| `get_status` | Studio reports whether the lead is working or idle. |
| `read_messages` | Studio returns a bounded excerpt from the requested thread. |
| `show_message` | Studio opens the referenced message while the speaker stays the same. |
| `consult_lead` | The active lead receives a fresh question and supplies a short answer. |
| `send_instruction` | Studio returns a receipt when the message is accepted. |
| `handoff` | Studio requests a transfer to the selected lead. |
| `return_to_lead` | Studio requests a return to the previous speaker. |
| `end_call` | Studio releases the microphone and ends the voice connection. |

The offline delegation example documents a possible extension.
The running host requires named tools and never chooses one from words in a transcript.
Translate fragments into cumulative transcript snapshots with a stable identifier for each utterance.
The host requires recent user speech before an automatic action.
A provider transcript cannot count as user speech.

The host validates the scope and permissions of each reference before disclosing evidence.
The owner authorizes immediate messages and transfers by starting a hands-free call.
Sharing another conversation's messages still requires a separate decision.
The model cannot grant an agent permission.
A receipt confirms acceptance only.
After an uncertain send, the page reuses its request key for an identical retry in the same session.
A new request identifier from the provider cannot turn that retry into a second instruction.

## Interrupt speech and report failures

Give each spoken response a distinct identifier and use it on every output audio frame for that response.
Either side can send an `interrupt` naming that response.
Discard queued and late audio for the interrupted response.
Leave any accepted work and subsequent responses alone.

Use the failure alternative of a tool result to report a refused request.
Use a provider failure frame to report a session failure.
Give a public code and an explanation that contains no credentials, raw provider diagnostics or private conversation contents.
