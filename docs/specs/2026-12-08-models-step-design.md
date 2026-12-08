# Models in the guided first run and the shipped model list

This design adds Models between Agents and Repositories in the guided first run.
It makes the service's model defaults visible before Studio starts work.
It replaces unrestricted model choices by a lead with choices resolved by the server.
This is a design specification, not an implementation report.

## The owner's decisions on 2026-12-08

The owner decided on 2026-12-08 that the first run has this order: path, Agents, Models, Repositories, Done.
The path is the welcome choice of where Studio runs.
The first project's goal screen still opens from Done.

The owner decided on 2026-12-08 that Models is a matrix.
Its rows are kinds of work.
Its columns are the agents connected in Agents.
Each cell shows the model and effort for that work with that agent.
The person can change each default.
The defaults belong to service settings.

The owner decided on 2026-12-08 that the model for commit and pull request messages belongs in Models.
The first project's goal screen no longer asks for it.

The owner decided on 2026-12-08 that a lead requests an agent by kind of work.
The lead supplies complexity where that kind of work has a complexity axis.
Studio chooses the harness, model and effort from the saved defaults.
An override by a lead requires an instruction from the user in the conversation.
The override must record that instruction.

The owner decided on 2026-12-08 that the shipped list comes from Studio's model evaluation.
The initial list uses the owner's existing model sheet and model ledger.
The earlier decision of 2026-11-11 already places model evaluation in Studio.
That decision gives each user an editable copy of the default model selection ledger.

The owner decided on 2026-12-08 that telemetry is later work.
The initial list uses only the existing evaluation.
Later, Studio may draft an anonymised note about a session's result or mistakes.
The user must read each note before deciding whether to send it.
Nothing is sent by default.
No sent note may contain code, paths or names.

The remaining choices in this document are design recommendations.
They are not additional decisions attributed to the owner.

## What the source establishes

The following observations are by reading the named source at base commit `d8fa7d55`.
They describe the starting implementation.

| Source | What it establishes |
|---|---|
| [The guided first-run design](2026-12-07-guided-onboarding-design.md), under "The screens". | The guided frame has Agents, Repositories and Done after the welcome. |
| [The first-run screen](../../src/frontend/src/screens/auth.tsx), in `ServerFirstRun` and `gitModels`. | The goal screen offers a model for Git messages and saves it when the project opens. |
| [The Agents screen](../../src/frontend/src/screens/agents-step.tsx), in `serverAgents`. | Readiness includes usable server sign-ins and descriptions that report a local sign-in. |
| [The agent contract](../../src/contracts/proto/lgtm/v1/agents.proto), in `AgentRole`, `HarnessChoice`, `HarnessDescription` and `HarnessModel`. | The server has six concrete agent roles and a model inventory for each machine and harness. |
| [The tool contract](../../src/contracts/proto/lgtm/link/v1/tools.proto), in `StartWorkerRequest` and `StartProjectRequest`. | A lead can currently name a harness, model and effort directly. |
| [Worker selection](../../src/server/internal/agents/workers.go), in `StartWorker` and `launchOn`. | Worker selection uses the registry and usage readings before it queues `StartAgent`. |
| [Sign-in defaults](../../src/server/internal/agents/sign_ins.go), in `signInModel`. | A sign-in's default model can fill an omitted model today. |
| [The registry](../../src/server/internal/teams/selection/registry.json). | The existing file uses aliases, efforts above high, and model identities that differ from the evaluation sheet. |
| [The model settings contract](../../src/contracts/proto/lgtm/v1/harness_settings.proto). | There are global and project model rows, including proposals made by leads. |
| [The service settings contract](../../src/contracts/proto/lgtm/v1/settings.proto). | `ServiceSettings` already owns `git_messages` and `first_run_done`. |
| [The feature record](../features.md), near "model evaluation leaves the owner's private toolkit". | Studio is to ship the default selection ledger that users can update. |
| [The build-loop design](2026-11-05-build-loop-design.md), under "Evaluation rounds and the model ledger". | Independent reviews and later corrections provide the evidence for grades. |

The external inputs were read without changing them.
They are the owner's model sheet, its adjacent role map, the model-selection research report dated 2026-10-16, and the model ledger's format and Studio run record.
The ledger's Studio run record starts on 2026-11-14.
These are historical evaluation inputs, not proof of present model availability.
This design does not re-run their external benchmarks.

The model sheet incorporates corrections made after the research report.
Its effort ceiling supersedes the report's earlier recommendations above high.
Its test-writer rule allows GPT-6 Luna to write tests.
Its explicit rule forbids Haiku from writing tests.
One later summary row in the sheet contradicts that Haiku rule.
The initial list follows the explicit prohibition.
The disagreement remains visible in the evidence notes.

The ledger contains unreviewed work and incomplete model settings.
Such rows remain ungraded evidence.
They do not establish a new default.
In particular, the existing registry's newer Codex identifier does not establish that the evaluated Sol model has been replaced by an equivalent model.

## The rows and their work areas

Use seven row groups in the first release.
An expanded group exposes every default that it contains.
Collapsing a group never changes its settings.

| Row group | Contract mapping | Model-sheet mapping | Complexity axis |
|---|---|---|---|
| Repository agent. | `AGENT_ROLE_REPOSITORY_AGENT`. | The manager's coordination seat. | There is no complexity axis. |
| Project lead. | `AGENT_ROLE_PROJECT_LEAD`. | The manager's coordination seat. | There is no complexity axis. |
| Team lead. | `AGENT_ROLE_TEAM_LEAD`. | The area-lead seat. | There is no complexity axis in this release. |
| Building and specialist work. | `AGENT_ROLE_BUILDER`. | Each of the nine work areas below. | Each area has low, medium and high. |
| Writing tests. | `AGENT_ROLE_TEST_WRITER`. | The test-writer rule for the associated build. | The associated build supplies low, medium or high. |
| Reviewing work. | `AGENT_ROLE_REVIEWER`. | The plan-review and post-build reviewer rules. | The subject supplies low, medium or high. |
| Commit and pull request messages. | The non-agent use `git_messages`. | A bounded writing task, derived from `docs-research`. | There is no complexity axis. |

`AGENT_ROLE_UNSPECIFIED` is not a selectable kind of work.
It is rejected at a new start.
The three coordination rows remain separate even when they share a shipped model.
Changing the team lead therefore does not change the project lead.

