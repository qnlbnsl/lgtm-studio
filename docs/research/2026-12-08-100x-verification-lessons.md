# What LGTM Studio can take from the 100x engineer skill

This note was written on 2026-12-08.
It reviews the open-source 100x engineer skill at commit `db57003` (version 0.1.7, MIT licence).
It also maps the verification checks of LGTM Studio's Go server as they stood that day.
It proposes what the server should take from 100x, and it lists holes found in the server's own gates.

The work this note asks for is recorded in two places.
The holes in today's gates are issues 2126, 2127 and 2128 in [docs/issues.md](../issues.md).
The proposals are the section "Verification that the server holds, learned from the 100x engineer skill" in [docs/features.md](../features.md).
The repository is at `github.com/DeadInternetStudios/100x-engineer-skill`.

## What changed after the research

This note preserves the findings of 2026-12-08.
The [scoped testing design](../specs/2026-12-11-scoped-tests-and-held-gates-design.md) records the subsequent decisions about server evidence, Actions approval and full runs.
Its update of 2026-12-12 identifies the first three repairs in `5a2ec884`.
The [planning and review note](../specs/2026-12-12-planning-and-review.md) separates current rules from proposed additions.

## What 100x is

100x is a set of agent skills with a Node.js command-line tool named `100x`.
It runs one agent through a fixed pipeline: a written prompt, the riskiest part first, a build, three polish passes, one test of the thing that must not break, rounds of review by a second model, and a finish step.
The finish step refuses to write the final report while a check is missing.
Its verification half keeps a ledger of properties in the repository.
Each row of the ledger holds a sentence that can be false, the files it covers, a hash of those files, the command that checks it, and a file that shows the check failing once.

## The main lesson: 100x describes the gates, and only a server can hold them

Every 100x gate is a check that the command-line tool makes over files the agent can write.
The ledger, the review findings, the round records, the run facts and the clock are plain files.
The only signing key is stored in the agent's own home folder, so the agent can sign anything.
The 100x code says this about itself in its signing module.

Three reviews confirmed the gap by running the tool:

- A false but plausible sync note turned a stale property back to "holds" while a planted bug was still in the code.
- A check command that tests nothing, plus a failure file typed by hand, showed "holds".
- Editing the ledger file directly turned a stale row into "holds", and the history file kept no trace of it.
- An agent-written list of mutation edits scored 100 percent while a real overpayment bug was in the code.
- A review finding was rejected with the reason "not a real issue for this user, see 1". The rule for checkable evidence accepts any digit.
- Removing one marker file turned the prompt check off.
- 71 of the 108 failure files in 100x's own ledger were not made by the tool.

So 100x is a good catalogue of what to check.
LGTM Studio's server is the piece that makes the checks real, because the agent cannot write to the server's state.

## What the 100x checks did when they were run

These results come from running the tool on small sample projects.

- The property checker visits every reachable state of a small model and runs the project's real functions as its steps.
  It caught five of five planted bugs: a deleted guard, a wrong status after a step, an error that became a silent no-op, an off-by-one limit, and shipping an unpaid order.
  Each failure came with the shortest list of steps that reaches it.
- The mutation command plants one small edit at a time and reruns the check.
  On a bill-splitting check that only tried valid inputs, it caught 12 of 25 edits.
  All 13 edits that went unnoticed removed input guards, which is the exact blind spot of that check.
- Changing covered code turned the property "stale" at once.
- Asking which rule covers a new file answered "NO RULE".
- The 100x repository's own test suite passed 1095 tests, with 46 skipped and none failing.

An independent test by a third party planted 92 bugs in the checker's example.
The example caught 85 at first and all 92 after version 0.1.5.
That test covered only the checker, not the agent pipeline.
No one has published a measurement of the agent pipeline, and the README's benchmark slot is empty.

## Holes in LGTM Studio's gates that this review found

These three were read in the Go code on 2026-12-08.
They are issues 2126, 2127 and 2128, in the same order.

1. **The review gate passes a sprint that never had a product review.**
   `review_closed` treats a sprint without a product review as having none open.
   Where: `src/server/internal/workflow/gates.go`, the `ProductReviewOpen` fact and the `GateReviewClosed` case.
   What must hold: a sprint that delivers user-visible statements has a product review that is clean or accepted.
2. **Some finished tasks skip the server's checks.**
   A task of kind "other" never goes to review, and builders, test writers and reviewers may all take it.
   A tests task goes to review but needs no test run, so nothing shows that its tests fail on their assertion.
   Where: `goesToReview` in `src/server/internal/board/reviews.go`, `kindsOf` and the run check in `src/server/internal/board/tasks.go`.
3. **The build task's test gate accepts any passing run of the same tree.**
   The query matches the tree only, not the scope or the suites.
   A run of one chosen suite therefore satisfies the gate.
   Where: `passingTaskRun` in `src/server/internal/board/tasks.go`.
   What must hold: the run covers the suites that the approved test definition marks as required.

The map of the server also reported these, which were not re-read for this note:

