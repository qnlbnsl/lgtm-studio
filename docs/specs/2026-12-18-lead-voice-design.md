# Talking to Studio, repository, project and team leads

On 2026-12-18, the owner chose a conversational voice add-on for existing lead chats.
The owner wants each lead to sound familiar and a handoff to sound like a different person.
On the same day, the owner approved the design with one change.
Studio supplies the tools that a voice agent uses, and a provider author writes the translation layer.
It revises the hold-to-talk proposal in [the add-on design](2026-12-14-addon-interface.md#voice).

## What the owner hears

The owner turns on Voice in an existing conversation.
On 2026-12-18, the owner chose a hands-free conversation in every deployment mode.
The voice greets the owner and listens.
A status check reports whether the lead is working or idle.
For an explanation, Studio asks the active lead for a short answer in plain language.
Studio matches the stored question and its turn before speaking the marked reply.
If the lead does not supply a matching answer within two minutes, the voice reports that it is still waiting.
The voice can discuss ideas without starting work.

The owner starts a hands-free call after a warning that nearby speech can issue instructions.
The owner can send work, switch leads and hang up by voice.
Switching tabs or navigating in Studio leaves the same speaker and microphone active.
Muting stops microphone input.
A page reload, sign-out or lost connection ends the call.
The owner can interrupt, ask for detail or keep discussing an idea while the agent works.
An interruption stops playback and leaves the work running.
The lead distinguishes an idea under discussion from an instruction to act.

When the owner asks to see the evidence, Studio opens the specific conversation and scrolls to the original message.
The active speaker stays the same until the owner asks for a handoff.
The voice control always shows the speaker, the scope, the microphone state and a way to mute or end the call.
Ending the call releases the microphone and closes the provider connection.
The existing agent and its text conversation continue.

## Who can answer

On 2026-12-19, the owner extended direct voice transfers to team leads in all four deployment modes.
A running team lead appears by team number, name, project and repository.
When several projects have the same team number, the voice asks which project the owner means.
The page opens the new conversation once the incoming speaker is ready.

| Speaker | Scope of the conversation |
|---|---|
| Studio lead | The owner can switch directly to any reachable repository, project or team lead. |
| Repository lead | The owner can switch to a project or team lead in that repository. |
| Project lead | The owner can switch to any running team lead in that project. |
| Team lead | The owner can ask the team lead questions, send work or return to the previous speaker. |

Studio checks the owner's access and the acting lead's authority for each lookup and action.
The owner can check another lead’s state or send it work while keeping the current speaker.
Only a request to speak to another lead changes the speaker.
If several conversations match, Studio asks which one to use.
Read-only conversations stay read-only.
Voice never types into a terminal or grants an approval.

## How a lead keeps its voice

Studio keeps one voice for the Studio lead.
It assigns repository voices in round-robin order from a repository list.
Project and team leads each have a separate rotation.
The voice follows the team's stable identifier, even if its display name changes.
The lists may overlap when the provider has few voices.
The proposed default reserves the Studio voice whenever another voice is available.

The server saves the provider and voice against the stable Studio, repository, project or team identity.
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

## How people get a voice add-on

On 2026-12-18, the owner chose to ship the first voice providers with Studio.
In personal and shared installations, the Add-ons page labels these providers **Built in**.
The owner chooses a provider, supplies its key if needed and enables Voice in a lead chat.
This path needs no Git link and works when the public catalog is disabled.
Starting a call still requires microphone consent and a connection to the selected provider.

Later, the same page will accept a public Git link through **Add from a folder or Git link**.
The owner can install an unlisted voice add-on this way.
Listing it in the public catalog lets people find it without knowing its Git link.
Both routes install one add-on and use the same voice interface as the built-in providers.

## What a voice plugin author supplies

The author puts the manifest (`addon.json`) and the translation code in one plugin repository.
The manifest declares the voice capability, the supported interface version and where Studio can find the code in that release.
The translation code is called the adapter.
It translates between the provider's events and the Studio voice protocol.
The adapter lists available voices by stable identifier, translates audio and session controls, and reports transcripts, speech, interruptions and failures.
It translates the tool descriptions that Studio supplies into the format the provider understands.
It returns the provider's requests to Studio and delivers the results back to the provider.
Adding a compatible provider requires no change to the lead, the composer or the Studio tools.

Studio negotiates the protocol version and capabilities before opening the microphone.
The adapter declares its audio formats, interruption support, voice list and how it requests work.
The provider selects a named tool from the authorized list.
The host uses the transcript for captions and checks for a new spoken request before sending work.
The adapter never has to interpret which lead owns a project.
A provider that can only transcribe can offer dictation separately.
It cannot present itself as a conversational partner.

### How the later Git and catalog paths share a release

The public `lgtm-studio-plugins` repository holds the catalog in `addons.json`.
Each listing records the source repository, release tag, commit, digest and a copy of the manifest.
Studio verifies the selected release against the listing.
For a pasted Git link, Studio resolves the release and shows the source and version before installation.
Studio binds permission to the reviewed code and manifest in either case.
Built-in providers need no entry in the public catalog.

The [original package rules](2026-12-14-addon-interface.md#voice) reserve Voice for built-in packages.
The first release keeps those rules.
The later extension must verify the outside package and isolate its code before Studio can run it.
The existing widget and dashboard package rules stay in force.
An incompatible package fails before it can receive audio or conversation data.

Studio shows the publisher, provider, recipients of call data and requested capabilities before activation.
An update that changes these disclosures or the code being trusted requires a new decision.
Enabling a voice add-on makes it available for selection.
It never starts the microphone on its own.

An outside adapter runs in isolation from the website, the server process, the checkout and the lead's tools.
Studio mediates the connection to the declared provider and attaches the credential outside the adapter.
A user who approves a provider is trusting it with the disclosed audio and excerpts.
Isolation cannot prevent that provider from processing data that the user chose to share.
When the installation cannot enforce isolation, Studio explains why the adapter is unavailable.

The first example adapters use synthetic events and require no provider credentials.
The [delivery sequence](../../.plans/epics/lead-voice/epic.md) puts built-in voice calls before support for outside packages.

## The tools a voice agent can use

The server supplies descriptions and input shapes for the tools currently available to the speaker.
Each tool result contains a status and only the data needed for that request.
Studio gives the adapter short-lived references that are meaningful only within the authorized conversation.

| Tool | What Studio does |
|---|---|
| `list_leads` | Lists the leads the owner can reach from the current conversation. |
| `get_status` | Reports whether the selected lead is working or idle. |
| `read_messages` | Returns a bounded excerpt from an authorized thread for a follow-up question. |
| `show_message` | Opens the referenced message on the owner's device and keeps the current speaker. |
| `consult_lead` | Asks the current lead a question and returns its fresh answer. |
| `send_instruction` | Sends an explicit owner instruction once and returns a receipt for the accepted message. |
| `handoff` | Requests a change to a specific lead after Studio checks access and consent. |
| `return_to_lead` | Requests the previous speaker and rechecks access before restoring the conversation. |
| `end_call` | Closes the call and releases the microphone. |

Studio executes the tools.
The server checks the speaker, the signed-in person, the current call and the operation again on each request.
The provider's choice of a tool is a proposal.
An ambiguous instruction requires clarification.
Starting a hands-free call authorizes direct delivery of spoken instructions.
Sharing excerpts from another chat requires separate approval.
It never accepts an adapter's claim of approval.
The adapter cannot invoke arbitrary Studio calls, read files or mint its own references.

## What happens when a voice changes or a connection fails

Studio assigns a new generation to each connection and handoff.
It rejects audio, tool requests and delayed results from a previous generation.
An interruption invalidates queued playback for that response while accepted work continues.
Studio binds each accepted instruction to a durable request key so that retries cannot duplicate work.
The server checks the receipt after an uncertain send before it offers a retry.
A disconnect leaves the conversation available as text.
Revoking a provider ends the stream and invalidates its references.

## How Studio connects the conversation

Studio owns the microphone controls, permissions, lead selection, conversation records and navigation.
The first built-in add-on uses OpenAI's [GPT-Live Responses delegation](https://developers.openai.com/api/docs/guides/live-delegation).
The provider charges separately for voice time and the model that selects tools.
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
7. Connect two test adapters with different event formats through the published interface.
   Run the same conversation through both without editing the Studio tools.
   Check that a stale request, a fabricated reference and a repeated instruction cannot change another conversation or start work twice.
8. Disable the catalog and start a call with a built-in provider.
   Check that the Add-ons page requires no Git link and that the microphone stays off until the call starts.

## What the later installation extension must prove

Install a new voice add-on from its public Git link before it appears in the catalog.
Then install the same release from a catalog listing on another installation.
Both installations must offer the same voices and tools without an extra download step for the translation code.
Reject an altered release before the add-on can receive call data.

## What changed on 2026-12-19

On 2026-12-19, the owner chose a floating call bar for the voice call.
The voice button sits in the lead's message box and stays there, greyed out, when no voice add-on is on.
The button opens the bar with the lead's name, a Start button and an arrow that shows the provider and voice choices.
During a call, the bar shows only the lead's name, a microphone button and an end button.
Bars beside the name move with the lead's voice, and a ring round the microphone button shows that the call hears the owner.
The bar shows no captions and no warning text.
Spoken questions and instructions go to the lead without a card.
A request to share messages from another chat waits as a question card among the waiting answers of the speaker's chat.
When the speaker changes, Studio opens the new lead's chat.
Issues 2471 and 2472 record the open questions about trust in voice add-ons and the removed warning.
