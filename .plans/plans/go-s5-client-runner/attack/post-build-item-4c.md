# Post-build review of item 4: guard the adapter and recover earlier process groups

Task identifier: postbuild-go-s5-client-runner-item-4c. Nonce: 9a6835. Reviewer: claude-sonnet-5-5 at high effort, who did not build the code or write its tests.
Reviewed range: `95c4f0614d9ce1dcf864111052575a6376315086..c536fa12` on branch `sprint-0`.

## Verdict

REVISE.

## Top finding

The supervisor process has no signal handling and shares the client's process group and service control group, so an ordinary stop of the client or the service kills it before it writes the exit proof, and every later recovery then fails closed for good (post-item-4c 1).

## What I ran and what I could not run

I ran everything in a scratch export of commit `c536fa12`, so the shared checkout was untouched.
`go test -race ./src/client/internal/runner -run '^TestSprint5Guard(Journal|Native)$' -count=1 -v` passed: seven journal cases in 1.95 seconds and twelve native cases in 11.28 seconds.
The plan's first selector across `runner`, `link` and `app` passed for `TestSprint5GuardJournal`, `TestSprint5OutputLimits`, `TestSprint5OutgoingSecrets` and `TestSprint5CredentialRefresh`.
The runner half of the plan's second selector passed, including `TestSprint5GuardNative`.
The other half of that selector fails at setup, because the package `src/client/clienttest/testdata/scripted-agent` does not exist yet; that package belongs to item 3 and is not a finding against item 4.
`go build ./...` and `go vet ./src/client/...` passed, and `GOOS=darwin GOARCH=arm64` build and vet of the client passed.
I could not run `src/client/internal/runner/guard_darwin.go` on macOS, so the orchestrator must run `go test -race ./src/client/internal/runner -run '^TestSprint5Guard(Journal|Native)$' -count=1 -v` on the macOS host.
I could not run `TestSprint5NativeRecoveryBeforeDial`, which belongs to item 9, and I could not run the unit under a real service manager, so post-item-4c 1 rests on the unit text and on a signal experiment in the scratch copy.
The plan has no `UNREVIEWED FIX` marker for item 4, and I found no item 4 entry under "Not reviewed before the build" in the attack registers, so check 1 had nothing to run beyond the plan's post-build scenarios, which the frozen native tests already cover.
I left no process behind, and I removed my scratch folder by its exact path.

## Findings

### post-item-4c 1 — MAJOR — A9, plan item 4 text and its residual list, issue 1671

Statement: The supervisor is started without its own process group and installs no signal handler, so any signal that kills the client's group or the service's control group also kills the supervisor, and the adapter group is then left running with no exit proof.

Evidence: `src/client/internal/runner/guard.go:212` gives a separate group only to the leader, so the supervisor stays in the client's group. No file of the guard package calls `signal.Notify` or `signal.Ignore`. `deploy/lgtm-client.service` lines 5 to 12 set no `KillMode`, so the service manager's default of killing the whole control group applies, with `TimeoutStopSec=10`. In a scratch test built on the frozen fixture I started a client, waited for the guarded record, confirmed that the supervisor's parent and group were the client's, and sent the supervisor a termination signal (SIGTERM). The supervisor died, while the guard, adapter and child stayed alive, the record stayed in phase guarded without `group_gone`, and `recoverGuard` returned "process group exit is unconfirmed" after the client was killed.

Failure scenario: The owner runs `systemctl --user restart lgtm-client.service` or presses Control-C in a foreground run, while an agent works. The supervisor dies without a proof, the replacement client can never confirm the old group, and it withholds the replacement Hello and every release, so the machine stays offline until someone deletes the journal by hand. The plan's residual note at `.plans/plans/go-s5-client-runner/plan.md:185` accepts supervisor loss that no kernel feature prevents. A missing signal handler on the normal stop path is not that residual.

Fix: The supervisor must ignore the interrupt, hangup and termination signals and leave only on closure of the control pipe or on guard exit, then terminate the group and write the proof. That takes about 5.25 seconds at most, which fits inside the unit's ten-second stop timeout. A frozen test case that sends such a signal to the supervisor must be added, and it needs the orchestrator because the test file is frozen.

### post-item-4c 2 — MAJOR — A9, plan item 4 text, row 4 of the plan's "Done when"

Statement: A record without a durable `group_gone` can never be recovered, even when the recorded boot identity differs from the current boot, where the absence of every old process is certain.

Evidence: `src/client/internal/runner/guard_journal.go:209-234` returns an error in every case that has no proof. The identity probe at line 224 only compares a live process with the record, so the recorded `boot_identity` is never compared with the current boot to prove absence. The frozen case "unrelated group at a reused identity" at `src/client/internal/runner/guard_test.go:228-241` writes `different-fixture-boot` and requires a failure, so the test pins this decision.

