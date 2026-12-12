# Keep proposed additions visible during planning

This note reconciles the December 2 working draft with the server on 2026-12-12.
The proposed rules below need agreement before implementation.
They apply in all [deployment modes](../modes.md).
The server owns the decisions even when a different client runs each reviewer.

## What the server already checks

The [review service](../../src/server/internal/reviews/reviews.go#L330) checks for a stuck series, an open round, owner approval and the configured number of full rounds.
After the full rounds, an unresolved major finding or blocker can justify another round.
The [sprint gate](../../src/server/internal/workflow/gates.go#L98) also checks for a missing product review where the sprint delivers an end result.
Keep those checks separate from the proposed changes to planning.

## What the December 2 draft would add

- Mark each end result as requested by the owner or proposed by an agent. Show the failure it would prevent, the ongoing work it would create for the owner and whether it could be added later.
- Let the owner drop a proposed addition and preserve the exclusion. Make new proposals visible after agreement. Decide which protective changes may proceed immediately and which costs always require approval.
- Ask the reviewer which parts could be removed. Try removing an unnecessary addition before adding another command, setting or approval.
- Try one full plan review, another only for unresolved blockers, and owner approval before a third. Keep product reviews under their own rules. A major defect in built code still deserves verification.
- Group repeated findings by the end result they affect. Show plan size by round and warn when it more than doubles. A plan supplied as a file path needs a reliable measurement before the comparison can be made.

## How to check the result

Give the planner a small request and have it propose an extra approval step.
The owner should be able to accept the requested outcome and reject the extra step.
A later reviewer should see that decision.
A wording change should not restart a full review.
A product defect should still trigger the applicable product checks.
Repeat after the conversation has been compacted and after the lead has moved to another client.
