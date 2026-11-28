# Round 1 findings for Sprint 5 server Agents

The register scores first-sight numbering and immutable note replay as separate defects. Two reports describe both, so each combined finding counts once. The work-item split reports form one group. An outcome is assigned to each numbered finding. Reviewer post-build scenarios with no severity are included separately and carry no points.

| Finding | Severity | Design statement | Outcome | Reason |
|---|---|---|---|---|
| architect-r1 1 | Major | A6 | fixed | Item 2 uses exact authenticated terminal evidence for pre-start, same-run and intervening-run cleanup. |
| architect-r1 2 | Major | A6 | fixed | Items 5 and 6 retry from approved admission and fresh inventory without relying on the hub or waiting for a sweep. |
| architect-r1 3 | Major | A8 | fixed | Item 3 makes the first accepted runner note immutable across event numbers. |
| architect-r1 4 | Major | plan | fixed | All four PostgreSQL gates use the required separator from `deploy/test/with-postgres.sh:6`. |
| architect-r1 5 | Major | A19 | fixed | Item 1 owns locked choice lookup and the fixed refusal. Item 7 owns discovery and descriptions. |
| architect-r1 6 | Major | plan | fixed | Items 5 and 6 divide deferred effects and liveness. Items 8 and 9 divide protected delivery and startup. |
| architect-r1 7 | Minor | A8 | fixed | Repeats logic-r1 2. Item 3 reserves the display number before A’s first gap note and preserves it when materializing A. |
| critic-r1 1 | Major | A4 | fixed | Item 5 makes exact-turn note deduplication mandatory and exercises a watermark with more than 256 settlements. |
| critic-r1 2 | Major | plan | fixed | Repeats architect-r1 4. The three workstream commands and integrated gate have the separator and require executed database cases. |
| critic-r1 3 | Major | A8 | fixed | Repeats logic-r1 2. Item 3 freezes gap recovery order and identical and conflicting repeats of a runner note. |
| critic-r1 4 | Major | A18 | fixed | Item 7 distinguishes the 32,768-byte nested bound and 49,152-byte event bound. Pending has an absent result. |
| critic-r1 5 | Major | A9 | fixed | Repeats architect-r1 1. Item 2 accepts the intervening run’s qualifying exact terminal report through the real callback and keeps the producer. |
| critic-r1 6 | Major | A19 | fixed | Repeats architect-r1 5. Item 1 tests a signed-out replacement before the create write. The joined gate observes rollback of all parts. |
| critic-r1 7 | Major | plan | fixed another way | Repeats architect-r1 6. Item 9 marks the one-plan split unreviewed, moves broad scenarios to the joined sprint gate, and names a deterministic create rollback fixture. |
| critic-r1 8 | Minor | H5 | fixed | Repeats threat-r1 3. Item 5 uses OTHER for ordinary done with missing evidence and reserves HISTORY_RESTORED for repair. |
| critic-r1 9 | Minor | plan | fixed another way | Item 3 checks malformed identifiers. Item 8 marks binary sentinel normalization unreviewed and tests it through dispatch. |
| logic-r1 1 | Major | A9 | fixed | Repeats architect-r1 1. Item 2 uses the valid exact terminal report, with stale-stream and wrong-tuple controls and no new Link lookup. |
| logic-r1 2 | Major | A8 | fixed | Item 3 keeps the first-sight item number and tests visible revisions, snapshot order and immutable notes. |
| logic-r1 3 | Major | A4 | fixed | Items 1, 2 and 4 store the goal with no active turn until start. A cancel of the saved inactive goal is an empty no-op. |
| logic-r1 4 | Major | A6 | fixed | Repeats threat-r1 2. Items 1 and 6 keep both exact intent keys and protect the known attribution, pointer and hold. |
| logic-r1 5 | Major | H5 | fixed | Item 5 tests ordered prompt and both cancellation notes without changing the active turn or ledger. |
| logic-r1 6 | Major | plan | fixed | Repeats architect-r1 6. Item 1 owns the early choice and intent rules. Items 5, 6, 8 and 9 freeze separate boundaries. |
| logic-r1 7 | Minor | A11 | fixed | Item 5 samples database time under lock and tests a production tick against the saved deadline. |
| logic-r1 8 | Minor | A6 | fixed | Items 1 and 4 observe the first owner time and requester across a later retry and automatic cleanup. |
| threat-r1 1 | Major | H7 | fixed | Items 1 and 7 impose a machine-locked limit of 64. Item 5 tests both feed bounds at capacity. |
| threat-r1 2 | Major | H7 | fixed | Items 1 and 6 key stop intent and pointer by machine, agent and start and close only the confirmed tuple. |
| threat-r1 3 | Major | H5 | fixed | Item 5 pins ordinary versus repair reason with the original done ledger outcome. |
| threat-r1 4 | Major | A6 | fixed | Item 2 requires stopped cleanup evidence before the interrupted start result’s watermark closes. |
| threat-r1 5 | Major | A18 | fixed | Repeats critic-r1 4. Item 7 checks nested and complete budgets separately and preserves the accepted cut description. |
| threat-r1 6 | Major | plan | fixed | Repeats architect-r1 6. Each of the four reducer, liveness, protected delivery and startup boundaries has its own frozen observations and mutation. |
| threat-r1 7 | Minor | H5 | fixed | Repeats logic-r1 5. Item 5 retains both kinds of cancellation note and the original ledger entries. |
| threat-r1 8 | Minor | A8 | fixed | Repeats architect-r1 3. Item 3 consumes repeated permission notes and keeps the original number, revision and subject. |
| threat-r1 9 | Minor | A20 | fixed | Item 3 uses a revision-zero empty sender and a separate legal populated snapshot. |
| architect-r1 P1 | Check | A6 | post-build check | Observe group exit, durable refusal, one matched release and an attempt before the first sweep. |
| architect-r1 P2 | Check | A8 | post-build check | Delay interleaved frames, replay output and refresh. Require exact bytes and a complete terminal barrier. |
| architect-r1 P3 | Check | H7 | post-build check | Restore, lose Welcome and replay inventory. Require exact cleanup and a still-active turn for a done prompt without terminal evidence. |
| architect-r1 P4 | Check | A21 | post-build check | Check bounded removal, surviving identities and both request encodings through real handlers. |

