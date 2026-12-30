# The in-page website preview

The host imports the unchanged website entry in `src/client/ui/src/main.ts`.
The records come from the existing browser fixtures, including `workspace()`.
There is no account, agent, server process or remote service behind the page.

## Build and serve the pages

Run `node src/frontend/mockups/host/build.mjs` from the repository root.
The build resolves Vite, Preact and Connect from the website package.
The authorized frozen package installation must have completed in this worktree first.
The output is committed under `site/`, without source maps or content hashes.
Run `node src/frontend/mockups/serve.mjs --port 4311` to serve it on the loopback interface.
The static server uses only Node's built-in modules.
The root address `/` opens the shared app shell.
To select a page, use `/?page=<name>#<product route>`.
The `page` parameter is a selector of the preview, not a route of the product.
The name contains only lowercase letters, digits and hyphens.
The server returns 404 for an unknown, malformed, repeated or empty name.
The existing `/<name>.html` addresses and asset addresses still work.
The `page` parameter selects a page only at `/`.
The theme can accompany the selector, as in `/?page=design-screens&theme=dark#/p/console/design`.

The shared app shell starts at `/home` with the signed-in sample workspace.
The dusk page starts with the dark theme.
A live page accepts `?theme=light` or `?theme=dark`.
The fragment selects a different product route.
The gap page visits Home, which calls the unanswered `lgtm.v1.SettingsService/ListSessionReports`.
Its visible corner list names that unanswered call.
The icon page draws every product icon with the product Icon component.
Click an icon to display its name above the grid.
The grid, selection and every icon have a `data-state` attribute.

## Add a team's records and pages

Create `records/<team>.ts` that exports a factory returning a StudioServer.
Import StudioServer from `host/runtime` and reuse the fixtures in the product's browser support folder.
Use `set` for watch records, `answer` for unary calls and `use` for richer service handlers.
A watch sends its complete list first and stays open until the caller aborts.
The fixture's offered service list controls the visible tabs.
Do not offer StreamService, because every watch must remain its own call.

Create a TypeScript or TSX module in `pages/<team>/<page>.ts`.
An optional `// Title: Page title` line supplies its HTML title.
Call `prepare(theme, route)` from `host/runtime` before dynamically importing a record factory.
Then call `website(factory())` to mount the website.
The build discovers directories, records and pages without editing a shared registry.
Page basenames must be unique across teams.
For a component demo, call `await demo({ theme, server })` from `host/demo`.
It supplies the product store and, when given a server, selects a connected sample session.
Render the product component with Preact into `#app`.
The generated page loads the same style sheets as the product entry.
Give each drawn state a `data-state` attribute.

Run `node src/frontend/mockups/host/build.mjs --team <team>` after the first full build.
This writes only that team's pages and `site/assets/<team>/` files.
It leaves the shared product and host files, and every other team's files, untouched.
The full build creates stable shared entry modules for product modules and browser packages.
Team imports of those modules resolve to the shared entries.
If branches conflict on generated files, integrate their source modules first and rebuild the affected team.
A shared source change needs one full rebuild by the integrating lead.
Do not resolve a generated conflict by selecting arbitrary chunks from different builds.

## Write a capture list

A capture list saves the steps of each capture, so that another person can repeat it on the final drawing.
Save it as src/frontend/mockups/captures/<folder>.json, where <folder> is the name of the page folder.
The file is one JSON array with one entry for each component or screen.
A list holds no preview identifier, port, machine path, network address or drawing key.

The file shared-keys.json maps each state of a shared component to its drawing key.
The file shared-open-failures.json lists the states whose drawing check is still open.
Each entry identifies the component, state and drawing key with component, state and key.
The check field names a capture or visual failure, and layer names the affected part.
The browser and drawing fields describe the difference, and cause records what is known or remains unproven.
The regions list gives each element, its x, y, width and height, and its evidence_hash from the state detail.
An element that begins with "Instance" lies on the fresh instance and not on the shared component.
Leave out regions marked false_positive, and use an empty list when a capture error supplies no region.

An entry has these fields:

- id is the identifier in the mockup record, such as shared-button or project-board.
- name is the name of the component or screen in the source.
- source_path is the product file that defines it.
- standIn is true when the product has no reusable part. A screen omits this field.
- used_by lists the product files that use the component, without the file that defines it. A screen omits this field.
- demo_click is the selector whose click shows a visible change. A screen may omit it.
- states is the list of captures.

