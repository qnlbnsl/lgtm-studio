# Stage 1 acceptance evidence

Stage 1 was implemented and checked on 2026-12-08.
The scope is the current development desktop and its website renderer.
The checks use disposable profiles, directories, credentials, and listeners.
They do not contact an existing Studio stack.
The behavior is the same in each deployment mode because this tooling does not start the server or the client.
Those sources remain explicitly marked Not attached.

## The acceptance checks and their evidence

The following rows correspond to the fifteen stage 1 checks in the desktop design.
Some checks combine a precise queue or protocol boundary test with the real desktop exercise.
The queue fixture counts final encoded bytes rather than source-text bytes.

| Check | Result | How it was checked |
|---|---|---|
| An ordinary launch. | Pass. | `launcher-acceptance.mjs` ran ordinary `npm start` for thirty seconds with a stored enabled destination and supporting debug environment variables. Both sources logged. `desktop-acceptance.mjs` separately exercised the actual entry point for thirty seconds. No sender directory appeared. Both titles displayed Debug off. The module test additionally verifies that this path creates no helper. Reading the inactive branch confirms that it installs no capture hook or resolution path. |
| A valid debug launch. | Pass. | The same desktop check supplied the printed destination, credential reference, and pin. Both component files contained the emitted messages. The native title displayed the destination and Debug on without a website activation action. |
| An invalid destination. | Pass. | `LGTM_DESKTOP_INVALID=1` tried a missing host, a zero port, duplicate flags, a public destination, and a validly formed mismatched pin in real windows. Each title named its configuration or pin error. No payload reached collector storage. The parser tests and `TestDestinationAndPinnedTLS` cover rejection before connection and rejection before an authenticated request. |
| A relaunch and a second invocation. | Pass. | The desktop check reloads the page, crashes and recovers the renderer, and starts a second invocation with different arguments. The first destination remains unchanged. A normal relaunch creates no session. A later debug relaunch creates a different session. |
| Full messages larger than a record. | Pass. | The desktop check emits a 96-kibibyte message from each source with Unicode, newlines, a stack, and a planted boundary secret. It reassembles both files and compares the complete masked text. `TestFullMessagesSurviveRetryAndRotation` repeats the byte comparison with retried fragments and rotation. Every encoded fragment stays within 16 kibibytes. The input test also admits escape-heavy 96-kibibyte messages from both sources. |
| Unknown normal output. | Pass. | The desktop emits arbitrary console and synthetic source/tool text through ordinary loggers. `frontend.test.mjs` verifies complete exception stacks and causes, arbitrary text, and unchanged default error behavior. The Go full-message checks compare the preserved text rather than matching a catalogue. |
| Secret redaction. | Pass. | `TestFragmentRedactionAndLateSecrets`, `TestInputChunkRedaction`, and `TestLateSecretAcrossRecordBoundary` inspect queued and encoded output. The retry/rotation test scans reconstructed collector files. The existing runner screening tests pass unchanged against the extracted matcher. Screening-limit tests verify failure with counted loss. Short-secret replacement cannot expand its bounded transient input. |
| A bounded recoverable outage. | Pass. | `TestRecoverableQueueOutage` constructs exactly 4 mebibytes in 5,000 encoded fragments. `TestThirtySecondDurableRecovery` emits that fixture smoothly during a real thirty-second outage, then durably acknowledges it in about 34 seconds from first emission, with zero loss. `LGTM_DESKTOP_OUTAGE=1` separately stops the real collector for thirty seconds, produces 5,000 smoothly paced main and renderer messages, and restores durable collection. Every message arrives before the oldest expires. The window signs in, accepts input, reloads, and keeps its heartbeat throughout. These are complementary boundary and desktop checks; the desktop fixture does not assert an exact 4-mebibyte encoded total. |
| A prolonged outage. | Pass. | `TestTenMinuteForwarderOutage` runs for ten real minutes at 256 kibibytes of source text per second. It checks queue bytes, records, expiry, and fragment reconciliation on every production step. Node input tests cover both 256-kibibyte source budgets and expire startup buffering while cookie screening is stalled. `TestPipeDelayDoesNotRestartRetention` verifies that time in the private pipe reduces the remaining fragment lifetime. The final acknowledged and dropped totals reconcile with production. |
| An interrupted debug launch. | Pass. | The `full` and `kill` desktop variants fill the queue during an outage. They check the retained byte bound before graceful quit or forced termination. Graceful shipping stays below two seconds. The in-flight reference test proves that a retry batch remains inside the accounted queue. |
| A responsive app during failure. | Pass. | The `stall` and `blocked` variants use a collector that never replies and a helper that never reads. Both processes maintain 100-millisecond heartbeats with maximum gaps below 250 milliseconds. Sign-in and input still complete. `TestHelperStopsStalledRequestWithinQuitBudget` independently verifies cancellation, a bounded helper exit, and shutdown-loss accounting. |
| Sustained collector process churn. | Pass. | Both opt-in churn tests send 100,000 distinct processes with forty disjoint ranges each over thirty real minutes. Their sampler runs every wall-clock second. One run uses one sender and session. The other uses sixteen senders and sixty-four sessions. `TestCollectorAllocationInventory` separately checks the conservative allocation inventory. |
| Eviction and expiration. | Pass. | `TestEvictedRangesAndProcessesAreDurableAgain` retries evicted sparse ranges and process entries, then counts durable appended lines. `TestDuplicateChurnAndExpiration` advances the idle clock and expires entries. `TestOpenRequestsThrottleWithoutSideTables` holds request bodies open and verifies bounded request admission. A single append mutex pins active duplicate state until synchronization completes. |
| Partial writes and storage limits. | Pass. | Collector tests inject synchronization failure, restart after an incomplete line, retry records, reject unknown versions and fields, reject oversized records and symlinks, rotate files, expire active files, and enforce disk/session/request limits. Acknowledgements follow successful file synchronization. |
| Removability. | Pass. | `removal-acceptance.mjs` makes a disposable copy, removes both temporary product modules and their calls, and removes the debug scripts. The website builds. The actual copied desktop opens and signs in. Its ordinary syntax check still passes. |

