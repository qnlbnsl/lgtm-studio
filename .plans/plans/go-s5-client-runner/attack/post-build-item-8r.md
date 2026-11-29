SHIP.

# Post-build review of the repair of client runner item 8

Task identifier: `postbuild-go-s5-client-runner-item-8r`. Nonce: `ebbb30`. Requested reviewer model: `gpt-daybreak-blue-latest`, high effort. This interface did not expose the model to which that alias resolved. I did not build the code or write its tests.

The reviewed production range is `f0621687..87cfcc9c` on `sprint-0`, limited to `commands.go`, `runner_commands.go` and `session.go` in `src/client/internal/link/`. The frozen repair test is `sprint5_dispatch_repair_test.go` at commit `87cfcc9c`.

The top finding is that the production subscription order is correct, but every frozen required-report case accepts the opposite order, which can miss the only space notification and leave a completed action's receipt started indefinitely.

## Finding

### post-item-8r 1 — MINOR — The required-report tests do not prove the subscribe-before-append order

Tie: `plan` item 8 and H1. The plan requires the owner to subscribe for freed room before each nonblocking append attempt.

Statement: The production emitter takes `Store.spaceAvailable` before `tryAppendEvent`, but the frozen tests also pass when those two operations are reversed.

Evidence: By reading, the correct order is at `src/client/internal/link/runner_commands.go:366-381`. The full-outbox cases release their completion barrier and call `synctest.Wait` before they acknowledge or adopt at `src/client/internal/link/sprint5_dispatch_repair_test.go:143-173`. Confirmed live, moving the subscription from line 371 to after the refused attempt at lines 372-375 left all eight cases of `TestSprint5RequiredActionReportWaits` green in 1.728 seconds. The test therefore always lets the mutant subscribe before it frees room. The frozen file still matches `.foundry/go-rewrite/frozen-s5-runner-8r.sha256` by Secure Hash Algorithm 256.

Failure scenario: A future edit tries the append first. The full outbox refuses it. An acknowledgement or authoritative adoption closes the current space broadcast before the worker subscribes. The worker then waits on a new broadcast, although the outbox already has room, and the required report and done receipt wait until an unrelated later notification.

Fix: Add a deterministic store probe that acknowledges or adopts in the interval after `tryAppendEvent` returns zero and before a late subscriber can call `spaceAvailable`. Require the report to take the freed room and the receipt to finish without another notification.

## The four earlier findings are closed

| Earlier finding | State | Evidence |
|---|---|---|
| 1. Required description and repository reports bypass the Hello fence and space retry. | Closed. | By reading, `clientRun.attempt` installs the process owner's emitter before the first fence at `src/client/internal/link/session.go:210-215`. `appendRequiredEvent` subscribes before every fenced nonblocking attempt and waits without a lock at `src/client/internal/link/runner_commands.go:366-381`. `appendRequired` returns done only after a positive durable number at `runner_commands.go:338-363`, and `finishRunner` saves the receipt afterwards at `runner_commands.go:384-418`. Confirmed live, the eight description and repository cases passed for a higher Welcome, a failed attempt, an acknowledgement and authoritative adoption. The named “number during Hello” mutation failed at `sprint5_dispatch_repair_test.go:148` in both actions and both Hello cases. Finding `post-item-8r 1` records the remaining test gap, not a production fault. |
| 2. Runner admission and execution errors become ordinary failed results. | Closed. | By reading, an admission error returns to the owner at `src/client/internal/link/runner_commands.go:184-195`. `runAdmitted` preserves an execution error in its completion at `runner_commands.go:243-255`, and `finishRunner` returns it before deleting work or saving a result at `runner_commands.go:384-407`. Confirmed live, both frozen cases stopped the owner, kept the started receipt and sent no command result, while their fixed-refusal control still returned failed. |
| 3. A description can start after the conservative clock becomes unavailable. | Closed. | By reading, `serverClock.startingAt` rejects a zero, pre-admission or expired sample, and `runDescription` calls it in the worker immediately before the describer at `src/client/internal/link/runner_commands.go:258-291`. Confirmed live, the unavailable, expired and clock-lost-after-dispatch cases started no describer, numbered no report and returned expired at the original watermark. |
| 4. One held row writes a warning every heartbeat. | Closed. | By reading, `held` controls retry while `warned` controls the diagnostic at `src/client/internal/link/session.go:715-717` and `session.go:856-874`. A heartbeat no longer resets `warned`; advancing a row does. Confirmed live, the frozen case kept one warning across three heartbeats for each of two pauses and preserved the second row's bytes and number. |

