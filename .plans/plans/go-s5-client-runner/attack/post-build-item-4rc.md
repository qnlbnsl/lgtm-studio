# Post-build review of the repair of item 4: the guard after the review `post-build-item-4c.md`

Task identifier: postbuild-go-s5-client-runner-item-4rc. Nonce: 03cba3. Reviewer: claude-sonnet-5-5 at high effort, who did not build the code or write its tests.
Reviewed range: `2722b19b2d286e8df38ad177922f78b6a58bf49b..e3349deceb398ec1575d142ae30e8051f6265572` on branch `sprint-0`, limited to `guard.go`, `guard_journal.go` and `guard_test.go` of `src/client/internal/runner/`.

## Verdict

SHIP.

## Top finding

Findings 1 to 4 of the earlier review are closed and the repair opened no major defect, but the supervisor still dies on a quit signal (Control-backslash), which leaves the same permanent unrecoverable state that finding 1 described for the three signals it handled (post-item-4rc 1).

## What I ran and what I could not run

I ran everything in a scratch export of commit `e3349dec`, so the shared checkout was untouched.
`go test -race -count=1 ./src/client/internal/runner/ -run TestSprint5Guard -v` passed in 24.7 seconds: nine journal cases and every native case, including the three signal cases, the different-boot case and the six new controls.
The `sha256sum -c .foundry/go-rewrite/frozen-s5-runner-4.sha256` check passed against the scratch copy, so the frozen test file is the one that was reviewed.
`go build ./...`, `go vet ./src/client/internal/runner/`, `GOOS=darwin GOARCH=arm64 go vet ./src/client/internal/runner/`, `GOOS=darwin GOARCH=arm64 go build ./src/client/...` and `gofmt -l` on the three files printed nothing.
I could not run `guard_darwin.go` on macOS, so the orchestrator must run `go test -race ./src/client/internal/runner -run '^TestSprint5Guard(Journal|Native)$' -count=1 -v` on the macOS host.
I could not run the unit under a real service manager, the paired replacement Hello and applied release observations, or `TestSprint5NativeRecoveryBeforeDial`, which belongs to item 9. The functions `recoverGuard` and `startGuard` have no production caller yet, so the previous-boot branch is exercised only by the frozen test.
The plan and the registers have no `UNREVIEWED FIX` marker and no "Not reviewed before the build" entry for item 4, so check 1 had nothing beyond the plan's first post-build scenario, which the frozen native cases cover on Linux for client death before and after acknowledgement and for guard-first death.
I did not repeat finding 5 of the earlier review, which is issue 1734.
I left no process behind, and I removed my scratch folder by its exact path.

## The four earlier findings

| Earlier finding | State | Evidence |
|---|---|---|
| 1. The supervisor dies on the shutdown signals. | Closed for the interrupt, hangup and termination signals. | `guard.go:291-296` calls `signal.Notify` before the leader starts. Removing those two lines made all three cases fail at `guard_test.go:358`. The use of `Notify` rather than `Ignore` is correct, because a caught signal returns to its default disposition at the leader's exec. The quit signal is not covered (post-item-4rc 1). |
| 2. A record of an earlier boot can never be recovered. | Closed. | `guard_journal.go:228-240` compares the recorded boot with `nativeGuardBoot()`, checks the lease, saves `group_gone` through the atomic writer and signals nothing. Removing the comparison made `different_boot_persists_proof` fail at lines 297 and 302. The same-boot control still fails closed with the record unchanged. The branch runs only when `probe == nil`, so the injected synthetic boot of the journal table is not reinterpreted. Linux uses the boot identifier and macOS uses `kern.bootsessionuuid`, which does not move when the clock is adjusted. |
| 3. The startup record can be written concurrently with the spawn. | Closed. | My scratch mutation wrote the guarded record in a goroutine and opened the gate at once. `sync_stays_ahead_of_acknowledgement_and_adapter_entry` failed at lines 80 and 83. |
| 4. Six safety checks could be removed unseen. | Closed. | Each removal now fails its own case: the live-member check of the final wait at line 380, the boot comparison in `signal` at 395, the parent check at 410, the lease check before the proof at 444, the identity check before `cmd.Start` at 467 and the directory sync before recovery accepts proof at 181. |

## Findings

### post-item-4rc 1 — MINOR — A9, plan item 4 text, issue 1671

