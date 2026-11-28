# Round 1 findings for the Website agent plan

The three reviewers each gave the plan 6 out of 10. The fold covers the numbered findings below and puts the reviewers' runtime scenarios under Post-build checks in the plan. A refers to a Sprint 5 check. R9 is the foundation rule for agent text.

## Findings and dispositions

| Finding | Severity | Design statement | Outcome | Reason |
|---|---|---|---|---|
| architect-r1 1 | Major | A3 | fixed | Items 4 and 6 give deliberate replay the original frozen request before fresh eligibility. The fold names table and `src/server/internal/store/receipts.go:98` support the precedence. |
| architect-r1 2 | Major | A20 | fixed | Item 5 invalidates the old Agent evidence in the lower snapshot update. The history design includes an older server database at line 94. |
| architect-r1 3 | Major | A6 | fixed | Items 6–7 use the current nonfinal Agent for the lead-wide stop, including offline or with the thread withheld. Running-agent design line 489 gives that operation its own gate. |
| architect-r1 4 | Major | A17 | fixed another way | UNREVIEWED MECHANISM in item 4. `src/frontend/src/dialogs.tsx:236` only offers Add to for a known repository. The existing Add repository action in a second tab keeps the unknown form open and avoids an extra visible shortcut. |
| architect-r1 5 | Major | plan | fixed | Items 2–8 publish their interfaces and independent passing gates. Items 7–8 own integrated browser assertions. The exact merge commit rule is in `.plans/epics/go-rewrite/epic.md:69`. |
| architect-r1 6 | Major | plan | fixed | Rulings 3 and 9 bind items 2–8 and test freeze. Existing removal, form, authentication and composer instructions are omitted or replaced on the real path. |
| architect-r1 7 | Minor | A21 | fixed | Item 2 inventories the expanded machine row and removes its synthetic tally from the real branch. `src/frontend/src/screens/service.tsx:276` makes the sample count from teams. |
| architect-r1 8 | Minor | A13 | fixed | Duplicates logic-r1 6. Item 3 pins the production standalone fallback and leaves a new saved preference path for owner review. |
| architect-r1 9 | Minor | plan | fixed | Item 1 checks both actual decoded `services=[]` lists and zero added calls. `src/mock-server/src/engine.ts:179` supplies both actual replies. |
| critic-r1 1 | Major | A22 | fixed | Duplicates architect-r1 1. Item 4 covers lost creation after withdrawal or loss of connectivity. |
| critic-r1 2 | Major | A17 | fixed another way | Duplicates architect-r1 4. The continuous case starts at the unknown result and selects the verified watched repository after Add repository in another tab. |
| critic-r1 3 | Major | A20 | fixed | Duplicates architect-r1 5. Items 5–6 use the production bindings independently of the shell and item 7 exercises them in the app. |
| critic-r1 4 | Major | A3 | fixed | Item 6 requires current Agent, thread and machine evidence for the exact-turn actions and blocks sends while stopping. The separate stopping bit is in the contract fold at line 105. |
| critic-r1 5 | Major | plan | fixed | Duplicates architect-r1 6. Item 7 covers inherited sign-in and disconnect copy and freezes only authorized presentation. |
| critic-r1 6 | Major | A22 | fixed another way | UNREVIEWED MECHANISM in item 7. `src/frontend/src/screens/center.tsx:447` has the empty widget. Use the existing unavailable body and working tree links pending approval of the joined widget list. The approved path adds the owned row test. |
| critic-r1 7 | Minor | R9 | fixed | Item 8 renders references and shell blocks as inert text. `src/frontend/src/ui.tsx:71` shows why omitting the terminal callback alone leaves routed links. |
| critic-r1 8 | Minor | plan | fixed | Item 1 drops the mock comment edit. The Website epic row at line 141 grants read access to the mock only. |
| critic-r1 9 | Minor | plan | fixed | Duplicates architect-r1 9. Both sample checks assert the whole list before any override. |
| critic-r1 10 | Minor | plan | fixed | Duplicates the independent cut in architect-r1 5 and logic-r1 7. Separate choices and rendering have their own green gates. |
| logic-r1 1 | Major | A3 | fixed | Duplicates architect-r1 1. Item 6 retains all three lead action requests and distinguishes a successor cancel from replay. A new way to reach a vanished control awaits the owner. |
| logic-r1 2 | Major | A20 | fixed | Duplicates architect-r1 2. Item 5 tests both arrival orders, with fresh Working evidence after the rebase. |
| logic-r1 3 | Major | A17 | fixed | Item 4 freezes the entire chained submission and repeats the fresh project check. The current goal is editable at `src/frontend/src/dialogs.tsx:209`. |
| logic-r1 4 | Major | A6 | fixed | Duplicates the fresh readiness defect in critic-r1 4. Item 6 also tests the stop acknowledgement gap and same-tick Send latch. |
| logic-r1 5 | Major | A22 | for the owner | Running-agent design line 667 keeps Creating… until the exact pair arrives. A replacement that omits the pair can also precede its later delivery. Item 4 retains the accepted receipt without writing again. The owner can keep that behavior or approve a bounded read-only outcome and its copy. |
| logic-r1 6 | Major | A13 | fixed | Item 3 uses normal standalone initialization and Automatic review. `src/frontend/src/data.ts:447` has the default and `src/frontend/src/app.tsx:795` clears embedded setup. A persisted standalone level is an owner choice. |
| logic-r1 7 | Major | plan | fixed | Duplicates architect-r1 5. Items 3–4 and 7–8 split by file and order, with one owner and passing proof per item. |
| logic-r1 8 | Minor | A3 | fixed | Item 6 checks draft edit generation and visible composer lifetime. The existing value alone at `src/frontend/src/ui.tsx:1038` cannot distinguish an A-to-B-to-A edit. |
| logic-r1 9 | Minor | A20 | fixed | Item 1's fixture captures and releases a real attempt callback. Items 2 and 5 prove rejection with overlapping identifiers. The sequential loop at `src/frontend/src/server/sync.ts:185` cannot prove this with a transport hold alone. |
| logic-r1 10 | Minor | A21 | fixed | Duplicates architect-r1 6. The real removal line replaces inherited pairing instructions and the copy gate includes accessible labels. |

