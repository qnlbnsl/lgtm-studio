# The pure Models list and resolver

This package implements stage 1 of the Models design dated 2026-12-08.
It has no database, network, or process dependency.
It does not authenticate settings edits or grants.
It does not claim that a selected process has started.

## The shipped release

`Load` strictly parses and validates the versioned JavaScript Object Notation (JSON) list.
The server embeds the list at `src/server/internal/teams/selection/registry.json`.
`selection.ShippedModelList` returns a detached, validated copy.
The old launch code continues to read `legacy_registry.json` during this stage.
That compatibility copy preserves its existing behavior until the enforcement stage replaces it.

The release separates Guide results, evaluation rankings, capability permissions, group seeds, and dated owner preferences.
Every supported harness has an explicit Guide status for all 64 default work keys.
The 35 group classification slots cover those keys through inheritance.
The initial release has no numeric evaluation grades.
Its publication review does not represent a new benchmark.
The source design does not enumerate every provisional contract and migration cell.
Those two areas retain conservative provisional marks with that limitation recorded.
The website mapping also retains its provisional mark.

## The resolver boundary

`Resolve` receives an authoritative assignment key and its production-writing boundary.
It derives mandatory capabilities from the work kind and adds every stricter assignment requirement.
A read-only builder assignment needs scouting permission.
An assignment that can write production code always needs code-writing permission.
A whole-flow review uses the high-complexity classification.
The reviewed subject supplies actual author providers and any separately reserved review seats.
An approved exception must match the project, repository, and exact reviewed subject.

The caller supplies the project and repository from stored relationships.
Each supplied scope must match those identifiers.
The resolver tries project, repository, service, and shipped policy in that order.
It prefers an exact work override over its group at each level.
An unusable exact override falls to the next level.
It never substitutes that same scope's group ladder.
A test or review override uses the shared area key while the result retains the actual subject area.

The inventory is specific to each machine, account, credential revision, and run mode.
The caller supplies the existing preferred-placement priority.
The resolver orders equal priorities by machine and account identifiers.
It exhausts an earlier rung's placements before trying its next rung.
It never combines accounts' inventories.
At the shipped level, it uses the inventory-projected seed.
Unavailable shipped suggestions retain their reasons separately from executable rungs.
A machine-local account requires an explicit identity.
Runtime inventory can prove availability but cannot add capability permissions.

A result includes the selected rung, source revision, approved policy revision, exact placement, earlier rejection reasons, and ordered scope fallbacks.
A fallback identifies the saved scope and override revision even when the ladder is empty.
Its replacement is a selection rather than launch confirmation.
Repeated account failures are grouped under their rung.
Other distinct failure codes remain attached to that rung.
This keeps every rung visible within the bounded reason list.
No process, attention item, or durable history is created here.
Independent investigation and planning-review requirements remain visible in the result.
A single selected seat does not complete those workflows.

## The editing and pairing helpers

`Prefill` filters shipped seeds through signed-in inventories.
It returns unavailable suggestions separately without changing Guide.
`ValidateNewLadder` checks a proposed ladder against approved permissions and positive inventory evidence.
`WithGroup` and `WithoutWork` return edited scope records without erasing unrelated work overrides.
A saved override may remain unavailable after metadata changes.
Its current eligibility is checked during every resolution.

`ResolvePair` walks builder choices until it finds the first builder with an eligible distinct-model test writer.
It then takes that test ladder's first eligible rung.
Verified aliases share a canonical identity across harnesses.
Unknown identities cannot establish model separation.
`CheckPair` rechecks the two selected identities after a proposed change or observation.
The caller must preserve the requested history and handle any observed mismatch through the blocking recovery flow.

`WithProfile` accepts only explicitly approved profile metadata with a revision.
The profile must name the harness it governs.
An approved profile may remove permissions and immediately make a saved rung ineligible.
It supplies no new evaluation winner.

## The later transactional work

The caller must authenticate the actor and verify current scope authority.
It must validate any exact-choice grant before setting `Request.ExactChoice`.
That field takes one exact selection and never falls through to another choice.
A scoped review exception requires its own authenticated grant.
The pure core does not consume either grant.

The caller must recheck all relationships, policy revisions, inventory, credentials, quota, and paired-task constraints in its command transaction.
It must persist pair reservations, immutable resolutions, fallback attention history, and commands atomically.
It must negotiate client enforcement separately for agent starts and text generation.
It must persist and revalidate continuation bindings at enqueue and dispatch.
Those operations belong to the later stages.

