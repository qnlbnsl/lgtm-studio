# The first working part of runner-owned imports

On 2027-01-01 the implementation started from the deployed open drawing change.
The first code checkpoint is `580d0c1cb`.
This branch has no deployment or live import changes.
All four deployment modes use the same capture protocol and drawing worker.

## What can run today

The runner accepts the read-only `plan_import` call on link revision 10.
The request identifies the assignment, source commit, selected scope revision, operation and lease generation.
The server checks the transfer size, digest and echoed assignment.
A transfer receipt alone grants no write authority.

A managed preview can collect occurrences before collapsing any component.
An annotated source such as `web/app.ts#Button@primary` must match a unique inventory entry.
The runner checks the repository path and the complete symbol token in committed bytes.
Token presence alone cannot prove that a symbol defines the element.
Source annotations and the checked inventory must agree.
Styles, visible labels and shape hashes cannot establish identity.
A plan can contain blocked tasks.
The coordinator must submit only ready tasks and pass their typed bindings to the capture.
The browser checks each path, source and shape again before capture.
A nested state discrepancy, a conflicting selector or a dependency cycle needs resolution.

The editor reads a selected group of roots and their dependencies for checks and proof requests.
A proof request can split into smaller groups without splitting a screen from its dependencies.
An oversized screen cannot receive a carried proof.
The writer still uses the canvas loader.

## What was tested

- The contract check regenerated the bindings and verified the freeze record.
- The runner exchange tests rejected substituted bytes, stale assignments in replies, missing source files and missing symbol tokens.
- The resolver grouped the same ambiguous evidence across 200 screens and returned the same plan after shuffling the inventory.
- A managed Chromium test passed the runner's bindings directly into capture without manual placement selectors.
- A separate editor replay exported and reopened a screen containing a panel, a restyled button and an inline vector component. Placement and visual comparison passed.
- The default drawing suite passed 101 tests. Its 16 conditional cases passed separately in the prepared build and packaged reader.
- All 14 observation and placement tests passed. Selected existing fidelity cases passed. The complete fidelity suite remains outstanding.
- The focused server tests used an in-memory stream and disposable SQLite databases. PostgreSQL and the full application suite remain outstanding.
- The packaged editor passed its verification with the branch modules mounted over the pinned image. This was not a new image build.
- On the private copies, one cold screen read peaked at 418 mebibytes for Studio and 238 mebibytes for the sample repository. Each ran under a 512 mebibyte limit with swap disabled.
- Six repeated Studio reads produced identical snapshots at a peak of 423 mebibytes. Separate runs under one gibibyte accepted correct proofs, rejected stale proofs and accepted the originals again on both copies.

## What still prevents the switch

The shipped workflow still supplies manual selectors.
It does not yet orchestrate observations, planning and application of ready tasks.
Applications without source annotations still need source discovery and reusable confirmed mappings.
The captured browser tree covers the light document tree and common rectangular clipping.
Shadow trees and complex clipping need further coverage.
A local solid fill difference has a working saved-file example.
Other style differences need their own supported overrides or a reported conflict.

The reader still decompresses the record stream within a fixed allowance.
It does not construct every canvas.
Unsupported formats and references fail conservatively.
A large write can still expand whole canvases.
Do not give an incomplete read projection to the writer.
The sibling ordering and dependent update experiments in [the memory investigation](memory.md) remain necessary for the new writer.

The next integration is the assignment and restart path in [the implementation plan](plan.md).
The runner still needs to own discovery, tests, the combined candidate, parallel independent review, delivery and refresh.
Retire the superseded entry points at cutover.
Run the scoped and end-to-end engineering reviews with Claude after the full build.
Wait for active imports to finish or be removed before switching.
Leave completed drawings alone until a fresh import.
