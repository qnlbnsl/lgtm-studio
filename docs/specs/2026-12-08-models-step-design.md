# Models in the guided first run and the shipped model list

This design adds Models between Agents and Repositories in the guided first run.
The same page lives in Settings for later changes.
It separates a read-only evaluation Guide from the Defaults that Studio launches.
It makes the service's ranked model preferences visible before Studio starts work.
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

The second round below refines the matrix decision and supersedes conflicting recommendations in the earlier draft.
The dated first-round decisions remain recorded above.

## The owner's decisions on 2026-12-08, second round

The owner decided on 2026-12-08 that the page has two parts, Guide and Defaults.
Guide is read only.
Its rows are kinds of work.
Its columns are the harnesses the person signed in.
Each cell shows the model and effort that Studio's evaluation rates best on that harness for that work.
An unevaluated cell says "Not evaluated".
A Guide cell is not a setting.

The owner decided on 2026-12-08 that Defaults holds a ranked preference ladder for each kind of work.
Each rung names a harness, model and effort.
Studio launches the first eligible rung in order.
Its harness must be signed in on an eligible machine.
That machine must still report that model.
The sign-in must not be out of quota or blocked.
If no rung qualifies, the start fails with a clear reason.
A ladder starting with Claude Code can therefore fall to Codex when there is no Claude Code sign-in.

The owner decided on 2026-12-08 that the first run prefills ladders from detected, signed-in harnesses.
The shipped evaluation ranking supplies the order.
The owner's preferences apply on top of that ranking.
Leads start with Claude Code, Opus at medium effort, followed by the best eligible Codex rung.
The person edits only what they disagree with.

The owner decided on 2026-12-08 that Defaults has five groups: leads, builders, test writers, reviewers and small jobs.
A single kind of work can override its group.
Otherwise, it inherits the group.
Changing a group never silently overwrites an explicit override.
Repository agents, project leads and team leads can each have a work-area axis.
They inherit the leads group by default.

The owner decided on 2026-12-08 that model capability tags replace model-name permission rules.
The shipped list tags each model on each harness for the work it may do.
A profile supplies those tags for a harness added through that profile.
Validation checks tags rather than model names.
Haiku on Claude Code is an example of a messages-and-scouting model.
Codex, Cursor and other harnesses can supply their own small models under the same tags.
The existing fast-mode, effort-ceiling, distinct test-writer model and default cross-vendor review rules apply to the resolved rungs.

The owner decided on 2026-12-08 to use "Website and mobile screens" for `mobile-ui` provisionally.
Provisional candidates do not alternate automatically.
The first candidate carries a provisional mark.
Unevaluated cells have no guessed defaults.
An override requires a structured grant on the user's message or the task's model card.
Git-message defaults are Haiku medium and Luna high, provisionally.
Reviews require another vendor by default.
A review exception is recorded for its specific scope.

The owner additionally decided on 2026-12-08 that this page appears immediately after the harness connections in Agents during the guided first run.
The same Guide and Defaults page appears in Settings for later changes.

The owner additionally decided on 2026-12-08 that a project or a repository may override any group or kind-of-work ladder.
Launch resolution checks project overrides, then repository overrides, then service defaults, then the shipped ladder.
Within the chosen ladder, Studio still walks the rungs in order.
This scope order supersedes the earlier recommendation that a service work override could precede a project group override.

## The owner's decisions on 2026-12-08, third round

The owner decided on 2026-12-08, in decision 9, that persistent model overrides resolve in this order: project, repository, service default, then shipped list.
The scope takes precedence over specificity at a lower scope.
A project's group override therefore takes precedence over a repository's override for one kind of work.

The owner decided on 2026-12-08, in decision 10, that an empty or unavailable override ladder falls back to the next level.
Studio tries the repository, service default and shipped list in that order after an unusable project override.
Studio raises an attention item naming the unusable override and explaining why it could not be used.
The attention item names what ran instead.
The launch record preserves the fallback.
This decision supersedes the earlier recommendation to fail without trying lower-scope ladders.
The earlier dated decisions remain recorded above.

The remaining choices in this document are design recommendations.
They are not additional decisions attributed to the owner.

## What the source establishes

The following observations are by reading the named source at base commit `d8fa7d55`.
They describe the starting implementation.
The direct-message and Git-message transport observations were additionally checked by reading the review base at commit `2f0a6b75`.
The board-wake transport observation was checked by reading the second-review base at commit `5f4d2fb9`.

| Source | What it establishes |
|---|---|
| [The guided first-run design](2026-12-07-guided-onboarding-design.md), under "The screens". | The guided frame has Agents, Repositories and Done after the welcome. |
| [The first-run screen](../../src/client/ui/src/screens/auth.tsx), in `ServerFirstRun` and `gitModels`. | The goal screen offers a model for Git messages and saves it when the project opens. |
| [The Agents screen](../../src/client/ui/src/screens/agents-step.tsx), in `serverAgents`. | Readiness includes usable server sign-ins and descriptions that report a local sign-in. |
| [The agent contract](../../src/contracts/proto/lgtm/v1/agents.proto), in `AgentRole`, `HarnessChoice`, `HarnessDescription` and `HarnessModel`. | The server has six concrete agent roles and a model inventory for each machine and harness. |
| [The tool contract](../../src/contracts/proto/lgtm/link/v1/tools.proto), in `StartWorkerRequest` and `StartProjectRequest`. | A lead can currently name a harness, model and effort directly. |
| [Worker selection](../../src/server/internal/agents/workers.go), in `StartWorker` and `launchOn`. | Worker selection uses the registry and usage readings before it queues `StartAgent`. |
| [Direct worker messages](../../src/server/internal/teams/tools.go), in the `MessageWorker` tool case, and [message delivery](../../src/server/internal/agents/worker_tools.go), in `MessageWorker`. | The standalone tool delivers text without a board assignment or a model resolution. |
| [Board posts](../../src/server/internal/board/posts.go), in `writePost`, [wake wiring](../../src/server/internal/app/start.go), in `SetWake`, and [wake delivery](../../src/server/internal/agents/worker_tools.go), in `WakeAgent`, followed by [notice dispatch](../../src/server/internal/agents/sweep.go), in `deliverNotice`. | Posts can wake addressees and replies can wake their original author through queued notices and `deliverStored`, without calling `MessageWorker`. |
| [Git-message generation](../../src/server/internal/checkouts/git.go), in `GenerateCommitMessage`, [the machine contract](../../src/contracts/proto/lgtm/link/v1/serve.proto), in `GenerateText`, and [the client generator](../../src/runner/internal/agents/generate.go). | Git messages use `MachineCall.GenerateText` to open a separate harness session. Its reply currently carries only text. |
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

## The groups, kinds of work and work areas

Guide and Defaults use the same typed work keys.
Defaults has five groups.
Expanding or collapsing either part changes no settings.

| Defaults group | Kinds of work | Contract mapping | Classification |
|---|---|---|---|
| Leads. | Repository agent, project lead and team lead. | `AGENT_ROLE_REPOSITORY_AGENT`, `AGENT_ROLE_PROJECT_LEAD` and `AGENT_ROLE_TEAM_LEAD`. | Each can use no area or one of the nine work areas. Complexity is none. |
| Builders. | Building and specialist work. | `AGENT_ROLE_BUILDER`. | Each of the nine areas has low, medium and high complexity. |
| Test writers. | Writing tests. | `AGENT_ROLE_TEST_WRITER`. | The associated build supplies low, medium or high complexity. |
| Reviewers. | Reviewing work. | `AGENT_ROLE_REVIEWER`. | The subject supplies low, medium or high complexity. |
| Small jobs. | Commit and pull request messages. | The non-agent use `git_messages`. | Area and complexity are none. |

`AGENT_ROLE_UNSPECIFIED` is not a selectable kind of work.
It is rejected at a new start.
A lead for infrastructure and a lead for screens have distinct concrete work keys.
Both inherit Leads until an explicit override is saved for that kind of work.
The three lead roles remain distinct even when their defaults agree.
A work-area override on a team lead does not change the project lead or repository agent.
An unclassified lead uses `work_area = none`.
An area-specific lead inherits the same Leads ladder when it has no override.
The first release has no evaluated area-specific lead winners.
Those Guide cells say "Not evaluated" instead of presenting inheritance as new evidence.

The stored area identifiers match the sheet.

| Area | Text in Guide and Defaults | Boundary |
|---|---|---|
| `contracts`. | Contracts. | This includes Protocol Buffers and other interface schemas. |
| `backend`. | Server logic. | This includes queries and application logic. |
| `migrations`. | Database migrations. | This includes schema changes and data moves. |
| `mobile-ui`. | Website and mobile screens. | The website mapping is provisional until separate evaluation exists. |
| `native-ios`. | Native Apple apps. | This includes Swift and shared extension state. |
| `debugging`. | Investigating a fault. | This finds a cause before a separate fixing task. |
| `infra`. | Infrastructure. | This includes deployment, jobs and secrets wiring. |
| `planning`. | Plans and architecture. | This produces a plan or a task split. |
| `docs-research`. | Documentation and research. | This includes cited research and source inspection. |

A group can need different evaluated choices for different areas and complexities.
Represent its default as concrete ladders in classification slots.
Leads has one shared slot, with area any and complexity none.
Builders has 27 slots, one for each area and complexity.
Test writers and Reviewers each have three slots, with area any.
Small jobs has one slot, with area and complexity none.
Each slot contains an ordered list of concrete harness, model and effort rungs.
No saved rung is an instruction to let an adapter choose a model.
A group editor can apply the same ladder across its slots or edit an individual slot.
A group-wide edit updates the inherited slots in that group at the scope being edited.
It preserves every explicit work-kind override stored at that same scope.
Project and repository scopes can override any of the five groups or any concrete work key.
This representation is a design recommendation for expressing the owner's group rule without losing the evaluation's classification differences.

A concrete work override replaces the entire inherited ladder for its exact key within its scope.
It is never merged rung by rung with its group or a lower scope.
"Use group default" removes that work override at the scope being edited.
If that scope has no applicable group override, resolution continues at the next scope.
Leads can expose its three roles and their nine optional work areas progressively.
There are 37 base concrete work keys before the lead areas are expanded.
There are 64 when all 27 area-specific lead keys are included.
These are work keys, not 64 mandatory user edits.

The current worker contract has no distinct scout or researcher role.
Do not add either agent role just for this screen.
A documentation, planning or investigation assignment uses the existing builder role with its specific work area.
Here, builder describes the worker slot rather than permission to edit production code.
The assignment declares its required capabilities and reading and writing boundaries.
A read-only investigation may use a model tagged for read-only scouting.
A task that can write production code requires the writes-code tag even if its area is `docs-research`.
A lead cannot obtain code-writing permission by relabelling a task as research.
Adding a separate scout workflow remains later work.

A task gets the area of its riskiest changed surface.
A plan must explain its complexity in one sentence.
Low means a mechanical task with an obvious acceptance check.
Medium means an established approach across a few files.
High includes a new design, an unknown cause, or changes to identity, money, deletion or concurrency.
An uncertain classification moves up one level.
The plan should split a high task when smaller tasks have independent acceptance checks.

