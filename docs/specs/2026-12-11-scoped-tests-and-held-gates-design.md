# Scoped tests and gates that the server holds

This document designs how tests are chosen, who may produce the evidence for a gate, and when a full run happens.
It is a draft from a discussion with the owner on 2026-12-10 and 2026-12-11.
It builds on the research note [What LGTM Studio can take from the 100x engineer skill](../research/2026-12-08-100x-verification-lessons.md).
The owner decided the open choices on 2026-12-11.

## The rules the owner set

The owner set these rules on 2026-12-11.

1. **An agent cannot produce the evidence for its own work.** The server produces it or holds it.
2. **Three separate hands.** The agent that writes the work is not the agent that verifies the test, and the server runs the test.
3. **A stage moves only when its gate passes.** The gate reads a test run that the server holds.
4. **Tests are chosen on purpose.** A change to one file runs the tests of that file, not the whole suite.
5. **Scoped runs are the normal run, and full runs are rare.** The scoped runs catch most problems, and the rarer full runs catch the rest. The user chooses when a full run happens.
6. **Languages and frameworks are plugins.** A framework can test differently from its language, so a plugin belongs to a way of testing, not only to a language.

The reason for rules 4 and 5 is cost.
A full run on every change needs machines that stand ready, and a user cannot be expected to pay for them.

## What the server checks as of 2026-12-12