The Building and specialist work group expands into these areas.
The stored area identifiers match the sheet.

| Area | Text in the matrix | Boundary |
|---|---|---|
| `contracts`. | Contracts. | This includes Protocol Buffers and other interface schemas. |
| `backend`. | Server logic. | This includes queries and application logic. |
| `migrations`. | Database migrations. | This includes schema changes and data moves. |
| `mobile-ui`. | Website and mobile screens. | This uses the sheet's screen work area for the website too. |
| `native-ios`. | Native Apple apps. | This includes Swift and shared extension state. |
| `debugging`. | Investigating a fault. | This finds a cause before a separate fixing task. |
| `infra`. | Infrastructure. | This includes deployment, jobs and secrets wiring. |
| `planning`. | Plans and architecture. | This produces a plan or a task split. |
| `docs-research`. | Documentation and research. | This includes cited research and source inspection. |

The current worker contract has no distinct scout or researcher role.
Do not add either agent role just for this screen.
A documentation, planning or investigation assignment uses the existing builder role with its specific work area.
Here, builder describes the existing worker slot rather than permission to edit production code.
A research assignment still receives its declared reading and writing boundaries.
The first release uses the sheet's writer choices for `docs-research`.
It does not automatically choose the cheaper scout seat for an assignment that might write code.
A distinct read-only scout with Haiku or Luna is later work.

A task gets the area of its riskiest changed surface.
A plan must explain its complexity in one sentence.
Low means a mechanical task with an obvious acceptance check.
Medium means an established approach across a few files.
High includes a new design, an unknown cause, or changes to identity, money, deletion or concurrency.
An uncertain classification moves up one level.
The plan should split a high task when smaller tasks have independent acceptance checks.

The test-writer and reviewer rows keep the subject's area in the launch record.
They share defaults across areas because the sheet's rules depend on the subject and complexity instead.
Their stored keys use `work_area = any`.
The fixed rows use `work_area = none` and `complexity = none`.
There are 37 concrete matrix rows per connected harness after every group is expanded.

## The initial choices from the evaluation

The labels below are shorthand within this section.
Opus means `claude-opus-5-5`.
Sonnet means `claude-sonnet-5-5`.
Haiku means `claude-haiku-5-5`.
Sol means `gpt-6.1-sol`.
Luna means `gpt-6-luna`.
Each word after a model is its explicit effort.

This table gives each builder area's choices within Claude Code and Codex.
The preferred harness comes from the sheet's main pick.
The other harness supplies the sheet's alternate.

| Work area | Claude Code, low / medium / high | Codex, low / medium / high | Preferred harness, low / medium / high |
|---|---|---|---|
| Contracts. | Sonnet medium / Sonnet high / Opus high. | Sol medium / Sol high / Sol high. | Claude Code / Codex / Claude Code. |
| Server logic. | Sonnet medium / Sonnet high / Opus high. | Sol medium / Sol high / Sol high. | Codex / Codex / Codex, provisionally. |
| Database migrations. | Sonnet medium / Sonnet high / Opus high. | Sol medium / Sol high / Sol high. | Claude Code / Codex / Claude Code. |
| Website and mobile screens. | Sonnet medium / Sonnet high / Opus high. | Sol medium / Sol high / Sol high. | Claude Code / Claude Code / Claude Code. |
| Native Apple apps. | Sonnet medium / Opus high / Opus high. | Sol medium / Sol high / Sol high. | Codex / Codex, provisionally / Claude Code. |
| Investigating a fault. | Sonnet high / Opus high / Opus high. | Sol high / Sol high / Sol high. | Codex / Claude Code / Both, independently. |
| Infrastructure. | Sonnet medium / Sonnet high / Opus high. | Sol medium / Sol high / Sol high. | Codex / Codex, provisionally / Codex, provisionally. |
| Plans and architecture. | Opus medium / Opus high / Opus high. | Sol medium / Sol high / Sol high. | Codex / Claude Code / Claude Code. |
| Documentation and research. | Sonnet medium / Sonnet high / Opus high. | Sol medium / Sol high / Sol high. | Claude Code / Claude Code / Claude Code. |

The sheet marks additional contract and migration choices as provisional.
Preserve all such marks in the list's evidence metadata.
Do not turn a provisional recommendation into a measured winner.
For a single-model cell, use the first named candidate as the initial recommendation.
Do not alternate production launches silently to run an experiment.
Alternating the provisional cells requires a separately visible evaluation run.

High-complexity debugging requires both independent investigations.
One column's model is one member of that pair.
The server must not report the pair complete after starting only one member.
With one eligible vendor, record the missing investigation and ask the user how to continue.
This screen does not create a new debugging workflow by itself.
High-complexity planning also requires a separate Sol-high review of the Opus-high plan.
The Codex cell is not merely a replacement for that review requirement.
Starting one planner cannot satisfy both seats.

The remaining rows start with these choices.

| Row | Claude Code | Codex | Routing rule |
|---|---|---|---|
| Repository agent. | Opus high. | Sol medium. | Prefer Claude Code, then Codex. |
| Project lead. | Opus high. | Sol medium. | Prefer Claude Code, then Codex. |
| Team lead. | Opus medium. | Sol medium. | Prefer Claude Code, then Codex. |
| Writing tests, low. | Sonnet medium. | Sol medium, or Luna medium under the rule below. | Prefer the other vendor from the assigned builder. |
| Writing tests, medium. | Sonnet high. | Sol high, or Luna high under the rule below. | Prefer the other vendor from the assigned builder. |
| Writing tests, high. | Opus high. | Sol high, or Luna high under the rule below. | Prefer the other vendor from the assigned builder. |
| Reviewing work, low. | Sonnet medium. | Sol medium. | Require the non-author vendor unless the user granted a scoped exception. |
| Reviewing work, medium. | Sonnet high. | Sol high. | Require the non-author vendor unless the user granted a scoped exception. |
| Reviewing work, high. | Opus high. | Sol high. | Require the non-author vendor unless the user granted a scoped exception. |
| Commit and pull request messages. | Haiku medium. | Luna high. | Prefer Claude Code, then Codex. |

The team-lead cell's local alternate is Opus high, as the sheet's area-lead fallback specifies.
Sol medium for a Codex team lead is a proposed Studio mapping from the manager's alternate.
It is not a measured result from the area-lead trial.

The Git-message choices are a provisional product recommendation derived from bounded writing and scouting evidence.
The evaluation has no separate grade for Git-message generation.
Do not present those choices as a measured result.

