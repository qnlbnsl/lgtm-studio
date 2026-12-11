# Scoped tests and gates that the server holds

This document designs how tests are chosen, who may produce the evidence for a gate, and when a full run happens.
It is a draft from a discussion with the owner on 2026-12-10 and 2026-12-11.
It builds on the research note [What LGTM Studio can take from the 100x engineer skill](../research/2026-12-08-100x-verification-lessons.md).
The choices in the last section still wait for the owner.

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

## What exists on 2026-12-11

- A repository's test definition is the file `.lgtm/tests.json`. The owner approves each change to it.
- The definition lists suites. Each suite has a list of path patterns.
- A test run has a scope: changed or all. A run with the scope changed runs the suites whose patterns match a changed path.
- A gate for a build task accepts any passing run of the same tree. It does not ask which suites ran. This is issue 2128.
- A task of the kind "other" goes to no review and needs no run. This is issue 2127.
- The review gate passes a sprint that never had a product review. This is issue 2126.

## The test index

The index answers one question in two directions: which tests belong to which files.

| Direction | Today | With the index |
| --- | --- | --- |
| Which tests run for a change | The agent that asks for the run picks the scope | The server picks every entry of the index that a changed file matches |
| Which runs satisfy a gate | Any passing run of the same tree | A passing run of exactly the entries that the change requires |
| A changed file that no entry covers | Nobody notices | The gate stops and names the file |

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

## The holes in today's gates

Issues 2126, 2127 and 2128 are repaired first, because the index rests on gates that hold.
The recommended repairs wait for the owner in the last section.

## The deployment modes

The design is the same in the four modes of [the modes page](../modes.md).
The cost differs.
In the two single node modes, the test runs share one machine with the agents, so scoped runs and rare full runs matter most there.
In the two multi node modes, a full run can be spread over several machines, and the user may choose a more frequent full run.

## The order of the build

1. The repairs of issues 2126, 2127 and 2128, and the gates on the moves that have none.
2. The gate reads the index: required entries, and the stop for a file that no entry covers.
3. The setting for the full run, and the proposal of an entry after a full run that errors.
4. The plugin interface, with the plugins for Go and TypeScript: parts of a suite, the import graph, a draft of the index.
5. The proof that a test can fail, and the frozen test.
6. The ledger of properties from the research note, which needs step 5.

## Choices that wait for the owner

1. **Issue 2128.** Recommended: the gate requires a passing run of the entries that the change requires.
2. **Issue 2127.** Recommended: a task of the kind "other" goes to review, and a task that changes a file with logic needs a run.
3. **Issue 2126.** Recommended: a sprint with user-visible statements closes its review only when a product review exists and is clean or accepted.
4. **Action files.** Recommended: their content is approved like the test definition.
5. **The default for the full run.** Recommended: on request only, with the count of merges since the last full run that passed.
