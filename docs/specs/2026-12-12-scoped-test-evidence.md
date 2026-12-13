# How the server checks a scoped test run

The owner chose scoped checks and optional full runs on 2026-12-11.
The [design](2026-12-11-scoped-tests-and-held-gates-design.md) explains why the server holds the evidence.
The same checks apply in all [four deployment modes](../modes.md).
Both single node modes share the client with the agents.
Both multi node modes can distribute work among eligible clients.

## What to put in the approved test definition

The repository proposes the test definition in `.lgtm/tests.json`.
The server continues to use the approved version while a proposal waits.
The following example uses a Go module named `example` and a TypeScript test that runs with Node.js.

```json
{
  "full_run": "request",
  "non_logic": ["docs"],
  "waivers": ["generated/version.txt"],
  "suites": [
    {
      "key": "unit",
      "kind": "go",
      "index": [
        {
          "paths": ["price.go"],
          "items": ["example TestPrice"],
          "tests": ["price_test.go"]
        }
      ]
    },
    {
      "key": "web",
      "kind": "command",
      "plugin": "typescript",
      "command": {
        "list": "echo price.test.mts",
        "run": "node {item}"
      },
      "index": [
        {
          "paths": ["price.mts"],
          "items": ["price.test.mts"]
        }
      ]
    }
  ]
}
```

Each entry maps source patterns to exact names from the test runner's list.
The optional `tests` field names test files to freeze after review.
The Go plugin infers test files from declarations.
The TypeScript plugin recognizes file names in the item list.
A command with custom item names should specify its test files.
A suite without an index keeps its suite-level patterns.

The server follows imports in the held source to include dependent tests.
The analysis reads Go package imports, literal TypeScript imports and simple path aliases.
When it detects ambiguity, it selects every approved item for that plugin.
Each changed source still needs direct coverage.
The server names the first uncovered path when it holds a task.

A waiver matches one exact file.
A folder cannot waive its contents.
The owner can classify documentation and other files without logic through `non_logic`.
The language plugins already recognize Markdown and reStructuredText files with the extensions `.md` and `.rst`.
A known change containing only exempt paths needs a snapshot and no runner.

## Which evidence lets work advance

The client records a base when it creates a worker's checkout.
The server uses the client's diff and the held tree to choose the required tests.
The indexer reads at most 128 mebibytes of expanded data and fewer than 100,000 archive entries.
An unknown base triggers a full list.
An indexed task still needs a known diff to establish which logic changed.

The task must finish on a clean checkout at the tested commit.
A run of uncommitted work can count after the same tree has been committed.
Each required operating system must return results for the selected items.
In tests-first mode, a failed item must belong to the task.
A missing item or a skipped required item cannot supply a pass.

The server plants up to four deterministic edits in the changed logic of an indexed Go or TypeScript check.
A separate run repeats the affected items for each edit.
An assertion failure on an originally passing item can establish a catch.
A build failure leaves the check inconclusive.
A surviving edit holds the task and appears in the run findings.
The Tests screen identifies runs without mutation proof, including manual suites.

A passing review freezes the selected test files for the task.
A later submission of that task or its paired implementation returns to review if an accepted test changed.
An approval change invalidates old evidence on review and forward sprint moves.
A new check of the same tree can restore current test evidence.

The server records caught edits against the agreed statements assigned to the sprint.
It retains the statement revision, source and test hashes, edit, and failing items after detailed results expire.
This association is at sprint level.
It cannot identify which statement a particular assertion proves.
A later indexed change to a recorded source needs fresh proof for that source.

## How to choose a full run

The owner selects a policy through the same approval process.

| Value of `full_run` | When a run starts |
| --- | --- |
| `request` | The owner starts the run. This is the default. |
| `scheduled` | The server checks the base branch after the configured `interval_hours`, from 1 to 8,760 hours. |
| `before_merge` | A pending merge into the base branch needs a full pass for the current project head. |

The Tests screen counts merges that Studio recorded since the last complete pass.
The migration can recover only the last recorded merge of each older project.
A partial pass leaves the counter and the earlier failure notice in place.
A full pass can propose a first index from test files that the plugin recognizes.
A failed full run can propose entries for missed tests using recorded merge paths.
The proposal needs owner approval.
Missing paths, incomplete reports and the definition size limit of 16 kibibytes can prevent a proposal.
