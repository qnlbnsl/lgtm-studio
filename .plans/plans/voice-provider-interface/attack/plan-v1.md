---
topic: voice-provider-interface
status: self-check
tier: M
created: 2026-12-18
updated: 2026-12-18
epic: lead-voice
---

# One interface for voice providers

## Overview

A voice provider author should be able to translate a conversation without writing any Studio business logic.
The first deliverable is a protocol with examples that two different translators can use.
One provider requests a tool by name.
The other asks Studio to interpret a completed utterance.
Both must be able to receive a result and continue speaking.

This step uses synthetic conversations.
It adds no live microphone access, provider calls or installation rights.
The [voice project](../../epics/lead-voice/epic.md) connects the built-in providers first.
Support for outside voice add-ons through the existing Git and catalog paths follows that release.
The main risk here is publishing a contract that makes providers responsible for permissions or assumes they all work like the first one.

## Key decisions

Studio chooses the speaker, supplies the available tools and checks every action.
The adapter is the code inside the add-on that translates audio, transcripts, session events and tool calls.
The owner selects one voice add-on in Studio.
The provider can request a handoff but cannot certify that the owner approved it.
The adapter protocol evolves independently of the existing client connection.

See the [decision log](decisions.md).

## Workstreams

### A stable conversation format

An author can discover the supported formats and tools before sending audio.
The contract distinguishes a completed utterance from a partial transcript and a request from its result.
The format carries a call identifier and generation so the host can reject a delayed answer after a transfer.

### Two examples that an author can run

An author can follow a named tool call or a transcript delegation from request to reply.
The checks exercise both paths, including interruptions and invalid requests.
They show which requests Studio must reject before anything reaches a lead.

## Rollout order

1. Generate and check the independent contract against the existing contract suite.
2. Run the example translations and refusal cases before publishing the guide with the contract.
3. Leave production routing unchanged until the host and tools pass their own tests.
   Removing these files before adoption requires no migration.

---
<!-- ⛔ implementation details and gate evidence below; owner overview is complete -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

**WS-1: A stable conversation format**

Use a separate Protocol Buffers package called `lgtm.voice.v1`.
The Go host writes host frames with the selected voice, capabilities, permitted tool descriptions, microphone audio, playback cancellation, tool results and call closure.
The adapter writes provider frames with its version and capabilities, available voices, output audio, transcripts, typed requests, delegation signals and failures.
Generate Go and JavaScript with TypeScript declarations for both directions.
The browser, mock server, client link and keeper gain no new service in this slice.

**Done when:**

| Number | Criterion | Observed by |
|---|---|---|
| 1 | Both directions have distinct envelopes with one payload, call and generation fields, and version negotiation. | `TestVoiceEnvelope` checks descriptors and binary round trips. |
| 2 | Named requests represent the eight tools in the design and have no approval or shell escape. | `TestVoiceTools` checks the exact set of alternatives and argument fields. |
| 3 | The existing link and website descriptions stay unchanged. | `pnpm --filter @lgtm/api check` in a clean checkout and a generated diff limited to the new package. |

**Tasks:**

| Number | Task | Anchor |
|---|---|---|
| 1 | Define version one, separate senders, audio and utterance identifiers, capabilities, explicit errors, request correlation and a typed tool union. Use opaque references. | `src/contracts/proto/lgtm/voice/v1/voice.proto` beside `src/contracts/proto/lgtm/keeper/v1/keeper.proto:KeeperFrame` and `ToolCall`. |
| 2 | Generate both languages and compare the existing generated trees. | `src/contracts/buf.gen.yaml:plugins` and `src/contracts/package.json:scripts.generate`. |

**Risks:**

| Risk | Severity | Mitigation |
|---|---|---|
| A provider can impersonate a result or supply its own permission. | High | Separate the two frame directions and keep speaker selection, receipts and authorization on the host side. |
| A handoff admits stale playback. | High | Carry the call, generation and response reference on the wire and include a late-response case. |

**Verify:** Run `pnpm --filter @lgtm/api lint`, `pnpm --filter @lgtm/api generate` and `go test ./src/contracts/...` from the repository root.
Device checks are unnecessary for message definitions.

**WS-2: Two examples that an author can run**

Keep two test translators independent of vendor libraries.
Use the same test host to validate their events and provide the same status evidence.
The fixture does not perform real authorization or dispatch.

**Done when:**

| Number | Criterion | Observed by |
|---|---|---|
| 4 | A direct status call and a delegation associated with a final utterance receive the same bounded status result through a shared host. | `TestVoiceTranslations` checks the correlated replies for both fixture inputs. |
| 5 | A bad version, missing or unknown payload, partial transcript, replayed request, stale generation or interrupted audio yields no new action or playback. | `TestVoiceRefusals` counts delivered events for each negative case and checks the next valid event. |

**Tasks:**

