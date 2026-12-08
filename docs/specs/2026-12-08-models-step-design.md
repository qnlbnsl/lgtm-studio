# Models in the guided first run and Studio's shipped selection list

## Decisions recorded on 2026-12-08

The owner decided that Models follows Agents and precedes Repositories in the guided first run.
The order is path, Agents, Models, Repositories, and Done.
The path is the existing welcome choice.
The first project's goal screen remains reachable from Done.

The owner decided that Models is a matrix of kinds of work against connected agents.
Each cell shows the model and effort that Studio would use.
The person may change the defaults in this step.
The defaults are service settings.
The commit and pull request message choice moves here from the first project's goal screen.

The owner decided that a lead requests a kind of work instead of choosing a model.
Studio resolves the harness, model, and effort.
A lead may request an override only when the user requested it in the conversation.

The owner decided that Studio ships its initial list from the existing model evaluation.
The inputs are the owner's model sheet, its role map, and its model ledger.
The owner decided that telemetry is later work.
Every future contribution requires the user to review and send an anonymised note.
Nothing is sent by default.

The remainder of this document proposes the implementation of those decisions.
It does not claim that the implementation exists.

## Sources and limits of the evidence

The guided first run is described in [the onboarding design](2026-12-07-guided-onboarding-design.md).
By reading `src/frontend/src/screens/auth.tsx`, `ServerFirstRun` currently moves directly from Agents to Repositories.
Its `gitModels` function collects models from signed-in harness descriptions.
The goal screen prefers a model whose label contains Haiku.
It saves that choice in `ServiceSettings.git_messages` when opening the first project.

By reading `src/frontend/src/screens/agents-step.tsx`, readiness includes a working server sign-in or a machine description reporting a sign-in.
A registry entry alone does not make an agent ready.
The screen currently supports Claude Code, Codex, Antigravity, and Cursor on the server.

By reading the model messages in `src/contracts/proto/lgtm/v1/harness_settings.proto`, the existing model table keys choices by harness, role, and complexity.
It supports global rows and project rows.
It also supports proposals from leads.
By reading `StartWorkerRequest` in `src/contracts/proto/lgtm/link/v1/tools.proto`, a lead can currently supply a harness, model, effort, and fallback harnesses.
The server selection path is `src/server/internal/agents/workers.go`.
Its `launchOn` function resolves registry candidates against descriptions and account availability.
By reading `signInModel` in `src/server/internal/agents/sign_ins.go`, a sign-in default can fill an omitted model when the description supports it.
These paths must converge on the new resolver.

