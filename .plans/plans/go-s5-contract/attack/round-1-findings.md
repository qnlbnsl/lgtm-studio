# Sprint 5 contract findings from round 1

The fold uses the original plan snapshot and the two approved designs. Duplicate rows name their scoring representative.

| Identifier | Severity | Statement | Outcome | Reason |
|---|---|---|---|---|
| critic-r1 1 | Blocker | A12 | fixed | Every release report now requires process-group teardown and durable refusal, including before launch and after settlement. |
| critic-r1 2 | Major | H7 | fixed another way | This repeats logic-r1 4. The fresh-report cutoff preserves ordinary done and ignores unrelated missing events. |
| critic-r1 3 | Major | A12 | fixed | A matching late start binds the producer for ordered historical output without changing the final record. |
| critic-r1 4 | Major | A1 | fixed | This repeats logic-r1 1. Both protected procedures admit the full encoded request. |
| critic-r1 5 | Major | H7 | fixed | A fresh cancellation can repeat terminal evidence for its exact turn or confirm cleanup when that current target is unknowable. |
| critic-r1 6 | Major | H12 | fixed | The ruling keeps the two machine kinds and uses the existing local records. |
| critic-r1 7 | Major | A18 | fixed | Explicit selections follow the currently advertised prefix. The contract also pins the tool-status mapping. |
| critic-r1 8 | Minor | plan | fixed | The plan derives the encoded sizes and pins the exact output slices. |
| critic-r1 9 | Minor | plan | fixed | Each checkout receives the reviewed base from the orchestrator and verifies ancestry. |
| critic-r1 10 | Minor | A22 | fixed | The two browser cases assert the actual discovery replies. |
| architect-r1 1 | Blocker | H7 | fixed | The required fresh report gates starts and reconciles missing and unknown processes. |
| architect-r1 2 | Major | A1 | fixed | The selected folder is deterministic and its identity stays fixed under the machine lock. |
| architect-r1 3 | Major | A21 | fixed | Bounded refresh references and retained project repositories protect the atomic removal write. |
| architect-r1 4 | Major | A17 | fixed | Both arrivals reuse the machine-and-path lookup and creation requires matching root, name and facts. |
| architect-r1 5 | Major | A1 | fixed | This repeats logic-r1 1. The decoded caps cover full binary and escaped requests. |
| architect-r1 6 | Major | A20 | fixed | One shared snapshot captures metadata and the ordered feed key carries the delivery revision. |
| architect-r1 7 | Major | H5 | fixed another way | This repeats logic-r1 4. The fresh report gives one cutoff without a new interval contract. |
| architect-r1 8 | Major | H12 | fixed | This repeats critic-r1 6. The ruling removes the five machine notice kinds and their projection. |
| architect-r1 9 | Major | A18 | fixed | Bounded ordered groups define the valid cut list and newer inventory can clear an old choice. |
| architect-r1 10 | Major | A16 | fixed | The cutter retains the filter tail and applies both byte limits to whole characters. |
| architect-r1 11 | Major | 2026-11-25 (Rule 2) | fixed | The schema freeze and joint runtime cutover have independent gates. |
| architect-r1 12 | Minor | A16 | fixed | This repeats critic-r1 8. The payload, inner and outer sizes have separate calculations. |
| logic-r1 1 | Major | A1 | fixed | Per-procedure caps and exact replayable endpoint fixtures cover both encodings. |
| logic-r1 2 | Major | A1 | fixed | This repeats architect-r1 2. The selected folder never falls through to a different checkout. |
| logic-r1 3 | Major | A12 | fixed | This repeats critic-r1 3. Late producer evidence preserves finality and the initial answer. |
| logic-r1 4 | Major | H5 | fixed another way | The ledger settles at admission. The accepted fresh report bounds replay before deferred domain state changes. |
| logic-r1 5 | Major | A7 | fixed | Persistent stop intent survives each attempt, and client cleanup fences an in-flight spawn. |
| logic-r1 6 | Major | A19 | fixed | Confirmation can carry the first commit observed in the exact held checkout before release. |
| logic-r1 7 | Major | A17 | fixed | A creation that may have run without a report returns unknown, with the same operation available for repair. |
| logic-r1 8 | Major | A16 | fixed | The server checks the aggregate stored length and immutable item binding in the write. |
| logic-r1 9 | Minor | H12 | fixed | This repeats critic-r1 6. The lead, thread and folder operation carry their own effects. |
| threat-r1 01 | Blocker | A5 | fixed | The runner checks and launches in the same directory and holds a physical checkout claim through cleanup. |
| threat-r1 02 | Major | H13 | fixed another way | This repeats logic-r1 4. Retained reports apply before the same-run cutoff and ledger outcomes stay intact. |
| threat-r1 03 | Major | A7 | fixed | This repeats logic-r1 5. A terminal stop command cannot suppress another delivery attempt. |
| threat-r1 04 | Major | A12 | fixed | This repeats critic-r1 3. The matching buffered answer remains eligible after finality. |
| threat-r1 05 | Major | A17 | fixed | This repeats architect-r1 4. Attachment and late creation keep one identity and an existing reservation. |
| threat-r1 06 | Major | A1 | fixed | This repeats logic-r1 1. Maximum valid text fits both read budgets. |
| threat-r1 07 | Major | A15 | post-build check | The paired rotation and split-output case checks the filter lifetime. The security handoff records the remaining credential requirements. |
| threat-r1 08 | Major | A18 | fixed | This repeats architect-r1 9. The complete description and its leading lists have one size policy. |
| threat-r1 09 | Minor | A4 | fixed | Known stale turns succeed quietly. Unknown and future turns have a fixed refusal after connectivity checks. |
| threat-r1 10 | Minor | H12 | fixed | This repeats critic-r1 6. The local records supply the contexts needed for feedback. |

