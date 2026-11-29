# Post-build review of item 1b: the launcher half of the second half of item 1

Task identifier: postbuild-go-s5-stack-checks-item-1b. Nonce: 514d4d. Reviewer: claude-sonnet-5-5, high effort. Branch: `sprint-0`. Reviewed commit: 709c8a9d (diff from ee59fed9, 218 lines added and 109 removed in `deploy/test/checks-s5.sh` and `deploy/test/sprint4-certificate.sh`). The issues in scope are 1759, 1760 and 1761.

## Verdict

REVISE.

## Top finding

The code removes the receipt on every exit path that I could drive, including a signal, a failed teardown and a missing completion result, but the frozen assertions accept a launcher that keeps the receipt on a failed teardown, on a missing completion result and on a signal, and none of them tests that the certificate collector removes only what it started.

## What was done

I read the whole diff of the two scripts, the shared shape file `src/linktest/testdata/s5-cutover-receipt.json`, the frozen test `deploy/test/checks-s5-assertions-test.sh`, the builder and test-writer results, issues 1759 to 1761 and the plan. The plan has no `UNREVIEWED FIX` marker for this slice, and its post-build checks for these items are the two host runs listed at the end of this report.

I did not start the stack, a container or a service. Every experiment ran in one scratch copy of the two scripts and was restored after each trial.

Commands run, all offline:

| Command | Result |
| --- | --- |
| `bash -n` on both scripts | Exit 0. |
| `bash deploy/test/checks-s5.sh --assertions` | `84 passed, 0 failed`, as the orchestrator reported. |
| The frozen test with `--receipt-runs`, `--receipt-privacy`, `--receipt-shape` and `--certificate-revision` | `14 passed`, `4 passed`, `13 passed` and `7 passed`, each with `0 failed`. |
| `bash deploy/test/sprint4-certificate.sh --assertions` | `1..1` and `ok 1 - off_loopback_certificate_pin`. |
| `bash deploy/test/checks-s5-guide-test.sh` | Every case printed `ok`. |

Exit paths driven through the real `s5_launch` in cutover mode, with stand-ins only for the fixture and the driver (the real receipt validator, writer and clearer ran):

| Exit path | Result |
| --- | --- |
| Clean run | Receipt kept, exit 0. |
| Teardown fails after the receipt was written | Receipt removed, exit 1. |
| Completion result missing after the receipt was written | Receipt removed, exit 1. |
| `TERM`, `INT` and `HUP` to the process group during the run | Exit 143, 130 and 129 as coded, receipt removed. |
| `SIGKILL` of the launcher | Receipt stays (finding 4). |

The signal paths removed the receipt only when the signal reached the launcher's own process group. That is the case the traps cover.

I suspected earlier that `$mode` was unbound inside the `s5_finish` exit trap. That was a gap in my first stand-in and not a defect: `mode` is a local of `s5_launch` and the trap sees it.

## Mutations in a scratch copy

"Caught" means at least one assertion failed. All runs used the committed frozen test.

| Mutation | Result |
| --- | --- |
| The revoke at the end of the run is removed (`s5_finish`) | Not caught by `--receipt-runs` or the full 84. |
| The clear at the start of a cutover is removed | Not caught by `--receipt-runs` or the full 84. |
| Both are removed | Caught by the two `receipt-rerun` assertions. |
| The three signal traps of `s5_launch` are removed | Not caught by `--receipt-runs` or the full 84. |
| The writer's flush and `fsync` are removed | Caught by `receipt-durable`. |
| Folders that a group can read are accepted for creation | Caught by two `receipt-modes` assertions. |
| The receipt is truncated after the rename | Caught by `receipt-modes` and `receipt-durable`. |
| The temporary receipt file is created with mode 0644 | Not caught. |
| `certificate_close` also closes the borrowed fixture | Not caught by `--certificate-revision` or the certificate assertions. |
| `certificate_close` filters by the label name without the run identifier | Not caught. |
| `certificate_close` also removes every container of the fixture's Compose project | Not caught. |
| The `TERM` trap of `certificate_live_on_fixture` is removed | Not caught. |
| Cleanup failure does not change the exit status of the launcher | Caught by `valid-owner` and `cleanup-record`. |

With the end-of-run revoke removed, my exit-path run left the receipt in place after a failed teardown and after a missing completion result, and the launcher still exited 1. Every one of the 84 assertions passes on that launcher.

## Findings

### post-item-1b 1. MAJOR: no assertion requires the receipt to be removed after a failed teardown or a missing completion result

