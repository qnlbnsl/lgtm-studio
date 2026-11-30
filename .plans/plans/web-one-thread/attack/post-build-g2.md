# REVISE

I am a worker of OpenAI. I reviewed commit `13389c52`.

## Findings

### rv-web-g2 1 — MAJOR — The Chat fold hides failed calls

**Evidence by reading.** The tool event schema allows the status `failed`, and the embedded website's mapper copies that status into the thread item. The shared thread maps every item of type `tools` to `errored: false`. The fold counts only rows whose errored flag is true. The frozen sample fold test supplies two calls with no failed status. [Tool event schema](../../../../packages/contracts/src/events.ts#L126), [embedded mapping](../../../../packages/studio/src/chatTools.ts#L96), [shared mapping](../../../../src/frontend/src/thread.tsx#L370), [fold count](../../../../src/frontend/src/thread.tsx#L214), [test fixture](../../../../src/frontend/e2e/thread-one-component.spec.ts#L318)

**Failure scenario confirmed live.** Give Chat two adjacent calls and set the first call's status to `failed`. The summary reads “2 tool calls · Search the fixture” in both viewports. Unit 4 requires the suffix “· 1 errored.” [Unit 4](../plan.md#L143)

**Fix.** Derive the errored flag from the source status when adapting tool rows. Exercise a failed call in the Chat and side panel fold tests.

### rv-web-g2 2 — MAJOR — Chat skips a linked request that arrives after the thread mounts

**Evidence by reading.** Chat passes the request identifier from its address while its effect loads thread history. The focus effect searches for the target when the agent or identifier changes, and an absent target sends the reader to the end. Later rows leave both dependencies unchanged. The frozen focus test supplies the request row in the initial history. [Chat watch](../../../../src/frontend/src/screens/chat.tsx#L87), [focus property](../../../../src/frontend/src/screens/chat.tsx#L119), [history read](../../../../src/frontend/src/live/chat.ts#L152), [focus effect](../../../../src/frontend/src/thread.tsx#L75), [focus test](../../../../src/frontend/e2e/thread-one-component.spec.ts#L222)

**Failure scenario confirmed live.** Open a Chat address with a request identifier. Deliver its row after the thread mounts. The request card appears and remains unfocused in both viewports. Criterion 3c requires Chat to land on the requested card. [Criterion 3c](../plan.md#L134)

**Fix.** Defer the initial focus jump until the requested row appears. Complete it once per opening or address change so “Latest” can resume following. Add a test that delays delivery of the row.

### rv-web-g2 3 — MINOR — A fence can still escape to the wrong list item

**Evidence by reading.** The fence reader checks for a closing marker before respecting the list item's indentation boundary. The list reader also accepts any indented fence before checking whether that indentation belongs to the current item. The frozen repair test exercises an unindented sibling bullet. [Fence boundary](../../../../src/frontend/src/ui.tsx#L117), [list reader](../../../../src/frontend/src/ui.tsx#L140), [repair test](../../../../src/frontend/e2e/agent-transcript.spec.ts#L839)

**Failure scenario confirmed live.** Start an unfinished code fence under a child bullet. Follow it with a separate fence indented under the parent bullet. The browser finds no code block for the parent's fence in either viewport. [Prior finding](post-build-rr-web-g1r.md#L19)

**Fix.** Return an outdented nonblank line to the enclosing parser before interpreting it as a fence marker. Require a list continuation or fence opening to be indented beyond the current bullet. Exercise an ancestor fence and a sibling bullet.

### rv-web-g2 4 — MINOR — The sample tool list leaves the verb column empty

**Evidence by reading.** The stock sample preserves the verb of a read or search in the tool item's `raw` field. The renderer's first column reads `verb`, which the sample tool adapter leaves unset. The frozen fold tests check title, status and details on fixtures without a distinct verb. [Sample conversion](../../../../src/frontend/src/data.ts#L365), [row adapter](../../../../src/frontend/src/thread.tsx#L370), [column renderer](../../../../src/frontend/src/thread.tsx#L237), [fold test](../../../../src/frontend/e2e/thread-one-component.spec.ts#L327)

**Failure scenario confirmed live.** Open the first tool fold in the stock Agent console project. The “Read app.tsx” row has an empty first column in both viewports. Task 4.3 assigns the verb to that column. [Task 4.3](../plan.md#L144)

**Fix.** Carry the sample verb explicitly from the source into its tool row. Preserve the existing raw command or details for the caret. Assert the first column on the stock sample.

### rv-web-g2 5 — MINOR — The shared renderer adds clocks to the approved sample layout

**Evidence by reading.** The new column adds a clock beneath any message whose speaker head is suppressed. The builder records the change, while the plan adds a clock to each message of a real lead and preserves the approved sample layout. [Column renderer](../../../../src/frontend/src/thread.tsx#L145), [builder's account](../../../../.foundry/go-rewrite/results/web-thread-g2-build.md#L144), [plan overview](../plan.md#L24), [criterion 3d](../plan.md#L135), [visible website guardrail](../plan.md#L215)

**Failure scenario confirmed live.** Put two consecutive replies from the same speaker in the sample project's lead column. The second reply gains a clock beneath its text in both viewports.

**Fix.** Carry the real lead's per-message clock requirement into the shared row data. Preserve the sample column's existing clocks in the speaker heads.

### rv-web-g2 6 — MINOR — An empty visible window puts the older messages notice second

**Evidence by reading.** The real lead adapter prepends the older messages row and skips unknown notes. The renderer inserts the empty placeholder ahead of all rows when it sees only the older messages or working rows. The frozen older messages test supplies a visible reply. [Real lead adapter](../../../../src/frontend/src/screens/mission.tsx#L372), [empty placeholder](../../../../src/frontend/src/thread.tsx#L95), [row order](../../../../src/frontend/src/thread.tsx#L108), [older messages test](../../../../src/frontend/e2e/agent-transcript.spec.ts#L792)

**Failure scenario confirmed live.** Send a truncated thread snapshot whose sole item has an unknown note kind. The first row says “No messages” and the older messages notice comes next in both viewports. Unit 5 requires the notice first. [Unit 5](../plan.md#L157)

**Fix.** Render the older messages notice before the empty placeholder. Add the truncated window with no renderable items to the order assertion.

## Verification

Confirmed live at `13389c52`, the six selected spec files passed all 120 runs with two workers. The frontend type check exited zero. The dependency store refused its install lock, so the commands used the copied workspace dependencies. The six additional probes reproduced the findings in both viewports.

Confirmed live in the scratch copy, restoring the frontend source from the parent implementation made all 30 group 2 test runs fail. The stop case specifically reported an enabled action after reopening during a reconnect. The fence case reported that “Verify” disappeared as a sibling and appeared inside the command. The committed change fixes both tested cases. [Stop test](../../../../src/frontend/e2e/agent-transcript.spec.ts#L812), [fence test](../../../../src/frontend/e2e/agent-transcript.spec.ts#L839)

By reading, the only test-file change in the reviewed commit is the authorized locator that excludes the new thread working mark while preserving the exact status lookup. The three group 2 frozen checksums matched. Confirmed live, removing only the header's “Working” text made both affected cases fail in both viewports with the thread working mark still present. Restoring the header made all four runs pass. [Frozen locator](../../../../src/frontend/e2e/agent-views.spec.ts#L140), [header status](../../../../src/frontend/src/screens/mission.tsx#L415), [thread working mark](../../../../src/frontend/src/screens/mission.tsx#L400)

## Grade

6 out of 10. The shared renderer and stop retention pass the assigned checks. The missing error count, missed request focus and four smaller defects require revision.
