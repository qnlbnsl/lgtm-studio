REVISE

The frozen client suite accepts a higher-Welcome implementation that validates only the first 32 retained events before deleting every row.

## Findings

### post-build 1 · MAJOR · History design check H10

The tests miss damage beyond the first validation batch when the client adopts a higher mark. The production loop screens every batch before the transaction. Both higher-mark damage fixtures put a malformed payload in row 2. The existing later-row corruption test uses an in-range Welcome, which calls a different loop. See `src/client/internal/link/outbox.go:226`, `src/client/internal/link/history_store_test.go:203`, `src/client/internal/link/history_session_test.go:296`, and `src/client/internal/link/revision_two_recovery_test.go:52`.

I limited the adoption loop to one batch in the scratch copy. The full client race suite exited zero. I then put a malformed payload in event 33 and gave the client a higher mark of 43 from the signed peer. The mutation sent a heartbeat and changed the history file. The reviewed code closed the stream, reported the damage stop, and preserved the file byte for byte. Add the event 33 case to the signed higher-Welcome test and require a damage stop, zero post-Welcome frames, and byte-identical history.

### post-build 2 · MINOR · Plan

The full race gate can fail in the existing handshake fixture after the client successfully receives Welcome. The peer records its final trace entry after sending Welcome. The client checks that trace as soon as its receive returns. The mutex protects the trace but permits the check to acquire it first. See `src/client/internal/link/conn_test.go:422` and `src/client/internal/link/conn_test.go:431`.

The first full race run failed in the remote procedure call subtest (`grpc`) with `frame order [hello challenge proof verified], want [hello challenge proof verified welcome]`. The full rerun and 30 unforced focused runs on each revision passed. A scratch probe on the base revision reproduced the same failure by holding only the peer's final trace entry until after the client's assertion. Signal completion after the peer records Welcome, and wait for that signal within the fixture deadline before checking the trace.

## Grade

8 out of 10.

## Checks deferred to post-build

- **Hello sampling during an append.** `TestHistoryHelloSamplesAcrossAppend` passed with acknowledged event 2 and a permitted committed last number. The forced split-read mutation sampled last 4 before the append and the row count after it. The same assertion rejected the resulting pair of acknowledged 1 and last 4. See `history_hello_test.go:115` and [the two deferred scenarios](../plan.md#post-build-checks).
- **Event-number exhaustion.** `TestHistoryWelcomeSequenceCeiling` passed at the ceiling and one below it. A separate scratch probe ran the executable at both marks. At the ceiling it sent zero events. One below the ceiling it sent one Facts report at event 9223372036854775807, which the peer acknowledged. In both cases the executable exited zero, emitted one `sequence_exhausted` stop, and reopened at next 9223372036854775808 with no retained events. See `history_session_test.go:476`.

## Implementation against the four work items

| Item | Evidence |
|---|---|
| 1. Announce saved history. | The store samples the committed pair under one lock and the attempt sends it alongside the immutable process announcement. The wire tests covered redial after acknowledgement and after loss of Welcome. See `outbox.go:196`, `session.go:193`, and `conn.go:120`. |
| 2. Adopt a higher mark. | One transaction deletes the screened rows, advances the event number, and seals inherited starts at the supplied original boundary. The cache updates after commit. Reopen tests covered rollback, an uncertain return after commit, terminal receipt bytes, and the legal bounds. See `outbox.go:226`, `outbox.go:244`, and `receipts.go:193`. |
| 3. Reconcile and resume. | Invalid marks are rejected before joining the outage worker. The signed tests covered both first-frame barriers, late capture retirement, the numbered suffix, receipt result numbers, redial after an invalid live acknowledgement, and the next process after a failed or committed write. See `session.go:202`, `session.go:244`, `session.go:632`, and `session.go:709`. |
| 4. Create missing history. | The application validates enrollment and its matching key before the link opens or creates the file. Creation is restricted to a missing path and uses private temporary placement and directory sync. Executable and permission tests covered both enrollment controls, the missing file, damage, and read and write denials. See `src/client/internal/app/client.go:102`, `session.go:98`, and `store.go:113`. |

Filenames without a directory in the evidence above are under `src/client/internal/link/`. I reviewed `710f19d6..e04a96a6` and confirmed that the client test files match frozen commit `8e645ae0`.

## Named mutation results

Each of these independent scratch mutations exited one on its intended assertion. The first-batch-only mutation in post-build 1 was the exception to the suite's coverage.

| Item | Change and observed failure |
|---|---|
| 1 | Reusing the first Hello sample made `TestHistoryHelloUsesCommittedBounds` receive acknowledged 2 on redial, where it expected 4. |
| 2 | Removing the entire adoption screen made `TestHistoryStoreWelcomeBoundaries/damage_below_the_mark_leaves_the_file_alone` report that the higher mark accepted the malformed row. |
| 3 | Sending a heartbeat before reconciliation made `TestHistoryWelcomeAdoptsAndReports/adoption` receive a frame while the history write was parked. |
| 4 | Creating the store before enrollment verification made both `missing history without usable enrollment` executable controls report that a file was published too early. |

## Test commands and environment

I ran the four exact focused race commands in the plan as an ordinary Linux user. The unmodified sandbox rejected the remapped root directory owner during fixture setup. In one scratch copy I normalized only the owner of the root and system temporary mounts for the existing parent-folder check. Every named test, including the Linux metadata read fault and the portable permission cases, passed there without skips.

| Command in the plan | Observed output |
|---|---|
| Item 1 focused race command. | `PASS`, Link package `ok` in 1.392 seconds. |
| Item 2 focused race command. | `PASS`, Link package `ok` in 1.125 seconds. |
| Item 3 focused race command. | `PASS`, Link and App packages `ok` in 4.008 and 1.162 seconds. |
| Item 4 focused race command. | `PASS`, Link and App packages `ok` in 13.568 and 11.968 seconds. |
| `go test -race -count=1 -v ./src/client/...`. | The first run exited one at the handshake fixture. The rerun exited zero with 11 packages `ok`. Four pre-existing skips covered a subprocess entry point, two filesystem path limits, and a check that needs superuser privileges. |
| `env -u LGTM_TEST_POSTGRES bash scripts/check-go.sh` with the amended link base. | The scratch gate exited zero. |

The host supplied Linux only. Native macOS and an unmodified native Linux run remain unverified.
