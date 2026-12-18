# Talking to Studio, repository and project leads

On 2026-12-18, the owner chose a conversational voice add-on for existing lead chats.
The owner wants each lead to sound familiar and a handoff to sound like a different person.
This design is ready for review.
It revises the hold-to-talk proposal in [the add-on design](2026-12-14-addon-interface.md#voice).

## What the owner hears

The owner turns on Voice in an existing conversation.
The lead summarizes the work in plain language and mentions any decision that needs attention.
The owner can interrupt, ask for detail or keep discussing an idea while the agent works.
An interruption stops playback and leaves the work running.
The lead distinguishes an idea under discussion from an instruction to act.

When the owner asks to see the evidence, Studio opens the specific conversation and scrolls to the original message.
The active speaker stays the same until the owner asks for a handoff.
The voice control always shows the speaker, the scope, the microphone state and a way to mute or end the call.
Ending the call releases the microphone and closes the provider connection.
The existing agent and its text conversation continue.

## Who can answer

| Speaker | Scope of the conversation |
|---|---|
| Studio lead | The lead can summarize accessible repositories and ask a specific repository or project lead for details. |
| Repository lead | The lead can compare projects in that repository and ask one of their leads about its work. |
| Project lead | The lead can explain the project's tasks, team conversations, tests and decisions. |

Studio checks the owner's access and the acting lead's authority for each lookup and action.
The owner can ask a lead to consult another lead while keeping the current speaker.
Only a request to speak to another lead changes the speaker.
If several conversations match, Studio asks which one to use.
Read-only conversations stay read-only.
Voice never types into a terminal or grants an approval.

## How a lead keeps its voice

Studio keeps one voice for the Studio lead.
It assigns repository voices in round-robin order from a repository list.
It assigns project voices from a separate list with its own position.
The lists may overlap when the provider has few voices.
The proposed default reserves the Studio voice whenever another voice is available.

The server saves the provider and voice against the stable Studio, repository or project identity.
All chats for that identity share the assignment.
The owner enables voice separately for each conversation.
Changing the name, reopening the chat, replacing the agent or moving to another machine preserves the assignment.

1. On first use, the server saves the next available voice and advances that level's position in one transaction.
   Two devices opening the same lead together receive the same assignment and advance the position once.
2. A manual change stays in effect until the owner changes it again or the voice becomes unavailable permanently.
   Reordering a list leaves existing assignments intact.
3. If the owner clears an assignment or the provider retires the voice, the server picks and saves the next eligible alternative.
   A temporary connection failure leaves the assignment intact.
4. Removing a repository or project retires its assignment.
   A new entity with the same display name receives its own assignment.

## How a handoff sounds

Studio resolves the exact target conversation and checks its access and voice settings before switching.
If Voice is off there, Studio offers to enable it.
If the destination is unavailable or the owner declines, the original speaker stays connected.

The outgoing lead names the confirmed destination.
The incoming lead receives a short, permitted summary of the current question and relevant message references.
Studio stops the old audio and ignores late playback from the previous speaker.
The incoming lead introduces itself and continues the discussion.
The owner can return through earlier speakers in reverse order.
Studio checks access again on return.

### When two leads sound alike

The proposed rule compares the incoming voice with the voice that just spoke.
When they match, Studio tries the next distinct voice for the incoming lead's level.
If necessary, it borrows a distinct voice from the same provider's other levels.
Studio prefers to keep its own voice in reserve for the return trip.
The incoming lead keeps the temporary choice for the call unless another handoff needs a different voice.
The saved assignments and both round-robin positions stay unchanged.
When two leads face each other again on a later call, the same ordering gives the same alternative.
If only one voice works, play a handoff tone and announce the incoming lead by name.
If no voice works, keep text available and explain the failure.

For example, a repository and its project both have voice B.
The owner hears A for Studio, B for the repository and C for the project.
Going back restores B and then A.
Starting a new call directly with the project uses its saved voice B.

## How Studio connects the conversation

Studio owns the microphone controls, permissions, lead selection, conversation records and navigation.
The proposed first built-in add-on uses OpenAI's [GPT-Live client delegation](https://developers.openai.com/api/docs/guides/live-delegation?delegation-mode=client).
The same interface should allow [Grok Voice](https://docs.grok.com/developers/model-capabilities/audio/speech-to-speech) as a second provider after a listening test.
The separate Grok automation bot has no role in a voice handoff.

The voice provider handles speech, conversational replies and summaries.
The selected coding agent keeps its existing model, checkout and work.
Studio sends an explicit instruction once through the ordinary message path and records the accepted turn and message.
The lead reports completion only when the agent supplies evidence.
Studio ties spoken summaries to the source messages so the owner can open them.
If a response is missing or stale, the lead says what it can verify.

The proposed contract in [Protocol Buffers](../../src/contracts/proto/lgtm/v1/) covers available voices, saved assignments, call controls, the active speaker and evidence links.
The server resolves [chat scope](../../src/contracts/proto/lgtm/v1/chats.proto#L29-L65) and [project identity](../../src/contracts/proto/lgtm/v1/projects.proto#L542-L562) separately from the running agent.
It uses [thread updates and message delivery](../../src/contracts/proto/lgtm/v1/agents.proto#L49-L76) for the selected conversation.
A handoff changes which conversation receives new instructions.
It never replays an earlier instruction or starts a replacement coding session.

## What leaves the device

Before enabling a provider, Studio names it and explains that it receives speech and selected conversation excerpts.
The server keeps provider keys in protected storage.
Studio shares only permitted context needed for the current question.
The provider receives no direct access to the checkout, terminal, credentials or unrelated chats.
A change of conversation starts a fresh provider context with a filtered handoff summary.
Switching providers requires consent before the new provider receives anything.
Studio keeps useful decisions and delegated messages in the appropriate thread and discards raw audio after processing.

## Where the call runs

In all [four deployment modes](../modes.md), the microphone and speaker belong to the device displaying Studio.
The website requests microphone access only when the owner starts a call.
The desktop must allow audio capture only for the trusted Studio window after consent.
Embedded previews and unrelated pages keep their existing restrictions.

| Mode | Where Studio coordinates the call |
|---|---|
| Single node local | The local server stores assignments and routes work to its local client. |
| Multi node local | The local server shares assignments across devices and routes work to the client already running the agent. |
| Single node remote | The remote server stores assignments and routes work to the connected client. |
| Multi node remote | The remote server shares assignments and follows each selected lead to its own client. |

## What the first working call must prove

1. Start Voice on a running Claude chat, brainstorm without sending a task, then delegate one instruction.
   Interrupt the spoken response and verify that the same agent finishes the work exactly once.
2. Ask for the evidence behind a summary and open the correct message without changing speakers.
3. Move from Studio to a repository to a project and back while the project works.
   Check the audible change, the visible speaker and the destination of each instruction.
4. Test overlapping lists, concurrent first use, manual changes, a retired voice, a restart and a single available voice.
5. Refuse a handoff after access is revoked and verify that no context reaches the destination.
   Check microphone denial, provider failure and a late reply from the old speaker.
6. Compare the providers on the same conversation for interruption timing, accuracy of summaries, proper names, delay and cost before choosing a second provider.
