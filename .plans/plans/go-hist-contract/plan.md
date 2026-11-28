---
topic: go-hist-contract
status: done
tier: M
created: 2026-11-28
updated: 2026-11-28
epic: go-rewrite
---

# The contract for reconciling machine history

## Overview

A machine sends two more numbers when it connects so either side can recover from an older copy of its history. The server returns the agreed replay mark in its existing reply. The contract also says which commands the server settles during a reset.

The website gains a list of recent reset failures so a person can ask for the same action again. The old warning field stays through the intermediate builds.

## Key decisions

The existing reply tells the machine whether to replay retained events, start above the server’s mark, or reconnect after a low reply. The client checks retained history before deleting it. After a reset the server waits for a client frame before it hands over queued work other than SetState.

The owner decided on 2026-11-28 to amend revision 2 in place. The gate uses the exact reviewed amendment as its base. A comparison with the previous base shows the intended change.

Full log → `decisions.md`

## Workstreams

### The link agrees on where replay resumes

The contract defines admission, replay, and settlement. Tests check the text, wire fields and frozen record. The size limit covers the message on the wire and after decompression.

### The website receives failures it can show again

The machine record identifies each failed scan or restart and when it failed. Tests read the list in initial and later machine updates. Both sample modes check the empty list.

## Rollout order

1. Prepare the link and website contract additions. Generate from the combined sources and review the frozen record.
2. Prove the Contract boundary against the exact amendment commit. Move the shared base when that commit lands.
3. The Website retirement item removes the old paired expectations and warning-column reads, and fixes scripted Hello numbers. The Client lands next, then the Server. They can build concurrently in their own folders.
4. The Website builds the status and bell, then the paired H1 through H8 proofs. Its final item reserves field 19 and its name.

---
<!-- ⛔ implementation details and gate evidence below; owner overview is complete -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

**Workstream 1. The link agrees on where replay resumes**

This item defines the history comparison after authentication and freezes the revised link.

**Done when:**

| # | Criterion | Observed by (test id / command / on-device step) |
|---|---|---|
| 1 | Hello carries the two unsigned counters at tags 6 and 7. The existing Welcome fields, proof text and command outcome values retain their exact shape. | `TestOpenMatchesItsDescription`, `TestHelloHistoryNumbersOnWire`, `TestProofExamplesHoldTogether`, and `TestCommandsMatchItsDescription`. |
| 2 | The text places number checks after verified Proof and states comparison, readiness, replay, staged outcomes, handoff, folder settlement, and the first-frame rule. | `TestRevisionTwoLinkRulesAreWritten`, `TestWelcomeHistoryReconciliationIsWritten`, `TestHandshakeOrderIsWritten`, and `TestLinkCodesAreWritten`. |
| 3 | The 65,536-byte limit covers the complete message wrapper both on the wire and after decompression. The separate Command and Event budget stays at 49,152 bytes. | `TestRevisionTwoLinkRulesAreWritten` and `TestFolderWireBudgets`. |
| 4 | The amended record matches the link sources at revision 2, preserves revision 1 and still catches a change against the selected base. | `TestLinkIsFrozenAtItsRevision`, `TestLinkFreezeAppendIsDocumented`, and `TestLinkFreezeAppendAgainstPriorBaseline`. The old-base check and the amendment-base check give the distinct results specified in rollout step 2. |

**Tasks:**

| # | Task | Anchor (file + symbol; line optional) |
|---|---|---|
| 1.1 | Write the descriptor fixture and link tests first. Use the existing test files listed below. | `src/contracts/testdata/golden/open.txt`, `message lgtm.link.v1.Hello`. `src/contracts/open_test.go`, `TestOpenMatchesItsDescription`. `src/contracts/envelopes_test.go`, `wireUint`. `src/contracts/rules_test.go`, `TestRevisionTwoLinkRulesAreWritten`. `src/contracts/review_a_test.go`, `TestWelcomeMarkIsCheckedBeforeChangingSavedHistory`. |
| 1.2 | Add the fields and replace the link comments in the tables below. | `src/contracts/proto/lgtm/link/v1/link.proto`, `LinkService.Open`, `Hello`, and `Welcome`. `src/contracts/proto/lgtm/link/v1/events.proto`, the event-order header and `Event.number`. `src/contracts/proto/lgtm/link/v1/commands.proto`, the command life header, `CommandResult.last_event_number`, and `CommandOutcome`. |
| 1.3 | Write the freeze tests first, then document the one amendment and recalculate the affected source hashes. | `src/contracts/freeze_test.go`, `TestLinkIsFrozenAtItsRevision`, `TestLinkFreezeAppendIsDocumented`, and `TestLinkFreezeAppendAgainstPriorBaseline`. `src/contracts/README.md`, Rules. `src/contracts/testdata/link-frozen.json`, revision 2. Read `scripts/check-go.sh`, the `link_base` branch. |
| 1.4 | Regenerate the link outputs in the exact file list below. | `src/contracts/buf.gen.yaml`, `plugins`. `src/contracts/package.json`, `generate` and `check`. The existing files are anchored in `scouting.md`. |

