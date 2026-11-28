# REVISE

The expiry race test can pass with the deadline recheck removed, even though this change can publish the same departure twice.

## Findings

### post-build 1 · MAJOR · H12

The retry-versus-expiry test can release the wrong worker. Its trace pauses the first matching no-wait lock of the target machine. Its startup helper launches the disconnect cleanup workers alongside expiry, and cleanup uses the same lock for the stream replaced during setup. The assertion that the retry published a departure accepts any saved reference for that machine after the recorded position. [Trace and startup helper](../../../../src/server/internal/link/failed_requests_test.go#L457) · [Race assertions](../../../../src/server/internal/link/failed_requests_test.go#L645) · [Maintenance startup](../../../../src/server/internal/link/run.go#L82) · [Disconnect lock](../../../../src/server/internal/link/presence.go#L209)

If cleanup reaches the trace first, expiry can clear the due row before the retry. A saved reference from that expiry can satisfy the test's retry assertion without exercising the intended order. In the scratch checkout, removing the deadline predicate from the expiry update passed the first frozen run. A follow-up batch returned two passes and two failures. With only the expiry worker started in that subcase, the unchanged implementation passed four out of four and the mutation failed four out of four at the duplicate departure assertion. [Expiry update](../../../../src/server/internal/link/failed_requests.go#L133) · [Required mutation](../plan.md#L217)

Start only expiry in this race subcase, or use a trace specific to its transaction. Keep the startup test exercising the full maintenance service. Verify that the retry's write publishes the observed departure before expiry is released.

### post-build 2 · MINOR · H12

The idle expiry tests give each machine one due request. The startup, locked page and rollback case creates a separate machine for each paging row, and the retry race also uses one due row on each machine. The batch assertion therefore covers a single row per machine. [Startup and paging fixtures](../../../../src/server/internal/link/failed_requests_test.go#L537) · [Race fixtures](../../../../src/server/internal/link/failed_requests_test.go#L653)

A scratch mutation that kept only the first selected sequence per machine passed the complete Link and Machines package suites. They printed `ok …/src/server/internal/link 630.562s` and `ok …/src/server/internal/machines 259.480s`. With a due scan and restart on one machine in one page, that implementation leaves a deadline behind and a later pass can publish a second saved reference. A separate scratch probe ran one pass with both deadlines due. The built code cleared both and published one saved reference. The mutation failed with “One expiry pass left a due request on the machine.” [Batch grouping](../../../../src/server/internal/link/failed_requests.go#L102) · [Batch publication](../../../../src/server/internal/link/failed_requests.go#L133)

Put two due requests for one machine into the frozen case. Check that the first pass clears both deadlines and commits one saved reference before the next pass.

## Grade

8 out of 10.

## Post-build scenarios observed

The review covers the four Server work items in the difference from `e04a96a6` through `dd60a256`. Commit `4a513820`, included in that range, repaired the two fixtures identified in the builder's handoff. Both repaired cases passed in this review.

| Register checks | Confirmed live in disposable PostgreSQL |
|---|---|
| Architect P1 and Critic P3 | A raise from 5 to 8 settled stages 7 and 8 and left stage 9 pending for replay. Welcome carried 8. The queued command waited until the run's final replay acknowledgement. A higher predecessor triggered reset even when the same admission raised the mark. A failing callback left the mark, stages, run pointers, incumbent and feed intact and emitted neither reconciliation line. |
| Architect P2 and Logic P2 | The staged, handed and never-handed folder calls stayed open through the aborted admission write. On retry the staged `done` and the handed `history_restored` produced the stored no-answer failure for their own calls. The queued command kept its original identifiers and its keyed call succeeded. An already applied folder reply survived settlement. |
| Architect P3, Critic P2 and Logic P1 | Marker rollback and lost marker reply sent no frame. Replacement after a committed marker also sent no frame. Dispatch rollback after transport left the marker and the frame observable but left the attempt undispatched. A marker alone did not admit a result. Both writes shared a two-second deadline, and timeout released the permit and returned unavailable. Reset kept stages' own outcomes and failed marked ordinary work once. |
| Critic P1 | The writer sent SetState while the client left the reset Welcome unread. The ordinary restart stayed queued and unmarked. Redial kept the originally failed command's finish time, and the queued restart went out after the new heartbeat. |
| Architect P4, Critic P4 and Logic P3–P4 | The delayed watch read the current list at both ordered references. A scratch probe forced two equal-time scan failures, observed descending sequence, and verified that a signed retry dismissed both while retaining the restart entry. The startup worker advanced beyond a full page of locked machines, cleared the unrelated due entry and retried the failed batch after rollback. The expiry-only probe observed one departure when retry won after selection. |
| Logic P5 | The signed raise changed the authenticated machine's mark and left the other machine's durable state and feed untouched. Contradictory and out-of-range announcements left the incumbent and ledger intact. By reading, the unsigned range check precedes signed conversion and receives the same machine identifier whose Proof was verified. [Proof and admission](../../../../src/server/internal/link/handshake.go#L205) · [Range check](../../../../src/server/internal/link/admission.go#L30) · [Machine-scoped write](../../../../src/server/internal/link/presence.go#L59) |
| Architect P5 and Critic P5 | The existing real-client tests `TestLinkJoinReplay`, `TestLinkRevisionOneRefusal`, `TestSprintFourPendingRun` and `TestSprintFourWaitingReplay` all ran and passed in a focused PostgreSQL run. The package printed `ok …/src/linktest 96.340s`. The dedicated paired history checks belong to the later Website boundary and were absent from `dd60a256`. |

## Work item test output

The work item selections ran with `deploy/test/with-postgres.sh -- go test -count=1 -timeout 25m`. Package prefixes are abbreviated in the output below.

| Work item | Exit | Output |
|---|---:|---|
| 1. Durable handoff, schema and send controls | 0 | `ok …/src/server/internal/link 39.439s` |
| 2. Admission, replay, migration and retention | 0 | `ok …/src/server/internal/link 163.103s` |
| 3. Folder settlement, removal and report precedence | 0 | `ok …/src/server/internal/app 50.474s` and `ok …/src/server/internal/link 40.931s` |
| 4. Failed requests, retry, expiry and shared watch | 0 | `ok …/src/server/internal/link 27.585s` and `ok …/src/server/internal/machines 4.453s` |

| Risky mutation in the scratch checkout | Selected test result |
|---|---|
| Mark an ordinary command at claim | `TestCommandHandoffSurvivesReassignment/ClaimOnly` failed at `history_handoff_test.go:46` because a claim had a handoff marker. |
| Keep a history refusal at a waiting-result fence | `TestAdmissionResetsUnreachableHistory/waiting_result/last_below_fence` failed at `history_admission_test.go:246` because the peer received `invalid_argument` instead of Welcome. |
| Drop the folder mapping for `history_restored` | `TestProjectCallEndsAfterHistoryRestore/waiting_calls_and_rollback` failed at `history_projects_test.go:120` because the response lacked the stored no-answer sentence. |
| Omit the expiry deadline recheck | The frozen retry race gave both results depending on scheduling. Isolating expiry made it fail every time on the extra saved reference. See post-build 1. |

## Integrated gate and checkout recovery

The planned `deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$LGTM_LINK_BASE" bash scripts/check-go.sh` command exited 1 on the isolated checkout. The complete, unchanged Server suites passed, including `ok …/src/server/internal/link 557.889s`, `ok …/src/server/internal/machines 355.043s`, `ok …/src/server/internal/projects 337.269s` and `ok …/src/server/internal/app 266.523s`.

The sole reported package failure was `FAIL …/src/linktest 314.512s`. The existing `TestSprintFourFolderSettlement/R10/StagedAcrossRestart` failed its expected Welcome at mark 4. A focused run with the assertion's diagnostic expanded passed five times and printed `ok …/src/linktest 45.391s`. The whole-tree run remains red. [Paired Welcome assertion](../../../../src/linktest/sprint_four_settlement_test.go#L358)

The sandbox assigned a non-root owner to the filesystem root. The real-client state fixtures require a trusted parent owner, so I ran the integrated gate in the host environment.

The first host attempt passed shared Git settings into a nested test fixture. It set `core.worktree` and created local commit `061a8aa7` on `sprint-0`. I restored the branch to its pre-test tip, removed the injected setting and restored the affected index entries without editing working-tree files. I verified the restored branch matched `origin/sprint-0`. The isolated rerun used its own Git directory and cleared inherited Git overrides.
