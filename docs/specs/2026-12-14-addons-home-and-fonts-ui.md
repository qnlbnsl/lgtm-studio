# Add-ons, a Home people build, and fonts: the interface

On 2026-12-14 the owner approved the interface below after eight versions of a clickable mock.
The mock is [`design/builds/addons-and-home/mock.html`](../../design/builds/addons-and-home/mock.html), and its references are in [`design/references/addons-and-home.md`](../../design/references/addons-and-home.md).
This document covers the interface only.
How an add-on is written, published, installed and trusted is a separate specification, which comes next.
Until it exists, the screens read sample data.

## What the owner decided

| Subject | Decision |
|---|---|
| The word | The screens say “Add-ons”. |
| Kinds | Control, Voice, Widget and Dashboard. The plugin specification may add kinds. |
| First run | “Add-ons” is step 4 of 5, between Repositories and Done. Nothing is on before the person chooses. |
| Recommended set | The first-run grid opens on a recommended set. Which add-ons are in it is not decided. |
| Needs | An add-on can need another add-on. The Grok bot is a Control add-on that needs the Studio MCP server. Words that say so carry a warning triangle in the warning colour. |
| Built in | An add-on made in the Studio repository says “Built in” instead of “by” and a name. ChatGPT Live voice is built in but not installed by default; it stays in the list people add from. |
| Where the page lives | Settings, after Harnesses. The sidebar’s foot has a second link. |
| Filtering | Both add-on screens filter, because the list may hold a thousand add-ons. |
| Source of the list | `addons.json` in the public repository `lgtm-studio-plugins`, which also holds the templates and the form to propose an add-on. |
| Home | Home holds several command centers. “Default” answers “What needs me and when”. |
| Nothing is forced | A person may move, resize or remove any widget on any command center, “Needs attention” included. |
| “Needs attention” | One plain table with filters. Clicking a column title sorts it. It has no group rows. |
| Widgets | Three sizes, like the widgets on an iPhone. They move by drag and drop and resize by a corner. |
| Templates | Each kind of add-on has a template to start from. |
| Dragging library | dnd kit, approved as a new dependency. |
| Fonts | Appearance gets a “Fonts” group. The terminal font is set by name, as in VS Code. |
| Words on screen | One sentence at most under a title, and each fact once. |

## The first-run step

The rail becomes Agents, Models, Repositories, Add-ons, Done.
The step mirrors the agent step: the same 540-pixel column, the same foot with “Back”, “Skip for now” and “Continue”.
“Continue” never depends on an add-on.

| Region | Container | Content |
|---|---|---|
| Title | none | “Choose your add-ons” and one sentence. |
| “On this server” | list | Add-ons the person has chosen, and those that come with Studio. Each row has a state and one action. |
| Key field | form | Opens under a row whose add-on needs a key. “Save key” turns the add-on on. “Cancel” returns it to off. |
| “Add more add-ons” | list of cards, two columns | Search, then “Recommended”, “All” and the kinds, each with a count. Six cards at a time, then “Show more”. |
| Other sources | list | “Add-on from a folder or Git link”, like “Custom ACP agent”. |

The row states are “On”, “Off”, “Needs a key” and “Needs” followed by the missing add-on’s name.
Adding an add-on also turns on what it needs.
When a needed add-on is turned off later, the dependent row shows what it needs and offers to turn it on.
A search covers the whole list, whichever filter is set.
An empty search result says so and offers “Clear”.

## The Add-ons page

| Region | Container | Content |
|---|---|---|
| Head | none | “Add-ons”, a count line, “New from a template”, “Add from a folder or Git link”, “Check for updates”. |
| Toolbar | none | Search, then “All”, “On”, “Needs setup” and “Made by me” with counts, then “Clear” when a filter is set. |
| Table | table | The groups “Added” and “Available”. Columns: Add-on, Kind, Adds, By, and the state or “Add”. |
| Kind filter | menu | A funnel beside the “Kind” column title. The menu lists “All kinds” and each kind with its count. A set filter shows in the title, as in “Kind · Dashboard”. |
| Side panel, 344 pixels | panel | Opens for the chosen row: the switch, the key field, “What it adds”, “Needs”, “What it may do”, and details. |
| “New from a template” | menu | One entry for each kind. What a template contains belongs to the plugin specification. |