Statement: issue 1759 requires that a failed rerun leaves no receipt that reads as a pass "on every exit path, also a failed teardown". The code does this, but only because of the revoke in `s5_finish`, and the frozen test would accept a launcher without it.

Evidence: `deploy/test/checks-s5.sh:346` to `348` hold the revoke. `deploy/test/checks-s5-assertions-test.sh:1045` and `1047` hold the only two `receipt-rerun` cases, a refused rerun and a rerun whose cutover test fails. Both fail before any receipt is written, so the clear at line 356 alone satisfies them. Removing line 347 passes all 84 assertions, and removing line 356 alone passes them as well. Only removing both is caught.

Failure scenario: a later edit drops the revoke. A cutover then passes its driver, writes the receipt, fails its teardown and exits 1, and the receipt of that run stays on disk. A reader that looks only for the file sees a pass for a run whose stack was not cleaned up. This is the exact state that issue 1759 names. Seam: `plan` (item 1 verify) and issue 1759.

Fix: add two frozen cases that let the driver write a valid receipt and then fail in the teardown and in the completion check, and require that no receipt remains. Keep the start-clear case separate by making its failure happen before the driver.

### post-item-1b 2. MAJOR: no assertion requires the signal traps of the launcher

Statement: the task and issue 1759 name a signal as an exit path. The three traps at `deploy/test/checks-s5.sh:362` to `364` make a signal run `s5_finish`, and no assertion exercises them.

Evidence: removing lines 362 to 364 passes `--receipt-runs` and all 84 assertions. The assertions have no case that sends a signal.

Failure scenario: without the traps, bash ends the launcher on `TERM` or `HUP` without running the exit trap. The receipt written by the driver stays, and so does the fixture, because the fixture's own cleanup is also an exit trap. The orchestrator's interrupted run then leaves a pass-looking receipt. Seam: `plan` and issue 1759.

Fix: add a case that signals the launcher after the driver stand-in has written the receipt, and require the receipt to be absent and the cleanup to have run. Use `TERM` and `INT` at least.

### post-item-1b 3. MINOR: no assertion tests what the certificate collector removes

Statement: the collector extracted for the caller's fixture is correct in the code I read, but nothing tests the property that the task asks about.

Evidence: `certificate_close` at `deploy/test/sprint4-certificate.sh:497` to `516` removes containers by the label `lgtm.sprint4.certificate=$s4_run`, disconnects the Caddy container only if the network carries that run identifier as its label, and removes the network by identifier. The daemon identity is checked at line 500. The assertion at `deploy/test/checks-s5-assertions-test.sh:1147` only checks that `certificate_live_on_fixture` is declared and that `certificate_live` mentions it. Mutations that remove the run identifier from the filter, remove all Compose containers, close the borrowed fixture or drop the `TERM` trap all pass.

Failure scenario: a later change widens the filter. The collector then removes the caller's server or database containers in the middle of the cutover run, and the first sign is a live failure on the private host. Seam: `plan` (item 1 "removes only what it started") and issue 1761 (the collector is named there).

Fix: add an offline case with a stand-in Docker command that records its calls, with a caller container that carries only the Compose project label, and require the calls to name the run label and the network identifier only.

### post-item-1b 4. MINOR: the receipt is written before the run is finished and carries no run identifier or time

Statement: the receipt becomes visible as soon as the Go test has passed, before the completion file and before the teardown, and it has no run identifier and no time.

Evidence: `deploy/test/checks-s5.sh:330` writes the receipt inside the driver, and the teardown and the completion check come after it. `deploy/test/README-s5.md` says a successful cutover writes the receipt "before teardown". Issue 1759 itself says that the record has no run identifier and no time. A `SIGKILL` of the launcher during the run left the receipt in place in my exit-path run.

Failure scenario: the host loses power or the launcher is killed with `SIGKILL` after the receipt is written. The receipt reads as a pass for a stack that was never torn down, and a reader cannot tell it from the receipt of a finished run. A reader that polls while the run is going sees a pass before the teardown verdict. Seam: `plan` and issue 1759.

Fix: keep the receipt next to a staging name until the teardown has passed, then rename it in `s5_finish` on status 0. Alternatively add a run identifier and an end time to the record and have the reader require them. The first is smaller.

### post-item-1b 5. MINOR: a refused clear is silent and can leave the stale receipt

Statement: when the clear cannot open the receipt folders, it leaves the file and says nothing at the end of a run.