The test-writer cell shows both its normal choice and its conditional alternate.
When Codex supplies both build and test work, choose Luna for tests and Sol for production code.
The builder waits for the test writer's committed, clean tree.
When Claude supplies both, Sonnet may write tests for an Opus build, or Opus may write tests for a Sonnet build.
The two tasks still need separate contexts.
If both would use the same model, the test assignment is blocked until an eligible alternate is selected.
The matrix explains this condition before a task is assigned.

A low-risk focused review uses the medium-effort choices.
A whole-flow review uses the high-complexity choices even if its subject was classified lower.
The workflow's review context supplies that distinction.
The server does not let a lead bypass it by declaring a whole-flow review low complexity.
A Codex whole-flow reviewer needs an additional independent vendor under the sheet's rule.
One reviewer is never evidence that the workflow's entire review panel completed.

Cursor's supplementary review choice is `grok-4.7-high`.
The role map also permits `grok-4.7-medium`.
That permission alone does not establish an evaluated medium-effort reviewer default.
Those are never the sole whole-flow review gate.
Its builder, lead, test-writer and Git-message cells have no evaluated default.
Antigravity has no evaluated defaults in these inputs.
Its cells explicitly say so.
Do not import the existing registry's Google choices as evaluated recommendations.
Both harnesses still appear as columns when connected.
An eligible user selection can fill an unevaluated cell.
It is marked "Your choice · Not evaluated by Studio".

Cursor's choices require a proven non-fast interactive launch.
If the Agent Client Protocol (ACP) adapter reports only fast variants, the cells remain unavailable in that run mode.
The user must choose a supported run mode explicitly.
The model resolver never changes run mode or permission level as a fallback.
Daybreak's attack seat is not an ordinary reviewer default.
Adding a dedicated cybersecurity workflow remains separate work.

## The shipped file and its evidence

Replace the contents of `src/server/internal/teams/selection/registry.json` with a versioned JavaScript Object Notation (JSON) document.
Keep it embedded in the server build.
The initial release identifier is `2026-12-08.1`.
This design does not add the file change itself.

The document has the following fields.

| Field | Meaning |
|---|---|
| `schema_version`. | This is the integer format version, initially 2. |
| `list_version`. | This is the immutable release identifier. |
| `evaluated_through`. | This is the latest evidence date actually included in the release. |
| `evidence`. | These are public-safe evidence identifiers, dates, conclusions and limitations. |
| `models`. | These map canonical identities to providers, permitted uses and verified harness identifiers. |
| `harnesses`. | These hold every supported harness, including explicitly unevaluated cells. |
| `routes`. | These give the ordered harness preferences for each concrete row. |

Each harness cell has `work_kind`, `work_area` and `complexity` as its key.
Each evaluated cell has `primary` and `alternate` fields.
A choice contains `model_id`, `effort_id`, `canonical_model`, `vendor` and `evidence_ids`.
An alternate belongs to that same harness.
It may be null when the evidence supplies no eligible local alternate.
A null alternate carries a fixed explanation.
The cell also has `cross_harness_alternate`, which references another harness's cell.
That reference preserves the sheet's other-vendor alternate without pretending it is available within the original harness.
An unevaluated cell has null choices and `status = not_evaluated`.
No null choice means "let the adapter decide".

For example, the Codex medium server-logic cell has Sol high as its primary.
Its local alternate is null because the sheet does not establish another Codex production model for that cell.
Its cross-harness alternate references Claude Code's Sonnet high cell.
The low Claude Code test cell has Sonnet medium as its primary and Opus high as its conditional alternate when a Sonnet builder would conflict.
The Codex test cell has Sol as its primary and Luna as its conditional alternate for a Sol build.
Those alternates are filtered by the test-writer rule at launch.
Apart from the team-lead and test-writer alternates, initial local alternates are null unless a release cites evidence for a specific replacement.

This fragment illustrates one cell's encoding.
The complete release also contains the remaining required fields and cells.

```json
{
  "schema_version": 2,
  "list_version": "2026-12-08.1",
  "harnesses": {
    "codex": {
      "cells": [{
        "work_kind": "builder",
        "work_area": "backend",
        "complexity": "medium",
        "status": "evaluated_provisional",
        "primary": {
          "model_id": "gpt-6.1-sol",
          "effort_id": "high",
          "canonical_model": "gpt-6.1-sol",
          "vendor": "openai",
          "evidence_ids": ["sheet-backend-medium"]
        },
        "alternate": null,
        "alternate_reason": "no_evaluated_local_alternate",
        "cross_harness_alternate": {
          "harness": "claude",
          "work_kind": "builder",
          "work_area": "backend",
          "complexity": "medium"
        }
      }]
    }
  }
}
```

Identity mappings are explicit rather than inferred from similar labels.
An alias such as `opus` counts as the pinned Opus model only when the adapter reports that exact identity.
A newly advertised model is not automatically the successor of an evaluated model.
An effort encoded in a model identifier uses an explicit adapter mapping.
For example, Cursor's high slug maps to normalized high effort without adding an unsupported effort flag.
Unknown identity or vendor is shown as unknown.
It cannot satisfy a rule that requires distinct models or vendors.
Extend `HarnessModel` to report identity, provider, normalized effort and launch-tier information when the adapter can establish them.
Missing metadata does not become a positive assertion.

The shipped evidence contains sanitised selection conclusions.
It does not include private run files, transcripts, project names or source paths from the owner's toolkit.
Historical grades retain their evidence status.
Unreviewed work has no numeric grade.
Requested settings and observed settings are separate fields in evaluation records.
An unknown observed model stays unknown.

A release review checks the model sheet against ledger evidence before it changes a cell.
The release records why each changed cell moved.
The ledger's promotion, demotion and cheaper-model trials inform that review.
They do not give an evaluator permission to change a user's defaults automatically.
Future releases use Studio's own evaluation records through the same process.
No network fetch is needed to render or use the initial list.

## Validation that applies to every selection path

Apply these checks when parsing the shipped file, saving a user choice, granting an override and resolving a start or a later task assignment.
The client also checks the resolved launch policy before starting a process.

1. Every concrete key is unique.
   Unknown work kinds, invalid area combinations and unknown effort semantics are rejected.
   A complex row requires low, medium or high.
   A fixed row requires none.
