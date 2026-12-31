---
topic: incremental-imports
status: done
tier: L
created: 2026-12-30
updated: 2026-12-30
---

# Refresh only the affected parts of the imported interface

## What changes for an owner

A change to a single component should keep the checks of unrelated components in the same file.
A changed title should need a redraw only where it appears.
Studio must still find longer titles that displace controls and changes that affect behaviour without moving a pixel.

## Key decisions

Use committed source analysis to narrow the candidates.
Use a fresh capture to decide whether a text change fits the drawing.
Use the saved preview and all its loaded files to decide whether a previous browser observation still applies.
If evidence is incomplete, recheck the affected group.
The [decision log](decisions.md) records the tradeoffs.

## Workstreams

### Keep independent components
The runner compares declarations and the code they depend on.
An unsupported language, ambiguous reference or partial comparison cannot authorize reuse.

### Keep the last usable result
The server retains the last verified evidence for comparison while a replacement is pending.
It keeps existing drawings and preserves unrelated verification results.
The new work must pass its own checks before it counts.

### Redraw text where it fits
The capture tool checks the shape and placement of changed text.
Wrapping, changed controls, missing evidence and edits in the drawing require the ordinary checks.
A new string must also reach its accessible label where applicable.

### Reuse browser work
The server records the actual dependencies of each saved state.
Reviewers still decide whether to accept a submission.
The server must never use a successful observation to hide a current failure.

## Rollout order

1. Extend the server and runner contract and add storage for the earlier evidence.
2. Enable reuse only for fully classified changes and complete saved records.
3. Enable redraw for measured text replacements and reuse of identical preview evidence.
4. Compare with full checks on controlled edits before delivery. Include interruption and incomplete history.

The same rules apply in single node local, multi node local, single node remote and multi node remote modes.
The runner that holds the checkout reads committed sources.
The server validates the revision and owns all decisions to keep a result.
Another runner cannot supply evidence for a different revision.
No preview is launched when previews are disabled.

---
<!-- ⛔ implementation details and gate evidence below -->

<details><summary>Implementation and verification</summary>

| Area | Task and source | Risk and mitigation | Verification |
|---|---|---|---|
| Contract | Extend ArchitectureProbe, its reply and ImportRemainder in the link contract. Update both generated languages and descriptors. | High. Absent lists grant no reuse. | Run buf lint, regenerate and run go test ./src/contracts/... |
| Runner | Compare the same named exports at both commits in checkout.verifyMemory and architecture.probe. Bound work and avoid running repository code. | High. Shared helpers and ambiguous syntax widen the comparison. Independent preview dependencies always win. | Run the checkout and architecture tests. Repeat the shared file edit against Studio. |
| Refresh | Bind declarations to the probe under lock in architecture.applyImportCommits. Filter releaseInterface and saveUIItems by verified keys. Save a separate earlier capture on release. | High. Outside changes, incomplete comparisons, unassigned states and a second advance revoke exceptions. | Exercise interrupted refresh, mixed changes, changed dependents and unaffected evidence in both database engines. |
| Drawing | Compare old and new captures on the same state in the drawing pipeline. Keep instance overrides, manual edits and link checks. | High. Fixed geometry alone proves no behaviour. Reject ambiguous labels, layout movement and changed targets. | Run the capture and OpenPencil tests with short and wrapping titles, missing evidence and edited drawings. |
| Review | Bind saved observations to resolved state dependencies from saveMocks. Match in browserCheck only for the same review requirements. Keep submission approval separate. | High. Changed scripts, missing paths, different assignments and current failures invalidate reuse. | Exercise two states with independent files, shared scripts, changed review scope and failed observations. |

No screen hierarchy or new user controls are required.

## Post-build checks

- A. Compare the real shared module edit with the original setup. Only linked screens may need review when the change can be isolated.
- B. Verify that an incomplete proof releases the full affected group and a failed refresh blocks completion.
- C. Compare a short title and a wrapping title in a real browser. Check drawing output, accessible text and clicks independently.
- D. Change a dependency shared by two previews and require both to reopen. Change a single state and retain only proven observations.
- E. Exercise fresh and migrated storage and verify code generation is stable.

</details>

<details><summary>Traceability and execution sizing</summary>

The source set is the approved incremental import discussion on 2026-12-30.
Component edits map to A and B. Local styling and content map to C and D.
Progress, interruption and verification map to B, D and E.
The contract work uses contract/contracts.
The runner uses client/backend with the renamed runner path.
The server, drawing integration and review use server/backend.
The contract is medium complexity. The three parallel build assignments are high complexity because evidence crosses storage, process and file boundaries.
The orchestrator owns generated files and browser observations.
The runner assignment owns the root Go dependency manifest.
Three parallel build slots are available. Review uses independent Claude sessions.
The project rules require original code, a feature entry, a pull request into dev and no obsolete entry points.
The repository stores decisions without private names, addresses or quotations.
The [scouting notes](scouting.md) give the source anchors.

</details>

## Conditions for keeping evidence

Compare complete outside changes before the watch advances.
Follow component associations, placements and flow targets across folders.
Unclassified shared inputs release the selected interface groups.
The previous capture, source commit and drawing digest form a unit.
Only a verified row can replace that unit.
A stale or absent digest requires the ordinary check.

The file reader for an isolated inspection records the committed path and Git object identifier of each successful read.
A missing entry, read failure, partial recording or excessive list disables reuse.
The server stores no browser text in the observation ledger.
The server keeps only clean successes from a passed review as a baseline per sprint.
At the next registration it resolves the earlier paths at the new commit, outside the database lock.
The accepted entry path, measured files, viewport, assignment, checks, required action and exclusions must match.
A current observation always takes precedence.
Reused observations retain their original revision and submission.
A rejected review clears the baseline.
The new review needs its own verdict.
A short title edit avoids full drawing work where safe. A changed executable file still requires independent browser evidence for the states that fetched it.

The active refresh requires the runner to prove independence of route and other component sources at both commits when declarations change.
An imported component list can add dependencies but cannot remove a source dependency.
The repository setup reader can only report the freshness of its recorded associations.
It cannot promote those associations to fresh browser observations.
The server compares the accepted baseline again under the registration transaction.
A standard view is required. Theme checks add their loaded files to the evidence. The evidence format is versioned.

See the [verification record](evidence/results.md) for the measured results and limits.