**Files and dependencies.** Change the three link sources, `src/contracts/testdata/golden/open.txt`, `src/contracts/envelopes_test.go`, `src/contracts/rules_test.go`, `src/contracts/review_a_test.go`, `src/contracts/freeze_test.go`, `src/contracts/README.md`, and `src/contracts/testdata/link-frozen.json`. Generate `src/contracts/gen/go/lgtm/link/v1/commands.pb.go`, `events.pb.go`, `link.pb.go`, and `linkv1connect/link.connect.go` in that Go directory. Generate `commands_pb.d.ts`, `commands_pb.js`, `events_pb.d.ts`, `events_pb.js`, `link_pb.d.ts`, and `link_pb.js` in `src/contracts/gen/lgtm/link/v1/`. This item has no dependency on item 2. Use separate working copies for parallel generation because the generator visits both packages. Run a clean generation on the combined candidate.

**Tests written first and existing test changes.**

| File | Test | First failing observation or change |
|---|---|---|
| `src/contracts/open_test.go` and `src/contracts/testdata/golden/open.txt` | `TestOpenMatchesItsDescription` | Add only Hello fields 6 and 7 to the fixture. The test body stays in place and fails against the old descriptor. The Welcome block in the fixture keeps the same fields. |
| `src/contracts/envelopes_test.go` | New `TestHelloHistoryNumbersOnWire` | Decode literal varints at tags 5, 6 and 7 as (2^63, 2^63 − 1, 2^63 − 1). Verify singular unsigned 64-bit descriptors, binary round trip, and zero defaults with first set to 1. Use reflection as in `TestRevisionOnePayloadsDecodeUnderRevisionTwo` to show missing fields before generation. |
| `src/contracts/rules_test.go` | `TestRevisionTwoLinkRulesAreWritten` | Replace the unseen-run fence and history-refusal assertions with the signed admission order, the three comparisons in the admitting write, the reset for each old history refusal, and the same-admission raise exception. Assert the bound on Welcome. In the package header and the Open comment, independently require both measurements of the outer wrapper. Replace the old replay paragraph assertions with the separate Welcome test below. Assert staged settlement on raise and reset, durable handoff before send, the first-frame rule on both sides, the SetState exception, folder settlement, and the server-only outcome without an enum value. Keep the unrelated readiness, event, result and size assertions. |
| `src/contracts/review_a_test.go` | Replace `TestWelcomeMarkIsCheckedBeforeChangingSavedHistory` with `TestWelcomeHistoryReconciliationIsWritten`. | Read the event-order header and assert three distinct cases, including both inclusive endpoints for ordinary replay. Assert discard and advance in one write for a high mark, redial for a low mark, empty start for a missing file with intact credentials, and the existing log and exit status for each unreadable or damaged history case. Assert replay-equivalent validation before deleting retained rows on adoption, with the file unchanged if a row fails. Assert that an approved, usable Welcome prompts fresh reports when numbers remain. |
| `src/contracts/freeze_test.go` | `TestLinkIsFrozenAtItsRevision` | Keep the assertions. Update the mismatch diagnostic for the reviewed record. Changed text with old digests fails. |
| `src/contracts/freeze_test.go` | `TestLinkFreezeAppendIsDocumented` | Require the dated exception, exact reviewed amendment base, and pointer update timing alongside ordinary append rules. |
| `src/contracts/freeze_test.go` | `TestLinkFreezeAppendAgainstPriorBaseline` | In the scratch repository commit the approved revision 2 rewrite. The previous base rejects it. The amended commit accepts a later candidate with the same history. Keep revision 1 alteration and movement, trailing separator, and append cases. |

`TestHandshakeOrderIsWritten`, `TestLatestRunIsReadyAtAdmissionAndCallsBackOnlyOnce`, `TestReadinessCallbackRunsInTheReadinessTransaction`, and `TestAdmissionReadinessIncludesReconnectAfterRestart` keep their assertions. Keep the six exact status lines, the inclusive readiness threshold, and its callback. `TestLinkNumbersAreWritten` still pins limits and times. `TestRevisionOnePayloadsDecodeUnderRevisionTwo` keeps its existing assertions. The manifest table below names the frozen inputs.