2. Every routine choice uses a standard launch tier.
   Fast modes, fast model variants, fast service tiers and ultrafast service tiers are forbidden.
   The check uses adapter metadata as well as identifiers.
3. Effort is explicit and at most high.
   Extra-high, maximum and ultra effort are rejected.
   A harness that encodes effort in its model identifier must report a matching normalized effort.
   A harness with no adjustable effort reports `fixed` and its verified semantics.
   An unknown fixed effort cannot bypass the ceiling.
4. Haiku cannot write production code or tests.
   Luna cannot write production code.
   Luna may write tests.
   Neither is a reviewer or coordination default in this list.
   Fable has no routine default or persistent override.
5. A test writer cannot use the builder's canonical model, including through a different harness or alias.
   Prefer a different vendor when one is eligible.
   Do not weaken this identity rule because only one harness is connected.
6. Review selection uses the providers of the models that actually authored the subject.
   A reseller's harness name is not the author's vendor.
   A missing non-author vendor is a coverage gap unless the user granted a scoped same-vendor exception.
7. A reviewer returns findings rather than edits.
   The role instructions retain blind review and a concrete failure scenario for each finding.
   These are execution rules, not claims that a dropdown can prove review quality.
8. The selected model and effort must be reported for the target machine, sign-in and run mode.
   A successful inventory listing does not prove an account can start it.
   A start refusal remains visible and never becomes a claim that a fallback ran successfully.

The user can change any cell within these rules.
The first release does not offer exceptions to the effort ceiling or the code-writing restrictions.
A conversation grant cannot bypass those checks.
Changing those rules would require another explicit design decision.

Tests and builds need a paired assignment record before either model is fixed.
Use the existing task's `tests_task_id` relationship when present.
An unpaired test request must name the intended build assignment.
Resolve both models in one transaction and reserve their identities.
Starting the builder first therefore cannot make the test rule impossible silently.
A later builder-model change revalidates the pair before the change can apply.
An observed model change in either seat revalidates the pair under the blocking discrepancy rules below.
Existing test artifacts retain the model identity that produced them.

## Filling the matrix and resolving missing models

A connected column uses the same readiness definition as Agents.
It requires an enabled usable server sign-in or a machine description that reports a working local sign-in.
An installed harness with no sign-in has no column.
A pending sign-in is not connected yet.
There is one column per harness, rather than one column per account.

The server owns the resolved matrix projection.
The website does not merge model inventories and choose a model independently.
The default projection uses the setup machine's preferred sign-in.
On a server with several machines, an "On machine" selector chooses the inventory being previewed.
Every saved default still applies service-wide.
The editor can show availability on other machines without treating the union as availability on each machine.

For each cell, resolve in this order.

1. Use the user's saved primary and alternate if the cell is pinned.
   Otherwise use the shipped primary and alternate.
2. Filter the choices against the current description and the validation rules.
   Keep the first valid choice within that harness.
3. If the primary is missing but the alternate is valid, show the alternate as the effective choice.
   Name the unavailable primary in the explanation.
4. If neither local choice is valid, show "No available model".
   If another connected harness has the row's cross-harness alternate, name it underneath as "Studio can use Codex for this work", or the corresponding agent name.
   Do not display another harness's model as if it ran within this column.
5. Resolve the row's actual launch by its saved harness order and the valid cells.
   Skip a disconnected, incompatible or usage-limited account.
   Never connect a new account or billing path automatically.

A cell can be saved while its selected model is temporarily unavailable on another machine.
A new selection must be positively advertised in at least one usable service inventory.
The server still validates the exact target inventory at every start.
Existing unavailable pins remain editable records rather than being erased.
An unavailable user pin can use only its explicitly saved alternate within the cell.
It does not inherit a newly shipped alternate silently.
The service's visible harness order may still route the work to another connected harness.
Show that route in the row's "Studio will use" summary.

An example explanation is "Sonnet 5.5 is not reported on this machine. Using your alternate, Opus 5.5, at high effort."
If no evaluated local alternate exists, say "No evaluated replacement is available with this agent. Choose a model or connect another agent."
A description with `cut = true` does not prove that an omitted model was retired.
Show "The agent returned an incomplete model list" and offer Refresh.
Do not use an unadvertised default to work around the incomplete list.

Usage readings affect a launch, not the stored recommendation.
The preview can say that a model may wait for usage to reset.
Record the usage reason when the launch takes another cell.
The resolver rechecks inventory, settings revision and paired-task constraints under the existing start transaction.
The saved command keeps the resolved model and effort through retries.
A reconnect does not reselect a different model for the same command.

## Service settings and later list updates

Add `ModelDefaults` to `ServiceSettings`.
Store it in the existing service settings record.
It contains sparse `ModelCellOverride` records, sparse harness-route overrides and `acknowledged_list_version`.
Each override keeps its concrete key, primary, alternate, author, save time and source list version.
The author and time are assigned by the server.
The user interface never supplies them as trusted facts.
The effective order is a valid scoped user grant, an approved project override, a service override and the shipped cell.
Eligibility checks apply after that ordering.

The shipped file provides inheritance.
Do not copy every shipped cell into user overrides when Continue is pressed.
A user edit pins the entire cell's choices.
An explicit pin that equals the shipped choice still remains a pin.
Its badge says "Pinned by you".
A pin whose choices differ from the current shipped cell says "Your choice" and "Differs from Studio's list".
A fallback alone says "Using an alternate" rather than "Your choice".

Updating the server installs the new shipped list atomically.
Unpinned cells inherit the new release.
Pinned cells keep their choices, including unavailable choices.
The screen shows the old and new shipped recommendations beside a differing pin.
"Use Studio's default" deletes that cell's override.
"Use all Studio defaults" shows the affected cells before deleting the overrides and route changes.
A later acknowledgement changes no model choices.
Running agents and saved sessions keep their selected model and effort.
New defaults apply to new assignments.
Resume and explicit model changes retain their own recorded choices.

Use one harness order per concrete row for automatic routing.
The shipped order comes from the preferred harness and alternate in the seed tables.
The row's editor lets the user reorder connected harnesses.
The Git-message row uses the same mechanism to choose its one active writer.
It does not start one message-writing process for every column.
With no eligible writer, the existing manual commit and pull request message flow stays available.