[The build-loop design](2026-11-05-build-loop-design.md#evaluation-rounds-and-the-model-ledger) describes evaluation at phase boundaries.
[The feature record](../features.md#evaluation-rounds-that-update-the-model-ledger) records the 2026-11-11 decision to bring evaluation into Studio.
This design supplies the shipped selection list for that direction.
It does not implement evaluation rounds.

The owner's model sheet incorporates corrections after the 2026-10-16 research report.
Its later explicit rules take precedence over the report's older recommendations.
The role map delegates builder and reviewer choices to that sheet.
These are historical evaluation inputs, not a fresh assessment of provider offerings.
The source models must still pass the connected harness's capability checks.

The referenced model-ledger directory is absent from the supplied plugin cache.
No raw grades were independently verified for this specification.
The first list must record that evidence gap instead of inventing grades.
A release may carry the sheet-derived baseline with provisional evidence labels.
Importing verified ledger evidence is required before claiming a ledger-backed promotion.

## The rows and their meanings

A lifecycle role controls authority.
A work kind controls model selection.
A work area describes the subject of the assignment.
These remain separate fields.
For example, a builder assigned to contracts has the builder lifecycle role and the contracts work area.
A documentation assignment does not acquire lead permissions.

The following table maps every existing `AgentRole` value.
The unspecified value is rejected for a launch.

| Matrix row | Lifecycle role | Sheet mapping | Complexity |
|---|---|---|---|
| Project lead | `PROJECT_LEAD` | The orchestrator is the mapping. | There is no axis. |
| Team lead | `TEAM_LEAD` | The area lead is the mapping. | There is no axis. |
| Repository agent | `REPOSITORY_AGENT` | The orchestrator is the proposed mapping. | There is no axis. |
| Build contracts | `BUILDER` | The `contracts` area applies. | Low, medium, and high apply. |
| Build backend | `BUILDER` | The `backend` area applies. | Low, medium, and high apply. |
| Change data schemas | `BUILDER` | The `migrations` area applies. | Low, medium, and high apply. |
| Build interfaces | `BUILDER` | The `mobile-ui` area applies to web and mobile screens. | Low, medium, and high apply. |
| Build native Apple software | `BUILDER` | The `native-ios` area applies. | Low, medium, and high apply. |
| Investigate failures | `BUILDER` | The `debugging` area applies before a fix. | Low, medium, and high apply. |
| Change infrastructure | `BUILDER` | The `infra` area applies. | Low, medium, and high apply. |
| Plan work | `BUILDER` | The `planning` area applies. | Low, medium, and high apply. |
| Write documentation and research | `BUILDER` | The writing part of `docs-research` applies. | Low, medium, and high apply. |
| Scout and search | `BUILDER` with read-only tools | The scouting part of `docs-research` applies. | Low, medium, and high apply. |
| Write tests | `TEST_WRITER` | The test-writer rule applies to the linked build unit. | Low, medium, and high apply. |
| Review work | `REVIEWER` | The focused reviewer applies at low and medium complexity. The senior reviewer applies at high complexity. | Low, medium, and high apply. |
| Attack-test security | `REVIEWER` | The cyber attacker is the mapping. | There is no model axis. |
| Verify security findings | `REVIEWER` | The cyber verifier is the mapping. | There is no model axis. |
| Write commit and pull request messages | There is no agent role. | The low-complexity writing part of `docs-research` is the proposed mapping. | There is no axis. |

The reviewed agent-role and worker-tool definitions have no separate scout or researcher role.
The proposed work kinds make those assignments explicit without adding lifecycle authority.
A scout receives read-only tools even though its existing lifecycle category is a worker.
Review subtypes for plan lenses and adjudication remain metadata under Review work.
They must preserve the sheet's distinct eligibility rules.
The matrix does not launch a review panel or change the build-loop's required review count.
Relayers, evaluators, and permission stewards are outside this first release.

Low complexity means a mechanical or bounded change with an obvious acceptance check.
Medium complexity means several files following a known pattern.
High complexity means an unknown cause, a new design, or a sensitive boundary.
Money, access control, deletion, and concurrency require high complexity.
The server stores the complexity reason with the task.
The area follows the riskiest changed surface.
A launch linked to a board task uses the task's stored classification.
It rejects conflicting launch fields.
A launch without a task must supply the classification and its reason.
Fixed rows use `NOT_APPLICABLE`, not an implicit medium value.

## Initial choices from the sheet

The shipped artifact is `src/server/model-selection/defaults.v1.json`.
JavaScript Object Notation (JSON) is only its storage format.
The website consumes the Protocol Buffers contract rather than reading this file.
The server embeds the validated artifact at build time.
A release replaces the artifact atomically.
It does not fetch a provider ranking at runtime.

The following abbreviations apply only to the tables below.
Sonnet means `claude-sonnet-5-5`.
Opus means `claude-opus-5-5`.
Sol means `gpt-6.1-sol`.
A cell lists low, medium, and high selections in that order.

| Work area | Claude column | Codex column | Preferred harness by complexity |
|---|---|---|---|
| Contracts | Sonnet medium; Sonnet high; Opus high. | Sol medium; Sol high; Sol high. | Claude; Codex; Claude. |
| Backend | Sonnet medium; Sonnet high; Opus high. | Sol medium; Sol high; Sol high. | Codex; Codex; Codex. |
| Migrations | Sonnet medium; Sonnet high; Opus high. | Sol medium; Sol high; Sol high. | Claude; Codex; Claude. |
| Interfaces | Sonnet medium; Sonnet high; Opus high. | Sol medium; Sol high; Sol high. | Claude; Claude; Claude. |
| Native Apple software | Sonnet medium; Opus high; Opus high. | Sol medium; Sol high; Sol high. | Codex; Codex; Claude. |
| Investigation | Sonnet high; Opus high; Opus high. | Sol high; Sol high; Sol high. | Codex; Claude; Claude. |
| Infrastructure | Sonnet medium; Sonnet high; Opus high. | Sol medium; Sol high; Sol high. | Codex; Codex; Codex. |
| Planning | Opus medium; Opus high; Opus high. | Sol medium; Sol high; Sol high. | Codex; Claude; Claude. |
| Documentation and research | Sonnet medium; Sonnet high; Opus high. | Sol medium; Sol high; Sol high. | Claude; Claude; Claude. |

The other column is each row's cross-harness alternate.
Provisional cells retain that label from the sheet.
The initial resolver uses a stable preference rather than alternating invisibly between runs.
High-complexity investigation carries a requirement for independent Claude and Codex investigations.
High-complexity planning carries a separate Codex review requirement.
A missing required second seat is a coverage gap.
One fallback launch never counts as both seats.

Project leads and repository agents prefer Opus high with Sol medium as the alternate.
Team leads prefer Opus medium, preserving the sheet's trial label.
Their same-harness alternate is Opus high.
Sol medium is a proposed cross-harness alternative for team leads.
It is marked as a Studio mapping rather than a measured trial result.

Scouting uses Haiku medium, Sol high, and Opus high across increasing complexity when those harnesses are available.
The Claude low cell uses `claude-haiku-5-5`.
The Codex low cell uses `gpt-6-luna` high for code search only.
General low-complexity research uses Sol medium in that column.
The cell editor exposes the code-search restriction.
Message writing starts with Sonnet medium and Sol medium as its alternate.
This replaces the goal screen's label-based Haiku preference.
It is a proposed writing mapping rather than an evaluated message-writing result.

Test writing prefers Sol medium or high after a Claude builder.
After a Codex builder, it prefers Sonnet medium, Sonnet high, or Opus high by complexity.
A Codex-only configuration uses Luna medium or high for tests paired with a Sol builder.
The server reserves the builder selection before starting tests.
It excludes that canonical model from the test candidates.
If the builder later changes, the server checks independence again before starting it.
It requires a new test assignment when the pairing becomes invalid.
The test commit must exist before the builder starts.

Review work uses Sonnet medium for low-risk Codex work and Sonnet high for medium work.
High-complexity Codex work uses Opus high.
Claude work uses Sol medium or high according to risk.
Cursor offers `grok-4.7-medium` or `grok-4.7-high` only in eligible review cells.
It is an additional voice where the review policy requires one.
It is not a production builder or test writer in the baseline.
A senior review of Claude work requires another eligible voice alongside Sol.

Attack testing uses Codex `gpt-daybreak-blue-latest` at high effort.
There is no automatic substitute for that seat.
Verification uses Opus high after OpenAI work and Sol high after Claude work.
Daybreak never verifies its own findings.
The requested Daybreak alias and its observed model are recorded separately.

Antigravity receives an explicit unsupported entry for every baseline row.
The supplied evaluation does not establish a pick for it.
Its connected column says “No evaluated default”.
The user may choose a reported model with known identity and supported effort.
That choice is marked “Custom, not evaluated”.
Other unsupported harnesses follow the same rule when Studio gains their execution support.

## The versioned file and validation rules

The file has `schema_version`, `catalog_version`, `published_on`, and `policy_version`.
It has a model identity table and a list of cells.
A model identity records its canonical model, vendor, harness identifier, and supported effort encoding.
Aliases resolve to the same canonical identity for independence checks.
Unknown identities cannot satisfy a different-model or different-vendor requirement.

Each cell is keyed by `harness`, `work_kind`, `work_area`, and `complexity`.
A cell contains a primary choice and an alternate choice.
A choice contains `harness`, `model_id`, and `effort_id`.
The alternate may name another harness.
A null alternate requires a reason.
An unsupported cell has no primary and a reason.
Each cell also carries its preference rank, eligibility constraints, provisional status, and evidence references.
Evidence references contain public-safe source identifiers and section names.
They never contain raw private ledger text.
A later verified ledger import adds grade references and the approval date.

For example, the low contracts cell for Claude has Sonnet medium as primary and Codex Sol medium as alternate.
The equivalent Codex cell has Sol medium as primary and Claude Sonnet medium as alternate.
The row's preferred harness is Claude.
This separates the model within a column from the harness selected for the task.

Validation rejects duplicate keys and unknown work classifications.
It rejects automatic model selection and unresolvable model identifiers.
It rejects fast modes and fast model variants.
It rejects efforts above high.
Cursor's effort must agree with its exact model slug.
A model with no separately configurable effort needs an explicit fixed-effort capability mapping.
An empty effort list alone does not prove a suitable effort.

Haiku cannot write production code or tests.
Luna cannot write production code.
Neither is a reviewer.
Fable receives no routine cell.
The sheet's summary contradicts its explicit Haiku test prohibition.
This design keeps the prohibition until the owner resolves the conflict.
The older research report's extra-high effort recommendations do not override the later ceiling.

Test writing must use a different canonical model from the reserved builder.
Different vendors are preferred.
Post-build review must use a non-author vendor unless the user grants a scoped exception.
A lack of candidates is not a review pass.
Reviewers return findings rather than edits.
Review inputs omit author and harness attribution.
Grok cannot disprove an adjudicated finding without the independent checking required by the review policy.
These workflow constraints remain enforced outside the model picker as well.

Normal cell edits obey all hard validation rules.
A one-task exception needs a separate user grant naming the rule being waived.
A model override by itself does not waive a rule.
This release does not offer exceptions to the no-fast rule or the Haiku prohibition.

## Capability checks and fallback behavior

The matrix has one column per connected harness, not one per account.
It uses the readiness semantics of Agents.
A harness with no sign-in has no column.
A temporary description failure preserves a known connected column with an unavailable state.
Removing the sign-in hides the column but preserves its saved settings.

Availability is evaluated for a concrete machine and sign-in combination.
The screen lets the user choose a machine when several are connected.
It labels cells available on only some machines.
A union of model names from several machines is never treated as proof that one machine supports the whole choice.
The launch resolver rechecks the actual destination and selected account.

A shipped primary is used only when the harness reports its model and effort.
If it is missing, the resolver tries the declared alternate after checking role constraints.
An alternate in another harness is shown as an alternate route to that column.
The original cell remains unavailable for its own harness.
It does not display a Codex model under a Claude heading.
The row summary shows the effective route and its reason.
For example, it can say “Using Codex because Claude does not report the shipped model.”

No candidate falls back to the first model in a description, an adapter default, or a sign-in default.
A truncated description does not prove that an omitted model was removed.
The cell shows “Model availability is incomplete” and offers Refresh.
After a complete refresh, the normal alternate rule applies.
If no eligible candidate exists, the row says “No compatible model”.
Studio refuses that kind of launch with a structured reason.

A user-pinned model that disappears stays saved as a pin.
The screen offers the evaluated alternate for acceptance.
The server does not silently replace that pin.
Shipped choices may use their declared alternate automatically.
Each such launch records the reason and displays it in the thread.
Usage limits may select only a saved eligible alternate.
Account changes never introduce a new billing method.
A restart of an existing session keeps its original resolved choice.
A new choice requires a new start record.

## Service settings and later list updates

`ServiceSettings` gains `model_defaults` as the authoritative configuration.
It stores sparse cell overrides and per-row harness preferences.
It also records the last acknowledged catalog version.
Each override records the cell key, selected choice, user identity, edit time, and catalog version seen at edit time.
Deleting an override means “Use Studio default”.
A user explicitly pinning the current shipped choice remains a pin even when the values match today.

The effective order is a valid one-task user grant, a user cell override, and the shipped cell.
Eligibility and capability checks apply afterward.
A catalog update replaces only the shipped layer.
It never overwrites a pin.
The screen marks differing pins as “Custom”.
It marks an equal pin as “Pinned”.
It shows changed inherited cells in a “Studio defaults updated” summary.
Running sessions retain their recorded selections.
New launches use the active catalog version.
A retired pin becomes unavailable rather than being deleted.

Saving the matrix is one atomic service-settings transaction.
It uses a base revision and an idempotency key.
A concurrent edit returns a conflict with the current revision.
The screen retains the draft and asks the user to reconcile the changed cells.
It never resubmits a stale whole settings object over another edit.

Migration copies an existing `git_messages` value into the message row as a user pin.
An existing user-selected lead model becomes a pin in the lead row.
Generic harness defaults become pins only for matching legacy role rows.
Ambiguous legacy project overrides are retained as migration records for user review.
They do not silently outrank the new service defaults.
The old model-table store becomes read-only after migration.
`git_messages` becomes a derived compatibility view of the resolved message row.
Old setters must not create a second source of truth.
No existing running session is migrated to another model.

## Contract changes and server enforcement

The contract change starts in `src/contracts/proto/`.
Existing enum numbers and field numbers are not reused.
New fields are additive during the transition.
Unsupported old clients receive a capability refusal rather than permission to bypass selection.

| Contract surface | Proposed change |
|---|---|
| Shared model messages | Add `WorkKind`, `WorkArea`, `ModelComplexity`, `ModelCellKey`, `ModelPick`, `ModelCellOverride`, `ModelDefaults`, and `ResolvedModelSelection`. |
| `ServiceSettings` | Add `model_defaults` and the catalog acknowledgement. Keep `first_run_done` unchanged. |
| `HarnessSettingsService` | Add `WatchModelMatrix` for effective cells, shipped cells, overrides, availability, constraints, reasons, and revisions. Add `SaveModelDefaults` for an atomic sparse patch with reset operations. |
| Legacy model calls | Deprecate `SaveModelRow`, `ApproveModelRow`, and `RefuseModelRow` as writers after migration. Keep `WatchModels` as a compatibility projection where possible. |
| `StartWorkerRequest` | Add the work kind, area, complexity reason, subject task reference, and optional override-grant identifier. Stop accepting unconstrained model, effort, harness, and fallback fields from leads. |
| `StartWorkerResult` | Add the resolved selection with its catalog version, settings revision, source, fallback reason, and grant reference. |
| Project and repository creation | Route new project leads and repository agents through their corresponding fixed rows. Explicit website selections become scoped user choices. |
| `ProposeModelsRequest` | Remove it from the ordinary lead tool set. Reject legacy unsolicited proposals. Evaluation suggestions remain inert until a user saves them. |
| User override calls | Add `GrantModelOverride` and `RevokeModelOverride` to an authenticated website service. Store the task scope, user message reference, exact choice, optional named rule exception, expiry, and consumption state. |
| Link `StartAgent` | Carry the concrete model and effort plus the selection record identifier. The client never resolves service defaults. |
| Harness descriptions | Add complete capability status and fixed-effort metadata where the adapter can verify them. Add observed model and effort reporting for starts where available. |

`WatchModelMatrix` accepts a destination-machine filter.
Its snapshot identifies the catalog and service-settings revisions used for resolution.
Both the real server and sample server implement the same messages.
A preview never creates an agent.
A save revalidates capabilities against the latest known description.
A launch revalidates them again before persisting the start command.

A user message reference alone is not proof of authorization.
The website creates a grant when the user confirms the exact override in the conversation.
The confirmation may accompany the user's initial structured request.
The grant references a real user-authored message in that project.
A lead cannot create a grant through its tool credentials.
The server verifies the grant's project, task, choice, expiry, and revocation state.
It atomically consumes a one-start grant with the start command.
A retry with the same request key returns the original result.
A fabricated reference, an agent-authored message, or an unrelated user message cannot authorize the start.

The thread shows “User-requested model override” with the source message and the resolved choice.
A message in a prompt claiming permission does not bypass this check.
The normal lead tool schema exposes only work classification and an optional grant identifier.
The server also rejects forbidden legacy fields so a hand-crafted tool call cannot bypass the schema.

The server resolves the harness from the row's ordered preferences among eligible connected harnesses.
It then resolves the model and effort within that harness.
For tests and reviews it checks the recorded subject model before selection.
The selection, task claim, and start command are committed together.
`signInModel` and generic harness defaults no longer fill missing choices for these starts.
Sign-ins still choose credentials.
They do not choose models.
The same resolver serves worker starts, new leads, repository agents, and message generation.
The goal screen no longer reads or writes `gitModels`.

The launch record stores requested and observed choices separately.
An unknown observed model is labelled unknown.
A reported mismatch blocks counting the run as an independent review or an evaluated result.
The server exposes the mismatch in the thread.
It does not relabel a successful process start as proof that the requested model ran.

## The Models screen

The title is “Choose models for each kind of work”.
The introduction is “Studio chooses an agent, model, and effort from these defaults when work starts. You can change them here or later in Settings.”
A short note says “Based on Studio's model evaluation”.
A details action opens the catalog version, evidence labels, and selection reasons.

At desk width, the guided step list stays on the left.
The content uses a table with a sticky work-name column and one column per connected harness.
A row group separates leads, building, checking, and writing.
Each complexity-bearing row expands to Low, Medium, and High subrows.
Medium is initially visible, with a labelled control to show all levels.
Fixed rows show “One setting”.
The row summary marks the preferred harness with text as well as an icon.

Each cell shows the model name on the first line and effort on the second.
It also shows Custom, Pinned, Provisional, Unavailable, or Using alternate when applicable.
Selecting the cell opens a labelled editor for model, effort, and eligible alternate.
A separate row control changes the preferred harness order.
The editor explains excluded choices rather than offering choices that will fail silently.
“Use Studio default” removes the pin.
“Reset all” requires confirmation only when the draft contains user choices.

Below 720 pixels, each work row becomes an expandable card.
The card contains a complexity selector and stacked harness entries.
Each entry repeats the harness name, model, effort, and state.
The same data and edits back both layouts.
No horizontal table scrolling is required on a phone.
Controls have visible keyboard focus and touch targets of at least 44 pixels.
Labels identify the work, complexity, and harness for assistive technology.
Status is never conveyed by colour alone.
Long model names wrap without clipping.

The footer has Back and “Save and continue”.
Back returns to Agents while retaining the draft within the current setup session.
Saving succeeds before navigation to Repositories.
Repositories returns to Models through its Back action.
Refreshing reloads saved values.
The screen warns before abandoning unsaved edits.
The sample flow includes the same Models step.

With no connected agents, the text is “Connect an agent to choose its models. You can still add repositories now.”
The actions are “Back to Agents” and “Continue without models”.
This does not block cloning.
With incomplete capabilities, the affected column says “Checking available models”.
With a failed read, it says “Could not load models” and offers Retry.
With an unavailable work row, it names the reason and offers an alternate or a return to Agents.
The user may continue with unavailable rows after acknowledging that those kinds of work cannot start.
Invalid edited cells cannot be saved.
A failed save retains every draft edit and offers Retry.
A disconnected session cannot save into a newly connected server.

Settings gains a Models section with this same component.
Its primary action is Save changes.
Its secondary action is Discard changes.
It shows the catalog update summary and the same unavailable cells.
The first-project goal screen asks only for the goal and its existing non-model options.
Message generation uses the shared message row for both commits and pull requests.

## Tests that prove the design

Unit tests validate the catalog schema and every populated cell.
They cover duplicate keys, aliases, unsupported cells, alternates, forbidden fast modes, and the effort ceiling.
They prove that no production or test cell admits Haiku.
They prove that Luna is admitted only to its eligible uses.
They cover fixed efforts and Cursor effort encoding.
They compare the expected sheet-derived seed table with the shipped catalog.

Resolver tests cover every role and work area at every supported complexity.
They cover missing primaries, complete and truncated descriptions, cross-harness alternates, and absent sign-ins.
They prove that a missing user pin never silently changes.
They cover different capabilities on two machines and two accounts.
They cover usage-limited choices and no-candidate refusals.
They prove that adapter and sign-in defaults cannot override the selection.
They cover model aliases in builder-test independence checks.
They cover a builder change after tests and non-author review constraints.

Server tests prove atomic saves, revision conflicts, reset semantics, and catalog upgrades that preserve pins.
They cover migration of message choices and rejection of stale legacy writers.
They exercise worker, project-lead, repository-agent, and message-generation paths.
They prove that a lead cannot pin a model through old fields or model proposals.
They reject fabricated, cross-project, expired, revoked, and replayed grants.
They verify that retries return one start and one consumed grant.
They verify that the thread records the source message and fallback reason.
They verify that observed-model mismatches do not count as independent evaluation.

Browser tests run the full path through Agents, Models, Repositories, Done, and the goal screen.
They run at desk width and at a 390-pixel phone width.
They verify that the goal screen has no message-model picker.
They edit a complexity cell and a preferred harness, then verify persistence in Settings.
They cover no sign-ins, an unsupported Antigravity cell, a removed model, a failed save, a conflict, and a catalog update.
They cover keyboard navigation, focus restoration, wrapping, and announced errors.
The same essential walk runs against the sample server and the Go server with fake harness descriptions.
No browser test requires a paid model launch.

## Telemetry is later work

This release contains no telemetry uploader.
It does not send session reports, ledger rows, or model choices for research.
The shipped list comes only from the existing evaluation inputs.

Later, a session outcome or a recorded mistake may produce a local draft note.
Drafting is opt-in.
Each note is shown before sending.
The user can edit, discard, or send that individual note.
There is no blanket consent to send future notes.
Nothing is sent by default.

A note contains only an allowed work classification, model identity, effort, coarse outcome, and a short anonymised lesson.
It contains no code, paths, names, prompts, transcripts, credentials, or repository identifiers.
Filtering runs before the preview and again before sending.
The preview shows the exact payload to be sent.
A user edit cannot bypass that filter.
A failed send does not authorize an unseen replacement payload.
Received notes inform reviewed catalog changes rather than changing anyone's defaults immediately.
Retention, deletion, and aggregation rules need their own design before this feature ships.

## Open questions and recommendations

1. Should repository agents share the orchestrator's model default? The recommendation is Opus high with Sol medium as the alternate because the repository agent coordinates work projects.
2. Should a team lead preserve the sheet's Opus medium trial? The recommendation is to keep it visibly provisional and avoid importing the advisor experiment into this release.
3. Should commit and pull request messages keep the old Haiku preference? The recommendation is Sonnet medium with Sol medium as alternate until message-writing evaluation supports a cheaper default.
4. How should Antigravity enter the evaluated list? The recommendation is to allow clearly marked user choices now and require an evaluation before adding a shipped default.
5. Where will the verified ledger export come from? The recommendation is a public-safe export of the existing rubric and approved cell evidence, with no raw session content.
6. Does Haiku's test exception supersede its explicit prohibition? The recommendation is to retain the prohibition because the supplied sheet contradicts itself.
7. Should provisional builder cells alternate automatically? The recommendation is stable defaults now and explicit evaluated trials later, so a user's preview predicts the launch.

These questions do not change the six owner decisions recorded at the start.
Implementation should begin with the contract and the shared resolver.
The matrix should follow once it can display the server's actual resolution.
