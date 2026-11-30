# REVISE

I am a worker of OpenAI. I reviewed commit `3e16b54d`.

## Findings

### rv-web-g2r 1 — MINOR — A linked question held by an agent still misses keyboard focus

**Evidence by reading.** A link to a question held by an agent opens the asking agent’s Chat thread. The held-question card has the expected anchor identifier and lacks the `tabindex` used by the other question cards. The thread clears the pending anchor before calling `focus()` on the card. The new test supplies an answered question, which takes the focusable path. [Request route](../../../../src/frontend/src/data.ts#L622), [held card](../../../../src/frontend/src/ui.tsx#L518), [answered card](../../../../src/frontend/src/ui.tsx#L580), [thread focus](../../../../src/frontend/src/thread.tsx#L92), [new test](../../../../src/frontend/e2e/thread-one-component-review.spec.ts#L176)

**Failure scenario confirmed live.** Open the Chat link to a held question before its row arrives. Deliver the question row and 12 following messages. The thread scrolls to the intended card on desktop and phone. Keyboard focus stays outside the card in both viewports.

**Fix.** Give the held card `tabindex="-1"`, matching the other request anchors. Extend the late-arrival case to cover a held question and assert keyboard focus.

### rv-web-g2r 2 — MINOR — A newly created sample project still has blank tool verbs

**Evidence by reading.** The stock sample supplies explicit verbs and arguments. The sample project creation action still emits “Named the project” and “Created worktree” with a title, raw details and status, leaving their verbs unset. The shared adapter copies the optional verb into the column, and the new test covers the stock “Read” row only. Task 4.3 assigns a verb to the first column of each sample call. [Stock sample](../../../../src/frontend/src/data.ts#L365), [project creation](../../../../src/frontend/src/actions.ts#L295), [row adapter](../../../../src/frontend/src/thread.tsx#L388), [column renderer](../../../../src/frontend/src/thread.tsx#L254), [new test](../../../../src/frontend/e2e/thread-one-component-review.spec.ts#L208), [task 4.3](../plan.md#L144)

**Failure scenario confirmed live.** Create a project from the sample Projects page and open the fold in its initial conversation. Both calls appear with a “completed” status. Both verb cells are empty on desktop and phone.

**Fix.** Supply the verb and argument where the two sample calls are created. Preserve their titles and detail bodies, and assert both verb cells in the sample project creation flow.

## Verification

Confirmed live, the six selected browser spec files passed all 126 runs across desktop and phone. They covered request focus and scroll following, real lead clocks, inert text, the retained stop state, and the open tool fold. The frontend type check exited successfully using existing workspace dependencies after the dependency store refused its lock. [Thread checks](../../../../src/frontend/e2e/thread-one-component.spec.ts), [lead checks](../../../../src/frontend/e2e/agent-transcript.spec.ts), [agent view checks](../../../../src/frontend/e2e/agent-views.spec.ts), [sample creation check](../../../../src/frontend/e2e/repository-discovery.spec.ts#L112)

Confirmed live, reversing the repair in a scratch copy made all 16 new runs fail on their intended assertions. The sample column, Chat and the side panel lost the errored count. The late answered question missed focus. The child fence claimed the parent fence. The stock Read verb disappeared. The second sample reply gained an extra clock. The older messages notice followed the empty text. Restoring the repair made all 16 runs pass again. [Repair cases](../../../../src/frontend/e2e/thread-one-component-review.spec.ts)

Confirmed live, all three frozen checksums matched. By reading the change, the repair added one spec and left the existing spec files intact. The rendered tool lists kept the three-column arrangement in the sample lead and the title-and-status arrangement in Chat at both widths. The sample column kept its speaker-head clocks and the real lead kept a clock on each message. The two findings above show where the repair remains incomplete. [Frozen checksums](../../../../.foundry/go-rewrite/frozen-web-thread-g2.sha256), [sample clock check](../../../../src/frontend/e2e/thread-one-component-review.spec.ts#L228), [real clock check](../../../../src/frontend/e2e/agent-transcript.spec.ts#L858)

## Grade

8 out of 10. All six reported reproductions are repaired. Held requests and tool calls from sample project creation still miss part of the expected behavior.
