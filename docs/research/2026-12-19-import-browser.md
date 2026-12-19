# Give import agents a browser before the first mockup is saved

On 2026-12-19, an import team had working component demos and a reviewer with no way to exercise them.
The reviewer correctly returned the task for missing evidence.
This is a proposal for Personal and Connect.
It applies only to imports.

## What the first implementation provides

On 2026-12-19, the first implementation reused the isolated browser service in both Personal and Connect.
The service shares one Chromium instance across the installation.
The client on the selected machine serves the preview from the authorized worktree.
A temporary address routes page requests over the machine connection.
Each agent has a private tab and storage for its current preview, viewport and assignment.
The service blanks the tab after each call and releases its address.
The service permits two simultaneous checks and retains up to eight tabs for two minutes.
An independent check of a saved revision always starts with empty storage.

An import team lead calls `start_import_preview` after the owner chooses preparation.
The team shares the returned identifier.
A worker calls `read_design_record` with kind `preview`, that `preview_id`, a relative `route` and optional `clicks`, `viewport` and `screenshot`.
The browser supports local read requests for the page and its assets.
The page must work without external resources, writes to a server or WebSockets.
The response names the launch and route and reports the observed result.
The live page may change while a check runs.
It cannot establish the contents of a commit.
Only an independent check of a saved revision contributes to the approval gate.

The remaining proposals include asynchronous batches, durable live evidence, checkout fingerprints and machine-local browsers.

## What the audit found before this change

The review service launches Chromium for each inspection and admits two simultaneous inspections.
It accepts a temporary frame that Studio serves for an already recorded page.
It closes the browser when the inspection ends.
The frame deliberately blocks arbitrary destinations and WebSockets.
See [the browser service](../../deploy/review-browser/browser.mjs) and [the saved preview lookup](../../src/server/internal/mockups/review_browser.go).

The missing step is checking a live development page from a team's worktree before recording it.
That page depends on the development server to transform the source files.
Opening the committed source directly cannot exercise it.
The [managed preview launcher](../../src/server/internal/previews/import.go) currently uses the import lead's worktree.
A team can be several commits ahead of that checkout.

## How one browser serves several teams

1. Start Chromium on demand in a dedicated sandbox on the machine that serves the approved preview. Personal uses the local client. In Connect, the server routes the request to the client holding that preview. Keep the owner's interactive tabs separate.
2. Let Studio resolve the calling agent, project, worktree and preview from the active assignment. A team lead may use a team preview under the existing preparation choice. Builders and reviewers may check the assigned preview. A reviewer cannot start arbitrary commands.
3. Give each active agent a private browser context with one tab. Contexts isolate cookies and storage. Use a fresh context for an independent review, even when it checks the same commit. Keep one browser process per trusted machine and isolation boundary. Chromium may still use separate renderer processes.
4. Queue excess work fairly. Start with two concurrent page checks and measure memory before raising the limit. A batch can list many states. Report progress and return a job handle so the agent never needs a sleep loop.
5. Expire an inactive tab and its context after two minutes. Do not evict a running check. Close immediately when the assignment ends or the preview changes. Stop an empty browser after a short idle period.

## What an agent requests

The agent identifies a managed preview, a relative route, a viewport and the visible result to check.
It can include a short list of clicks and an optional screenshot request.
The browser can only reach the preview and explicitly declared sample services.
Apply the same restrictions to redirects, frames, WebSockets and new windows.
Keep the existing saved-frame restrictions intact.

Studio records the checkout revision, dirty state, preview build identity, route, viewport, theme, requested actions, observed changes, browser errors and blocked requests.
Return a summary and a reference to the evidence.
Keep large images and diagnostic lists out of the conversation unless requested.
A local check on uncommitted work helps a builder.
Only the exact submitted version can satisfy an independent review.
A browser outage should pause the check and preserve its completed items without consuming a code repair round.

## What happened in the reference import

The following counts are from the live Connect audit on 2026-12-19.
They describe a single run.

- The guide passed. The design files reached the import branch, but the Design view still had zero revisions. The corrected design lookup had been deployed. The lead had not retried the write.
- The component team had 75 demos. Its previous builder held the entry point task until a replacement took it. A reviewer asked for browser evidence and the replacement stopped with that task still claimed. Both screen deliverables depended on the component work.
- Of 23 agents marked failed, 18 had a client update as their last reason. Two failed a folder check. Three failed while restarting without acquiring the checkout. Older failures on resumed agents are separate events.
- The server recorded 36 wake refusals without a recipient binding in 77 wake attempts. Saving a post did not guarantee that its recipient received a turn.
- The optional baseline ran on the original checkout. It failed after multiple interruptions. The evidence records missing machine capacity, test failures and time limits separately.

## How to exercise the first version

Use the reference component inventory at commit `4f0af0e6`.
Open the Icon demo in light and dark at 390 and 1280 pixels.
Verify that 21 icons are visible in each case, that no browser errors occur and that all requests stay on the development server.
Then check the other 74 entries at the same settings.
The isolated audit outside Studio rendered all 300 combinations without console errors, failed requests or external traffic.
The audit checked that content was visible and the host showed no render error.
It did not establish visual fidelity or exercise every control.
A separate interaction check opened Rename, Sign in and Remove in the account demo and confirmed that switching demos cleared each dialog.

Run two agents concurrently and verify that neither can read the other's storage or change the other's page.
Change the checkout while one check is queued and verify that the old result cannot pass review.
Kill the browser during a batch and verify that the job reports the interruption and retains completed checks.
Confirm that the reviewer can open the evidence from Studio without requesting an owner tab or reading another agent's temporary files.
