# Sprint 5 Server Projects round 1 findings

The fold records the 2026-11-28 rulings and keeps the plan at tier M and status `attack`. The check labels A and H refer to the running-agent and history designs. R labels a foundation rule.

## Dispositions and duplicate groups

| Identifier | Severity | Statement | Outcome | Reason |
|---|---|---|---|---|
| architect-r1 01 | Major | A1 | fixed | Items 1–3 use a per-checkout observation. Equal origins allow different first commits. `src/server/internal/projects/repositories.go:23`. |
| architect-r1 02 | Major | plan | fixed | Item 1 pairs the migration with both normal-startup version assertions. `src/server/internal/app/projects_test.go:289` and `:530`. |
| architect-r1 03 | Major | A21 | fixed | Item 7 lands with the two assembled live-watch changes and retains the positioned queued save. `src/server/internal/app/projects_test.go:854` and `:942`. |
| architect-r1 04 | Major | A1 | fixed | The composition gate uses normal app startup and a disposable start-binding trigger. The existing startup fixture constructs Projects internally. `src/server/internal/app/start.go:251`. |
| architect-r1 05 | Major | A17 | fixed | Items 5 and 6 split evidence from history cutoff and retirement. Item 7 owns the late-report removal race. The current removal touches open rows only. `src/server/internal/projects/removal.go:13`. |
| architect-r1 06 | Minor | A19 | fixed | Item 2 uses the row-lock observer and different repositories for the one-slot race. `src/server/internal/machines/store.go:227` and `src/server/internal/store/storetest/observe.go:135`. |
| architect-r1 07 | Minor | R4 | fixed | Repeats critic-r1 5. Items 2 and 4 explicitly use `ReceiptSafe: true` and keep credentials out of the fingerprint. `src/server/internal/store/receipts.go:81`. |
| architect-r1 08 | Minor | A21 | fixed | Repeats critic-r1 3. Item 8 moves refresh recognition out of the repository loader. `src/server/internal/projects/repositories.go:47`. |
| critic-r1 1 | Major | A1 | fixed | Repeats architect-r1 01. Item 2 tests distinct commits and an absent checkout observation. `src/server/internal/projects/reports.go:205`. |
| critic-r1 2 | Major | A17 | fixed | The composition gate proves the protected creation call and the real numbered report independently. The current hook table covers the old folder path. `src/server/internal/app/projects_hooks.go:12`. |
| critic-r1 3 | Major | A21 | fixed | Item 8 waits for the live abort before replacing the snapshot and proves continued project delivery. `src/server/internal/watch/watch.go:113`. |
| critic-r1 4 | Major | H5 | fixed | Repeats architect-r1 05. Item 6 injects the real settlement shape and tests persistence and one cutoff locally. Link and Stack Checks prove dispatch freshness and ledger outcome. `docs/specs/2026-11-28-server-authority-on-history-design.md:74`. |
| critic-r1 5 | Minor | A1 | fixed | Item 2 compares omitted and explicit automatic review under the same key and sets the required safety flag. `src/server/internal/store/receipts.go:81`. |
| critic-r1 6 | Minor | A17 | fixed | Item 5 uses an omitted target for both success orders and a distinct explicit target for the ownership refusal. `src/server/internal/projects/reports.go:172`. |
| critic-r1 7 | Minor | R10 | fixed | All package gates require named individual passes in JavaScript Object Notation (JSON) output. The database fixture can skip without its setting. `src/server/internal/store/storetest/postgres.go:24`. |
| critic-r1 8 | Minor | plan | fixed | The source universe links both design handoffs. Epic row 24 is an explicit orchestrator edit under the planner boundary. `.plans/epics/go-rewrite/epic.md:187`. |
| logic-r1 01 | Major | A1 | fixed | Repeats architect-r1 01. Item 1 preserves checkout evidence on path reuse, and item 3 fills it only on matching release. `src/server/internal/projects/reports.go:161`. |
| logic-r1 02 | Major | A21 | fixed | Repeats critic-r1 3. Clearing the sole refresh configuration must break the open-stream assertion. `src/server/internal/watch/watch.go:134`. |
| logic-r1 03 | Major | R10 | fixed | Repeats architect-r1 04. The trigger proves the lead, first goal item and outbox write were reached before the public rollback. `src/server/servertest/server.go:33`. |
| logic-r1 04 | Minor | A17 | fixed | Item 5 fences both old report result arms and old settlement to inspect and add. Its signed-peer test requires the mark to advance without changing the creation. `src/server/internal/projects/reports.go:49` and `:106`. |
| logic-r1 05 | Minor | A17 | fixed | Items 5 and 6 sample the database clock after the operation lock and test waiting across expiry. `src/server/internal/projects/retire.go:73`. |
| logic-r1 06 | Minor | R8 | fixed | Item 2 reuses the unconfirmed-commit mapping, retries the same key and maps an enqueue readiness error to the preflight refusal. `src/server/internal/projects/errors.go:38` and `:57`. |
| threat-r1 1 | Major | A17 | for the owner | The designs authorize verified release evidence and leave explicit rebinding open. Keeping the fixed refusal preserves current behavior. A reverification flow adds an owner action and new identity rules. `docs/specs/2026-11-27-running-an-agent-design.md:377` and `src/server/internal/projects/reports.go:165`. |
| threat-r1 2 | Major | A17 | fixed | Repeats architect-r1 05 on the overloaded item. Its expiry-clock subcase is counted under logic-r1 05. Items 5 and 6 sequence the settlement file and prove the row-lock boundary. |
| threat-r1 3 | Major | R10 | fixed | Repeats architect-r1 04. Item 8 is package-local and the composition gate runs all three protected routes. `src/server/internal/app/start.go:107`. |
| threat-r1 4 | Minor | R8 | fixed | The composition gate tests malformed `WatchProjects` after authentication with no first snapshot. The existing stream wrapper covers the repository watch. `src/server/internal/api/session_decode.go:94`. |
| threat-r1 5 | Minor | R5 | fixed | Repeats critic-r1 3. The shared Watch field is the sole refresh consumer and the test observes the original live stream. `src/server/internal/projects/repositories.go:47`. |
| threat-r1 6 | Minor | A17 | fixed | Repeats logic-r1 04. The reciprocal wrong-kind test leaves the create open for its correctly correlated report. `src/server/internal/projects/reports.go:61`. |