Test-writer and reviewer defaults use `work_area = any`.
Their resolutions still retain the subject's actual area.
The Git-message key uses `work_area = none` and `complexity = none`.
The Guide expands the same keys without exposing editing controls.

## The initial choices from the evaluation

The labels below are shorthand within this section.
Opus means `claude-opus-5-5`.
Sonnet means `claude-sonnet-5-5`.
Haiku means `claude-haiku-5-5`.
Sol means `gpt-6.1-sol`.
Luna means `gpt-6-luna`.
Each word after a model is its explicit effort.

This table gives the Guide's evaluated builder choices within Claude Code and Codex.
The preferred harness supplies the first prefilled rung when it is signed in.
The other harness supplies the next evaluated rung when it is signed in.
The Defaults projection applies owner preferences separately from these evaluation results.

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

The remaining Guide rows and Defaults seeds are distinguished below.

| Work | Guide on Claude Code | Guide on Codex | Defaults rule |
|---|---|---|---|
| Repository agent. | Opus high. | Sol medium. | Inherit Leads: Opus medium on Claude Code, then Sol medium on Codex. |
| Project lead. | Opus high. | Sol medium. | Inherit Leads: Opus medium on Claude Code, then Sol medium on Codex. |
| Team lead. | Opus medium. | Not evaluated. | Inherit Leads: Opus medium on Claude Code, then Sol medium on Codex. |
| Writing tests, low. | Sonnet medium. | Sol medium. | Walk the ladder and require a model distinct from the builder. |
| Writing tests, medium. | Sonnet high. | Sol high. | Walk the ladder and require a model distinct from the builder. |
| Writing tests, high. | Opus high. | Sol high. | Walk the ladder and require a model distinct from the builder. |
| Reviewing work, low. | Sonnet medium. | Sol medium. | Require the non-author vendor unless the user granted a scoped exception. |
| Reviewing work, medium. | Sonnet high. | Sol high. | Require the non-author vendor unless the user granted a scoped exception. |
| Reviewing work, high. | Opus high. | Sol high. | Require the non-author vendor unless the user granted a scoped exception. |
| Commit and pull request messages. | Not evaluated for Git messages. | Not evaluated for Git messages. | Haiku medium on Claude Code, then Luna high on Codex, provisionally. |

The sheet's area-lead fallback is Opus high.
It may appear as a lower Claude Code rung when its evidence and capability tags allow it.
The owner's shared Leads preference keeps Opus medium first.
Sol medium for a Codex team lead comes from the owner-approved Leads inheritance.
It is not a measured area-lead result.
An owner preference does not turn a Guide cell into an evaluated winner.

The owner-approved Git-message choices are provisional defaults derived from bounded writing and scouting evidence.
The evaluation has no separate grade for Git-message generation.
Do not present those choices as a measured result.

The test-writer Guide cell names its evaluated best choice.
Its detail can explain the independently evaluated alternatives.
The Codex alternatives are Luna medium for low complexity and Luna high for medium or high complexity.
Defaults includes those alternatives as additional ordered rungs.
The first eligible rung wins even when a later rung would use another vendor.
A person who prefers cross-vendor test writing expresses that preference in the ladder order.
When Codex supplies both build and test work, the identity filter skips Sol for tests after Sol is reserved for production code.
The next eligible test rung can be Luna.
The builder waits for the test writer's committed, clean tree.
When Claude supplies both, Sonnet may write tests for an Opus build, or Opus may write tests for a Sonnet build.
The two tasks still need separate contexts.
If both would use the same model, the test assignment is blocked until an eligible alternate is selected.
The Defaults ladder explains this condition before a task is assigned.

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
An eligible user selection can add a rung to Defaults for unevaluated work.
It is marked "Your choice · Not evaluated by Studio".
The corresponding Guide cell remains "Not evaluated".
The Git-message and Leads mappings above are explicit owner preferences, not guessed evaluation results.
No other unevaluated work receives an invented seed.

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

The document separates evaluation facts, capability permissions and launch preferences.

| Field | Meaning |
|---|---|
| `schema_version`. | This is the integer format version, initially 2. |
| `list_version`. | This is the immutable release identifier. |
| `evaluated_through`. | This is the latest evidence date actually included in the release. |
| `evidence`. | These are public-safe evidence identifiers, dates, conclusions and limitations. |
| `models`. | These map canonical identities to vendors and verified aliases. |
| `harness_models`. | These give each harness/model pair its launch identifiers, supported efforts, tiers, capability tags and tag provenance. |
| `guide`. | These contain one evaluated best choice or an explicit not-evaluated status for each harness and work key. |
| `rankings`. | These contain ordered evaluated candidates for each classification, with evidence and provisional marks. |
| `group_defaults`. | These define group membership and the concrete ladder seeds for each classification slot. |
| `owner_preferences`. | These record the dated Leads and Git-message preferences applied over the evaluation ranking. |

A Guide cell key contains `harness`, `work_kind`, `work_area` and `complexity`.
An evaluated cell has a `best` choice and its evidence status.
Its detail may reference further ranked candidates without displaying them as joint winners.
An unevaluated cell has `best = null` and `status = not_evaluated`.
A null choice never means "let the adapter decide".

A rung contains a stable identifier, harness, launch model identifier, canonical model, effort, evidence references and origin.
Its vendor and capability permissions come from the corresponding harness-model metadata.
Do not trust a saved rung to assert its own vendor or capabilities.
The origin distinguishes evaluation ranking, owner preference, profile data and an explicit user edit.
A provisional mark survives copying a candidate into a seed or saved ladder.
An additional model on the same harness is an ordinary later rung.
A model on another harness is also an ordinary later rung.
There are no cell-local primary/alternate fields or separate cross-harness routing order.

This fragment illustrates the separation.
The complete release also contains the remaining required fields and classifications.

```json
{
  "schema_version": 2,
  "list_version": "2026-12-08.1",
  "models": [{
    "canonical_model": "gpt-6.1-sol",
    "vendor": "openai"
  }],
  "harness_models": [{
    "harness": "codex",
    "model_id": "gpt-6.1-sol",
    "canonical_model": "gpt-6.1-sol",
    "efforts": ["medium", "high"],
    "launch_tiers": ["standard"],
    "capability_tags": ["writes_code", "writes_tests", "writes_messages", "read_only_scouting", "coordinates", "reviews"],
    "tag_source": "shipped"
  }],
  "guide": [{
    "harness": "codex",
    "work_kind": "builder",
    "work_area": "backend",
    "complexity": "medium",
    "status": "evaluated_provisional",
    "best": {
      "model_id": "gpt-6.1-sol",
      "effort_id": "high",
      "evidence_ids": ["sheet-backend-medium"]
    }
  }],
  "group_defaults": [{
    "group": "builders",
    "work_area": "backend",
    "complexity": "medium",
    "rungs": [{
      "rung_id": "backend-medium-codex-sol",
      "harness": "codex",
      "model_id": "gpt-6.1-sol",
      "canonical_model": "gpt-6.1-sol",
      "effort_id": "high",
      "origin": "evaluation",
      "provisional": true,
      "evidence_ids": ["sheet-backend-medium"]
    }]
  }]
}
```

The fragment omits Claude Code's later Sonnet-high rung for brevity.
The complete seed preserves that evaluated fallback.
Test-writer rankings include the independently evidenced alternatives needed for model separation.
The group seed records their order rather than a hard-coded branch for a model name.

Capability tags are positive permissions for a model on a particular harness.
The initial vocabulary is `writes_code`, `writes_tests`, `writes_messages`, `read_only_scouting`, `coordinates` and `reviews`.
A missing required tag means ineligible.
Unknown tags cannot confer a permission.
Haiku's initial Claude Code entry has messages and scouting permissions without code or test permissions.
Luna's initial Codex entry can include tests, messages and scouting without code permission.
These are data entries, not branches in validation code.
Other small models use the same vocabulary.
A new model has no permission merely because its name resembles one of these examples.

A user-approved harness profile supplies per-model tags, canonical identity mappings and their provenance.
The profile schema uses the same vocabulary and effort and tier semantics.
The server validates the profile before accepting its metadata.
Untrusted runtime output cannot grant new capabilities.
Runtime inventory establishes availability rather than extending the approved tags.
For a model on a shipped harness, the shipped metadata remains authoritative unless a separately approved profile explicitly governs that harness.
Unknown identities and incomplete tag metadata cannot satisfy a required permission.
Profiles provide no evaluation grade unless they reference accepted evaluation evidence.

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

A release review checks the model sheet against ledger evidence before it changes a Guide result, capability tag or ranking.
The release records why each changed entry moved.
The ledger's promotion, demotion and cheaper-model trials inform that review.
They do not give an evaluator permission to change a user's explicit defaults automatically.
Future releases use Studio's own evaluation records through the same process.
No network fetch is needed to render or use the initial list.

## Validation that applies to every selection path

Apply these checks when parsing the shipped file, saving a user choice, granting an override and resolving a start or a later task assignment.
The client also checks the resolved launch policy before starting a process.

1. Every Guide key is unique.
   Group classification slots and explicit work overrides are unique within their storage scope.
   Validate that the project and repository identifiers belong to the requested launch context.
   Only an authenticated user authorised to change the target scope can save its ladders.
   Unknown work kinds, invalid area combinations and unknown effort semantics are rejected.
   A complex row requires low, medium or high.
   A lead or small-job row requires complexity none.
   A ladder has a bounded number of uniquely identified rungs in a stable order.
   Reject duplicate harness/model/effort rungs and dangling model metadata references.
2. Every routine choice uses a standard launch tier.
   Fast modes, fast model variants, fast service tiers and ultrafast service tiers are forbidden.
   The check uses adapter metadata as well as identifiers.
3. Effort is explicit and at most high.
   Extra-high, maximum and ultra effort are rejected.
   A harness that encodes effort in its model identifier must report a matching normalized effort.
   A harness with no adjustable effort reports `fixed` and its verified semantics.
   An unknown fixed effort cannot bypass the ceiling.
4. Every resolved rung must have all capabilities required by the assignment.
   A production edit requires `writes_code`.
   Test writing requires `writes_tests`.
   Git messages require `writes_messages`.
   A read-only scouting assignment requires `read_only_scouting`.
   A lead requires `coordinates`.
   A reviewer requires `reviews`.
   A mixed assignment requires every applicable tag.
   Validation never compares model names to decide permissions.
   A model without approved capability metadata cannot become a routine default or persistent override.
5. A test writer cannot use the builder's canonical model, including through a different harness or alias.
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

The user can edit any Defaults ladder within these rules.
The Guide remains read only.
The first release does not offer exceptions to the effort ceiling or the code-writing restrictions.
A conversation grant cannot bypass those checks.
Changing those rules would require another explicit design decision.