Commit `5a2ec884` implements the first repairs for issues 2126, 2127 and 2128.
This update comes from reading the code and regression cases.
The [issue tracker](../issues-closed.md#2126-a-sprint-could-skip-a-required-product-review) lists checks to run before closing them.

- The [sprint review gate](../../src/server/internal/workflow/gates.go#L98) checks for a missing required product review.
- The [task review rule](../../src/server/internal/board/reviews.go#L63) covers every completed task except reviews when agent review is enabled.
- The [test evidence check](../../src/server/internal/board/task_runs.go#L29) applies when testing is enabled. A task of kind other without a reported commit or changed files is exempt. In tests-first mode, a tests task needs a failed test item in a relevant suite.
- The [run matcher](../../src/server/internal/board/task_runs.go#L73) uses the repository, tree, approved definition when present, and required suite and operating system pairs. A missing client diff requires all suites. A task cannot substitute an unrelated passing suite.
- The [coverage check](../../src/server/internal/board/task_runs.go#L129) rejects an uncovered path reported at completion. It does not independently classify all logic changes or identify individual tests.

The repository still proposes changes to `.lgtm/tests.json` for [approval](../../src/server/internal/testruns/approved.go#L48).
Approval of Actions workflow contents is a separate requirement.

## When existing failures count toward completion

On 2026-12-29, the owner allowed a task and the final project review to finish with verified existing failures.
The rule is the same in every deployment mode.
Studio supplies the delivery branch for a task or project.
The runner computes the merge base of the tested commit and that branch.
It checks the merge base again when the task finishes with a commit.
When a worker reports neither a commit nor changed files, the runner checks for edits since the assigned worktree start point.
A resumed worker keeps that start point.
The runner uses the delivery branch when Studio assigned no start point.
A reviewer can therefore pass the submitted work without claiming the builder’s edits.
Studio shares an open base run of the same suite and test definition across tasks.
A completed base run must still have all its results on every required operating system.
The next request after an unusable run starts another attempt.
Studio allows three attempts per hour for that base commit, suite and definition.
The builder and lead hear why Studio stopped retrying.
The builder hears which tests failed as soon as the run ends.
The message says when a comparison is pending.
A failure that no base can excuse ends the wait immediately.
The builder receives one final result when the comparison ends.
A base run never rings the owner's bell.
Studio clears the bell for a run whose failures it accepts.
Every remaining failure must also have failed by name on the same operating system on the base.
A test skipped now must also have been skipped on the base.
The result cannot establish whether a new test skipped itself from the start.
Studio explains why such a skip blocks acceptance.
A new failure, a vanished test or an incomplete run blocks completion.
A command that reports only a suite exit status must pass.
The task records the accepted names, the suite, the operating system, the base commit and both run identifiers.
The original runs retain their failed state.
The import baseline records existing failures without requiring repairs.
Required GitHub checks still apply.

## The test index

The index answers one question in two directions: which tests belong to which files.

| Direction | Today | With the index |
| --- | --- | --- |
| Which tests run for a change | A run requests changed or all suites, and the gate checks coverage | The server picks every entry of the index that a changed file matches |
| Which runs satisfy a gate | The matching run must cover the required suites and operating systems | One run of exactly the required entries with no unverified failures |
| A changed file that no entry covers | An uncovered reported path fails the task check | The gate stops and names the file |

### What an entry holds

An entry of the index names a set of source files and the tests that cover them.
The suite's path patterns of today are the first form of it.
Two things are added.

- **Tests inside a suite.** An entry can name single tests or test files of a suite, so that a change runs a part of a suite. The plugin of the suite says how a part is run.
- **Files that depend on the changed file.** A change to a file also requires the tests of the files that import it. A plugin can compute this from the language's import graph. Without a plugin, the patterns must say it by hand.

### Who owns the index

The index is part of the test definition, so a change to it needs the owner's approval, as today.
An agent can propose a change to it.
A plugin can write a first draft of it for a repository.
No agent changes it alone, by rule 1.

### A changed file that no entry covers

A gate that meets such a file stops.
There are two ways on: an entry for the file is proposed and approved, or the owner approves a waiver for the file.
A waiver names files, and a waiver over a whole folder is refused.
Files that hold no logic are free of this rule; the plugin says which files these are, and the patterns of the definition can name more.

## Who writes a test, and who verifies it

The owner named two ways on 2026-12-11, and both are allowed.

| Way | What keeps it honest |
| --- | --- |
| The builder writes the code and the test, and another agent verifies the test in review | The server shows that the test can fail |
| Another agent writes the test in review | The server shows that the test can fail, and the builder cannot change that test afterwards |

### The proof that a test can fail

The server breaks the code on purpose and runs the test again.
A test that still passes is rejected, and the reviewer gets the list of the breaks that no test noticed.
This is the mutation run of the research note, with these bounds:

- The server plants breaks only in the files that the task changed.
- The server reruns only the tests that the index names for those files.
- The breaks come from the server's fixed list with a fixed seed and a cap, so that one commit always gets the same breaks.
- A break that does not compile is not counted as caught.

### The frozen test

A test that review has accepted is frozen for the task that it covers.
The server compares the builder's later commits against the accepted test files.
A change to them sends the task back to review.

## The full run

A full run is a run with the scope all.
It is the net under the scoped runs.

### When it happens

The user chooses for each repository when a full run happens:

- before each merge into the base branch,
- on a schedule,
- on request only.

The repository page shows how many merges have happened since the last full run that passed.

### What a full run that errors means

Every test that errors in a full run, and that no scoped run required, is a hole in the index.
The server names the merges since the last full run that passed.
It proposes an entry that would have required the test for the files those merges changed.
In this way the full runs repair the index, and they can become rarer over time.

## Plugins for languages and frameworks

A plugin supplies four things for one way of testing:

1. How to run a chosen part of the tests.
2. How to read the results.
3. Which files belong to which tests, as a draft of the index, with the files that depend on a file.
4. How to break code on purpose for the proof that a test can fail.

A repository without a plugin works as today: it lists its commands and its patterns by hand in the test definition.
Such a repository gets no proof that a test can fail, and the gate says so on the screen instead of passing in silence.
The first plugins are for Go and for TypeScript, because this repository needs them.

## The original requirements for the three repairs

The test index builds on the suite checks above.
The owner decided the three repairs on 2026-12-11.

- **Issue 2126.** A sprint with user-visible statements closes its review only when a product review exists and is clean or accepted.
- **Issue 2127.** A task of the kind "other" goes to review, and a task that changes a file with logic needs a run.
- **Issue 2128.** The gate requires a passing run of exactly the entries that the change requires.

## The deployment modes

The design is the same in the four modes of [the modes page](../modes.md).
The cost differs.
In the two single node modes, the test runs share one machine with the agents, so scoped runs and rare full runs matter most there.
In the two multi node modes, a full run can be spread over several machines, and the user may choose a more frequent full run.

## The order of the build

1. Verify the repairs for issues 2126, 2127 and 2128. Check which workflow moves still lack a required gate.
2. The gate reads the index: required entries, and the stop for a file that no entry covers.
3. The setting for the full run, and the proposal of an entry after a full run that errors.
4. The plugin interface, with the plugins for Go and TypeScript: parts of a suite, the import graph, a draft of the index.
5. The proof that a test can fail, and the frozen test.
6. The ledger of properties from the research note, which needs step 5.

## Choices that the owner decided on 2026-12-11

1. **Action files.** Their content is approved like the test definition.
2. **The default for the full run.** A full run happens on request only, and the repository page shows the count of merges since the last full run that passed.
