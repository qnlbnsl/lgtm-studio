---
topic: import-script-reuse
status: done
tier: L
created: 2026-12-30
---
# Keep a browser check when a different state changes its text

On 2026-12-30 the owner chose to reduce repeat browser checks without weakening the result of an import.
A general script can use text to choose a destination.
It must still match byte for byte.
The preview build isolates a plain catalog in a separate JavaScript module.
Only a literal returned by a function that Chromium proves was never called can be ignored.
An edit to a value that was read requires a fresh observation.
Existing checks for changed labels, wrapping, clicks and failures still apply.

## What each part must prove

1. The sample builder extracts the original catalog from the shared program. Only plain string entries are wrapped in a function. Plural entries remain part of the exact comparison.
2. For a saved inspection, the review browser starts precise coverage before serving the catalog. It requires one matching script with every expected function range and a positive top-level run. Any other read of that resource, a worker, a new document, an incomplete trace or a missing source means the observation still requires the exact file.
3. The server verifies the loaded bytes, strict module grammar, all keys and all read values. It records only a bounded set of indices and a digest. It reads each changed catalog once outside the write transaction and rechecks the baseline under the lock.
4. A browser observation can span several themes and click sequences. Every one must prove the replacement safe. Current failures, missing files and changed requirements still block reuse. A new submission still needs an independent verdict.
5. Test actual Git states before and after a title change. Compare a complete saved workload with the affected subset. Measure restore and interruption recovery separately. Reconcile the 22 additional component states against the current drawing and the earlier review without changing their verdicts.

Local and remote installations with one or several machines use the same rules.
The runner reads the committed assets. The server makes the decision.
An older review browser supplies no coverage and keeps the exact comparison.
Disabling previews never starts a review browser.

## What the tests established

The [workload replay](evidence/results.md) records the browser checks, the title change and the outstanding visual differences.
The [restore tests](evidence/restore.md) cover missing modules and interrupted saves.