Evidence: `deploy/test/checks-s5.sh:347` runs `s5_cutover_receipt clear || :`. The clear uses a mode check of `0o022` (line 184). In my trial a commit folder of mode 0770 made the clear exit 1 and left the file in place, and a base folder that is a symbolic link did the same. The reason is only printed for the fixed condition names of the shape, so a refused folder gives no sentence, and the validator's own error output is discarded (`2>/dev/null` at line 78). At the start of a run this still fails the launch ("could not be verified"), so the start is fail-closed. At the end of a run the failure is swallowed.

Failure scenario: the folder of the commit becomes group writable between the write and the end of the run. A failing run exits 1, its revoke is refused without a message, and the receipt that this run wrote stays. Seam: issue 1759 and issue 1760.

Fix: do not swallow the result of the revoke. Print a fixed sentence such as `The receipt of the cutover could not be removed.` and keep the exit status at 1. What must hold: a refusal of the receipt path is named by a fixed sentence and never leaves a receipt that reads as a pass.

### post-item-1b 6. MINOR: the shared shape is read only in part, and the host check of issue 1761 is still open

Statement: issue 1761 asks for one shared file that both the launcher and the paired emitter read. The launcher reads `test`, `output_prefix`, `fields`, `fixed` and `refusals`, but it does not read `above`, and the ordering rule is written again in Python.

Evidence: `above` in the shape file names `fresh_report_number` above `welcome.last_event_number` and `retained_cutoff`. `deploy/test/checks-s5.sh:153` and `154` hard-code the same two comparisons, and `grep above deploy/test/checks-s5.sh` finds nothing. The Go emitter, `src/linktest/sprint_five_cutover_test.go`, is untracked and not under review, so no real record has met the validator yet.

Failure scenario: a change to `above` in the shared file does not change the launcher, so the two writers of the rule drift apart and the first live cutover refuses a valid record. Seam: issue 1761.

Fix: read the ordering pairs from `above` and drop the hard-coded comparisons, or state in the shape file that `above` is documentation only. The orchestrator runs the host command when the emitter lands.

### post-item-1b 7. MINOR: three leftovers of the receipt path hardening

Statement: issue 1760 is met for the folders and the flush, but three points of the receipt path are untested or unchecked.

Evidence:

- The temporary file is created with mode 0600 at `deploy/test/checks-s5.sh:194`. A mutation to 0644 passes every assertion, because no case asserts the file mode.
- After `os.replace` at line 201 the folder is not flushed, so the rename itself can be lost in a crash. The file's content is flushed before the rename, which is what issue 1760 asks.
- `base.parent.mkdir(parents=True, exist_ok=True)` at line 214 creates the folders above the base under the caller's mask. In my trial with a mask of 022 they were mode 0755 and unchecked. They are above the base, which issue 1760 excludes, so this is a hardening point and not a defect.

Failure scenario: none that I can show today, because the folders around the file are closed to others. What must hold: the receipt file is closed to others whatever the folder mode, and a lost rename leaves no receipt rather than a stale one. Seam: issue 1760.

Fix: assert the file mode in `receipt-modes`. Open the commit folder after the rename and `fsync` it. Check or create the parents of the base with mode 0700 only if the owner wants them covered.

## Design check

- The path of the receipt is anchored by directory descriptors with `O_NOFOLLOW`, and a receipt that is a symbolic link is replaced and not followed. A symbolic link at `cutover.json` removed only the link and left the target file untouched in my trial. This matches the plan's rule for folders.
- The fixture folder cannot be the receipt folder or sit above it. A receipt folder inside the fixture was refused.
- The record refuses unknown, duplicate and missing keys with fixed sentences and no field value, as issue 1759 requires.
- Nothing in the diff asks for an upgrade path or an earlier revision.

## Commands I could not run

The orchestrator must run these on the host:

- `bash deploy/test/checks-s5.sh --cutover <candidate-commit>` on the exact candidate. It needs the private stack, Docker and a real client, and it is the only run that proves the collector and the receipt against a real emitter.
- `bash deploy/test/checks-s5.sh <candidate-commit>` (candidate mode).
- `deploy/test/with-postgres.sh -- go test -v -race -count=2 -timeout 40m ./src/linktest/...` and the whole-tree gate, which are the other writer's and need PostgreSQL.
- The live standalone certificate run, `certificate_live` in `deploy/test/sprint4-certificate.sh`, which needs Docker.

## Grade

6 out of 10. The code is careful and, on every exit path that I could drive offline, it removed the receipt of a failed run, kept the receipt of a clean run and restricted the receipt path as issue 1760 asks. The certificate collector is scoped by run identifier and network identifier. The grade is held down because the frozen assertions leave the end-of-run revoke, the signal traps and the collector's scoping unprotected, so three of the properties that this item exists to guarantee can be removed without a failing test.