A state has these fields:

- name is the state followed by its theme, such as disabled-field or disabled-dusk.
- route is the starting address from the root of the site, including its part after the # sign.
- landed is the final address. Write it only when it differs from route.
- selector is the element to capture. A component needs it, and a screen omits it.
- clicks is a list of at most 12 selectors, in their order. Omit it when the state needs no click.
- hover and focus are one selector each. Both are optional.
- defaults names the master text layers with a list of property and value objects.
- instances lists the drawn components on a screen. It is for screens only.

The first defaults entry names the first text layer in tree order, and each following entry names the next layer.
A positioned box comes after its non-positioned siblings, except in a flex box that gets auto layout.
In the permission card, a positioned box inside a sibling without fill or border comes after the later siblings of that sibling.
Other cases, including a sibling with its own frame, are untested.
Hidden text in a closed details element is not a text layer, so leave it out of defaults.
Consecutive text nodes of one element form one layer.
Input values or placeholders and the selected text of a select are text layers too.
Extra layers, such as list markers and later lines of wrapped text, do not count.
There is no way to skip a layer, so name every layer through the last one that needs an override.
Each value must equal the visible text of that state after text-transform, apart from white space.
A differing value replaces the text in the drawing.
Use the same property name for the same layer in every state and both themes.
Omit defaults for a root without text or for long content whose inner text screens do not change separately.

An instance has the fields component, state and selector.
The component is the id of a component entry, and the state is the full name of one of its states.
An instance may also have overrides, which is a list of objects with a property and a value.
Each override uses the property name assigned by defaults on its master.

A page of a team adds #/home when its address has no part after the # sign.
The capture tool refuses a route that differs from the final address, so write that part in full.

This is an example of a component state:

    {
      "name": "primary-field",
      "route": "/shared-button.html?theme=light#/home",
      "selector": "[data-state=\"primary\"] > *"
    }

This is an example of a screen state:

    {
      "name": "dusk",
      "route": "/shared-app-shell-dusk.html#/home",
      "instances": [
        { "component": "shared-badge", "state": "warn-dusk", "selector": ".badge.warn" }
      ]
    }

## Saved pages and known limits

Every page and asset lives in `site/` or below it.
Fonts are bundled from the real files behind the product's font links.
The inline preflight fixes Date.now and no-argument Date construction to December 1, 2026 at 09:00 UTC.
Timeouts and intervals continue to run.
It supplies memory storage when sandboxed browser storage throws.
The default theme and density are set before the first paint.
The page chooses its route and records without requiring a query string.

The fetch bridge passes request bodies, response streams and abort signals into Connect universal handlers.
A missing handler returns Unimplemented and appears in `#mockup-gaps`, `window.mockups.gaps` and the console.
An Unimplemented reply from a registered handler is reported too.
A fetch outside the contract and a voice WebSocket are named gaps.
Unknown calls are never replaced with empty successful responses.
The host wraps the unchanged fixture's default feed.
A method never passed to set returns Unimplemented and becomes a named gap.
Use set(method, []) for an intentionally empty collection.
Handlers added with use keep their own behavior, and observed empty snapshots are recorded.
Node test harness entry points are refused by small build aliases.
The build replaces the fixed server environment value only in the product address module with a page-local global stand-in, undefined on every other page.
The fixed-address Connect error page sets it before loading the website and refuses the product connection call, delaying retries so Connecting is visible.
The architecture export renderer embeds the existing offline viewer files at build time so browser fixtures need no Node runtime.
Actions outside the sample fixture's answers remain gaps.
Saved sandbox rendering requires separate observation by the lead.

The shell sample explicitly has no pending machine invitations or session reports.
The gap page overrides the session-report answer with Unimplemented.
The invented server label is Sample studio in both serving modes.
Setting studioServer.host does not enable desktop mode, which reads studioDesktop.site.

The shared workspace explicitly sets these empty lists, also named on window.mockups.emptyWatches:

- lgtm.v1.FileService/WatchFileLabels.
- lgtm.v1.RequestService/WatchRules.
- lgtm.v1.SignInService/WatchSignInMethods.
- lgtm.v1.TerminalService/WatchTerminals.
- lgtm.v1.WorkService/WatchReviews.

