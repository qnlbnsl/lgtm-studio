REVISE.

# Post-build review of client runner item 9, the runner composition

Task identifier: `postbuild-go-s5-client-runner-item-9`. Nonce: `7e70d6`. Reviewer model: `claude-sonnet-5-5`, high effort. I did not build this code or write its tests.

The reviewed production range is `8a743e0e..c929b0c3` on `sprint-0`, limited to the eight client files of commit `c929b0c3`. The frozen tests are the twelve files in `.foundry/go-rewrite/frozen-s5-runner-9.sha256`. All twelve hashes matched in my scratch copy.

The top finding is that no test proves the default repositories folder is prepared as a private folder and published in `Facts.repository_root`, so three wrong implementations of that duty pass every test.

## What I ran

All runs used one scratch copy made from `git archive c929b0c3`, with `const linkRevision = 3` set in `src/client/internal/link/conn.go` there only. The shared checkout was not touched.

- The whole client suite, `go test -race -count=1 -timeout 20m ./src/client/... ./src/client/clienttest/testdata/scripted-agent`, passed in every package and exited zero.
- The named tests of the Done-when row for item 9 passed, with the race detector. They are `TestSprint5FreshInventory`, `TestSprint5InventoryReplacement`, `TestSprint5InventoryPhases`, `TestSprint5InventoryReplayOutput`, `TestSprint5NativeRecoveryBeforeDial` and `TestSprint5RemovedStopsRunner`.
- No `UNREVIEWED FIX` place belongs to item 9. I found none in the plan or in `attack/round-1-findings.md`, so there was no such scenario to run.
- No process of the scripted agent, the guard or the client was left after my runs.

I could not run, and the orchestrator must run on the host:

- `deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 20m ./src/linktest/...`, the paired suite, which needs PostgreSQL.
- The macOS half of the guard and recovery tests, which needs a macOS host.

## Mutations

Each mutation was applied alone to a scratch copy and restored afterwards.

| Mutation | Result |
|---|---|
| Snapshot too early: number the inventory before Facts and HarnessesFound | Caught. Seven subtests of `TestSprint5FreshInventory` fail. |
| Keep a retired snapshot: do not retire the generation when the stream is replaced | Caught. Two subtests of `TestSprint5InventoryReplacement` fail. |
| Keep a withdrawn snapshot: neither cancel nor clear the priority on withdrawal | Caught by `withdrawn and restored approval numbers one fresh snapshot`. |
| Omit preparation from the inventory | Caught. Five subtests across `TestSprint5InventoryReplacement` and `TestSprint5InventoryPhases` fail. |
| Omit cleanup from the inventory | Caught. Three subtests fail. |
| Count only the adapter for liveness | Passes. Decision 35 exempts it, because the supervisor ends the group when the adapter exits. |
| Dial before recovery | Caught. Four subtests of `TestSprint5NativeRecoveryBeforeDial` fail. |
| Leave a child on removal: skip the runner shutdown | Caught. `TestSprint5RemovedStopsRunner` fails. |

My own extra mutations, which the plan does not name:

| Mutation | Result |
|---|---|
| Withdrawal cancels the snapshot but never clears the inventory priority | Passes. See post-item-9 3. |
| The liveness probe of the group always answers alive | Passes. See post-item-9 4. |
| Facts publish the configured root without opening it | Caught by `Facts carry a usable repository root and omit any other`. |
| The default repositories folder is not checked for mode `0700` | Passes. See post-item-9 1. |
| The default repositories folder is made with mode `0755` | Passes. See post-item-9 1. |
| The default repositories folder is not made at all | Passes. See post-item-9 1. |

Removing only the cancel call on withdrawal also passes, but it is equivalent in behaviour, because `tryApprovedReport` refuses to number an inventory whose generation is not the priority. I do not report it.

## Findings

### post-item-9 1 — MAJOR — plan

The plan's duty to prepare the default repositories folder has no test, so a wrong implementation passes every test.

The plan text for item 9 says to prepare the missing default repositories directory as a private direct child of the state root, to treat an explicit setting equal to the default the same way, and to withhold an unsafe or unavailable root. The code does this in `configuredRepositoryRoot`, at `src/client/internal/link/report.go:145-157`, with the make call at line 149 and the mode check at line 154. The only test of a published root, `testSprint5FactsRoot` at `src/client/internal/link/sprint5_inventory_test.go:625`, uses a configured root that is not the default. Its three cases are an existing root, a missing root other than the default, and a root whose path matches a credential. None of them has a configured folder equal to the default.

Failure scenario: a builder changes the make mode to `0o755`, deletes the make call, or deletes the mode check. The whole client suite, the link package and the app package all still pass. A default machine then publishes no `repository_root`, because the folder is missing or has a wider mode, and "Add repository" and "New repository" have no root on that machine. A deletion of the mode check publishes a root that other users can read. I ran all three mutations and each passed.

Fix: add a case in which the configured folder equals the default and does not exist. It must expect a folder with mode `0700`, owned by the effective user, and a published canonical root. Add a second case in which the default exists with mode `0755` or as a link. It must expect no published root.

### post-item-9 2 — MINOR — A15 and plan

The file that the client screens for the sign-in secret can differ from the file that the agent reads.

