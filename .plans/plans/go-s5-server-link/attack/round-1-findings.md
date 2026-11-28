# Round 1 findings for the Sprint 5 server link

The reports address the frozen first plan. A repeat carries its reviewer's statement and outcome in the table. Each duplicate group scores once at its highest severity, under the primary finding's statement.

| Finding | Severity | Statement | Outcome | Reason |
|---|---|---|---|---|
| architect-r1 1 | major | A19 | fixed | Item 5 checks the exact welcomed handle under the machine lock before authorizing storage. Disconnect can leave the row behind `src/server/internal/link/handshake.go:91`. |
| architect-r1 2 | major | A13 | fixed | Items 2–3 pin the effective permission, turns and per-field limits, including zero text offset and structurally valid contradictions. |
| architect-r1 3 | major | plan | fixed | The rollout names private gates and the green revision 3 promotion. Items 5 and 8 separate combined cutoff and cross-plan root proof. |
| architect-r1 4 | minor | H8 | fixed | Repeats critic-r1 3. Item 6 distinguishes a qualifying receipt from a successful ignore. |
| architect-r1 5 | minor | plan | fixed | Item 1 pins the signed Challenge, Connect error metadata and trailer, and no admitting write. The order follows `src/server/internal/link/handshake.go:167` and `:196`. |
| critic-r1 1 | major | H6 | fixed another way | Items 4–5 select refresh up front for the entire write. This avoids estimating callback publication or retrying a doomed write. The 257th reference currently aborts `src/server/internal/store/feed.go:71`. |
| critic-r1 2 | major | A1 | fixed | Repeats threat-r1 1. Items 7 and 9 test both real owner effects, omission and registration order. |
| critic-r1 3 | major | H8 | fixed | Item 6 defines qualifying frames and proves ignored and discarded frames retain the wait across restart. See the current nil-error path in `src/server/internal/link/stream.go:98`. |
| critic-r1 4 | major | A17 | fixed | Item 3 admits structurally valid contradictory creation facts to Projects. The old folder validator would suppress a name mismatch at `src/server/internal/link/inbox.go:162`. |
| critic-r1 5 | major | H8 | fixed | Item 5 pairs lost Welcome and retained replay with one unresolved effect applied at fresh inventory. |
| critic-r1 6 | major | A8 | fixed | Repeats architect-r1 2 for the boundary rules, including zero, 32,768 and the first invalid text offset. |
| critic-r1 7 | minor | plan | fixed | Item 8 isolates root eligibility from the Machines persistence and Projects assembly gate. |
| critic-r1 8 | minor | plan | fixed | Item 7 names the local raw codec, existing passing size controls and independent mutation witnesses. |
| critic-r1 9 | minor | plan | fixed | The sizing fold records completion of the review round, makes the allowance probe pending and cites the repository decision-writing exception. |
| logic-r1 01 | major | A18 | fixed | Item 3 caps the full encoded `HarnessDescription` with `cut` as specified in the fold's limits and selection rows. |
| logic-r1 02 | major | A19 | fixed | Repeats threat-r1 1. A missing Agents hook or cleanup provider cannot enable start behavior. |
| logic-r1 03 | major | A8 | rejected | `.plans/plans/go-s5-contract/plan.md:175` explicitly counts the item among four UUIDs and gives tool revisions the range 1 through 2^63 − 1. The folded wire scalar types do not grant a broader accepted range. |
| logic-r1 04 | major | A19 | fixed another way | Repeats critic-r1 1. The bound covers distinct reported and stored sets, repeated settlements and all participating writes. |
| logic-r1 05 | minor | H8 | fixed | Repeats critic-r1 3 for frame classification. Item 6 also tests a valid duplicate and an ignored eligible result. The contract wording ask is threat-r1 5. |
| logic-r1 06 | minor | A10 | fixed | Item 6 adds an independent barrier after the handoff commit and witnesses the second stream check with the sending context live. |
| logic-r1 07 | minor | H7 | fixed | Item 5 reads the stored Welcome cutoff, uses a contiguous Hello boundary and checks gate ordering and rollback separately. |
| logic-r1 08 | minor | plan | fixed | Repeats critic-r1 7. Item 8 also tests a fresh invalid or absent root after a valid root. |
| threat-r1 1 | blocker | A8 | fixed | The ruling requires item 9's startup seal and closed dispatch. Current missing routes are silent at `src/server/internal/link/parts.go:87` and `:94`. |
| threat-r1 2 | major | A10 | fixed | Repeats architect-r1 1 for the live handle. Item 8 applies the same predicate to the current root. |
| threat-r1 3 | major | H13 | fixed another way | Repeats critic-r1 1. The budget covers admission repair and covered results as well as inventory and promotion. |
| threat-r1 4 | major | A18 | fixed | Item 7 verifies the actual received description bytes under message merging. Link keeps a separate decoded shape check. |
| threat-r1 5 | minor | H8 | not folded | The requested wording change belongs to Contract under ruling 1. Link preserves the local lost-Welcome wait and proves it at the stage-only reset. |
| threat-r1 6 | minor | plan | fixed | Item 6 owns all first-frame transitions. Items 5 and 8 own separate inventory and root eligibility, with serial edits to shared Link files. |

## Points by statement

