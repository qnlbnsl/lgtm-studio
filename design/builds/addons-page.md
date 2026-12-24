# The Add-ons page in Settings

Surface. The website's Settings page and its Add-ons link in the sidebar footer.

Reference. The [Add-ons screen](../../src/client/ui/src/screens/addons-page.tsx), the [approved screen design](../../docs/specs/2026-12-14-addons-home-and-fonts-ui.md#the-add-ons-page), and the [add-on interface](../../docs/specs/2026-12-14-addon-interface.md#activation-one-rule-for-every-source).

State. The owner approved this design on 2026-12-14. The page is implemented against the sample server interface.

## The plan

| Region | Website part | What it does |
| --- | --- | --- |
| Settings and sidebar footer | Navigation links | Settings places “Add-ons” after “Harnesses”. The footer links to the page when the server offers Add-ons. |
| Page head | Heading, buttons and menu | The heading shows the catalog counts. The template menu shows all four kinds. Voice says “Coming soon”. The source dialog accepts a public Git link over Hypertext Transfer Protocol Secure (HTTPS) or a path on an online machine. “Check for updates” reports the index read time. |
| Toolbar | Search field and segmented control | Search covers the whole catalog. State counts reflect search and kind. “Clear” resets both filters and search. |
| Added and Available | Table with row groups | Each group shows up to 40 records at a time. Paging one group leaves the other group in place. |
| Kind | Menu beside the column title | Counts reflect search and the selected state. A chosen kind appears in the title, such as “Kind · Dashboard”. |
| Details | A 344-pixel-wide, full-height desktop panel and a full-width dialog on the phone | The panel contains the switch, the key field, contributions, dependencies, permissions and details. The table hides “Adds” and “By” while the panel is open. |
| Approval | The same panel | The staged activation names the add-ons, new permissions, network hosts, processes and required keys. Each process names its machine when the server supplies one. Confirmation sends back the digest from the server. A refusal loads the current plan and shows the error above it. |
| Maintenance | Panel controls | The person can turn an add-on off, refresh a folder package, apply an update, or confirm removal. Shipped add-ons show “Ships with Studio”. |

Main offset. The title starts at the top of the Settings content pane. The desktop toolbar wraps inside its pane. The phone table keeps the name, kind and state columns visible.

Parts. The screen reuses the website's Menu, Dialog, Switch, segmented control styles, buttons, input styles and Lucide icons. The table uses native table and button elements.

Motion. The desktop panel appears beside the table. The phone uses the existing dialog motion and reduced-motion preference.

Feedback. Selected rows use a surface fill. Effective states carry words. The primary action lists what else it turns on. The page keeps its headings during loading, shows a way to retry a missing first snapshot, and leaves the filters visible when results are empty. Each visible action reports a change where it happened.

The key field keeps the pasted text after a failed save so the person can retry. “Remove key” clears the saved key and leaves the add-on's desired state on if it was on.

The “Callers” controls for the Studio Model Context Protocol server belong to unit E3 of the add-on interface.

## Deployment modes and service limits

In sample mode, the browser's sample engine answers the calls and keeps changes for the lifetime of the sample.

A server that advertises the Add-on Service supplies the catalog and handles changes. Single-node deployments use their one online client for a folder or template. Multi-node deployments show the online clients and let the person select the machine that holds the folder. The controls use the same server interface for local and remote deployments.

A server without the Add-on Service shows that the page is unavailable. The sample exercises the unchanged-folder refresh, and its update fixture covers an update with the same grant. A real folder revision that adds permissions still needs end-to-end verification with the real server.

A staged source import can return an identifier and approval plan before its manifest is listed. The panel can then name the add-on and show the approval plan. Its full kind, author, contributions and source details arrive on installation. The plan lists each network host and indicates when the available manifest data leaves key use unknown.

## Where the build differs from the mock

| Region | Difference |
| --- | --- |
| Website shell | The page uses Studio's existing navigation and Settings chrome. The shared top bar continues to say “Settings › Service”. The Add-ons title and current Settings entry name the page. |
| Page head | The template menu opens a working form. The source and update buttons call the service. The count uses the effective “Needs a key” state for its key total. |
| Toolbar | State and kind counts use the approved data rules. The mock's state counts ignore search and kind. |
| Table | Compact rows are 30 pixels high. The mock draws its two-line records at 44 pixels. The table keeps its headings for loading, error and empty states. It shows a download icon with the available version's name when there is an update. |
| Panel | The interface supplied by the server determines effective state, keyed status, process location and permission words. A row's detail opens before any click that grants permission. The panel shows the approved activation sheet when the server stages a change. Removal asks for confirmation. |
| Phone | The wider table columns yield to the narrow viewport and the details open as a full-width sheet. The reference draws the desktop layout. |

## Captures and checks

Captured. The approval panel at 1,440 by 900 pixels in [Field](addons-and-home/T5-addons-light.png) and [Dusk](addons-and-home/T5-addons-dark.png).

Walked. The mock's template choices, source and update placeholders, filters, search, keyboard row selection, dependency button, switch, key field and removal were exercised in Chromium. Playwright drives Settings navigation, filters, staged activation, dependency loss, key entry and removal, templates, folder refresh, add-on removal, Git import and update in both themes on desktop and phone.

Worst case. The thousand-record fixture has 500 added and 500 available records. A unit test checks that each group renders 40 records, retains the full accessible name for an unbroken 500-character name, and can page independently.

Space. Chromium measured 30-pixel rows at 1,440, 1,280 and 320 pixels in both themes. The catalog and panel had no horizontal overflow at those widths. The space check passed on the usual sample at both desktop widths. It flagged ellipsized values on the phone and in the thousand-record fixture. The full values remain in the row's accessible name, cell tooltip or detail panel. The phone's stacked toolbar also put the first row below the space check's desktop offset.

Access. The automated axe scan found no violations inside the table or panel in the sample and thousand-record cases. The desktop Tab walk returned to its start after 102 stops at either width, with visible focus. The text-spacing check flagged table text that became ellipsized at the larger spacing. The tool also flagged the existing shell's skip control because it is a button. The phone test covers keyboard opening, closing and returning focus to the list.

Not checked. An independent blind review, a screen-reader application, and the physical touch and forced-colour checks. The real server has not been exercised by the sample checks.
