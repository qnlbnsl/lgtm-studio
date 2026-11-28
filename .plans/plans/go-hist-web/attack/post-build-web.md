# REVISE

When two long failure rows and six ordinary requests fill the bell, keyboard focus can move to an action below the visible menu on both desktop and phone.

## Findings

### post-web 1 — MAJOR — H12

**Confirmed live.** Keyboard navigation can focus a clipped bell action. The menu limits its height and scrolls internally, while the focus handler uses `preventScroll: true`. The frozen layout check measures horizontal containment. [Menu focus](../../../../src/frontend/src/ui.tsx#L179) · [Menu height and overflow](../../../../src/frontend/src/css/base.css#L219) · [Layout check](../../../../src/frontend/e2e/failed-machine-requests.spec.ts#L154)

With two failed scans on machines with long, unbroken names and six ordinary requests, I opened the bell and pressed End. Chromium focused “Open Home” on both widths. The bottom of the action was about 95 pixels below the bottom of the menu, and the menu’s scroll position stayed at zero. Enter could activate an action the user could not see.

Scroll the selected row into the menu’s visible area when moving keyboard focus or restoring it after a watch update. Add a browser assertion for vertical visibility in a scrollable bell at both configured widths.

### post-web 2 — MINOR — plan

**Confirmed live.** All 20 frozen browser cases for items 2 and 3 passed after I removed only the stable identifier from ordinary request rows. The plan requires stable identities for those rows, and the built code supplies them. The frozen selection test starts from a failed scan. [Plan requirement](../plan.md#L113) · [Ordinary row identity](../../../../src/frontend/src/app.tsx#L347) · [Frozen selection test](../../../../src/frontend/e2e/failed-machine-requests.spec.ts#L236)

In a separate probe, I focused an ordinary request and sent a watch update that inserted a failed scan ahead of it. The built code kept the ordinary request focused at both widths. The mutation lost that focus at both widths. Add this transition to the frozen coverage and assert that Enter still opens the selected ordinary request.

### post-web 3 — MINOR — plan

**Confirmed live.** Constructing an idle sample engine keeps a Node.js process alive for the expiry interval. The engine starts a referenced timeout at construction and retains no handle to cancel it after Buildbox clears on retry. A scratch process that only constructed the engine reported one active timeout and reached a three-second external deadline. [Expiry scheduling](../../../../src/mock-server/src/engine.ts#L130) · [Accepted scan](../../../../src/mock-server/src/engine.ts#L242)

A script that creates an engine, finishes its work, and expects to exit naturally can wait up to ten minutes. Keep the timer from holding the Node.js process open and cancel it when the seeded entry clears early. Preserve the expiry update while the sample is serving requests.

## Checks run at the pinned commit

- **Confirmed live.** Both package type checks printed `tsc --noEmit` and exited zero. The package manager’s preliminary dependency check warned that its store lock was read-only, and the installed compilers ran. The full browser suite printed `312 passed (3.3m)`, including the Machines and bell cases at both Chromium widths. Machines showed the ordinary offline and online states, preserved the removal and pairing flows, and omitted the former warning. [Commands](../plan.md#L258) · [Machines assertions](../../../../src/frontend/e2e/machine-status.spec.ts#L48)
- **Confirmed live.** The mixed bell checks passed for horizontal containment, action routing, and failure-row identity through a reorder on the controlled watch. Long labels also fit in both sample transports. In scratch probes, a focused row cleared on expiry in the in-page sample and on another browser’s accepted retry in the standalone sample. Enter stayed inert after each removal until a new selection, and the footer could then be opened. The vertical visibility probe failed at both widths as recorded above. [Post-build scenario](../plan.md#L269) · [Browser fixtures](../../../../src/frontend/e2e/failed-machine-requests.spec.ts#L402)
- **Confirmed live.** Separate watched records with an omitted list, an unspecified kind, an empty identifier, or a missing timestamp each yielded zero retries. The valid future timestamp showed “Did not finish just now.” The next watched record cleared it. The probe passed at both widths. [Post-build scenario](../plan.md#L270) · [Watch projection](../../../../src/frontend/src/server/sync.ts#L21)
- **Confirmed live.** Each planned mutation failed its targeted test on both desktop and phone. Disabling the sample expiry callback left the row at the deadline. Index-based failure selection lost focus on reorder. The retry assertions caught the wrong procedure and the wrong machine. The session test caught use of a replacement session and a stale error toast. Preserving the old list on an empty saved frame left the failure count visible. [Mutation requirements](../plan.md#L129)
- **Confirmed live.** The disposable PostgreSQL run of `TestWatchClientsExpiresRestoredRequestsWhileIdle` exited one at fixture setup in both subtests. It printed “The command ledger lacks the handoff marker required by history admission.” The pinned server was at the test-stub commit for this work. Real-stack bell delivery and real-server expiry remain unverified in this website review. [Server fixture guard](../../../../src/server/internal/link/history_admission_test.go#L27) · [Server expiry test](../../../../src/server/internal/link/failed_requests_test.go#L517)

**Grade.** 8 out of 10.