## The plan has no place marked as unreviewed for this repair

By reading, neither the final plan nor `attack/round-1-findings.md` contains an `UNREVIEWED FIX` marker or a “Not reviewed before the build” entry for item 8 or this repair. There was no additional scenario under the first review step. The applicable Hello fence, full-outbox, clock and screening scenarios are the frozen cases above.

## The repair matches the plan and the binding designs

By reading, required reports are numbered only after the Hello sample has been reconciled, as H1 and plan item 8 require. A done receipt follows its report, so the server's result watermark cannot overtake that report under the running-agent design's report-before-result rule. Admission and execution evidence failures stop the local owner instead of claiming a contract-level refusal. The description checks the conservative clock at its first effect. The screening warning remains fixed and contains no secret.

The repair adds no wire name, number or compatibility path. I found no race, descriptor leak, swallowed local evidence error, secret in a log or error text, or permission change in the reviewed production diff. The item 9 stubs in `session.go` were excluded as instructed. Issue 1767 from the first item 8 review is outside findings 1 to 4 and is unchanged by this repair.

## The tests pass for this repair and expose one accepted mutant

The first unchanged scratch run reached no product assertion because the default Go build cache was read-only. The next unchanged run reached no product assertion because the sandbox presents `/` and `/tmp` as owned by user 65534. In the disposable copy only, I used a local Go build cache and the same narrow ownership shim recorded by the test writer: user 65534 counted as root only for those two exact ancestors. The state folder's other mode and ownership checks stayed active.

Confirmed live under the scratch-only `linkRevision = 3` change:

- The focused repair and original item 8 selector passed every case and printed `ok` for `src/client/internal/link` in 3.789 seconds.
- The full Link package ran with the race detector for 135.666 seconds. Only `TestSprint5FreshInventory`, `TestSprint5InventoryReplacement` and `TestSprint5InventoryPhases` failed. They are the three expected item 9 tests, and every repair test passed.
- The recursive client gate failed only the item 9 cases listed in `.foundry/go-rewrite/runner9-expected-red.txt`. The unaffected packages passed. The failing top-level cases were the three inventory tests above, `TestSprint5InventoryReplayOutput`, `TestSprint5RemovedStopsRunner`, `TestSprint5NativeRecoveryBeforeDial`, `TestSprint5OpenedDirectoryLaunch`, `TestOutgoingDirectScreeningWaitsAndResumes`, `TestOutgoingFilterExecutable` and `TestRevisionTwoExecutableStop`.
- The scripted-agent package passed its eight cases and printed `ok` in 1.592 seconds.
- `go vet ./src/client/...`, the Darwin cross-build and `gofmt -l` on the three reviewed production files printed nothing.

Confirmed live, replacing the required emitter with a direct store append made the named number-during-Hello mutation fail at `sprint5_dispatch_repair_test.go:148`. Confirmed live, moving the subscription after the refused append left all eight required-report cases green. That accepted wrong implementation is finding `post-item-8r 1`.

I did not run the paired PostgreSQL suite, the whole-tree PostgreSQL gate, a native macOS run, an installed service or a signed-in real harness. This sandbox assignment forbids starting or requesting those host runs. The orchestrator runs them.

## Grade

9 out of 10. The production repair closes all four earlier findings and catches the named numbering mutation. One liveness-critical ordering rule is implemented correctly but is not pinned by its frozen repair test.