Migrate existing global model rows into service overrides once.
Expand builder rows without an area into the nine areas.
Map the old `lead` row to project lead and repository agent.
Map that row to team lead too, because team leads currently use the old lead selection.
Map its medium row to the new fixed row when the three complexities differ.
Preserve every old value and its provenance in the migration audit.
Mark an invalid old value "Needs a valid choice" rather than executing it or replacing it silently.
Import existing `git_messages` as a pinned cell and preferred harness route.
Import an explicitly saved lead model and effort into the corresponding fixed lead rows.
Import a generic harness default only where it actually supplied the previous effective choice.
An unrelated harness default must not replace an already configured role row during migration.
Preserve the other service settings during this migration.
Make `git_messages` a derived compatibility view after its import.
It must not remain an independent writer of the same preference.

Existing approved project overrides remain explicit user choices at project scope.
Migrate their keys by the same rules.
They take precedence over service defaults only within that project.
They remain subject to validation.
New project-specific choices require the user through Settings or a scoped conversation grant.
The first run does not create project overrides.

The old sign-in model and harness-wide model fields no longer fill gaps for these seven kinds of work.
The resolver must produce explicit choices before it reaches `signInModel` or `ResolveStartDefaults`.
Sign-ins supply credentials and inventory, not an invisible model preference above the matrix.
Deprecate those fields as launch defaults for these uses.
Existing explicit session choices are retained.

## Contract changes start in Protocol Buffers

Introduce shared model-selection messages in `src/contracts/proto/lgtm/v1/model_defaults.proto`.
Keep the website, server and client changes on the contract boundary.
Generate the Go and TypeScript bindings after the contract review.

| Contract | Proposed change |
|---|---|
| `ModelWorkKind`. | This enum names repository agent, project lead, team lead, builder, test writer, reviewer and Git messages. |
| `ModelWorkArea`. | This enum names the nine sheet areas, none and any. |
| `ModelComplexity`. | This enum names none, low, medium and high. |
| `ModelCellKey`, `ModelSelection` and `ModelCellOverride`. | These messages represent a typed key and a cell's explicit choices. |
| `ModelDefaults` and `ModelRoute`. | These messages hold service overrides and ordered automatic routing. |
| `ServiceSettings.model_defaults`. | This adds the saved defaults without renumbering any existing field. |
| `SettingsService.WatchModelDefaults`. | This new read-only remote procedure call streams the initial resolved matrix and later changes. |
| `ResolvedModelDefaults`. | This carries list version, service revision, project revision when applicable, inventory revision, connected columns, shipped cells, pins, effective choices and fixed reason codes. |
| `SettingsService.SetModelDefaults`. | This new atomic call takes the base service revision, list version, inventory revision and a bounded batch of cell or route changes. |
| `SetServiceSettings`. | This preserves `model_defaults` when an older client omits the new message. It refuses a conflicting simultaneous legacy Git-message write. |
| `HarnessSettingsService.WatchModels`. | This becomes a compatibility projection of the same resolved defaults, including approved project overrides. |
| `SaveModelRow`, `ApproveModelRow` and `RefuseModelRow`. | These are deprecated for service edits. User-authenticated compatibility writes translate to the one settings store. Lead-originated proposals cannot become defaults. |
| `HarnessModel`. | This adds optional canonical identity, model provider, normalized effort and standard-tier capability metadata. |
| `Agent.model_selection`. | This adds the requested row and the server's durable resolution record alongside the observed model and effort. It also exposes the blocking discrepancy state and its reason. |
| `AgentService.GrantModelOverride` and `RevokeModelOverride`. | These authenticated calls create and revoke a scoped conversation grant. |

`WatchModelDefaults` accepts optional project and target-machine identifiers.
It never returns secrets.
Its snapshot and change feed follow the existing watch conventions.
Account-specific availability uses the preferred account unless the user explicitly selects another account for the preview.
The resulting account choice remains separate from a service model default.

`SetModelDefaults` requires the existing `Lgtm-Request-Key` replay rules.
It stores all edits or none.
A stale service revision returns `aborted`.
A changed list or inventory that changes the preview returns `failed_precondition` with a fresh projection.
A matching replay returns its saved result before checking mutable references.
A user sees the new effective choices before submitting again.
The ordinary settings watch publishes the new service revision in the same transaction.

The new lead request keeps `StartWorkerRequest.role` as the worker's execution role.
Add a typed `work_area`, a complexity reason and a paired build or reviewed-subject reference.
The server derives the work kind from the role.
It derives classification from the saved board task when `task_id` is present.
Add the same area and complexity metadata to task creation, task updates and task views.
A disagreement between the request and the saved task is refused.
An ad hoc worker must supply the metadata itself.
Missing complexity is invalid for a row that needs it.
Do not keep the old silent medium default for new calls.
The link keeps `WorkerComplexity` and converts it to the typed selection key on the server.
It does not need to import the website's message types.

Add an optional `user_model_grant_id` to `StartWorkerRequest` and `StartProjectRequest`.
Normal requests have no harness, model, effort or fallback order supplied by the lead.
Keep the existing selection fields deprecated during the transition.
Reserve their numbers and names when they are removed.
A new server refuses populated legacy selection fields without a valid grant.
It does not accept them as an override merely because an older client sent them.
The tool schemas stop advertising those fields to leads.

`StartProjectRequest` resolves the project-lead row.
Project complexity remains useful for project planning but does not vary the fixed lead row.
Website `CreateProject` and repository setup resolve the project-lead or repository-agent row too.
Direct choices from an authenticated user become recorded user selections.
They never become the authority for a lead's later unrelated override.
The first goal screen passes no Git-message choice.

Add a typed `ModelResolution` to the start, assignment and claim results.
It includes the concrete key, selected harness, model, effort, canonical identity, origin, list version, settings revisions and fallback reason.
Its optional grant reference explains a conversation override.
For a board task, it also identifies the task, its classification revision and its paired assignment when applicable.
Persist the same resolution with the agent start and its thread note in the command transaction.
The returned result and the command must describe the same selection.

`lgtm.link.v1.StartAgent` retains its concrete harness, model and effort fields.
Those fields are now mandatory for these new assignments.
Add a bounded launch-policy record with the resolution identifier, canonical identity, normalized effort and standard-tier requirement.
The client refuses a launch that its adapter would run on a fast tier.
The client reports the observed model and effort separately from the requested values.
A mismatch enters the blocking discrepancy state described below rather than rewriting the requested record.
The Protocol Buffers review must check command byte budgets and client capability negotiation.
An older client without launch-policy enforcement cannot receive a new policy-governed start.

