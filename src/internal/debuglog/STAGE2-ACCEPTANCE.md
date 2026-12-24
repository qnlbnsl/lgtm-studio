# Stage 2 process source acceptance evidence

These checks use disposable listeners, directories, credentials, and PostgreSQL containers.
The implementation date is 2026-12-09.
The development desktop and the external processes share one explicitly supplied session identifier.
The attachment behavior is the same in all deployment modes.
This tooling does not supervise a packaged installation.

## The source coverage matrix

`TestProcessCollectorCoverageAndFullOutput` sends each component into one real Transport Layer Security (TLS) collector session.
It reassembles each component file and compares the complete screened text.
The messages exceed 96 kibibytes and contain Unicode characters, newlines, and escaped secret spellings.
Every encoded fragment is at most 16 kibibytes.
The command integration tests separately exercise the product attachment calls.

| Source | Attachment | Collector component | Evidence |
|---|---|---|---|
| Desktop main output. | The existing per-launch desktop flag. | `desktop`. | The existing desktop tests and the shared-session parser regression. |
| Website output and errors. | The existing desktop renderer capture. | `renderer`. | The existing website debug tests and the collector matrix. |
| Server normal output and startup diagnostics. | The command's removable writers and default structured logger attachment. | `server`. | `TestServerDebugMirrorsFullNormalOutputAndMasksConfiguredSecrets`. |
| Client normal output. | The foreground client's removable writer installation. | `client`. | The command configuration tests and the collector matrix. |
| Captured harness adapter reports. | Accepted runner and keeper reports observed by the client. | `adapter`. | `TestClientDebugCapturedReportsReachSharedSession` and `TestTemporaryDebugOutputRetainsAgentTextAndIdentity`. |
| Captured agent and tool text. | The text fields of those accepted reports. | `agent`. | The same command test, the runner observer test, and the interleaved-source test. |
| Existing keeper diagnostics. | An explicit follower of the existing keeper log. | `adapter`. | The labelled stream mapping and the external capture command. |
| Existing database output. | An explicit Compose log stream attachment. | `database`. | The collector matrix and `TestExplicitExistingSourceCaptureScreensSplitInput`. |
| Existing vault output. | An explicit Compose log stream attachment. | `vault`. | The collector matrix and the same bounded stream producer. |
| Existing editor output. | An explicit Compose log stream attachment. | `editor`. | The collector matrix and the same bounded stream producer. |

Captured reports retain their existing payloads up to the per-input output limit.
Oversized logical messages are screened before their text is truncated to 262,144 bytes with a marker.
The observer does not recover bytes that the existing harness integration already discards.
In particular, an adapter's discarded standard error does not become a newly captured source.
An existing keeper continues its ordinary lifecycle when the foreground client exits.
A foreground client that reconnects to an existing keeper observes its accepted output reports.
A separate capture command is required for that keeper's existing diagnostic file.
The full keeper file can contain several starts.
A shared file keeps its original structured start identifiers rather than receiving a misleading single-agent label.

## The producer acceptance checks