Tests and builds need a paired assignment record before either model is fixed.
Use the existing task's `tests_task_id` relationship when present.
An unpaired test request must name the intended build assignment.
Resolve both models in one transaction and reserve their identities.
Walk the builder ladder in order and choose the first builder rung for which the test ladder has an eligible distinct-model rung.
For that builder, choose the first eligible test rung in its own order.
Record a failed pair constraint as a reason for skipping an earlier builder rung.
Starting the builder first therefore cannot make the test rule impossible silently.
A later builder-model change revalidates the pair before the change can apply.
An observed model change in either seat revalidates the pair under the blocking discrepancy rules below.
Existing test artifacts retain the model identity that produced them.

## Filling Guide and Defaults and resolving a launch

A Guide column uses the same readiness definition as Agents.
It requires an enabled usable server sign-in or a machine description that reports a working local sign-in.
An installed harness with no sign-in has no column.
A pending sign-in is not connected yet.
There is one column per harness, rather than one column per account.
The Guide displays evaluation results even when a particular evaluated model is unavailable on the preview machine.
An availability annotation never replaces the evaluated model with a fallback.

The server owns both projections.
The website does not merge inventories or choose a launch model independently.
The default preview uses the setup machine's preferred sign-in.
An "On machine" selector can constrain the preview to another machine.
A service-wide preview identifies the eligible machine and account for its first available rung.
The editor can show availability on other machines without treating the union as availability on each machine.
Account-specific availability uses the preferred account unless the user explicitly previews another account.
Saving a ladder does not change the preferred account, billing path, run mode or permission level.

The first run fills the group classification slots from detected, signed-in harnesses.
A seed candidate requires approved capability metadata and a positive inventory report from at least one eligible machine.
An unreported preferred model remains visible as a suggestion with its availability reason rather than an executable seeded rung.
Within each slot, start with the shipped evaluation ranking.
Apply the dated owner preferences for Leads and Git messages above that ranking.
Keep eligible same-harness alternatives as later rungs when the evidence supports them.
Do not create a recommendation from an unevaluated inventory entry.
A user can explicitly add an unevaluated model when its capability metadata and inventory establish eligibility.
If there are no evaluated or owner-approved choices for a slot, prefill an empty ladder with a clear explanation.
An empty ladder supplies no runnable choice at its level.
Normal resolution then tries the next level and records the fallback as described below.

For Leads, include Claude Code with Opus medium first when Claude Code is signed in and reports that choice.
Place the best supported Codex lead candidate next when Codex is signed in and reports it.
With only Codex signed in, Codex is the first prefilled rung.
With only Claude Code signed in, the ladder has its eligible Claude Code rungs.
A saved ladder can retain Claude Code first after that sign-in disappears.
At the next launch it falls to Codex if Codex is the next eligible rung.
Connecting an additional harness later offers evaluated rungs to add.
It never silently inserts rungs into a saved ladder.

At launch, the server resolves the exact work key and its assignment requirements.
For a saved task, derive the project and repository from the task's stored project relationship.
For a project worker, use that project's saved repository.
For a repository agent without a project, use the repository scope without a project override.
A Git-message job uses the project and repository of the commit or pull request it serves.
A lead cannot supply another repository identifier to bypass the saved relationship.
A new project start uses its repository's overrides until the project has its own saved overrides.
If creation includes user-authenticated project overrides, save them and resolve the first lead in the same transaction.
It tries scope levels through the inheritance and fallback rules in the next section.
At each level, it walks the applicable complete ladder in its displayed order.

1. Check the rung's approved capability tags, canonical identity, effort and standard launch tier.
   Apply the paired-task and review constraints to that candidate.
2. Find an eligible machine with the rung's harness and an authorised usable sign-in.
   Respect an explicit target-machine constraint.
   Use the existing deterministic machine and preferred-account selection within that rung.
   Exhaust eligible placements of an earlier rung before considering the next rung.
3. Require that exact machine, sign-in and run mode to report the model and effort.
   Reject a blocked account or exhausted quota.
   An incomplete inventory cannot prove availability of an omitted model.
4. Choose the first rung that passes every check.
   Persist its rung identifier, full concrete selection, placement and reasons for skipping earlier rungs.
5. If no rung qualifies at this level, record its rejection reasons and try the next level.
   Distinguish no sign-in, unavailable model, incomplete inventory, missing capability, exhausted quota, blocked account and pair or review constraints.
   An empty ladder records `no_configured_rungs` for that level.
   Refuse the start with `no_eligible_rung` only when no level supplies an eligible rung.
   If every applicable ladder is empty or absent, return `no_configured_rungs`.

No path falls back to an adapter's default, an unlisted model or an unlisted harness.
A normal choice must come from the ladder of the level that ultimately supplies an eligible rung.
A choice outside every applicable ladder requires a user edit or a valid scoped grant.
The launch record names the selected harness accurately.
A Codex rung never appears as a Claude Code model in the Guide.

A new rung must be positively advertised in at least one usable service inventory.
A saved rung may remain when its model or harness later becomes unavailable.
Keep it visible with its reason rather than deleting it or silently replacing its model.
Try its later rungs before falling back to the next level.
A description with `cut = true` does not prove that an omitted model was retired.
Show "The agent returned an incomplete model list" and offer Refresh.

Usage readings affect launch eligibility rather than the saved ordering or the Guide's evaluation.
The preview says "Studio would use" because availability can change before launch.
For example, it can say "Claude Code is not signed in. Studio would use Codex, Sol, at medium effort, rung 2."
If every rung at every applicable level is unavailable, the preview explains that the start will fail until a listed condition changes.
The preview must not promise that a process has started.

Recheck inventory, project and repository relationships, every applicable settings revision, profile revision, quota and paired-task constraints in the start transaction.
Known quota or blocking failures before a launch command commits can advance to the next rung.
If an adapter refuses after the command commits, preserve that failed attempt and its reason.
Do not mutate or replay the same command with another model.
After a definitive quota or blocking refusal confirms that no process started, Studio records that eligibility failure and automatically resolves a new launch attempt through the remaining ladder.
After that ladder is exhausted, continue at the next level with an attention item for the unusable override.
Each attempt has its own immutable command and resolution.
Stop when one attempt starts or no rung qualifies.
A scoped exact-choice grant fails instead of advancing through the default ladder.
An uncertain launch outcome must be reconciled before another attempt can start.
The saved command retains its exact model and effort through transport retries.
A reconnect does not reselect a different rung for that command.

## Service, project and repository settings and inheritance

Add `ModelDefaults` to `ServiceSettings`.
Store it in the existing service settings record.
It contains the prefilled group slot ladders, explicit group edits, sparse concrete work overrides and `acknowledged_list_version`.
Each ladder keeps its ordered rungs, origin, source list version and initial sign-in snapshot reference.
Each explicit edit also keeps its author and save time.
The server assigns the author and time.
The website never supplies them as trusted facts.
Generated initial fills remain distinguishable from explicit user overrides.

Store project and repository overrides in a new server database table, `model_default_scopes`.
Each row has exactly one non-null project or repository identifier as a foreign key.
Give each identifier column its own uniqueness constraint.
The row stores the typed group-slot ladders, concrete work overrides and a monotonically increasing revision.
The referenced project or repository owns the record's lifetime.
The existing service settings record remains the sole store of service defaults.
Neither a repository file nor a harness profile stores these user preferences.
The table and storage layout are implementation recommendations.

Only an authenticated user with permission to change the target service, project or repository settings may save or reset its ladders.
The server verifies that permission for every write.
A lead or client process cannot edit any of these persistent preferences through its agent credentials.
A conversation grant authorises its one start rather than a persistent project or repository edit.
"Save as default" is a separate user-authenticated settings action naming the target scope.
The server records the actor, timestamp and source list version for every scope edit.

Resolve a normal launch through the following scope order.

1. Check the project's overrides when the launch belongs to a project.
2. When the project has no applicable override or its ladder has no eligible rung, check the repository's overrides.
3. When neither earlier level supplies an eligible rung, check service defaults.
4. When no earlier level supplies an eligible rung, use the shipped ladder projected through the signed-in inventory and owner preferences.

At each scope, check an exact work-key override first.
If it is absent, check the applicable group classification slot at that scope.
If both are absent, continue to the next scope.
If the applicable ladder is empty or exhausted, continue to the next scope with its rejection reasons.
Do not substitute the same scope's group ladder for an unusable exact work override.
A narrower scope wins before work-key specificity is considered at a lower scope.
For example, a project Builders override takes precedence over a repository's exact builder-work override.
It also takes precedence over a service work override.
Those lower-scope records remain stored and unchanged.
Changing a group never deletes or rewrites an explicit work override at that same scope.

| Applicable saved ladders | First ladder tried at these levels |
|---|---|
| A project work override and a project group override. | Use the project work override. |
| A project group override and a repository work override. | Use the project group override. |
| A project work override and a repository group override. | Use the project work override. |
| No project override and a repository work or group override. | Use the repository override, preferring its exact work key. |
| No project or repository override and a service work or group ladder. | Use the service ladder, preferring its exact work key. |
| No applicable saved ladder at any scope. | Use the projected shipped ladder. |

A valid scoped user grant sits above this order for its one authorised start.
It supplies an exact selection rather than a hidden alternative ladder.
These one-start grants remain separate from the persistent ladder overrides governed by decisions 9 and 10.
Every result remains subject to eligibility checks.
Select one complete ladder at each level before checking its rungs.
An empty ladder is an explicit override rather than an absent override.
An empty or unavailable project ladder falls back to repository, service and shipped levels in order.
An empty or unavailable repository ladder falls back to service and shipped levels in order.
An empty or unavailable service ladder falls back to the projected shipped ladder.
Exhaust every eligible placement and rung of the current level before trying the next level.
Do not merge or reorder ladders across levels.
Absence of an override is ordinary inheritance and does not itself raise an attention item.
An unusable saved ladder remains stored and explicit.
Fallback neither removes that ladder nor changes any saved preference.
Record both the winning scope and the group or work key that supplied its ladder.

### An attention item explains each unusable override

Persist the ordered fallback chain in the launch or assignment resolution.
Each entry identifies the skipped scope, its group or work override, its revision and its bounded rejection reasons.
Raise an attention item for each unusable saved ladder, including an empty service default.
Coalesce open items by scope kind, scope identifier, exact work-override key or group classification slot, and that override's revision.
Different tasks, projects inheriting the same repository override, and Git-message jobs share the item when this key matches.
Do not include a launch identifier or the replacement choice in this coalescing key.
Enforce one open item per key with a database uniqueness constraint and an atomic upsert.
The item names the override and explains why it could not supply a runnable choice.
Append a per-launch history entry linking the affected task or Git-message job, durable resolution and immutable attempt.
Each entry retains that launch's rejection reasons and replacement scope, rung, harness, model, effort, machine and sign-in when selected.
Create or join the item and append its history entry with the resolution and queued command in the same transaction.
Before launch confirmation, describe the replacement as selected or starting.
After a verified launch, update that history entry to show what actually ran.
The item summary names the latest affected launch and the count of affected launches.
Its paginated durable history preserves earlier replacements rather than overwriting them with the latest choice.
If all levels fail, state that nothing ran and retain all reasons.
Persist those attention items with the durable refusal when there is no command to queue.
Do not report a queued command or failed attempt as a successful fallback.
Deduplicate history by resolution and attempt identifier within the item.
Transport retries and request replays neither append history nor increase the affected-launch count.
A new definitive-refusal attempt appends its own history under the same launch.
A late confirmation updates its original entry rather than the latest entry for another launch.