**Hello values and check order.** Let `M = 2^63 − 1`. Events are numbered 1 through M. The client captures `first_event_number` (field 5, 1 through M + 1) before its first append in a process. It repeats that boundary with the same version 7 universally unique identifier across redials. On each attempt the client takes one durable snapshot for `acknowledged_event_number` (field 6, retained floor minus one) and `last_event_number` (field 7, next minus one). Both are in [0, M]. Two omitted counters decode as zero and mean empty history. Fresh history sends (1, 0, 0) in first, acknowledged, last order. An empty queue can still have nonzero counters after acknowledgement or adoption.

Validate the ranges in unsigned arithmetic. After checking first is at least one, require `first − 1 ≤ last` and `acknowledged ≤ last`. Both equalities are legal. Only the marks and first minus one may be converted to signed storage. M + 1 is a legal exhausted boundary and next number. The client checks the Welcome range before adding one or changing history (critic-r1 8).

Keep the opening frame, machine identifier and nonce checks before Challenge. Keep lookup, revision, and Proof checks in their existing order. After verified Proof, take the machine lock and recheck that the machine exists. Validate the run identifier and the three numbers in that write. Keep supersession and the exact saved boundary check for a known run. Malformed fields or an ineligible run identity or pair use the existing retryable `invalid_argument` and leave the incumbent and ledger intact. A history mismatch in a valid admission follows the reset rule below. Keep `src/contracts/testdata/link-codes.json` and the signed proof text.

**Wire choice.** The client writes the two new `linkv1.Hello` fields. The server reads them after Proof. Go exposes `AcknowledgedEventNumber uint64` and `LastEventNumber uint64` with the corresponding `GetAcknowledgedEventNumber() uint64` and `GetLastEventNumber() uint64` methods. The server writes the admitted durable mark in the existing `Welcome.last_event_number` at field 3. The client reads it against the two counters from that attempt and coordinates any other history writer through application of Welcome.

**Exact link text edits.** The line numbers refer to the pre-build tree.

| Source and lines | Replacement |
|---|---|
| `events.proto:3–4, 8–10` | Number ordinary appends consecutively and apply each event at most once. The client keeps events until acknowledged or covered by a reconciled Welcome. During replay the server writes the machine's mark with the event effects and result settlements. Admission can also advance that mark under the rules in `link.proto`. |
| `events.proto:11–14, 36–44, 61–62` | Welcome.last_event_number is the durable replay mark. From acknowledged through last, inclusive, validate the needed retained rows, forget the covered prefix, and replay the suffix. Above last, validate retained rows as a replay would before deleting them and setting next to mark plus one in one write. A bad row leaves the file unchanged and stops the client as today. Below acknowledged, end the stream and dial again without applying the mark. Define the retained floor as the first retained number or next if the queue is empty. Create missing history empty when the key and identity are intact. Preserve the present log and exit status for each unreadable or damaged history case. Remove the restore-or-enroll remedy and the rollback exclusion. On an approved, usable Welcome or approval by SetState, send new Facts and HarnessesFound under the next available numbers. Keep the Event range and note that reconciliation can move next forward. Keep one outbox per machine identifier. |
| `events.proto:21–29, 83` and `link.proto:63–66, 280` | Keep the exact invalid-number clause at events lines 21–22 and the cumulative repeat acknowledgement at lines 24–25, including at exhaustion. Say that every valid number is a repeat at the maximum durable mark. An event gap still ends the stream with `failed_precondition` and `event_gap` with no acknowledgement. After redial, replay a retained suffix above the mark of a Welcome the client can apply. Both acknowledgement comments say it is cumulative through the durable replay mark (critic-r1 5, logic-r1 5, critic-r1 9, logic-r1 9). |
| `link.proto:18–21, 162–163, 298–300` | State the three Hello ranges and their relations. Explain the immutable boundary and snapshot and keep the CommandResult watermark range. The complete Protocol Buffers message, including its outer wrapper, is limited to 65,536 bytes on the wire and to 65,536 bytes after decompression. Transport framing is outside both measurements. |
| `link.proto:112–114, 124–131` | Keep the phrase `Then it decides in this order`, the six exact status lines at 115–120, and the Hello deadline at 126–127. Clarify that the opening frame, machine identifier and nonce determine whether to send Challenge before lookup and revision. Defer the run identifier and counters until verified Proof inside the admitting write. Replace history refusal with the existing `invalid_argument` for malformed fields and ineligible run identities or pairs (critic-r1 5, logic-r1 5). |
| `link.proto:134–139` | Keep the known-run rules and the later successful admission at a tie. In the admitting write, first raise the mark to the acknowledged number if the server is behind, and settle covered results with their outcomes. Then apply the admission rule below. A reset keeps the mark and settles commands and folder operations in that write. Otherwise use ordinary replay. Save the run and its boundary together. Drop an earlier run's pending boundary on reset. Keep the readiness test, transaction callback, and send gate at 140–146. Log a server advance once with the machine and old and new marks. Log a client reset once with the machine, mark and last number. |
| `link.proto:153–154, 330–331` | Welcome contains the durable mark from the committing admission. It includes the incumbent's preceding event writes and any advance made in admission. Zero means the mark has never advanced. The mark is in [0, M]. Refer to `events.proto` for client handling. |
| `commands.proto:6–11, 18` | Keep retry under the existing attempt rules and retain the exact 23-hour resend cap, hourly sweep timing, and SetState expiry exception. The sweep applies to pending commands without a result (logic-r1 9). Keep ordinary staged-result and folder precedence text at 12–17 and ordinary removal at 18. Add the reset rules below after the ordinary rules (critic-r1 5, logic-r1 5). |
| `commands.proto:19–26, 72–74, 82–83, 93, 97–99` | Keep the stored receipt and exact 24-hour margin wording. Ignore late results for a command settled as `history_restored`. A repeated result keeps its recorded watermark. A new receipt records the durable high-water, including an adopted mark. For a revision 2 receipt, empty history at high-water zero can use zero. An empty retained queue can have a nonzero high-water. Preserve the earlier-process rule for interruptions and the existing revision 1 receipt rule and metadata fault. Add `history_restored` to the server-only outcomes with `timed_out` and `removed`. The server writes and reads this ledger outcome. The client keeps sending the existing `CommandOutcome` values (critic-r1 9, logic-r1 9). |

