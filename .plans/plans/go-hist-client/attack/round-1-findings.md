# Client history review findings from round 1

The statements H1 to H13 are the checks in the history design of 2026-11-28.

| Finding | Severity | Statement | Outcome | Reason |
|---|---|---|---|---|
| critic-r1 1 | Major | H10 | fixed | Ruling 5 keeps the existing classifier, diagnostic and status. The unreadable executable case expects status one. See `src/client/internal/app/revision_two_process_test.go:166`. |
| critic-r1 2 | Major | H1 | fixed | The stream fences old captures during reconciliation and joins the canceled scan before a newly issued scan can run. |
| critic-r1 3 | Minor | H5 | fixed | A new SetState proves the mark before any fresh append. A fresh scan proves exact equality to its saved receipt after another append. |
| critic-r1 4 | Minor | H8 | fixed | The restart test captures a new Hello after abort and after durable commit, using the same file. |
| critic-r1 5 | Minor | H1 | post-build check | The plan limits the fresh-report claim to available event numbers and adds a signed boundary scenario for the existing exhaustion stop. |
| logic-r1 1 | Major | H10 | fixed | Ruling 13 requires replay checks on retained rows before deletion. The damage case keeps the file unchanged and emits no frame. |
| logic-r1 2 | Major | H1 | fixed | This repeats critic-r1 2. The common fix also covers a late durable suffix that makes the mark locally in range. |
| logic-r1 3 | Major | H10 | fixed | This repeats critic-r1 1 for the second open phase. Ruling 5 removes the proposed special mapping in both phases, preserving the existing classifier in `src/client/internal/link/store.go:130`. |
| logic-r1 4 | Minor | H5 | fixed | Inherited receipt sealing uses the original boundary in the adoption write. Restart reads the saved interrupted result. |
| logic-r1 5 | Minor | H6 | fixed | The attempt rejects a mark that cannot fit before joining the outage worker. The fixture proves it still settles a completion. |
| logic-r1 6 | Minor | H9 | post-build check | The overlap probe exercises the built snapshot and forces an interleaving in a split-read mutation. |
| logic-r1 7 | Minor | H5 | fixed | This repeats critic-r1 3 for the fresh scan. The result must carry the exact receipt finish number and cover the scan's own event. |

## Points by statement

A blocker group counts for nine points. A major group counts for three points. A minor group counts for one point. Duplicate findings count once at the highest severity.

| Statement | Groups | Points |
|---|---:|---:|
| H1 | 2 | 4 |
| H5 | 2 | 2 |
| H6 | 1 | 1 |
| H8 | 1 | 1 |
| H9 | 1 | 1 |
| H10 | 2 | 6 |
| Total | 9 | 15 |

There are no stuck statements. H10 has 40 percent of the points and is below the 12-point minimum.

## Mechanisms with multiple major findings

The two startup reports share one fault in the proposed read-error remapping. Removing that remapping preserves both phases of the existing open path. The other H10 major concerns a separate mechanism, the unchecked deletion of retained rows. The adoption transaction stays and now requires replay validation before any write.

The two scan reports share one gap in the pending-slot cleanup. Pending slots alone are insufficient because an older probe can still publish. The plan uses the existing publication order and cancels the active scan with the existing worker path.

## Patches in the plan

- Overview, Key decisions and Workstreams state the preserved stop behavior, checked deletion and receipt barrier.
- Rollout order and Rollout detail follow the amended boundaries and expected red evidence.
- Each connection announces the client's saved numbers states who reads the sample on the wire and within the attempt.
- A higher server mark is saved in one write adds replay validation and moves inherited receipt sealing before the reset can become visible.
- The client reconnects and reports its current state covers retired scans, the first outgoing frame, retry during outage and exact receipt and restart observations.
- A missing history starts empty after enrollment is verified removes the new read-error mapping. Existing test changes lists only the affected tests.
- Post-build checks covers the controlled snapshot overlap and event-number exhaustion.
- Traceability, Guardrails, Execution sizing and Attack log record the amended design, task scope, one-vendor count and this review.

## Requests from the other plans

| Plan | Client answer |
|---|---|
| Contract | Item 1 samples both committed bounds together and preserves the process boundary. Item 3 uses the same attempt's sample and reconciles against current storage after joining the outage worker. No Welcome field is added. Item 3 replaces the terminal mark assertions and keeps the handoff-ceiling and damage controls. Item 4 replaces only the missing-history expectation and adds the enrollment controls. Ruling 5 settles the older request to compare an unreadable file against exit zero. The executable and metadata read-fault tests keep exit one. |
| Server | Item 1 sends the numbers on every attempt. Items 2 and 3 use `Welcome.LastEventNumber` and report fresh state on approval. The client holds every outgoing frame until after saving the Welcome's history change. An in-range H13 reset needs no additional Client state. |
| Website | The paired fixtures can use `clienttest.Run`, both existing folder callbacks, `machine.key`, `identity.json` and `client.db`. The `events` keys stay eight-byte big-endian numbers and `meta.next` stays the next number. The preexisting damaged-file process test has one recovery diagnostic and exit zero. A true read failure is a separate status-one case under ruling 5. |

The epic already links this plan at `.plans/epics/go-rewrite/epic.md:183`. The cross-vendor requirement raised in the Critic answers is unsatisfied under the owner decision of 2026-11-26, as recorded in Execution sizing.

## Top finding and review verdicts

The top finding was logic-r1 1, a major. A higher mark could have made recovery erase a malformed retained row before detecting the damage.

| Reviewer | Verdict | Grade |
|---|---|---|
| Critic | Revise. | 7 out of 10. |
| Logic | Revise. | 6 out of 10. |