## Points and stuck statements

Duplicates count once at the highest severity, under the statement of the canonical finding. The table above keeps each reviewer's original statement. Minor findings count one point, majors three and blockers nine.

| Statement | Distinct findings | Points |
|---|---:|---:|
| A3 | 3 | 7 |
| A6 | 1 | 3 |
| A13 | 1 | 3 |
| A17 | 2 | 6 |
| A20 | 2 | 4 |
| A21 | 1 | 1 |
| A22 | 2 | 6 |
| Foundation R9 | 1 | 1 |
| plan | 4 | 8 |
| Total | 17 | 39 |

No statement is stuck. The highest count is eight points, below twelve and below 30 percent of the round.

## Mechanisms changed by multiple major findings

- The original action gate conflated an original receipt, a fresh exact-turn request and a lead-wide stop. Items 4 and 6 separate those paths and share one action policy for the head and composer.
- The original creation flow froze separate bodies without freezing the submission that joins the stages. Item 4 uses one submitted form snapshot and rechecks it before the second stage.
- The original shell was a dependency of the tests that were supposed to gate its own dependencies. Items 2, 5 and 6 now have independent entry points. Items 7 and 8 cover the actual shell and final renderer.
- The original owner review appeared after work items that prescribed some of the open choices. Each affected item now has an executable baseline and an approval condition for optional presentation.

## Changed plan headings

- Overview, Key decisions, Workstreams, and Rollout order.
- Implementation details, under Workstream 1, items 1 and 2.
- Implementation details, under Workstream 2, items 3 and 4.
- Implementation details, under Workstream 3, items 5 through 8.
- Verification commands and environments, Post-build checks, and Open design questions.
- Traceability, Guardrails triggered, Execution sizing, and Attack log.
- For the owner, including the view inventory and copy table.

## Highest finding and reviewer verdicts

The top finding was logic-r1 3, a major. A goal edit or a withdrawn model during repository creation could otherwise start a project without a click on the inputs used for that project.

| Reviewer | Verdict | Grade | Blockers | Majors | Minors |
|---|---|---:|---:|---:|---:|
| Architect | Revise | 6 out of 10 | 0 | 6 | 3 |
| Critic | Revise | 6 out of 10 | 0 | 6 | 4 |
| Logic | Revise | 6 out of 10 | 0 | 7 | 3 |

## Replies to the other Sprint 5 plans

| Requesting plan | Website answer |
|---|---|
| Contract | Items 1–2 use the exact discovery gate, both actual sample responses, replaced snapshots and session clearing. Items 4–8 prove retained creation inputs, joined identities, `WatchThread` evidence, both stops, both widths, stale replies and all five local restore effects. |
| Server Link | Items 2, 4 and 8 show the two bell kinds and command-specific local effects. Item 4 uses the exact restored-start readiness refusal. Item 7 delivers the five approved changes, and the owner still decides added bell placement and new copy. |
| Server Projects | Items 2 and 4 use `WatchProjects`, `WatchRepositories` and `WatchAgents` for the exact join. Item 4 preserves separate keys and inputs, shows unknown, allows manual attachment, and waits on the exact project and lead. Item 2 replaces abandoned repository watch snapshots and retains the historical project when the machine or folder goes. |
| Server Agents | Items 1–2 check both full names, both actual sample lists, complete replacement and sign-out. Item 2 counts by `Agent.client_id`, final state, `Agent.holds_folder` and `Client.agent_limit`, retaining the lead on machine removal. Items 5–8 consume the requested watches, publish state after its revision and show the local notes and stop intent. |
| Client Runner | Items 3–4 use `WatchHarnessChoices`, Automatic review and the retained unknown create. Items 5–8 send the exact active turn, apply the barrier and cover replacement and both widths. The existing Add repository flow verifies manual recovery. |
| Stack Checks | Items 2, 5 and 7 own browser H11, H12 and A20, including an empty thread snapshot, ordered interleaving and delayed delivery at both widths. Items 1–2 prove actual sample discovery, ProjectService-only mode and session clearing. Items 4 and 6–8 cover stale replies, the exact actions and five local effects. |