**Admission comparison shared with the Server.** The client is behind, and the server resets, when the client's last number is below the mark, below the number of a waiting result, or below the boundary of an earlier pending run minus one. The same holds when a run that is new to the server starts at or below one of those numbers, except that a start at or below a mark raised in this same admission is simply ready. Every place where the built admission refuses a run for its numbers becomes a reset. The history comparison applies after run identity and the fixed boundary of a known run pass validation. The admitted run still waits for its own replay boundary if the mark is below it (ruling 8, H13).

**Reset and command handoff.** A pending command counts as handed over from the server's durable decision to send any attempt, committed before transport send. A prepared attempt alone does not qualify. The Server writes one durable fact and reads it at reset. A later attempt preserves that fact. A waiting result settles with its own outcome. A handed-over command without a result ends as `history_restored` and is never sent again. SetState stays eligible under its standing rules. An untouched command stays queued in order (critic-r1 2, logic-r1 1).

An open folder look with a missing report fails only if its command was handed over or its waiting result is settled at reset. Its staged command result keeps its recorded outcome. A look resolved by its applied report stays resolved. An untouched look and its open operation stay pending and are sent (critic-r1 6, logic-r1 3).

After a reset the server sends that stream no command other than SetState before it has received one frame from the client after the Welcome. The client sends no frame after a Welcome before it has saved what the Welcome asks of its history. Keep ordinary run readiness. The server keeps the first-frame wait in the stream. There is no new field or message. Repeating a reset after a lost Welcome causes no additional failures (critic-r1 1, logic-r1 2).

**Design artifact.** The history design dated 2026-11-28, sections on the number comparison, the two sides’ admitting writes, and contract text.

**Risks:**

| Risk | Severity | Mitigation |
|---|---|---|
| The server acts on a counter before it verifies Proof, overflows a mark, or resets a superseded run. | High | Write the validation sequence and bounds beside Open. The server owns the signed admission proofs. |
| A client reuses covered numbers or a command handed over before a reset is sent twice. | High | Document the three Welcome cases and the transacted reset. The paired proofs observe both event numbers and command identifiers. |
| A refreshed baseline hides a different historical change. | High | Require the in-place line diff against the old base before approval. Run the unchanged gate against the reviewed amendment commit after approval. |

**Risky mutations.** Run each mutation separately. Move comparison before Proof, compare first in place of last, refuse a staged or pending mismatch, exclude the lower Welcome endpoint, remove the SetState exception, omit either side of the first-frame wait, or omit either size measurement. The matching text test must fail. Move either Hello tag. The fixture and wire test must fail after generation. Change or move revision 1. Review must reject it even if a later gate uses the candidate as its base. Change the accepted revision 2 line or a frozen source comment. The line or digest check must fail.

**Verify:** Run `go test ./src/contracts` and the history gate below. The freeze test uses a scratch Git fixture. No device is required.

**Rollout detail for steps 1 and 2.** After the tests are written, run `pnpm --filter @lgtm/api generate` with the pinned generators and Go 1.26 or newer. Recompute the Secure Hash Algorithm 256-bit digests from the final bytes of the three edited link sources. Replace only their digests on line 3 of `src/contracts/testdata/link-frozen.json`. Keep revision 1, the leading comma, source order, and the folders digest. Record the dated exception in the README beside the ordinary append rule. Use amendment `699ce488` as the precedent.

