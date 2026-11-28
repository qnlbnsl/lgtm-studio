# Round 1 findings for the server history plan

The planner, all three reviewers and the fold planner work for one vendor. The 2026-11-28 fold applies the amended history design and the orchestrator’s rulings. The scores below use the design reference the reviewers gave for each primary finding.

## Findings and outcomes

| Finding | Severity | Design | Outcome | Reason |
|---|---|---|---|---|
| architect-r1 1 | Major | H7 | fixed | Apply the common raise-then-reset rule from ruling 8 with separate higher pending and staged cases. The old fences are in `src/server/internal/link/admission.go:65–77`. |
| architect-r1 2 | Major | H5 | fixed | Land the reset and Projects mapping together, with a real waiting-call proof. The current hook in `src/server/internal/app/projects_hooks.go:19` reaches the default in `src/server/internal/projects/reports.go:103`. |
| architect-r1 3 | Major | plan | fixed | Rulings 1 and 2 put retirement and the Client commit ahead of the Server and require the PostgreSQL whole-tree gate there. The paired package uses the database setting in `src/linktest/fixture_test.go:27`. |
| architect-r1 4 | Minor | H3 | fixed | Repeats critic-r1 2. The durable send decision governs a lost marker reply. A sticky bit removes the proposed `dispatched` fallback and assignment copy. |
| architect-r1 5 | Minor | H7 | fixed | Specify confirmed-commit logging and add a raise lost-reply observation. The existing unknown-commit path returns before Welcome, at `src/server/internal/link/handshake.go:238–245`. |
| architect-r1 6 | Minor | H12 | fixed | Specify the ordered reference and current-list delivery. Add the delayed-watch control for `src/server/internal/watch/watch.go:119–174`. |
| architect-r1 7 | Minor | plan | fixed | Repeats the schedule in critic-r1 5. Send one command before holding the next claim. The writer cannot overlap those turns at `src/server/internal/link/stream.go:103–119`. |
| critic-r1 1 | Major | H8 | fixed | Ruling 9 replaces the proposed fresh-event gate with the first client frame. Test Welcome loss after the send returns from `src/server/internal/link/handshake.go:256`. |
| critic-r1 2 | Major | H3 | fixed | Ruling 10 counts a durable decision before transport. Test both bit values and confirm how they affect reset and the bell. The live send fence remains in `src/server/internal/link/outbox_send.go:131–175`. |
| critic-r1 3 | Major | plan | fixed | Repeats architect-r1 3. The handoff names scripted and real-client replay cases and expects paired execution at the Server gate. |
| critic-r1 4 | Major | plan | fixed | Ruling 15 accepts a compiler error for a missing member. The plan identifies each item's red observation and records the actual diagnostic when compilation is the red state. |
| critic-r1 5 | Minor | H3 | fixed | Use a feasible single-writer hold and put a queued scan behind the handed scan. Its original identifier goes out and finishes after reset releases the same-kind head. See `src/server/internal/link/outbox_claim.go:81–90`. |
| critic-r1 6 | Minor | H7 | fixed | Fail the admitting callback after the raise visits covered stages, then retry. The mark, rows, incumbent, feed and log have explicit observations against the transaction at `src/server/internal/link/presence.go:54–129`. |
| critic-r1 7 | Minor | H12 | fixed | Name the signed-in fixture with commands and presence, and run and join expiry with its first pass held through arrival. See `src/server/internal/link/outbox_integration_test.go:459–479`. |
| critic-r1 8 | Minor | plan | fixed | Apply rulings 7 and 14. The plan records thirteen launches and the unmet cross-vendor rule. The orchestrator owns dispatch under the dated allocation. |
| logic-r1 1 | Major | H8 | fixed | Repeats critic-r1 1. The stream-local gate preserves queued work after the server writes a Welcome that the client never receives. |
| logic-r1 2 | Major | H6 | fixed | Apply ruling 8 and add the two fit-mark reset cases to H13. Keep their own readiness gates. The fit-branch refusal is distinct from the raise seam in architect-r1 1. |
| logic-r1 3 | Major | H3 | fixed | Repeats critic-r1 2. Ruling 10 accepts the committed decision even when a replacement prevents transport. The test pins the terminal and wire observations. |
| logic-r1 4 | Major | plan | fixed | Give `TestStagedResultSurvivesRestartAndSweep` its same run with acknowledged 5 and last 9 at `src/server/internal/link/settlement_v2_test.go:66–91`. Preserve the stage, payload, attempt and callback assertions. |
| logic-r1 5 | Minor | H12 | fixed | Repeats architect-r1 6. Keep the foundation watch contract, with a delayed reader that observes the current list at both ordered references. |
| logic-r1 6 | Minor | plan | fixed | Repeats architect-r1 3. The handoff lists the older client cases separately from Website fixture work. |

## Proposed post-build checks

The reports recorded these as checks without a severity. Each scenario and its expected result is in the plan’s Post-build checks section.

