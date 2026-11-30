# SHIP

I am a worker of OpenAI. I reviewed commit `056526c5` on 2026-11-30. The review nonce is `rv-c6n4`.

## rv-client-item-r 1 — MINOR — The plan leaves the reply tests' coverage implicit

By reading, the frozen test calls a wrapper that supplies its own reservation. The new test drives the production Agent Client Protocol session reader and covers the reservation at the byte boundary. A maintainer who runs only the frozen test after changing the production reservation can miss a regression. Confirmed live, omitting the production lookahead left the frozen test green and made both new boundary cases fail. Record the scope of both tests in item 6 of the plan. [Frozen caller](../../../../src/client/internal/runner/output_test.go#L54) · [Production boundary test](../../../../src/client/internal/runner/acp_session_reply_test.go#L80) · [Plan](../plan.md#L224)

## The four repairs

- Confirmed live, the session answered the permission request at a full tool table, recorded the full subject, reported a later tool completion and finished the turn. All three cases failed against the parent. Holding the room through note recording failed the untitled-start case. Putting the title back inside the note record failed the escaped-title case. By reading, the permission path releases the room after parsing even when parsing fails, and recording errors reach the session reader. [Permission path](../../../../src/client/internal/runner/acp_wire.go#L751) · [Test](../../../../src/client/internal/runner/acp_permission_capacity_test.go#L19)
- Confirmed live, the ledger test delivered all 640 reports for 320 calls and retained exactly 28,944 bytes before reset. Omitting the reused-slot charge drove it below zero. Omitting the trim release made it refuse 428 reports. [Ledger assertions](../../../../src/client/internal/runner/output_tool_ledger_test.go#L43)
- Confirmed live, cancelling a call with a queued reply returned the ledger to 5,120 bytes and the next call received its own reply. Removing the drain retained 65,408 bytes and the next call failed. [Cancellation assertions](../../../../src/client/internal/runner/acp_session_reply_test.go#L40)
- Confirmed live, the session returned the complete 60,288-byte reply and refused the reply one byte larger. Both cases reached exactly 65,536 bytes of charged storage. [Boundary assertions](../../../../src/client/internal/runner/acp_session_reply_test.go#L83)

The four new tests passed ten runs under the race detector. The existing runner checks for permissions, output bounds and adapter pins passed, as did both application adapter-wiring tests. All eight frozen file hashes matched. The client-to-link test stopped before the client started because the sandbox root directory failed the state folder's owner check. It stopped at the same point with the parent code. [State folder check](../../../../src/client/internal/state/folder.go#L166)

## Grade

9 out of 10.