Read `old_base` from `.foundry/go-rewrite/link-base.txt` and check ancestry with `git merge-base --is-ancestor "$old_base" HEAD`. Require exactly three digest changes in `git diff "$old_base" -- src/contracts/testdata/link-frozen.json` and a byte-identical revision 1 line. After the contract tests pass, run `deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$old_base" bash scripts/check-go.sh`. Expect the frozen-record rejection from the unchanged script.

Commit the link changes, tests, generated files and amended record together. Set `amendment_commit` to the full hash of the reviewed commit introducing the revised line. On the clean integrated Contract candidate, run `git merge-base --is-ancestor "$amendment_commit" HEAD`, `pnpm --filter @lgtm/api check`, `go build ./...`, and `deploy/test/with-postgres.sh -- env LGTM_LINK_BASE="$amendment_commit" bash scripts/check-go.sh`. Require exit 0 for each. Confirm both approved lines with `git show "$amendment_commit:src/contracts/testdata/link-frozen.json"`. If integration rewrites the commit, select the exact integrated commit that introduced the line and rerun the checks.

When Contract lands, the orchestrator updates `LGTM_LINK_BASE` in `.foundry/go-rewrite/link-base.txt` before Website retirement. Update the release instructions in `deploy/README.md` and the `S4_CONTRACT_COMMIT` example in `deploy/test/README.md`.

**Post-build checks.** These observations belong to the implementers named below.

| Owner and scenario | Expected result |
|---|---|
| Server, H9 and H13. Send signed Hello messages with zero first, first above M + 1, either mark above M, either contradictory relation, and the legal exhausted triple (M + 1, M, M). Also present the same bad numbers with an unknown machine, wrong revision, or bad Proof. Exercise both branches of H13 and the same-admission raise exception. | Invalid triples on verified streams get retryable `invalid_argument` without changing the incumbent, mark, or ledger. Earlier handshake failures take precedence. The exhausted triple passes number validation, and valid restored histories reset and admit as specified (critic-r1 8). |
| Server and Website, H3 through H5 and H8. Reset after a handed-over attempt and a later preparation, and include a command only ever prepared. Include a queued look, an open look with no report and a staged result, and a resolved look. Drop Welcome after the server's send returns successfully and redial with the same counters. | Prior handoff survives reassignment. Untouched work stays queued. Staged outcomes and resolved looks stay recorded. The open look without its report fails as scoped above. The reset stream hands over no ordinary command before the first client frame and the reconnect preserves one failure. |
| Client, H1, H7 and H10. Interrupt adoption, deliver a mark above M, try adoption with a damaged retained row, and test an append that overlaps the handshake. Test a valid Welcome at M with no fresh event number remaining (logic-r1 8). | Adoption leaves either the complete prior state or the complete adopted state. A malformed mark or damaged row changes no history. The snapshot and write serialize with appends. Receipts and credentials survive. At M the client never wraps or emits an out-of-range Event and reaches the existing local sequence-exhaustion stop without a retry loop. New standing, diagnostic, or recovery policy at exhaustion is outside this design. |

**Workstream 2. The website receives failures it can show again**

The existing machine record carries the failed-request list in both watch arms.

**Done when:**

| # | Criterion | Observed by (test id / command / on-device step) |
|---|---|---|
| 1 | Field 20 is repeated and contains the command identifier, kind and failure timestamp. The enumeration numbers and field 19 match the build boundary. | `TestClientFailedRequestsAreAdditive`. |
| 2 | Snapshot and saved updates encode and decode both request kinds with the same identifiers and timestamps. The default record has no failed requests. | `TestClientFailedRequestsAreAdditive` and `TestClientFailedRequestsKeepTheirWatchJSONNames`. The additive test also pins the server projection rules. |
| 3 | Both sample routes still show their machines and accept sample actions using the regenerated schema. | The two browser cases ending in `keeps sign-in, sample work and simulation`, selected together by the command below. |

**Tasks:**

| # | Task | Anchor (file + symbol; line optional) |
|---|---|---|
| 2.1 | Add descriptor, binary and JavaScript Object Notation (JSON) checks for the new list in one file. Keep both existing field-19 tests passing. | `src/contracts/service_discovery_test.go`, `TestClientHistoryRecoveryIsAdditive`, `requireWebsiteFields` and the `all` and `saved` fixtures. `src/contracts/review_a_test.go`, `TestClientRecoveryFlagKeepsItsWatchJSONName` (read only for this item). |
| 2.2 | Add the field, message and enum. Document when an entry appears or leaves on WatchClients. | `src/contracts/proto/lgtm/v1/clients.proto`, `Client` and `ClientService.WatchClients`. |
| 2.3 | Generate the website outputs. Check the two sample routes without creating sample failures. | `src/contracts/buf.gen.yaml`, `plugins`. `src/mock-server/src/sample.ts`, `sampleClients` and `sampleJoiner`. `src/frontend/src/server/api.ts`, `openServer`. `src/mock-server/src/serve.ts`, `engine`. `src/frontend/e2e/repository-discovery.spec.ts`, the loop over sample modes. |