| Statement | Counted groups | Points |
|---|---|---:|
| A8 | threat-r1 1, logic-r1 03 | 12 |
| A10 | logic-r1 06 | 1 |
| A13 | architect-r1 2 | 3 |
| A17 | critic-r1 4 | 3 |
| A18 | logic-r1 01, threat-r1 4 | 6 |
| A19 | architect-r1 1 | 3 |
| H6 | critic-r1 1 | 3 |
| H7 | logic-r1 07 | 1 |
| H8 | critic-r1 3, critic-r1 5, threat-r1 5 | 7 |
| plan | architect-r1 3, architect-r1 5, critic-r1 7, critic-r1 8, critic-r1 9, threat-r1 6 | 8 |
| **Total** | **19 groups** | **47** |

No statement is stuck. A8 has 12 points, or 25.5% of the 47 points. A1 and H13 contain only duplicates after grouping. A10, A19 and A8 include duplicates credited to their primary findings under another statement.

## Mechanisms changed by the fold

Optional ownership is wrong for required revision 3 evidence. One seal replaces the assumption that a cleanup provider alone can make start behavior safe. The use of the 64-entry inventory to budget a write was also wrong. The marked mechanism applies the existing refresh keys up front in writes with variable publication. For first-frame release, successful dispatch alone was the wrong predicate. The item now checks the actual class of frame without changing the replay acknowledgement policy.

## Patches by plan heading

| Heading | Patch |
|---|---|
| Overview and Rollout order | Record the design's local failure placement and one green cutover with local and joint gates. |
| Item 1. Revision 3 and the schema | Pin the signed refusal and its trailer. |
| Item 2. Durable storage of the six actions | Enumerate the action field rules and boundaries. |
| Item 3. Ordinary report routing and validation | Pin report fields, zero offset, nested description size and contradictory creation evidence. |
| Item 4. Settlement context for both admission repairs | Isolate the deferred fixture and bound publication for a complete machine write. |
| Item 5. Fresh inventory and storage readiness | Add the live handle, cutoff and rollback proofs, deferred replay case and combined publication check. |
| Item 6. Queue and handoff fences | Define qualifying frames and add the second send barrier. |
| Item 7. Current application fixture and wire budgets | Prove real owner effects and independent received-size boundaries. |
| Item 8. The current repository root | Isolate fresh root eligibility and name the joint creation gate. |
| Item 9. Required registrations before startup | Require the complete ordered route set before serving and fail closed on missing ownership. |
| Go seams for other server parts | Publish the readiness, registration and refresh interfaces with their consumers. |
| Open design questions and Post-build checks | Apply the owner placement ruling and record the downstream checks. |
| Traceability, Execution sizing and Attack log | Record the fold, reviewed work boundaries and the dispatch allowance still to measure. |

## Requests received from the other plans

| Requester | Disposition |
|---|---|
| Server Link's first result | Items 1–9 preserve the signed revision, six action and eight report routes, owner order, independent gates, root read, history ledger and proof split. The revised result replaces the per-lead budget with one write budget. |
| Server Projects | Items 2–5 provide `CommandMakeRepository`, `ReportRepositoryMade`, `Settlement.DeferForAgentStarts`, `PartHooks.AgentStartsApplied`, `State.AllowAgentStart` and `ErrAgentStartsNotReady`. Item 3 routes each structurally valid contradiction. Items 6 and 1 provide delivery and signed refusal. Item 8 supplies `State.CurrentRepositoryRoot`. Decline `machines.Presence.FreshFactsReceived` because it would duplicate the root lookup and split the check from the value. |
| Server Agents | Items 1–5 provide the requested revision, route constants, scan post-apply route, inventory, provider, promotion, actual ledger outcome, defer flag, removal and the two existing failure kinds. Item 6 proves first-frame, cursor, replay with all permits occupied and history restore. Use `State.AllowAgentStart` instead of the proposed `CheckAgentStart` so Link and Projects share one readiness read. `State.Presence` and `FactsReceived` retain their ordinary presence meaning. Use `State.CurrentRepositoryRoot` for fresh root and let Machines persist the declared field. Composition owns the active application fixtures. |
| Client Runner | Items 1 and 4–6 deliver the signed refusal, first valid inventory above both numbers, hook and defer conditions, independent delivery gate, staged results, occupied permits and lost-Welcome evidence. The joint gate checks the Client emitter and unacknowledged window. |
| Website | Items 4–6 deliver `PartHooks.AgentStartsApplied`, `PartHooks.AllowAgentStart`, `Settlement.DeferForAgentStarts` and history and readiness semantics. Projects exposes the fixed readiness refusal. Link keeps the two existing machine failure kinds. |
| Stack Checks | Items 1 and 7 update the active server and scripted peer revision and preserve mismatch and fixture controls. Items 4–6 deliver the readiness hooks, retained replay and saturated-permit proof. Item 1 owns both H9 range assertions. The result gives the exact `servertest.LinkSeams` fields. |
| Contract | Items 1 and 7 preserve the reviewed revision and signed refusal. Items 2–6 deliver six actions, eight reports, the independent waits, restore and replay cases, and only the named deferred effects. |

## Top finding and reviewer grades

The top finding is threat-r1 1, a blocker. Without a registered owner the server could acknowledge the only durable copy of a valid report.

| Reviewer | Verdict | Grade |
|---|---|---|
| Architect | Revise | 6 out of 10 |
| Critic | Revise | 6 out of 10 |
| Logic | Revise | 6 out of 10 |
| Threat | Revise | 6 out of 10 |
