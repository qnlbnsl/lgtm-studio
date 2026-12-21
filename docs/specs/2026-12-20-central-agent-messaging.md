# When a Studio message starts work

On 2026-12-20, the owner chose the Studio message board as the only route for communication between agents.
The server decides from the event, the stored state and the addressee.
It never runs a model to classify a message.
A delivery can steer an active turn or start an idle turn.
Both spend tokens, including tokens read from a cache.

## What the import exposed

The owner supplied a snapshot through lead thread item 1838 on 2026-12-20.
Of 473 turns, 323 began with a generic worker completion.
None of those 323 carried a board post identifier.
There were 281 without tools or an owner request.
The 277 isolated text-only turns were candidates for removal.
They used 106,618,754 reported tokens, including 106,126,650 cache reads.
One team caused 41 consecutive interruptions over 90 minutes.
Of 45 board-triggered starts, five came from linked Notes that requested no reply.
These figures describe the snapshot only.
The regression checks use disposable fixtures and make no cost estimate.

## Who receives each event

A channel controls who can read a post.
A request for action must name one actor.
An agent can name its lead with `to_lead`.
A repository agent can name a work project in the same repository on its machine with `to_project_id`.

| Event | Board record and recipient |
|---|---|
| Team progress, acknowledgement, Done or an informational reply | A Note or other passive entry remains readable. Nobody receives a turn. |
| A question or request needing an answer | Set `needs_reply` and name one addressee. Only that agent receives the question. An owner question waits for the owner. |
| A request, blocker or handoff needing work without a reply | Set `action_required` and name one agent. The label alone grants no delivery. |
| The first valid Answer | The addressee links the exact open request and addresses its author. Only the original agent author receives a return delivery. |
| A later Answer, an unrelated reply or an answer by a bystander | It cannot claim the request or start a turn. A new follow-up question has its own lifetime. |
| A new worker or project | A private launch record keeps the assignment. The opening command delivers it once. |
| A claimed task given to an existing worker | A private handoff names the task and worker. A superseded claim loses delivery authority. |
| A builder needs review, a dependency becomes runnable or a task needs recovery | The responsible sprint lead receives the next action. Ordinary progress stays in the task history. |
| An explorer finishes discovery without tools | A handoff points the lead to the saved report. An empty report produces a blocker. |
| A reviewer returns a verdict | The server applies the typed result. Only the resulting next action can cause a delivery. |
| An import team submits evidence for verification | The project lead receives one integration and review handoff. |
| An import needs a local repair | The active team lead receives the findings. The project lead takes over when a replacement is needed. |
| An import pauses or passes | A pause requiring intervention goes to the project lead. A pass only calls for work when the next assignment or final delivery is ready. |
| A failure, a stall or a permission the lead can decide | The responsible lead receives the recovery action. An owner-only dialog stays with the owner. |
| A normal turn ends, a worker retires or a healthy team is still working | The report and activity remain available on demand. No parent turn or recurring status probe is necessary. |

## What survives delivery and restart

The board saves each action with the affected task or workflow transition when applicable.
Each verification handoff identifies a sprint and its output revision.
The reviewer launch record identifies the submission and start, even when a reviewer returns.
Replaying that start cannot create another handoff.
A conditional update gives one Answer the right to return to the author.
Starting another assignment cannot authorize an old Answer.
The queue checks the saved decision again before transport.
A stale question, a purged message or a superseded workflow step loses its delivery.
A retry of the same tool call uses the saved receipt.
A refusal remains visible on the post.
The old direct message tools still decode so that an older caller receives a refusal pointing to the board.
A queued legacy interrupt without a board decision cannot be replayed as agent communication.
Historical posts stay readable.
The migration does not infer a winning Answer from the text of an older thread.

The owner can close a request and reopen one they closed.
An owner decision, a human chat, an approval and a process control command keep their separate authority.
An agent cannot use those paths to send a free-form interrupt.
The board respects direct channels, team privacy and the project's membership.
The discovery handoff points to the report instead of copying it.
The launch record excludes the assembled harness prompt and private chat transcript.
The owner can inspect activity without asking an agent to report it.

## How placement affects delivery

The same rules apply in single node local, multi node local, single node remote and multi node remote modes.
Personal uses SQLite for a fresh local installation.
Connect can use a dedicated server with PostgreSQL.
A second client does not change the storage choice.
Across machines, a busy recipient can collect a committed post on its own sweep.
The sender does not wait for a second machine lock while it holds the model policy lock.

## What the tests measure

- `TestBoardDeliveryBoundary` counts stored prompt and steer commands, thread items and queued notices. It checks 277 passive posts, a question, a linked Note, duplicate Answers, reconnection, verification and recovery.
- `TestPersonalBoardDispatch` counts the commands on SQLite. `TestConcurrentMachineBoardDelivery` holds the destination lock on PostgreSQL and releases it before two sweeps.
- `TestPartThreeBTeamLead` runs a server and client with a stand-in harness. It checks 41 saved progress posts and both child completions against the parent threads and waiting queues.
- `TestImportPostWakes` repeats a team lead's successful completion 277 times on each database. `TestImportNeedsIndependentReviewAndDelivery` exercises the actual sprint transitions, review findings, retries and final delivery.
- `TestTaskDelivery` checks ordinary review, dependencies, blocked work and handoff. `TestFinishedTasksRemainSilentAndExplorerHandsOffOnce` checks a long report and a replayed discovery completion.
- The browser tests in `src/frontend/e2e/work-messages.spec.ts` cover passive defaults, the exact parent of a nested reply, recipient selection and handoffs. The role tests check shipped and generated instructions.