## Commands that reproduce the checks

Run the short checks from the repository root:

```sh
go test -race ./src/internal/debuglog/... ./src/server/internal/diagnostics ./src/internal/screening/... ./src/contracts/...
npm --prefix src/client/electron run check
npm --prefix src/client/electron run check-debug
pnpm --filter @lgtm/ui typecheck
pnpm --filter @lgtm/ui build
pnpm --filter @lgtm/api lint
node scripts/check-private.mjs
git diff --check
```

The existing client screening regression tests remain in their original package.
Run the focused matcher and keeper-screening tests with the race detector when changing the shared matcher:

```sh
go test -race ./src/runner/internal/agents -run 'TestKeeper.*(Screen|Split|Secret)|Test.*(Overlap|Escaped|Spelling)' -count=1
```

The full runner suite has two pre-existing expectation failures recorded as issue 2121 and fixed by Models stage 3 (issue 2123).
Both failures were reproduced with the original matcher restored from the base revision.
They are `TestBoardToolResults` and `TestRepositoryToolSchemas`.
They are outside this assignment.

Build the two disposable acceptance executables before running Electron.
Set `LGTM_DEBUG_PROGRAMS` when they are in a folder other than `/tmp`.

```sh
go build -o /tmp/lgtm-debug-forwarder ./src/internal/debuglog/cmd/lgtm-log-forwarder
go build -o /tmp/lgtm-debug-collector ./src/server/cmd/lgtm-log-collector
node src/client/electron/debug/desktop-acceptance.mjs
node src/client/electron/debug/launcher-acceptance.mjs
LGTM_ORDINARY_MS=1000 LGTM_DESKTOP_INVALID=1 node src/client/electron/debug/desktop-acceptance.mjs
LGTM_ORDINARY_MS=1000 LGTM_DESKTOP_OUTAGE=1 node src/client/electron/debug/desktop-acceptance.mjs
LGTM_ORDINARY_MS=1000 LGTM_DESKTOP_FAILURE=stall node src/client/electron/debug/desktop-acceptance.mjs
LGTM_ORDINARY_MS=1000 LGTM_DESKTOP_FAILURE=full node src/client/electron/debug/desktop-acceptance.mjs
LGTM_ORDINARY_MS=1000 LGTM_DESKTOP_FAILURE=kill node src/client/electron/debug/desktop-acceptance.mjs
node src/client/electron/debug/removal-acceptance.mjs
```

