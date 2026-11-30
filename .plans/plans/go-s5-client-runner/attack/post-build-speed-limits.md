# Review of the settable product limits

- Task identifier: rv-speed-limits
- Nonce: rv-l3q8
- I am a worker of Anthropic (Claude, model claude-opus-5-5, effort high). A worker of OpenAI (Codex) wrote the change.
- Scope: the limits part of commit `f162a232` and its tests in `bffdb643`. The macOS part of `f162a232` is outside this review.

## Verdict: SHIP

The product code does what the task asks.
Every zero keeps the product's constant.
No limit can be set from outside the code that builds the services.
A restart of the test server keeps the limits.
The five findings below are all minor.
They are gaps in the proof, plus one fixture field whose value is discarded without an error. None is a defect in the product.

## Answers to the key questions

### A zero keeps the product's constant everywhere

- Each server constant is used only as the fallback of a `cmp.Or` call when the services are built. The calls are at `src/server/internal/projects/service.go:46-47` and `src/server/internal/agents/service.go:51-53`.
- The client's guard constant is used only through `cmp.Or`. The calls are at `src/client/internal/runner/runner.go:303`, `describe.go:60` and `guard.go:55` and `:304`.
- An empty reconnect slice selects the fixed delays at `src/client/internal/link/retry.go:29-31`.
- A search of the non-test Go files finds no other use of the seven constants.

### No limit can be set from outside the code that builds the services

- The server configuration has no limit field.
- `src/server/cmd/lgtm-server/main.go:72` calls `app.Start`, which passes an empty `LinkSeams`.
- `src/client/cmd/lgtm-client/main.go:34` builds `app.Options` with only the version and the error output.
- The guard role reads its limit from the handoff pipe that its parent writes. The role checks the parent process and the lease. Whoever can start that role already controls the process.

### A restart of the test server keeps the limits

- The code keeps the limits. `Server.launch` copies `Options.Limits` into the seams at every launch, at `src/server/servertest/server.go:190-191`.
- No committed test proves this property. Finding 1 gives the evidence.

## Mutations in a scratch copy

Each run used at most four processes and the `-race` flag. The database ran through `deploy/test/with-postgres.sh`.

| Mutation | Test | Result |
|---|---|---|
| M1: `RunSweep` ticks on the constant of 30 seconds | `TestLimitsAgentStopAndSweep/Short` | Fails, as it should: "The stream sent no frame within the observation timeout." |
| M3: the cancellation uses the constant of two minutes | `TestLimitsAgentTurn/Short` | Fails, as it should: "The cancellation was stored with a lifetime of 2m0s. Want 2s." |
| M7: `runStart` ignores `GuardStartupLimit` | `TestGuardStartupLimitSetting` | Fails, as it should, at `limits_test.go:26`. |
| M4: `link.Run` passes no reconnect delays to `supervise` | `TestAppReconnectDelays` | Fails, as it should: two attempts in two seconds, where at least eight are wanted. |
| M2: the fixture clears its limits after the first launch | all four `TestLimits*` tests | All pass in 54.8 seconds, which is wrong. See finding 1. |
| M5, M8 and M9: the describe path, the guard's own copy and the app's copy of `GuardStartupLimit` are dropped | `TestGuardStartupLimitSetting`, `TestAppReconnectDelays` | Both pass, which is wrong. See finding 2. |

## Checks the builder could not run

- `TestAppReconnectDelays` passed on the host in 5.3 seconds. The builder's sandbox stopped this test at the state-folder check.
- The paired case `TestSprintFiveTermination/ExpiredStop` passed in 12.7 seconds.
- The paired case `TestSprintFiveClientRestart/StartTimeoutUnsent` passed in 17.0 seconds.
- I did not run the whole tree. The builder's account still lists the whole-tree race run on the host as open.

## Frozen tests

- `sha256sum -c .foundry/go-rewrite/frozen-speed-limits.sha256` reports all 37 files as OK.
- Commit `f162a232` changes none of the 37 frozen files.
- The builder weakened no assertion, bound, refusal or proof in the limits part.
- The builder also corrected the comment on `AgentTurn` from "turn or permission command" to "prompt or cancellation". The new comment is right, because no permission command uses that lifetime.

## Race, leak and swallowed error

I found no race, no leak and no swallowed error in the limits part.
`supervise` only reads the caller's slice of delays.
`Server.limits` is written once, in `Start`, and is read only in `launch`.

## Findings

### rv-speed-limits 1 (MINOR): no test proves that a restart keeps the limits

- **Statement.** The task names this property as a key question, and no committed test fails when it breaks.
- **Evidence.** The copy is at `src/server/servertest/server.go:190-191`. With mutation M2, which clears `s.limits` after the first launch, all four `TestLimits*` tests still pass. A scratch test of mine restarted the server before the machine joined and then created a lead. It passed against the build. Under M2 it failed with "The start of the lead after a restart was stored with a lifetime of 5m0s. Want 2s."
- **The other restarts do not cover it.** Three `linktest` cases restart the server: `sprint_five_repository_test.go:1681`, `sprint_five_history_test.go:775` and `sprint_four_settlement_test.go:332`. No step after any of these restarts depends on a limit. `app/TestProjectStartupAndFixedRefusals/FolderRefusalsAndRestart` proves only its own fixture, which passes the limits itself at `src/server/internal/app/projects_test.go:101`.
- **Failure scenario.** A later edit moves the copy into `Start`. Every case after a restart silently returns to the production limits. Such a case would then wait up to five minutes, or pass for the wrong reason.
- **Fix.** Add a test in a new file of `servertest`, because `limits_test.go` is frozen. The test sets `ProjectStart`, restarts the server before the machine joins, and requires the stored lifetime of the start command to be the short limit.

