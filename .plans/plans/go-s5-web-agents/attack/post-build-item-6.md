# SHIP

The code of item 6 does what its "Done when" rows and text say, and the sample Composer is unchanged, but the frozen tests accept two wrong implementations that the plan's own rules forbid.

Reviewed commit `cdd81ff1` on branch `sprint-0`, diff `d513ed2a..cdd81ff1`. Task `postbuild-go-s5-web-agents-item-6`, nonce `d99d16`. I did not build the code and did not write its tests.

## Findings

### post-item-6 1 — MINOR — The send latch clears on a thread item while the Agent record can still be idle

**Plan, row "Send or Enter", and check A3.** The plan says to keep the single-flight latch "until the watch shows the accepted turn". The binding clears `acceptedTurn` as soon as any thread item has `turn >= accepted`, or the shown Agent has `activeTurn >= accepted` (`src/frontend/src/server/agent-actions.ts:172-176`). Item 5 marks the thread `ready` when `agent.threadRevision <= view.revision`, so a thread that is ahead of the Agent record counts as ready.

**Failure scenario.** The server accepts a send and the thread watch delivers the user item first. The Agent watch still shows IDLE with no active turn. The latch is gone, `canSend` is true for any new nonblank draft (line 183-185), and a second Send reaches the server, which answers that the agent is already answering. The draft is kept, so no data is lost, but the visible button was enabled for one gap it should not have been. This follows from reading the code. I did not run it live, and no frozen test polls `canSend` between the thread item and the Agent update.

**Fix.** Hold the latch until the shown Agent also leaves idle or shows the accepted turn, or require the Agent revision to reach the thread item's revision before releasing it.

### post-item-6 2 — MINOR — No test fails when the Agent identity check is removed

**Plan, tests row 1, and check A3.** The exact-turn gate requires `shown === agent` (`agent-actions.ts:179`), so a thread whose eligible Agent is an older record than the current one cannot enable Send or Cancel. In a scratch copy I removed that one condition (`!!agent && shown === agent &&` became `!!agent &&`). The focused run still printed `3 passed (19.1s)` on desktop.

**Failure scenario.** A later edit that drops the identity check passes every frozen test. Send and Stop this reply would then be enabled from a thread that still shows the pre-restore Agent, which is the case item 5's rollback logic exists to prevent. The tests reopen the Agent, thread and machine gaps through `ready` and the machine state, but never hold a current Agent record apart from the Agent that the thread shows.

**Fix.** Add one assertion to `lead actions use independent readiness` that advances the Agent watch past the thread's eligible Agent and requires zero fresh Send and Cancel.

### post-item-6 3 — MINOR — The 23-hour replay window in `replayable` is not tested

**Plan, "A deliberate replay ... within the 23-hour window".** I removed `withinReplayWindow(intent)` from `replayable` (`agent-actions.ts:154`) in a scratch copy. The focused run still printed `3 passed (19.1s)`. The window check at line 206, used by the explicit replay path, remains and is also not exercised.

**Failure scenario.** An intent older than the window keeps enabling the Send recovery and the exact-turn Stop this reply recovery, so a request key outside the server's receipt retention could be replayed and apply twice.

**Fix.** Add a case that moves the intent's first-attempt time beyond 23 hours with the probe's clock and requires `canReplay` to be false and no call.

### post-item-6 4 — MINOR — The acknowledgement latches have no release other than watched evidence

**Plan, row "Stop agent", and H (server is canon for history).** `stopAcknowledged` is set when the stop reply arrives (`agent-actions.ts:234`) and cleared only when the Agent shows stopping or final (line 170). `acceptedTurn` is cleared only by a later turn in the thread or the Agent (lines 172-176).

**Failure scenario.** The server restores an older state that never records the stop or the accepted turn. The latch stays set until the session ends. Send is off, and for a stop also Stop agent is off, for that lead, with no sentence on screen that says why. This is an edge case of the plan's own rule, so I report it as a limit and not as a defect of the build.

**Fix.** Release each latch when the lead's Agent revision falls below the revision at which the latch was set, or when the thread attempt is replaced.

### post-item-6 5 — MINOR — The visible copy of the real Composer is not covered by a committed test

