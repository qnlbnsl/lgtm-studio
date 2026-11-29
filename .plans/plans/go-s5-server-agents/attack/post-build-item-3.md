REVISE

The output reducer increments item numbers without the plan's required overflow check and relies on database constraints to roll back wrapped values.

### post-item-3 1 (MINOR)

The reducer increments a signed item number when it reserves an identity and again when it appends a gap note. Both increments can wrap before the database write. A synthetic lead at the maximum signed 64-bit item number wraps on its next reservation. A lead one below the maximum wraps when a first gapped piece needs both a reservation and a note. Confirmed live, PostgreSQL rolled back both cases and preserved the goal, counters, identity count, output time and feed position. Exhausting the delivery revision also rolled back. Check capacity before reserving either number so the reducer can return a fixed error before it submits a wrapped value. Keep the rollback assertions at both allocation boundaries. (plan) [Checked-counter requirement](../plan.md#L89) [Identity reservation](../../../../src/server/internal/agents/output.go#L75) [Gap-note allocation](../../../../src/server/internal/agents/output.go#L94) [Database constraints](../../../../src/server/internal/agents/migrations/0001_agents.sql#L36)

### post-item-3 2 (MINOR)

The frozen suite accepts a watch that removes the masked permission-refusal subject from every live saved frame. The reducer assertions read the subject from storage, the populated snapshot asserts it in a replacement, and the ordered live watch asserts only agent-text frames. A regression at the live load boundary would leave a viewer with an incomplete refusal until the watch reopened. Confirmed live, stripping the subject in that boundary passed all five frozen tests. A scratch probe that submitted a real reducer report and read the next watch frame passed on the candidate and failed on the mutation. Add that assertion to the frozen watch coverage and keep the replacement assertion as a control. (A13, plan) [Stored refusal assertion](../../../../src/server/internal/agents/output_test.go#L190) [Snapshot assertion](../../../../src/server/internal/agents/thread_watch_test.go#L100) [Live assertions](../../../../src/server/internal/agents/thread_watch_test.go#L153) [Live load](../../../../src/server/internal/agents/thread_watch.go#L152)

**Grade.** 8/10.

### Post-build scenarios on the pinned commit

The four-file review covered the specified range through `02484edd9dfd033700ab3a6f579a71869c91a5cc`. The latest pre-build register and plan place the unreviewed mechanisms in items 8 and 9. Item 3 has no unreviewed fix entry. [Register](round-1-findings.md#L13) [Item 8](../plan.md#L312) [Item 9](../plan.md#L320)

- **Delayed output, replacement and revocation (A8, A20).** Confirmed live, the held watch delivered the current body of A at revision 2, B at revision 3 and A again at revision 4. The observed terminal barrier was 4. A global refresh ended the watch and its replacement retained both items in number order. Revocation before the next refresh returned the session-ended refusal without another frame. The reducer tests separately preserved accepted bytes and the first refusal note across repeats, and reopened a gap-recovered item at its original number. A browser and a real client losing the acknowledgement across a server restart require the joined candidate. [Scenario](../plan.md#L358) [Ordered watch test](../../../../src/server/internal/agents/thread_watch_test.go#L132) [Identity and refusal tests](../../../../src/server/internal/agents/output_test.go#L69)
- **Refresh publication (seam 7).** Confirmed live with a scratch substitute for the staged Link marker, a single transaction with two accepted reports advanced the thread from revision 1 to 3 and emitted one global save on each of `agent_thread` and `agents`. The watch ended with the lag refusal and its replacement carried both bodies. Removing the publisher's refresh branch passed all five frozen tests because the watch fixture seeds the marker and pinned Link always returns false. The builder identifies real marker selection and the assembled bound as Link's pending proof. [Publisher](../../../../src/server/internal/agents/output.go#L213) [Seeded refresh](../../../../src/server/internal/agents/thread_watch_test.go#L462) [Builder handoff](../../../../.foundry/go-rewrite/results/s5-agents-3-build.md#L50) [Seam 7](../../../epics/go-rewrite/sprint-5-seams.md#L21)
- **Late output and removal (A12, A19, A21).** Confirmed live, earlier-turn output grew while a later turn was active. Late output after finality preserved the terminal reason, hold and state barrier. The workstream selector also ran the removal fixture, which retained conversation history and recorded five references with a Projects refresh double. Joined removal still owns the affected replacement watches, the unaffected project watch and the returning client. [Late output test](../../../../src/server/internal/agents/output_test.go#L125) [Removal fixture](../../../../src/server/internal/agents/removal_test.go#L54) [Removal scenario](../plan.md#L360)

### Verification output and mutations

Confirmed live, the two frozen test digests matched. The package compile check printed `ok` in 0.006 seconds with `[no tests to run]`. I ran the plan's Go workstream command against disposable PostgreSQL 17.12 on a private Unix socket inside the sandbox. It printed `PASS` and package `ok` in 9.848 seconds, with 13 top-level passes, 70 subtest passes and zero skips. The five assigned roots printed `PASS` and package `ok` in 5.010 seconds on their own. After restoring the exact source, the race detector run of those roots printed `PASS` and package `ok` in 26.425 seconds, with zero skips. [Workstream selector](../plan.md#L168)

Each named mutation ran independently against the same database fixture and exited 1 on its intended assertion.

| Mutation | Observed failure |
|---|---|
| Count characters for the append position. | The text stopped at 16,388 bytes and revision 3, with 32,768 bytes and revision 4 expected. [Assertion](../../../../src/server/internal/agents/output_test.go#L43) |
| Append an already stored matching piece. | Replay changed the saved state or feed. [Assertion](../../../../src/server/internal/agents/output_test.go#L52) |
| Allocate a new number when recovering a gap. | The recovered text was absent at its reserved item number 2. [Assertion](../../../../src/server/internal/agents/output_test.go#L89) |
| Append a second permission-refusal note. | An identical repeat at a fresh event number changed the saved state or feed. [Assertion](../../../../src/server/internal/agents/output_test.go#L196) |
| Replace a tool with a lower revision. | The lower revision changed the saved state or feed. [Assertion](../../../../src/server/internal/agents/output_test.go#L178) |
| Read the snapshot revision in a separate transaction. | The earlier snapshot cut carried revision 2, with revision 1 expected. [Assertion](../../../../src/server/internal/agents/thread_watch_test.go#L127) |
| Stamp a save from the current row revision. | The first A frame carried revision 4, with revision 2 expected. [Assertion](../../../../src/server/internal/agents/thread_watch_test.go#L153) |

### Commands for the joined candidate

The host PostgreSQL wrapper, real client and browser checks, and whole-tree gate were outside this sandbox run. The pinned commit lacks the Sprint 5 paired output fixture and private cutover launcher. The orchestrator owns the following commands on the joined candidate and supplies the reviewed freeze commit as `LGTM_LINK_BASE` for the whole-tree gate. [Workstream selector](../plan.md#L168) [Whole-tree and cutover gates](../plan.md#L351) [Paired output gate](../../go-s5-stack-checks/plan.md#L235) [Browser gate](../../go-s5-stack-checks/plan.md#L407)

```sh
deploy/test/with-postgres.sh -- go test ./src/server/internal/agents -run 'Test(AgentsMigration|LeadCreationAtomic|CountHeldLeads|LeadReportLifecycle|LeadReleaseTransaction|LeadRunPromotion|AgentRemovalProjection|LeadOutput|AgentHarnessChoiceSelection|AgentThread)' -count=1 -v
deploy/test/with-postgres.sh -- go test -race -count=2 -timeout 40m ./src/linktest -run '^TestSprintFive(FixtureControl|Conversation|Permission|Termination|ClientRestart|Output|OutputFilter)$'
deploy/test/with-postgres.sh -- bash scripts/check-go.sh
bash deploy/test/checks-s5.sh --cutover <candidate-commit>
pnpm --filter @lgtm/frontend exec playwright test
```