| Number | Task | Anchor |
|---|---|---|
| 3 | Add synthetic fixture inputs, example translators, round trips and negative cases before completing the schema. | `src/contracts/voice_test.go` and `src/contracts/testdata/voice/` beside `src/contracts/envelopes_test.go:TestAnUnknownActionReadsAsNoAction`. |
| 4 | Document the ordered handshake, input limits and errors, the tool catalogue, explicit cancellations and how to run the examples. | `src/contracts/README.md` beside the keeper protocol description and `src/contracts/package.json:scripts.check`. |

**Risks:**

| Risk | Severity | Mitigation |
|---|---|---|
| A provider signals delegation before the transcript settles. | High | Correlate by utterance and send nothing until final text is available. Refuse missing or stale references. |
| A sample suggests that an action was completed when only delivery was accepted. | Medium | Distinguish a message receipt from evidence of completion in the guide and replies. |

**Verify:** Run `go test ./src/contracts -run TestVoice -count=1` and `pnpm --filter @lgtm/api check` against committed generated files.
No device or live account is required.

</details>

<details><summary><b>Traceability (gate 4)</b></summary>

The source universe for this slice is the adapter responsibilities, tool set, call lifecycle and two-provider proof in the [approved design](../../../docs/specs/2026-12-18-lead-voice-design.md).

| Source item | Workstream | Status |
|---|---|---|
| Adapter responsibilities | WS-1 | The two frame directions separate the jobs. |
| Tool set | WS-1 | The protocol declares the allowed requests. |
| Call lifecycle | WS-1, WS-2 | Identifiers and negative tests cover invalid events. |
| Two-provider proof | WS-2 | Synthetic transcripts exercise both paths. |

</details>

<details><summary><b>Guardrails triggered (gate 9)</b></summary>

| Repository instruction | How the work follows it |
|---|---|
| AGENTS.md requires contract changes to start in Protocol Buffers. | The first source change is in the new protocol package. Generated files follow it. |
| AGENTS.md reserves the older engine and plugins for reference. | The examples and contract live in the current source tree. |
| AGENTS.md requires private details to stay out of documents. | Use invented identifiers, synthetic speech and the repository privacy check. |
| AGENTS.md requires a pull request to the base branch. | Keep the work on a topic branch until integration. |

</details>

<details><summary><b>Execution sizing (gate 10)</b></summary>

| Unit | Work area | Scope | Complexity | Reason | Attack pass | Depends on |
|---|---|---|---|---|---|---|
| WS-1 | contracts | contract/contracts | medium | Two directions share a version and tool vocabulary. | no | None |
| WS-2 | contracts | contract/contracts | medium | Two event orders must retain the same meaning through retries. | no | WS-1 |

Load is zero additional external builder launches for either vendor.
The current session can build both units together and the scope check passes for `contract/contracts`.

</details>

<details><summary><b>Attack log (gate 7 — M/L only)</b></summary>

The first independent review will check the boundary between provider requests and trusted Studio decisions.

</details>
# Decisions for the voice provider interface

The source for the product decisions below is the design conversation of 2026-12-18.
The repository requires a dated record in the writer's own words.

| Number | Question | Decision | Reason | State | Date |
|---|---|---|---|---|---|
| 1 | How broad is this slice? | Use the medium planning tier for the provider contract and its compatibility tests. | The first slice introduces a new contract and a fixture, with no live customer traffic. | closed | 2026-12-18 |
| 2 | What does a provider author build? | The author translates the provider's protocol into a shared Studio interface. | The owner approved the voice design with this amendment so adding a provider does not duplicate Studio behavior. | closed | 2026-12-18 |
| 3 | Which behavior belongs to Studio? | Studio offers tools for scoped context, evidence, work and handoffs. | The owner chose a conversational partner that can explain work, show details and transfer a conversation. | closed | 2026-12-18 |
| 4 | What identifies a lead? | Studio owns a single Studio voice and separate persistent assignments for repositories and projects. | The owner wants an audible change on handoff and stable identities between calls. | closed | 2026-12-18 |
| 5 | Which providers guide the contract? | Test both direct tool calls and a request to delegate based on a transcript. | The owner asked to evaluate Grok Voice and approved the GPT Live design. A live comparison still needs real calls. | closed | 2026-12-18 |
| 6 | How does an outside adapter arrive? | The proposed default is an isolated package in Add-ons. The protocol slice does not grant installation rights. | Outside adapters should be usable without changing the host. The installation choice belongs to the subsequent host plan. | unanswered | 2026-12-18 |
| 7 | How do people get a voice add-on? | This closes and replaces decision 6. The first providers ship with Studio. Later, the existing Add-ons page will accept a public Git link or a catalog entry for one voice add-on. | The owner chose a single installation path. The adapter is the translation code inside the add-on. | closed | 2026-12-18 |