Failure scenario: Power is lost or the machine reboots while an agent runs. After the reboot every old process is gone, yet the record has no proof, and recovery fails for the same reason as in finding 1. The plan, at `plan.md:179`, says the replacement client refuses to dial until old groups are verified gone, and after a reboot they are verifiably gone.

Fix: Recovery must first compare the record's boot identity with the current boot, and treat a different boot as proof that the old group is gone, persisting `group_gone` as it does today. A live process at the old number is then an unrelated process, which the code already never signals. The frozen case would need an amended expectation for the different-boot record, and the orchestrator must decide that, because the file is frozen. I did not find an item in the plan that clears such a record by hand.

### post-item-4c 3 — MAJOR — plan item 4 risky-mutation note at `plan.md:192`

Statement: The test for "the startup record precedes spawn" accepts a supervisor that opens the spawn gate while the record's directory sync is still in flight.

Evidence: In the scratch copy I replaced the guarded-record write at `src/client/internal/runner/guard.go:327-329` with an asynchronous write followed at once by `runGuardGate`. `TestSprint5GuardJournal/sync_before_spawn` passed six times in six runs. A late write (300 milliseconds after the gate) did fail the test, so the plan's literal mutation is caught, but the concurrent variant is not. The test at `guard_test.go:47-58` checks that the adapter has not entered at one instant after the held sync is first reached, and it never waits while the sync stays held.

Failure scenario: A later edit starts the sync in the background, as a speed-up. A crash after the adapter starts but before the sync completes leaves a running group with no durable record, which is the case the invariant exists to prevent.

Fix: While the sync is held, the test must wait a fixed settling time, such as 300 milliseconds, and then require that neither the client acknowledgement nor the adapter entry exists.

### post-item-4c 4 — MINOR — plan item 4 post-build checks, A9

Statement: Six safety checks can each be removed without any test failing.

Evidence: In the scratch copy, every one of these changes left the guard selector green:
- The live-member check in the final wait loop (`guard.go:633`). The earlier check at `guard.go:614` and the kill sweep make the window too short for the fixture to see.
- The boot identity comparison in `signal` (`guard.go:598`).
- The parent check in `signal` (`guard.go:594`).
- The lease re-validation before the proof is written (`guard.go:340`).
- The identity re-check just before `cmd.Start` (`guard.go:429`, `guardLaunchMembersMatch`). The "changed" native cases replace the member before launch, so none replaces it between the check and the start.
- The directory sync before recovery accepts a durable proof (`guard_journal.go:220`).

Removing the kill sweep, the unreaped-leader order, the group-wide signal, the identity-mismatch refusal and the environment filter each failed a test, as the plan wants.

Failure scenario: A later edit drops one of these checks as redundant, and no test notices that a verified group is no longer the only target, that a replaced adapter file runs, or that a proof is accepted before it is durable.

Fix: Add one case per check. What must hold: `signal` targets only the group whose leader is this supervisor's unreaped child; the proof is written only while the supervisor holds the lease; the adapter that starts is the one that was hashed; and recovery returns success only after the proof's directory entry is synced.

### post-item-4c 5 — MINOR — security hardening, plan item 4 text

Statement: Only the last component of the journal directory is checked for mode and owner.

Evidence: `src/client/internal/runner/guard_journal.go:75-91` runs `Lstat` on the journal's directory alone and does not check its parents.

Failure scenario: If a parent of `runner/` were writable by another account, that account could replace the directory between the check and the use. The service keeps its state under the owner's account, so the risk is low.

Fix: What must hold is that every parent of the journal directory up to the state root is owned by the service user and not writable by others. Either this item or the state package must enforce it, and the plan should say which.

## Design and plan comparison

Each other part of the "Done when" row matches the code.
Client death before and after the acknowledgement, guard-first exit and explicit stop all end with no member alive and a durable proof before the leader is reaped, as `TestSprint5GuardNative` shows.
The proof is written under the lease, only after the group and the leader are seen gone, and the leader is reaped only afterwards (`guard.go:339-346`); moving the reap earlier failed `guard_dies_before_client` in my mutation run.
The adapter's standard error goes to the null device, errors are fixed sentinel values, and the journal holds no environment or secret.
The environment is built from the plan's list only, and the digest check runs through `O_NOFOLLOW` handles with mode and owner checks.
The command dispatches the `agent-guard` role before the application options in `src/client/cmd/lgtm-client/main.go`.

## Grade

I give the item a grade of 6 out of 10.
The guard and the proof order are sound and well tested for the cases the plan names, but two ordinary ways of ending the client leave the runner permanently unrecoverable, and the central ordering test accepts a weaker implementation than the plan asks for.
