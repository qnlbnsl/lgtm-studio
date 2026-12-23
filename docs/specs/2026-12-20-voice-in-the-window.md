# Voice calls from the Studio window

On 2026-12-20, the owner chose to run voice as an add-on on the device showing Studio.
This design changes where the call runs in the [lead voice design](2026-12-18-lead-voice-design.md).
It records the intended behavior.
GPT Live has worked this way since 2026-12-23. A call to the real provider on a Mac is not verified yet.
Grok Voice left the catalog on the same day, because its connection still needs the server to carry the audio.

## What the user controls

Studio owns the call bar, microphone permission, mute and the end of a call.
The window connects directly to the chosen provider.
The provider receives the audio. The Studio server never carries it.
The disclosure before the first call must identify the provider and describe what leaves the device.

When the user changes leads, the next instruction goes to the new lead.
Interrupting speech stops playback and leaves the lead's work running.
Ending the call, disabling the add-on or signing out releases the microphone.
A lost connection must leave the user able to tell whether the call ended.

## What the server authorizes

The server checks the session, lead and permission to call.
It signs in with the stored provider key without sending that key to the window.
A sign-in must be limited to the selected provider and the authorized call.

A tool request goes back to Studio for authorization against the current lead and target.
Repeating a provider event must not send the same instruction twice.
A revoked grant stops further calls to the tool.
A rejected key, exhausted allowance and unreachable provider need distinct messages.

## What to verify in each deployment

In [all four modes](../modes.md), the device showing Studio needs a connection to the voice provider.
The local or remote Studio server authorizes the call.
On a multi-machine installation, change leads across machines and check which one received the instruction.
On a single machine, verify the same handoff between two leads.

Repeat the [lead conversation checks](2026-12-18-lead-voice-design.md#what-the-first-working-call-must-prove).
Use a desktop connected to a plain local network server to verify the microphone prompt on macOS.
Check the provider connection separately from the Studio connection.
Verify that no audio passes through Studio's server, that an interrupted call releases the device and that one repeated tool request produces one action.
