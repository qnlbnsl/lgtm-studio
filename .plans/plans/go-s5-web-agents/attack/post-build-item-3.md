# SHIP

The frozen browser test accepts a resolver that returns a withdrawn model when the explicit model is submitted with the harness's default effort.

## Findings

### post-item-3 1. MINOR. The test misses a withdrawn model with no explicit effort.

The plan requires every explicitly withdrawn model to remain unavailable until the person changes the selection. The frozen test withdraws `model-z` and checks it with the explicit effort `precise`. It tests omitted effort with a retained model only. In the scratch copy, requiring an explicit effort before rejecting an unknown model let both frozen test instances pass. The production resolver correctly rejects the withdrawn model regardless of effort. [Plan](../plan.md#L161) [Frozen assertions](../../../../src/frontend/e2e/agent-choices.test.ts#L140) [Resolver](../../../../src/frontend/src/project-lead.tsx#L40)

If a person chooses `model-z` and leaves effort at Harness default, the mutated resolver returns that model after the watch withdraws it. A fresh project request could then carry an unavailable model and receive a refusal. Add an assertion that the resolver returns `undefined` for the withdrawn model with `effortId` omitted, and verify that the same mutation fails at both widths. The production resolver needs no change for this finding.

## Grade

9 out of 10.

## What changed on screen

Nothing a person sees on a screen changed. The committed screen references and New project dialog had no diff. The two production builds contained the same 20 files, and all 20 were byte-identical. The comparison used the same archived tree with the sole changed source file taken from each side of the item commit. The new helpers are reached by the browser test probe. The rendered dialog still calls the existing picker. [New project dialog](../../../../src/frontend/src/dialogs.tsx#L170) [Existing picker](../../../../src/frontend/src/project-lead.tsx#L54) [Test probe](../../../../src/frontend/e2e/support/agent-choices.probe.ts#L18)

## Post-build scenarios and design

By reading, the unreviewed mechanisms in the plan and register belong to items 4 and 7. The item 3 portion of the collection-replacement scenario ran at both widths. A restarted choice watch withheld old records until its replacement snapshot arrived. An empty replacement removed the old options, and a later save restored choices only for its own machine. [Review register](round-1-findings.md#L12) [Post-build scenarios](../plan.md#L357) [Replacement test](../../../../src/frontend/e2e/agent-choices.test.ts#L173)

By reading, the resolver takes the current choice snapshot, keeps the selected machine's signed-in Claude Code records in server order, honors cut lists, and checks effort against the explicit model or the default model as appropriate. It preserves optional field presence and returns Automatic review for standalone startup. The existing embedded picker still reads the engine preference. The resolver is synchronous and does no logging, resource acquisition, or writes. The item 3 portions of checks A13 and A18 agree with the plan and the permission decision dated 2026-11-28. The builder's result assigns the picker events, the derived subscription identity and the decoded creation request to item 4. [Resolver](../../../../src/frontend/src/project-lead.tsx#L25) [Current choice snapshot](../../../../src/frontend/src/server/agent-records.ts#L190) [Running-agent checks](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L778) [Permission decision](../decisions.md#L30) [Builder's result](../../../../.foundry/go-rewrite/results/s5-web-3-build.md#L13) [Item 4 request](../plan.md#L177)

## Commands and results

The plan's `pnpm exec playwright test --config src/frontend/playwright.config.ts agent-choices.test.ts` ran against the archived item commit with Node.js 26.13.0, a line reporter and scratch output. It exited zero with `2 passed (6.1s)`. The package manager emitted an install-lock warning on the read-only store and continued with the copied dependencies. The installed Playwright executable repeated the gate without that warning and printed `2 passed (7.8s)`. Frontend type checking exited zero, both frozen file digests printed `OK`, and the commit's whitespace check exited zero. [Item gate](../plan.md#L340) [Frozen file digests](../../../../.foundry/go-rewrite/frozen-s5-web-3.sha256)

| Independent scratch trial | Result at desktop and phone widths |
|---|---|
| Return Full access for standalone startup. | The command exited one with `2 failed`. The permission assertion expected 4 and received 5. |
| Accept the explicit selection for the withdrawn model. | The command exited one with `2 failed`. The withdrawal assertion received the withdrawn model and its old effort. |
| Accept a withdrawn model only when effort is omitted. | The command exited zero with `2 passed (6.0s)`. |

The orchestrator owns the paired suite, `deploy/test/with-postgres.sh -- go test -race -count=1 -timeout 25m -v ./src/linktest/...`, and the whole-tree gate, `deploy/test/with-postgres.sh -- bash scripts/check-go.sh`. Neither host gate nor the private cutover command, `deploy/test/checks-s5.sh --cutover <candidate-commit>`, ran in this browser review. [Website host gates](../plan.md#L353) [Joint cutover gates](../../../epics/go-rewrite/sprint-5-seams.md#L173)