The account-usage watch reuses the existing fixture's sign-ins and limits on each machine.
AttachTerminal has no sample implementation and is a named gap.
UsageService/GetUsage and ListUsageFindings remain named gaps when a page requests them.
The runtime also records empty snapshots observed from richer handlers or scoped requests.
An empty list is fixture evidence, not a finished page for that feature.
Team page names must not begin with `chunk-`, which is reserved for flat generated chunks.
The build parses JavaScript imports and fails if a local target is absent.

## Sample frames and plain documents

A records module can import sampleFrame from host/runtime and call sampleFrame(name, html).
It returns an invented address below https://frames.invalid/ for the contract reply.
Carry the whole document in the script, for example with a ?raw import.
The host converts only that exact address prefix to a self-contained data document.
Property assignment and setAttribute both work.
The iframe keeps the product's sandbox and its normal load event.
An unregistered name reports frame followed by the name in the gap list.
Other frame addresses outside data:, blob: and about: are also reported as named gaps.
Their src values remain unchanged so the saved policy still applies.
The shared-frame-check page demonstrates registered and missing documents.
Its registered document has its own clickable script.

Put complete documents in pages/<team>/static/.
The build copies that folder byte for byte to site/static/<team>/, also for a team build.
TypeScript discovery skips that folder.
Keep every asset in the document's own folder or below it.
The build checks relative src and href values in these documents.
A static page gets no fixed clock, memory storage, product styles or gap list from the host.
The sample plain document is static/shared-shell/sample/index.html.

A page may set a desktop bridge after prepare and before website.
Examples are window.studioBrowser, window.studioBrowserAgent, window.studioDesktop and window.studioAddons.
The page must name the bridge as a stand-in.
Import only host/runtime before setting the bridge, then dynamically load records and call website.
The runtime's static dependencies contain the host, fixture server and browser libraries.
Product modules load when website dynamically imports main, so the bridge is present from their start.
The component demo helper loads its product store after prepare.

## Reproduce the assigned observations

Run node src/frontend/mockups/host/observe.mjs after a build.
It checks the fixed clock, throwing storage fallback, discovery, initial watch snapshot,
an open watch and abort cleanup through the built Connect fetch bridge.
It uses a small local browser fixture and does not claim to render a page.
Run node src/frontend/mockups/host/verify-build.mjs to build twice, compare every
output checksum, rebuild shared-shell alone and compare the output again.
It also compares the plain document folder byte for byte.
The product and contract modules are grouped behind stable entry modules.
The shell's complete JavaScript dependency closure, including dynamic imports, is 20 files.
Its HTML, shared style sheet and two fonts add four files.

The shared CSS is emitted from a separate single-entry build of the real main.ts.
Its static styles come first in their product order, followed by component styles.
The build refuses a stylesheet where .hc-sort precedes .btn.
If a team imports its own stylesheet, its HTML links the emitted team style after the shared style.
Page names are checked across all teams before any output changes, even for a team-only build.
A duplicate name fails the build with both team names.
Rebuilding a team removes an obsolete HTML page only when it references that team's assets.

Run node src/frontend/mockups/host/observe-build.mjs for the review's page-build cases.
It creates fresh temporary page folders, checks team CSS links, duplicate names and
renamed-page cleanup, then removes only those fixtures and checks that the original
site checksums were restored.
The transport observation also checks explicit account rows and empty lists,
Unimplemented replies for unrecorded feeds and AttachTerminal, and named frame gaps.

## Shared basic controls

The shared-basics collection has 23 component pages and 338 capture states.
The original 20 pages retain their 300 Field and Dusk captures.
The bare input page has ten states with the product input and mono classes.
The bell page has six states using the product Menu and Icon.
The icon-button page has 22 states for ten icons, including both ellipsis sizes.
These three additions have 19 Field and 19 Dusk captures.
The file `captures/shared-dusk-request.json` is a ready capture request for the 19 Dusk states, to which the caller adds the `preview_id`.
Each addition is marked as a stand-in with its reason on the page.
The bell uses invented menu entries because the product Bell is not exported.
The icon-button links show local feedback without leaving the demo.
Typing in an enabled bare input updates the feedback line with its current value.

## Capture placement checks

The `captures/` folder holds the seven project capture lists and their shared placement sets.
Run `node src/frontend/mockups/captures/expand.mjs src/frontend/mockups/captures/project-work.json` from the repository root to expand a list into capture states.
Optional page names after the list select individual pages.
The expander reads the four shared master files beside the script.
One expansion is limited to 128 states and 64 KiB.
The `project-repo.json` list needs explicit page names because the whole list exceeds these limits.