## Points and stuck statements

The representative carries its duplicate group's highest severity. A group tied to more than one statement counts under its representative so the same gap has one score.

| Statement | Points |
|---|---:|
| A1 | 6 |
| A4 | 1 |
| A5 | 9 |
| A7 | 3 |
| A12 | 12 |
| A15 | 3 |
| A16 | 6 |
| A17 | 6 |
| A18 | 6 |
| A19 | 3 |
| A20 | 3 |
| A21 | 3 |
| A22 | 1 |
| H5 | 3 |
| H7 | 12 |
| H12 | 3 |
| 2026-11-25 (Rule 2) | 3 |
| plan | 2 |
| **Round total** | **85** |

There are no stuck statements. A12 and H7 each have 12 points, or about 14 percent of the round.

## Plan patches for review

| Place in the plan | Change |
|---|---|
| Overview, key decisions, workstreams and rollout order | Local history effects and separate freeze and runtime gates. |
| Workstream 1, Item 2, report identity, release evidence and fresh agent state | Historical producer binding, sender preconditions and the fresh inventory gate. |
| Workstream 1, Item 2, clocks, history reconciliation and repository creation evidence | Checkout claims, stop delivery, deferred domain state, exact-turn recovery and keyed creation outcomes. |
| Workstream 1, Item 2, byte budgets, ordered output, allocation and rollout detail | Encoded bounds, filter boundary, output and choice cuts, new tags and clean-checkout base. |
| Workstream 2, Item 3, agent, choice and thread records | Shared snapshot and delivery revision. |
| Workstream 2, Item 4, projects, removal, request sizes, calls and refusals | Folder selection, bounded refresh, body caps and cancellation cases. |
| Workstream 2, Item 5 and verification | Both sample discovery observations and the existing machine projection. |
| Post-build checks, names, traceability and attack log | Dependent proofs, exact seams and review status. |

The machine-wide watermark was the wrong mechanism for deciding whether an individual turn ended. It had major findings from all four reviewers. The fold uses actual reports and one replay cutoff. The former target-aware machine notice mechanism also drew multiple majors and was removed under the ruling. Cleanup was underspecified at both ends. It now requires observable teardown and durable refusal before either releasing report.

## Top finding and reviewer grades

Architect-r1 1 is the top finding. It is a blocker because a restored server can otherwise treat a checkout as free while the original lead still writes in it.

| Reviewer | Verdict | Grade |
|---|---|---:|
| Architect | Revise | 5/10 |
| Critic | Revise | 5/10 |
| Logic | Revise | 6/10 |
| Threat | Revise | 6/10 |