**Files and dependencies.** Change `src/contracts/proto/lgtm/v1/clients.proto` and `src/contracts/service_discovery_test.go`. Generate `src/contracts/gen/go/lgtm/v1/clients.pb.go`, `src/contracts/gen/go/lgtm/v1/lgtmv1connect/clients.connect.go`, `src/contracts/gen/lgtm/v1/clients_pb.d.ts`, and `src/contracts/gen/lgtm/v1/clients_pb.js`. The Go Connect client and handler interfaces both inherit the new WatchClients comment (critic-r1 4, logic-r1 6). Item 1 owns the edits in `review_a_test.go`. Separate output sets let the items build independently in separate copies with deterministic regeneration on the integrated candidate (critic-r1 3). This item has no risky ordering or authentication change.

**Tests written first and existing test changes.**

| File | Test | First failing observation or change |
|---|---|---|
| `src/contracts/service_discovery_test.go` | New `TestClientFailedRequestsAreAdditive`. | Check the field 20 shape, entry tags and types, and enumeration numbers. Verify a scan and a restart with distinct identifiers and timestamps through binary round trips in `all.clients` and `saved`. A default Client has an empty list. Include a temporary assertion that tag 19 is the singular warning boolean. Assert the comments require a person-requested command settled as `history_restored`, a server-derived entry, ten-minute expiry, a same-kind command stored after the failure, and removal (critic-r1 7, logic-r1 4). |
| `src/contracts/service_discovery_test.go` | New `TestClientFailedRequestsKeepTheirWatchJSONNames`. | Assert that both watch arms carry `failedRequests`, `id`, `kind`, and `failedAt`. Check the scan and restart kind labels and timestamp strings. Decode the JSON and compare both entries. Use the same watch fixture shape as the binary test (critic-r1 3). |
| `src/contracts/service_discovery_test.go` | `TestClientHistoryRecoveryIsAdditive`, including `all` and `saved`. | Add only field 20 to the expected full field list so `requireWebsiteFields` keeps passing once the field exists. Keep the existing field-19 round-trip and comment assertions through this build (ruling 1). |

`TestClientRecoveryFlagKeepsItsWatchJSONName` keeps passing with its existing body. Before implementation, a missing field makes the new descriptor tests red. A compiler error caused by a new named member is also expected red. Record the diagnostic when that is the first failure (ruling 15).

**Frozen test and fixture inputs.** The listed changes supersede these historical checksums for this build (critic-r1 3).

| Test file or fixture | Historical manifest | Approved change and reason |
|---|---|---|
| `src/contracts/testdata/golden/open.txt` | `frozen-s0-a.sha256:15` and `frozen-s0-b.sha256:11`. | Add Hello fields to the fixture for `TestOpenMatchesItsDescription`. |
| `src/contracts/envelopes_test.go` | `frozen-s0-a.sha256:8`, `frozen-s0-b.sha256:4` and `frozen-s4contract-a.sha256:1`. | Add `TestHelloHistoryNumbersOnWire` for the new tags. |
| `src/contracts/rules_test.go` | `frozen-s0-freeze.sha256:2` and `frozen-s4contract-a.sha256:4`. | Update `TestRevisionTwoLinkRulesAreWritten` for history reconciliation and both size limits. Keep existing nonconflicting assertions. |
| `src/contracts/review_a_test.go` | `frozen-s4contract-c.sha256:1`. | Replace `TestWelcomeMarkIsCheckedBeforeChangingSavedHistory` with `TestWelcomeHistoryReconciliationIsWritten` because the three Welcome cases supersede high-mark refusal. |
| `src/contracts/freeze_test.go` | `frozen-s0-freeze.sha256:1` and `frozen-s4contract-a.sha256:2`. | Update `TestLinkIsFrozenAtItsRevision`, `TestLinkFreezeAppendIsDocumented`, and `TestLinkFreezeAppendAgainstPriorBaseline` for the reviewed in-place amendment. |
| `src/contracts/service_discovery_test.go` | `frozen-s4contract-a.sha256:7`. | Add the two failed-request tests and the field-20 expectation in `TestClientHistoryRecoveryIsAdditive`. |

