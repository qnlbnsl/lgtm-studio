# What the saved Studio workload showed on 2026-12-30

A change to one merge title left ten of eleven Git state checks reusable.
The other state was the merge review dialog.
A separate replay exposed an unresolved visual comparison discrepancy in the saved drawing.
No paid import ran.
These timings exclude agent work, queueing and human review.

## The title edit kept the other Git checks

The Go server served the eleven saved Git pages to Chromium.
Each page completed a clean observation with evidence of which messages it read.
The test changed “Merge” to “Combine” in the title in memory.
Only the merge dialog read that title.
The baseline observations and comparison took 21.21 seconds.
A review still requires an independent verdict.
The [drawing trial](../../incremental-imports/evidence/results.md) separately compared a title redraw with a rebuild.

Run the following command from the repository root with `LGTM_TEST_REVIEW_BROWSER` pointing to an isolated review browser for this checkout.
The browser must be able to reach the test listener.
Check that the test ran and printed the matching count.

```sh
go test -count=1 -v -overlay .plans/plans/import-script-reuse/evidence/messages-overlay.json ./src/server/internal/mockups -run '^TestSavedStudioMessages$'
```

The browser tests also cover a message first used after a click.
The board tests preserve reads across themes and partial rechecks.
A missing trace, a changed ordinary script or ambiguous evidence requires an exact file match.
The server checks the catalog against the committed bytes.

## All 489 saved pages showed content

Four clients opened the 435 saved screen states and 54 component demos against a local file service.
They used desktop frames without clicks.
The run took 460.52 seconds.
The browser reported message reads on 469 pages.
Only the merge dialog read the changed title.
The other 20 pages required ordinary file comparison.
Seven traced pages logged a blocked autofocus attempt inside an embedded frame from another origin.
The 461 other clean traces are candidates for reuse.
This measurement did not grant any of them a verdict.

## The original review accounted for the 22 component states

The current drawing contained all 22 states by node, name and import key.
The set includes 11 Dialog states, six FolderPickerDialog states and two ThreadView states.
ContextMeter, Icon and Toasts contribute one each.
The [component report](../../../../src/frontend/mockups/captures/shared-component-differences.json) records 136 regions classified as false positives.
The owner separately accepted 104 states as known limits.
The original review recorded 495 regions across those 126 states.

## The drawing replay found more visual differences

The replay used the 1,026 saved browser captures and their original layer, font and link data.
The editor checked the organized drawing in batches of up to 32 states with four workers.
All 1,026 placement and interaction checks passed with 1,181 links supplied.
That stage took 421 seconds.
Six local comparison workers checked 1,617 renders in another 137.51 seconds.
Each component contributes two renders.
A repeat produced the same region counts for each state.

| Saved work | States | States with differences | Raw regions | Regions flagged by all four methods |
| --- | ---: | ---: | ---: | ---: |
| Screens | 435 | 432 | 2,971 | 1 |
| Components | 591 | 79 | 476 | 6 |
| Total | 1,026 | 511 | 3,447 | 7 |

These are raw comparison results before review.
They cannot be counted as 511 confirmed defects or treated as covered by the original decisions.
The drawing, renderer and comparator were unchanged from the development branch at `213aec5ad`.
A control compared the original imported drawing at `3ef8fb2b2` with the organized drawing.
All 32 sampled screens and three sampled components rendered byte for byte alike in both drawings.
All 32 sampled screens still differed from the saved browser captures.

A second control covered all four states that triggered every comparison method.
They were the GitHub code screen during repository setup and the starting, ready and debug states of the Studio component.
The two drawings again produced identical renders for all four states.
The saved review had no recorded regions for those four states.

## The earlier editor reproduced the original counts

The cached OpenPencil 0.17.0-beta.2 renderer matched the source at `70585926a`.
Using that editor with the original drawing reproduced the saved number of regions for every one of the 1,026 states.
The comparison used the same browser captures and the same pixel checks as the current run.
The historical replay yielded 495 regions on 102 screen states and 24 component states.
No region triggered all four methods.
All placements passed.
The initial offline harness omitted the separator in the old layer names.
A separate check with the original naming rule verified all 1,026 names and all 1,181 link destinations.

OpenPencil 0.19.0 flagged the same 126 states and another 330 screen states and 55 component states.
The controls point to the rendering environment as a source of additional review work.
Matching region counts alone does not establish identical pixels or verdicts.
Issue 2931 tracks the investigation of the editor change.
No comparison threshold or historical approval changed.
The private saved captures are required to repeat this part of the replay.

## A clean recovery does not make old inputs current

The [interrupted save test](restore.md) recovered all 86 screens from a freshly recorded setup.
The historical setup still has seven older inputs.
It exposes three current screens until the affected inputs are refreshed.
The saved drawing still contains the full inventory.
The same checks apply on local and remote installations.
