# How the server keeps planning decisions

The implementation decision on 2026-12-12 applies in all [deployment modes](../../../../docs/modes.md).
The server keeps these decisions for the project.
A conversation summary or a change of runner cannot replace them.

## What needs approval

The lead can make a reversible implementation choice within the agreed work if it adds no cost or maintenance for the owner.
The lead reports that choice.
A new outcome, command, setting, approval step or cost needs an explicit decision.
The lead marks each addition as proposed.
Each proposal explains what could fail, the work the owner would take on and whether it can wait.

The owner accepts or drops each pending proposal in the same revision of the end result.
The server saves the exact text and rationale with the decision.
Dropping a proposal leaves a numbered exclusion.
The lead cannot remove that exclusion when the owner reopens the draft.

A new proposal after agreement leaves the existing agreement in force.
A sprint cannot take a pending proposal or an owner's exclusion.
Accepting an addition clears the screen decision.
The configured mockup gate applies before a sprint takes the new work.

Existing statements and older runners that omit the origin default to requested.
The server checks statement numbers and repeated text after normalizing case and whitespace.
The lead and reviewers must also check for paraphrases and unmarked additions in free text.

## How reviewers recover the decisions

The reviewer receives the first page in the task brief.
Any agent reading a task in its project can request the current decisions with `read_task` and `scope_after` set to zero.
The agent passes each `next_scope_after` back until the server omits it.

Open the round before adding review tasks.
The server binds each round review to the open round and the saved assignment of the lead who opened it.
The model policy checks the lead and sprint contributors before assigning a reviewer.
A review of an individual task still needs its own saved subject.

## When a plan review ends

The first round reviews the whole plan and asks what can be removed.
A later round can check only unresolved blockers from the preceding round.
The server matches blockers by statement.
Reviewers check that the failure itself persists.
A scope note cannot restart a full plan review or erase a stuck count.
The owner must approve round three and every later round.
Earlier approval requirements and usage limits still apply.

Reports about one end result appear together across rounds.
Only duplicate reports of the same failure in one round count as one finding.
For a plan, the lead must name the same nonempty statement and keep the strongest report first.

Each round records the inline plan's byte count when it opens.
A warning appears above twice the first positive measurement.
A file path alone provides no measurement.
The server leaves those sizes unknown.

Product reviews keep the workflow's full rounds and approval rules.
A major defect or a blocker still needs verification.
The sprint's product review gate still applies.
