# How long builders waited during the December 31 import

The four component demo tasks waited about 22 minutes each for their first assignment.
Their waits overlapped.
All four started within ten seconds of each other after the host passed review.
The first improvement to measure is how soon builders can work independently while the host is still under review.

## Which run this measures

This is an interim sample from a running Studio import on 2026-12-31.
The source revision was `ecf118ee34d7b3d782e3ae6e91e9f91d61be0dfa`.
It predates the first imported setup.
The approved scope included 89 screens across three screen assignments, plus separate dialogs and panels.
The import allowed eight concurrent builders and reviewers across teams.
It allowed package preparation when needed and selected test discovery only.
The times below use Chicago time and omit fractions of a second.

| Event | Time | What it establishes |
|---|---|---|
| The import workflow started | 09:24:33 | This is the starting point for elapsed time. |
| A question opened and closed | 09:40:51 to 09:48:55 | The request was open for about eight minutes. Other work could overlap. |
| Studio assigned the host builder | 09:56:09 | The builder's first submission later reported a package registry lookup failure. |
| The earliest retained preview started | 10:09:02 | This records a launch. The team still had to verify navigation. |
| The host passed its task review | 10:17:30 | The rest of the component assignment was still open. |
| The four demo builders received work | 10:18:04 to 10:18:13 | Tasks 3.2 through 3.5 were created together at 09:56:03. |
| The four interface teams submitted inventories | 10:20:31 to 10:21:31 | The lead had released the dependency on the whole component assignment. |
| The sample was taken | 10:46:04 | The workflow had run for 1 hour, 21 minutes and 31 seconds, rounded. |

## What the sample contained

| Measure | At the sample |
|---|---|
| Deliverables | 1 of 7 was done. |
| Build tasks | 10 were done, 9 were in review, 5 were claimed and 22 were queued. |
| Review tasks | 11 passed and 12 requested changes. Another 3 were claimed and 6 were queued. |
| Drawing | All 8 declared component states had nodes and passing placement, interaction and visual flags. There were no screen states in the drawing inventory yet. |
| Previews | 21 were running. All 6 failed preview records reported an occupied port. |
| Recorded usage | 147 measured turns reported 220,683,905 tokens including cached usage. This figure does not measure cost or elapsed time. |
| Owner requests | One was closed and none were open. |

The preview counts describe retained records at one instant.
They do not count every launch attempt or establish that every running preview was needed.
The component checks do not establish delivery or independent approval of the entire drawing.
The 12 requests for changes include reviews of earlier submissions.

## What changed in the next fourteen minutes

At 11:00:30, the workflow was 1 hour, 35 minutes and 56 seconds old.
The drawing inventory had grown to 74 component states and 2 screen states.
Of those, 49 component states and 1 screen state had passed the drawing checks.
The inventory was still growing, so these fractions do not measure progress against the whole agreed scope.
One of seven deliverables was done.
There were 25 running previews and six failed records with a port conflict.

## How to compare the next import

1. Before removing this installation, capture a final sample and the delivery result.
   Keep them outside the installation that will be cleared.
   Record whether a fresh checkout restores all agreed screens, states and links.
2. On the next import, record the exact development revision and whether it already contains an imported setup.
   Clearing server history can leave a saved setup in Git.
   Separate a fresh import from a restore or an incremental refresh.
3. Record the selection, machines, versions, resource settings and whether the package cache was warm.
   Sample at the same elapsed time and again at delivery.
   Compare equivalent work when the inventories differ.
4. Compare time to the first usable preview, first independent approval and final restore.
   Count port conflicts, setup failures, repeated checks, missing states and time spent waiting for assignment.
   Separate checks that were skipped, deferred or unavailable.
   A shorter run with missing agreed work fails the comparison.

The [read-only snapshot](import-snapshot.sql) runs in PostgreSQL with the import project's identifier supplied as the `project_id` variable in `psql`.
It returns task numbers, timestamps and counts without message contents.
Capture the output while the records still exist.
The sample time minus the workflow start measures age even after completion.
Use the actual delivery timestamp for final duration.
The [task event definitions](../../src/contracts/proto/lgtm/v1/work.proto#L425) distinguish assignment, submission and review.
The milestones above also use the recorded sprint outputs, request times and team reports.
For an installation using SQLite, collect the same measures with its own read-only tools.
