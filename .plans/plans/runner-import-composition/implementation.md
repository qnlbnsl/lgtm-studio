# The runner import implementation on 2027-01-01

The isolated branch starts at the deployed open drawing change, `4c98ad6e9`.
The combined build for the first engineering review was `86d73fde5`.
The follow-up build was `cd6c53669`.
No live import, installation, database or original drawing was changed.

## How to follow one import

The [import guide](../../../docs/runner-imports.md) describes the behavior in all four modes.
The paths below refer to the repository root.

1. The runner reads the committed source in `src/runner/internal/checkout`.
   The assignments in `src/runner/internal/repositoryimport/assignments.go` distinguish missing evidence from completed discovery.
   A full import of one unambiguous product can go directly to Extras.
   A lead session still prepares its checkout.
2. The server grants the runner an assignment through `src/server/internal/projects/import_assignment.go`.
   The coordinator in `src/runner/internal/repositoryimport/coordinator.go` checks the checkout, request and lease against the journal before replying.
   The record of a completed write cannot replace a check of the saved file.
3. The runner can derive a script for a declared state.
   The browser observes the same live document before and after the runner resolves placement.
   The definition catalog keeps roots and their nested bindings.
   An unmatched observation can invalidate a saved check when a matching definition becomes eligible.
   See `binding.go`, `scripts.go` and `plan.go` in the runner's repository import package.
4. The writer in `deploy/openpencil-tools/ui-write.mjs` groups the changed roots, updates dependent instances and verifies the saved bytes in a fresh process.
   The owning runner replaces the file conditionally.
   A failed isolated check leaves other results available.
   An oversized check still needs a smaller selection.
5. The runner binds files, checks and omissions to the saved candidate in `candidate.go` and `review_exchange.go`.
   The server starts independent reviewers and retains their answers in `src/server/internal/mockups/import_review.go`.
   An agent can propose a repair.
   The lead integrates it before independent verification.
   A reviewer cannot approve a changed candidate with an earlier verdict.
6. Existing publication and local delivery permissions still apply.
   The runner computes the scope of a refresh in `src/runner/internal/architecture/import_refresh.go`.
   An unknown dependency broadens the check.

## What the engineering reviews changed

Nine focused Claude reviews covered component identity, styling, selective writes, concurrent saves, queues, reviewer independence, discovery and refresh, progress and runtime packaging.
Three further Claude reviews traced capture through recheck, interrupted saving through recovery, and discovery through delivery.
The checks covered repository source.
They used no private drawing or imported project data.

The review exposed a conflict between different overrides on a shared selector.
The runner now preserves the mapping at each occurrence.
A default annotation can match a bare source.
An explicit mapping can select between checked compatible states of that source.
The writer distinguishes inherited gradients from real changes, including transparency.
The verifier checks generated shadows beside nested instances.

A rolled-back transaction can leave a lease in the runner's journal.
The next grant advances beyond the last issued generation.
A new capture after an undo has its own operation identity.
A cancelled duplicate cannot revoke the other caller's attempt.
The queue retries a changed base and retains an unconfirmed save.

Reviewer assignment also checks the identity of the answering worker.
Large review evidence is available in pages.
A malformed answer causes one automatic retry.
A second failure requires a new delivery attempt.
Waiting for capacity does not repeatedly wake the lead.

## What the tests establish

The suite ran with SQLite and a disposable PostgreSQL database.
The final import selection covered 25 packages, including the whole import and interface scenarios.
The reviewer integration fixtures use controlled agent answers.
Separate Chromium and packaged worker tests observed a nested icon, button and panel.
Deleting a placement from the expected result changed the replay even with identical pixels.
The runner recovered a live edit before rendering and a second edit before saving.
The placement paging test read all 4,096 identifiers in order.
An isolated 12,010-layer destination failed its check without discarding a verified save.
The [memory investigation](memory.md) describes the earlier baseline.

## What remains before rollout

The branch has no conversion or repair path for earlier drawings.
The upgrade check in `src/server/internal/projects/import_cutover.go` guards the transition from the previous release.
Leave active and paused imports on that release until their owners finish or remove them.
An actual switch needs approval.

The lead still coordinates work after scope selection.
The server still verifies scope and inventory statements, schedules list turns and checks registered evidence during delivery.
Candidate review uses its own assignments.
The server has no sprint review or browser pass fallback for imports.
The import integration tests do not establish that an entire import can run with only the independent review agents.
The Windows guest recipe has fixture coverage.
A real guest build, live provider import and rollout across machines remain unverified.

## What the last drawing probe measured

On 2027-01-01 the writer from `cd6c53669` changed one master's opacity in each disposable copy.
A separate process reopened the candidate and verified the changes.
Both processes used Node 26.13.0 with a 1,280 mebibyte old generation limit.
The table reports elapsed wall time and peak resident memory from the process monitor.
It covers the writer and verifier individually.
It does not measure the entire application or the browser.

| Drawing | Archive records | Primary graph nodes | Updated uses | Unchanged roots | Write | Verify |
|---|---:|---:|---:|---:|---:|---:|
| Studio | 315,428 | 2,789 | 193 | 2,501 | 70.13 seconds, 722,836 kibibytes | 51.77 seconds, 628,560 kibibytes |
| The sample repository | 30,032 | 503 | 52 | 350 | 16.00 seconds, 490,388 kibibytes | 6.58 seconds, 422,676 kibibytes |

The Studio edit still took about two minutes including verification.
The archive index avoids building every layer.
Scanning the archive and verifying every affected use still cost time.

Five further Claude checks examined the combined fixes against the earlier findings.
The follow-up identified a distinction between missing component evidence and a known empty set of keys.
It also highlighted the risk of suppressing a review notice across separate attempts.
Both cases have regression tests.

## What the final removal changed

The import lead now owns candidate repair and permission requests.
The website no longer synthesizes a review retry from a paused sprint.
The runner no longer accepts an agent-supplied classification for a blocked reviewer.
The browser returns observations only after checking the current assignment.
The database migration removes four tables and the sprint repair and acceptance fields.
The original migrations still describe the databases that can upgrade.

Four focused Claude reviews checked recovery, browser observations, permission grants and the website.
A fifth review traced the combined flow.
The startup call in `src/server/internal/app/start.go` runs the upgrade check before migration.
The exclusion of inventory from sprint recovery predates this removal.
An import in inventory still has project recovery.

The full board suite passed on both database engines.
All 33 isolated review browser tests passed.
The website selection passed 158 tests.
A later run of the two suites with updated phase fixtures passed 66 tests.
The scripted link tests verified the recorded commit of a completed import task and the absence of a separate task review.
The recovery checks caught a lost reference to an earlier submission.
The resumed task now names that commit only when the runner confirmed it at the checkout head.
Two more Claude checks traced resumed work and the grant request after the final changes.
The latter caught a missing instruction for ordinary team leads.
The shared instructions now distinguish who may ask for a vendor exception in each workflow.
The recovery tests also verify that capacity limits defer a replacement until a place opens.
The installed drawing tests passed under Node.
The reader suite passed all 11 tests in the editor image under Bun.