Statement: The supervisor catches the interrupt, hangup and termination signals only, so a quit signal still kills it before it writes the exit proof.

Evidence: `src/client/internal/runner/guard.go:295` lists three signals. In the scratch copy I added a quit case and a user-defined-signal case to the frozen shutdown-signal test. The interrupt, hangup, termination and user-defined cases passed, and the quit case failed at `guard_test.go:360` with the supervisor dead and the group still guarded. The Go runtime's documented default for the quit signal is a stack dump and exit.

Failure scenario: The owner presses Control-backslash in a foreground run of the client while an agent works. The client and the supervisor, which share a process group, both exit, the adapter group stays alive with no proof, and every later recovery on the same boot fails closed. This is the situation finding 1 described, reached by a rarer key.

Fix: Add the quit signal to the `Notify` list at `guard.go:295`, and add it to the frozen case list when the orchestrator next amends the test file. What must hold is that no signal that a terminal or a service manager sends on an ordinary stop can end the supervisor before the proof.

### post-item-4rc 2 — MINOR — plan item 4 risky-mutation note, A9

Statement: No test distinguishes a caught signal from an ignored signal, although the repair depends on the difference.

Evidence: In the scratch copy I replaced `signal.Notify(shutdownSignals, ...)` at `guard.go:295` with `signal.Ignore(unix.SIGINT, unix.SIGHUP, unix.SIGTERM)`, and the whole guard selector passed in 24.6 seconds. The builder's own comment at `guard.go:292` says the repair relies on the caught disposition resetting at exec, so that the adapter stays eligible for the termination signal.

Failure scenario: A later edit swaps `Notify` for `Ignore` as a simplification. An ignored disposition is inherited through exec, so the guard and the adapter would then ignore the termination signal that the supervisor and the service manager send, and the adapter would never get its graceful stop. I did not inspect the adapter's signal state in the mutant, so this scenario rests on the comment and on POSIX behaviour, not on an observation.

Fix: Add one assertion to the shutdown-signal case, or a separate case, that the fixture adapter's termination signal is not ignored: the adapter reports its own disposition for the interrupt, hangup and termination signals, and the test requires the default.

### post-item-4rc 3 — MINOR — A9, plan item 4 text

Statement: The lease check before the previous-boot proof is written has no test.

Evidence: In the scratch copy I removed the `validGuardLease` call at `guard_journal.go:232-234`, and the whole guard selector passed in 24.3 seconds. The matching check in the supervisor, `guard.go:347`, has its own case, `proof_requires_the_current_lease`.

Failure scenario: A later edit drops the check as redundant, because the recoverer has just taken the lock itself. A recoverer whose lease file was replaced between the open and the write then saves proof under a lease that is no longer the named one, and a second recoverer or supervisor could hold the named lease at the same time.

Fix: Add a case that replaces the named lease file while recovery holds the old one and requires that a previous-boot record is left without proof. What must hold is that proof is written only while the caller holds the currently named lease.

## Design and plan comparison

The code matches the "Done when" row and the text of item 4 for these repairs.
The proof is still written under the lease and before the leader is reaped, so the identifier cannot be reused earlier (`guard.go:343-351`).
The ruling of 2026-11-28 that a record of another boot proves the group gone is implemented as the ruling words it: proof is saved as for a confirmed exit and nothing is signalled, and the only group signal site is still `ownedGuardGroup.signal`, which checks the parent, the group, the start time and the boot before `kill`.
The error values stay fixed sentinels, the journal holds no environment or secret, and the repair adds no log call, descriptor or file. The two test hooks in `guard.go:657-660` are nil by default, are read only in the supervisor's and the leader's code, and carry no secret.
Nothing in the repair asks for an upgrade path. The plan's residual note at `plan.md:185` still holds: a supervisor killed by a signal that cannot be caught, such as the service manager's final kill after its timeout, leaves the same-boot group unconfirmed, and that is the accepted residual beside issue 1671.

## Grade

I give the repair a grade of 8 out of 10.
The three major points of the earlier review are fixed and each is pinned by a failing test under the mutation I tried, and the six removable checks are now all covered.
The remaining three points are small: one signal that is still uncaught, one inherited-disposition difference that no test sees, and one lease check on the recovery side that no test sees. The native macOS run is still outstanding.