## The verified adapter identity bridge

The correction dated 2026-12-08 keeps canonical policy identifiers separate from adapter launch options.
The shipped registry records each alias under its harness model with an exact `adapter_version`.
The mappings for Claude Agent Client Protocol (ACP) adapter 0.113.0 are as follows.

| Adapter option | Canonical policy identifier |
|---|---|
| `opus` | `claude-opus-5-5` |
| `sonnet` | `claude-sonnet-5-5` |
| `haiku` | `claude-haiku-5-5` |

The source is the [recorded exchange of the verified pinned adapter and its companion](../../client/internal/runner/testdata/interactive/claude/acp.jsonl).
Its initialization identifies adapter 0.113.0.
Its model options identify all three 5.5 families.
Its usage reports retain the concrete Opus and Haiku identifiers.
The [preflight record](../../client/internal/runner/testdata/interactive/README.md) identifies the verified archive and Claude Code companion 2.1.331.
The upstream release documents the [alias and full-identifier interface](https://github.com/agentclientprotocol/claude-agent-acp/blob/v0.113.0/docs/model-configuration.md).
It also documents the [resolved-model metadata behind the picker](https://github.com/agentclientprotocol/claude-agent-acp/blob/v0.113.0/docs/air-extensions.md).
The Models design fixes the [canonical meanings of Opus, Sonnet, and Haiku](../../../docs/specs/2026-12-08-models-step-design.md).
These mappings apply only to the pinned release.
Labels, prefixes, and a runtime claim of canonical identity do not establish another mapping.
The `default` option has no approved alias mapping.

The inventory accepts an exact approved identifier at any adapter version.
A verified alias supplies availability for its canonical registry entry.
Both the alias and canonical identifier are checked against model-specific quota blocks.
An alias without a mapping for its adapter version retains an unknown-identity refusal with a specific explanation.
The launch contract supplies the approved versioned aliases to the client.
The client selects an alias only when its live adapter version matches.
Its observation preserves both the raw option and the adapter version.
The server rechecks that evidence against the registry.
Native Claude launches use the canonical identifier directly.
This behavior applies equally to every deployment mode in [the deployment modes document](../../../docs/modes.md).

Codex adapter 2.12.1 keeps the model identifier and reasoning effort separate.
The [Codex description regression](../../client/internal/runner/codex_harness_test.go) verifies that the advertised model identifier is preserved.
Its approved Sol and Luna identifiers already match the registry.
No Codex alias mapping is added.
Antigravity 1.5.23 advertises the exact `gemini-4-hydrogen` identifier in its [recorded exchange](../../client/internal/runner/testdata/harnesses/antigravity/exchange.jsonl).
The shipped policy has no approved Antigravity model.
That model remains unavailable under this policy until approved metadata exists.
No identity or capability is inferred from its label.

## A model chosen for one chat

On 2026-12-15, Studio separated the display name from the launch identifier in local and connected installations.
The Models page uses the name in a verified account profile when it can match the option to an approved model.
If machines disagree about that name, the shared view keeps the policy name.

For a manual Agent Client Protocol chat, the owner can choose an option outside the lead catalog.
The server checks the exact model and effort against the selected machine's current account profile.
It binds the launch to that account revision.
The worker advertises support for explicit owner options through launch policy version 3.
Version 2 supports the account's default choice.
Studio refuses an unsupported launch instead of substituting a different option.

A manual choice applies to that conversation and its continuation.
It creates no assignment permissions for automated workers.
A failed policy check for a catalog lead remains a refusal.
Interactive terminal launches continue to use the approved model list.

## The owner can approve team capabilities

On 2026-12-15, Studio added a server-wide review for newly advertised models.
Both local and connected installations store the approvals in the server database.
The review accepts a named, standard-tier option from a signed-in account.
It excludes floating defaults and reserved aliases.
The provider is part of the identity check when the harness reports it.
The owner supplies a missing provider so reviewer independence can be checked.

A read-only discussion can suggest jobs for the checklist.
Only an explicit settings save can change the approved list.
A saved profile adds permissions for one harness and model without replacing the shipped entries.
The owner can then assign it to eligible roles in Models.
A model without an effort control cannot satisfy a high-effort requirement.
Changing or revoking the approval invalidates launches that still carry the previous revision.