Mark an item recovered only when a fresh authoritative eligibility check finds a runnable rung in that exact saved override revision for every affected work key and assignment context represented by its open condition.
This check evaluates the recorded eligibility constraints without reopening completed work.
Record the recovery evidence and time without claiming a process ran.
A successful fallback, an acknowledgement or a reconnect alone does not establish recovery.
Replacing or removing the override closes the old revision's item as superseded or removed rather than recovered.
An unusable replacement revision has its own coalescing key and item.
If the same revision becomes unusable again after recovery, reopen the same item with a new occurrence and retain its earlier history.
Acknowledgement never suppresses later occurrences or new affected launches.
Serialize eligibility checks, recovery, reopening and scope edits on the coalescing key and scope revision.
A stale recovery check cannot close an item after a newer failure has reopened it.
An attention item does not block an eligible fallback or waive any capability, effort, tier, pairing or review rule.
Apply the same fallback and reporting rules to new starts, governed task reuse and Git-message generation.
The next assignment resolves from the highest level again using current eligibility.

The first run displays a complete prefill without requiring manual selections.
"Keep defaults and continue" saves that initial fill atomically when it has not already been saved.
It creates no explicit work overrides.
A repeated visit preserves existing ladders instead of regenerating them from whichever harnesses are connected now.
An explicit group edit pins the edited slots.
An explicit work edit pins the entire ladder for that key.
An edit that equals the suggested ladder remains explicit.
Badges distinguish "Inherited from Leads", "Prefilled from Studio's list", "Group choice" and "Your override".
In scoped settings, also show the winning project, repository, service or shipped source.
"Using rung 2" is availability information rather than an edit badge.

Changing a group shows the inherited work that will change at the edited scope.
It also lists the explicit work overrides at that scope that will remain.
Show any lower-scope choices that the new override will mask without deleting them.
Removing a work override with "Use group default" resumes the applicable group or lower-scope inheritance immediately.
"Inherit" removes only the selected group or work override from the scope being edited.
It never deletes a project override while editing a repository or service.
A separate "Use Studio's suggestions" action rebuilds the selected group slots from the current list and signed-in harnesses.
It preserves explicit work overrides.
"Use all Studio suggestions" in service Settings previews every service group edit and service work override it would remove.
Project and repository settings offer "Inherit all" for their own overrides instead.
It requires an explicit save.
Acknowledging a list version changes no ladder.

Updating the server installs the new Guide, rankings and tag metadata atomically.
The read-only Guide immediately reflects the new evaluation.
Saved service, project and repository ladders retain their order and concrete selections until the user accepts a comparison.
The comparison shows the saved ladder and the newly suggested ladder for each affected slot or work override.
Accepted group changes preserve explicit work overrides at the edited scope.
No list acceptance writes to another scope implicitly.
A capability removal or newly invalid launch tier can make a saved rung ineligible immediately.
Show the reason and walk the remaining saved rungs.
If that level has no eligible rung, try the next level and raise the fallback attention item.
A permission change must never leave an unsafe rung launchable merely because it was saved earlier.
Running agents and saved sessions retain their requested and observed history.
New starts and new task assignments use the current validation metadata.
An active assignment whose required permission is withdrawn blocks its completion pending revalidation.
Resume and explicit model changes retain their own recorded choices and must pass the current launch policy.

Git messages inherit Small jobs unless that work has an explicit override.
The resolver chooses one writer from its ladder.
It does not start one process for every Guide column.
If no rung at any applicable level qualifies, automated message generation fails with the same clear reasons.
The existing manual commit and pull request message flow remains available.

Migrate existing global model rows into explicit service work ladders once.
Preserve their explicit primary and alternate order as concrete rungs where that order was actually configured.
Do not invent a fallback that the user never saved.
Expand old builder rows without an area into the nine areas.
Map the old `lead` row to the project-lead, repository-agent and team-lead keys with area none.
Keep optional area-specific lead keys inheriting Leads unless they had an explicit saved choice.
Map the old medium row to a lead's complexity-none key when the three complexities differ.
Preserve every old value and its provenance in the migration audit.
Mark an invalid old value "Needs a valid choice" rather than executing it or replacing it silently.
Import existing `git_messages` as an explicit one-writer ladder.
Import an explicitly saved lead model and effort into the corresponding lead work overrides.
Import a generic harness default only where it actually supplied the previous effective choice.
An unrelated harness default must not replace an already configured role row.
Preserve the other service settings during this migration.
Make `git_messages` a derived compatibility view after its import.
It must not remain an independent writer of the same preference.

Existing approved project choices remain explicit project work ladders.
Migrate their keys by the same rules.
They take precedence only within that project.
They remain subject to validation.
Migrate existing project records from `harness_model_scopes` into the new project scope records once.
Compatibility calls must stop writing to that legacy store after migration.
Repository overrides start absent.
Do not copy project overrides into repository scope or duplicate service defaults into either scope.
New persistent project and repository choices require a user-authenticated scoped settings write.
The first run edits only service defaults.
It does not create project or repository overrides.

The old sign-in and harness-wide model fields no longer fill gaps for these seven kinds of work.
The resolver must produce an explicit rung before it reaches `signInModel` or `ResolveStartDefaults`.
Sign-ins supply credentials and inventory rather than an invisible model preference above Defaults.
Deprecate those fields as launch defaults for these uses.
Existing explicit session choices are retained as history.

## Contract changes start in Protocol Buffers

Introduce shared model-selection messages in `src/contracts/proto/lgtm/v1/model_defaults.proto`.
Keep the website, server and client changes on the contract boundary.
Generate the Go and TypeScript bindings after the contract review.

| Contract | Proposed change |
|---|---|
| `ModelWorkKind`. | This enum names repository agent, project lead, team lead, builder, test writer, reviewer and Git messages. |
| `ModelWorkArea`. | This enum names the nine sheet areas, none and any. |
| `ModelComplexity`. | This enum names none, low, medium and high. |
| `ModelWorkKey`, `ModelSelection` and `ModelLadderRung`. | These messages represent a concrete work key and a ranked harness/model/effort candidate. |
| `ModelDefaultGroup`, `ModelGroupSlot` and `ModelWorkOverride`. | These represent the five groups, classification slots and explicit whole-ladder work overrides. |
| `ModelLadder` and `ModelDefaults`. | These hold ordered rungs, prefilled group ladders, explicit edits, inheritance and list provenance. |
| `ModelDefaultsScope` and `ScopedModelOverrides`. | These name exactly one service, project or repository editing scope and its revisioned group and work overrides. |
| `ModelCapability` and `HarnessModelPolicy`. | These represent capability tags, canonical identity, vendor, effort and tier semantics, and approved shipped or profile provenance. |
| `ModelGuideCell` and `ModelEvaluationRanking`. | These keep read-only evaluation results separate from saved launch preferences. |
| `ServiceSettings.model_defaults`. | This adds the saved defaults without renumbering any existing field. |
| `CreateProjectRequest.model_overrides`. | This optional initial project policy is accepted only from an authorised user and saved atomically before resolving the first lead. Lead-originated `StartProjectRequest` cannot write persistent defaults. |
| `SettingsService.WatchModelDefaults`. | This new read-only remote procedure call streams the initial Guide and Defaults projection and later changes. |
| `ResolvedModelDefaults`. | This carries list version, service, project and repository revisions, inventory and profile revisions, signed-in Guide columns, Guide cells, local overrides, inherited ladders, winning scope and group or work sources, suggested updates and launch previews with per-level and per-rung reason codes. |
| `ModelScopeFallback`. | This records a skipped scope, override key, revision and rejection reasons, with the replacement resolution and attention-item reference. The reference identifies the coalesced item's occurrence and per-launch history entry. Ordered entries are carried by launch previews and `ModelResolution`. |
| `SettingsService.SetModelDefaults`. | This new atomic call names one target scope, its base revision, inherited-source revisions, list version, inventory and profile revisions, and a bounded batch of group-ladder, work-override or reset changes. |
| `SetServiceSettings`. | This preserves `model_defaults` when an older client omits the new message. It refuses a conflicting simultaneous legacy Git-message write. |
| `HarnessSettingsService.WatchModels`. | This becomes a compatibility projection of the same resolved defaults, including authorised project and repository overrides. |
| `SaveModelRow`, `ApproveModelRow` and `RefuseModelRow`. | These are deprecated for service edits. User-authenticated compatibility writes translate to the matching new scope store. Lead-originated proposals cannot become defaults. |
| `HarnessModel`. | This adds optional canonical identity, model provider, normalized effort and standard-tier availability metadata. Approved capability tags and their provenance are exposed separately through `HarnessModelPolicy`. |
| Harness profile model metadata. | This supplies the same typed capability tags and identity mappings for profile-added harnesses. |
| `Agent.model_selection`. | This adds the requested row and the server's durable resolution record alongside the observed model and effort. It also exposes the blocking discrepancy state and its reason. |
| `AgentService.GrantModelOverride` and `RevokeModelOverride`. | These authenticated calls create and revoke a scoped conversation grant. Issuance and consumption require the grant's user to have current authority to change the target task's or project's model policy. |
| `MessageWorkerRequest`. | This requires an active assignment reference, its classification revision and its assignment-resolution identifier. Unscoped text cannot start new work. |
| `PostRequest` and the board wake callback and notice payload. | These carry typed continuation bindings for each wake recipient, including an original author woken by a reply. A binding names the recipient's active assignment, classification revision, assignment resolution and active launch. A post's subject task alone grants no wake authority. |
| `GenerateText` and `GenerateTextReply`. | These carry the shared launch policy and the observed selection for Git-message generation. This transport requires its own negotiated enforcement capability. |

`WatchModelDefaults` takes the editing scope and an optional target machine.
For a project scope, the server derives the repository from the stored project.
For a repository scope, the ordinary view excludes project overrides.
It can additionally preview a selected project belonging to that repository.
That preview is labelled as the project's effective launch policy rather than the repository's own saved setting.
Reject a supplied project and repository combination that does not match.
A scoped watch publishes both local edits and changes to inherited sources.
The ordinary project and repository watches expose their local model-override revision.
Service Settings, project settings and repository settings all use this one projection contract.
It never returns secrets.
Its snapshot and change feed follow the existing watch conventions.
Account-specific availability uses the preferred account unless the user explicitly selects another account for the preview.
The resulting account choice remains separate from a service model default.

