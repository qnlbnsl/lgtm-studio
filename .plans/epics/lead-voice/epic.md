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
| 1 | [voice-provider-interface](../../plans/voice-provider-interface/plan.md) | An author can translate two different provider event formats into one tested contract. | linked | |
| 2 | voice-addon-host | Studio lists the built-in voice add-ons and handles provider selection, keys and session controls without the catalog. | planned | |
| 3 | voice-lead-tools | Studio checks scope, finds evidence, tracks work and routes handoffs through one set of tools. | planned | |
| 4 | voice-call | The owner can talk to the current lead on the website or desktop through a built-in voice add-on. | planned | |
| 5 | voice-handoffs | Leads retain distinct voices across transfers and restarts, with a second provider comparison. | planned | |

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