## Every task assignment resolves its model again

A worker's launch resolution does not authorise its next task.
Resolve each new assignment from the saved task's current kind of work, work area and complexity.
Use the current defaults, target inventory and paired-task constraints through the same resolver as a new start.
Persist a separate assignment resolution even when the resulting selection is unchanged.
Keep the original launch resolution as history.

Apply this check at each existing reuse path.

| Path | Required check |
|---|---|
| `assignTask` in `src/server/internal/teams/tools.go`. | Resolve before `MessageWorker` can queue or deliver the new brief. `CheckAssignTask` and the board's `AssignTask` must enforce the same assignment resolution. |
| A named `ClaimTask` in `src/server/internal/board/tasks.go`. | Resolve before `hold` changes the holder or the claim result exposes the brief. |
| Automatic `ClaimTask` in the same file. | Resolve each candidate before selecting it. Skip incompatible candidates without claiming or delivering them. Return an explicit refusal if no compatible ready task remains. |

Reuse requires the worker's active launch to match the fresh resolution's harness, canonical model, normalized effort and launch tier.
Its observed settings must also agree when reported.
Unknown reported identities cannot establish compatibility.
A worker in the blocking discrepancy state cannot receive or claim another task.
If reuse is incompatible, refuse it with the required selection and require a newly resolved worker.
Do not change the running model silently or treat the old launch as an allowed fallback.

An override scoped to the previous task never carries into the next assignment.
A worker launched with that override cannot be reused for a different task, even if the fresh resolution selects the same model.
Start a new worker with the next task's defaults or a new grant scoped to that task.
A consumed grant remains usable only for replay of its original start.

Resolution, pair reservation, holder changes and brief delivery must commit together.
Check the task's classification revision and the worker's discrepancy state within that transaction.
A refused reuse must leave no new holder, reservation or queued brief.
A queued brief must still match the assignment resolution before dispatch.
A task update that changes its kind of work, area, complexity or paired subject invalidates the previous assignment resolution.
Revalidate the assignment and pair before delivering an updated brief or allowing further work to satisfy completion gates.
If the existing launch is incompatible, block that assignment until a newly resolved worker takes it.
Previously produced artifacts do not gain eligibility merely because the task's classification changed.

## Observed model discrepancies block completion

Store `model_discrepancy` as a durable blocking state of the agent's model selection, separate from its process state.
A report of a different canonical model, normalized effort or launch tier enters this state.
A reported identity that cannot be verified also blocks any assignment that requires a model or vendor distinction.
An explicitly verified alias of the resolved identity is not a model mismatch.
Apply this rule to launch reports and later progress reports, including `applyTerminalProgress` in `src/server/internal/agents/output.go` while a worker is working or idle.
An offered model in the inventory does not authorise changing the requested resolution.
Preserve the requested values, observed values and discrepancy history separately.
Show the blocking reason in the agent and assignment views.

In the transaction that records the observation, block the affected assignment and revalidate its builder and test-writer pair.
Use reported canonical identities and vendors wherever available.
An observation takes precedence over a reserved identity when checking actual model separation.
An unknown observed identity cannot prove that the pair is distinct.
Recheck each seat's eligibility for its kind of work as well as the distinct-model rule.
A mismatch blocks the affected assignment even when the two observed models remain distinct.
A conflicting or unverifiable pair blocks both assignments and invalidates the pair's reserved validity.
Do not repair the pair by silently changing the other seat's model.

Request a pause or stop of the discrepant worker through the existing process controls.
While blocked, refuse new task dispatch and task completion from that worker.
Its artifacts and success reports cannot satisfy test, build, review or dependent completion gates.
A blocked pair cannot release the builder on the strength of a test writer's clean commit.
Keep affected artifacts as evidence with their producing identities, without counting them as valid completion.
Invalidate any completion credit already recorded for the affected assignment or invalid pair.
The observation update and completion checks must serialize on the assignment and pair so that a concurrent finish cannot bypass the block.

Recovery requires a fresh validated resolution and a verified launch that matches it.
Rerun the affected work under that resolution before restoring its completion credit.
Revalidate both seats before clearing a pair's block.
A later matching report, a reconnect or an acknowledgement alone does not clear the discrepancy or validate earlier artifacts.
A user grant cannot waive the distinct-model rule or the restrictions on writing code.

## A conversation override needs user authority

A message reference alone proves where words appeared.
It does not prove that the user requested the proposed model.
Do not treat an arbitrary user-message identifier or a quote supplied by a lead as authorisation.

Add `GrantModelOverride` to the website's `AgentService`.
Only an authenticated user session can call it.
The call names an actual user thread item, the exact selection and a bounded scope.
The scope names one task or one project start.
For a project that does not exist yet, the scope names its repository and the saved creation intent.
The server issues the grant identifier and records the authorisation as a structured thread item.
The grant also has an expiry and a revocation state.
The user can revoke an unused grant from its conversation card.
For a new scoped request, the conversation card reads "Use this model for this task".
The user sees the requested harness, model and effort on the card.
The card can attach the grant to the existing message where the user requested that selection.
An explicit model control submitted with a user message can grant the choice in the same write.
Free text alone is not parsed as security authority.

A lead may point to a user's request and ask for the corresponding grant.
It cannot create a grant.
It cannot grant itself an exception through `propose_models`.
Disable that tool as a path for autonomous model changes.
An existing unapproved proposal stays inactive until a user makes a recorded selection.

At start, verify the grant's user origin, project, caller visibility, task scope and exact choice.
Reject a missing, fabricated, expired, revoked or unrelated grant.
Validate the model's availability and the hard rules again.
Consume a one-start grant atomically with its start command.
A replay returns the same command and does not consume another grant.
If the granted choice cannot run, report that failure instead of substituting another choice.

The parent thread shows a structured note such as "Using Opus 5.5 at high effort for this task, as you requested", with a link to the user message.
The worker's start shows the same reference.
The note, grant and resolution share the transaction that queues the start.
An override does not change service defaults.
The user can separately choose "Save as my default" in Settings.
A same-vendor review exception needs its own explicit scope on the grant.
It cannot be inferred from a general model preference.

## The Models screen at a desk

Reuse the guided frame and its step list.
Insert Models after Agents on every guided route, including sample data.
The page title is "Choose models for your work".
The introduction reads "Studio uses these models when it starts work. Change any choice now, or later in Settings."
Below it, show "Based on Studio's model evaluation" and the list version.
The version opens a short explanation of the evidence and its limitations.

