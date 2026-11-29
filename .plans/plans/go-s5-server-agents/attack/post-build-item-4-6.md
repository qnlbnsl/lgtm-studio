# Post-build review of items 4 and 6 of the plan go-s5-server-agents

Task identifier: postbuild-go-s5-server-agents-item-4-6. Nonce: dbe229. Reviewer: claude-sonnet-5-5, high effort. I did not build this code and did not write its tests. The code is commit ebb986fa on the branch `sprint-0`, read as the diff `f63f117f..ebb986fa`, together with the frozen tests `actions_test.go` and `inventory_test.go`.

## Verdict

**SHIP.** The top finding is that two screen sentences in `errors.go` instruct the person ("retry the request", "try again"), and that the whole set of Store-error sentences is copied a fourth time instead of reused, which the plan told the builder not to do.

No finding blocks the build. Every behavioural mutation that I tried in a scratch copy was rejected by a test, except five that I show below to be equivalent, close to equivalent, or aimed at a column that nothing reads.

Grade: 8 out of 10. The code does what its "Done when" rows and text say, the receipt replays before every mutable check, the machine lock is taken before the agent row is reread, and the tests are sharp enough to reject 23 of 28 wrong implementations. Two points are lost for the duplicated and instructing error sentences, and one point for the three small gaps in the tests.

## What was run

All commands ran inside the sandbox against a real PostgreSQL started by `deploy/test/with-postgres.sh`.

1. The plan's verify command for items 4 and 6, narrowed to the tests that belong to them: `deploy/test/with-postgres.sh -- go test ./src/server/internal/agents -run 'Test(AgentSendReceiptAndPrecedence|AgentCancelExactTurn|AgentStopIntentReceipt|AgentStartsReconcile|AgentStartsCutoffOrder)' -count=1 -v`. Every subtest ran, none was skipped, and the command printed `ok` with exit status 0.
2. Twenty-eight valid mutations, one at a time, in a scratch copy made from `git archive ebb986fa`. Each was run with the same command and the file was restored after each run. The real checkout was not touched, and `git status` shows no change under `src/server/internal/agents` that belongs to me.

## What could not be run here

The orchestrator must run these on the host.

1. The paired suite and the real-client scenarios of the plan's rollout step 4 (the Stack checks), which need a real client against a real server: A3, A4, A6, A7, A9 to A12, and the history checks H8 and H13 that item 6 extends. I only checked by reading that the server side of each is present. The command is the one in the plan under "Stack checks".
2. The plan's whole verify command for all items: `deploy/test/with-postgres.sh -- go test ./src/server/internal/agents -run 'TestAgent(SendReceipt|CancelExact|StopIntent|CommandOutcome|StartDeadline|StopReplacement|Starts|History|Watermark)' -count=1 -v`. The names `CommandOutcome`, `StartDeadline`, `StopReplacement`, `History` and `Watermark` belong to other items, so I did not run them.
3. The whole-tree gate.

## Places that no reviewer read before the build

Both items are in the register of places that were not reviewed before the build. For each, the scenario that I could run is below.

1. The receipt before the mutable checks (plan item 4, seam 1). I ran `ReplayAcrossEncodingsAndUnknownFields`, `ReplayOfflineAfterTurnCompletion` and `KeyConflictAcrossBodyAndProcedure`. All pass. The mutation that checks the connection before the replay was rejected (`actions_test.go:140`).
2. The exact turn of a cancellation (plan line 199). I ran all seven subtests of `TestAgentCancelExactTurn`. All pass. The mutation "cancel the current turn instead of the named turn" was rejected (`actions_test.go:320` and `:330`).
3. The attribution of a second stop (plan line 221). The mutation "overwrite the attribution on a second stop" was rejected (`actions_test.go:429`), but only when both guards are removed at once. See finding 3.
4. The order of the deferred reducer after liveness (seam 7, plan item 6 text 3). The mutation "invoke the reducer before liveness" was rejected (`inventory_test.go:263`).
5. The rollback of reconciliation when the stop enqueue fails. `StopEnqueueFailureRollsBack` passes.

## Every public sentence in errors.go

These are screen texts for the owner. I list them all, in the order of the file. A flag is marked after the sentence.

Domain sentences made with `store.NewDomainError`:

1. "The agent was not found." Code: not found. No flag.
2. "The turn was not found." Code: not found. No flag.
3. "The machine is not connected." Code: unavailable. No flag. It states a fact.
4. "The agent has ended." Code: failed precondition. No flag.
5. "The agent is stopping." Code: failed precondition. No flag.
6. "The agent is starting." Code: failed precondition. No flag.
7. "The agent is already answering." Code: failed precondition. No flag.
8. "The server could not complete the request." Code: internal. No flag.

Sentences made with `agentActionError` in `errors.go` and `actions.go`:

9. "The identifier, turn, or agent choice is invalid." Code: invalid argument. No flag.
10. "The goal or message is invalid." Code: invalid argument. Defined in `actions.go:44`. No flag.
11. "Sign in to continue." Code: unauthenticated. Defined in `actions.go:203`. **Flag: it instructs the person.** It is the same sentence that the whole server already uses (`api/session_check.go:78`, `auth/sessions.go:42`, `projects/watch.go:144`), so the owner may have accepted it already.
12. "The machine was not found." Code: not found. For a removed machine. No flag.
13. "The request was canceled." Code: canceled. No flag. "Canceled" is a spelling choice. The engineering-terms rule is about "errored" against "failed", and this sentence is not about that.
14. "The request timed out." Code: deadline exceeded. No flag.
15. "The database did not confirm whether the write committed." Code: unavailable. No flag. It states a fact.
16. "The database was busy, retry the request." Code: aborted. **Flag: it instructs the person.**
17. "The server cannot reach its database, try again." Code: unavailable. **Flag: it instructs the person.**

Sentences passed through from the Store:

18. "The request key is invalid." Code: invalid argument. No flag.
19. "That request key was already used for a different request." Code: already exists. No flag.
20. "This server cannot verify the saved request." Code: failed precondition. No flag.

No sentence says "failed". Sentences 11, 16 and 17 instruct the person. Sentences 16 and 17 repeat word for word what `projects/errors.go:63` and `:66` and the Agents watches (`collection_watch.go:199` and `:201`, `thread_watch.go:231` and `:233`) already say, so the owner should decide once for all of them.

## Findings

### post-item-4-6 1 (MINOR, plan): the Store-error mapping is copied again instead of reused

Statement: `agentActionWriteError` repeats the mapping of cancellation, deadline, busy write, unknown commit and outage that Projects already has. The plan says on line 215 to reuse Projects' fixed Store errors.

Evidence: `src/server/internal/agents/errors.go:56` to `:70`, against `projects/errors.go:53` to `:66`. The same four sentences also appear in `agents/collection_watch.go:195` to `:201` and `agents/thread_watch.go:227` to `:233`, so there are now four copies.

Failure scenario: the owner changes the sentence for a busy database in one place. Three screens still show the old sentence, and a test that pins one copy does not notice the others.

Fix: one shared function for these five outcomes, used by Projects and by the three Agents places.

### post-item-4-6 2 (MINOR, decisions row of 2026-11-28 on screen texts): three sentences instruct the person

Statement: "Sign in to continue.", "The database was busy, retry the request." and "The server cannot reach its database, try again." tell the person what to do. The owner's rule is that screen texts are statements.

Evidence: `errors.go:67` and `:69`, `actions.go:203`.

Failure scenario: the owner sees an instruction on the screen, which the rule of 2026-11-28 forbids.

Fix: the owner chooses the statements, for example "The database was busy." and "The server cannot reach its database.", once, in the shared function of finding 1. The sentence "Sign in to continue." is used by the whole server, so it needs one decision for all places.

### post-item-4-6 3 (MINOR, plan line 221): the attribution of a second stop is guarded twice, and each guard alone is untested

Statement: A second stop keeps the first attribution because of two guards: the early return in `stopAgent` and the `WHERE owner_requested_by IS NULL` condition of the upsert in `putStopIntent`. The test rejects the mutation only when both guards are removed together.

Evidence: I removed only the upsert condition (`stop_intents.go`): all tests passed. I removed only the early return (`actions.go:176`): all tests passed. I removed both: `actions_test.go:429` failed. Reading shows that the first mutation is behaviourally equivalent today, because the early return stops the second stop before the upsert, so the first result is an equivalent mutant. The second is equivalent only while the upsert guard stays.

Failure scenario: a later change drops the early return as redundant, because the upsert guard looks sufficient. The command pointer is then not re-read, and a second stop with the pointer already set could enqueue a second stop command. The two-layer design is correct, but only the pair is tested.

Fix: add one assertion that a second stop whose owner intent already has a pointer queues no command, with the upsert guard removed by a test-only variant, or document that the two guards are deliberate. This is a test strength point, not a defect of the code.

### post-item-4-6 4 (MINOR, plan item 4): no test uses a machine that is not approved

Statement: `actionMachineHeld` returns false for an unapproved machine before it asks for presence. Every fixture machine is approved, and the inventory fixture reports every machine as held.

Evidence: I removed the clause `machine.Approval != machines.ApprovalApproved` (`actions.go:216`): all tests passed.

Failure scenario: an unapproved machine that has a held stream receives a prompt command. Today a lead exists only on an approved machine, so this cannot be reached through the website, and the mutation is therefore close to equivalent. The clause still carries the plan's rule "check approval and current held presence".

Fix: one test with a machine that is held but not approved, expecting the "The machine is not connected." sentence and no command.

### post-item-4-6 5 (MINOR, seam 5, A7): two clocks write one column