`runnerSignInSource` at `src/client/internal/app/client.go:171-182` takes the folder from `CLAUDE_CONFIG_DIR` and falls back to `HOME/.claude`. The environment of the agent is built by `runnerEnvironment` at `src/client/internal/app/client.go:226` and by the allow-list in `src/client/internal/runner/guard.go`, and `CLAUDE_CONFIG_DIR` is on neither. The plan names the allow-list exactly, and the allow-list is right. So the agent reads `HOME/.claude/.credentials.json`.

Failure scenario: the service environment sets `CLAUDE_CONFIG_DIR` to another folder. The filter screens the file in that folder, or screens nothing if it is absent, because a missing file is allowed. The agent reads the file in the home folder, and its token is never masked in a thread. This is a hardening point, so I give what must hold and where: the file the filter reads must be the file the adapter's environment resolves, and that rule must hold in `runnerSignInSource`. Plan item 6 says the same: use the credential source of the selected launch recipe.

A smaller, related point: `runnerEnvironment` takes the `LC_` names from the real process environment at `client.go:229` but takes their values from the injected `getenv`. With an injected `getenv` the names and values come from different sources. The fix is to take both from the same source.

### post-item-9 3 — MINOR — A15 and plan

A withdrawal test cannot detect a stale inventory priority.

On withdrawal, `session.go:884-886` clears the inventory priority. In `testSprint5WithdrawnApproval` at `sprint5_inventory_test.go:853`, no runner report is produced between the withdrawal and the restore. I removed only the clear call. The cancel stayed. The six named tests passed.

Failure scenario: after a withdrawal the priority points at a snapshot that is never numbered. `appendEvent` returns `ErrOutboxFull` and `tryRunnerReport` returns without numbering, for every ordinary report. A release of an agent that died during the withdrawal then waits until a new HarnessesFound takes the priority. A waiting machine may not get one for a long time. Fix: during the withdrawal, let a fixture agent end or let a command report, and require that its number is taken, or that it is held back only for the stream that was replaced.

### post-item-9 4 — MINOR — plan

The probe of live group members is never reached by a test, so a constant answer passes.

`WithInventory` calls `guardGroupHasLiveMembers` at `src/client/internal/runner/runner.go:848` only when the journal has a process identity and `GroupGone` is false. It then reads the journal again, and a `GroupGone` record overrides the probe. The tests in `TestSprint5InventoryPhases` hold the group either alive or already recorded as gone. I replaced the probe with a constant `true`, and I replaced it with a check on the guard process only. Both passed. Decision 35 exempts the second, but not the first.

Failure scenario: the guard dies without writing `GroupGone` while the group has already ended. The inventory lists a process that is not alive, until the next recovery settles the journal. Fix: add a case in which the group is ended by the test without the guard recording it, and require `process_alive` to be false.

### post-item-9 5 — MINOR — plan

A failed shutdown hides a store fault and a close error.

At `src/client/internal/link/session.go:167-169`, `closeErr` is read from `store.Close()` and then, if `shutdownErr` is not nil, the function returns `runnerFailure` and drops `closeErr`, `recoveryErr` and `scanErr`. A store fault code that `stopForStore` would have reported is lost, and the process exits with the code `runner_failed` alone.

Failure scenario: a store fault fences writes, the emitter reports it, and the shutdown of a runner also fails. The log names only `client_stop_failed`, so the person looks for the wrong cause. Fix: log the joined store errors before returning, or return the store stop when it has a fault code.

### post-item-9 6 — MINOR — plan and decision 34

The normal client has no launch, so every real start and every description ends as "adapter missing".

`openStart` at `src/client/internal/runner/runner.go:423` returns `errGuardAdapter` when `Options.Launch` is nil, and the describer does the same through its nil `resolve`. `configureRunner` at `src/client/internal/app/client.go:140-215` sets `Launch` only from the test fixture. The adapter cache that the plan assigns to the second half of item 3 does not exist in the tree yet. This matches the state of the plan, since item 3 is open, and the plan text for item 9 says that a nil fixture uses normal settings.

Failure scenario: the joint candidate flips the link to revision 3 before the adapter cache is wired. The machine then reports a usable harness list with the agent limit but cannot start any agent, and no test fails. Fix: add the wiring to the joint candidate's checklist, with a test that a nil fixture reaches the cache, so the gap shows when the revision is flipped. No code change is needed in item 9 itself.

## Checks without a finding

I read the following and found no defect.

- Lock order: the emitter is never called under the runner lock. `runner.go:324`, `546` and `646` and `turn.go:136`, `221` and `284` all call it outside `Runner.mu`, so the order numbering gate, lifecycle lock, filter, store holds (plan item 9, A8–A12).
- `Recover` and `RecoverDescriptions` run before `before-first-dial` in `startRunner` (`session.go:220-250`), and `shutdownRunner` runs before `store.Close()` on the stop path and on the failed start path (A9, A21).
- The inventory follows Facts and HarnessesFound in `publishApprovedReports` (`sprint5_inventory.go:20-42`), takes the priority after HarnessesFound is numbered, and clears it when numbered or retired (H1, H2, H5–H10, H13 for the parts that item 9 touches).
- `OpenRepositoryRoot` closes its descriptor in `factsEvent`, so no descriptor leaks per approved attempt.
- `agent_limit` is checked to be from 1 to 64 in `config.go`, which matches the bound in `runner.New`, so `NewRunner` cannot fail on a valid setting.

## Grade

8 out of 10.