At widths of at least 1,024 pixels, show a table beside the guided step list.
The first column contains the work label and complexity.
Each connected harness gets a named column.
Use the same agent names and ordering as Agents.
The table header stays visible while its container scrolls.
The row labels stay visible when the table needs horizontal scrolling.
Do not make the entire page scroll sideways.

Initially, show the three coordination rows, the collapsed builder group, the collapsed test and review groups, and the Git-message row.
A group summary states how many models or differing defaults it contains.
It does not show a single model as if every hidden row used it.
The builder group opens to work areas and their three complexity rows.
Provide "Expand all" and a work-label filter.
Filtering never hides an unsaved-change count.

Each cell shows the effective model on its first line.
Its second line shows the effort in full, such as "High effort".
A text badge identifies a pin, provisional recommendation, fallback or missing evaluation.
An Edit button opens a labelled editor for that exact cell.
The editor offers model, effort, alternate and "Use Studio's default".
It names why a disallowed choice cannot be selected.
The normal display does not fill every cell with dropdown controls.

The row's details show "Studio will use" with its ordered connected harnesses.
The routing editor changes the preference for that row.
It explains test and review conditions in plain language.
For example, the test row reads "The test writer uses a different model from the builder. Studio checks this when it pairs the tasks."
The Git-message row explains "This model writes commit and pull request messages. It does not change the models that build your project."

The footer has Back and one primary action.
Back returns to Agents with the local draft intact.
With no edits, "Keep defaults and continue" proceeds without creating overrides.
Save and continue saves the complete draft atomically before opening Repositories.
Models never sets `first_run_done`.
The existing completion action on Done still owns that flag.
Skipping Agents still visits Models and its empty state.
Changing agents on Back updates the columns without deleting saved defaults for an absent harness.
The Repositories step's Back action now returns to Models.

## The Models screen on a phone

Below 1,024 pixels, move the guided step list above the content.
Keep the work groups in the same order.
Each expanded work row is a card with its work and complexity as the heading.
Inside the card, show one labelled line per connected harness with model, effort and Edit.
This is the same matrix reorganised for reading width.
It is not a different collection of defaults.

At a width of 390 pixels, all labels wrap naturally.
There is no fixed-height heading around wrapping text.
The editor opens as a full-width sheet with its own scroll area.
Its Save and Cancel buttons remain reachable above the keyboard.
The main footer respects the device's safe area.
Every control has a visible focus indicator and a touch target of at least 44 pixels.
Table headers or card labels give each control its work, complexity and agent context.
Status text and icons carry meaning without colour.

## Empty states, errors and Settings

| State | Text and behaviour |
|---|---|
| No connected agents. | Show "Connect an agent to choose its models." Offer Back to Agents and Continue to Repositories. |
| Inventory is loading. | Show "Reading the models your agents offer…" Preserve the matrix's reading position. |
| A sign-in exists but its description is unavailable. | Keep its connected column with "Models are not available yet" and Refresh. Do not invent a model list. |
| No evaluated default exists. | Show "Not evaluated by Studio" and Choose a model when the inventory can support a valid user choice. |
| A primary is unavailable. | Show the effective local alternate and its reason, or the explicit unavailable state described above. |
| An agent disconnects during editing. | Preserve its draft and say "This agent disconnected. Your saved choices will remain." Disable new unverified selections. |
| All choices for a row are unavailable. | Explain that Studio cannot start that kind of work yet. Allow repository setup to continue. |
| The settings save fails. | Show "Your model choices were not saved. Try again." Keep the draft and stay on Models. |
| Another page changes the settings. | Show "Model settings changed elsewhere. Review the latest choices." Show conflicts before resubmitting the draft. |
| The session expires. | Preserve the draft only within the same server and user session context. Require sign-in before a write. |
| The shipped list cannot be read. | Keep the last valid stored projection for display when available. Disable affected new launches and show a fixed error. |

Loading failures also offer "Continue without changing models".
That action preserves settings and does not claim that unavailable work is ready.
A page-wide "Skip setup" with unsaved model edits asks whether to discard those edits.
It does not silently save them or mark them applied.

Settings has a Models page with the same matrix, editors, routing controls and reason texts.
It adds a "Changed from Studio's list" filter and the list-update comparison.
It shows saved disconnected harnesses in a separate expandable section.
The active matrix still has connected columns only.
The existing standalone Git-message model control links to this row instead of maintaining another preference.
The existing harness-wide default controls no longer compete with these model choices.
The first project's goal screen keeps its goal and run-mode controls.
It contains no Git-message field or save of `git_messages`.

## Telemetry is later work

No telemetry sender, collection endpoint or automatic upload is part of this release.
The following outline reserves the privacy boundary for a later design.

The user first opts in to drafting notes locally.
That preference does not authorise sending a note.
Studio drafts a note after an informative success, failure or session report.
The draft may name a public harness, public model, effort, work category and broad outcome.
It may describe a mistake using a constrained summary with no copied source text.

Every note is shown in full before sending.
The user can edit it, discard it or explicitly send that one note.
No note is preselected for sending.
No background retry sends an unapproved or changed payload.
No code, patches, prompts, transcript excerpts, file paths, names, secrets or identifying project metadata leave the service.
Do not attach session identifiers or hidden diagnostic attachments.
Redaction alone is not proof that a note is anonymous.
The later design must specify local validation, retention, deletion and the receiving service before enabling delivery.

Sent notes become evidence for reviewed list updates per harness.
They do not change a user's settings immediately.
They do not replace independent review evidence with a success claim made by the same model.
Unsent notes remain local and have no effect on the shipped release.

## Tests that prove the design

Implementation adds tests at the following boundaries.
These are required acceptance cases, not a claim that tests ran for this document.

### Unit tests of the list and resolver

- Parse the versioned file and reject duplicate keys, bad area combinations and unknown schemas.
- Check every seed-table cell against the evaluation mapping.
- Reject fast tiers, disguised fast variants and effort above high.
- Reject Haiku for code and tests.
- Accept Luna for tests and reject it for production code.
- Treat aliases of one model as the same identity across harnesses.
- Reject unknown identities when a model or vendor distinction is required.
- Use a reported local alternate when the primary disappears.
- Keep a missing primary's reason separate from an incomplete inventory reason.
- Refuse adapter-default fallback when neither explicit choice is eligible.
- Keep another harness's alternate out of the original column's effective model.
- Resolve the visible harness order deterministically.
- Cover conditional Codex-only tests, a same-model conflict and a later builder-model change.
- Cover the non-author review rule, whole-flow effort and a missing additional reviewer.
- Preserve pins across a shipped update and let unpinned cells inherit it.

