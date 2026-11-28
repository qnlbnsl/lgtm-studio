REVISE

The admission contract can be read to skip a required history reset when the server raises its replay mark and still has an uncovered waiting result.

## post-build 1 — MAJOR — H13

The same-admission exception is written after the list of all three start comparisons. Its wording can exempt every comparison in that list. The design names a raise of the mark as the exception and separately treats waiting results and earlier pending runs as evidence of rollback. Read `src/contracts/proto/lgtm/link/v1/link.proto:143`, `docs/specs/2026-11-28-server-authority-on-history-design.md:56`, and `.foundry/go-rewrite/extra-hist.md:25`.

Consider a server mark of 5, a waiting result at 12, and a new run reporting first 8, acknowledged 9, and last 15. Admission raises the mark to 9. The new run meets the readiness threshold, and the waiting result still calls for a reset because the run starts at 8. A blanket reading of the exception skips the reset and can leave previously handed-over commands eligible for resend. The contract text test passed when I added an explicit instruction to skip both independent start comparisons. See `src/contracts/rules_test.go:399`.

Limit the exception to the comparison with the newly raised mark. Keep both independent comparisons and apply readiness separately. Add a signed admission case that checks reset settlement in this combined case.

## post-build 2 — MINOR — plan

The tests can accept a contract that explicitly removes the decompressed size limit. The matching expressions allow the one number in the wire limit clause to satisfy the other clause. Both clauses are correct in the reviewed sources. See `src/contracts/rules_test.go:435` and `src/contracts/proto/lgtm/link/v1/link.proto:22` and `:180`.

In scratch, I made both sections explicitly state that the decompressed size was unlimited. After regeneration and a refreshed source digest, the full contract suite printed `ok` and exited 0. Require each assertion to bind its own limit to its measurement, and keep a test case for an explicit absence of either cap.

## post-build 3 — MINOR — H12

The field comment omits the list's visibility rules, and the text test accepts an extra condition for hiding a failure. The plan asks for the visibility rules on `failed_requests` as well as on `WatchClients`. The build puts them on the call, while the test concatenates the two comments for several assertions. See `.plans/plans/go-hist-contract/plan.md:191`, `src/contracts/proto/lgtm/v1/clients.proto:17` and `:83`, and `src/contracts/service_discovery_test.go:307`.

A reader of the generated field can miss the ten-minute expiry and the rule for a later command of the same kind. A wrong rule that also clears a failed scan when a restart is stored passed the full contract suite after regeneration. Put the visibility rules on the field as planned, and separately check that a later command of a different kind leaves the entry visible.

Grade 7 out of 10.

## Post-build scenarios

- **H1 — confirmed live at the contract boundary.** The exhausted Hello fixture decoded and round-tripped first `2^63` and both counters at `2^63 - 1`. The fresh case decoded `(1, 0, 0)`. The Welcome text test passed. Runtime adoption at the maximum, including the local exhaustion stop and lack of a wrapped event, requires the Client build. The client at the reviewed commit rejects a mark at or above its saved next number. See `src/contracts/envelopes_test.go:141`, `src/client/internal/link/replay.go:79`, and `.plans/plans/go-hist-contract/plan.md:144`.
- **H12 — confirmed live at the contract boundary.** Both `all.clients` and `saved` carried the scan and restart with distinct command identifiers and valid failure timestamps through binary and JavaScript Object Notation round trips. Both sample modes passed. The equal-time queue and store sequence, timeout and folder exclusions, expiry, and removal require the Server projection and Website checks described in `.plans/plans/go-hist-contract/plan.md:195`.
- **By reading.** The reviewed commit supplies the contract for signed admission, adoption of a higher mark, a lost Welcome, command handoff, and folder settlement. The Client, Server, and Website own the runtime cases in `.plans/plans/go-hist-contract/plan.md:138`. The reviewed Client sends only the run identifier and first number, and the Server passes only those fields into admission. See `src/client/internal/link/conn.go:119` and `src/server/internal/link/handshake.go:226`.

## Contract, generation, and test output

The Protocol Buffers definitions add the two unsigned Hello fields at tags 6 and 7 and the repeated failure list at tag 20. The Welcome fields, signed proof text, command outcome numbers, and transitional field 19 agree with the plan. Both wrapper limits are written, and the separate Command and Event budget remains 49,152 bytes. Clean regeneration produced no changes at commit `980b6cf1`.

| Check | Observed output |
|---|---|
| `go test -count=1 ./src/contracts` after restoring the mutations | Exit 0, `ok …/src/contracts 3.942s`. |
| `pnpm --filter @lgtm/api check` | Exit 0, `ok …/src/contracts 2.768s`. Generated bindings matched the commit. |
| `go vet ./src/contracts/...` and `git diff --check` | Exit 0 with no diagnostics. |
| `go build ./...` | Exit 0 with a read-only module stat-cache warning. |
| Mock server and frontend type checks | Both exited 0 after `$ tsc --noEmit`. |
| `pnpm --filter @lgtm/frontend build` | Exit 0, `built in 1.37s`. Vite emitted a bundle-size warning. |
| Planned desktop Playwright selector | Exit 0, `2 passed (5.8s)`. The in-page sample and the standalone mock both passed. |

The package manager warned that it could not lock the read-only dependency store. The commands continued using the installed dependencies. The two full PostgreSQL gate runs reached the Go test stage, and the contract package passed in both. Both runs exited 124 at the 225-second limit before reaching the frozen-record comparison. I ran that comparison separately using the unchanged logic in `scripts/check-go.sh:20`. It rejected `699ce488` with `The frozen link record must keep every revision line from LGTM_LINK_BASE in place.` It accepted exact amendment commit `980b6cf145de72e44f3aa3bdda804d6b7592b1c4` with exit 0. Only line 3 changed, and only the three named digests on that line changed. The four revision 2 digests match the source bytes.

The planned mutations failed on early checks before Proof, comparing first in place of last, both history-based refusals, excluding the lower Welcome endpoint, removing the SetState exceptions, dropping either side of the first-frame wait, and deleting either size clause from either section. The checks also failed on deletion before retained-row validation, loss of earlier handoff, and failure of an untouched look. Each Hello tag move failed both the literal wire test and the golden descriptor test after generation. The actual comparator rejected a changed revision 1 digest, a moved revision 1 line, and a changed accepted revision 2 digest. The contract digest test rejected the changed revision 2 digest and a changed frozen source comment. All mutations were restored.
