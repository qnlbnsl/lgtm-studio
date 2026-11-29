# REVISE

A lower thread snapshot can reuse the pre-restore Agent record and leave exact-turn actions eligible immediately after a restore.

## Findings

### post-item-5 1 — MAJOR — A lower thread snapshot can reuse the Agent attempt that backed the old window

**Plan and decision 22 of 2026-11-28.** The handle can publish an Agent from a newly initialized attempt while leaving `windowAgentAttempt` set to the previous attempt. The assignment at reconciliation only fills an empty slot. A saved thread item can update the slot, but no item needs to arrive between Agent reconnection and thread rollback. The rollback then treats the current Agent as fresh because its attempt differs from that stale slot. The Agent revision records the last state change, so ordinary output can advance the thread well beyond it. [Attempt tracking](../../../../src/frontend/src/server/agent-thread.ts#L58) [Reuse check](../../../../src/frontend/src/server/agent-thread.ts#L83) [Saved item path](../../../../src/frontend/src/server/agent-thread.ts#L99) [Agent revision contract](../../../../src/contracts/proto/lgtm/v1/agents.proto#L119) [Decision 22](../decisions.md#L26)

**Confirmed live.** I showed a thread at revision 21 with a Working Agent at state revision 2 and active turn 1. I reopened only the Agent watch and observed that the new attempt backed the same window. I then replaced the thread at revision 3 while that Agent attempt was still current. At both widths, the restored items appeared with the pre-restore Agent, active turn 1, and `ready=true`. The plan requires the replacement to withdraw that evidence and request a fresh Agent snapshot.

**Fix.** Record which attempt supplied each published Agent even when its publication leaves the thread items alone. Retire the attempt that actually backed the old window on rollback. Verify two Agent attempts against one unchanged thread window before delivering a lower thread replacement.

### post-item-5 2 — MAJOR — An Agent-first restore can enable Send against the old transcript

**Plan and A20.** The rollback guard compares the new Agent revision only with the last observed Agent revision. An independent thread watch can be ahead of both Agent records. A restored revision between those two bounds passes the ordinary presentation barrier against the old thread, even when its replacement thread has yet to arrive. [Agent reconciliation](../../../../src/frontend/src/server/agent-thread.ts#L48) [Replacement rules](../plan.md#L239) [Check A20](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L785) [Older server database](../../../../docs/specs/2026-11-28-server-authority-on-history-design.md#L94)

**Confirmed live.** I held the old thread at revision 21 with a Working Agent last observed at state revision 10. A new Agent attempt delivered the restored Idle state at revision 13 while the old thread still contained the next turn. At both widths, the handle published Idle and `ready=true` against revision 21 before the restored thread arrived. The planned composer could enable Send while still showing an answer the server has lost. [Send readiness](../plan.md#L263)

**Fix.** When a new Agent attempt supplies a changed state below the retained thread head, require a replacement thread snapshot before promoting it. Coordinate the thread retry so an independent Agent reconnect can obtain that snapshot. Keep the per-thread delivery revision as the presentation barrier once the snapshots are paired. Add the intermediate-revision case to the Agent-first probe.

### post-item-5 3 — MINOR — The frozen gate accepts a stale Agent after an empty replacement

**Plan.** The production handle correctly clears its eligible Agent when a current record snapshot omits the selected lead. The frozen rollback cases always include the selected lead in the new Agent snapshot. The empty replacement case empties only the thread. [Omission handling](../../../../src/frontend/src/server/agent-thread.ts#L37) [Frozen empty thread](../../../../src/frontend/e2e/agent-thread.test.ts#L244) [Frozen Agent replacements](../../../../src/frontend/e2e/agent-thread.test.ts#L296)

**Confirmed live.** I changed the omission branch in the scratch copy to keep the old eligible Agent with `ready=false`. Every frozen case accepted that wrong implementation at both widths. The run printed `6 passed (8.4s)`. A handle using that implementation could keep showing the old status and failure after a replacement Agent snapshot dropped the lead.

**Fix.** Reopen the Agent watch after observing an eligible lead, send an empty Agent snapshot, and assert in the next observed update that the eligible Agent is absent and readiness is false.

## Grade

7 out of 10.

## Committed screens and verification

- **Item 5 adds zero visible changes to the committed screens.** By reading the `dfea5a6c..1812fdb0` diff, the commit changes two browser data files. Its only caller of `followLeadThread` is the test probe. The mounted lead column, its controls, and the transcript renderer are later items. [Production handle](../../../../src/frontend/src/server/agent-thread.ts#L17) [Probe caller](../../../../src/frontend/e2e/support/agent-thread.probe.ts#L54) [Mounted route and shell](../plan.md#L287)
- The plan and round-one register mark unreviewed mechanisms in items 4 and 7. Item 5 has no marked mechanism. I ran the item 5 portion of the post-build rollback scenario in the browser. The frozen cases held Working until the ending delivery revision, confirmed both simple rollback orders, and rejected callbacks from retired attempts. The two additional rollback probes printed `4 failed` on the unmodified commit, one failure per probe at each width. The mounted column and offline Stop agent belong to items 6 and 7. [Register](round-1-findings.md#L12) [Post-build scenario](../plan.md#L362)
- The item gate `pnpm exec playwright test --config src/frontend/playwright.config.ts agent-thread.test.ts` exited zero on `1812fdb0` with `6 passed (7.9s)`. I used the line reporter and an archive with the existing dependencies. The frozen test files were committed in `db4911e3` and are identical through `1812fdb0`. Both frozen digests printed `OK`, and the scoped whitespace check exited zero. The frontend type check printed `$ tsc --noEmit` and exited zero. [Item gate](../plan.md#L348)
- The full browser run on `1812fdb0` printed `8 failed` and `372 passed (3.9m)`. The eight failures came from the standalone mock launcher, which could not use a symbolic link as the package manager's task state directory. I gave the scratch archive its own dependency directories and reran those eight cases with `--last-failed`. The rerun exited zero and printed `8 passed (23.3s)`. [Standalone launcher](../../../../src/frontend/e2e/support/repository-server.ts#L343)

### Planned mutations

| Scratch change | Frozen desktop result |
|---|---|
| Advance the barrier from the global feed position. | Exit 1 with `1 failed`. Idle was published at the first answer delivery. [Assertion](../../../../src/frontend/e2e/agent-thread.test.ts#L164) |
| Compare the revisions as JavaScript Numbers. | Exit 1 with `1 failed`. The next Agent revision qualified while the thread was still one revision behind. [Assertion](../../../../src/frontend/e2e/agent-thread.test.ts#L197) |
| Append replacement snapshot items to the previous window. | Exit 1 with `1 failed`. The empty replacement retained the old items. [Assertion](../../../../src/frontend/e2e/agent-thread.test.ts#L252) |
| Accept decoded callbacks from retired thread attempts. | Exit 1 with `1 failed`. The retired callback returned true and its marker reached the window. [Assertion](../../../../src/frontend/e2e/agent-thread.test.ts#L253) |

### Integrated and host checks

The assembled candidate is required for the mounted browser case in `agent-views.spec.ts`, the paired PostgreSQL command `deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 25m -v ./src/linktest/...`, the private-stack command `bash deploy/test/checks-s5.sh <candidate-commit>`, and the whole-tree command `deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$LGTM_LINK_BASE" bash scripts/check-go.sh`. Those commands remain for the orchestrator. The deployed A22 session remains the owner's check. [Browser and host gates](../plan.md#L348) [Joint candidate](../../../epics/go-rewrite/sprint-5-seams.md#L173)