**Plan, "Refuse attachments ... Label the textarea Message", and A22.** The frozen test mounts only `useRealLeadActions` through `Mounted` and never renders `Composer` (`src/frontend/e2e/support/agent-actions.probe.ts:48-52`). The placeholder and label "Message", the attachment refusal on click, drop and paste, the failed composer lines and the stopped composer lines are checked only by the builder's scratch `composer-smoke.mjs`, which is not in the repository.

**Failure scenario.** A later change to `Composer` restores the resume promise or the drop overlay, or lets a pasted file attach, and no committed test fails. Item 7's integrated spec may cover part of this, which the orchestrator must confirm.

**Fix.** Commit the smoke as a test, or have item 7's integrated spec assert these lines.

### post-item-6 6 — MINOR — The real Composer omits controls that the plan only defers to owner review

**Plan, "The inactive menus, context dash and empty picker presentation await owner review", and the design's sprint 5 lead column table.** The real branch hides the Context button, the Subscription, Model and Effort menus, the context dash, the file picker and the statusline with its Stop agent button (`src/frontend/src/ui.tsx`, Composer, `!leadActions` guards). The plan says to keep controls that have a real action, and none of the hidden controls has one, so the omission is defensible. It is still the owner's call and the builder's result lists it.

**Failure scenario.** The owner expected the menus to show as inert, and the lead column looks emptier than the design table.

**Fix.** Record the omission in the owner review list. No code change unless the owner decides.

### post-item-6 7 — MINOR — `readiness()` writes session state while it is read

**Plan (draft and bookkeeping rules).** `readiness()` clears `stopAcknowledged` and `acceptedTurn` (`agent-actions.ts:170-176`), and it runs during render through `useRealLeadActions`. The writes are idempotent and only move toward the watched truth, so I found no wrong result.

**Failure scenario.** A hidden or unmounted reader (a head menu and a composer of the same lead) clears a latch before the other reader has rendered the same watch update, so the two show different states for one frame.

**Fix.** Move the release into the watch notification path, or document that the writes are idempotent.

## Checks that found nothing

- **Gate.** In a scratch copy of `cdd81ff1` with the checkout's dependencies linked, `pnpm exec playwright test --config src/frontend/playwright.config.ts --reporter=line agent-actions.test.ts` printed `6 passed (19.4s)`. The frozen digests match (`sha256sum -c .foundry/go-rewrite/frozen-s5-web-6.sha256`: both OK).
- **Plan mutations.** I did not rerun the builder's five. I ran five of my own on desktop. Never setting the stop acknowledgement failed with "The acknowledged stop keeps its latch." Never setting the accepted turn failed with "The latch holds after the acknowledgement until the watch shows the turn." Clearing the latch on any thread item failed with the same sentence. Dropping the Agent identity check passed (finding 2). Removing the window check from `replayable` passed (finding 3). The scratch source was restored and matched the saved copy.
- **Sample Composer unchanged.** I built `d513ed2a` and `cdd81ff1` and, in the sample workspace at width 1440, captured the HTML of the composer, composer wrap and statusline on nine routes (a lead, repository and project routes, with and without a draft). The two outputs were byte-identical and the page raised no errors. At width 390 these routes showed no composer in either tree, so that width says nothing here.
- **Lead column changes.** The Message label, the attachment refusal, the missing drop overlay, the removed resume promise and the reuse of the final composers and unavailable feedback are all asked for by the plan's item 6 text. The fixed watched failure reason and "Your draft is kept." follow the plan's rule to reuse the final composers and keep the draft. The omitted menus and context controls are finding 6. No sentence on the real Composer instructs the person: "Your draft is kept." and the reasons are statements, and "Sign in on {machine}" is a button name.
- **Code defects.** No leak, swallowed error or secret in an error text. Every failure goes through `agentActionFailure` and the fixed sentences. The request key is only sent in the `Lgtm-Request-Key` header. Obsolete replies show no toast and do not clear a draft (`currentFeedback`, lines 222-244).

## Not run by me

- The integrated route of item 7 (`agent-views.spec.ts`), the whole frontend suite of 490 tests, the typecheck and the build. The builder reports exit 0 for each.
- The deployed A22 observation under the six-connection browser limit (issue 1766), which the builder assigned to the orchestrator.
- The paired PostgreSQL suite, the private stack `checks-s5.sh` and the whole-tree `check-go.sh`. The orchestrator runs these on the host.

## Grade

8 out of 10.