The “Adds” and “By” columns leave the table while the side panel is open.
“Needs setup” counts add-ons that lack a key and add-ons that lack something they need.
The primary action in the panel names what else it will turn on, as in “Add with Studio MCP server”.

## Home

Home is a row of command center tabs over a grid of widgets.
“Default” comes with Studio and holds “Needs attention”, “Agents waiting on you” and “Coming up”.
An add-on of the kind Dashboard adds a tab, which carries its author’s name.
“New” makes an empty command center.

“Needs attention” keeps today’s columns, age rule and filters, including Project and “Show answered”, which the mock does not draw.
Every column title sorts it, and it opens with the longest wait first.

### Sizes

| Size | Columns of four | Shows |
|---|---|---|
| Small | 1 | One figure and one line. |
| Medium | 2 | A short list. |
| Large | 4 | The full list or table. |

A widget states which sizes it offers. “Needs attention” offers Medium and Large.
On the phone the grid is one column, and a Small widget takes half of it.

### Arranging

“Arrange” puts the grid in an editing state, and “Done” ends it. Widgets at rest carry no controls.

| Control | Result |
|---|---|
| Handle | Drag to move. The widget stays in place at half opacity, and a 2-pixel line in the primary colour marks where it will land. Nothing moves until release. |
| Corner | Drag to resize. The widget snaps to the nearest size it offers. |
| “Move earlier”, “Move later” | The same result as a drag, by click or keyboard. |
| S, M, L | The same result as the corner. A size the widget does not offer is disabled. |
| “Remove” | Takes the widget off this command center. It stays in the “Widgets” panel. |

Dragging starts only from the handle.
Items settle with `--motion-fast`, and with no motion when the person asks for reduced motion.
The “Widgets” panel, 344 pixels wide, lists every widget with the add-on it comes from, and adds or removes it.
The layout of each command center is saved for each person.
The project command center keeps its own “Arrange widgets” for now. Moving it to the same controls is a later step.

## Fonts in Appearance

| Row | Control |
|---|---|
| Interface | A choice between the bundled Inter and the system font. |
| Terminal and code | A font name, with suggestions. Any font installed on the viewing computer works by name. |
| Terminal size | Pixels, from 9 to 24. |
| Ligatures | A switch, off at first, as the terminal is today. |
| Preview | A few terminal lines in the chosen font, size and ligature setting. |

The chosen name leads the font stack, and the bundled JetBrains Mono follows it.
A device without the named font shows JetBrains Mono.
“Add a font file” is drawn in the mock and is not designed. It would let a font reach devices that do not have it installed.

## Parts and libraries

| Part | Source |
|---|---|
| Menus, tabs, dialogs, toasts, switches, segments | The frontend’s own components. |
| Sorting, filtering, search | The frontend’s own table code, as on Home today. |
| Drag to move | dnd kit. The website is Preact without a React compatibility layer, so it uses the framework-free package `@dnd-kit/dom` and its `Sortable` class with a handle element. The keyboard sensor comes with it. Pin the exact version. |
| Drag to resize | Pointer events in the frontend. The result is one of three sizes, so no library is needed. |
| Icons | Lucide. |

## Not in this document

- The plugin interface: manifests, permissions, templates, publishing, installing and updates. The owner named HACS, the Home Assistant Community Store, as the model to study.
- Which add-ons are recommended, and the rules for what may need what.
- The repository that will hold the add-on list.
- Font files stored on the server, and fonts as add-ons.
- Permissions for add-ons in Team mode.
- Phone pictures of these screens.

## Building it

The work splits into four parts that do not depend on each other’s code.

1. The first-run step, with sample data behind the existing sample switch.
2. The Add-ons page and its side panel.
3. Home: tabs, the widget grid, sizes, “Arrange” and the “Widgets” panel.
4. Fonts in Appearance, applied to the terminal through `--font-mono` and `--term-fs`.

Each part ends with the screen-build checks: worst-case data, the `ui-test` space and access checks, a blind review, and a hand-over file in `design/builds/`.