`SetModelDefaults` requires the existing `Lgtm-Request-Key` replay rules.
It stores all edits or none.
A stale target-scope revision returns `aborted`.
The call cannot write to more than one scope.
An inherited-source revision change that alters the preview returns `failed_precondition` with a fresh projection.
A changed list, inventory or approved profile that changes the preview returns `failed_precondition` with a fresh projection.
A matching replay returns its saved result before checking mutable references.
A user sees the new effective choices before submitting again.
A group update must not delete or replace a work override at the same scope unless the batch explicitly requests its removal.
Scope resets remove only the requested local records.
Legacy service and project settings calls preserve model overrides when an older client omits the new fields.
A scoped write advances the target revision and publishes the relevant settings and dependent model projections in the same transaction.
An atomic initial-fill operation records the sign-in snapshot and list version once.
Concurrent first visits cannot overwrite an already saved fill.
For a service write, the ordinary settings watch publishes the new service revision in the same transaction.

The new lead request keeps `StartWorkerRequest.role` as the worker's execution role.
Add a typed `work_area`, a complexity reason, required capability tags and a paired build or reviewed-subject reference.
The server derives minimum capability requirements from the assignment boundaries and role.
A caller may request stricter requirements but cannot remove a mandatory tag.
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

`StartProjectRequest` resolves the project-lead key with an optional work area.
Project complexity remains useful for planning but lead selection uses complexity none.
Website `CreateProject` and repository setup resolve the project-lead or repository-agent key with the same optional area.
The team-lead start path accepts the same work-area axis.
An omitted lead area explicitly means none rather than guessing an area from prose.
The first lead of a new project inherits repository policy unless project overrides are saved with its creation.
All subsequent project starts use the project, repository, service and shipped scope order.
Direct choices from an authenticated user become recorded user selections.
They never become the authority for a lead's later unrelated override.
The first goal screen passes no Git-message choice.

Add a typed `ModelResolution` to the start, assignment and claim results.
It includes the concrete key, project and repository identifiers, required capabilities, winning scope, inherited group or override source, service, project and repository revisions, ladder revision, chosen rung identifier and rank, selected harness, machine, sign-in reference and credential revision, run mode, model, effort, launch tier, canonical identity, origin, list version, settings and profile revisions, and earlier-rung rejection reasons.
A failed resolution returns bounded per-rung reasons without inventing a selected model.
Its optional grant reference explains a conversation override.
For a continuation validation, retain the original assignment resolution and any consumed grant or scoped review exception as authority references.
Record the current eligibility evidence separately without replacing the original start or consuming the grant again.
Its ordered scope-fallback entries explain each unusable override and the selection that replaced it.
For a board task, it also identifies the task, its classification revision and its paired assignment when applicable.
Persist the same resolution with the agent start and its thread note in the command transaction.
The returned result and the command must describe the same selection.

`lgtm.link.v1.StartAgent` retains its concrete harness, model and effort fields.
Those fields are now mandatory for these new assignments.
Add a bounded launch-policy record with the resolution identifier, canonical identity, normalized effort, standard-tier requirement, required capability tags and approved policy revision.
The client refuses a launch that its adapter would run on a fast tier.
The client reports the observed model and effort separately from the requested values.
A mismatch enters the blocking discrepancy state described below rather than rewriting the requested record.
The Protocol Buffers review must check command byte budgets and client capability negotiation.
An older client without launch-policy enforcement cannot receive a new policy-governed start.

### Git-message generation enforces the same launch policy

Keep `MachineCall.GenerateText` as the transport for the short-lived Git-message session.
Resolve the Git-message job through the same server policy before issuing that call.
Persist its project, repository, resolution and immutable attempt alongside the machine call.
The call carries the shared bounded launch-policy record used by `StartAgent`.
Its concrete harness, model, normalized effort, standard tier and exact sign-in binding with its credential revision are mandatory for policy-governed generation.
An omitted sign-in must not silently select the preferred account.
A machine-local sign-in uses an explicit machine-scoped identity when there is no server sign-in identifier.
The approved policy must require `writes_messages` for this job.

Negotiate a versioned capability for launch-policy enforcement on `GenerateText` separately from support for `StartAgent`.
The server must not send governed generation to a client that has not advertised this capability.
An older client that merely supports text generation is ineligible.
The client rejects a governed call with a missing or unsupported policy before opening a harness session.
The runner applies the same policy validator and adapter enforcement as an agent launch before sending the prompt.
Reject missing capabilities, unverified identity, unsupported effort, effort above high and nonstandard tiers at this boundary.
Do not substitute an adapter default or another sign-in.
The temporary session retains its existing read-only permission level.

Extend `GenerateTextReply` with the resolution identifier and separately observed canonical model, normalized effort and launch tier.
It also reports the machine and sign-in binding actually used.
Keep requested values in the durable attempt rather than overwriting them with the reply.
An unknown or mismatching observed selection blocks use of the generated text.
The server records the discrepancy and refuses the automated message rather than returning that text for a commit or pull request.
Apply the same immutable-attempt, definitive-refusal and uncertain-outcome rules as other launches.
An old text-only reply cannot satisfy a governed call.
The contract review includes this request, reply and capability in compatibility and byte-budget checks.

## Every task assignment resolves its model again

A worker's launch resolution does not authorise its next task.
Resolve each new assignment from the saved task's current kind of work, work area and complexity.
Use the current inherited ladder, target inventory, approved capability tags and paired-task constraints through the same resolver as a new start.
Derive the assignment's project and repository again and apply the current scope precedence.
The fresh resolution walks the current ladder again rather than accepting the running worker as an implicit extra rung.
Persist a separate assignment resolution even when the resulting selection is unchanged.
Keep the original launch resolution as history.

Apply this check at each existing reuse path.
New-assignment paths run fresh selection, while message and board-wake paths use the continuation validation defined below.

| Path | Required check |
|---|---|
| `assignTask` in `src/server/internal/teams/tools.go`. | Resolve before `MessageWorker` can queue or deliver the new brief. `CheckAssignTask` and the board's `AssignTask` must enforce the same assignment resolution. |
| The standalone `message_worker` tool in `src/server/internal/teams/tools.go` and `MessageWorker` in `src/server/internal/agents/worker_tools.go`. | Require the active assignment metadata and revalidate its resolution before queuing and dispatching text. Refuse new work through this tool. |
| The `post` tool and `writePost` in `src/server/internal/board/posts.go`, wired by `SetWake` in `src/server/internal/app/start.go` to `WakeAgent` in `src/server/internal/agents/worker_tools.go`. | Validate every recipient's continuation binding before inserting a wake notice or delivering it immediately. Apply this to addressees and replies that wake their original author. |
| Queued board wakes through `deliverNotice` in `src/server/internal/agents/sweep.go` into `deliverStored`. | Revalidate the stored recipient binding and current hard eligibility before dispatch, including after a reconnect or account reset. Never rebind a queued wake to a newer assignment. |
| A named `ClaimTask` in `src/server/internal/board/tasks.go`. | Resolve before `hold` changes the holder or the claim result exposes the brief. |
| Automatic `ClaimTask` in the same file. | Resolve each candidate before selecting it. Skip incompatible candidates without claiming or delivering them. Return an explicit refusal if no compatible ready task remains. |

Reuse requires the worker's active launch to match the fresh resolution's machine, harness, sign-in reference and credential revision, run mode, canonical model, normalized effort and launch tier.
Recheck inventory, quota and blocking status for the running worker's actual machine and sign-in.
A fresh resolution selecting another account or machine cannot authorise reuse of the existing process.
An exhausted sign-in A therefore cannot borrow the eligibility of sign-in B with the same model and effort.
An absent server sign-in identifier is not a wildcard for local accounts.
Use the recorded machine-local sign-in identity in that case.
If the actual credential binding cannot be established, refuse reuse.
Its observed settings must also agree when reported.
Unknown reported identities cannot establish compatibility.
A worker in the blocking discrepancy state cannot receive or claim another task.
If reuse is incompatible, refuse it with the required selection and require a newly resolved worker.
Do not change the running model silently or treat the old launch as an allowed fallback.

An override scoped to the previous task never carries into the next assignment.
A worker launched with that override cannot be reused for a different task, even if the fresh resolution selects the same model.
Start a new worker with the next task's defaults or a new grant scoped to that task.
A consumed grant cannot authorise a new start or assignment.
Only replay of its original start can return its original command.
Continuation of its still-active assignment uses the authority already recorded on that assignment rather than consuming or replaying the grant.

### Continuations retain the active assignment's authority

Steering and clarification within an active assignment use continuation validation rather than new-assignment selection.
Validate the recorded selection and any task-scoped same-vendor review exception from the original authorised resolution.
An exact-choice grant retains its selected harness, model and effort even when current Defaults would choose another rung.
A recorded review exception remains limited to its original reviewed subject and scope.
Changes to ladder preferences alone do not replace that authority during the active assignment.
Recheck current approved capabilities, effort and tier limits, inventory, quota, blocking status, credential binding, observed selection and paired-task constraints at enqueue and dispatch.
Use the actual launch's machine, sign-in, credential revision and run mode for these checks.
Another eligible account or machine cannot supply eligibility for this process.
Reject a continuation if its assignment is completed, cancelled, blocked, reassigned or no longer belongs to that active launch.
Verify its classification revision, work boundaries and paired or reviewed subject against the saved assignment.
Persist fresh continuation-validation evidence referencing the original assignment resolution and authority.
Do not resolve a granted continuation through Defaults as though it were a new task.
Do not let retained authority bypass a removed capability, a model discrepancy or another hard eligibility failure.
Expanded boundaries, a changed classification or a different reviewed subject require governed assignment resolution.
The old grant or review exception supplies no authority for that change, another task, a replacement process or a new start.
Such work uses current defaults or a new grant for its exact scope.

The standalone `message_worker` path only steers a still-active assignment.
Require its assignment reference, classification revision and assignment-resolution identifier even when the worker is idle.
For an ad hoc assignment, persist the same classification and required-capability metadata as for a board task before any message can refer to it.
Verify that the assignment belongs to this worker and revalidate it against the current policy and actual placement.
Run continuation validation before queuing text and persist its evidence with the message.
Repeat that validation at dispatch against the current hard policy, classification and actual placement.
Refuse missing, stale, completed, blocked or unrelated assignment references before writing or delivering a message.
Starting another task or expanding an assignment's boundaries requires the governed assignment path instead.
Free text claiming to be a continuation does not exempt a message from these checks.
After a granted task finishes, its idle worker cannot begin another turn through a direct message under that task's resolution or consumed grant.

### Board posts cannot turn wakes into new assignments

A post remains board content rather than authority to launch or assign work.
Validate a separate continuation binding for every recipient whose process the post would wake.
For a worker, the binding names its governed board or ad hoc assignment.
For a lead, it names its governed project or repository assignment.
The server checks supplied bindings against stored assignments and active launches rather than trusting the post's text or subject `task_id`.
When saving a post, retain its author's active assignment binding for any later reply wake.
A reply that wakes its original author must validate that saved author binding even when the reply does not request another reply.
Never infer new authority from the reply's author, its subject task or the original author's newer assignment.
Missing or invalid authority refuses that recipient's wake without queuing a notice, message, turn or command.
The post may remain visible with a recorded per-recipient wake refusal.
Other recipients require their own valid bindings before they can be woken.