| Boundary | Evidence |
|---|---|
| Shipping starts off. | The server installation returns its original writers without reading secret settings when disabled. The client test supplies invalid supporting debug variables without a destination and still installs no observer. Private client helper roles do not attach. The desktop retains its ordinary-launch tests. |
| One explicit session spans components. | The collector matrix reads all nine component files under one session directory. The desktop parser accepts an explicit session identifier. The server and client parse identical launch flags and environment names. |
| Full ordinary messages survive. | The source matrix, server writer test, client report test, and capture command test compare complete output. The stream test crosses a 128-kibibyte input boundary with a secret. |
| Shared screening precedes encoded shipping. | The source tests inspect encoded queue entries. They cover escaped secret spellings, split chunks, structured JSON escaping, late secret registration, and interleaved agents. The server registers configured website, database, and vault credentials. The client snapshots its existing registered secret set. |
| Screening never refreshes credentials on the observer path. | `TestDebugSecretsNeverRefreshOrWait` fails if the observer invokes the refresh callback or waits for the registration lock. `TestDebugObserverRetainsReportDuringSecretContention` verifies that the worker retries a busy snapshot without losing the report. `TestProcessUnavailableSnapshotCountsLossAtShutdown` verifies a counted loss if the snapshot never becomes available. |
| The collector cannot stall logging. | `TestProcessLargeRegistryDoesNotDelayCaller` admits a 128-kibibyte write, report, and formatted log with 2,000 registered secrets in under five milliseconds each. Masking and encoding run in the worker. `TestProcessAdmissionDoesNotWaitForForwarder` also protects direct forwarder admission. The stalled-collector test measures the duration of each normal log call while filling the queue. |
| Retained state stays bounded. | A process producer retains at most 8,388,608 bytes across its raw and encoded queues. Each queue receives half of that allowance. The raw half includes the entry being processed and holds at most 256 waiting entries. The stalled-worker test observes both queues at once. Server records are formatted on the caller with the standard structured logger. The capture handler clips native string values before formatting. The capture writer retains at most 311,296 formatted bytes from a record. The extra 49,152 bytes cover the longest escaped secret accepted by the registry. The worker masks that prefix before applying the 262,144-byte output limit. The raw queue retains no structured attributes or handler. The source and process tables each have 256 fixed entries. Matcher suffixes share a 64-kibibyte cap and clone retained suffixes so a small suffix cannot retain a large raw input allocation. |
| Loss remains visible. | Admission contention, capacity eviction, age expiry, and shutdown use cumulative counters. A periodic and recovery summary ships those counters outside the ordinary component files. The pre-existing prolonged-outage and reconciliation tests remain part of the debug suite. |
| A wrong collector pin sends no payload. | `TestProcessWrongPinNeverSendsPayload` counts zero authenticated requests. The existing destination and transport tests continue to cover private destinations, redirects, and proxy bypass. |
| Graceful shutdown remains bounded. | The stalled-collector test cancels the active request and requires shipping shutdown within 1.9 seconds. `TestProcessShutdownInterruptsExpensiveMasking` verifies that cancellation also interrupts expensive background screening. The producer uses one shared 1.5-second drain and final-send deadline. |
| Compose attachment is explicit. | Rendering the ordinary Compose configuration produces no debug environment. Rendering the temporary override passes the shared session and mounts one private credential read-only, with automatic host-path creation disabled. |
| Product code remains removable. | `process-removal-acceptance.py` removes the attachment modules, option fields, installation calls, and observation calls in a disposable copy. It then builds the server and client for Linux and Apple silicon without copying the debug package. |

The longest observed log-call duration in the final focused stalled-collector race run was about 7.7 milliseconds.
That check's limit is 250 milliseconds.
The queue byte limit remains exact even when record sizes differ between runs.

## The server sweep has four unrelated fixture failures

The full server sweep ran 1,359 tests across 47 packages with the race detector.
Four top-level tests failed during project creation with `failed_precondition`.
They are `TestLimitsProjectStart`, `TestLimitsAgentTurn`, `TestLimitsAgentStopAndSweep`, and `TestServerLinkRevisionThreeFeedBudget`.
They fail together when run without the other packages too.
All four failures were also reproduced in a disposable, unchanged copy of baseline revision `d71bd898` with a separate PostgreSQL container.
The server command suite, including the debug integration checks, passes.
Issue 2146 records these failures and the next investigation.

## Reproduce the checks

Run these commands from the repository root:

```sh
go test -race ./src/internal/debuglog/... ./src/server/internal/diagnostics ./src/internal/screening/... -count=1
go test -race ./src/runner/cmd/lgtm-runner ./src/runner/internal/app ./src/runner/internal/link ./src/runner/runnertest -count=1
scripts/go-test-pool.sh -p 8 -race ./src/runner/internal/agents
deploy/test/with-postgres.sh -- scripts/go-test-pool.sh -p 8 -race ./src/server/...
node --test --test-isolation=none src/client/electron/debug/electron.test.mjs src/client/electron/debug/frontend.test.mjs
python3 src/internal/debuglog/process-removal-acceptance.py
node scripts/check-private.mjs
git diff --check origin/dev
```

The deployment instructions describe the server container credential's required identity and permissions.
The ordinary Compose configuration must also be rendered without the temporary override.
The temporary Compose configuration must be rendered with explicit synthetic settings.
Neither configuration check starts a service.
The server-image allow-list regression also checks that both the screening and debug source directories reach the image build context.
The server and client also compile from a disposable copy containing only the image's allow-listed files.
The full container-image build was not repeated.

These checks do not replace a coordinated desktop session on the Mac against an existing test stack.
No existing stack or client service was changed for this assignment.
The stage 1 thirty-minute collector churn and ten-minute outage runs were not repeated here.
Their short regression tests remain in the touched debug suite.
