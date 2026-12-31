# What changes when an import resumes

On 2026-12-31, the owner chose the nine changes recorded in [the feature list](../features.md#improvements-from-the-december-31-import).
An upgrade keeps the existing project, pause, assignments, scope, approvals and submitted work.
The owner resumes a paused project.
The upgrade removes the fixed import count and the old machine override.
Built-in import assignments receive the current operating instructions on their next start.
Owner and repository profiles retain their pinned instructions.

## How work starts

A capture that supplies a shared component gets priority over unrelated captures.
A regular turn for other ready work prevents starvation.
After a save, the scheduler can release dependent captures.
A lead can list queued batches and cancel a duplicate before its first claim.
A lost cancellation notice cannot hold the whole queue.

A worker start reports started, failed or waiting.
Studio preserves an unconfirmed start across a retry and a pause.
The lead receives the final outcome when the worker starts or the attempt ends.
The stall watch is still a backup.

## How much room the machine keeps

The owner chooses Resource usage on each machine.
An import can use that level or a lower one in Extras or while it runs.
Changing a level leaves active work alone.
The governing machine is the one that takes the start.
All projects on that runner compete for the same capacity.

| Level | Processor target | Memory target | Disk stall threshold |
|---|---:|---:|---:|
| Low | 40% | 55% | 5% |
| Balanced, the default | 65% | 72% | 10% |
| High | 80% | 82% | 20% |
| Maximum | 90% | 90% | 30% |

Linux reports the percentage of time that some work waited for disk access over the last ten seconds.
The runner checks its own control group and the visible parent groups for shared disk pressure.
A missing disk reading leaves processor and memory checks in effect.
A reading at the Maximum threshold blocks starts until the runner reports recovery.
The server uses a conservative starting window for missing or old readings.
A healthy window can grow by two starts per sample.
It shrinks under pressure.
The server reserves space for review in larger pools.
An idle pool may try one job under background load below the hard safety thresholds.
The targets control admission.
Work already running and programs outside Studio can still exceed them.

With enough processors, the Linux runner excludes the first complete core available to it from new compute jobs.
This includes every hardware thread of that core.
The Linux stack launcher does the same for the editor and the review browser.
The server, runner and database keep access to that core.
A container uses the processor set and limits visible inside it.
The operator controls the physical host and unrelated compiler jobs.
On machines without supported topology or affinity controls, Studio leaves the processor set alone.

In both single-node modes, one runner manages its local jobs.
In both multi-node modes, the server budgets each runner separately.
Local deployments include the load of a co-located database in machine pressure where it is visible.
For remote deployments, measure storage and reserve service capacity separately at the server.
Independent containers with no common resource accounting need limits from the host operator.

## What counts as verified

A builder opens one representative changed state using an approved private preview.
The independent reviewer checks the saved submission.
The browser loads the registered states from their exact commit and checks accessible internal links.
It reports page errors and presents pictures to the reviewer.
An external link never grants permission to visit another site.
A control that requires a particular action still needs direct evidence.
A manual opening of a live worktree cannot stand in for the recorded sweep.

The first screen-only review can use the lower-cost image reviewer order.
A mixed assignment keeps its requested review depth.
The model must still meet the assignment and independence rules.
A built-in reviewer must have verified image support.
An owner who adds a reviewer can confirm screenshot support for that model and harness in Team capabilities.
A chat suggestion cannot grant screenshot access.
The lead keeps its selected model.
On a later import, compare one cheaper lead against the other leads on accepted states per hour, total usage, retries, missed defects and owner interventions.

A team preview becomes eligible for cleanup when the team finishes.
A pending capture, a viewer or another consumer keeps it alive.
The cleanup rechecks ownership and the launch identity before stopping it.
An owner launch stays under the owner's control.

## How to compare two runs

Record the number of selected, captured, checked and accepted states.
Record the elapsed time from the first start to acceptance.
Exclude time spent paused.
Compare like workloads and separate reused results from newly verified work.
A shorter run that omits work is a failure.

During the December 31 observation, the runner lost its link 27 times in under three hours.
One gap coincided with a database write that took 28 seconds.
The database counters were cumulative across projects.
They showed 375,818 updates to the drawing inventory after 2,180 inserts.
The change feed, link records, agents and conversation items also received frequent writes.

Sample the following PostgreSQL counters at both ends of the same interval.
Compare the differences, and discard an interval if statistics reset.
Keep the workload and number of open websites comparable.

```sql
SELECT now(), stats_reset FROM pg_stat_database WHERE datname = current_database();
SELECT relname, n_tup_ins, n_tup_upd, n_tup_del
FROM pg_stat_user_tables
WHERE schemaname = 'public'
ORDER BY n_tup_ins + n_tup_upd + n_tup_del DESC
LIMIT 12;
SELECT wal_bytes, wal_buffers_full, stats_reset FROM pg_stat_wal;
```

The write-ahead log counters cover the database cluster.
Correlate disk pressure, long writes, link gaps and retry counts before attributing a stall to storage.
If long writes still coincide with lost links, benchmark dedicated storage on a restored copy before moving the live volume.
For a local SQLite deployment, sample file growth, checkpoint time and disk wait instead.

The automated drawing test uses 160 states.
After the first carry, an unchanged save updates one drawing head and zero inventory rows.
Changing four states updates four inventory rows and the head.
An interrupted proof chain invalidates the affected checks.
A reconnect starts the website's agent watch with a fresh snapshot.
Subsequent updates include only the fields that changed.
