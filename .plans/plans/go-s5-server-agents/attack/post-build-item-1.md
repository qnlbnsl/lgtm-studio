REVISE

The Agents migration accepts a zero thread head and state barrier for a lead that already has a saved goal at revision 1.

### post-item-1 1 (MINOR)

The database counter check admits zero for both revisions, although item 1 requires positive counters and creates every lead with a visible goal. Confirmed live against the unmodified migration, PostgreSQL accepted an update to both revisions and read back a thread head of 0, a state barrier of 0 and a goal revision of 1. If a later state write resets both counters, a replacement thread snapshot can advertise a head older than an item it contains, and the website can treat the lead's state as ready at revision zero. Require positive values for the two saved lead revisions, preserve the barrier's upper bound, and test both zero values against a lead with its goal. The plan's synthetic empty watch can still use revision zero. (plan, A20) [Counter check](../../../../src/server/internal/agents/migrations/0001_agents.sql#L36) [Frozen counter assertions](../../../../src/server/internal/agents/records_test.go#L86) [Plan invariants](../plan.md#L89) [Empty watch fixture](../plan.md#L156)

### post-item-1 2 (MINOR)

Item 1 leaves the exact stop-intent lookup to its callers. By reading, the file provides an insert or update and three command or delete operations, while the plan also assigns the exact lookup to item 1. If a later release caller queries by agent or start alone, it can select the attribution or unknown-start flag from another valid intent and take the wrong release branch. Provide a shared lookup keyed by machine, agent and start. Exercise it with the existing same-agent, same-start and cross-machine controls. (plan, A6) [Plan boundary](../plan.md#L112) [Implemented operations](../../../../src/server/internal/agents/stop_intents.go#L12) [Release branch](../plan.md#L130) [Overlap fixtures](../../../../src/server/internal/agents/records_test.go#L427)

### post-item-1 3 (MINOR)

The frozen migration test accepts a foreign key that lets an agent answer open an active turn. Confirmed live, changing the generated reference to select any item whose number equals its turn passed all five frozen test roots. The current migration correctly selects user items. The test tries a target with no item, so a future regression would let an answer at item 2 and turn 2 satisfy a working lead's active turn. Add a non-user item at the candidate turn, require rejection, and retain the user-item success control. (plan, A4) [Generated user turn and foreign key](../../../../src/server/internal/agents/migrations/0001_agents.sql#L60) [Frozen assertion](../../../../src/server/internal/agents/records_test.go#L99) [Plan invariants](../plan.md#L89)

### post-item-1 4 (MINOR)

The frozen capacity test accepts counting only rows whose folder hold is set. Confirmed live, that isolated mutation passed all five frozen test roots. The current query correctly includes starting, working and idle rows independently of the flag. All live fixtures have the flag set, so a future predicate regression could admit another project at capacity if the hold projection cleared before the lead became final. Add a live row with its hold clear to the count fixture and require it to occupy a slot until it becomes final. (A19) [Capacity query](../../../../src/server/internal/agents/lead.go#L19) [Frozen state matrix](../../../../src/server/internal/agents/records_test.go#L314) [Contract predicate](../../../../src/contracts/proto/lgtm/v1/projects.proto#L175)

**Grade.** 8/10.

### Post-build scenarios

The plan and the latest pre-build register mark no unreviewed fix in item 1. The register assigns the unreviewed split and binary marker normalization to items 9 and 8 respectively. The following observations cover item 1's part of the integrated scenarios. [Register](round-1-findings.md#L20) [Scenario matrix](../plan.md#L353)

| Scenario | Observation |
|---|---|
| Stop before spawn, intervening-run cleanup and same-run reconnect (A6, A9, H8). | Confirmed live, losing the stop-command match preserved the active pointer and deleting one unknown tuple preserved the known lead's hold. Group exit, durable refusal, report replay and a reconnect attempt before the sweep require the joined candidate. |
| Delayed thread frames and lost acknowledgement (A8, A20). | Confirmed live, reopening the Store retained the verbatim goal at item 1 and revision 1. The delayed watcher, ordered output, terminal barrier and session revocation require the joined candidate. |
| Restore before start, lost Welcome and a release rollback (A12, A19, H5, H7, H8). | Confirmed live, an interrupted create left no lead, goal, feed or additional occupied slot. An interrupted projection release retained the occupied slot. A committed projection release freed it. The mark, actual Projects hold, replay and later admission require the real callbacks in the joined candidate. |
| Removal with at least 254 memberships and slot counts (A19, A21, seam 7). | Confirmed live, final held leads counted, final free leads did not, and the second machine's count stayed unchanged on release. The removal fanout and replacement watches require the joined candidate. |
| Protected request limits (A3, A17). | Confirmed live, direct lead creation stored the exact 32,768-byte goal, including its whitespace and multibyte characters. The real protected handlers, binary and browser JavaScript Object Notation boundary refusals require the joined candidate. |

### Pinned code and verification output

The review used commit `3e7c0eaaff4fb0cd520a5b8cbf0b080e55edd700`. The frozen test digest matched. This commit already contains the safe injected errors that correct the builder's two earlier rollback fixture failures. By reading, the Projects caller passes one machine-locked transaction through creation and binding. The lead's transaction timestamp measures that creation, as the builder explains. The Projects row has no separate timestamp. [Builder handoff](../../../../.foundry/go-rewrite/results/s5-agents-1-build.md#L86) [Caller](../../../../src/server/internal/projects/create_project.go#L222) [Projects schema](../../../../src/server/internal/projects/migrations/0002_sprint_five.sql#L1)

- Confirmed live, the plan's compile command `go test ./src/server/internal/agents -run '^$'` printed `ok` and `[no tests to run]`.
- Confirmed live, the Go command from the plan's PostgreSQL wrapper printed `PASS` and `ok` in 0.773 seconds against a disposable PostgreSQL 17.12 instance on a private Unix socket inside the sandbox. Four item 1 roots and all their subtests passed without skips. The other roots in that selector belong to later items and are absent at the pinned commit. [Plan command](../plan.md#L168)
- Confirmed live, `go test -race ./src/server/internal/agents -run '^Test(AgentsMigration|LeadCreationAtomic|AgentHarnessChoiceSelection|CountHeldLeads|LeadStopIntentStorage)$' -count=1 -v` passed all five roots and their subtests without skips. The restored-source rerun printed `PASS` and `ok` in 2.097 seconds.

| Isolated planned mutation | Observed result |
|---|---|
| Overwrite the first start with a different identifier. | Exit 1. The second bind succeeded and replaced the original. [Frozen assertion](../../../../src/server/internal/agents/records_test.go#L69) |
| Store the initial goal at item zero. | Exit 1. The create failed with Structured Query Language state 23514. [Frozen assertion](../../../../src/server/internal/agents/records_test.go#L164) |
| Accept effort from the wrong explicit model. | Exit 1. The refusal and the no-write checks both failed. [Frozen assertion](../../../../src/server/internal/agents/records_test.go#L245) |
| Exclude failed leads that still hold a folder. | Exit 1. The count was 3 instead of 4 on the first failed-held case. [Frozen assertion](../../../../src/server/internal/agents/records_test.go#L335) |

### Commands for the joined candidate

The sandbox run used a native PostgreSQL fixture in place of the Docker wrapper. The pinned commit lacks the Sprint 5 paired fixtures and Agents application composition. The orchestrator owns these commands on the joined candidate, with the reviewed freeze commit supplied as `LGTM_LINK_BASE` for the whole-tree gate. [Joined application checks](../plan.md#L332) [Integrated gate](../plan.md#L351) [Paired command](../../go-s5-stack-checks/plan.md#L109)

```sh
deploy/test/with-postgres.sh -- go test ./src/server/internal/agents -run 'Test(AgentsMigration|LeadCreationAtomic|CountHeldLeads|LeadReportLifecycle|LeadReleaseTransaction|LeadRunPromotion|AgentRemovalProjection|LeadOutput|AgentHarnessChoiceSelection|AgentThread)' -count=1 -v
deploy/test/with-postgres.sh -- go test ./src/server/internal/app -run '^Test(CreateProjectIntegratedAtomicity|CreateProjectProtectedReadLimit|Agent)' -count=1 -v
deploy/test/with-postgres.sh -- go test -v -race -count=2 -timeout 40m ./src/linktest/...
deploy/test/with-postgres.sh -- bash scripts/check-go.sh
bash deploy/test/checks-s5.sh --cutover <candidate-commit>
```