Carry the validated binding and continuation evidence through `WakeAgent`, the waiting-notice record and every `deliverStored` dispatch or reset queue.
Revalidate immediately before delivery can queue executable text or begin a turn.
An assignment change while a wake waits makes that wake stale.
Retire a stale wake with a durable refusal linked to its post instead of retrying it indefinitely or attaching it to a new assignment.
Temporary transport unavailability may leave a valid wake waiting, but dispatch still requires current validation.
Serialize continuation validation and delivery with assignment completion, classification updates, reassignment and discrepancy reports.
A new brief posted to an idle worker after its granted task completes must use the governed new-assignment path and a new worker.

Resolution, pair reservation, holder changes and brief delivery must commit together.
Check the task's classification revision and the worker's discrepancy state within that transaction.
A refused reuse must leave no new holder, reservation or queued brief.
A queued brief must still match the assignment resolution before dispatch.
A task update that changes its kind of work, area, complexity, required capabilities or paired subject invalidates the previous assignment resolution.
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
Authentication and visibility alone do not authorise a grant.
For a task grant, require permission to change that task's model policy within its stored project.
Where task authority is inherited, require the corresponding project's model-policy write permission.
For a project-start grant, require permission to change the target project's model policy.
For a project that does not exist yet, require project-creation authority in the target repository and authority to set the new project's initial model policy.
Apply the same scoped permission check to an exact model choice and a same-vendor review exception.
Refuse read-only users with `permission_denied`, including direct calls to the grant endpoint.
The call names an actual user thread item or an authenticated action on the task's model card.
It also names the exact selection and a bounded scope.
The grant records which of those two surfaces supplied the user authority.
Record the authenticated granting user and the target policy scope on the grant.
The scope names one task or one project start.
For a project that does not exist yet, the scope names its repository and the saved creation intent.
The server issues the grant identifier and records the authorisation as a structured thread item.
The grant also has an expiry and a revocation state.
The user can revoke an unused grant from its conversation card.
For a new scoped request, the conversation card reads "Use this model for this task".
The user sees the requested harness, model and effort on the card.
The task's model card offers the same authenticated grant action for that task.
The card can attach the grant to the existing message where the user requested that selection.
An explicit model control submitted with a user message can grant the choice in the same write.
Free text alone is not parsed as security authority.

A lead may point to a user's request and ask for the corresponding grant.
It cannot create a grant.
It cannot grant itself an exception through `propose_models`.
Disable that tool as a path for autonomous model changes.
An existing unapproved proposal stays inactive until a user makes a recorded selection.

At start, verify the grant's user origin, project, caller visibility, task scope and exact choice.
Recheck the granting user's current model-policy write permission for that stored scope in the consumption transaction.
Revoked membership or a downgrade to read-only makes an unused grant unusable.
A lead consuming a user-issued grant cannot supply its own visibility as a substitute for the user's write authority.
Reject a missing, fabricated, expired, revoked or unrelated grant.
Validate the model's availability and the hard rules again.
Consume a one-start grant atomically with its start command.
Serialize grant issuance and consumption checks with permission changes so that a committed revocation cannot be bypassed by either write.
A permission refusal leaves the grant unconsumed and queues no command, note or resolution.
A replay returns the same command and does not consume another grant.
Replay must still pass current access checks before returning the saved result.
It neither creates new work nor reauthorises a new start after a permission change.
If the granted choice cannot run, report that failure instead of substituting another choice.

The parent thread shows a structured note such as "Using Opus 5.5 at high effort for this task, as you requested", with a link to the user message or task model card that holds the grant.
The worker's start shows the same reference.
The note, grant and resolution share the transaction that queues the start.
An override does not change persistent defaults at any scope.
The user can separately choose "Save as default" in Settings and name service, repository or project scope.
A same-vendor review exception needs its own explicit scope on the grant.
It cannot be inferred from a general model preference.

## The Models screen at a desk

Reuse the guided frame and its step list.
Insert Models immediately after the harness connections in Agents on every guided route, including sample data.
Reuse this same Guide and Defaults page in service Settings, project settings and repository settings.
The page title is "Models for your work".
The introduction reads "Guide shows Studio's evaluation. Defaults sets what Studio launches."
Below it, show "Based on Studio's model evaluation" and the list version.
The version opens a short explanation of the evidence and its limitations.

At widths of at least 1,024 pixels, show two labelled sections beside the guided step list.
Guide appears first as a read-only table.
Its first column contains the work label and complexity.
Each signed-in harness gets a named column in the same order as Agents.
Its header stays visible while its container scrolls.
Its row labels stay visible if that table needs horizontal scrolling.
Do not make the entire page scroll sideways.

A Guide cell shows the evaluated best model and effort for that harness and work.
A provisional recommendation has a text badge.
An unevaluated cell says "Not evaluated" with its limitation available in details.
A model's current unavailability appears as an additional annotation.
Guide has no Edit button, dropdown, pin, drag handle or setting action.
Expanding evidence never changes Defaults.

Defaults appears below Guide with the five group names.
Show each group's inherited coverage and number of explicit work overrides.
Expand Leads initially so the first-run preference is immediately visible.
Builders expands to areas and their three complexities.
Test writers and Reviewers expand to their complexity slots.
Small jobs exposes the Git-message ladder.
Lead role details expose the optional work-area overrides.
Provide "Expand all" and a work-label filter within each part.
Filtering never hides an unsaved-change count.

Each Defaults ladder is a numbered vertical list.
Each rung names the harness, model and effort in full.
Show its evaluation, owner-preference or user-edit origin.
Show provisional marks on the applicable rung.
The preview underneath says "Studio would use" and names the first eligible rung and machine.
A fallback names every earlier rung's reason without changing the order.
A fallback across levels also names each skipped override and the replacement scope.
Link to the attention item after a real launch instead of treating the preview as proof that work ran.
A failed preview states that Studio cannot start this work and offers the relevant remedy.

The group editor offers Add rung, Remove, Move up, Move down, model and effort controls.
Keyboard controls provide the same ordering operations as pointer controls.
A group-wide edit names the classification slots it updates.
A work row says "Inherited from Leads", or the relevant group, until the person chooses "Override for this work".
The override editor starts with a copy of the current inherited ladder.
"Use group default" removes that explicit override.
Saving a group change names the work that inherits it and the explicit overrides that remain.
Disallowed rung choices show the missing capability or other fixed reason.
The model name alone never explains permission.

Test and review conditions appear beside their ladders.
For example, the test explanation reads "The test writer uses a different model from the builder. Studio checks this when it pairs the tasks."
The review explanation states the default requirement for another vendor and the scope of any exception.
The Git-message explanation reads "This ladder chooses one writer for commit and pull request messages."
Guide and Defaults can show different models without indicating an error.
For example, Guide can show repository-agent Opus high while the Leads default starts with the owner's Opus-medium preference.

The footer has Back and one primary action.
Back returns to Agents with the local draft intact.
With no edits, "Keep defaults and continue" saves the initial prefill if necessary and opens Repositories.
It creates no explicit work overrides.
"Save and continue" saves the complete draft atomically before opening Repositories.
Models never sets `first_run_done`.
The existing completion action on Done still owns that flag.
Skipping Agents still visits Models and its empty state.
Returning from Agents refreshes Guide columns and availability without deleting draft or saved rungs.
Before the first fill is saved, newly signed-in harnesses can refresh untouched seed slots.
A slot that the user has edited stays intact and receives an offer to add newly available rungs.
The Repositories step's Back action now returns to Models.

## The Models screen on a phone

Below 1,024 pixels, move the guided step list above the content.
Keep Guide and Defaults as separate labelled sections in that order.
Guide uses a card for each expanded work key.
Each card contains one labelled read-only model-and-effort line per signed-in harness.
It has no editing control.
An unevaluated line says "Not evaluated".

Defaults retains the same five groups, classification slots and work overrides.
Each ladder is a numbered vertical list with the harness, model and effort wrapping together within a rung.
Inheritance, provisional marks and earlier-rung failure reasons remain visible in text.
Move up and Move down remain available without dragging.
The group-change preview shows preserved same-scope work overrides before Save.
Project and repository pages keep the scope name, inheritance source and Inherit action visible above the ladder.
A repository preview of a project names the project override even when its own repository ladder differs.
An unavailable override shows the lower-level fallback and its reason with wrapping text.
Lead work-area details remain progressively expandable.
Phone layout never changes a stored order or hides a fallback rung.

At a width of 390 pixels, all labels wrap naturally.
There is no fixed-height heading around wrapping text.
The ladder editor opens as a full-width sheet with its own scroll area.
Its Save and Cancel buttons remain reachable above the keyboard.
The main footer respects the device's safe area.
Every control has a visible focus indicator and a touch target of at least 44 pixels.
Each editor and ordering control identifies its group, work key and rung in its accessible label.
Status text and icons carry meaning without colour.
There is no page-wide horizontal overflow.

## Empty states, errors and Settings

| State | Text and behaviour |
|---|---|
| No signed-in harnesses. | Guide says "Sign in to an agent to see its evaluation." Defaults explains that no eligible rungs can be prefilled. Offer Back to Agents and Continue to Repositories. |
| Inventory is loading. | Show "Reading the models your agents offer…" Preserve both sections' reading positions and existing ladders. |
| A sign-in exists but its description is unavailable. | Keep its Guide column with an availability warning. Defaults shows an unknown preview and Refresh rather than an invented model list. |
| No evaluation exists. | Guide says "Not evaluated". Defaults has no guessed rung. An eligible user choice can be added without changing Guide. |
| An earlier rung is unavailable. | Defaults names the first eligible later rung and the reason each earlier rung was skipped. Guide retains its evaluated winner. |
| An agent disconnects during editing. | Preserve its draft rungs and say "This agent disconnected. Your saved choices will remain." Disable new unverified choices. |
| An override is empty or unavailable. | Keep the override visible and name its reason. Preview the next eligible level and explain that a real fallback raises an attention item. |
| Every level is unavailable. | Explain that the start will fail and list the reasons at each level. Allow repository setup to continue. |
| The ladder is empty. | Explain that this level has no configured model and show the next-level preview. Offer Add rung when an eligible inventory exists. |
| The settings save fails. | Show "Your model choices were not saved. Try again." Keep the draft and stay on Models. |
| Another page changes the settings. | Show "Model settings changed elsewhere. Review the latest choices." Show group and override conflicts before resubmitting. |
| The session expires. | Preserve the draft only within the same server and user session context. Require sign-in before a write. |
| The shipped list or approved profile cannot be read. | Keep the last valid stored projection for display when available. Disable affected new launches and show a fixed error. |

Loading failures also offer "Continue without changing models".
That action preserves existing settings and leaves any initial fill explicitly pending.
A pending fill is resolved and validated by the server before any later start.
It does not claim that unavailable work is ready.
A page-wide "Skip setup" with unsaved model edits asks whether to discard those edits.
It does not silently save them or mark them applied.

