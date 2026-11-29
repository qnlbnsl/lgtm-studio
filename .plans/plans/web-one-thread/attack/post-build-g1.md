# REVISE

The lead's open Agent actions menu still closes if the agents watch reconnects before the first thread snapshot arrives.

## Findings

### post-g1 1 — MAJOR — Stop loses its last known state when the thread is behind

**Rule.** Plan unit 1 and decision 5 of 2026-11-29 say the menu stays open and Stop agent keeps its last known availability during the reconnect. [Plan, line 74](../plan.md#L74) · [Decisions, line 9](../decisions.md#L9)

**Evidence by reading.** `readiness` uses the current agents record to show and enable Stop agent. When the agents watch ends, it falls back to `view.eligibleAgent`. That record starts empty and can only be populated when the thread watch has initialized and reached the record's revision. When `showStop` becomes false, `RealLeadColumn` unmounts the menu and loses its open state. [agent-actions.ts, line 164](../../../../src/frontend/src/server/agent-actions.ts#L164) · [agent-thread.ts, line 14](../../../../src/frontend/src/server/agent-thread.ts#L14) · [agent-thread.ts, line 61](../../../../src/frontend/src/server/agent-thread.ts#L61) · [mission.tsx, line 504](../../../../src/frontend/src/screens/mission.tsx#L504)

**Failure scenario.** The agents watch reports an idle lead while its first thread snapshot is still pending. The owner opens Agent actions and the agents watch disconnects. The menu disappears and returns closed when the agents snapshot arrives. The same change of source can re-enable Stop agent if the latest record says it is already stopping while the eligible record still says idle. The frozen suite accepts this implementation. One test confirms that Stop agent is available without the thread, and the reconnect test sends a matching thread snapshot before it opens the menu. [agent-views.spec.ts, line 932](../../../../src/frontend/e2e/agent-views.spec.ts#L932) · [agent-transcript.spec.ts, line 609](../../../../src/frontend/e2e/agent-transcript.spec.ts#L609)

**Fix.** Retain the last agents record used for Stop across a reconnect, including while the thread is loading or behind. Clear the retained record when a fresh snapshot removes the lead or the session changes. Add a reconnect case with the first thread snapshot withheld and another with a newer stopping record.

### post-g1 2 — MINOR — A code fence beneath a bullet becomes list text

**Rule.** Plan unit 2 requires fenced code to render as code during streaming. [Plan, line 90](../plan.md#L90)

**Evidence by reading.** `Rich` reads an indented, non-list line beneath a bullet as a continuation and trims it before inline parsing. It consumes the opening marker, the body and any closing marker before the outer fence handler can see them. The removed lead formatter recognized indented fences. The frozen growth test puts its fence after a blank line. [ui.tsx, line 114](../../../../src/frontend/src/ui.tsx#L114) · [ui.tsx, line 134](../../../../src/frontend/src/ui.tsx#L134) · [agent-transcript.spec.ts, line 653](../../../../src/frontend/e2e/agent-transcript.spec.ts#L653)

**Failure scenario.** A lead replies with a bullet that introduces a fenced shell snippet, with the fence indented under the bullet on the following line. The snippet renders as prose and loses its indentation while it grows and after the fence closes.

**Fix.** Recognize a fence before consuming an indented list continuation. Render the body as code with its relative indentation and cover both the unfinished and closed forms.

### post-g1 3 — MINOR — The sample can show Codex in both controls that the plan labels Claude Code

**Rule.** Plan unit 7.1 and decision 6 of 2026-11-29 approve “Claude Code” on both New project dialogs. [Plan, line 177](../plan.md#L177) · [Decisions, line 10](../decisions.md#L10)

**Evidence by reading and confirmed live in the scratch copy.** The builder explains that both compatibility triggers show the selected harness name. The sample includes a usable Codex subscription, and the Harness menu allows choosing it. With Codex set as the sample's initial selection in scratch data, the unchanged frozen sample case received “Codex” for both controls on desktop and phone. The baseline covers the initial Claude Code selection. [Builder's result](../../../../.foundry/go-rewrite/results/web-thread-g1-build.md#where-the-plan-was-unclear-and-what-i-chose) · [project-lead.tsx, line 114](../../../../src/frontend/src/project-lead.tsx#L114) · [data.ts, line 71](../../../../src/frontend/src/data.ts#L71) · [agent-create.spec.ts, line 1542](../../../../src/frontend/e2e/agent-create.spec.ts#L1542)

**Failure scenario.** A reader selects Codex in the sample dialog. Both triggers then display “Codex”, including the Subscription trigger, which the plan says should display “Claude Code”.

**Fix.** Resolve the approved wording for the sample's selectable harnesses and test the agreed wording after a harness change. Keep the displayed choice consistent with the harness the form submits.

## Verification of the five website units

I reviewed units 1, 2, 5, 6 and 7 at `6684d4bb`. The specified implementation diff contains no test changes because the tests were already present at its base. I read the tests separately in `045dd5e3` and verified that all six frozen file hashes match. The plan and newest review register contain no marked unreviewed fixes or separate post-build scenarios for these units. The plan's guardrails and decisions governed the website review.

The frontend typecheck printed `$ tsc --noEmit` and exited zero. The scoped browser run printed `178 passed (3.0m)` and `2 skipped`, then exited zero. The same pre-existing `fixme` case accounts for one skip in each viewport. The typecheck fixture was compiled by `rich-mode.test.ts`. The package manager warned that the dependency store was read-only and then ran both commands with the copied dependencies. [Skipped case, line 1158](../../../../src/frontend/e2e/agent-create.spec.ts#L1158)

```text
pnpm --filter @lgtm/frontend typecheck
pnpm exec playwright test --config src/frontend/playwright.config.ts --reporter=line --workers=2 agent-actions.test.ts agent-create.spec.ts agent-transcript.spec.ts agent-views.spec.ts rich-mode.test.ts fixtures/rich-mode.tsx
```

The scoped baseline exercised the reconnect menu once the thread was ready and the usual refusal after a stop sent during the gap. It exercised formatting, literal references and unfinished code. It checked that the older-items notice was first for a truncated window and absent for a complete one. It opened the End result links, checked counts and repository isolation, and found the existing empty statement. The four text checks passed for the covered states. The checklist records the real project list. [Website checklist, line 174](../../../../docs/website-checklist.md#L174)

The test writer's reference-link mutation failed at the frozen inert-message assertion in both viewports. It expected zero matching elements and received two. Both cases passed in the baseline. The separate sample selection experiment also failed in both viewports at the two label assertions, as recorded in post-g1 3. [Mutation notes](../../../../.foundry/go-rewrite/results/web-thread-g1-tests.md#verification-of-the-reference-link-mutation) · [agent-transcript.spec.ts, line 690](../../../../src/frontend/e2e/agent-transcript.spec.ts#L690)

## Grade

7 out of 10.