Ask the team lead to start `node src/frontend/mockups/captures/check-placements.mjs --port 4354` as a managed preview.
Ask for a restart after changing the script.
Read `/?check=0&count=4` with `read_design_record`, kind `preview`, the team's `preview_id`, the desktop viewport, `style_selector` set to `:root` and `style_properties` set to `["--check"]`.
Send one read at a time.
The `--check` value is a JSON report with the total page count, the next index and the results of this batch.
Continue at the returned `next` index until it equals `total`, which is currently 162.
The count accepts values from 1 to 4.
A batch stops early after seven seconds before starting another page.

Each sample runs as the top document.
The served copy sets the root and body width to 1280 pixels.
The served copy answers width media queries for 1280 pixels before the sample scripts run.
The checker rewrites width conditions in loaded media rules and records the number of changed rules.
Other media conditions retain their browser answers.
Unknown width conditions are faults.
Units such as `vw` still see the wider browser window.
The report proves that the import navigation is 12 pixels and that the short tab word on project-board is clipped.
Each result records its page, index, placement count, applied width and the result of `matchMedia('(max-width: 1280px)')`.
The checker first waits up to three seconds for the entry's wait selector.
It evaluates `:has-text` with joined whitespace and case-insensitive containment.
It evaluates `:text-is` with joined whitespace and exact text.
An unevaluable wait or a wait that never appears is a fault.

The checker combines sets, `without` and `instances` in the same order as the expander.
It reports missing, hidden, repeated and nested placements.
It compares the specified texts, icon counts, text part counts, button styles and font sizes with the shared master expectations.
The font table cites the product style sources.
Counts inside shared-tabs use 11 pixels from base.css:147, while the tab label uses 13 pixels.
Components without text have an explicit `no text` entry.
Font sizes are compared only for visible elements with their own text or an input field.
A missing font table entry is a fault.
Text parts must retain at least half a font size in both dimensions after rectangular hidden or clip overflow.
Scroll containers do not clip this comparison, because scrolling can reveal their words.
The checker excludes the product's inset(50%) hidden words.
This is a geometric approximation of readability.
It does not measure individual glyph outlines, arbitrary clip paths, masks, occlusion or contrast.
Input comparisons distinguish an empty placeholder state from a populated value state.
Only the text currently displayed by an input can satisfy its override.
The checker counts icons but does not compare their identity or paths.
Only shared-button variants are compared by their classes and disabled or pressed attributes.
Variants of the other components remain a manual comparison.
The checker does not compare spacing, colours, border shapes or complete master geometry.
Height media queries, viewport units and container queries still use the browser's actual environment.
The width shim is limited to pixel min-width, max-width and width comparisons.
The checker handles no placement click or focus actions.
A batch needs working session storage and a page that finishes its entry script.
The seven-second budget is checked between pages and cannot interrupt a stalled page.
The reported intermittent stall at /?check=20&count=4 remains a known limit.
Its cause was not established by this source review.
Each fault names its component, selector, expected value and found value.
A page without faults says `no fault`.
The capture tool searches every placement for five seconds, so a component that the page lacks stops the capture.
Put the selector of such a component into `without`, and write the reason into `undrawn`.
An entry containing clicks or focus stops the checker with a clear error.
A page without a key or route also stops the checker with a clear error.
Add `&bad=1` to inject a missing placement, a wrong text and a wrong font size into the served copy for a check of the checker.
The sample files and capture lists stay unchanged.

## Links between sample screens

The explicit list in `host/links.ts` maps each complete product route, including its query, to a default Field page.
Add one literal entry for each approved route.
An optional `open` value supplies a different destination route.
The build writes the available HTML page names into `site/assets/pages.js`.
Every full or team build refreshes that shared inventory.
A listed page becomes available to existing screens after its team's build.
A missing destination leaves the existing click behaviour intact.

A plain browser click on a fragment anchor opens `/?page=<page>#<route>` when the current address has a `page` query parameter.
Every other address opens `<page>.html#<route>` relative to the page's own folder.
The current sample is identified by its `.html` name first, then its `page` query parameter, then a module script whose name is in the available page list.
Nested elements within an anchor work the same way.
A prevented click, modified click, download, other target or unknown route keeps its existing behaviour.
A link to the current complete product route stays in the application, including on a variant sample page.
The design-changes-compared, design-components-demo and design-data-differs pages restore their full route with its query at the first click, so a link to the route without the query opens the default sample.
A destination that already names the current sample also stays in the application.
The host ignores synthetic clicks from page setup.
The host navigates within the click event.
The first-interaction query restoration in the design setup runs before the host's bubble listener.

