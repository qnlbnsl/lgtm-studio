# REVISE

I am a worker of OpenAI (Codex).

Reopening the conversation during a reconnect can enable “Stop agent” after the website has already received a newer record that says the lead is stopping.

## Findings

### rr-web-g1r 1 — MAJOR — The stop cache can miss an update while the conversation is hidden

Decision 17 requires the stop control to retain agents watch evidence across a reconnect and discard the lead when a fresh snapshot omits it. [Decision 17](../decisions.md#L22)

**Evidence by reading.** The agents watch applies changes to its records while the project is open. Hiding the conversation unmounts `RealLeadColumn`. Only `readiness` copies a current agents record into the session's stop cache. During a reconnect, `currentLead` has no initialized attempt to return, so a reopened column uses the old cache. A snapshot without the lead takes the project out of the display projection before the column can read the empty record. The removal test observes the menu and trigger disappearing. [Agents watch](../../../../src/frontend/src/server/agent-records.ts#L114), [column mounting](../../../../src/frontend/src/screens/mission.tsx#L715), [stop cache](../../../../src/frontend/src/server/agent-actions.ts#L167), [current lead](../../../../src/frontend/src/server/agent-records.ts#L180), [project projection](../../../../src/frontend/src/server/agent-records.ts#L71), [removal test](../../../../src/frontend/e2e/agent-transcript.spec.ts#L702)

**Failure scenario.** Show an idle lead, then hide the conversation. The agents watch receives a newer record with `stopping: true` and disconnects. Reopen the conversation before the replacement snapshot arrives. “Stop agent” is enabled from the cached idle record and can send a redundant request. [Conversation toggle](../../../../src/frontend/src/screens/mission.tsx#L657), [stop availability](../../../../src/frontend/src/server/agent-actions.ts#L197), [stop dispatch](../../../../src/frontend/src/server/agent-actions.ts#L281)

**Fix.** Read retained stop evidence from the session's agents records, where accepted changes and snapshot omissions already update the map. Keep the initialized-record checks for send and cancel. Add a reconnect case that delivers the stopping record while the conversation is hidden. [Record changes](../../../../src/frontend/src/server/agent-records.ts#L39), [send and cancel checks](../../../../src/frontend/src/server/agent-actions.ts#L187)

### rr-web-g1r 2 — MINOR — An unfinished list fence can swallow the next bullet

Decision 18 requires an unfinished indented fence to render as code. Unit 2 also preserves list formatting in both modes. [Decision 18](../decisions.md#L23), [Unit 2](../plan.md#L90)

**Evidence by reading.** `readList` hands an indented fence to `readFence`. The fence reader consumes lines until it finds a matching marker or reaches the end of the message. The prior list reader broke out at a sibling bullet at the same indentation, in `src/frontend/src/ui.tsx` at line 124 of `92ece1eb`. The new test closes the fence before adding prose, and its code locator searches the whole message. [Fence reader](../../../../src/frontend/src/ui.tsx#L116), [list reader](../../../../src/frontend/src/ui.tsx#L136), [growth test](../../../../src/frontend/e2e/agent-transcript.spec.ts#L747)

**Failure scenario.** A message has a “Build” bullet, an indented opening fence and code line, then an unindented “Verify” bullet before any closing fence. The repair puts “Verify” inside the code block and loses the second list item. In active mode, “Paste in terminal” also includes that bullet if the fence names a shell. [Fence body and terminal action](../../../../src/frontend/src/ui.tsx#L122)

**Fix.** Give a nested fence the indentation boundary of its containing list item. Return control to the list reader when a nonblank line leaves that item. Assert that the code belongs to the first item and that the second item stays visible while the fence is unfinished.

## Status of the assigned findings

- **Open.** `post-g1 1`, Stop loses its last known state when the thread is behind. Confirmed live, a continuously visible menu now survives when the thread is loading or behind, and a fresh snapshot without the lead removes the menu. Record retention still depends on the column rendering, as detailed in `rr-web-g1r 1`. [Reconnect and removal tests](../../../../src/frontend/e2e/agent-transcript.spec.ts#L634), [stop record selection](../../../../src/frontend/src/server/agent-actions.ts#L175)
- **Closed.** `post-g1 2`, A code fence beneath a bullet becomes list text. Confirmed live, the reported one-bullet case renders code with relative indentation before and after the closing marker. By reading, both modes share the parser and the terminal action remains available only to active callers. Finding `rr-web-g1r 2` documents the regression at an item boundary. [Fence reader](../../../../src/frontend/src/ui.tsx#L104), [growth test](../../../../src/frontend/e2e/agent-transcript.spec.ts#L747)
- **Closed.** `post-g1 3`, The sample can show Codex in both controls that the plan labels Claude Code. Confirmed live, the sample shows “Claude Code” and “Max” initially and “Codex” and “Pro” after a harness change. The real dialog's two “Claude Code” labels still pass their separate check. [Sample controls](../../../../src/frontend/src/project-lead.tsx#L120), [real controls](../../../../src/frontend/src/dialogs.tsx#L508), [label tests](../../../../src/frontend/e2e/agent-create.spec.ts#L1527)

## Verification

Confirmed live in a scratch export of `33729f1e^` (`92ece1eb`), all five repair cases from `d6e10be5` failed at the expected assertions in both viewports, for 10 expected failures. Before the first thread snapshot, the lead menu disappeared during the reconnect. With a newer stopping record, the stop control became enabled during the reconnect. The removal case failed at the assertion that the menu stays open before the replacement snapshot. Both fence assertions found zero code blocks. Subscription showed “Claude Code” and then “Codex” where the test expected “Max” and “Pro”. [Reconnect assertions](../../../../src/frontend/e2e/agent-transcript.spec.ts#L647), [stopping assertion](../../../../src/frontend/e2e/agent-transcript.spec.ts#L675), [removal assertions](../../../../src/frontend/e2e/agent-transcript.spec.ts#L697), [fence assertions](../../../../src/frontend/e2e/agent-transcript.spec.ts#L757), [subscription assertions](../../../../src/frontend/e2e/agent-create.spec.ts#L1550)

Confirmed live at `33729f1e`, the two changed browser specs passed 150 cases with four workers. One pre-existing case was skipped in each viewport. The frontend type check exited zero. Both checks used the copied dependencies after the dependency store's read-only filesystem refused the install lock. [Pre-existing skip](../../../../src/frontend/e2e/agent-create.spec.ts#L1158)

## Grade

7 out of 10. The repair has one major finding and one minor finding.