### Server and contract tests

- Save several edits atomically and verify the service watch and matrix projection agree.
- Exercise stale settings, changed inventory, changed list version and request-key replay.
- Verify migrations preserve global choices, approved project choices and the Git-message route.
- Verify invalid legacy efforts remain visible but cannot launch.
- Verify an older settings write cannot clear the new defaults.
- Exercise worker, project, repository-agent and Git-message resolution through the same policy.
- Exercise lead assignment, named claims and automatic claims with a low-complexity worker offered a high-complexity task in another work area. Verify incompatible reuse is refused before a holder, reservation or brief is written.
- Verify compatible reuse records a fresh task resolution against current defaults and inventory. Verify automatic claiming skips an incompatible older task and takes a compatible ready task.
- Finish a task started with a scoped override, then attempt each reuse path for another task. Require a new worker even when the next task resolves to the same model. Reject reuse of the consumed grant.
- Change an assigned task's kind of work, area, complexity or paired subject before brief dispatch and before completion. Verify the old resolution cannot authorise either action without revalidation.
- Race assignment and brief dispatch with a classification update or a discrepancy report. Verify no stale resolution delivers work and no refused reuse leaves partial writes.
- Prove that sign-in defaults and harness-wide defaults cannot replace a matrix selection.
- Prove that a lead's legacy model fields and `propose_models` cannot bypass user authority.
- Reject a forged grant, an unrelated user message, a grant from another project and a consumed grant for another start.
- Verify the grant, thread note, model resolution and queued command commit together.
- Replay a granted start after settings change and return the original command.
- Simulate different inventories for two machines and two sign-ins of the same harness.
- Cover disconnected accounts, usage exhaustion, unknown providers and a fast-only Cursor adapter.
- Reject a policy-governed start on a client without the negotiated enforcement capability.
- Check generated bindings, contract compatibility and command size limits.
- Verify requested and observed model discrepancies remain distinguishable in the stored record.
- Reserve a Sol builder and a Luna test writer, then report Luna from the builder after both reservations exist. Verify the discrepancy blocks the builder, invalidates the pair and blocks both completion gates. Luna must also fail the production-code eligibility check.
- Repeat the late mismatch from the test writer, including an idle progress report and an unknown observed identity. Verify observed identities govern pair validation and a verified alias alone causes no mismatch.
- Report an eligible but different builder model that remains distinct from the test writer. Verify the builder still blocks until recovery validates a new launch.
- Race a mismatch report with task completion and test-artifact delivery. Verify neither a success report nor a clean commit supplies completion credit while blocked, and invalidate credit recorded before the report.
- Verify recovery preserves the requested and observed history, reruns affected work and revalidates the pair. A matching report or reconnect alone must not restore completion credit.

### Browser tests with sample data and the Go server

- Walk path, Agents, Models, Repositories and Done at desk and phone widths.
- Connect one agent, then two, and verify exactly those columns appear.
- Skip Agents and continue through the Models empty state to repository setup.
- Expand every group and verify all 37 concrete row keys remain editable.
- Change a model and effort, revisit Agents, then return without losing the draft.
- Save the draft, reload, and verify the same settings in Settings.
- Simulate a missing primary and verify the alternate's explanation.
- Cover an unevaluated harness and a conditional test-writer cell.
- Verify a differing pin's badge after a shipped-list update.
- Exercise save failure, concurrent edits, session expiry and an uncertain save replay.
- Verify the first project's goal screen has no Git-message picker.
- Verify the persisted Git-message route resolves one writer through the new defaults.
- Use keyboard navigation and a screen reader's labels to identify each cell editor.
- At 390 pixels, verify readable wrapping and no page-wide horizontal overflow.
- Assert that onboarding, list reads and settings writes make no telemetry request.

The real-server browser walk uses fake harness descriptions and fake sign-ins.
It requires no paid model calls.
Client adapter tests separately verify that the resolved model, effort and tier reach the launch boundary.

## Questions for the owner and recommendations

These questions do not reopen the six decisions of 2026-12-08.
They identify recommendations that need review before implementation.

1. **Should repository and project leads share the manager's Opus-high default?**
   Recommend yes for the initial list.
   Keep the two rows independent so evaluation can change them separately.
   Keep team leads at the sheet's Opus-medium default.

2. **Should the screen adapt the sheet's mobile screen area to website work?**
   Recommend the label "Website and mobile screens" with the existing `mobile-ui` key.
   Record the broader use as provisional until Studio has separate website evidence.

3. **Should provisional cells alternate models automatically?**
   Recommend no for ordinary launches.
   Use the first named candidate and display the provisional mark.
   Reserve alternation for a visible evaluation run that the user chooses.

4. **Should Antigravity and unsupported Cursor uses receive guessed defaults?**
   Recommend explicit unevaluated cells with eligible user choices.
   Gather evaluation evidence before shipping recommendations for those cells.
   Keep fast-only Cursor modes unavailable under the existing rule.

5. **Should a free-text request alone authorise a model override?**
   Recommend a structured grant attached to the user's message.
   A user can grant it while sending the message or through the task's model card.
   This makes the permission enforceable without trusting a lead's interpretation.

6. **Should the initial Git-message choices be Haiku medium and Luna high?**
   Recommend yes as clearly marked provisional defaults.
   The evaluation supports their bounded writing use but has no Git-message-specific comparison.

7. **Should the default review rule require another vendor when the old workflow merely prefers one?**
   Recommend the sheet's stricter default with a recorded user exception for one scope.
   Do not silently treat a single-vendor run as independent cross-vendor review.

8. **Should the conservative Haiku prohibition win over the sheet's conflicting summary?**
   Recommend yes.
   Haiku remains eligible for Git messages and later read-only scouting.
   It remains ineligible for tests until an explicit owner decision changes the rule.

## Implementation order

Start with the typed contract and its compatibility rules.
Then implement the versioned list, settings migration and one server resolver.
Update client launch enforcement before enabling the new start policy.
Reuse the same resolved projection in sample data, onboarding and Settings.
Finish with the browser walks and the design contract update.
Telemetry remains outside this implementation.
