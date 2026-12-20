# Studio verifies interactive mockups during import

Design draft for discussion, 2026-12-18.

This is a follow-up design for interactive mockups.
The [basic import](2026-12-18-existing-project-imports.md) can finish independently when mockups are outside the approved scope.
The detailed scheduling and discovery ideas below remain open for discussion.

**Studio runs the browser checks.** The team defines the expected behavior and fixes defects.
An independent reviewer looks for missing requirements, weak checks and incorrect results.
The owner can close the chat without interrupting the work.

## What the owner sees

This example uses a fictional run with 2,145 paths.

> **Checking saved mockups · 600 of 2,145 paths checked**
>
> 598 passed · 2 failed · 1,545 remaining
>
> Team 6 is checking the Git and Questions demos. No action needed.
>
> **View failures** · **View coverage**

The project and repository show activity while verification runs, even when the lead is idle.
The chat footer, Command center and Deliverables use the same server status.
The footer links to the relevant deliverable without switching the open chat.
Show the time of the last completed check separately from the last agent message.
Show an estimate only after the inventory stabilizes and the runner has measured throughput.
Label the estimate as time for verification alone.

**View failures** opens the first failure with its saved revision, steps, expected result and actual result.
**View coverage** shows the agreed screens, their states, layouts, themes and the controls exercised in each.
The owner can open the exact sample state in Design.
A missing machine shows which machine must reconnect.
Only a decision or action that requires the owner appears beside the composer as **Waiting on you**.

## What counts as proof

An example check for the Questions demo follows one requirement through the system.

| Part | Example |
| --- | --- |
| Requirement | Discuss opens the thread for the selected question. |
| Starting state | The sample project has two questions and no open thread. |
| Action | Choose Discuss on the second question. |
| Expected result | A visible panel contains the second question's title and its sample replies. |
| Observed result | A panel opens with the first question's title. |
| Verdict | The check fails. The team receives the expected and observed titles. |

A successful click, an element count change or a lack of browser errors cannot establish this outcome.
For Copy the commit hash, check for a new confirmation message after the click.
That check proves the message appeared.
If the requirement also promises the copied value, verify the value in an isolated test clipboard.
The runner has no access to the owner's clipboard.

## When the work happens