**Public names.** Add `repeated FailedClientRequest failed_requests = 20` to `lgtm.v1.Client`. Add `FailedClientRequest` with `string id = 1`, `FailedClientRequestKind kind = 2`, and `google.protobuf.Timestamp failed_at = 3`. Add `FAILED_CLIENT_REQUEST_KIND_UNSPECIFIED = 0`, `FAILED_CLIENT_REQUEST_KIND_SCAN_HARNESSES = 1`, and `FAILED_CLIENT_REQUEST_KIND_RESTART = 2`. The server writes the list on WatchClients from its command records. The website and paired Go tests read it. Go exposes `Client.FailedRequests []*FailedClientRequest` and the entry fields `Id string`, `Kind FailedClientRequestKind`, and `FailedAt *timestamppb.Timestamp` with their generated getters. TypeScript exposes `Client.failedRequests`, `FailedClientRequest.failedAt`, and `FailedClientRequestKind.SCAN_HARNESSES` and `RESTART`.

In the `failed_requests` and WatchClients comments, say that entries come from person-requested scans and restarts that ended as `history_restored`. Each entry carries the command identifier, its kind and the server's recorded failure time. The server publishes arrival and expiry at ten minutes, and hides the entry earlier when it stores a same-kind command for that machine after the failure. The machine's write order decides equal recorded times. A same-kind command already queued at the failure leaves the entry visible. Machine removal uses the existing removed arm (critic-r1 7, logic-r1 4).

Keep field 19 and its existing comment at the Contract boundary. The Server stops assigning it. The Website's last item reserves tag 19 and the name, regenerates the bindings, removes or replaces both old warning tests, replaces the transitional assertion in the new additive test, and adds the reservation test.

**Post-build checks.** In H12, queue a second scan before a handed-over scan fails on reset and store a third scan after the failure. Exercise equal recorded times. Include an ordinary timeout, a folder look, expiry without a new command, and machine removal. The earlier queued scan leaves the reset failure visible. Only the later same-kind store, expiry or removal clears it. The timeout and folder look do not enter the bell. Each published entry has a command identifier, a supported kind and a valid server failure time (logic-r1 10). Consumer policy for malformed entries outside that producer contract is left out.

**Design artifact.** The history design dated 2026-11-28, section on what leaves and arrives on the website. This work item adds data fields.

**Risks:**

| Risk | Severity | Mitigation |
|---|---|---|
| Early removal of field 19 breaks the intervening build. | Medium | Check the current descriptor and defer the reservation until the last website item. |
| A change of tag or enum value corrupts the list seen by an application. | Medium | Pin field and enum numbers and decode both watch arms. |
| A sample producer stops compiling or omits a needed record. | Medium | Verify both type checks and the two existing browser runs. The shared sample instantiates `ClientSchema`, whose repeated fields start empty. |

**Verify:** Run `go test ./src/contracts`, `pnpm --filter @lgtm/mock-server typecheck`, `pnpm --filter @lgtm/frontend typecheck`, and `pnpm --filter @lgtm/frontend build`. With Chromium installed, run `pnpm exec playwright test --config src/frontend/playwright.config.ts repository-discovery.spec.ts --project desktop -g "(in-page sample|standalone mock) keeps sign-in, sample work and simulation"`. Expect two passing cases. The Website proves the bell.

**Rollout detail for steps 1 and 2.** Reuse the dynamic test fixtures. Run `pnpm --filter @lgtm/api check` on the committed candidate and the sample checks above.

</details>

<details><summary><b>Traceability (gate 4)</b></summary>

Source universe. The history design dated 2026-11-28 supplies the six decisions in row order, the comparison and reset rules, the contract edits, and checks H1 through H13. The assignment supplies five deliverables and the 2026-11-28 rulings on the staged build and review. The foundation design dated 2026-11-25 supplies decisions D1 through D23, rules R1 through R11, and checks C1 through C13. The latter three identifiers number the listed decisions, later-part rules, and first-wave checks respectively.

