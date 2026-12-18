---
topic: lead-voice
kind: epic
status: active
parked: false
ship_branch: dev
updated: 2026-12-18
---

# A conversation with the lead doing the work

## Outcome

The owner can turn on Voice in an existing lead conversation.
The lead explains recent work, opens evidence and passes instructions to the current agent.
The owner can transfer the conversation to another lead and hear the change.
A provider author implements a translation layer against the same tools as the first provider.

## Done when

The owner can move from Studio to a repository to a project and back during a build.
The first agent continues working and receives each intended instruction once.
The owner can interrupt a summary and open its original message.
A second adapter can complete the same scenario with no changes to Studio's tools.
The call ends cleanly when the owner revokes microphone access or disables the add-on.

## Plans

| Order | Plan slug | What it delivers | State | Commit |
|---|---|---|---|---|
| 1 | [voice-provider-interface](../../plans/voice-provider-interface/plan.md) | An author can translate two different provider event formats into one tested contract. | done | 796901e6e |
| 2 | voice-addon-host | Studio lists the built-in voice add-ons and handles provider selection, keys and session controls without the catalog. | in progress | 1f4171574 |
| 3 | voice-lead-tools | Studio checks scope, finds evidence, tracks work and routes handoffs through one set of tools. | in progress | 1f4171574 |
| 4 | voice-call | The owner can talk to the current lead on the website or desktop through a built-in voice add-on. | in progress | 3fb9d6bde |
| 5 | voice-handoffs | Leads retain distinct voices across transfers and restarts, with a second provider comparison. | in progress | 3fb9d6bde |

## What the first build covers

On 2026-12-18, the offline checks passed for both provider formats.
A signed-in test used a local stand-in to check cancellation during connection and revocation after a key change.
The website tests covered microphone controls, confirmation, retries, evidence and transfers.
The desktop tests covered the proxy and the permission prompt.
The approval screen passed in Chromium at phone and desktop sizes.

On a build of this branch, open Add-ons and select GPT Live or Grok Voice.
Review the permissions and save the provider key.
Open a running lead conversation and choose Voice.
The Start call button connects to the provider and shares recent excerpts.
The microphone prompt follows when the provider is ready.
The provider may charge for the connection.

## What still needs proof

Use a disposable conversation for the first live comparison.
Check both providers with the same open coding chat, including interruptions, costs and summary accuracy.
Check the physical microphone and the signed desktop builds.
The website requires a secure browser context for capture.
The [deployment modes](../../../docs/modes.md) share the same call path.

The first GPT Live translator uses English phrases to route delegated requests.
It needs tests with real timing and names.
Grok announces a new answer and provides a summary on request.
A consultation reads recent reports after separate consent.
It cannot interview another agent directly yet.
A transfer starts with the destination chat and leaves the earlier conversation behind.
The browser retains uncertain delivery keys across call retries within the signed-in page.
The host still needs recovery after a full page reload.
Outside voice packages remain a later step.

## Out of scope

The separate Grok automation bot and terminal control have different permission requirements.
Installing outside voice add-ons comes after the built-in release.
The [lead voice design](../../../docs/specs/2026-12-18-lead-voice-design.md) describes the tools for this work.

## Choices

On 2026-12-18, the owner chose a common tool interface before provider-specific work.
The first proof uses synthetic audio and transcripts so that it requires no provider account.
On 2026-12-18, the owner chose built-in voice add-ons first.
Later, the existing Add-ons page will accept an outside voice add-on through a public Git link or the catalog.
One add-on includes both the manifest and its translation code.
