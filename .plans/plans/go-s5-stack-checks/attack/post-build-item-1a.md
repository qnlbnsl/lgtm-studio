# REVISE

The private launcher can leave its running stack behind when a failed driver changes the candidate checkout.

## Findings

### post-item-1a 1 — MAJOR — Candidate validation can prevent cleanup of the owned stack

By reading, `sprint4_fixture_run` rejects a driver that changes the candidate. On exit, `s5_finish` repeats the clean-source requirement before it calls the cleanup function. The existing fixture cleanup can check the directory, daemon and owned object identities independently of the checked-out source. There is also a gap before launch. The launcher clears the inherited exit trap before candidate selection and installs its own trap only after selection and the first ownership check succeed. [Launcher open and ownership](../../../../deploy/test/checks-s5.sh#L3) · [Launcher cleanup and trap](../../../../deploy/test/checks-s5.sh#L140) · [Driver source check](../../../../deploy/test/sprint4-fixture.sh#L673) · [Fixture cleanup](../../../../deploy/test/sprint4-fixture.sh#L459)

Failure scenario. After the fixture client starts, the driver leaves an untracked trace in the candidate and returns a failure. The driver is refused, and the running stack, volumes and state remain. A selection failure before startup can leave the temporary fixture directory. Keep cleanup armed across selection. On exit, verify the original resource identities independently of the source clean check and clean up only those verified resources. Exercise both failure paths with simulated resources, then run the two-fixture post-build scenario on the host. [Plan](../plan.md#L84) · [Post-build scenario](../plan.md#L499)

### post-item-1a 2 — MAJOR — The default closed path makes Sprint 4 folder inspection fail

By reading, the default joins the host Git executable to a path inside the writable, user-owned temporary fixture. The real client's checkout inspector checks every directory before following the link and rejects that path on an ordinary writable host. The frozen substitute invokes `git --version` and never exercises the client's path check. The builder records `LGTM_SMOKE_GIT_DIR` as a host workaround. The smoke still accepts the default and proceeds to enrollment before it can report the resulting folder refusal. [Environment builder](../../../../deploy/test/checks-s5.sh#L179) · [Git trust checks](../../../../src/client/internal/folders/checkout.go#L420) · [Checkout refusal](../../../../src/client/internal/folders/checkout.go#L731) · [Stand-in version probe](../../../../deploy/test/checks-s5-assertions-test.sh#L251) · [Builder handoff](../../../../.foundry/go-rewrite/results/s5-stack-1a-build.md#L67)

Failure scenario. On a host that has a working Git installation and no override, the direct R1 check builds, joins and approves a client, then fails to get folder facts from `InspectFolder`. Resolve a trusted, Git-only fixture path before enrollment for repository checks. If the host must provision the directory, validate the path against the production trust requirements up front and report a fixed prerequisite error when it is unavailable. Keep the synthetic version probe as the separate closed-environment assertion. [Sprint 4 R1](../../../../deploy/test/checks-s4.sh#L285) · [Plan](../plan.md#L88) · [Retained regression](../plan.md#L361)

### post-item-1a 3 — MAJOR — The cutover launcher discards the observations the host must retain

By reading, the certificate observation stays in a shell variable and the launcher prints three fixed sentences. The Go output is reduced to test names and execution actions, and the completion file records only the candidate commit. Even if the paired test emits its observed refusal, Welcome and report numbers, the launcher drops those records. The builder documents fixed certificate output and provides no separate receipt path. [Certificate proof](../../../../deploy/test/checks-s5.sh#L81) · [Driver output and completion](../../../../deploy/test/checks-s5.sh#L118) · [Builder handoff](../../../../.foundry/go-rewrite/results/s5-stack-1a-build.md#L64) · [Plan post-build evidence](../plan.md#L494)

Failure scenario. The joint cutover passes and the fixture is removed. A saved transcript supplies test execution status but lacks the observed protocol revision, refusal and report ordering for that candidate. Give the collector and paired driver a shared, candidate-bound receipt format and retain those receipts before teardown. Include the actual refusal, Welcome, cutoff and fresh report numbers and the three certificate outcomes. Keep secret-bearing fields and raw logs out of the receipts. [Plan admission observations](../plan.md#L86) · [Seam 11](../../../epics/go-rewrite/sprint-5-seams.md#L29)

### post-item-1a 4 — MINOR — The frozen assertions accept a driver that always fails

Confirmed live with offline assertions. In the scratch copy, putting an immediate failure at the start of the real `s5_driver` left all nine frozen assertions green. The launcher assertions replace `s5_fixture_action`, and the substitute produces its own candidate completion record. They therefore test the ceremony around that record while the real driver's input and output checks remain unobserved. [Simulated driver](../../../../deploy/test/checks-s5-assertions-test.sh#L106) · [Real driver](../../../../deploy/test/checks-s5.sh#L75) · [Plan](../plan.md#L84)

Failure scenario. The real driver returns before running any test and both offline suites pass. Exercise the real parsing and completion path with synthetic test-execution records. Require a valid named run and pass, and refuse missing, skipped and failed results. The integrated candidate remains the place to verify actual execution.

## Grade

6 out of 10.

## Review scope and assertions

By reading, the plan has no `UNREVIEWED FIX` marker for this slice, and the round-one register has no “Not reviewed before the build” section. The relevant post-build scenarios are the same-candidate cutover and the private-smoke failure followed by a retry with another owned fixture present. The offline ownership cases exercised the simulated listener, refusals and cleanup. Both scenarios need host evidence. The current launcher reuses the existing per-run project, state, image and port selection. Both smoke families clear the inherited environment before executing the client. [Plan](../plan.md#L84) · [Review register](round-1-findings.md#L53) · [Post-build scenarios](../plan.md#L494) · [Fixture allocation](../../../../deploy/test/sprint4-fixture.sh#L352) · [Foundation smoke](../../../../deploy/test/checks.sh#L237) · [Sprint 4 smoke](../../../../deploy/test/checks-s4.sh#L172)

Confirmed live by inspection and offline commands on `sprint-0` at the reviewed commit `25d73a36`, against `e3c4cc9f`. The frozen file was already present at the lower bound and its digest matched. The repository’s executable scripts, the frozen assertion script and the certificate script each passed `bash -n` without output. [Frozen assertion digest](../../../../.foundry/go-rewrite/frozen-s5-stack-1a.sha256)

| Offline command | Result |
|---|---|
| `bash deploy/test/checks-s5.sh --assertions` | Exit 0. `valid-owner`, `missing-owner`, `foreign-resource`, `wrong-candidate` and `skipped-driver` passed. `5 passed, 0 failed`. |
| `bash deploy/test/checks-s5-assertions-test.sh --client-environment` | Exit 0. `checks-join-discovery`, `checks-run-discovery`, `checks-s4-join-discovery` and `checks-s4-run-discovery` passed. `4 passed, 0 failed`. |
| `bash deploy/test/sprint4-certificate.sh --assertions` | Exit 0. `1..1` and `ok 1 - off_loopback_certificate_pin`. This observes the existing revision 2 predicate. |

Confirmed live in one scratch copy, accepting an absent completion record gave exit 1 and `FAIL [skipped-driver] A driver that exited zero without a completion result is refused.` The summary was `4 passed, 1 failed`. The always-failing driver mutation gave exit 0 in both frozen suites. Changing the current synthetic certificate Welcome from revision 2 to revision 3 gave exit 1 and `not ok 1 - off_loopback_certificate_pin`. Restoring the scripts returned all three assertion commands to green. The exact planned revision 2 Welcome mutation against the revision 3 collector, the signed-admission and replay mutations, and the omitted-fresh-report control depend on the separately assigned paired and certificate work. [Plan mutations](../plan.md#L86) · [Plan risk controls](../plan.md#L100) · [Builder split](../../../../.foundry/go-rewrite/results/s5-stack-1a-build.md#L60)

## Host verification still due

The sandbox run used offline assertions. The orchestrator owns these commands and observations on the exact joint candidate. [Plan verification](../plan.md#L109) · [Private smoke verification](../plan.md#L361) · [Seam 11 rollout](../../../epics/go-rewrite/sprint-5-seams.md#L173)

- Run `bash deploy/test/checks-s5.sh --cutover <candidate-commit>` for actual admission, the fresh held-start report and the three live certificate phases.
- Run `deploy/test/with-postgres.sh -- go test -v -race -count=2 -timeout 40m ./src/linktest/...`. Retain both executions of the named History H8 and H13 subcases and the current repository and history regressions.
- Set `LGTM_LINK_BASE` to the landed freeze and run `deploy/test/with-postgres.sh -- bash scripts/check-go.sh` on the same candidate.
- Run `bash deploy/test/checks-s5.sh <candidate-commit>` for the live smoke. Repeat after injecting the planned failure following client launch, with a second owned fixture present. Compare the second fixture's listener and volume identities before and after the retry.
- Through the owned stack, run `bash deploy/test/checks-s4.sh --only R1,R2,R4,R12,R13` and `bash deploy/test/checks.sh --only C1,C2,C3,C4,C5,C6,C7,C8,C9,C10,C11,C12,C13`. Run the C12 mutation proof with `deploy/test/with-postgres.sh -- bash deploy/test/checks.sh --only C12`.