Settings has the same Guide and Defaults sections, group editors, work overrides and reason texts.
Service Settings edits the service defaults.
The project's settings screen has a Models entry for that project's group and work overrides.
The repository's settings screen has a Models entry for that repository's group and work overrides.
These entries open the same page with a persistent scope heading and the project or repository name.
Guide remains read only at every scope.

A project row without a local applicable override says "Inherits from repository", "Inherits from service" or "Inherits from Studio's shipped ladder", with the actual source name.
A repository row without a local applicable override says "Inherits from service" or "Inherits from Studio's shipped ladder".
A local group slot says "Overridden for this project" or "Overridden for this repository".
A work row using that slot says "Inherits from this project's Leads", or the corresponding scope and group.
A local work override says "Overridden for this project" or "Overridden for this repository" and names the work key.
An unavailable overridden ladder retains its Overridden label and failure reason.
Add "Using fallback from repository", service or shipped, with the actual source and replacement selection.
Keep its fallback status distinct from ordinary inheritance because the saved override remains explicit.

"Override group" and "Override this work" start an editable copy of the currently inherited ladder.
"Inherit" removes only the local override after showing the effective replacement.
A read-only user sees the same source labels and launch preview without write controls.
Saving a repository override shows that a project with its own eligible override will continue using the project ladder.
A project with an unusable override can fall back to that repository ladder with an attention item.
A "Preview in project" selector can display that project's winning ladder and the masked repository choice.
It does not change either scope.
A scope change with unsaved edits requires saving or discarding that draft.
Drafts from one project or repository must never be submitted under another scope.

Settings adds a "Changed from Studio's suggestions" filter and the list-update comparison.
The comparison distinguishes a changed Guide result from a proposed ladder change.
Saved disconnected harnesses remain visible in Defaults rungs.
Guide still has signed-in columns only.
The standalone Git-message model control links to the Small jobs ladder instead of maintaining another preference.
Harness-wide default controls no longer compete with Defaults.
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

- Parse the versioned file and reject duplicate Guide keys, duplicate group slots, invalid area combinations, duplicate rungs and unknown schemas.
- Check every Guide cell and evaluated ranking against the source mapping.
- Keep owner-preference seeds separate from evaluation results.
- Verify Leads starts with Opus medium on Claude Code, then the best Codex rung when both are signed in.
- Prefill only signed-in harnesses and leave unevaluated work empty except for the dated owner preferences.
- Preserve the provisional `mobile-ui` mapping and first-candidate ordering without automatic alternation.
- Reject fast tiers, disguised fast variants and effort above high on every candidate rung.
- Reject production and test work when their required capability tags are missing, regardless of the model name.
- Verify the initial Haiku and Luna metadata yields the intended permissions without name-based branches.
- Accept an unfamiliar small model with approved tags from a harness profile and reject missing, unknown or unapproved tags.
- Require every tag on a mixed assignment and prevent a research label from authorising production edits.
- Treat verified aliases of one model as the same identity across harnesses.
- Reject unknown identities when a model or vendor distinction is required.
- Choose the first eligible rung across same-harness and cross-harness candidates without changing order.
- Exhaust eligible placements of an earlier rung before moving to the next rung.
- Cover no sign-in, missing model, incomplete inventory, exhausted quota, blocked account and no eligible machine as distinct earlier-rung reasons.
- Fall through empty or exhausted ladders in scope order without adapter-default fallback. Fail clearly only when no level supplies an eligible rung.
- Keep Guide winners unchanged when Defaults falls to another harness or a user adds an unevaluated rung.
- Cover conditional test-writer rungs, deterministic pair selection, a same-model conflict and a later builder-model change.
- Cover the non-author review rule, a scoped exception, whole-flow effort and a missing additional reviewer.
- Resolve inherited group slots and exact work overrides, including infrastructure and screen leads in all three lead roles.
- Change a group without overwriting explicit work overrides at that same scope, including overrides that equal the inherited ladder.
- Verify scope precedence for group and work ladders: project, repository, service, then shipped.
- Place a repository work override inside a project with its own group or work override and verify the project ladder wins.
- Verify a repository group override masks a service work override without altering the stored service record.
- Remove the project override and observe the repository ladder, then remove the repository override and observe service defaults, then remove the service ladder and observe the projected shipped seed.
- Exhaust every placement and rung of an explicit project ladder before trying the repository ladder. Then try service defaults and the projected shipped ladder only when the preceding level cannot supply an eligible rung.
- Exercise an empty project, repository and service ladder separately. Verify fallback reaches the next eligible level without removing or rewriting the empty override.
- Keep an unusable exact work override and an eligible group ladder at the same scope. Verify fallback tries the next level instead of that same-scope group ladder.
- Keep an eligible project group override above a repository work override and verify the project wins. Make the project ladder unavailable and verify the repository work override supplies the fallback.
- Reject lower-level rungs that violate capability, effort, tier, paired-model or review constraints. Fail with all level and rung reasons when no valid candidate remains.
- Resolve a later assignment after the higher-level override becomes available again. Verify it starts at the highest level instead of pinning the earlier fallback.
- Remove a work override and resume group inheritance without merging rungs from the old override.
- Preserve saved ladders across a shipped update and apply accepted group changes only to inheriting work.
- Remove a capability in an update and verify an affected saved rung immediately becomes ineligible.

### Server and contract tests

- Save group and work-ladder edits atomically and verify the service watch and both projections agree.
- Exercise stale settings, changed inventory, changed list or profile versions and request-key replay.
- Race first-run fills from two pages and prove only one saved fill wins without overwriting edits.
- Change a group through the contract and prove explicit work overrides at the target scope survive unless explicitly removed.
- Save and reload each scope in its own durable record and verify that scope resets never modify another record.
- Reject persistent scope writes from leads, client credentials and users without settings authority.
- Change a repository ladder and verify inherited project watches update while an overriding project's stored ladder remains unchanged.
- Race a start with a project or repository override update and verify its durable resolution uses one consistent set of revisions.
- Race a fallback launch with an edit to a skipped override and an edit to the replacement scope. Verify its resolution and attention items use one consistent set of scope revisions.
- Exhaust project and repository overrides, then start from service defaults. Verify the durable resolution records both skipped override keys, their revisions and reasons, and the actual replacement selection.
- Fall back from an empty or exhausted service default to the shipped list. Verify a durable attention item names the service choice, its failure reason and what ran instead.
- Verify each unusable saved ladder produces an attention item atomically with the resolution and command. Skip absent scopes without attention items and preserve all saved ladders.
- Delay launch confirmation and verify attention items say selected or starting. Report the verified replacement and verify the same items then show what ran. Refuse all levels and verify they say nothing ran.
- Replay a launch and retry after a definitive quota refusal. Verify immutable attempts retain the fallback chain and update the same attention items without duplicates. Reconcile an uncertain outcome before trying a lower level.
- Launch 100 independent tasks against one unavailable project group slot. Repeat with 100 Git-message jobs against one unavailable Small jobs override. Verify each batch has one open item with 100 distinct launch histories and their own reasons, attempts and replacement outcomes.
- Race independent launches against the same unavailable repository group slot from two inheriting projects. Verify the uniqueness constraint coalesces them into one item. Verify a different scope, override key, group slot or revision produces a separate item.
- Replay those launches and deliver their confirmations out of order. Verify the launch count does not grow and each confirmation updates only its own attempt. Append a definitive-refusal retry under its original launch without losing the earlier replacement history.
- Restore eligibility for only one of several affected contexts. Verify the item stays open. Verify a fresh check covering every affected context marks recovery with evidence but makes no claim that work ran.
- Make the same override revision unavailable after recovery. Verify the same item reopens with a new occurrence and preserves its earlier history. Verify acknowledgement and successful fallback alone cannot close it.
- Replace or remove the override and verify the old item closes as superseded or removed. Verify an unavailable replacement revision receives a distinct item. Race recovery with a new failure and a scope edit to prove stale evidence cannot close the current condition.
- Exercise scope fallback through worker starts, project starts, repository-agent starts, governed task reuse and `MachineCall.GenerateText`. Verify each path records the same fallback and attention information without weakening its enforcement gate.
- Derive repository context from the saved project and reject an unrelated project/repository pair.
- Start a repository agent without a project, a new project's first lead and a Git-message job, and verify each uses its documented scope context.
- Migrate approved project choices exactly once and leave repository overrides absent.
- Verify old service and project settings writes cannot clear scoped model records.
- Verify migrations preserve global choices, approved project choices, lead inheritance and the Git-message ladder with its actual saved order.
- Verify invalid legacy efforts remain visible but cannot launch.
- Verify an older settings write cannot clear the new defaults.
- Exercise worker, project, repository-agent and Git-message resolution through the same policy.
- Send Git-message generation through `MachineCall.GenerateText` with the resolved scope, explicit model and effort, exact sign-in binding, `writes_messages` requirement and shared launch policy. Verify the temporary session enforces that policy before prompting.
- Refuse Git-message generation on a client advertising only legacy `GenerateText` support or only `StartAgent` policy enforcement. Verify no generation call is sent and no session starts.
- Reject a governed `GenerateText` call with a missing policy, missing capability tags, unsupported effort, effort above high or a fast-only adapter before the prompt runs. Verify an omitted sign-in never falls back to the preferred account.
- Return mismatching or unknown observed model, effort, tier or sign-in data, and return a legacy text-only reply. Verify each result preserves the requested attempt, records the refusal and withholds the generated text from commit and pull request flows.
- Verify a matching observed selection permits the generated text. Exercise definitive generation refusals and uncertain outcomes without mutating or duplicating the original attempt.
- Exercise lead assignment, named claims and automatic claims with a low-complexity worker offered a high-complexity task in another work area. Verify incompatible reuse is refused before a holder, reservation or brief is written.
- Verify compatible reuse records a fresh task resolution against current defaults and inventory. Verify automatic claiming skips an incompatible older task and takes a compatible ready task.
- Keep a worker running on exhausted sign-in A while sign-in B offers the same harness, model, effort and tier. Verify a fresh resolution selecting B refuses reuse of A and requires a new worker bound to B.
- Resolve the same selection on another machine and refuse reuse of the original machine's worker. Repeat with a changed credential revision and an unknown local sign-in identity. Verify no holder, reservation or brief is written.
- Finish a task started with a scoped override, then attempt each reuse path for another task. Require a new worker even when the next task resolves to the same model. Reject reuse of the consumed grant.
- Finish a granted task and send its idle worker an ad hoc brief through standalone `message_worker`. Refuse the message whether it omits assignment metadata, references the completed assignment or supplies the next task's metadata. Verify no message, turn or command is queued under the consumed grant.
- Deliver a direct steering message for a valid active assignment after revalidation. Reject stale classification or resolution references, a blocked assignment and missing ad hoc classification metadata before delivery. Race a queued direct message with a task update and verify dispatch refuses the stale resolution.
- Let Defaults select Sol and start a task with a valid exact-choice grant for Opus. Send steering and a clarification through `message_worker` while that assignment remains active. Verify both retain Opus and the recorded authority without consuming the grant again or creating another start.
- Continue an active review with a recorded same-vendor exception after a Defaults edit. Verify the exception still applies to that exact subject. Refuse its use for a changed subject, expanded boundaries, another assignment or a new start.
- Repeat granted continuation with a removed capability, exhausted sign-in, changed credential binding, invalid pair or observed-model discrepancy. Verify each fails current hard eligibility before enqueue and at dispatch. Verify another eligible sign-in cannot authorise the running process.
- Finish a granted task and address a new `post` brief needing a reply to its idle worker. Refuse its wake with missing metadata, the completed binding or the next task's binding. Verify the visible post records the refusal and no notice, message, turn or command is queued under the consumed grant.
- Queue a valid post wake, then complete, reassign or change the classification of its assignment before dispatch. Exercise immediate delivery, reconnect and account-reset queues through `deliverStored`. Verify the stale wake is retired with a durable refusal and cannot bind to the recipient's newer assignment.
- Reply to an open post whose original author has completed or changed its assignment. Verify the automatic wake of that author is refused even when the reply has `needs_reply = false`. Repeat with a still-active granted author and verify clarification retains its recorded selection.
- Address several agents in one post and verify each wake has its own validated continuation binding. Verify a valid recipient can receive the post while an invalid recipient has a recorded wake refusal. Reject a subject `task_id` used as substitute authority.
- Race a valid board wake with assignment completion and a discrepancy report. Verify enqueue and dispatch serialize with those changes. Verify a still-active granted task can receive a clarification through this path without acquiring authority for a new task or process.
- Change an assigned task's kind of work, area, complexity, required capabilities or paired subject before brief dispatch and before completion. Verify the old resolution cannot authorise either action without revalidation.
- Race assignment and brief dispatch with a classification update or a discrepancy report. Verify no stale resolution delivers work and no refused reuse leaves partial writes.
- Prove that sign-in defaults and harness-wide defaults cannot add an unlisted rung.
- Prove that a lead's legacy model fields and `propose_models` cannot bypass user authority.
- Reject a forged grant, an unrelated user message, a grant from another project and a consumed grant for another start.
- Create grants through a user-message control and through the task model card. Verify both record authenticated user authority and the exact task scope.
- Call `GrantModelOverride` directly as a read-only user for a visible task and project start. Refuse exact-choice and same-vendor review grants with `permission_denied` and create no grant or thread note. Repeat through both website controls.
- Allow a user with model-policy write permission for the exact target to issue and consume a grant. Refuse an unrelated scope and a new-project grant without repository creation and initial-policy authority.
- Issue a valid grant, then revoke the granting user's membership or model-policy write permission before consumption. Refuse consumption without a command, note or resolution and leave the grant unconsumed. Race the permission change with issuance and consumption to verify both checks serialize.
- Verify the grant, thread note, model resolution and queued command commit together.
- Replay a granted start after settings change and return the original command.
- Replay a granted start after a permission downgrade and verify current access checks govern disclosure of the saved result. Verify the replay cannot queue new work or authorise a second start.
- Simulate different inventories for two machines and two sign-ins of the same harness.
- Cover disconnected accounts, usage exhaustion, blocked sign-ins, unknown providers and a fast-only Cursor adapter.
- Refuse all rungs with bounded reasons when no placement qualifies. Verify no process command is queued.
- Report a post-command quota refusal, preserve that failed attempt, and resolve a new attempt without mutating the replayed command.
- Verify unknown launch outcomes reconcile before a second process can start.
- Verify profile tags cannot be widened by runtime inventory and record the approved profile revision in each resolution.
- Reject a policy-governed start on a client without the negotiated enforcement capability.
- Check generated bindings, contract compatibility and command size limits.
- Verify requested and observed model discrepancies remain distinguishable in the stored record.
- Reserve a Sol builder and a Luna test writer, then report Luna from the builder after both reservations exist. Verify the discrepancy blocks the builder, invalidates the pair and blocks both completion gates. Its missing writes-code tag must also fail the production-code eligibility check.
- Repeat the late mismatch from the test writer, including an idle progress report and an unknown observed identity. Verify observed identities govern pair validation and a verified alias alone causes no mismatch.
- Report an eligible but different builder model that remains distinct from the test writer. Verify the builder still blocks until recovery validates a new launch.
- Race a mismatch report with task completion and test-artifact delivery. Verify neither a success report nor a clean commit supplies completion credit while blocked, and invalidate credit recorded before the report.
- Verify recovery preserves the requested and observed history, reruns affected work and revalidates the pair. A matching report or reconnect alone must not restore completion credit.

