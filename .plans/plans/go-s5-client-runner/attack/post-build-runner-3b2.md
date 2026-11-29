# Post-build review of the clean session and the folder proof (runner item 3, second half)

Task identifier: postbuild-go-s5-client-runner-runner-3b2. Nonce: 4f4729. Reviewer: Claude Sonnet 5.5 at high effort. I did not build this code and did not write its tests.

## Verdict

REVISE.

Top finding: when the adapter answers the first prompt with an error, or exits, before it sends the start report, the runner reports FOLDER_CHANGED, so a signed-out adapter, which the preflight observed answering the first prompt with -32000, is shown to the owner as a changed folder, and no test covers that path.

## What I ran and what it printed

- `go test -race -count=1 -run '^TestSprint5(CleanSession|FolderProof|StartProof)$' ./src/client/internal/runner/` passes, with every subtest listed in the plan.
- `TestSprint5GuardNative` passes.
- The whole runner package under `-race` prints `ok` after 61 seconds.
- The test of the scripted agent (`go test -race -count=1` in `src/client/clienttest/testdata/scripted-agent`) prints `ok`.
- `gofmt -l src/client` prints nothing, and `go vet` of the runner and clienttest packages prints nothing.
- `sha256sum -c` of `.foundry/go-rewrite/frozen-s5-runner-3b2.sha256` reports every frozen test file as OK. The builder changed no test.
- `go test -race -count=1 ./src/client/clienttest/` fails in my sandbox with one red subtest, `TestClienttestSharesApp/a_description_without_a_runner_fixture_fetches_no_adapter` ("did not report within three seconds"). Finding 2 describes it.
- I could not run these packages, because `src/client/internal/state/folder.go` refuses a parent folder owned by the user 65534 and my sandbox creates such folders: `cmd/lgtm-client`, `internal/app`, `internal/enroll`, `internal/link`, `internal/state` and `src/linktest`. The orchestrator must run `go test -race -count=1 ./src/client/... ./src/linktest/...` on the host. It must also run the host-only `TestSprint5OpenedDirectoryLaunch`.

## Check 1: places no reviewer read before the build

The plan holds no `UNREVIEWED FIX` mark for these items, and the newest register lists none that belong to decisions 36 to 41. So there was no scenario to run for this check. I ran the plan's own post-build scenarios as the tests above.

## Check 3: the mutations, run in a scratch copy

I applied each mutation to a scratch copy of the tree, one at a time, and ran `TestSprint5CleanSession`, `TestSprint5FolderProof`, `TestSprint5StartProof` and `TestSprint5GuardNative`. A first loop of mutations ran against a broken fixture build in my scratch copy (the Go build refused the version control stamp), so I discarded those results and ran them again with `-buildvcs=false`. The results below are from the valid runs.

| Mutation | A test fails? |
| --- | --- |
| Compare the report's folder by device only, dropping `os.SameFile` | Yes: `report_names_another_folder`, `checkout_replaced_after_the_last_comparison` |
| Pass on an update before the proving report | Yes: `text_before_report`, `tool_call_before_report` |
| Treat an unclean report as clean | Yes: `tool_server_listed`, `plugin_outside_builtins` |
| Ignore the report's session identifier | Yes: `report_of_another_session` |
| Send no cancel when a proof fails | Yes: `text_before_report`, `tool_call_before_report` |
| Answer a permission request with the selected option before the proof | **No test fails** |
| Drop the label that an adapter exit before the report receives | **No test fails** |
| Drop the third environment variable | Yes: `adapter_environment`, `TestSprint5GuardNative` |
| `strictMcpConfig` false | Yes: `session_new_recipe` |
| `settingSources` not empty | Yes: `session_new_recipe` |
| Accept any skill name | Yes: `skill_outside_builtins` |
| Accept any plugin name | Yes: `plugin_outside_builtins` |
| Accept any tool-server list | Yes: `tool_server_listed`, `tool_server_on_a_later_turn`, first-turn start failure |
| Wait for the report on every turn | Yes: `pinned_builtins`, `subset_of_builtins` |

