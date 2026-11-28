REVISE

The thread contract tests accept a reversed revision comparison that would let the website show an idle lead before its final answer arrives.

## Findings

### post-items-1-3 1 — MAJOR (A20)

The written-rule test accepts the wrong direction for the website's thread revision barrier. By reading, the declaration correctly requires an observed revision of at least the agent's revision. The test matches the phrases around the comparison and leaves the comparison itself unchecked. Confirmed live, changing “at least” to “at most” and regenerating still passed every in-scope contract test. [Agent declaration](../../../../src/contracts/proto/lgtm/v1/agents.proto#L119), [written-rule assertion](../../../../src/contracts/sprint_five_agents_test.go#L378), [Sprint 5 design](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L452).

If the agent watch delivers Idle at revision 33 and the thread watch has delivered revision 31, a consumer following the reversed rule can show Idle two changes early. Have the test writer pin the direction of the comparison and require the reverse wording to fail. The website behavior proof should observe the held Idle state at revision 31 and its release when revision 33 arrives.

### post-items-1-3 2 — MINOR (plan, seam 11, decision 14 of 2026-11-28)

The freeze documentation test allows a release procedure that reuses the pre-landing gate result. By reading, the readme correctly requires checking the exact landed commit against the amended revision 2 base before moving the shared pointer. The assertions check the old base and the timing of the pointer move. Confirmed live, replacing the landed-commit rerun with an instruction to reuse the earlier result still passed every in-scope contract test. [Freeze instructions](../../../../src/contracts/README.md#L58), [documentation assertions](../../../../src/contracts/freeze_test.go#L261), [rollout requirement](../plan.md#L209), [decision 14](../decisions.md#L18).

If the integrated landing differs from the candidate, reusing the candidate result leaves the landed record unchecked against the previous freeze. The next comparison could then start from that unchecked record. Have the test writer require the exact landed commit to pass against the amended revision 2 base before the pointer moves. Keep the rerun against the new base as a separate assertion.

**Grade 8/10.**

## Freeze and thread checks

I reviewed items 1 and 3 at commit `7b30fad2d685e4b46928e2aba86c91bfce319cb7`. I excluded the four frozen item 4 assertions from the broad contract commands.

By reading, the plan and the round-one register contain no entries marked as unreviewed before the build. I exercised the recorded base and thread revision checks. [Register](round-1-findings.md#L77), [post-build checks](../plan.md#L355).

- Confirmed live, the amended revision 2 commit is an ancestor of the candidate, and its tracked freeze record is identical in both commits. The scratch test ran the real history comparison. It accepted the leading-comma append, refused a trailing comma on revision 2, and refused moved or replaced prior lines and the unamended base. After advancing the test base it accepted the reviewed commit and its descendant, and refused a changed revision 3 line. The shallow case refused a missing base. Removing either baseline instruction produced its intended documentation failure. [Freeze tests](../../../../src/contracts/freeze_test.go#L204).
- Confirmed live, the empty snapshot carried a nonzero revision distinct from feed position. The cut snapshot and the ordered revision sequence 31, 32, and 33 survived both binary and JavaScript Object Notation (JSON) round trips, including the reread in which the first and last deliveries carried the same whole-item text. The generated website bindings also preserved an exact empty-snapshot revision above JavaScript's safe integer range. [Thread fixtures](../../../../src/contracts/sprint_five_agents_test.go#L301).
- Confirmed live, moving the cut flag to the response, moving the item revision to tag 9, making a watch unary, removing the harness choices watch, removing the active-turn rule, and removing the coalescing fence each failed its focused assertion. The restored source regenerated with a clean generated tree.
- Confirmed live, the generated `SendMessage` bindings encoded 32,768 bytes of text in a 32,810-byte binary request. A request containing 32,769 text bytes that require escaping fit in 196,674 JSON bytes. The handler's decoded-limit refusal still requires the protected route.

## Command results

| Command | Observed output |
|---|---|
| The plan's focused Go selectors for items 1 and 3 | Both printed `PASS`. The contract package reported `ok` in 6.276 seconds and 0.041 seconds, respectively. |
| `go test -count=1 ./src/contracts` with the four item 4 exclusions | The contract package reported `ok` in 5.760 seconds. |
| `pnpm --filter @lgtm/api check` with the same exclusions | The contract package reported `ok` in 6.543 seconds. Lint and generation passed, and no generated paths differed. |
| `go build ./...` | Exit 0. Go reported a read-only module metadata cache warning. |
| `pnpm --filter @lgtm/frontend typecheck` and `pnpm --filter @lgtm/mock-server typecheck` | Both printed `tsc --noEmit` and exited 0. |
| `pnpm --filter @lgtm/frontend build` | Vite built 226 modules and printed the chunk-size advisory. Exit 0. |
| `pnpm --filter @lgtm/frontend exec playwright test e2e/repository-discovery.spec.ts -g '(in-page sample\|standalone mock) keeps sign-in, sample work and simulation'` | The in-page sample and standalone mock passed at both widths. Playwright printed `4 passed (6.4s)`. |
| `node scripts/check-private.mjs` | Exit 0 with no output. |

I used the installed dependencies with the package manager's dependency preflight disabled in the scratch copy.

## Checks that require integration

The delayed live thread and machine-removal scenarios require the Server Agents and Website implementations. The contract checks above establish what the bindings can carry. The integrated browser check must still observe the actual thread delivery and the visible lead state. The protected route also needs to prove the request limit and session handling.

I left `deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$prior_base" bash scripts/check-go.sh` to the orchestrator because that command starts PostgreSQL through the host Docker daemon. The exact revision 3 append comparison and baseline advance belong to the declaration landing. The paired cutover command `deploy/test/checks-s5.sh --cutover <candidate-commit>` is absent at the reviewed commit and requires the joint candidate. [Rollout gate](../plan.md#L351).