### Browser tests with sample data and the Go server

- Walk path, Agents, Models, Repositories and Done at desk and phone widths.
- Connect one harness, then two, and verify exactly those Guide columns appear.
- Verify Guide has no editing controls and each cell shows a best evaluated model or "Not evaluated".
- Skip Agents and continue through both empty sections to repository setup.
- Verify Defaults is already filled for the signed-in harnesses and exposes all five groups.
- Expand the 37 base keys and the 27 additional lead work-area keys without requiring manual choices for inherited work.
- Verify the owner-preferred Leads ladder differs visibly from the repository-agent Guide result.
- Edit and reorder a ladder, revisit Agents, then return without losing the draft.
- Add a work override, change its group and verify that override remains unchanged.
- Remove that override and verify the work inherits the group's current ladder.
- Disconnect Claude Code and verify a retained Claude-first ladder previews its Codex rung with a clear reason.
- Simulate exhausted quota and a blocked sign-in, then verify the later rung or full failure explanation.
- Cover an unevaluated harness and an explicit user rung that leaves Guide unevaluated.
- Cover test-writer pair constraints and a scoped review exception.
- Verify Models appears immediately after Agents and the same Guide and Defaults page opens from service Settings later.
- Save the initial fill, reload, and verify the same ladders and inheritance in Settings.
- Open project and repository Models settings at desk and phone widths and verify their scope headings, source labels and edit authority.
- Add a repository override and verify an inheriting project names it as its source.
- Add a project override over that repository override and verify the project preview and actual resolution select the project ladder.
- Preview that project from repository settings and verify the masked repository ladder remains saved.
- Exhaust a project override and show its fallback source and reason at desk and phone widths. Verify the saved override retains its Overridden label and the selected lower-level model is visible.
- Repeat with empty and exhausted repository and service ladders. Verify the preview names each skipped override and the selected replacement without claiming it has run.
- Launch through a lower level and open its attention item. Verify it names the override, the reason it could not run and the confirmed replacement. Reload and verify the same item and launch history remain visible.
- Open a coalesced attention item after independent launches used different replacements. Verify the summary labels its latest launch and count. Page through the preserved per-launch outcomes, then verify recovery, reopening and superseded revisions remain distinguishable after reload.
- Use Inherit at project scope and observe repository inheritance, then remove the repository override and observe service inheritance.
- Show an unavailable project override as Overridden with a failure reason rather than an Inherits label.
- Change scopes with an unsaved draft and verify no edit reaches a different project or repository.
- Verify a list update changes Guide while Defaults shows an unapplied comparison.
- Accept a group suggestion and verify explicit work overrides survive.
- Exercise save failure, concurrent edits, session expiry and an uncertain save replay.
- Verify the first project's goal screen has no Git-message picker.
- Verify the Small jobs ladder resolves exactly one automated Git-message writer.
- Use keyboard navigation and a screen reader's labels to identify every ladder editor and ordering operation.
- At 390 pixels, verify readable wrapping, reachable sheet actions and no page-wide horizontal overflow.
- Assert that onboarding, list reads and settings writes make no telemetry request.

The real-server browser walk uses fake harness descriptions and fake sign-ins.
It requires no paid model calls.
Client adapter tests separately verify that the resolved model, effort, tier and required capability policy reach the launch boundary.

## Decisions settled before implementation

The second round settles all eight questions from the earlier draft.
The Leads group uses the owner's Opus-medium preference rather than the earlier proposed Opus-high launch default.
The `mobile-ui` label remains provisional.
Provisional choices do not alternate automatically.
Unevaluated Guide cells have no guessed winner.
Overrides require structured grants.
Git messages use the provisional owner-approved ladder.
Reviews require another vendor unless the user records a scoped exception.
Capability metadata records the conservative Haiku permissions from the evidence.
Validation applies those tags uniformly to every model and harness.
The same-day additions settle page placement and persistent project and repository overrides.
Scope precedence is project, repository, service, then shipped.
The third round records that scope precedence as decision 9.
Decision 10 replaces the earlier fail-on-unavailable recommendation with fallback to the next level.
Each unusable saved ladder raises an attention item that names its reason and what ran instead.
The launch record retains the fallback chain.
No owner question remains open in this revision.
The group-slot representation and conservative update acceptance remain implementation recommendations rather than additional attributed owner decisions.

## Implementation order

Start with the typed work keys, groups, ladders, capability metadata, Guide results and compatibility rules in Protocol Buffers.
Review the profile metadata boundary and the source of each permission.
Generate the contract bindings.
Then implement the versioned list with separate evaluation results, rankings and owner preferences.
Add initial fills, durable project and repository scope records, group inheritance, exact work overrides and the settings migration.
Implement scoped user authority, revision checks and dependent watches.
Implement scope selection before rung selection in the one resolver for launch, paired assignments, every task reuse path and Git messages.
Implement ordered fallback across exhausted levels with durable attention items and the actual replacement history.
Preserve atomic grant consumption, immutable launch attempts and blocking observed-discrepancy recovery.
Update client enforcement and capability negotiation for both `StartAgent` and `GenerateText` before enabling the new policy.
Expose the server's Guide and Defaults projections in sample data, onboarding, service Settings, project settings and repository settings.
Implement the desk table, phone cards, scoped inheritance labels, ladder editors, override-preservation preview and list-update comparison.
Finish with the resolver and contract acceptance tests, browser walks and design contract update.
Telemetry remains outside this implementation.

## Deployment modes, added on 2026-12-08

The owner's [four deployment modes](../modes.md) change the machine scope of availability and previews.
They do not change the approved model preferences, scope precedence, capability rules or fallback policy.

| Mode | Availability and preview behavior |
|---|---|
| Single node local mode (SNLM) | Guide readiness and Defaults availability use the only local client's eligible sign-ins and inventory. A machine selector is unnecessary. A machine-reported login alone does not prove Studio can launch a model. |
| Multi node local mode (MNLM) | Previews identify the client on the local network and its account. The “On machine” selector constrains availability to that client. One client's inventory cannot establish availability on another. |
| Single node remote mode (SNRM) | The hosted server resolves models against the person's one client and its eligible account. The server's installed programs do not supply the client's model inventory. A machine selector is unnecessary. |
| Multi node remote mode (MNRM) | The hosted server resolves across eligible clients and accounts. Previews name the selected machine and account. An explicit machine constraint prevents a later rung from silently moving work to another client. |

The server remains the authority for the projection and the launch in every mode.
The computer displaying the website supplies no inventory merely by opening Models.