The `blocked` variant additionally expects a disposable helper at `/tmp/lgtm-debug-blocked-helper`.
Build a tiny Go program whose main function sleeps for two minutes without reading standard input.
Then run the desktop check with `LGTM_DESKTOP_FAILURE=blocked`.
The ordinary thirty-second observation need only run once.
The shorter ordinary observation in the other commands keeps repeated failure checks practical.

Run the wall-clock checks explicitly:

```sh
LGTM_DEBUG_RECOVERY=1 go test ./src/server/internal/diagnostics -run '^TestThirtySecondDurableRecovery$' -count=1 -v -timeout=2m
LGTM_DEBUG_OUTAGE=1 go test ./src/internal/debuglog -run '^TestTenMinuteForwarderOutage$' -count=1 -v -timeout=12m
LGTM_DEBUG_SOAK=1 go test ./src/server/internal/diagnostics -run '^TestThirtyMinuteCollectorChurn$' -count=1 -v -timeout=50m
LGTM_DEBUG_SOAK=1 go test ./src/server/internal/diagnostics -run '^TestThirtyMinuteManySendersChurn$' -count=1 -v -timeout=50m
```

## Measured bounds and platform limits

The ten-minute outage produced 14,400 encoded fragments from 157,286,400 source bytes.
The maximum queue size was 8,388,607 encoded bytes.
The final 742 acknowledged fragments and 13,658 capacity-discarded fragments account for all production.
The discarded encoded bytes were 154,413,305.
The acknowledged encoded bytes were 8,387,359.
The pending count reached zero after recovery.

The conservative collector allocation inventory is 15,990,784 bytes.
It includes the fixed duplicate array, index-growth allowance, eight bounded request slots, sixteen connection allowances, and maintenance slices.
It is an allocation inventory rather than a runtime heap measurement.
The churn tests separately sample garbage-collected live heap and resident memory.
The collector retains no open-file cache.

The one-sender churn run lasted 30 minutes and collected 1,800 one-second samples.
Its maxima were 256 process entries, 32 ranges per entry, and 3,670,016 duplicate-state bytes.
Its maximum garbage-collected live heap was 5,376,576 bytes.
Its maximum resident memory was 25,808,896 bytes.
Its maximum tracked disk usage was 62,884,600 bytes.

The sixteen-sender run lasted 41 minutes and 34 seconds.
It collected 2,494 one-second samples across 64 sessions.
Its maxima were 4,096 process entries, 32 ranges per entry, and 3,670,016 duplicate-state bytes.
Its maximum garbage-collected live heap was 8,065,456 bytes.
Its maximum resident memory was 31,932,416 bytes.
Its maximum tracked disk usage was 1,686,496,315 bytes.

The first multi-sender run exceeded its forty-five-minute test timeout.
The implementation now expires the full duplicate table before admitting a new process rather than rescanning it for each fragment of an existing process.
The replacement tests retain the required thirty-minute production schedule.

The desktop exercises use headless Electron 45.4.1 on Linux.
The frontend type check and production build pass.
The build reports its existing large-chunk warning.
The helper also cross-builds for macOS on Apple silicon.
A native Mac execution was not available in this environment.
A separate disposable-copy smoke test ran `npm run start-debug` with the printed destination and pin.
It provisioned the credential through standard input, built the helper, and verified both collected component messages.
That test used a wrapper to add headless Electron switches.
It disabled version-control stamping only for its non-Git copy.
The receiving-machine and Mac launch commands are documented in the temporary section of `src/client/electron/README.md`.

## Input age survives the private pipe

The desktop timestamps each message before input admission.
The helper rejects input older than sixty seconds.
It subtracts input age from the remaining fragment retention time.
A stalled cookie-screening setup expires its bounded early buffer with counted loss.

The source timestamp uses the operating system's monotonic clock.
Linux uses `CLOCK_MONOTONIC`.
The pinned Electron uses libuv 1.52.1.
Its macOS high-resolution clock uses the continuous Mach clock, which corresponds to `CLOCK_MONOTONIC_RAW`.
This avoids comparing unrelated process-relative clocks or trusting an adjustable wall clock for pipe age.
The clock choice follows the [libuv implementation](https://github.com/libuv/libuv/blob/v1.51.0/src/unix/darwin.c) and the [macOS clock documentation](https://keith.github.io/xcode-man-pages/clock_gettime.3.html).