### rv-speed-limits 2 (MINOR): most of the client's startup-limit wiring has no test

- **Statement.** Only the wiring through `runStart` is proven. Three other parts can be removed while every test stays green.
- **Evidence.** The unproven parts are listed below. With M5, M8 and M9 applied together, both client limit tests pass. Only `src/client/internal/runner/limits_test.go` sets `GuardStartupLimit` in any test. No `linktest` or `clienttest` case sets it.
  - The copy into the runner settings in `src/client/internal/app/client.go:210`.
  - The describe path in `src/client/internal/runner/sprint5_fixture_launch.go:48` and `describe.go:60` and `:92`.
  - The guard spec in `runner.go:475`, and the handoff to the guard in `guard.go:96`, `:304` and `:336`.
- **Failure scenario.** A later test sets `clienttest.Options.GuardStartupLimit` to make a silent start fail quickly. The app wiring has been lost, so the case waits the full 120 seconds. A describe probe of a silent adapter waits 120 seconds in the same way.
- **Fix.** Add one case through `app.Run` or `clienttest` in which a silent adapter's start fails within the short limit. Add one describe case in which a silent adapter's probe ends within the short limit.

### rv-speed-limits 3 (MINOR): three of the zero controls accept a wrong fallback

- **Statement.** For three limits, the zero control checks only that nothing happens within a short window. A wrong fallback that is longer than the window still passes.
- **Evidence.** This finding comes from reading the tests; I did not run a mutation for it. The three weak controls are listed below. In contrast, the zero controls of `ProjectStart`, `AgentTurn` and `AgentStop` compare the stored lifetime exactly. The runner test pins its constant at `src/client/internal/runner/limits_test.go:41`.
  - `TestLimitsFolderWait/ZeroIsProduction` watches for 7 seconds, at `src/server/servertest/limits_test.go:371-385`. Any fallback above 7 seconds passes.
  - `TestLimitsAgentStopAndSweep/ZeroSweepIsProduction` watches until at most 28 seconds after the launch, at `limits_test.go:316-342`. Any fallback above that passes.
  - The nil case of `TestAppReconnectDelays`, at `src/client/internal/app/reconnect_test.go:114-119`, passes for delays of 1 second and then 5 seconds.
- **Failure scenario.** An edit changes the fallback of the folder wait to 10 seconds. Every test stays green, and the product's folder wait drops to 10 seconds.
- **Fix.** Pin each of these constants the way the runner test does. Add an in-package test of `projects`, `agents` and `link` that compares the resolved zero value with a production value written in the test.

### rv-speed-limits 4 (MINOR): the fixture discards `servertest.LinkSeams.Limits` without an error

- **Statement.** A test can set the server limits in two places, and the fixture silently discards one of them.
- **Evidence.** `servertest.LinkSeams.Limits` is declared at `src/server/servertest/server.go:59`. The fixture overwrites it with `Options.Limits` at `server.go:191`. Today no caller sets `LinkSeams.Limits`.
- **Failure scenario.** A test writer sets `LinkSeams: servertest.LinkSeams{Limits: app.Limits{FolderWait: 4 * time.Second}}`. The case runs with the production folder wait of 25 seconds, and nothing reports it.
- **Fix.** Make the fixture fail when `LinkSeams.Limits` is not zero, and point the error at `Options.Limits`. Another fix is to build the `app.LinkSeams` value field by field, so that the mirror field is no longer needed.

### rv-speed-limits 5 (MINOR): negative limits are not refused

- **Statement.** `cmp.Or` keeps a negative value, so a negative limit takes effect instead of the product's constant.
- **Evidence.** The effects of a negative value are listed below. Only code that builds the services can set these values, so no user can reach this.
  - A negative `AgentSweep` makes `time.NewTicker` panic in the sweep worker, at `src/server/internal/agents/sweep.go:30`. The panic ends the server process.
  - A negative `FolderWait` ends every folder call at once.
  - A negative `GuardStartupLimit` fails every start at once.
  - A zero or negative element of `ReconnectDelays` makes `supervise` retry without any pause.
- **Failure scenario.** A test computes a limit as a difference of two times and gets a negative value. Its server dies with a panic in a background worker, far from the line that caused it.
- **Fix.** Treat a value at or below zero as the product's constant. Another fix is to refuse such a value when the services are built.

## Grade

8 of 10 (B0, M0, m5).
The change is small and correct.
It is consistent across the server, the client and the guard.
The deductions are for the gaps in the proof: the restart property, the client's wiring outside `runStart`, and three weak zero controls.