Two mutations survive. They are findings 3 and 4.

## Findings

### post-runner-3b2 1 — MAJOR — an error reply or an adapter exit before the report is labelled FOLDER_CHANGED

Check: decisions row 37 and row 40; design check A14 (the adapter is started as the service starts it); decisions row 38 of the sign-in rule.

Statement: Any terminal reply of an unproved turn, and any end of the adapter's output while a turn is unproved, is treated as a failed folder proof, whatever the reply or the exit says.

Evidence: `src/client/internal/runner/acp_wire.go:406-409` calls `failTurnProof(ctx, pending, acpFolderChanged, false)` for every reply of an unproved turn, whether it is `end_turn`, `cancelled` or an error object. `src/client/internal/runner/acp.go:581-600` sets `s.turnErr = acpFolderChanged` and calls `onProof(acpFolderChanged)` when the reader ends with an unproved turn, whether the adapter was killed, crashed or closed its output. Decision 37 names only an absent report, a late report and a report for another folder. `preflight.md` (lines 58-66 and 83-102) records that the adapter answered the first prompt with -32000 "Authentication required" (issue 1724) while its status said authenticated. The preflight does not say whether a start report came first. I could not check the order in my sandbox, because that needs a real adapter.

Failure scenario: An adapter whose sign-in has lapsed answers the first prompt with -32000 before it emits the start report. The first turn of a lead ends the start with FOLDER_CHANGED, so the website shows a changed folder, and the sign-out that the server must hear about is lost. The same happens for an adapter that crashes while it starts, which is reported as a changed folder instead of an adapter failure.

Fix: Classify the terminal reply of an unproved turn by its own outcome first. A -32000 reply and an error reply keep their existing outcome, and an adapter exit keeps the reason that an exit has on the same path today. Reserve FOLDER_CHANGED for an absent report that follows a normal end of turn, a late report and a report that names another folder. Decide in the plan which reason an absent report after an `end_turn` takes, and write it into decision 37.

### post-runner-3b2 2 — MAJOR — the test for issue 1816 is red in my sandbox and I could not attribute the cause

Check: decisions row 41; issue 1816.

Statement: `TestClienttestSharesApp/a_description_without_a_runner_fixture_fetches_no_adapter` fails, so the behaviour of issue 1816 (a test client without a fixture fetches no adapter) is not proved by a green test that I saw.

Evidence: The subtest prints "the description without a runner fixture did not report within three seconds" (`src/client/clienttest/clienttest_test.go:436`). Its sibling subtests pass, so the failure is not the root-ownership refusal. It fails the same way at the tests-only commit 24374923 and at the build commit 04237b92. The client log shows `link_disconnected code=invalid_frame`. With debug prints in a scratch copy I traced it to `link: invalid welcome`, raised at `src/client/internal/link/outbox.go:247` when the welcome mark is below the first retained event. The subtest shares one state folder with the earlier subtests, so the describe command was never delivered. The test writer reports that the package passed against their prototype.

Failure scenario: If the failure is real on the host, the claim that a test client without a fixture fetches no adapter has no passing proof. If it is an artefact of my sandbox, nothing is lost.

Fix: The orchestrator runs `go test -race -count=1 ./src/client/clienttest/` on the host. If the subtest is red there, the cause is a stale mark in the state folder that earlier subtests share, and the test or the helper must give this subtest its own state folder.

### post-runner-3b2 3 — MINOR — no test covers an adapter exit or an error reply before the report

Check: decisions row 37; decisions row 41.

Statement: A wrong implementation survives every test: one that drops the label of an adapter exit before the report (the mutation `eof_label`), or one that reports every unproved ending as FOLDER_CHANGED, as the code does today.