## Round points

Each duplicate group is charged once at its highest severity, to the representative finding’s design statement. The plan statement carries review-only build or transport gates.

| Design statement | Points |
|---|---|
| A4 | 6 |
| A6 | 10 |
| A8 | 6 |
| A11 | 1 |
| A18 | 3 |
| A19 | 3 |
| A20 | 1 |
| H5 | 6 |
| H7 | 6 |
| plan | 7 |
| Total | 49 |

## Stuck statements

None. A6 has the most points, with 10 of 49. A statement needs at least 12 points and at least 30 percent of the round.

## Mechanisms that received multiple major findings

- Release correlation had three independent reviews. The release-only run comparison was the wrong mechanism. Item 2 uses exact authenticated terminal evidence and the sender’s durable refusal of that start. Binding a producer remains a separate operation.
- Thread output coupled identity allocation to materialization. That allowed both a changed item order and a repeated note. Item 3 reserves identity and number before rendering and keeps a note immutable.
- The stop command pointer used a partial key. An exact tuple is necessary to preserve independent cleanup and the original owner stop.
- Settlement fanout relied on optional deduplication and an unenforced ceiling. Use exact-turn note bounds and enforce the machine capacity before creating a hold. Freeze the ordinary and repair cases independently.
- Router and composition plus cross-part state made the original build boundary too broad. The plan separates the router and composition and reuses the sprint gate for assembled state. Inventory invokes the separately frozen settlement reducer. This keeps the plan at nine medium items.

## Requests received from the other planners

| Requesting plan | Delivery or refusal |
|---|---|
| Server Link | Items 6 and 9 install the seven Agents report routes and five settlements, Agents before Projects at the fresh cutoff, and one `AllowAgentStart` provider. Item 5 handles ready admission, promotion and sweep, and proves two replacements and the 64-lead bound. Item 7 preserves root. Item 9 owns app fixture edits and coordinates transport mutations with the orchestrator. |
| Server Projects | Items 1 and 2 implement the two lifecycle interfaces, shared lock, final-held count, fixed choice error, immutable start, branch and release. Items 5 and 6 preserve unoffered starts, pending stops and unknown cleanup gates. Items 8 and 9 install three routes, decoded cap, exact discovery, migrations and removal, and update both repository refresh fixtures. The joined gate supplies the real lifecycle and an isolated database fault. It declines a production bind fixture. Item 7 offers a root accessor to Link and declines a separate public presence flag because Projects can use Link’s combined current-root read. |
| Client Runner | Items 2–7 match exact producer and turn, allow older or unknown qualified cleanup, retry attributed stops, select the freshest description and preserve late historical output without reviving a lead. |
| Website | Items 1–5, 7 and 8 provide the exact lead fields and thread barrier, stable choices and replacement watches, offline stop, three keyed actions and the SendMessage caps. Item 9 advertises both names only when mounted. The joined gate keeps two failed machine command kinds and verifies local restore feedback. |
| Stack Checks | Items 3 and 5–9 supply snapshot and thread order, distinct liveness cases, bounded removal and guarded SendMessage encodings. App fixture files and active report counts belong to item 9. The deadline proof in item 5 names `agents.created_at` for disposable database aging and the production sweep ticks every 30 seconds. The joined gate covers the real handlers. |

## Plan patches for this round

- How the server keeps the lead and its checkout, Key decisions, Workstreams and Rollout order.
- Implementation details, including build evidence and the affected Done when, task and verification rows.
- Item 1. The lead, first turn and occupied slots.
- Item 2. Start, turn end, cleanup, run change and removal.
- Item 3. Thread output and scoped delivery.
- Item 4. Send, cancel and stop requests.
- Item 5. Ordinary results and stop delivery.
- Item 6. Fresh held starts and the start gate.
- Item 7. Choice records, machine facts and the two collection watches.
- Item 8. Protected routes and the shared watch refresh.
- Item 9. Application composition and lifetime, including the joined sprint gate.
- Integrated verification and Post-build checks on the integrated candidate.
- Traceability, Execution sizing and Attack log.

## Top finding

Finding architect-r1 1 was a major. A valid release from an unbound start or an intervening run could strand a checkout. Two other reviewers independently identified the same gap.

## Reviewer verdicts and grades

| Reviewer | Verdict | Grade | Blockers | Majors | Minors |
|---|---|---|---|---|---|
| Architect | Revise | 6/10 | 0 | 6 | 1 |
| Critic | Revise | 6/10 | 0 | 7 | 2 |
| Logic | Revise | 6/10 | 0 | 6 | 2 |
| Threat | Revise | 5/10 | 0 | 6 | 3 |
