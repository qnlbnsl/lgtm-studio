SHIP

The frozen collection tests accept a lead record that publishes the latest thread revision in place of the revision recorded when the lead changed state.

### post-item-7 1 (MINOR)

The whole-record comparison only uses starting leads whose thread head and state revision are both 1. Check A20 depends on the state revision so the browser can show each lead state after its corresponding thread updates arrive. The built projection reads `state_thread_revision`. [Frozen snapshot and save assertions](../../../../src/server/internal/agents/collection_watch_test.go#L34) [Projection](../../../../src/server/internal/agents/collection_watch.go#L24) [State revision rule](../plan.md#L89) [Check A20](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L785)

Confirmed live, replacing `state_thread_revision` with `thread_revision` left all three frozen item 7 suites green. A separate watch probe failed under the same mutation. Both frames reported the thread head of 3, while the working snapshot needed revision 1 and the failed save needed revision 2. When later output advances the head and thread delivery lags, the browser could delay showing a state whose required updates have already arrived. Add a lead with distinct revisions and assert the state revision on both the initial snapshot and the subsequent save.

**Grade.** 9/10.

### Evidence on the pinned commit

The review covered the six assigned files at commit `cfaa829db96443b4079054cb97f98c8319197687`. The three frozen test digests matched. The server packages compiled with `go test ./src/server/... -run '^$'`. Database tests ran in the sandbox against a disposable PostgreSQL 17.12 instance on a private Unix socket.

- **Pre-build review gaps.** By reading, the plan and latest register assign the unreviewed mechanisms to items 8 and 9. The observations below cover item 7's share of the joined scenarios. [Register](round-1-findings.md#L20) [Post-build scenarios](../plan.md#L353)
- **Harness choices, check A18.** Confirmed live, a scan with duplicate installed Claude Code entries enqueued one five-minute description command and exposed a stable pending choice. The matching 32,768-byte cut description stayed selectable with its option order intact. A stale refusal left the prior result in place. A matching refusal made the choice unavailable. An inventory loss removed the visible choice, and rediscovery reused its identifier. Removing newest-command correlation failed the stale refusal assertion at line 75. [Choice writer](../../../../src/server/internal/agents/choices.go#L22) [Frozen choice checks](../../../../src/server/internal/agents/choices_test.go#L38)
- **Repository root and occupied slots, checks A17 and A19.** Confirmed live, the reported root round-tripped independently from the workspace, including transitions between present and absent roots. Reported limits of 4, 65, 64, 1 and 0 saved as 4, 64, 64, 1 and 0. Both seeded holds survived the facts changes. Removing the root assignment failed the stored and accessor assertions for the three present-root cases. The separate `TestCountHeldLeads` control kept final held leads counted and reduced the count only after the fixture release committed. [Facts writer](../../../../src/server/internal/machines/store.go#L253) [Root checks](../../../../src/server/internal/machines/repository_root_test.go#L36) [Held-lead control](../../../../src/server/internal/agents/records_test.go#L338)
- **Collection delivery, checks A8, A20 and A21, and seam 7.** Confirmed live, the frozen watches delivered sorted snapshots and whole saves at the shared feed positions, then the stable removed choice identifier. A fixture refresh aborted both affected watches and their replacements read the committed state. Session revocation took precedence over refresh. Idle and blocked watches both ended with the fixed session-ended sentence and no extra frame. A separate seeded lead probe confirmed the working lead exposed its active turn, owner stop and hold. The failed save cleared the turn and stopping flag, preserved the seeded hold and projected the machine-removal failure. [Watch sources](../../../../src/server/internal/agents/collection_watch.go#L24) [Frozen watch checks](../../../../src/server/internal/agents/collection_watch_test.go#L28)
- **Choice publication when Link selects refresh, seam 7.** The pinned Link declaration always returns false. In the scratch copy, a simulated selection let the real choice writer apply a matching description and clear the choice on an inventory loss in the same transaction. Confirmed live, the write committed one global saved `!refresh` reference and retained the invalidated pair's identifier. The choice watch aborted, its replacement had an empty snapshot and the unaffected lead watch still delivered its next save. Removing the publisher's refresh branch failed the probe with two references. [Staged declaration](../../../../src/server/internal/link/feed_refresh_stub.go#L5) [Choice publisher](../../../../src/server/internal/agents/choices.go#L104) [Seam 7](../../../epics/go-rewrite/sprint-5-seams.md#L21)

### Test commands and output

```sh
go test ./src/server/internal/agents ./src/server/internal/machines -run '^Test(AgentHarnessChoiceReports|AgentCollectionWatches|MachineRepositoryRootFacts)$' -count=1 -v
```

The command exited 0 with all three top-level tests and every subtest passing. The Agents and Machines packages reported `ok` in 32.739 and 0.134 seconds. The broader plan selector also ran with PostgreSQL. All item 7 cases passed again, as did `TestWatchGlobalRefresh`. Its aggregate exit was 1 in cases outside the assigned files.

Repeating the focused command with `-race` exited 0 with all three top-level tests and every subtest passing. The Agents and Machines packages reported `ok` in 42.392 and 1.163 seconds.

### Checks for the joined candidate

The targeted commands for the assembled Link and paired repository and choice fixtures reported `testing: warning: no tests to run` on the pinned commit. The joined candidate must supply the live root-to-command result, exact nested wire boundary with a durable mark, and live selection of feed refresh. The integrated matrix also requires actual bounded machine removal with at least 254 memberships, release rollback and replay, delayed terminal thread delivery in the browser, and the protected route limits. The sandbox probes above cover the collection and storage portions. The real paired client, browser, and whole-tree gates remain with the orchestrator. [Integrated verification](../plan.md#L349) [Scenario matrix](../plan.md#L353) [Paired commands](../../go-s5-stack-checks/plan.md#L312)

```sh
deploy/test/with-postgres.sh -- go test -count=1 -v ./src/server/servertest -run '^Test(SprintFiveLinkFrameBudgets|ServerLinkRevisionThree(RepositoryRoot|FeedBudget))$'
deploy/test/with-postgres.sh -- go test -race -count=2 -timeout 40m ./src/linktest -run '^(TestSprintFive(SnapshotControl|HeldStarts|HistoryEffects|Repository|HarnessChoices)|TestServerAuthorityOnHistory.*|TestSprintFour.*)$'
deploy/test/with-postgres.sh -- bash scripts/check-go.sh
bash deploy/test/checks-s5.sh --cutover <candidate-commit>
bash deploy/test/checks-s5.sh <candidate-commit>
pnpm --filter @lgtm/frontend exec playwright test
```

The whole-tree command uses the reviewed freeze commit as `LGTM_LINK_BASE`.