Only a matching arrival mark in session storage hides the destination body while it draws.
The body appears after the application has content and its document has been quiet for 600 milliseconds.
A 3500 millisecond deadline releases even an unfinished page.
Direct openings remain visible.
Blocked storage skips the wait.
Leaving the document removes the hiding style before a Back restoration.

A change to the host, list or inline preflight requires the full build.
Run `flock src/frontend/mockups/host/build.mjs node src/frontend/mockups/host/build.mjs` from the repository root.
Commit the generated site output with the host change.
A team adding only its own pages can run the team build after that full build has been integrated.
The team build also changes `site/assets/pages.js`.

The second explicit list, `sampleButtons` in `host/links.ts`, opens the next sample page for the entry, first-run and import step buttons.
It covers Welcome's Connect and Start, the sign-in server button, Agents' Continue, Back and Skip setup, Models' Continue and Back, Repositories' Back, Add-ons' Back, Continue and Skip for now, and Done's Open Home.
It also covers the four numbered import steps, Discover’s Choose products, Products’ Continue with 2 products, settled Extras’ Import progress, and enabled Review deliverables.
Each entry lists its source state pages, its button selector, its destination page and its product route.
To add an approved connection, confirm the product's next step, list every applicable source page explicitly, and add one entry with those four fields.
Read the selectors from the capture list and the destination route from the keys list.
When one sample page can show several setup or import steps, the selector must also require the current step.
Use the guided rail's `aria-current=step` marker, for example `.guided:has(.gs-steps li:nth-child(3)[aria-current=step]) .gs-foot .ghost:first-child` for Repositories' Back.
Import selectors require the numbered `ol.ic-steps` button with `aria-current=step` on the same document.
Active import step buttons keep the product’s no-op behaviour and their exact source state.
Disabled steps and disabled Review deliverables have no destination entry.
Products’ Continue is the approved exception that leaves without saving its answer; its destination uses its own fixture.
The steps are Agents (1), Models (2), Repositories (3), Add-ons (4) and Done (5).
A listed button shown on another step keeps its product behaviour.
Skip setup needs no step condition because it leads Home from every step.
Check that no capture wait click targets the new button, then run the full build and commit its output.

Only a trusted plain click on an enabled button follows an entry, including a click on its child icon or text.
The host handles the entry before the product button handler, and uses the same available-page check, address format and arrival mark as links.
Synthetic clicks used to open a sample state keep their product behaviour.
Disabled buttons and modified clicks keep their product behaviour.
A missing destination page also leaves the button's product behaviour intact.
Typed passwords, server addresses, chosen models, repository selections and add-on choices are not carried over to the next sample page.
Each destination starts with its own local fixture.
Models' Back and Continue also open another sample directly, including when Continue reads Save and continue.
If model choices are unsaved, the product's existing browser leave-site guard can prompt before leaving.
Accepting that prompt leaves without saving those choices; cancelling keeps the current page and its edits.

The Connect-to-sign-in and sign-in-to-Home form submissions require typed text and are not covered.
Agents' Continue is also excluded on the none-signed-in, machine-approving and approval-failed pages because the product stays on Agents and asks for a signed-in harness.
Welcome's Start is excluded on the desktop starting and error samples because it starts or retries the desktop bridge instead of opening sign-in.

## The project capture inventories

`captures/project-open-pages.json` lists the open pages with their places, kinds and reasons.
Its picture groups cover every project page once.
`captures/project-flows.json` lists the saved clicks and the missing clicks with their known instances.
`captures/project-mock-record.json` contains this team's part of the mockup record.
Only the Import lead saves that record after integration.

The small correction task changes only reasons in the code capture list.
Enabled text-only Git actions, including Refresh Git and Stage, match shared-button/sm-field after label overrides.
They remain drawn from their pages because the captures are finished.

The Products link explicitly requires an enabled Continue button.
The product disables that button while sending or while an unsettled answer is locked or has no selection.
A settled answer can continue with no selected products.
A condition excluding every unchecked card would incorrectly require all products.
The Import lead must rebuild the generated pages after integrating this source change.
The small correction task does not commit generated pages.