Evidence: `TestSprint5FolderProof` in `src/client/internal/runner/acp_test.go` (from line 1021) ends every unproved case with the reply `end_turn` or `cancelled`. `TestSprint5StartProof` in `src/client/internal/runner/runner_test.go` (lines 154-330) has no case with an exit, an end of output or an error reply before the report. The mutation that removes the assignment at `acp.go:585-587` leaves the four test functions green.

Failure scenario: Someone changes the exit path of the reader, and a start that should fail with its own reason ends with the wrong one, or hangs on the start deadline instead of failing at once. No test notices.

Fix: Add three cases to `TestSprint5FolderProof` and `TestSprint5StartProof`: an adapter exit before the report, an error reply with -32000 before the report, and a normal end of turn with no report. Each must name the expected reason once finding 1 is decided.

### post-runner-3b2 4 — MINOR — the wire answer to a permission request before the proof is not pinned

Check: decisions row 37; design check A13.

Statement: The runner must answer `cancelled`, and never a selected option, to a permission request of a turn whose folder is not yet proved, and no test checks the answer.

Evidence: `src/client/internal/runner/acp_wire.go:724-728` sets `cancelled := !active || unproved || pending.cancelled`. The mutation that removes `unproved` from that line leaves every test green. The case `permission_request_before_report` in `acp_test.go` (line 1048) checks only the outcome of the turn.

Failure scenario: A later change answers the refusing option before the proof, and nothing fails. The refusing option is harmless today, because the code selects only the refusing option, but the rule of decision 37 is that no permission request is answered before the proof.

Fix: Make the scripted agent record the answer to the permission request in that case and assert that it is `cancelled`.

### post-runner-3b2 5 — MINOR — plugins and skills are checked by name only

Check: decisions row 39 (conforms to it); design check A14.

Statement: A plugin with a pinned name but a foreign path passes the clean check, because decision 39 compares plugins by name.

Evidence: `src/client/internal/runner/acp_decode.go` checks `slices.Contains(builtins.Plugins, name)` and ignores the path.

What must hold: The name-only check is sound only while the session carries `settingSources: []` and `strictMcpConfig: true` (`src/client/internal/runner/acp.go`, `acpNewSessionParams`) and the adapter's hash is checked at launch (A14). The tests `session_new_recipe` and the hash tests pin both, as the mutations above show. If one of them is relaxed later, the path must join the comparison.

Fix: None needed now. Record the dependency in the comment of `adapterBuiltinsForVersion` in `adapter_pins.go`.

## Checks 2, 4 and 5

- Code against the plan. The session recipe, the three variables, the proof by `os.SameFile`, the per-turn hold of updates and permission answers, the held `AgentStarted` on the first turn, and the cancel, end and reason OTHER on a later turn all match decisions 36 to 41. A start report with a duplicate key is refused, and an absent field fails closed because the three flags start false.
- Defects. `failTurnProof` is bounded by `cancelGrace`, and `onProof` runs at most once for a pending turn because it returns early when `s.pending != pending`. The buffered channel of `runnerTurn.proof` holds one send, so no sender blocks on a later turn. The pre-charged credit (`reader.Size() + acpLookahead + 2*acpReportedDirectoryLimit + outputWorkspace`) stays within `maxPendingOutput` (65,536 bytes). I found no secret in a log or an error, and no file left open. I did not prove that `pending.output.discard()` cannot block on a full buffer, and I found no path where it does.
- Design. I found no disagreement with checks A1 to A22 or H1 to H13 for these items. The later-turn end with the reason OTHER is the known limit of issue 1815.

## Grade

7 out of 10. The proof, the recipe and the guard environment are well pinned: twelve of fourteen mutations are caught. The grade falls for the wrong reason on an error or an exit before the report, the two surviving mutations, and one test that I could not see green.

## Cleanup

I removed the scratch folders that I made, each by its exact path.