| Source item | Workstream | Status |
|---|---|---|
| History decisions 1 and 5. Server authority and fresh reports after covered events are dropped. | Workstream 1 | Contract text. The server and client builds perform the writes. |
| History decision 2. Retire the machine warning. | Workstream 1, Workstream 2 | Remove the warning rule from link admission. Retain the field while it is still read. The website build owns its removal. |
| History decision 3. Fail commands handed over to an older state that have no result. | Workstream 1 | Contract text for the reset and its exceptions. |
| History decision 4. A short-lived bell entry can ask again. | Workstream 2 | Data shape and visibility rules. The website owns rendering and actions. |
| History decision 6. Amend link revision 2 in place. | Workstream 1 | Frozen line, tests and reviewed base. |
| History comparison and number checks, three Welcome cases, both admitting writes, fresh reports, missing or damaged file, immutable run and receipts. | Workstream 1 | Exact link edits and test assertions. Application writes and logs are handed off. |
| History website changes and contract text. | Workstream 1, Workstream 2 | Both packages. The final reservation is in the website build. |
| H1, H2, H3 and H4. | Workstream 1 | The wire describes restoration, an empty start, settlement without resend and restart without a second execution. The website build owns the paired observations. |
| H5, H6, H7 and H8. | Workstream 1 | The text describes staged results, folder report failure, ordinary replay, an older server, and the first-frame wait that makes reset safe to repeat. The website build owns the paired observations. |
| H9 and H10. | Workstream 1 | Contract assertions cover refusal conditions and the stop on damage. Actual signed admission and client exits are checked by the server and client builds respectively. |
| H11 and H12. | Workstream 2 | The field boundary and list support the later website proofs. |
| H13. | Workstream 1 | A valid history mismatch at the mark, staged result or pending boundary resets and admits. The Server owns the signed proof. |
| Assignment deliverables 1 and 2, including issue 1702, point 1. | Workstream 1 | Link rules, Hello and the two measurements of the size limit. |
| Assignment deliverable 3 and the field 19 sequence in `names-history.md`. | Workstream 2 | Website fields and application handoff. |
| Assignment deliverables 4 and 5. | Workstream 1, Workstream 2 | Frozen record, baseline, generation, contract tests and sample checks. |
| Foundation decisions D1, D2 and D7. | Workstream 1, Workstream 2 | The shared fields and verified Proof cover these decisions. |
| Foundation decisions D3–D6 and D8–D23. | Workstream 1, Workstream 2 | Existing actions, key exchange and service shapes are preserved. Other product choices are outside this build. |
| Foundation rules R1–R2 and R6, R8–R11. | Workstream 1, Workstream 2 | The rollout preserves reviewed contracts, stored commands, existing codes and Proof, and real PostgreSQL tests. |
| Foundation rules R3–R5 and R7. | Workstream 1, Workstream 2 | The Server owns database writes and the change feed. Both watch arms keep their shape. |
| Foundation checks C1–C9 and C13. | Workstream 1, Workstream 2 | Deployment, session, enrollment, and presence proofs retain their existing owners. |
| Foundation checks C10–C12. | Workstream 1 | The existing authentication and replay proofs run in the PostgreSQL gate. |

</details>

<details><summary><b>Guardrails triggered (gate 9)</b></summary>

| Repo rule (CLAUDE.md etc.) | How this plan satisfies it |
|---|---|
| `AGENTS.md` and the epic put exchanges between parts in `src/contracts/proto/`. | Edit the Protocol Buffers sources and regenerate with the repository’s generators. The builder task sets the exact write boundary under ruling 6. |
| `AGENTS.md` gives the server and client one Go rewrite. The foundation design uses one root module and real PostgreSQL for integration tests. | Link bindings regenerate into the current module. The Go history gate runs with the existing PostgreSQL wrapper. |
| `AGENTS.md` requires credit for copied code. | The work uses the existing generators and locally written rules and tests. |
| `AGENTS.md` asks that findings be recorded. The fold task confines this work to the plan files, register, and result. | Carry issue 1702, point 1, into the plan and refer issue 1714 to the security list in the result. The orchestrator receives the release-document requests. |
| `AGENTS.md` routes finished work through a pull request. The bounded task gives the orchestrator the merge and forbids staging in this planning pass. | The rollout identifies the exact reviewed commit for the later pull request. This planning pass produces text files only. |
| The task keeps new edits in the Contract team’s folders. | All build changes are under `src/contracts/`. The orchestrator owns the shared pointer and release references. |
| `AGENTS.md` requires dated decisions and repository-relative evidence without private details. | The log dates the choices. The plan cites repository-relative source files. Run the privacy check in the self-check. |

</details>

<details><summary><b>Execution sizing (gate 10)</b></summary>

| Unit | Work area | Complexity | Why this complexity | Depends on |
|---|---|---|---|---|
| Workstream 1, item 1 | contracts | medium | Ordering, the link revision record, and the wire fixtures need coordinated verification. | None. It can build beside item 2 in a separate working copy. |
| Workstream 2, item 2 | contracts | low | One additive message and enumeration use the existing watch shape. | None. It can build beside item 1 in a separate working copy. |

Load. Ten launches from one vendor, including the original planner, two plan reviewers, the fold planner, two test writers, two builders, and two focused build reviewers. The cross-vendor rule is unmet under the owner's decision of 2026-11-26 (logic-r1 7). Round 1 is adjudicated below (critic-r1 10).

</details>

<details><summary><b>Attack log (gate 7 — M/L only)</b></summary>

| Round | New findings | Outcome |
|---|---|---|
| 1 | Twenty findings in fourteen groups. | Both reviewers gave REVISE and 5 out of 10. The dispositions and post-build handoff are in [the findings register](attack/round-1-findings.md). The bounded fold keeps status `attack`. |

</details>
