# Post-build review of item 1ar: the repaired private stack launcher of Sprint 5

Task identifier: postbuild-go-s5-stack-checks-item-1ar. Nonce: 0305b2. Reviewer: claude-sonnet-5-5, high effort. Branch: `sprint-0`. Reviewed commit: 6a10c0a0 (diff from 79f677c6).

## Verdict

REVISE.

## Top finding

The code of the three repairs is sound, but the tests accept a receipt validator that checks almost nothing: six of the eight validity conditions of the cutover receipt, and most of the new Git trust walker, can be removed without a single assertion failing.

## What was done

Reading covered the whole diff of `deploy/test/checks-s5.sh`, the changed launch functions of `deploy/test/checks.sh` and `deploy/test/checks-s4.sh`, the new paragraphs of `deploy/test/README-s5.md`, and the frozen test `deploy/test/checks-s5-assertions-test.sh`. I also read the fixture library `deploy/test/sprint4-fixture.sh`, the client policy in `src/client/internal/folders/checkout.go` that the shell walker mirrors, the Sprint 4 certificate collector, the plan, the earlier review `post-build-item-1a.md`, and the build and test results of this repair.

Commands run, all offline:

- `bash -n` on the four shell files passed.
- `bash deploy/test/checks-s5.sh --assertions` printed `13 passed, 0 failed`.
- The frozen test with the selectors `--repair-cleanup`, `--git-prerequisite`, `--receipts` and `--driver` printed 2, 8, 2 and 4 passes and no failure.
- The guide test, the certificate assertion and the frozen digest check passed.
- The offline run wrote no receipt into the user state directory.

The plan has no `UNREVIEWED FIX` marker for this slice, so there is no marked place to run.

## Mutations in a scratch copy

I applied each mutation to one scratch copy of the committed files, ran the named selector, and restored the file afterwards. "Caught" means at least one assertion failed.

| Mutation | Result |
| --- | --- |
| `s5_finish` also requires a clean candidate source (the original defect) | Caught by `dirty-driver`. |
| `s5_finish` drops the inventory check | Caught by `valid-owner`. |
| `s5_fixture_open` clears the allocation trap | Caught by `selection-failed`. |
| The real `s5_driver` returns at once | Caught by all four `driver-*` assertions. |
| The cutover receipt call is removed from the driver | Caught by `--receipts`, but not by `--driver`. |
| The receipt is not written (`os.replace` removed) | Caught by `receipt-retained`. |
| Receipt validation: fresh report number above the mark and the cutoff | Not caught. |
| Receipt validation: the signed refusal equals the expected record | Not caught. |
| Receipt validation: forwarded count is zero and the relay list is empty | Not caught. |
| Receipt validation: the rotated certificate is refused as `certificate_key_mismatch` | Not caught. |
| Receipt validation: the record is bound to the candidate commit | Not caught. |
| Receipt validation: the Welcome message repeats the link revision | Not caught. |
| Receipt directory created with mode 0777 instead of 0700 | Not caught. |
| `s5_finish` drops the check of the objects record file | Not caught. |
| Git walker: the final regular-file and executable check removed | Not caught. |
| Git walker: symbolic links not followed | Not caught. |
| Git walker: the 40-link limit removed | Not caught. |
| Git trust entry: the root-owned branch always refuses | Not caught. |
| Git trust entry: the root-owned branch ignores group and other write bits | Not caught. |
| Git trust entry: the refusal when the launcher runs as the superuser removed | Not caught. |
| Git walker: parent directories not checked | Caught by the four writable-path assertions. |

## Findings

### post-item-1ar 1

Severity: MAJOR. Tie: plan (Post-build checks, retain the signed refusal, Welcome, fresh held-start report and three certificate outcomes) and the decisions table row 26 of 2026-11-28.

Statement: The only negative test of the cutover receipt is a secret-bearing field, so a validator that accepts any record with the right keys passes every assertion.

Evidence: `deploy/test/checks-s5.sh` lines 128 to 148 hold the checks of the candidate commit, the revision, the signed refusal, the Welcome revision, the fresh report number, the rotated refusal and the forwarded count. I removed each of them in turn, and `--receipts` still printed `2 passed, 0 failed`. The test file has only `receipt-retained` and `receipt-secret-field` for this function.

Failure scenario: A Go emitter that reports a stale report number, a missing refusal or a forwarded relay message produces a receipt that the launcher keeps as proof of the cutover, although the very property it must prove (a fresh report above both marks, no forwarding after the rotation) did not hold.

Fix: Add one failing record per condition to the frozen test, each expecting no receipt and a failed driver, and keep the positive record as the control.

### post-item-1ar 2

Severity: MAJOR. Tie: plan (item 1, the trusted Git-only directory) and the earlier finding `post-item-1a 2`.

Statement: The assertions of the trusted Git directory exercise only the read-only mount branch, so the root-owned branch, the link walk and the superuser refusal can be wrong without a failure.

Evidence: `deploy/test/checks-s5.sh` lines 299 to 309 (`s5_trusted_git_entry`) and 311 to 340 (`s5_trusted_git_executable`). The test stubs the mount query, and in the plain variant it reports every path as read-only. Making the root-owned branch always refuse, making it ignore the group and other write bits, deleting the `EUID` (effective user identifier) refusal, not following links, removing the 40-link limit and removing the final executable check all left `--git-prerequisite` at `8 passed, 0 failed`. Only the check of parent directories is guarded.