| Stage | Responsibility |
| --- | --- |
| Define | The import lead records the visible outcomes and exclusions. A backend-only import skips this feature. |
| Inventory | The team lists the source routes, screens, states, component demos, fixtures and expected interactions. |
| Split and build | Workers follow the [owner's chosen approach](2026-12-18-web-import.md) for screens and components. They supply sample data and reusable behavior checks. Independent task reviews continue. |
| Integration | The lead combines the records. Studio verifies the committed pages that Design actually serves. |
| Independent review | The reviewer compares the source, inventory, saved results and approved outcome. The reviewer can reproduce a path or add a missing check. |
| Delivery | Studio requires complete current evidence and the independent verdict. Existing file, field and scope checks still apply. |

Verification is automatic inside Integration.
There is no extra owner approval or project planning phase.
Mockup verification never starts the repository's general test suites.
Only the separate **Configure and run** choice starts a test baseline during import.
The existing workflow and approved requirements stay pinned for imports already in progress.

## Prove one saved page before building the rest

Proposed on 2026-12-19 after [issues 2494, 2495 and 2497](../issues.md#2497-a-saved-demo-can-show-component-source-instead-of-the-component).
Apply this only to imports that include interactive previews.
The same checks apply in all four deployment modes.

**Start with a real component and one interactive example.**
The first team builds them from the agreed sources and sample data.
Studio opens the candidate commit through the same file handler and browser policy that Design uses, with the development server unavailable.
The check must identify the intended component, its styling and one expected interaction.
A running process, a successful file read or an element count alone cannot establish that the right page opened.

**Give every team the same build instructions.**
Keep the original component in `source_path`.
Point `demo_path` and each screen or state path at a runnable Hypertext Markup Language (HTML) page.
For a web project, build the preview entry once and generate small pages under `design/mockups/components/` and `design/mockups/screens/`.
Load scripts, styles and fonts by relative paths from `design/mockups/assets/`.
Each page selects its own demo or state directly and respects the requested theme and width.
Run the generator again when shared inputs change.
Preserve the existing component identifiers and screen links when combining records.

**Catch mistakes before recording or requesting review.**
The server should reject source files in page fields and identify the offending entry.
For example, tell the team that the Icon demo points to source and needs a compiled page, with the source kept in `source_path`.
Keep the last working revision available while the team repairs a candidate.
Check the full agreed inventory after integration, including missing assets, blank pages, source text and visible error states.
Record the actual viewport width and theme for every result.
Keep rendering, visual fidelity and interaction results separate.

**Send each failure to the party that can fix it.**

| Observation | Automatic response |
| --- | --- |
| The development page works but the saved page shows source or loses its styling. | Return the entry and failed asset to the team responsible for the shared build. Pause only dependent checks. |
| Studio blocks an embedded frame or cannot observe requests. | Mark the check as blocked by Studio. Preserve isolation and report blocked attempts separately from requests that reached a destination. Missing evidence cannot count as zero requests. |
| The preview process is running but a script request fails. | Report the resource type, status and cause when known. Check the browser queue and machine capacity before starting another preview. |
| The same blocker recurs on the same revision. | Reuse the finding and resume when the build, evidence or tool capability changes. Keep unrelated work moving. |

The lead should ask the owner only when a decision changes scope, permission or another genuine constraint.
Routine packaging repairs and repeat reviews of unchanged evidence should never require an owner vote.

## How Studio finds gaps

The server builds the expected inventory from the approved targets and the team's source inventory.
It compares that inventory with the saved record in both directions.
A missing screen stays visible even if a different screen brings the count back up.
The reviewer independently compares the inventory with the product routes and component sources.
A page omitted from both the team's list and its mockups must still be discoverable.

Studio opens every required screen, named state and component demo at each required viewport and theme.
Check the rendered theme against the running source before accepting a capture.
Two captures of the same light appearance cannot prove that a dark theme works.
Studio checks readiness, visible content, required styles, load errors and the expected state.
A blank page, a permanent loader or an unexpected error page fails.
An explicitly requested error state passes only when it shows the specified error and recovery controls.

The runner discovers visible controls by role, accessible name and enclosing region.
It follows tabs, menus, disclosures, dialogs and panels in the isolated fixture.
It records new controls after each transition and tracks visited states to break cycles.
The state key includes the view, fixture, route, viewport, active theme, selected item, open overlays and available actions.
A repeated label alone cannot prove two paths are equivalent.

### Which defects block delivery

Decision on 2026-12-18. Record the product's behavior separately from how faithfully Studio imported it.
Compare the original revision and saved preview with the same route, sample data, viewport, theme and actions.
Give the independent reviewer both observations.
Mark a possible match with complete paired evidence **Needs comparison**.
Allow an independent comparison before returning a suspected source defect for repair.
Only a confirmed match clears this check for delivery.

| Observation | Verdict |
| --- | --- |
| A button is clipped in both versions under the same conditions. | Once the reviewer confirms the match, record **Existing product defect**. Save a recommendation and continue delivery. Preserve the failed product interaction in the evidence. |
| Only the preview clips the button, or the preview breaks additional layouts. | Return the differences to the import team. Require fresh evidence before delivery. |
| The source cannot be checked or the conditions differ. | Keep the comparison inconclusive. Investigate the missing evidence without attributing the failure to the product. |

A confirmed source defect consumes no import repair round.
It cannot excuse a missing preview, an unrelated failed check or an imported page that never loads.
Recheck the affected comparison if the source changes before delivery.

### How much to replay

Decision on 2026-12-18. Verify the [selected interface coverage](2026-12-18-web-import.md) against the source at the imported revision.
Open each agreed screen and meaningful state.
Exercise the named user journeys and any repaired interactions.
For example, verify that Discuss opens the right question even when the fixture contains two questions.

| Selection | What happens when review discovers another screen or interaction |
| --- | --- |
| Complete | Add it to the required inventory for the selected product and target. Every discovered interaction needs evidence, including nested controls. |
| Essential | Include it if a selected journey or shared component needs it. List unrelated screens outside coverage. |
| Custom | Include it if it belongs to a selected area, a chosen screen or a required dependency. Leave unrelated areas out. |

Send newly required work to its team without another approval.
Preserve valid results and update the progress total.
Show excluded items separately from required items that remain untested.
If automatic exploration cannot reach a required control, use a targeted check or leave it incomplete.
A sample of passing interactions cannot establish Complete coverage.

### How to handle gaps

When a control has no expected outcome, Studio sends the gap to the team.
The team derives the expected behavior from the source and the agreed requirement.
It cannot turn observed behavior into the expected answer after a failure.
Changes to expectations retain the earlier version and require independent review.
A change to the owner's goal follows the existing scope amendment process.

Discovery has finite time and resource budgets.
Reaching a limit records the unexplored paths as incomplete and saves the frontier for resumption.
An unsupported custom control needs a targeted check or independent evidence.
It cannot silently disappear from coverage.

## What the browser may do

Only saved mockups with sample data are eligible.
Studio resolves the project, revision, commit, entry and allowed assets itself.
Each path starts with clean state in an isolated browser context.
The browser blocks outside requests, downloads, popups and access to owner sessions.
A shared browser process must isolate projects and dispose of contexts between paths.

The runner accepts a small set of typed actions and assertions.
It can open a view, click a control, select a fixture option, cancel a dialog and inspect visible results.
It can assert a selected tab, named panel, route, field value, notification or visible text in a specific region.
It waits for the expected condition within a deadline.
It records transient events such as a notification when they occur.
It never executes a script supplied as a check.
Destructive confirmations, external navigation and real submissions are outside the default action set.
Give the reviewer a separate isolated browser context for the authorized source with the same restrictions.
Use disposable fixtures for both versions without access to the owner's tabs.
Allow internal navigation and submissions only within the test fixture.
For external effects, verify the safe stopping point and record exactly what remains untested.
For Discard all changes, open the confirmation, cancel it and verify that the fixture remains unchanged.

## What the agents receive

The server starts one durable run when the combined candidate is ready.
A team lead can call `verify_mockups` to start or reattach to that same run.
Studio derives the required check set from the assignment.
Optional check identifiers request a focused diagnostic run that cannot replace full coverage.

The call returns a run identifier and progress immediately.
The agent can end its turn and work on unrelated tasks.
Studio sends one completion or blocker event to the responsible lead.
It records progress on the team channel without waking an agent after each click.
A resumed or replacement lead reads the same run.

The proposed `read_mockup_verification` tool returns counts, grouped failures and a cursor.
Agents can request a single check or all pages of results.
Reviewers receive read access to the underlying observations and can request isolated reproductions.
The existing `read_design_record` preview stays available for investigation.
No agent has to copy thousands of browser responses into a chat or repository file.
An explicitly agreed evidence file can be generated from the stored results.

## How the server owns the evidence

The contract starts in Protocol Buffers.
Use a run, a required check and an attempt as separate records.
Transfer large inventories in bounded pages outside the saved mockup registration message.
The server validates the final inventory before counting it as complete.

- A run identifies the project, deliverable, approved checks, exclusions, saved revision, commit, inventory digest and runner version.
- A check identifies its requirement, screen or demo, state, viewport, theme, fixture, ordered actions and expected observations.
- An attempt records the actual observations, verdict, reason, duration, time and evidence reference.
- The server stores the evidence in the Studio database. A worker cannot write a passing verdict.
- Keep bounded, redacted failure details with the run. Discard temporary browser profiles after each attempt. Remove associated data when the project is deleted.

Record results against the exact saved candidate.
A newer revision supersedes the old run and fences out late writes.
A passing result can be reused only when Studio proves that the behavior, dependencies, fixture, viewport, theme, assertions and runner match.
Keep the original attempt reference and explain each reuse.
If a shared dialog host changes, rerun every path that depends on it.
If the dependency set is uncertain, rerun the whole affected group.
A requirement that demands a fresh replay always wins.

## How a run survives failure

The server schedules work fairly across projects within the browser service's available capacity.
Start with at most two simultaneous paths on the current container stack.
Reserve at least one processor core for other work.
Reduce concurrency under memory, disk or processor pressure.
Measure a small set of paths before increasing capacity.
A busy browser returns the path to the queue without recording a product failure.

Each claimed path has an expiring lease.
A restart reclaims unfinished paths and preserves finished results.
Repeated starts for the same candidate return the active run.
An expired worker cannot overwrite a newer result.

| Observation | Studio's response |
| --- | --- |
| A button opens the wrong panel. | Save the failure, group related defects and continue unrelated checks. |
| A required bundle fails on one page. | Check a second page and preserve the failing resource and error. |
| Two independent pages fail to load. | Pause the affected work and diagnose the shared service or asset. Keep unrelated work running. |
| The serving client disconnects. | Show the machine and resume when it reconnects. |
| A browser process crashes. | Retry once with a fresh process. Preserve both attempts. |
| The same blocker persists. | Stop automatic retries until the relevant input or service health changes. Notify the lead once. |

Infrastructure interruptions do not consume product review rounds.
A failed assertion needs a repair or an independently justified correction.
An agent cannot erase it by repeating the same run until it passes.
If the workflow exhausts its repair allowance, show the existing retry decision with a short account of what failed.

## What prevents a false completion

Before starting the final review, Studio checks the agreed inventory against the current run.
Every required outcome needs evidence.
Failed, missing, blocked, inconclusive and stale import checks keep the deliverable open.
Studio sends actionable defects back to the team before spending another independent review round.

The reviewer checks the completeness of the inventory and the quality of the assertions.
The reviewer reproduces high-risk behavior, previous failures and representative shared controls.
A newly discovered gap reopens only the affected work.
The server verifies the run and the review against the current candidate again when applying the verdict and before delivery.
Neither a passing agent report nor a passing automated run alone completes the import.

## Where the work runs

The same evidence rules apply in all [four deployment modes](../modes.md).

- **Single node local.** Personal uses an isolated local browser worker. Start with one path. Closing the window can leave the service running. Sleep pauses the work until the machine wakes.
- **Multi node local.** The local server schedules verification. It identifies the client serving the committed assets and pauses dependent paths if that client sleeps.
- **Single node remote.** The remote server runs the browser. Its one client must stay available while serving uncached files.
- **Multi node remote.** The remote server shares browser capacity across projects. Losing one client pauses only checks that need that client.

Check browser availability before scheduling a visual import.
A standalone installation needs a packaged isolated worker for parity with the container stack.
When it is unavailable, show the missing capability and continue independent work.
Never fall back to the owner's browser.

## What to prove before rollout

1. Replay the same 2,145-path workload against the same saved revision. Compare wall time, agent calls, resource use and coverage with the manual approach. The number of agent calls for successful paths must stay independent of the path count.
2. Plant a blank state, a dead control, a wrong thread, a missing notification and an omitted nested action. Each must block completion with a specific reason.
3. Restart halfway through a run. Reconnect the client and replace the lead. Confirm that completed results survive and the lead receives one final event.
4. Repair one demo, then change a shared host. Verify that the second repair invalidates every dependent result.
5. Replace the saved revision during review. Confirm that the old verdict cannot complete the new candidate.
6. Run the same checks with one browser slot and two competing projects. Confirm progress, fair scheduling and cleanup.
7. Verify that a backend-only project starts no browser and an existing import keeps its approved scope.

## Which part to build first

First implement one complete path from a saved demo to a durable result and a blocked or successful review.
Use the Questions example above with both a correct and an incorrect thread.
Run it from the same Design entry that the owner opens.
Then automate discovery, add resumable scheduling and exercise the large workload.
Enable the completion rule for new imports only after the failure and recovery cases pass.

## Where this fits in the code

By reading the development branch at `27bbb4268`, the relevant boundaries are the following.

- The [import stages](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/server/internal/workflow/repository-import.json#L30-L47) separate integration from independent review.
- The [preview contract](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/contracts/proto/lgtm/link/v1/tools.proto#L286-L309) describes a single saved page. The [selector validator](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/server/internal/mockups/review_browser.go#L21-L34) limits that request to three clicks. Longer paths need a separate bounded execution contract.
- The [browser service](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/deploy/review-browser/browser.mjs#L30-L46) launches Chromium for each request. Its [request handler](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/deploy/review-browser/browser.mjs#L126-L143) admits two concurrent inspections.
- The [review verdict](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/server/internal/board/import_review.go#L151-L186) and [delivery check](https://github.com/qnlbnsl/lgtm-studio/blob/27bbb4268/src/server/internal/board/import_freshness.go#L101-L124) are the two places that must reject stale verification.