Statement: The owner's stop writes `requested_at` from the database clock (`clock_timestamp()`, `actions.go:179`), and inventory writes it from the application clock (`time.Now()`, `inventory.go:57`). The column is only ever compared by the tests, and no code path reads it for a decision today.

Evidence: `grep requested_at` finds a read only in `readStopIntent` and in the tests. I set the application time in inventory to the epoch: all tests passed. This is the same kind of point as finding 3 of `post-build-item-5.md`.

Failure scenario: a later sweep orders or expires stop intents by `requested_at`. Intents written by the two paths then compare across two clocks, and the clock of the server host and the clock of the database host differ by more than the sweep's threshold.

Fix: use the database clock in inventory too, and add one assertion on the saved time of an inventory intent. Until a reader of the column exists, this changes nothing.

### post-item-4-6 6 (MINOR, plan): a cancellation request with a fresh key queues a second command for the same turn

Statement: A second `CancelReply` for the same active turn with a new key queues a second `CancelTurn` command. The plan and the design (A4) require the exact turn, and they do not require one outstanding cancellation, so this matches the text. I list it so that the orchestrator can decide on purpose.

Evidence: `actions.go:137` to `:148` has no check for an earlier unsettled `CancelTurn` of the same turn. `ActiveTurn` in `actions_test.go` counts one command per accepted cancellation.

Failure scenario: a person who presses the button twice with two keys makes two commands for the same turn. The client's answer is "done" for the second one, because the turn has ended or the run withheld it, so this is harmless today.

Fix: none needed unless the owner wants one outstanding cancellation. Then the check belongs in the same write.

## Found correct

1. The order of `writeAgentAction`: the key shape, then the receipt, then the agent row, then the machine lock, then the agent reread under the lock with `AND machine_id = $2`, then connection, then the state. This matches seam 1 and decisions row 16 of the plan. The mutation that checks the connection before the replay was rejected (`actions_test.go:140`).
2. A removed machine: Send and Cancel return "The machine was not found.", a fresh Stop on a final historical lead returns "The agent has ended.", and a matching key replays first. The mutation that checks the final state after the lock error was rejected (`actions_test.go:251`).
3. A cancellation of a turn that never opened gives "The turn was not found." (mutation rejected, `actions_test.go:341`). A turn above the database integer range gives the same well-formed refusal, not the internal sentence (mutation rejected). An ended or superseded turn succeeds with no command (mutation rejected, `actions_test.go:320`).
4. The start gate closes while any unknown intent exists and is not opened by an omitted entry (mutations rejected, `inventory_test.go:134` and `:185`).
5. Inventory ends a working or idle lead with `process_not_reported` only when the run conflicts or the process is missing or dead (mutations rejected, `inventory_test.go:78`), and writes the `AGENT_FAILED` note only for an active turn (mutation rejected).
6. The stop commands: an offline stop records the intent and queues nothing, an online stop queues exactly one command per intent, and a stop with a held pointer queues no second one (mutations rejected, `actions_test.go:411` and `:473`). The mutation that re-queues whenever a pointer exists survived, and reading shows why: the install of a second pointer is refused and the write rolls back, and the state that leads there (a live lead with a non-owner intent that has a pointer) is not reachable.
7. Each write publishes its reference: dropping it from Send or from Stop was rejected (`actions_test.go:102` and `:413`). The inventory path uses the refresh mode by seam 7, because it runs in the Link write.
8. No secret reaches an error or a log. Only a digest of the request is stored in the receipt (`store/receipts.go:135`), and no message text appears in any sentence.
9. The transaction closes its rows: `pgx.CollectRows` consumes the rows of inventory before the next statement.

## Mutations that I ran

Killed by a named test: cancel any active turn (`:320`); drop the connection check in Send (`:140`); swap starting and stopping (`:226`); reducer before liveness (`inventory_test.go:263`); clear unknown intent on absence (`:185`); keep reported tuples of held leads (`:98`); ignore the run match (`:78`); gate ignores unknown (`:134`); no note for an active turn; no automatic intent for a final held lead (`:108`); unknown treated as known (`:125`); no stop queue at inventory (`:81`); Send ignores final (`:226`); cancel skips the opened check (`:341`); both attribution guards removed (`:429`); Cancel skips the connection check (`:375`); Send drops the stopping check; Stop before the final check (`:251`); stop never queues (`:473`); stop always queues offline (`:411`); big turn gives the internal sentence (`:341`); Send without its reference (`:102`); Stop without its reference (`:413`).

Survived, five of the twenty-eight: each attribution guard alone (finding 3, equivalent); the approval clause (finding 4); the inventory clock set to the epoch (finding 5); the re-queue with an existing pointer (found correct 6, not reachable).

Three further runs did not compile because my patch left an unused variable. I discarded them and ran valid versions of each.

## Cleanup

The scratch copy was made with `mktemp -d` and held `git archive ebb986fa`. It is removed by its exact path after this report is written. I started no container and stopped none.