- The frozen-test rule exists only in role text, and no server check compares a builder's diff against the linked tests task.
- The move from Plan to Build has no gate, so plan review can be skipped.
- The move from Verify to Review has no gate, so the full suite of 5 Verify is the lead's word.
- Team integration merges a team branch without a test run.
- Action files are read from the commit that agents write, and their content is not approved the way `tests.json` is.
- A review's grade is optional, and its flags are not checked against its findings.

## Proposals, in order of value

### 1. Run mutation testing on the server, in place of the lead's "break it on a temporary branch" step

The build loop already asks for risky tests to be broken on a temporary branch, but only the lead's instructions carry it.
100x's mutation command is a tested design for doing it by machine:

- The server copies the tracked files of the commit into a scratch folder.
- The server plants one edit at a time from a fixed list: comparison flips, logic flips, arithmetic swaps, numbers moved by one, a condition forced true or false, a dropped term of a chain, and a deleted or replaced `throw`.
- The edits come from a fixed seed with a cap, so the same commit always gets the same edits.
- An edit that only runs past the time limit counts as caught, but it is left out of the score that the floor uses.
- The result lists every edit the tests did not notice.

What the server must not copy: 100x lets the agent supply its own list of edits, and one trivial edit scored 100 percent.
The server picks the edits, holds the floor, and sends the surviving edits to the reviewer as findings.
The Go server will need an edit list for Go in the same style, and the same for the website's TypeScript.
It belongs in the Actions of part 9, as a check that a gate can read.

### 2. Close the three gate holes above

These are small changes in code that already exists, and each removes a path around review or tests.

### 3. A ledger of properties that the server holds, tied to end-result statements

Each end-result statement that carries logic gets one or more properties.
Each property records the files it covers.
The server computes the hash of those files at each checked commit.
A change to a covered file makes the property stale, and a stale property blocks `review_closed`.
The failure run that proves a property can fail is produced by the server's own mutation run and stored by the server, not by a file in the repository.
Sync, amend, retire and waive become events in the server's log, and each one needs a reviewer of another vendor to approve the note against the diff.
This closes every 100x loophole listed above, because none of them works without writing to state the agent owns.

### 4. A gate for changed code that no rule covers

100x answers "NO RULE" when changed code has no property and no waiver.
On the server this becomes a check on the move from Build to Verify.
Changed files with branches or comparisons need a property or an approved waiver.
A waiver over a whole folder should be refused, because in 100x one waiver over `src` hid every later file.

### 5. A stricter rule for answering review findings

The following 100x rules are cheap to copy:

- Every finding gets a decision.
- A finding with no severity counts as a blocker.
- A blocker cannot be deferred.
- A rejection needs a longer reason than an acceptance.

The server can go further than 100x: it checks that a cited commit exists and touches the finding's file, that a cited path exists, and it reruns a cited command.
A builder's rejections go to a second agent when more than half of a round's findings are rejected.

### 6. Smaller review-loop rules worth copying

- A series stops as stalled after three ship tests in a row that are no better than the best one so far.
- Only the line in the verdict section counts as the reviewer's answer, so quoted product text cannot pass for a verdict.
- The reviewer writes its first findings within a third of its time and keeps the file current, so a timeout loses nothing.
- The reviewer's brief carries the builder's earlier answers with the instruction to check them, not trust them.
- A round with no findings needs a short recheck under a different lens before it counts as clean.

### 7. Record the model that ran, not the model that was asked for

100x compares the model a harness reports against the one it asked for, and a mismatch voids the review round.
LGTM Studio launches every agent, so it can record the reported model directly.
A pitfall from 100x: it treats two names that differ only in an effort word as the same model, so a high-effort and a low-effort reviewer look alike.

### 8. Use the bake-off method for the evaluation rounds that are not built yet

100x tests itself with a blind comparison.
These rules are worth keeping:

- The same model and time limit apply to both arms.
- Each pair is judged twice, with the sides swapped.
- A pick that follows the position counts as a tie.
- Each judge faces a planted control pair and an identical pair.
- No verdict is given below six decisive pairs and a two-sided sign test under 0.05.
- A second look at the held-out briefs is reported as a tuned number.

## What not to copy

- The "impressive first, bugs later" order, and building several options at every taste choice.
- Deciding alone while the owner is away, outside the owner's settings.
- The single-chat workarounds: a scheduled nudge into the chat, waiting by repeated sleeps, and a hand-written state file as the source of truth.
- The checks that test only the shape of text: minimum lengths, "contains a digit", and marker lines in files the builder writes.

## Open questions for the owner

1. Is the additions and review-brakes design of 2026-12-02 still planned? On 2026-12-08 its file was not committed, and the Go code had none of it.
2. Is it intended that the build task's test gate ignores scope and suites?
3. Is it intended that a task of kind "other" skips review and tests?
4. Should `review_closed` require that a product review exists?
5. Should Action files be approved by the owner, like `tests.json`?
6. Is the role text sent again after a harness summarises a long conversation? Every check that rests on the lead's instructions depends on it.