## Scores and the stuck statement

Each group scores once under the statement of its primary finding, at the group’s highest severity. A minor scores one point, a major three and a blocker nine.

| Statement | Points |
|---|---:|
| A1 | 7 |
| A17 | 12 |
| A19 | 1 |
| A21 | 6 |
| R8 | 2 |
| R10 | 1 |
| plan | 4 |
| **Round total** | **33** |

A17 is the only stuck statement. It has 12 points, or about 36 percent of the round. Seventeen groups cover the 28 reported findings.

The top finding is the checkout evidence defect, architect-r1 01, a major. Critic-r1 1 and logic-r1 01 independently found the same failure in the core start path.

## Patch locations for the seam review

| Plan heading | Patch |
|---|---|
| Overview, Key decisions and Rollout order | State local history placement and distinguish the private scripted stack from the owner journey. |
| Workstream 1, items 1–3 | Store evidence per checkout, pair schema with startup assertions, complete the Store receipt, specify the lock proof and preserve first-commit evidence in the release write. |
| Workstream 2, item 4 | Use the current-root read published by Link and retain the safe receipt. |
| Workstream 2, items 5–6 | Separate correlated reports and ordinary outcomes from deferred settlement and retirement verification. Fence both report kinds and sample the clock after locking. |
| Workstream 3, items 7–8 | Race the late report against removal and require the existing repository stream to abort. Shared Watch reads the sole refresh setting. |
| Composition gate for rollout step 3 | Name normal startup fixtures, the database trigger, combined migration and removal gates, and protected route proofs. |
| Verify, Post-build checks, Traceability and Execution sizing | Require named passes, route paired proofs to their owners, name the two design handoffs and size eight units. |

The original repository-wide baseline was the wrong mechanism for a checkout-specific check. The three duplicate majors resolve with one optional value on the selected folder. The original evidence and cutoff work item combined unrelated failure surfaces, so the fold splits the work while retaining the existing operation and held receipt. Whole-server proofs move to composition because a hand-wired Projects service cannot establish that normal startup registered its routes.

## Requests received from the other plans

| Plan | Projects answer |
|---|---|
| Contract | Items 2, 4 and 8 provide `CreateProject`, `CreateRepository` and `WatchProjects`. Items 2–3 use the frozen lifecycle interfaces and test selection, receipt replay, rollback and verified release. Items 4–5 capture and use the approved root and share path reuse in both orders. Item 7 retains project repositories. Composition owns registration and the exact protected byte tests. |
| Server Link | Item 2 calls `(*link.State).AllowAgentStart` after connectivity, maps false and `link.ErrAgentStartsNotReady` to the fixed refusal, and binds the queued start in the same write. Item 4 calls `(*link.State).CurrentRepositoryRoot`. Items 5–6 offer `ApplyRepositoryMade`, `SettleRepositoryCommand` and the second `AgentStartsApplied` callback. Composition registers `link.ReportRepositoryMade` and `link.CommandMakeRepository` beside the existing look routes. Item 3 supplies branch and release callbacks. |
| Server Agents and composition | Items 2–3 give `projects.AgentLifecycle`, `(*projects.Service).SetAgentLifecycle` and the exact methods of `agents.ProjectLifecycle`. Items 5–6 give the three requested callback names. Items 7–8 provide bounded refresh, retained projects and creation replay. Projects uses the two Link reads already offered by Link. The proposed `CheckAgentStart` wrapper and a Projects presence flag are unnecessary for these checks. Composition retains the router, shared Watch, registration and application fixture changes. |
| Client Runner | Items 1–3 provide an exact saved path, its optional commit and a guarded release with `ReleaseLeadFolder`. Items 4–6 provide the captured root, exact correlation, unknown reply and stable keyed identities across attachment. Item 2 and composition prove lost reply and rollback. The runner still owns the physical checkout and process checks. |
| Website | Item 8 emits `WatchProjects` with stable historical identifiers. Items 2, 4, 5 and 6 return the frozen reply shapes and distinguish an open wait from unknown with original-key recovery and existing attachment. The composition gate applies the decoded cap and item 2 applies the goal limit. |
| Stack Checks | Items 2–8 provide the frozen procedures, the lifecycle interfaces and the hold and creation semantics. The deterministic Projects rollback fixture is `TestCreateProjectRollbackAfterLead`. Composition’s `TestCreateProjectIntegratedAtomicity` uses a database trigger on `agents.start_id` without a production fixture interface. `TestCreateProjectProtectedReadLimit` proves the normal route. Stack Checks owns both-program and private-stack observations. |

## Reviewer verdicts and grades

| Reviewer | Verdict | Grade | Blockers | Majors | Minors |
|---|---|---:|---:|---:|---:|
| Architect | Revise | 5/10 | 0 | 5 | 3 |
| Critic | Revise | 6/10 | 0 | 4 | 4 |
| Logic | Revise | 6/10 | 0 | 3 | 3 |
| Threat | Revise | 7/10 | 0 | 3 | 3 |