Failure scenario: A walker that trusts a root-owned directory writable by its group, or follows a link into a writable directory, lets the launcher start the fixture and enroll a machine. The client then refuses the Git directory with its own policy, and the run fails late with a fixture alive.

Fix: Give the test a stub of the owner and mode query as well, and add one positive and one negative case for the root-owned branch, for an absolute and a relative link, for a link loop, for a path with `..`, and for the superuser case.

### post-item-1ar 3

Severity: MINOR. Tie: plan (item 1, "Reuse the existing fixture ownership record") and the earlier finding `post-item-1a 1`.

Statement: The cleanup test does not guard the objects record check that `s5_finish` performs before it removes anything.

Evidence: `deploy/test/checks-s5.sh` line 255 requires the objects record to be a regular file owned by the user and not a link. Replacing that clause with `false` left `--assertions` at `13 passed, 0 failed`.

Failure scenario: A later edit drops the clause, and cleanup then acts on a missing or substituted record without a test noticing.

Fix: Add a case with a missing or linked objects record that expects a refused cleanup and a reported failure, with the foreign resources left untouched.

### post-item-1ar 4

Severity: MINOR. Tie: plan (Post-build checks, retain the evidence of the actual run).

Statement: A receipt of an earlier passing run of the same commit stays in place when a later run fails, and nothing in the file tells the reader which run wrote it.

Evidence: `deploy/test/checks-s5.sh` lines 156 to 169 write `cutover.json` under a folder named by the commit and replace it only after success. The record has no run identifier or time, and nothing removes the old file at the start of a run.

Failure scenario: The operator reruns the cutover for the same commit after a change in the environment, the run fails, and the folder still holds a receipt that reads as a pass.

Fix: Remove the old file at the start of a cutover run, or write the run identifier and the start time into the record, and have the test show that a failed rerun leaves no receipt.

### post-item-1ar 5

Severity: MINOR. Tie: plan (item 1, private files) and owner decision on security hardening.

Statement: The receipt folder is only partly verified as private, and the file is not flushed before the rename.

Evidence: `deploy/test/checks-s5.sh` lines 159 to 169 check the owner and the group and other write bits of the commit folder only. The base folder and the folders above it are created under the umask without any check, and the folder mode is not asserted by any test (a creation mode of 0777 passed). The temporary file is renamed without a flush to disk.

What must hold: The whole receipt path below the base is owned by the user and closed to others, and the file is complete on disk when it is renamed into place.

Fix: Verify the owner and mode of the base folder as well as the commit folder, assert the modes in the test, and flush the file before the rename.

### post-item-1ar 6

Severity: MINOR. Tie: plan (item 1, a failure names its cause).

Statement: A refused receipt gives no reason, so the operator sees only that the cutover failed.

Evidence: `deploy/test/checks-s5.sh` line 77 sends the standard error of the validator to the null device, and line 244 calls `s5_cutover_receipt ... || exit 1` without a message, unlike the neighbouring `s4_fail` calls at lines 189 and 241.

Failure scenario: A mismatched record from the Go test leaves a failed run with no hint of which condition of the record failed.

Fix: Have the validator print the name of the failed condition, and report it through `s4_fail`, with no field values in the text.

### post-item-1ar 7

Severity: MINOR. Tie: seam check rulings and plan (item 2, the live certificate collector).

Statement: Both ends of the cutover contract are missing from the tree, so the record shape that the launcher validates cannot yet be checked against its producer.

Evidence: A search of `src` and `deploy` finds `S5_CUTOVER_RECEIPT` and `certificate_live_on_fixture` only in the launcher and in its frozen test. The Go emitter does not exist, and `deploy/test/sprint4-certificate.sh` has no live collector yet.

Failure scenario: The emitter and the validator are written by different teams, and a difference of one key or type makes the first live cutover fail after the fixture is built.

Fix: Keep the record shape in one shared file that the Go test and the launcher assertions both read, and run the host command listed below when the emitter lands.

## Points checked and found sound

- Cleanup after a refused driver: the allocation trap stays armed through selection, and `s5_finish` checks only the objects record and the owned inventory, so a dirty source no longer blocks cleanup. The `dirty-driver` and `selection-failed` assertions catch the old behaviour.
- Git trust: the shell walker matches the essentials of `installedFolderGit`, `trustedGitEntry` and `gitPathReadOnly` in the client, including the component-by-component walk and the 40-link limit.
- Order of calls: `s5_client_environment` runs before the join token is created in `deploy/test/checks-s4.sh`, and `s5_smoke_git_dir` runs before `new_token` in `watch_join`, so a Git failure costs no token.
- A Git failure inside `refused_join` exits the check instead of counting as a refusal, so it cannot produce a false pass.

## Not run, for the orchestrator on the host

- `bash deploy/test/checks-s5.sh --cutover <commit>` once the Go emitter and the live collector exist.
- The whole-tree gate with the landed `LGTM_LINK_BASE`.
- The paired PostgreSQL run.
- The private smoke with an injected failure after the client launch, then a retry beside a second owned fixture, as the plan's post-build checks require.
- The retained Foundation and Sprint 4 checks.

## Grade

7 of 10. The repair does what the review `post-item-1a.md` asked for, and the mutation that matters most for cleanup is caught. The grade is held down by the tests, which leave the receipt validation and most of the Git trust policy unguarded.
