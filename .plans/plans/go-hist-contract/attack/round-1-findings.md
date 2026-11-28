# History contract findings from round 1

The fold applies the history design and orchestrator rulings dated 2026-11-28. The check identifiers refer to the design's proof table.

## Findings and their dispositions

| Identifier | Severity | Statement | Outcome | Reason |
|---|---|---|---|---|
| critic-r1 1 | Major | H8 | fixed | The first post-Welcome client frame opens the ordinary command path after durable adoption. The paired proof drops Welcome after the send returns. |
| critic-r1 2 | Major | H3 | fixed | A durable decision to send any attempt counts at reset. A later preparation preserves it. |
| critic-r1 3 | Major | plan | fixed | Item 1 owns the shared file. Item 2 puts its new tests in the service discovery file. The manifest table names the approved frozen changes. |
| critic-r1 4 | Major | plan | fixed | Item 2 includes the generated Go Connect client and handler interface comments in its outputs. |
| critic-r1 5 | Major | plan | fixed | The replacement table keeps the handshake introduction, deadline, event validation and cumulative repeat, and the exact resend and receipt times. |
| critic-r1 6 | Major | H5 | fixed | An untouched look and its operation stay queued. Missing reports affect only handed-over or staged looks. The staged outcome stays recorded. |
| critic-r1 7 | Major | H12 | fixed | The comments and text test require a person-requested scan or restart that ended as history restored. The server derives the entry from the command record. |
| critic-r1 8 | Minor | H9 | fixed | Check unsigned bounds before subtraction, addition, or conversion. The signed admission probes cover bad bounds and the legal exhausted boundary. |
| critic-r1 9 | Minor | H7 | fixed | Gap recovery requires a usable Welcome. Acknowledgements use the durable replay mark. A receipt can keep a nonzero high-water with an empty queue. |
| critic-r1 10 | Minor | plan | fixed | The attack log records adjudication. The launch count includes both reported review seats and the dispatch applies ruling 7. |
| logic-r1 1 | Major | H4 | fixed | This repeats critic-r1 2 for a restart. A durable send decision precedes transport and survives reassignment. |
| logic-r1 2 | Major | H8 | fixed | This repeats critic-r1 1. The server waits for the client's first frame, which follows the history write. |
| logic-r1 3 | Major | H5 | fixed | This repeats critic-r1 6. The proof includes an untouched, a staged, and an already resolved look. |
| logic-r1 4 | Major | H12 | fixed | Use server write order for a same-kind command stored after the failure, including equal recorded times. Verify arrival, supersession and expiry. |
| logic-r1 5 | Major | plan | fixed | This repeats critic-r1 5 and identifies the exact ten-second Hello phrase. Preserve it and the ordinary staged-result text. |
| logic-r1 6 | Major | plan | fixed | This repeats critic-r1 4. The generated file appears in item 2 and the clean generation check. |
| logic-r1 7 | Major | plan | rejected | Ruling 14 of `.foundry/go-rewrite/tasks/fold-go-hist-contract-r1.md` records the owner's decision of 2026-11-26 that all workers are of one vendor. It supersedes the older epic requirement for this work. |
| logic-r1 8 | Minor | H1 | post-build check | At the maximum mark, verify the current exhaustion stop and that no event number wraps. A new standing or recovery policy is outside this design. |
| logic-r1 9 | Minor | plan | fixed | This repeats critic-r1 9 on gap and acknowledgement text. The same patch also restricts the sweep to pending result-free commands. |
| logic-r1 10 | Minor | H12 | post-build check | Verify emitted entries carry the command identifier, a supported kind and a valid failure time. Consumer handling of malformed entries is outside this design. |

## Round points and stuck statements

Each group counts once at its highest severity under the assignment. The cross-check groups are assigned to their first listed statement. Points are counted before disposition.

| Statement | Group points |
|---|---:|
| H1 | 1 |
| H3, including the duplicate on H4 | 3 |
| H5 | 3 |
| H7, including the duplicate on plan text | 1 |
| H8 | 3 |
| H9 | 1 |
| H12 | 7 |
| plan | 13 |
| **Total** | **32** |

The statement `plan` is stuck with 13 of 32 points, or 40.625 percent. No check reaches both thresholds. The plan-level points came from frozen test ownership, generated outputs, existing text assertions, vendor separation, and launch sizing. The follow-up is recorded in the result.

Two groups exposed separate faults in command handoff at reset. A per-attempt dispatch bit forgets older attempts, while immediate handoff after Welcome can put untouched work at risk on redial. The amended design replaces those assumptions with a durable send decision and a stream-local wait. The folder rule now depends on that same durable fact or a waiting result. The two major list findings exposed missing eligibility and write-order rules. The existing command record remains the source for both. No wire messages or fields were added beyond the planned additions.

## Plan headings patched

- **Overview**, **Key decisions**, and **Rollout order** state the new boundary, adoption and landing sequence.
- **Implementation details**, **Workstream 1. The link agrees on where replay resumes**, covers Hello validation, exact comment edits, the shared admission comparison, reset and command handoff, frozen history, and the runtime checks.
- **Implementation details**, **Workstream 2. The website receives failures it can show again**, covers single-file test ownership, frozen inputs, generated files, the list projection, field 19, and the runtime checks.
- **Traceability** includes H13 and the rulings. **Guardrails triggered** uses the builder task's write boundary. **Execution sizing** and **Attack log** record the one-vendor count and the adjudicated round.

## Reviewer verdicts and highest finding

| Reviewer report | Verdict | Grade |
|---|---|---|
| `round-1-critic.md` | REVISE | 5 out of 10 |
| `round-1-logic.md` | REVISE | 5 out of 10 |

The highest finding was critic-r1 1, repeated by logic-r1 2. It was a major. A lost Welcome could turn an untouched command into a new failure at the next reset. Each reviewer reported seven majors, three minors, and zero blockers.

## Requests from the other plans

- **Client.** The two unsigned Hello fields and generated Go getters are in Workstream 1. The Welcome mark and revision 2 are retained. The baseline handoff names the exact amendment commit. The Client writes its sampled counters on each attempt and keeps the fixed run pair.
- **Server.** Workstream 1 gives the requested bounds, immutable run pair, and unchanged Welcome shape. Ruling 8 replaces the earlier unseen-ready proposal and ordinary refusals for staged and pending fences. Workstream 2 supplies the list, entry fields and enumeration. Field 19 stays and the orchestrator moves the shared base.
- **Website.** Both workstreams supply the requested generated getters, the list shape and the enumeration. Workstream 2 adds the new watch tests in the discovery file, including both watch arms. Ruling 1 keeps the old field-19 tests compiling and passing. The old discovery test therefore adds only field 20 to its expected descriptor. All warning-test replacement and the removal of the new test's transitional tag assertion belong to the final reservation item. The shared base moves at the Contract boundary.
