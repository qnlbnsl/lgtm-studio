REVISE

The A22 stop walkthrough can record a pass when the website reaches Stopped before the lead's process group exits.

## Findings

### post-item-9 1 · MAJOR · A22 and A6

The walkthrough's two process listings cannot establish that exit preceded the first Stopped state. The guide asks the operator to see Stopping, take the second process listing, and then check the website again. The plan requires Stopped to follow confirmed exit. [Walkthrough](../../../../deploy/test/README-s5.md#L77) · [Item 9](../plan.md#L350) · [Check A6](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L771)

If the website jumps to Stopped just after the operator sees Stopping and the group exits while the operator switches to the terminal, an empty listing and a later Stopped screen satisfy the recorded observations. Starting a verification lead afterward establishes eventual checkout availability.

Have the operator capture the exact lead's process group and observe group liveness alongside the browser state across the stop. Require evidence of the transition order and mark the order pending when the observations cannot establish it.

### post-item-9 2 · MINOR · plan

The checker counts ordered labels that are invisible in the rendered walkthrough. Its line scanner tracks code fences and headings, then counts any matching numbered label in the active section. It does not track multiline Markdown comments. [Checker](../../../../deploy/test/checks-s5-guide-test.sh#L21) · [Required labels](../plan.md#L346)

In a scratch copy, wrapping steps 2 through 7 of A22 in a multiline comment hid all six checkpoints from the reader while the original checker still exited zero.

Count visible ordered-list steps in the two sections. Add a regression that hides the browser steps in a comment and expects the browser-order diagnostic.

### post-item-9 3 · MINOR · plan

The four frozen cases can pass with a checker that never requires First answer. They remove only Native service start and Reload the project, and the order case moves only Reload the project. [Label table](../../../../deploy/test/checks-s5-guide-test.sh#L16) · [Fixture construction](../../../../deploy/test/checks-s5-guide-test.sh#L69) · [Frozen case list](../../../../deploy/test/checks-s5-guide-test.sh#L125) · [Required labels](../plan.md#L346)

I removed First answer from the checker's expected label table in scratch. All four cases still passed, and the mutated checker accepted the actual guide with the First answer step removed. The original checker rejected that copy with the required browser-order diagnostic.

Keep the frozen cases and add a missing-step control for each remaining required browser label.

### post-item-9 4 · MINOR · seam 12 and plan

The guide links the Runner's preflight observations but omits the link to the executable procedure. The linked record describes a past run. Runner's plan gives the operator the temporary native service steps, directory check, digest control, and teardown. Stack's plan requires the guide to link that procedure. [Guide link](../../../../deploy/test/README-s5.md#L25) · [Preflight record](../../go-s5-client-runner/preflight.md#L7) · [Runner procedure](../../go-s5-client-runner/plan.md#L147) · [Stack requirement](../plan.md#L348)

An operator rerunning the pending macOS preflight can follow the guide and record a signed-in answer from a normal installed session without running the separate pinned-recipe procedure.

Link directly to the Runner procedure and retain the existing link for recording platform results.

## Post-build scenarios and verification

I found no `UNREVIEWED FIX` marker for item 9 and no “Not reviewed before the build” section in the newest register. The separate A22 scenario in the post-build list remains pending on the owner's deployment after the private smoke. In the sandbox, the process listing command from the guide exited zero. That established that the command runs locally. The native package and platform, saved answers and cancellation note at the original address, exit order, checkout release, and deployed R14 observations remain owner evidence. [Review register](round-1-findings.md) · [Post-build scenario](../plan.md#L500) · [Owner assignment](../../../epics/go-rewrite/sprint-5-seams.md#L209)

The working files matched the assigned commit `77949efd`. `bash -n deploy/test/checks-s5-guide-test.sh` and `bash deploy/test/checks-s5-guide-test.sh --check deploy/test/README-s5.md` both exited zero without output. The planned command `bash deploy/test/checks-s5-guide-test.sh` exited zero and printed the following.

```text
1..4
ok 1 - complete
ok 2 - missing-native-start
ok 3 - missing-reload
ok 4 - reordered-reload
```

In scratch, I kept the headings and ran the original checker against three copies of the actual guide. Removing Native service start exited 1 and printed `The guide lacks the native service start evidence step.` Removing Reload the project or moving it before Idle after cancel each exited 1 and printed `The guide lacks the required browser evidence order.` An order-insensitive checker failed the frozen `reordered-reload` case with exit 1. The untouched checker still accepted the untouched guide after the trials.

By reading, the guide covers the two R14 entry points, the saved folder after reload, two complete answers, separate cancellation, idle, and the saved thread after reload. It also calls for checking plain shell text, an unavailable view, and the stopped composer and Resume action. It checks the sign-in action if a failed lead offers it. The History design leaves this owner sequence in place. [Repository walkthrough](../../../../deploy/test/README-s5.md#L39) · [Visible checks](../../../../deploy/test/README-s5.md#L94) · [Scope of the History changes](../../../../docs/specs/2026-11-28-server-authority-on-history-design.md#L145)

The shared commands `bash -n deploy/test/checks-s5.sh` and `bash deploy/test/checks-s5.sh --assertions` each exited 127 because the launcher was absent. The deployed test source was also absent, so I did not invoke `go test ./src/linktest -run '^$` to compile unrelated tests. The shared launcher, deployed test compilation, and `bash deploy/test/checks-s5.sh "$candidate"` remain with the orchestrator's private stack run. [Shared verification](../plan.md#L361)

Grade 7/10.