| Finding | Severity | Design | Outcome | Reason |
|---|---|---|---|---|
| architect-r1 P1 | Unscored | H7 | post-build check | Observe the mark and admitted run’s own replay gate when earlier fences exceed the raised mark. |
| architect-r1 P2 | Unscored | H5 | post-build check | Observe command, operation, mark and feed rollback with a real waiting folder call, then retry. |
| architect-r1 P3 | Unscored | H3 | post-build check | Observe the durable marker, dispatch and frame outcomes across commit and replacement faults. |
| architect-r1 P4 | Unscored | H12 | post-build check | Drive expiry, retry and a delayed watch under the ordered-reference contract. |
| architect-r1 P5 | Unscored | plan | post-build check | Record actual execution of the integrated PostgreSQL suites. |
| critic-r1 P1 | Unscored | H8 | post-build check | Withhold an already sent Welcome and verify the preserved command on redial. |
| critic-r1 P2 | Unscored | H3 | post-build check | Repeats architect-r1 P3. Confirm actual frames and retained markers across the fault windows. |
| critic-r1 P3 | Unscored | H7 | post-build check | Observe rollback when a later admission callback fails after the raise. |
| critic-r1 P4 | Unscored | H12 | post-build check | Repeats the expiry part of architect-r1 P4 and adds startup departure. |
| critic-r1 P5 | Unscored | plan | post-build check | Repeats architect-r1 P5 and includes browser replacement checks. |
| logic-r1 P1 | Unscored | H3 | post-build check | Use one send budget across both writes and verify the permit is released on failure. |
| logic-r1 P2 | Unscored | H5 | post-build check | Observe the distinct waiting folder calls on one machine across rollback and reset. |
| logic-r1 P3 | Unscored | H12 | post-build check | Observe two equal-time failures and a retry winning before the expiry lock. |
| logic-r1 P4 | Unscored | H12 | post-build check | Exercise more than one expiry page with busy machines ahead of a due machine. |
| logic-r1 P5 | Unscored | H7 | post-build check | Carry issue 1714 as the nonblocking machine-scope check. |

## Points by design statement

A minor is one point, a major is three, and a blocker is nine. Each group counts once at its highest severity under the primary finding’s reported statement.

| Statement | Primary findings | Points |
|---|---|---:|
| H3 | critic-r1 2 and 5 | 4 |
| H5 | architect-r1 2 | 3 |
| H6 | logic-r1 2 | 3 |
| H7 | architect-r1 1 and 5, and critic-r1 6 | 5 |
| H8 | critic-r1 1 | 3 |
| H12 | architect-r1 6 and critic-r1 7 | 2 |
| plan | architect-r1 3, critic-r1 4 and 8, and logic-r1 4 | 10 |
| **Round total** | **14 distinct scored groups** | **30** |

The remaining checks carry zero points. No statement is stuck. The plan has 10 points, which is one-third of the round and below the 12-point threshold.

## Mechanisms reviewed

- Two major findings touched the old admission comparison. Remove its history refusals and use the amended comparison for both the fit-mark and raise cases. The earlier boundary is evidence for reset, and the admitted run still uses its own replay threshold.
- Two major findings challenged handoff classification. Retain one sticky decision and the existing transport fence. Ruling 10 resolves the policy, including the live no-frame case. The fold removes the fallback to the per-attempt dispatch flag.
- Two major reports challenged the same split gate. The rulings replace the split with a retirement step, Client commit, and whole-tree PostgreSQL proof at the Server boundary.
- The delayed watch uses the foundation’s current-record contract. Historical per-reference payloads and guaranteed reconciliation logs after an unknown commit are outside this plan.

## Requests received from the other plans

| Plan | Answer |
|---|---|
| Contract | Workstream 2 reads all three counters from signed Hello and returns the admitted mark. H9 includes contradictory pairs, bounds and authentication precedence. Ruling 8 supersedes the original request to preserve predecessor refusals. The listed admission, result, migration and warning tests are adapted. The Server owns the server-only terminal state and sets field 20 through WatchClients. |
| Client | Workstream 2 returns the final mark, including a raise to at least acknowledged. The latest known run keeps its original first while the counters can advance. The post-Welcome wait relies on the amended Client saving its history before its first frame. |
| Website | Workstream 4 uses a signed-in watch with controlled expiry and observes retry, removal, and the queued-before-failure case. Workstream 2 supplies H9. Workstream 3 confirms `folder_operations(id, machine_id, command_id, state, failure, reply)`, the open-row scope and fixed no-answer error. The Server keeps the requested table and fixture read anchors and removes its field 19 writer before reservation. The result lists both directions of this seam. |

## Plan patches

- **A machine can reconnect after either side loses history**, **Key decisions**, **Workstreams**, and **Rollout order**. State the revised recovery behavior and the Server landing boundary.
- **Implementation details**, workstreams 1 to 4 and the Server rollout detail. Apply the handoff, admission, first-frame, folder and watch changes to their tasks and tests. Name the frozen changes and the expected red diagnostics.
- **Post-build checks**. Carry the reviewers’ fault, competition, watch and integration observations.
- **Traceability**. Map H13 and the amended whole-tree gate.
- **Execution sizing** and **Attack log**. Record the joined Server landing, the same-vendor count and the completed round.

## Top finding and reviewer verdicts

The top finding is **logic-r1 2**, a **major**. A restored history can fit the saved mark while an older pending run or waiting result is ahead of it. The old refusal could prevent a valid machine from reconnecting indefinitely. Ruling 8 and H13 make that cell a reset with admission.

| Reviewer | Verdict | Grade |
|---|---|---|
| Architect | Revise | 6 out of 10 |
| Critic | Revise | 6 out of 10 |
| Logic | Revise | 6 out of 10 |
