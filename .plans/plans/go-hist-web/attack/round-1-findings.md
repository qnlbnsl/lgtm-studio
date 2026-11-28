# Round 1 findings for the website history plan

The findings were checked against the current source, the reviewed plan, the history design at `5d8d91db`, and rulings 1 to 15 dated 2026-11-28. The earlier plan is preserved in [the review snapshot](plan-v1.md).

| Identifier | Severity | Statement | Outcome | Reason |
|---|---|---|---|---|
| critic-r1 1 | Blocker | plan | fixed | Item 6 deletes the old watch test with the field, as ruling 1 requires. Its struct literal would fail to compile after regeneration. `src/contracts/review_a_test.go:44`. |
| critic-r1 2 | Major | plan | fixed | Repeats logic-r1 2. Item 1 retires the old cases and reads before either program changes. |
| critic-r1 3 | Major | H12 | fixed | Bell items keep their selection by identity. Removing the focused scan leaves Enter inert. The old handler activates by position. `src/frontend/src/ui.tsx:190`. |
| critic-r1 4 | Major | H8 | fixed | The first upstream Welcome and terminal row are observed before the relay permits a second admission. The old observer only marks Welcome after downstream delivery. `src/linktest/relay_test.go:279`. |
| critic-r1 5 | Major | H6 | fixed | Mark 11 lies inside retained events 11 to 13. An audit installed after setup isolates the ordered effects of 12 and 13. The existing audit reads the entire table. `src/linktest/outbox_test.go:257`. |
| critic-r1 6 | Major | plan | fixed | Ruling 6 supplies the builder's file limits through the task and removes the manifest prerequisite. The linked epic row already exists. `.plans/epics/go-rewrite/epic.md:184`. |
| critic-r1 7 | Minor | H3 | fixed | A keyed result drop survives the timed scan probe. The test checks both rows after the cut and before restored admission. The fixture currently replaces the caller's drop predicate. `src/linktest/command_fixture_test.go:50`. |
| critic-r1 8 | Minor | plan | fixed | The inventory names the waiting-replay parent, the relay cases, and the exact frozen files. The parent uses the shared Hello before entering its fencing subcase. `src/linktest/sprint_four_waiting_test.go:74`. |
| critic-r1 9 | Minor | H12 | fixed | A browser clock fixed before load controls both timestamps. The cases prove both age forms and the mixed count and actions. `src/frontend/src/lib.tsx:199`. |
| logic-r1 1 | Blocker | plan | fixed | Item 6 changes the additive test's temporary requirement to the number and name reservations while preserving its field 20 and watch proofs. The reviewed Contract test required the live field. `.plans/plans/go-hist-contract/plan.md:172`. |
| logic-r1 2 | Blocker | plan | fixed | Rulings 1 and 2 place the retirement before the program builds. They require PostgreSQL gates after retirement, Server, paired proof and reservation. The old paired run reads the removed column. `src/linktest/sprint_four_run_test.go:115`. |
| logic-r1 3 | Major | H12 | fixed | Repeats critic-r1 3. The keyboard proof covers reorder, disappearance, inert Enter and deliberate restart selection. |
| logic-r1 4 | Major | H1 | fixed | A client-owned checkpoint holds before the first fresh append. The stopped real client has exact next and no retained events. The existing relay hold can only observe an event after append. `src/linktest/relay_test.go:337`. |
| logic-r1 5 | Minor | H3 | fixed | The follow-up scan waits for both report acknowledgments and Online. A fresh stream starts with both flags false. `src/server/internal/link/presence.go:105`. |
| logic-r1 6 | Minor | H12 | fixed | The in-page sample runs its own timer and proves a saved removal and a subsequent snapshot. The controlled watch case alone cannot exercise the engine. `src/mock-server/src/engine.ts:58`. |
| logic-r1 7 | Minor | plan | fixed | Repeats critic-r1 8. The inventory also names both frozen field-19 tests and the final additive assertion edit. |

## Severity points and stuck statements

The scoring counts a blocker as nine, a major as three, and a minor as one. A group of duplicate findings counts once at its highest severity.

| Statement | Groups | Points |
|---|---|---:|
| plan | critic-r1 1, logic-r1 1, logic-r1 2, critic-r1 6, critic-r1 8 | 31 |
| H1 | logic-r1 4 | 3 |
| H3 | critic-r1 7, logic-r1 5 | 2 |
| H6 | critic-r1 5 | 3 |
| H8 | critic-r1 4 | 3 |
| H12 | critic-r1 3, critic-r1 9, logic-r1 6 | 5 |
| **Total** | **13 groups** | **47** |

The stuck statement is `plan`, with 31 of 47 points, or 66 percent. No other statement reaches 12 points.

The findings exposed two faulty transitions in one rollout mechanism. The old paired cases stayed active past the change they forbade. The field reservation also happened while two distinct Contract tests still depended on the old field. The rulings place retirement ahead of the behavior changes and require the schema and its remaining test references to change together.

The top finding was logic-r1 2, a blocker. Without retirement, the PostgreSQL gate still reaches the obsolete stop assertions and warning-column query during the program transition.

## Patched plan headings

- **What changes for a machine after a restore**, **Why the bell uses the machine watch**, **Workstreams**, and **Rollout order** record the amended behavior and the retirement and reservation boundaries.
- **Implementation details**, workstream 1, pins the ordinary offline detail, online count, removal confirmation and pairing dialog. Workstream 2 adds stable selection and deterministic age and sample-expiry checks.
- **Implementation details**, workstream 3, records the retirement, the H1 and H6 checkpoints, the strengthened H3, H5 and H8 tests, and the new H13 waiting-result and pending-run cases. Workstream 4 retires the remaining warning tests in the reservation item.
- **Existing tests and frozen files**, **Rollout detail**, and **Post-build checks** record the test ownership, boundary commands and reviewer follow-ups.
- **Traceability**, **Guardrails triggered**, **Execution sizing**, and **Attack log** reflect the amended design, six units, bounded writes and grouped findings.

## Requests from the other plans

| Source | Response in this plan |
|---|---|
| Contract, website and paired proofs. | Items 2 and 3 remove the warning reads and use field 20. Item 1 retires the old paired cases while retaining revision 1 and corruption. Items 4 and 5 add H1 to H8 and H13. Item 6 updates the transitional descriptor assertion and removes the old warning tests with the field. |
| Server, paired readiness and fixtures. | Item 1 removes the `RestartMidDrain` warning read and populates every scripted Hello in the named fixtures. It keeps the run pair separate from the two mutable observations. Items 4 and 5 consume the admitted mark, command ledger and watch. Item 6 reserves the former warning after Server stops setting it. |
| Client, paired recovery and controls. | Item 1 retires the old missing-history and incompatible-mark stops and keeps the real required-payload corruption case, the revision 1 refusal and the damaged-receipt controls. Items 4 and 5 add the amended paired cases. The H1 callback request is in the fold result. |

## Reviewer verdicts and follow-up checks

| Reviewer | Verdict | Grade |
|---|---|---|
| Critic | Revise. | 6 out of 10. |
| Logic | Revise. | 6 out of 10. |

The reviewers' separately listed follow-up checks appear under **Post-build checks**. They cover the mixed bell and keyboard behavior, malformed records, repeated restart and folder cases, the lost Welcome and standing command, and boundary receipts. The two reviewer blocks on the lost Welcome are reconciled with ruling 9 and the earlier admission fence in H8. These follow-ups were unnumbered and do not add severity points or finding outcomes.
