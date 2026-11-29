# REVISE

The signed replay test allows cleanup from a replacement run to overwrite the original producer when the lead has already failed at promotion.

## Findings

### post-item-2 1 (MAJOR)

The signed replay case registers the report callback without registering the Agents run-change callback. Link promotes run 2, but the lead remains working until the replayed cleanup itself fails it. The separate promotion test releases an already failed lead with a STOPPED report. A scratch implementation that overwrote the producer only when applying a CLIENT_RESTARTED cleanup report to a final lead passed all four frozen test groups. After run 2 fails the lead, this regression would let the cleanup replayed by run 3 replace the producer from run 1 and make valid historical output from run 1 fail correlation. Register or exercise the Agents promotion callback in the signed fixture. Assert the restart failure, held checkout, and original producer before replay. Retain the rollback and stale-stream controls and assert the same producer and single restart note after release. This covers acceptance check A9 and dated decision 20. [Signed fixture](../../../../src/server/internal/agents/reports_test.go#L384) [Hook registration](../../../../src/server/internal/agents/reports_test.go#L952) [Promotion cleanup control](../../../../src/server/internal/agents/reports_test.go#L610) [Final release branch](../../../../src/server/internal/agents/reports.go#L149) [Decision 20](../decisions.md#L24)

### post-item-2 2 (MINOR)

The promotion test gives the working lead an owner stop intent with an empty command pointer. Its installed command belongs to a lead that is already final and is skipped by the promotion query. A scratch implementation that enqueued despite an unsettled command on the promoted lead passed all four frozen test groups. If an owner stops a working lead just before its client reconnects in a new run, this regression would attempt a second enqueue, fail to install its pointer, and roll back promotion. Seed a live lead with an exact owner intent and an installed unsettled command. Assert the promotion commits, the original command and attribution survive, and there is no second enqueue for that lead. This covers plan item 2 and acceptance check A6. [Promotion setup](../../../../src/server/internal/agents/reports_test.go#L536) [Command reuse guard](../../../../src/server/internal/agents/reports.go#L220) [Pointer installation](../../../../src/server/internal/agents/stop_intents.go#L51) [Promotion rule](../plan.md#L131)

### post-item-2 3 (MINOR)

Every asserting release case with a terminal note uses turn 1. A scratch implementation that always assigned release notes to turn 1 passed all four frozen test groups. After the owner sends a second message and stops the lead, this regression would put the stop note on the initial goal instead of the turn that stopped. Add attributed stop cases with a later active turn and a later last turn on an idle lead. Assert the exact note turn and unchanged earlier history. This covers plan item 2. [Release assertions](../../../../src/server/internal/agents/reports_test.go#L187) [Note turn selection](../../../../src/server/internal/agents/reports.go#L158) [Report rules](../plan.md#L129)

## Grade

8/10. The findings concern regression coverage. By reading the assigned implementation, the release keeps the original producer and selects the active or last turn, and promotion reuses an installed stop attempt.

## Scenario results

The plan and latest pre-build register assign the unreviewed mechanisms to items 8 and 9. Item 2 has no such mechanism. The integrated scenario rows that touch item 2 yielded the following local evidence. [Plan](../plan.md#L312) [Register](round-1-findings.md#L20) [Post-build checks](../plan.md#L353)

| Scenario | Confirmed live in the isolated tests | Still requires the joined candidate |
|---|---|---|
| Stop during startup, replay of an intervening run's cleanup, and same-run reconnect. | The signed peer applied the startup stop before interrupted settlement. A replaced stream could not apply cleanup. The replay kept the original producer in the exercised branch. Direct promotion queued one attempt per earlier live lead and a same-run callback added none. | Actual group exit, durable refusal, the typed report route, and the real stop attempt before the sweep. |
| Restore, lost Welcome, and failed release. | The injected Projects error left the Link mark at 1 and preserved the Agent and Projects hold projections and exact stop intent. Replay advanced the mark to 2, released the hold, and saved first-commit evidence. The duplicate replay did not reapply the release. | Fresh-inventory gating after restore and lost Welcome, the retained prompt control, and new-project admission after the release. |
| Removal with at least 254 memberships. | The fixture had 254 added memberships, 257 historical leads, and 256 occupied slots before removal. It committed three Agents refresh references and five total with a Projects removal double. It kept conversation history and the other machine's occupied slot. | The actual Projects removal hook, aborted and replaced watches, and usable admission on the other machine. |
| Delayed thread delivery and replacement after refresh. | Terminal report cases checked the stored thread barrier. The removal test checked the saved global thread refresh. | Ordered website frames, session revocation and replacement snapshots. Link's refresh selector at the assigned commit is a staged declaration that returns false. |

[Replay and rollback](../../../../src/server/internal/agents/reports_test.go#L384) [Startup watermark](../../../../src/server/internal/agents/reports_test.go#L460) [Promotion](../../../../src/server/internal/agents/reports_test.go#L536) [Removal](../../../../src/server/internal/agents/removal_test.go#L54) [Staged refresh selector](../../../../src/server/internal/link/feed_refresh_stub.go#L5)

By reading, the lifecycle changes, exact hold release, late-start finality, and machine removal satisfy the item 2 state and transaction rules in the reviewed code. The item uses the machine-locked transaction supplied by its caller and returns storage and Projects callback errors to that caller. Issue 1733's shared lookup keys on machine, agent and start. Confirmed live, omitting any one of those keys made the corresponding neighboring-intent test fail. [Report lookup and lifecycle](../../../../src/server/internal/agents/reports.go#L38) [Release](../../../../src/server/internal/agents/reports.go#L128) [Removal](../../../../src/server/internal/agents/removal.go#L12) [Exact stop-intent lookup](../../../../src/server/internal/agents/stop_intents.go#L22)

## Pinned verification and mutations

Reviewed the five assigned files in the range `ee0254519ae4f3bba3538fa2b120f52bfe4b39a5..fb0d690e5add6635357b42adfffae0d17c52c541`. The frozen test file digests matched before and after the experiments. The package compiled with `go test ./src/server/internal/agents -run '^$'`.

I ran the focused suite in a single isolated archive with PostgreSQL 17.12 over a private Unix socket. The command below printed `PASS` and `ok github.com/qnlbnsl/lgtm-studio/src/server/internal/agents 5.707s`. It reported 32 passing tests and subtests, zero skips, and zero race diagnostics.

```sh
go test -race ./src/server/internal/agents -run '^Test(LeadReportLifecycle|LeadReleaseTransaction|LeadRunPromotion|AgentRemovalProjection)$' -count=1 -v
```

| Independent mutation | Confirmed live result |
|---|---|
| Release without the lead start match. | Exit 1. The wrong-tuple control observed a changed lead, thread, project, checkout or feed at `reports_test.go:253`. |
| Let a late start publish a working lead. | Exit 1. The timeout case rejected the changed final state at `reports_test.go:169`. |
| Bind the cleanup run as producer on each accepted known AgentEnded. | Exit 1. The signed replay rejected the new producer at `reports_test.go:445`. |
| Publish per-agent removal references. | Exit 1. The bounded write failed to commit at `removal_test.go:75`. |
| Omit the start, agent or machine from the stop-intent lookup in three independent runs. | Each exited 1. The same-agent, same-start and cross-machine cases respectively rejected the changed release at `reports_test.go:318`. |
| Rebind only when a CLIENT_RESTARTED cleanup report releases a final lead. Ignore an installed stop attempt at promotion. Always attach a release note to turn 1. | In three independent runs, each mutation passed all four focused test groups. |

The plan's workstream test selection also ran against the local PostgreSQL instance. It printed PASS for each of the four item 2 groups. The package command exited 1 with failures outside the assigned files.

## Commands for the joined candidate

The plan's Docker-backed fixture, real-client paired suite, private stack and whole-tree gate were not run in the sandbox. The assigned commit predates the joined revision 3 candidate and its typed routes, refresh selector and Stack fixtures. These are the plan's host commands for the remaining checks. [Agents verification](../plan.md#L168) [Integrated gate](../plan.md#L351) [Paired lifecycle verification](../../go-s5-stack-checks/plan.md#L235) [Paired restore verification](../../go-s5-stack-checks/plan.md#L312)

```sh
deploy/test/with-postgres.sh -- go test ./src/server/internal/agents -run 'Test(AgentsMigration|LeadCreationAtomic|CountHeldLeads|LeadReportLifecycle|LeadReleaseTransaction|LeadRunPromotion|AgentRemovalProjection|LeadOutput|AgentHarnessChoiceSelection|AgentThread)' -count=1 -v
deploy/test/with-postgres.sh -- go test -v -race -count=2 -timeout 40m ./src/linktest/...
deploy/test/with-postgres.sh -- bash scripts/check-go.sh
deploy/test/checks-s5.sh --cutover <candidate-commit>
```

Set `LGTM_LINK_BASE` to the reviewed freeze commit for the whole-tree check, as specified by the plan.
